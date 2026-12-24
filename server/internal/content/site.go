// The read path of the content API: what the website sees. Package api has the
// parameters, the output and HTTP.
//
// A Site has no hidden types, fields, languages or blocks. An anonymous reader
// also has no entries of types that are not public, also not through a relation.

package content

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// Site gives the content of a tenant in one transaction.
type Site struct{ w *work }

// Read runs fn in one transaction for the content API. It can use only a part of
// the connections of the tenant, and each statement has a time limit.
func (s *Service) Read(ctx context.Context, tenant db.Tenant, fn func(site *Site) error) error {
	return s.db.ReadTenantSchema(ctx, tenant, func(tx pgx.Tx, version int64) error {
		cat, err := s.cache.get(ctx, tx, tenant.ID, version)
		if err != nil {
			return err
		}
		return fn(&Site{w: &work{db: s.db, tenant: tenant, tx: tx, q: tenantdb.New(tx), catalog: cat}})
	})
}

// Tx is the transaction, for the data that is not content.
func (s *Site) Tx() pgx.Tx { return s.w.tx }

// SchemaVersion goes up with each change of the types and the languages.
func (s *Site) SchemaVersion() int64 { return s.w.version }

// Types are all types, also the hidden ones.
func (s *Site) Types() []schema.ContentType { return s.w.types }

// Language is a visible language.
type Language struct {
	Code    string
	Name    string
	Default bool
}

// Languages reads the visible languages, the default first.
func (s *Site) Languages(ctx context.Context) ([]Language, error) {
	rows, err := s.w.q.ListLocales(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the languages: %w", err)
	}
	out := []Language{}
	for _, code := range s.w.languages {
		i := slices.IndexFunc(rows, func(r tenantdb.Locale) bool { return r.Code == code })
		if i >= 0 {
			out = append(out, Language{Code: code, Name: rows[i].Name, Default: len(out) == 0})
		}
	}
	return out, nil
}

// ParamError is a wrong parameter of a request of the content API.
type ParamError struct {
	Param   string
	Message string
}

func (e *ParamError) Error() string { return e.Param + ": " + e.Message }

func wrongParam(param, format string, args ...any) error {
	return &ParamError{Param: param, Message: fmt.Sprintf(format, args...)}
}

// View is how a request reads the content.
type View struct {
	// Draft reads the drafts in place of the published entries.
	Draft bool
	// Locale is the language. Empty is the default language.
	Locale string
	// Fallback gives the version in the default language if an entry does not
	// have the language.
	Fallback bool
	// Anonymous reads only public types.
	Anonymous bool
}

// Reader reads the content in one view.
type Reader struct {
	w     *work
	view  View
	state state
	// locale is the language of the request.
	locale string
	// codes are the languages of the versions that the reader gives, the
	// requested one first.
	codes []string
}

// View makes a reader. An unknown language is a ParamError.
func (s *Site) View(v View) (*Reader, error) {
	r := &Reader{w: s.w, view: v, state: published}
	if v.Draft {
		r.state = draft
	}
	if v.Locale != "" && !slices.Contains(s.w.languages, v.Locale) {
		return nil, wrongParam("locale", "there is no such language")
	}
	if len(s.w.languages) == 0 {
		return nil, errors.New("the tenant has no language")
	}
	r.locale = v.Locale
	if r.locale == "" {
		r.locale = s.w.languages[0]
	}
	r.codes = []string{r.locale}
	if v.Fallback && r.locale != s.w.languages[0] {
		r.codes = append(r.codes, s.w.languages[0])
	}
	return r, nil
}

// Locale is the language of the request.
func (r *Reader) Locale() string { return r.locale }

// DefaultLocale is the default language of the tenant.
func (r *Reader) DefaultLocale() string { return r.w.languages[0] }

// Shows tells if the reader has the entries of the type.
func (r *Reader) Shows(t schema.ContentType) bool {
	return !t.Hidden && t.Kind != schema.Block && (!r.view.Anonymous || t.Public)
}

// query starts a query of the entries that the reader shows.
func (r *Reader) query(t schema.ContentType) query {
	q := query{typ: t, state: r.state}
	if hasLanguages(t) {
		q.shownIn = r.codes
	}
	return q
}

// Visible gives the entries of ids that the reader shows.
func (r *Reader) Visible(ctx context.Context, t schema.ContentType, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 || !r.Shows(t) {
		return out, nil
	}
	q := r.query(t)
	q.where = []condition{idIn(ids)}
	found, err := collect(ctx, r.w.tx, q.from().Select(goqu.T(documentAlias).Col("id")), pgx.RowTo[uuid.UUID])
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

// Entry is an entry as the website sees it.
type Entry struct {
	ID uuid.UUID
	// Locale is the language of the translated values. It is empty for a type
	// without languages.
	Locale string
	// Status is for drafts.
	Status string
	// PublishedAt is the time of the first publishing. A draft can have none.
	PublishedAt *time.Time
	// UpdatedAt is the time of the last publishing, or of the last change of a
	// draft.
	UpdatedAt time.Time
	// Values are the values of the visible fields by the ID of the field, in the
	// form of the database. A field without a value is not in it.
	Values map[uuid.UUID]any
}

// Entries reads the entries of ids that the reader shows, with the fields. It
// uses a fixed number of queries. An entry that is not shown is not in the
// result.
func (r *Reader) Entries(
	ctx context.Context, t schema.ContentType, ids []uuid.UUID, fields []schema.Field,
) (map[uuid.UUID]*Entry, error) {
	out := map[uuid.UUID]*Entry{}
	if len(ids) == 0 || !r.Shows(t) {
		return out, nil
	}
	q := r.query(t)
	q.where = []condition{idIn(ids)}
	document := func(column string) exp.IdentifierExpression { return goqu.T(documentAlias).Col(column) }
	locale := exp.Expression(goqu.L("''::text"))
	if q.shownIn != nil {
		locale = goqu.T(languageAlias).Col("locale")
	}
	ds := q.from().Select(
		document("id"), document("status"), document("first_published_at"), document("published_at"),
		document("updated_at"), locale,
	)
	found, err := collect(ctx, r.w.tx, ds, func(row pgx.CollectableRow) (*Entry, error) {
		var (
			e         Entry
			status    string
			published *time.Time
			changed   time.Time
		)
		if err := row.Scan(&e.ID, &status, &e.PublishedAt, &published, &changed, &e.Locale); err != nil {
			return nil, err
		}
		switch {
		case r.view.Draft:
			e.Status, e.UpdatedAt = status, changed
		case published != nil:
			e.UpdatedAt = *published
		}
		return &e, nil
	})
	if err != nil {
		return nil, err
	}
	wanted := t
	wanted.Fields = fields
	shownIDs := make([]uuid.UUID, len(found))
	for i, e := range found {
		shownIDs[i] = e.ID
	}
	loaded, err := r.w.loadMany(ctx, wanted, shownIDs, r.codes, r.state)
	if err != nil {
		return nil, err
	}
	for _, e := range found {
		v := loaded[e.ID][r.state]
		if v == nil {
			// The entry was removed after the first query.
			continue
		}
		v = r.w.pruneVersion(wanted, v, live)
		e.Values = v.shared
		for id, value := range v.locales[e.Locale] {
			e.Values[id] = value
		}
		out[e.ID] = e
	}
	return out, nil
}

// Assets reads the assets of ids, with the alternative texts in the language of
// the request and in the default language.
func (r *Reader) Assets(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]media.Public, error) {
	languages := []string{r.locale, r.w.languages[0]}
	return media.Shown(ctx, r.w.tx, r.w.tenant.Key, ids, slices.Compact(languages))
}

// Feed is the state of the change feed.
type Feed struct {
	// ID changes if the numbers start again.
	ID uuid.UUID
	// Table is the OID of the table of the counter. It changes if the schema
	// comes back from a dump.
	Table int64
	// Last is the newest number.
	Last int64
	// RemovedThrough is the newest number whose row is gone.
	RemovedThrough int64
}

// Feed reads the state of the change feed.
func (s *Site) Feed(ctx context.Context) (Feed, error) {
	row, err := s.w.q.ReadChangeCounter(ctx)
	if err != nil {
		return Feed{}, fmt.Errorf("read the change counter: %w", err)
	}
	return Feed{ID: row.FeedID, Table: row.TableOid, Last: row.Last, RemovedThrough: row.RemovedThrough}, nil
}

// Change is one entry of the change feed.
type Change struct {
	Seq int64
	ID  uuid.UUID
}

// Changes reads at most limit entries of the type that changed after the number,
// in the order of the numbers. They can be entries that the reader does not
// show.
func (s *Site) Changes(ctx context.Context, t schema.ContentType, after int64, limit int32) ([]Change, error) {
	rows, err := s.w.q.ListChanges(ctx, tenantdb.ListChangesParams{TypeID: t.ID, After: after, Page: limit})
	if err != nil {
		return nil, fmt.Errorf("read the changes: %w", err)
	}
	out := make([]Change, len(rows))
	for i, row := range rows {
		out[i] = Change{Seq: row.Seq, ID: row.DocID}
	}
	return out, nil
}
