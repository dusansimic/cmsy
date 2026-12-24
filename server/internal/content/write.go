// The writes of a draft.

package content

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// quote is for all names in SQL. They come only from schema.ContentType.
func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// cell is a new value of one field. A nil value removes the value.
type cell struct {
	field schema.Field
	value any
	// refs are the links of the value.
	refs []reference
}

// rowChange has the new values of the shared row, or of one language.
type rowChange struct {
	// locale is empty for the shared row.
	locale string
	cells  []cell
}

// changes is what a request writes to a draft.
type changes struct {
	// rows has the shared row first, then the languages by code, so that two
	// transactions lock in the same order.
	rows   []rowChange
	remove []string
}

// languages gives the codes of the rows of languages.
func (c changes) languages() []string {
	var out []string
	for _, r := range c.rows {
		if r.locale != "" {
			out = append(out, r.locale)
		}
	}
	return out
}

// checkLanguage refuses a language that the client cannot know.
func (w *work) checkLanguage(code string) error {
	if !slices.Contains(w.languages, code) {
		return schemaChanged(code)
	}
	return nil
}

// decodeChanges reads the values of a request. An unknown or hidden field or
// language is an error of the request. Wrong values are field errors. stored
// are the values of the blocks fields of the draft, by language, with "" for
// the shared fields.
func (w *work) decodeChanges(
	t schema.ContentType, in *cmsyv1.EntryVersion, remove []string, stored map[string]values,
) (out changes, problems []*cmsyv1.FieldError, err error) {
	if !hasLanguages(t) && (len(in.GetLocales()) > 0 || len(remove) > 0) {
		return out, nil, schemaChanged(t.Name)
	}
	row := func(locale string, given map[string]any) error {
		fields := visibleFields(t, locale != "")
		change := rowChange{locale: locale}
		used := 0
		for _, f := range fields {
			value, ok := given[f.ID.String()]
			if !ok {
				continue
			}
			used++
			x := cell{field: f}
			if f.Kind == schema.Blocks {
				blocks, d := w.decodeBlocks(f, value, stored[locale][f.ID])
				if d.outdated {
					return schemaChanged(t.Name)
				}
				for _, p := range d.problems {
					e := fieldError(p.field, locale, p.kind, p.limit)
					inBlock(e, f.ID, p.block)
					problems = append(problems, e)
				}
				if len(d.problems) > 0 {
					continue
				}
				if blocks != nil {
					body, err := encodeJSON(blocks)
					if err != nil {
						return fmt.Errorf("write the blocks: %w", err)
					}
					x.value, x.refs = body, w.references(f, blocks)
				}
			} else {
				decoded, p := decode(f, value)
				if p != nil {
					problems = append(problems, fieldError(f, locale, p.kind, p.limit))
					continue
				}
				x.value, x.refs = decoded, w.references(f, jsonForm(decoded))
			}
			change.cells = append(change.cells, x)
		}
		if used != len(given) {
			return schemaChanged(t.Name)
		}
		out.rows = append(out.rows, change)
		return nil
	}

	if err := row("", in.GetShared().AsMap()); err != nil {
		return out, nil, err
	}
	locales := slices.SortedFunc(slices.Values(in.GetLocales()), func(a, b *cmsyv1.LocaleValues) int {
		return strings.Compare(a.GetLocale(), b.GetLocale())
	})
	for i, l := range locales {
		if err := w.checkLanguage(l.GetLocale()); err != nil {
			return out, nil, err
		}
		if i > 0 && locales[i-1].GetLocale() == l.GetLocale() {
			return out, nil, rpcerr.Invalid("a language is in the request two times")
		}
		if err := row(l.GetLocale(), l.GetValues().AsMap()); err != nil {
			return out, nil, err
		}
	}
	for _, code := range remove {
		if err := w.checkLanguage(code); err != nil {
			return out, nil, err
		}
		if slices.Contains(out.languages(), code) {
			return out, nil, rpcerr.Invalid("the request changes and removes a language")
		}
	}
	out.remove = remove
	return out, problems, nil
}

// checkTargets checks that each link of the new values points to an entry of
// the target type of its field, or to an asset. It locks the targets, so that
// they stay.
func (w *work) checkTargets(ctx context.Context, c changes) ([]*cmsyv1.FieldError, error) {
	var entries, assets []uuid.UUID
	for _, r := range c.rows {
		for _, x := range r.cells {
			for _, ref := range x.refs {
				if ref.asset {
					assets = append(assets, ref.target)
				} else {
					entries = append(entries, ref.target)
				}
			}
		}
	}
	types := map[uuid.UUID]uuid.UUID{}
	if len(entries) > 0 {
		found, err := w.q.LockTargets(ctx, entries)
		if err != nil {
			return nil, fmt.Errorf("find the linked entries: %w", err)
		}
		for _, row := range found {
			if row.TypeID != nil {
				types[row.ID] = *row.TypeID
			}
		}
	}
	files := map[uuid.UUID]bool{}
	if len(assets) > 0 {
		found, err := w.q.LockLinkedAssets(ctx, assets)
		if err != nil {
			return nil, fmt.Errorf("find the linked assets: %w", err)
		}
		for _, id := range found {
			files[id] = true
		}
	}
	var problems []*cmsyv1.FieldError
	// A picture can be two times in one text.
	type place struct {
		locale               string
		field, block, target uuid.UUID
	}
	seen := map[place]bool{}
	for _, r := range c.rows {
		for _, x := range r.cells {
			for _, ref := range x.refs {
				found := files[ref.target]
				if !ref.asset {
					kind, ok := types[ref.target]
					found = ok && kind == ref.field.Settings.Target
				}
				at := place{locale: r.locale, field: ref.field.ID, block: ref.block, target: ref.target}
				if found || seen[at] {
					continue
				}
				seen[at] = true
				e := fieldError(ref.field, r.locale, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET, "")
				e.EntryId = ref.target.String()
				inBlock(e, x.field.ID, ref.block)
				problems = append(problems, e)
			}
		}
	}
	return problems, nil
}

// execute runs a statement with named arguments.
func execute(ctx context.Context, tx pgx.Tx, sql string, args pgx.NamedArgs) (pgconn.CommandTag, error) {
	return tx.Exec(ctx, sql, noCache, args)
}

// growth is what a write did to the draft.
type growth struct {
	changed bool
	// bytes and links are by how much the draft became larger. They are
	// negative if it became smaller. bytes is not exact, but its sign is.
	bytes, links int64
}

func (g *growth) add(x growth) {
	g.changed = g.changed || x.changed
	g.bytes += x.bytes
	g.links += x.links
}

// returning is the end of a write to a row. It gives if a written value changed
// and by how many bytes of JSON. Only the written columns are read. Numbers
// keep their form, so 1.0 and 1.00 are not the same.
func returning(names []string) string {
	row := func(of string) string {
		columns := make([]string, len(names))
		for i, name := range names {
			columns[i] = of + "." + name
		}
		return "jsonb_strip_nulls(to_jsonb(ROW(" + strings.Join(columns, ", ") + ")))::text"
	}
	// The old row of an insert has only NULL.
	return " RETURNING old.doc_id IS NULL OR " + row("old") + " <> " + row("new") +
		", octet_length(" + row("new") + ") - CASE WHEN old.doc_id IS NULL THEN 0 ELSE octet_length(" +
		row("old") + ") END"
}

// apply writes the changes to the draft.
func apply(ctx context.Context, tx pgx.Tx, t schema.ContentType, id uuid.UUID, c changes) (out growth, err error) {
	for _, r := range c.rows {
		var (
			names, params []string
			links         []cell
			args          = pgx.NamedArgs{"doc": id, "locale": r.locale}
		)
		for _, x := range r.cells {
			if x.field.Linked() || x.field.HasReferences() {
				links = append(links, x)
			}
			if x.field.Linked() {
				continue
			}
			param := "p" + strconv.Itoa(len(names))
			names = append(names, quote(x.field.Name))
			params = append(params, "@"+param)
			args[param] = x.value
		}
		var sql string
		switch {
		case r.locale != "":
			// A language has a row, also if all its values are empty.
			sql = "INSERT INTO " + quote(t.LanguageTable()) + " (" +
				strings.Join(append([]string{"doc_id", "state", "locale"}, names...), ", ") + ") VALUES (" +
				strings.Join(append([]string{"@doc", "'draft'", "@locale"}, params...), ", ") +
				") ON CONFLICT (doc_id, state, locale) " + update(names)
		case len(names) > 0:
			set := make([]string, len(names))
			for i := range names {
				set[i] = names[i] + " = " + params[i]
			}
			sql = "UPDATE " + quote(t.Table()) + " SET " + strings.Join(set, ", ") +
				" WHERE doc_id = @doc AND state = 'draft'"
		}
		if sql != "" {
			var (
				changed bool
				bytes   int64
			)
			// No row means that nothing was written.
			err := tx.QueryRow(ctx, sql+returning(names), noCache, args).Scan(&changed, &bytes)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return out, fmt.Errorf("write the entry: %w", err)
			}
			out.add(growth{changed: changed, bytes: bytes})
		}
		for _, x := range links {
			var (
				g   growth
				err error
			)
			if x.field.Linked() {
				g, err = writeLinks(ctx, tx, id, r.locale, x)
			} else {
				g, err = syncLinks(ctx, tx, id, draft, r.locale, x.field.ID, x.refs)
			}
			if err != nil {
				return out, fmt.Errorf("write the links: %w", err)
			}
			out.add(g)
		}
	}
	if len(c.remove) == 0 {
		return out, nil
	}
	removed, err := removeFromDraft(ctx, tx, t, id, c.remove)
	out.add(removed)
	if err != nil {
		return out, fmt.Errorf("remove the languages: %w", err)
	}
	return out, nil
}

// removeFromDraft removes languages from the draft.
func removeFromDraft(
	ctx context.Context, tx pgx.Tx, t schema.ContentType, id uuid.UUID, locales []string,
) (out growth, err error) {
	args := pgx.NamedArgs{"doc": id, "locales": locales, "ignored": ignoredColumns(t)}
	rows, err := tx.Query(ctx, "DELETE FROM "+quote(t.LanguageTable())+
		" AS _row WHERE doc_id = @doc AND state = 'draft' AND locale = ANY(@locales) RETURNING "+rowBytes,
		noCache, args)
	if err != nil {
		return out, err
	}
	sizes, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return out, err
	}
	for _, size := range sizes {
		out.add(growth{changed: true, bytes: -size})
	}
	tag, err := execute(ctx, tx,
		"DELETE FROM links WHERE source_id = @doc AND state = 'draft' AND locale = ANY(@locales)", args)
	if err != nil {
		return out, err
	}
	if n := tag.RowsAffected(); n > 0 {
		out.add(growth{changed: true, bytes: -linkBytes * n, links: -n})
	}
	return out, nil
}

// update is what an insert does with a row that exists.
func update(columns []string) string {
	if len(columns) == 0 {
		return "DO NOTHING"
	}
	set := make([]string, len(columns))
	for i, name := range columns {
		set[i] = name + " = excluded." + name
	}
	return "DO UPDATE SET " + strings.Join(set, ", ")
}

// writeLinks replaces the targets of one field in the draft.
func writeLinks(ctx context.Context, tx pgx.Tx, id uuid.UUID, locale string, x cell) (growth, error) {
	targets, _ := x.value.([]uuid.UUID)
	args := pgx.NamedArgs{"doc": id, "field": x.field.ID, "locale": nil, "targets": targets}
	if locale != "" {
		args["locale"] = locale
	}
	column := x.field.LinkColumn()
	var before []uuid.UUID
	err := tx.QueryRow(ctx, `WITH gone AS (DELETE FROM links WHERE source_id = @doc AND state = 'draft'
	AND field_id = @field AND locale IS NOT DISTINCT FROM @locale::text RETURNING position, `+column+` AS target)
	SELECT array_agg(target ORDER BY position) FROM gone`, noCache, args).Scan(&before)
	if err != nil {
		return growth{}, err
	}
	n := int64(len(targets) - len(before))
	out := growth{changed: !slices.Equal(before, targets), bytes: linkBytes * n, links: n}
	if len(targets) == 0 {
		return out, nil
	}
	_, err = execute(ctx, tx, `INSERT INTO links (source_id, state, field_id, locale, position, `+column+`)
	SELECT @doc, 'draft', @field, @locale, k.n - 1, k.target
	FROM unnest(@targets::uuid[]) WITH ORDINALITY k(target, n)`, args)
	return out, err
}

// ofField is the condition on links for the rows of the value of the field
// @field of an entry. For a blocks field, these are the rows of its blocks.
const ofField = "(field_id = @field AND blocks_field_id IS NULL OR blocks_field_id = @field)"

// linkKey names a row of links of one value.
type linkKey struct {
	field, block uuid.UUID
	position     int32
}

type linkTarget struct {
	id    uuid.UUID
	asset bool
}

// syncLinks makes the rows of links of a rich text or blocks field equal to the
// references of its value. It writes only the difference.
func syncLinks(
	ctx context.Context, tx pgx.Tx, id uuid.UUID, s state, locale string, field uuid.UUID, refs []reference,
) (growth, error) {
	args := pgx.NamedArgs{"doc": id, "state": string(s), "field": field, "locale": nil, "none": uuid.Nil()}
	if locale != "" {
		args["locale"] = locale
	}
	rows, err := tx.Query(ctx, `SELECT field_id, block_id, position, coalesce(target_id, target_asset),
	target_asset IS NOT NULL FROM links
	WHERE source_id = @doc AND state = @state AND locale IS NOT DISTINCT FROM @locale::text AND `+ofField,
		noCache, args)
	if err != nil {
		return growth{}, err
	}
	stored := map[linkKey]linkTarget{}
	var (
		key    linkKey
		block  *uuid.UUID
		target linkTarget
	)
	_, err = pgx.ForEachRow(rows, []any{&key.field, &block, &key.position, &target.id, &target.asset}, func() error {
		key.block = uuid.Nil()
		if block != nil {
			key.block = *block
		}
		stored[key] = target
		return nil
	})
	if err != nil {
		return growth{}, err
	}

	// The rows that stay leave the map, so that it has the rows to delete.
	var add []reference
	for _, r := range refs {
		key := linkKey{field: r.field.ID, block: r.block, position: r.position}
		if have, ok := stored[key]; ok && have == (linkTarget{id: r.target, asset: r.asset}) {
			delete(stored, key)
		} else {
			add = append(add, r)
		}
	}
	n := int64(len(add) - len(stored))
	out := growth{changed: len(add) > 0 || len(stored) > 0, bytes: linkBytes * n, links: n}

	// Delete first: a new row can have the place of an old one.
	if len(stored) > 0 {
		var fields, blocks []uuid.UUID
		var positions []int32
		for key := range stored {
			fields, blocks = append(fields, key.field), append(blocks, key.block)
			positions = append(positions, key.position)
		}
		args["fields"], args["blocks"], args["positions"] = fields, blocks, positions
		_, err := execute(ctx, tx, `DELETE FROM links k
	USING unnest(@fields::uuid[], @blocks::uuid[], @positions::int[]) d(field_id, block_id, position)
	WHERE k.source_id = @doc AND k.state = @state AND k.locale IS NOT DISTINCT FROM @locale::text
	AND k.field_id = d.field_id AND k.block_id IS NOT DISTINCT FROM nullif(d.block_id, @none)
	AND k.position = d.position`, args)
		if err != nil {
			return out, err
		}
	}
	if len(add) == 0 {
		return out, nil
	}
	var fields, blocks, targets []uuid.UUID
	var positions []int32
	var assets []bool
	for _, r := range add {
		fields, blocks, targets = append(fields, r.field.ID), append(blocks, r.block), append(targets, r.target)
		positions, assets = append(positions, r.position), append(assets, r.asset)
	}
	args["fields"], args["blocks"], args["positions"] = fields, blocks, positions
	args["targets"], args["assets"] = targets, assets
	_, err = execute(ctx, tx, `INSERT INTO links
	(source_id, state, field_id, locale, position, target_id, target_asset, block_id, blocks_field_id)
	SELECT @doc, @state, d.field_id, @locale, d.position,
		CASE WHEN NOT d.asset THEN d.target END, CASE WHEN d.asset THEN d.target END,
		nullif(d.block_id, @none), CASE WHEN d.block_id <> @none THEN @field::uuid END
	FROM unnest(@fields::uuid[], @blocks::uuid[], @positions::int[], @targets::uuid[], @assets::bool[])
		d(field_id, block_id, position, target, asset)`, args)
	return out, err
}

// The limits of a draft with all languages.
const (
	maxDraftBytes = 5_000_000
	maxDraftLinks = 5_000
	// linkBytes is the size of one link in a list of IDs as JSON.
	linkBytes = 39
)

// rowBytes is the size of the row _row as JSON. The argument ignored is from
// ignoredColumns.
const rowBytes = "octet_length(jsonb_strip_nulls(to_jsonb(_row.*) - @ignored::text[])::text)"

// ignoredColumns are the columns that are not content that a user can change:
// the state and the hidden fields.
func ignoredColumns(t schema.ContentType) []string {
	out := []string{"state"}
	for _, f := range t.Fields {
		if f.Hidden {
			out = append(out, f.Name)
		}
	}
	return out
}

// checkSize refuses a write that makes a draft larger than a limit. A draft
// that is larger already can still become smaller. Hidden languages count,
// hidden fields do not.
func (w *work) checkSize(ctx context.Context, t schema.ContentType, id uuid.UUID, g growth) error {
	if g.bytes <= 0 && g.links <= 0 {
		return nil
	}
	sum := func(table string) string {
		return "coalesce((SELECT sum(" + rowBytes + ") FROM " + quote(table) +
			" _row WHERE doc_id = @doc AND state = 'draft'), 0)"
	}
	rows := sum(t.Table())
	if t.Translated() {
		rows += " + " + sum(t.LanguageTable())
	}
	var size, links int64
	// A link inside a block belongs to the blocks field of the entry.
	err := w.tx.QueryRow(ctx, "SELECT "+rows+", (SELECT count(*) FROM links WHERE source_id = @doc "+
		"AND state = 'draft' AND NOT coalesce(blocks_field_id, field_id) = ANY(@hidden))",
		noCache, w.versionArgs(t, id)).Scan(&size, &links)
	if err != nil {
		return fmt.Errorf("measure the draft: %w", err)
	}
	size += linkBytes * links
	if size > maxDraftBytes && g.bytes > 0 || links > maxDraftLinks && g.links > 0 {
		return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE,
			"the draft has too much content")
	}
	return nil
}

// duplicateField gives the unique field whose index the error names.
func duplicateField(t schema.ContentType, err error) (schema.Field, bool) {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	// unique_violation
	if !ok || pgErr.Code != "23505" {
		return schema.Field{}, false
	}
	i := slices.IndexFunc(t.Fields, func(f schema.Field) bool {
		return f.IsUnique() && f.UniqueIndex() == pgErr.ConstraintName
	})
	if i < 0 {
		return schema.Field{}, false
	}
	return t.Fields[i], true
}

// savepoint runs fn and undoes its work after an error, so that the
// transaction can still read.
func (w *work) savepoint(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, w.tx, fn)
}

// write applies the changes. A value of a unique field that another draft has
// is a field error.
func (w *work) write(
	ctx context.Context, t schema.ContentType, id uuid.UUID, c changes,
) (out growth, err error) {
	err = w.savepoint(ctx, func(tx pgx.Tx) error {
		out, err = apply(ctx, tx, t, id, c)
		return err
	})
	f, duplicate := duplicateField(t, err)
	if !duplicate {
		return out, err
	}
	var (
		problems []*cmsyv1.FieldError
		conflict cell
		locale   string
	)
	// Postgres names only the first field. Look for all of them.
	for _, r := range c.rows {
		for _, x := range r.cells {
			if x.field.ID == f.ID {
				conflict, locale = x, r.locale
			}
			if !x.field.IsUnique() || x.value == nil {
				continue
			}
			other, err := w.otherDraft(ctx, t, id, r.locale, x)
			if err != nil {
				return out, err
			}
			if other != uuid.Nil() {
				e := fieldError(x.field, r.locale, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_NOT_UNIQUE, "")
				e.EntryId = other.String()
				problems = append(problems, e)
			}
		}
	}
	if len(problems) == 0 {
		// The other entry changed in the meantime.
		problems = append(problems, fieldError(conflict.field, locale,
			cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_NOT_UNIQUE, ""))
	}
	return out, invalidEntry(connect.CodeInvalidArgument, problems)
}

// otherDraft finds another draft with the value of a unique field. It gives the
// nil UUID if there is none.
func (w *work) otherDraft(
	ctx context.Context, t schema.ContentType, id uuid.UUID, locale string, x cell,
) (other uuid.UUID, err error) {
	table, where := t.Table(), ""
	if x.field.Translated {
		table, where = t.LanguageTable(), " AND locale = @locale"
	}
	err = w.tx.QueryRow(ctx, "SELECT doc_id FROM "+quote(table)+" WHERE state = 'draft' AND doc_id <> @doc AND "+
		quote(x.field.Name)+" = @value"+where+" LIMIT 1",
		noCache, pgx.NamedArgs{"doc": id, "value": x.value, "locale": locale}).Scan(&other)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil(), nil
	}
	return other, err
}

// versionSQL is an expression with the values of one state of the entry @doc
// that publishing copies: hidden fields and languages are not in it. Blocks are
// not in it, see sameBlocks. Two states with the same values give the same
// text. Numbers keep their form, so 1.0 and 1.00 are not the same. The
// arguments come from versionArgs.
func versionSQL(t schema.ContentType, s state) string {
	// No field can have the name _row.
	where := " WHERE doc_id = @doc AND state = '" + string(s) + "'"
	languages := "NULL"
	if t.Translated() {
		languages = "(SELECT jsonb_agg(to_jsonb(_row.*) - @compared::text[] ORDER BY locale) FROM " +
			quote(t.LanguageTable()) + " _row" + where + " AND locale = ANY(@languages))"
	}
	return "jsonb_build_array((SELECT to_jsonb(_row.*) - @compared::text[] FROM " + quote(t.Table()) + " _row" + where +
		"), " + languages + ", (SELECT jsonb_agg(jsonb_build_array(field_id, locale, position, target_id, target_asset) " +
		"ORDER BY field_id, locale, position) FROM links WHERE source_id = @doc AND state = '" + string(s) +
		"' AND blocks_field_id IS NULL AND NOT field_id = ANY(@hidden) " +
		"AND (locale IS NULL OR locale = ANY(@languages))))::text"
}

func (w *work) versionArgs(t schema.ContentType, id uuid.UUID) pgx.NamedArgs {
	hidden := []uuid.UUID{}
	for _, f := range t.Fields {
		if f.Hidden {
			hidden = append(hidden, f.ID)
		}
	}
	// The column state is ignored, because it differs in the two versions.
	ignored := ignoredColumns(t)
	compared := slices.Clone(ignored)
	for _, f := range blocksFields(t) {
		compared = append(compared, f.Name)
	}
	return pgx.NamedArgs{
		"doc": id, "ignored": ignored, "compared": compared, "hidden": hidden, "languages": w.languages,
	}
}

// blocksFields are the visible blocks fields.
func blocksFields(t schema.ContentType) []schema.Field {
	return slices.DeleteFunc(slices.Clone(t.Fields), func(f schema.Field) bool {
		return f.Hidden || f.Kind != schema.Blocks
	})
}

// storedBlocks reads the values of the visible blocks fields as they are
// stored, with "" for the shared fields.
func (w *work) storedBlocks(
	ctx context.Context, t schema.ContentType, id uuid.UUID, states ...state,
) (map[state]map[string]values, error) {
	out := map[state]map[string]values{}
	names := make([]string, len(states))
	for i, s := range states {
		names[i], out[s] = string(s), map[string]values{}
	}
	read := func(table string, translated bool, languages []string) error {
		fields := slices.DeleteFunc(blocksFields(t), func(f schema.Field) bool { return f.Translated != translated })
		if len(fields) == 0 {
			return nil
		}
		ids := []uuid.UUID{id}
		return w.loadRows(ctx, table, fields, ids, names, languages, func(_ uuid.UUID, s state, locale string, v values) {
			out[s][locale] = v
		})
	}
	if err := read(t.Table(), false, nil); err != nil {
		return nil, err
	}
	return out, read(t.LanguageTable(), true, w.languages)
}

// sameBlocks tells if the two states have the same visible parts in all blocks
// fields. The column also has the hidden parts.
func (w *work) sameBlocks(ctx context.Context, t schema.ContentType, id uuid.UUID) (bool, error) {
	if len(blocksFields(t)) == 0 {
		return true, nil
	}
	stored, err := w.storedBlocks(ctx, t, id, draft, published)
	if err != nil {
		return false, err
	}
	for _, f := range blocksFields(t) {
		languages := []string{""}
		if f.Translated {
			languages = w.languages
		}
		for _, locale := range languages {
			a, b := stored[draft][locale][f.ID], stored[published][locale][f.ID]
			if !reflect.DeepEqual(a, b) && !reflect.DeepEqual(w.prune(a, live), w.prune(b, live)) {
				return false, nil
			}
		}
	}
	return true, nil
}

// status compares the draft with the published version.
func (w *work) status(ctx context.Context, t schema.ContentType, id uuid.UUID) (status string, err error) {
	err = w.tx.QueryRow(ctx, "SELECT CASE WHEN NOT EXISTS (SELECT FROM "+quote(t.Table())+
		" WHERE doc_id = @doc AND state = 'published') THEN '"+statusDraft+"' WHEN "+versionSQL(t, draft)+" = "+
		versionSQL(t, published)+" THEN '"+statusPublished+"' ELSE '"+statusChanged+"' END",
		noCache, w.versionArgs(t, id)).Scan(&status)
	if err == nil && status == statusPublished {
		var same bool
		if same, err = w.sameBlocks(ctx, t, id); err == nil && !same {
			status = statusChanged
		}
	}
	if err != nil {
		return "", fmt.Errorf("compare the draft: %w", err)
	}
	return status, nil
}

// hasRow tells if the entry has a row in the language table in the state, in
// one of the languages.
func (w *work) hasRow(
	ctx context.Context, t schema.ContentType, id uuid.UUID, s state, locales []string,
) (code string, err error) {
	err = w.tx.QueryRow(ctx, "SELECT locale FROM "+quote(t.LanguageTable())+
		" WHERE doc_id = @doc AND state = @state AND locale = ANY(@locales) ORDER BY locale LIMIT 1",
		noCache, pgx.NamedArgs{"doc": id, "state": string(s), "locales": locales}).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return code, err
}

// madeBefore tells if the user made the entry of the type with this ID before.
// The client sends the same ID again if the answer was lost. An ID that
// anything else uses is an error without facts about that entry.
func (w *work) madeBefore(ctx context.Context, id, user, typeID uuid.UUID) (bool, error) {
	doc, err := w.q.ReadDocument(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the entry: %w", err)
	}
	if doc.TypeID == nil || *doc.TypeID != typeID || doc.CreatedBy == nil || *doc.CreatedBy != user {
		return false, connect.NewError(connect.CodeAlreadyExists, "the ID is used already")
	}
	return true, nil
}

// create makes a new draft and gives its ID. given is the ID that the client
// made, or the nil UUID. A second request with the same ID changes nothing.
func (w *work) create(
	ctx context.Context, user, typeID, given uuid.UUID, in *cmsyv1.EntryVersion,
) (uuid.UUID, error) {
	none := uuid.Nil()
	t, ok := w.visibleType(typeID)
	if !ok {
		return none, rpcerr.NotFound("content type")
	}
	if t.Kind == schema.Single {
		if err := w.q.LockSingleType(ctx, t.ID.String()); err != nil {
			return none, fmt.Errorf("lock the content type: %w", err)
		}
	}
	id := given
	if id == none {
		id = uuid.NewV7()
	} else if made, err := w.madeBefore(ctx, id, user, t.ID); err != nil || made {
		// Before the checks of the values: the first request passed them.
		return id, err
	}
	c, problems, err := w.decodeChanges(t, in, nil, nil)
	if err != nil {
		return none, err
	}
	switch {
	case hasLanguages(t) && len(c.languages()) == 0:
		return none, rpcerr.Invalid("an entry of this type needs a language")
	case t.Translated() && !hasLanguages(t):
		// The row is there if a translated field is shown again.
		c.rows = append(c.rows, rowChange{locale: w.languages[0]})
	}
	if t.Kind == schema.Single {
		_, err := w.q.FirstEntry(ctx, t.ID)
		if err == nil {
			return none, rpcerr.About(connect.CodeAlreadyExists, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_EXISTS, t.Name,
				"this content type has its entry already")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return none, fmt.Errorf("find the entry: %w", err)
		}
	}
	missing, err := w.checkTargets(ctx, c)
	if err != nil {
		return none, err
	}
	if problems = append(problems, missing...); len(problems) > 0 {
		return none, invalidEntry(connect.CodeInvalidArgument, problems)
	}

	inserted, err := w.q.InsertDocument(ctx, tenantdb.InsertDocumentParams{ID: id, TypeID: t.ID, UserID: user})
	if err != nil {
		return none, fmt.Errorf("create the entry: %w", err)
	}
	if inserted == 0 {
		// The same request made it just now.
		made, err := w.madeBefore(ctx, id, user, t.ID)
		if err == nil && !made {
			err = errors.New("the entry with the ID is gone")
		}
		return id, err
	}
	_, err = execute(ctx, w.tx, "INSERT INTO "+quote(t.Table())+" (doc_id, state) VALUES (@doc, 'draft')",
		pgx.NamedArgs{"doc": id})
	if err != nil {
		return none, fmt.Errorf("create the entry: %w", err)
	}
	g, err := w.write(ctx, t, id, c)
	if err != nil {
		return none, err
	}
	return id, w.checkSize(ctx, t, id, g)
}

// save changes the draft. A save without a change writes nothing that counts:
// the revision and the review mark stay.
func (w *work) save(
	ctx context.Context, user uuid.UUID, editor bool, id uuid.UUID, revision int64,
	in *cmsyv1.EntryVersion, remove []string,
) error {
	doc, t, err := w.changedEntry(ctx, id, revision)
	if err != nil {
		return err
	}
	// The hidden parts of blocks stay, so the new values need the stored ones.
	stored, err := w.storedBlocks(ctx, t, id, draft)
	if err != nil {
		return fmt.Errorf("read the blocks: %w", err)
	}
	c, problems, err := w.decodeChanges(t, in, remove, stored[draft])
	if err != nil {
		return err
	}
	if len(remove) > 0 {
		code, err := w.hasRow(ctx, t, id, published, remove)
		if err != nil {
			return fmt.Errorf("find the published languages: %w", err)
		}
		if code != "" {
			return rpcerr.About(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_LOCALE_PUBLISHED, code,
				"unpublish the language before you remove it")
		}
	}
	missing, err := w.checkTargets(ctx, c)
	if err != nil {
		return err
	}
	if problems = append(problems, missing...); len(problems) > 0 {
		return invalidEntry(connect.CodeInvalidArgument, problems)
	}

	g, err := w.write(ctx, t, id, c)
	if err != nil {
		return err
	}
	if len(remove) > 0 {
		left, err := w.hasRow(ctx, t, id, draft, w.languages)
		if err != nil {
			return fmt.Errorf("find the languages: %w", err)
		}
		if left == "" {
			return rpcerr.Invalid("one language must stay")
		}
	}
	if !g.changed {
		return nil
	}
	if err := w.checkSize(ctx, t, id, g); err != nil {
		return err
	}
	status, err := w.status(ctx, t, id)
	if err != nil {
		return err
	}
	ready := doc.ReadyRevision
	// The mark of a draft that an editor corrects stays.
	if editor && ready != nil && *ready == doc.Revision {
		ready = new(doc.Revision + 1)
	}
	err = w.q.SaveDocument(ctx, tenantdb.SaveDocumentParams{
		ID: id, Revision: doc.Revision + 1, Status: status, ReadyRevision: ready, UserID: user,
	})
	if err != nil {
		return fmt.Errorf("save the entry: %w", err)
	}
	return nil
}
