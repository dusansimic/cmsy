// The read path of the lists. It selects entries of one type with conditions, a
// sort order, a position and a limit. All reads of many entries use it, so that
// no other code needs the tables of the types.

package content

import (
	"context"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	// The dialect registers itself.
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

var postgres = goqu.Dialect("postgres")

// sortLength is how many characters of a title give the order. It keeps the
// page token small.
const sortLength = 100

// The aliases of the tables in a query. A field can have the same name as an
// alias, so columns are always written with the alias of their table.
const (
	documentAlias = "d"
	sharedAlias   = "c"
	languageAlias = "l"
	titleAlias    = "title_value"
)

// query selects entries of one type.
type query struct {
	typ   schema.ContentType
	state state
	// languages is the order of preference for the values of translated
	// fields, also for the title.
	languages []string
	where     []condition
	sort      cmsyv1.EntrySort
	// after is the last entry of the page before.
	after *cursor
	// limit 0 means no limit and no order.
	limit uint
}

// condition keeps the entries that match it. It gets the query, so that it can
// use the values of the fields.
type condition func(q query) exp.Expression

// languageRows are the rows of the language table of the entry.
func (q query) languageRows(columns ...any) *goqu.SelectDataset {
	return postgres.From(goqu.T(q.typ.LanguageTable()).As(languageAlias)).Select(columns...).Where(
		goqu.T(languageAlias).Col("doc_id").Eq(goqu.T(documentAlias).Col("id")),
		goqu.T(languageAlias).Col("state").Eq(string(q.state)),
	)
}

// value is the value of a field. A translated field has the value of the first
// language of the preference that has one.
func (q query) value(f schema.Field) exp.Expression {
	if !f.Translated {
		return goqu.T(sharedAlias).Col(f.Name)
	}
	column := goqu.T(languageAlias).Col(f.Name)
	locale := goqu.T(languageAlias).Col("locale")
	// Most entries have the first language. Its row is a lookup in the primary
	// key, which is much faster than the sort for the other languages.
	first := q.languageRows(column).Where(locale.Eq(q.languages[0]))
	if len(q.languages) == 1 {
		return goqu.L("?", first)
	}
	others := q.languageRows(column).
		Where(locale.In(q.languages[1:]), column.IsNotNull()).
		Order(goqu.L("array_position(?::text[], ?)", goqu.Array(q.languages), locale).Asc()).
		Limit(1)
	return goqu.COALESCE(first, others)
}

// titleField is the field that names the entries, if the type has one.
func (q query) titleField() (schema.Field, bool) { return q.typ.Field(q.typ.TitleField) }

// sortKey is the value that gives the order, before the ID.
func (q query) sortKey() exp.LiteralExpression {
	switch q.sort {
	case cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC, cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC:
		return goqu.L("left(coalesce(?, ''), ?::int)", goqu.T(titleAlias).Col("title"), sortLength)
	default:
		return goqu.L("?", goqu.T(documentAlias).Col("updated_at"))
	}
}

func (q query) descending() bool {
	return q.sort == cmsyv1.EntrySort_ENTRY_SORT_UNSPECIFIED || q.sort == cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC
}

// dataset is the SELECT of the query. Its columns are those of entryRow.
func (q query) dataset() *goqu.SelectDataset {
	title := exp.Expression(goqu.L("''::text"))
	if f, ok := q.titleField(); ok {
		title = q.value(f)
	}
	document := func(column string) exp.IdentifierExpression { return goqu.T(documentAlias).Col(column) }

	draftLanguages := goqu.L("'{}'::text[]")
	publishedLanguages := goqu.L("'{}'::text[]")
	if hasLanguages(q.typ) {
		locales := func(s state) exp.LiteralExpression {
			other := q
			other.state = s
			return goqu.L("ARRAY?", other.languageRows(goqu.T(languageAlias).Col("locale")))
		}
		draftLanguages, publishedLanguages = locales(draft), locales(published)
	}

	ds := postgres.From(goqu.T("documents").As(documentAlias)).
		Join(goqu.T(q.typ.Table()).As(sharedAlias), goqu.On(
			goqu.T(sharedAlias).Col("doc_id").Eq(document("id")),
			goqu.T(sharedAlias).Col("state").Eq(string(q.state)),
		)).
		// The title is used up to three times, so it is computed one time.
		CrossJoin(goqu.Lateral(postgres.Select(goqu.L("?", title).As("title")).As(titleAlias))).
		Select(
			document("id"), document("type_id"), document("status"),
			goqu.L("coalesce(? = ?, false)", document("ready_revision"), document("revision")),
			document("updated_at"), document("updated_by"),
			goqu.COALESCE(goqu.T(titleAlias).Col("title"), ""),
			goqu.L("left(coalesce(?, ''), ?::int)", goqu.T(titleAlias).Col("title"), sortLength),
			draftLanguages, publishedLanguages,
		).
		Where(document("type_id").Eq(q.typ.ID)).
		Prepared(true)
	for _, c := range q.where {
		ds = ds.Where(c(q))
	}
	if q.limit == 0 {
		return ds
	}

	key, direction := q.sortKey(), ">"
	order := []exp.OrderedExpression{key.Asc(), document("id").Asc()}
	if q.descending() {
		direction = "<"
		order = []exp.OrderedExpression{key.Desc(), document("id").Desc()}
	}
	if q.after != nil {
		switch q.sort {
		case cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC, cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC:
			ds = ds.Where(goqu.L("(?, ?) "+direction+" (?::text, ?::uuid)", key, document("id"), q.after.title, q.after.id))
		default:
			ds = ds.Where(goqu.L("(?, ?) "+direction+" (?::timestamptz, ?::uuid)", key, document("id"),
				q.after.at, q.after.id))
		}
	}
	return ds.Order(order...).Limit(q.limit)
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// titleContains keeps the entries with the text in the title, in any language
// of the draft. Upper and lower case are the same.
func titleContains(text string) condition {
	return func(q query) exp.Expression {
		f, ok := q.titleField()
		if !ok {
			return goqu.L("false")
		}
		pattern := "%" + likeEscape.Replace(text) + "%"
		if !f.Translated {
			return goqu.T(sharedAlias).Col(f.Name).ILike(pattern)
		}
		return goqu.L("EXISTS ?", q.languageRows(goqu.L("1")).Where(
			goqu.T(languageAlias).Col("locale").In(q.languages),
			goqu.T(languageAlias).Col(f.Name).ILike(pattern),
		))
	}
}

func hasStatus(status string) condition {
	return func(query) exp.Expression { return goqu.T(documentAlias).Col("status").Eq(status) }
}

// hasLanguage keeps the entries that have the language. The type must be a
// translated type.
func hasLanguage(code string) condition {
	return func(q query) exp.Expression {
		return goqu.L("EXISTS ?", q.languageRows(goqu.L("1")).Where(goqu.T(languageAlias).Col("locale").Eq(code)))
	}
}

func idIn(ids []uuid.UUID) condition {
	return func(query) exp.Expression { return goqu.T(documentAlias).Col("id").In(ids) }
}

// entryRow is one entry of a query.
type entryRow struct {
	id        uuid.UUID
	typeID    uuid.UUID
	status    string
	ready     bool
	updatedAt time.Time
	updatedBy *uuid.UUID
	title     string
	// sortTitle is the part of the title that gives the order.
	sortTitle string
	// The languages have no order, and can have hidden languages.
	draftLanguages, publishedLanguages []string
}

func scanEntryRow(row pgx.CollectableRow) (r entryRow, err error) {
	err = row.Scan(&r.id, &r.typeID, &r.status, &r.ready, &r.updatedAt, &r.updatedBy, &r.title, &r.sortTitle,
		&r.draftLanguages, &r.publishedLanguages)
	return r, err
}

// collect runs a query that goqu made and reads all rows.
func collect[T any](
	ctx context.Context, tx pgx.Tx, ds *goqu.SelectDataset, fn pgx.RowToFunc[T],
) ([]T, error) {
	sql, args, err := ds.Prepared(true).ToSQL()
	if err != nil {
		return nil, fmt.Errorf("make the query: %w", err)
	}
	rows, err := tx.Query(ctx, sql, append([]any{noCache}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("read the entries: %w", err)
	}
	out, err := pgx.CollectRows(rows, fn)
	if err != nil {
		return nil, fmt.Errorf("read the entries: %w", err)
	}
	return out, nil
}

// summaries reads entries of many types with one query. ids has the wanted
// entries by the ID of their type.
func (w *work) summaries(ctx context.Context, ids map[uuid.UUID][]uuid.UUID) (map[uuid.UUID]entryRow, error) {
	var all *goqu.SelectDataset
	for _, t := range w.types {
		if len(ids[t.ID]) == 0 {
			continue
		}
		ds := query{typ: t, state: draft, languages: w.languages, where: []condition{idIn(ids[t.ID])}}.dataset()
		if all == nil {
			all = ds
		} else {
			all = all.UnionAll(ds)
		}
	}
	out := map[uuid.UUID]entryRow{}
	if all == nil {
		return out, nil
	}
	rows, err := collect(ctx, w.tx, all, scanEntryRow)
	for _, r := range rows {
		out[r.id] = r
	}
	return out, err
}
