// The read path of the values of one entry.

package content

import (
	"context"
	"slices"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// values are JSON values by field ID. A field without a value is not in it.
type values map[uuid.UUID]any

// version is the draft or the published form of an entry, with the visible
// fields and languages only.
type version struct {
	shared values
	// locales has the translated fields of each language of the version.
	locales map[string]values
}

// entryVersions are the versions of one entry.
type entryVersions map[state]*version

// load reads the versions of an entry. A version that does not exist is not in
// the result.
func (w *work) load(ctx context.Context, t schema.ContentType, id uuid.UUID, states ...state) (entryVersions, error) {
	out, err := w.loadMany(ctx, t, []uuid.UUID{id}, w.languages, states...)
	if found, ok := out[id]; ok || err != nil {
		return found, err
	}
	return entryVersions{}, nil
}

// loadMany reads the versions of entries of one type, with the languages. The
// number of queries does not depend on the number of entries. An entry without a
// version is not in the result. t can have only a part of the fields.
func (w *work) loadMany(
	ctx context.Context, t schema.ContentType, ids []uuid.UUID, languages []string, states ...state,
) (map[uuid.UUID]entryVersions, error) {
	out := map[uuid.UUID]entryVersions{}
	if len(ids) == 0 {
		return out, nil
	}
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = string(s)
	}
	err := w.loadRows(ctx, t.Table(), visibleFields(t, false), ids, names, nil,
		func(id uuid.UUID, s state, _ string, v values) {
			if out[id] == nil {
				out[id] = entryVersions{}
			}
			out[id][s] = &version{shared: v, locales: map[string]values{}}
		})
	if err != nil {
		return nil, err
	}
	if hasLanguages(t) {
		err = w.loadRows(ctx, t.LanguageTable(), visibleFields(t, true), ids, names, languages,
			func(id uuid.UUID, s state, locale string, v values) {
				if found := out[id][s]; found != nil {
					found.locales[locale] = v
				}
			})
		if err != nil {
			return nil, err
		}
	}
	for _, entry := range out {
		for s, v := range entry {
			entry[s] = w.pruneVersion(t, v, shown)
		}
	}
	return out, w.loadLinks(ctx, t, ids, names, out)
}

// loadRows reads the columns of the fields from one table of a type. locales is
// nil for the table of the shared fields.
func (w *work) loadRows(
	ctx context.Context, table string, fields []schema.Field, ids []uuid.UUID, states, locales []string,
	add func(id uuid.UUID, s state, locale string, v values),
) error {
	const alias = sharedAlias
	columns := []any{goqu.T(alias).Col("doc_id"), goqu.T(alias).Col("state")}
	if locales != nil {
		columns = append(columns, goqu.T(alias).Col("locale"))
	} else {
		columns = append(columns, goqu.L("''::text"))
	}
	var read []schema.Field
	for _, f := range fields {
		if !f.Linked() {
			read = append(read, f)
			columns = append(columns, selectColumn(f, alias))
		}
	}
	ds := postgres.From(goqu.T(table).As(alias)).Select(columns...).Where(
		goqu.T(alias).Col("doc_id").In(ids),
		goqu.T(alias).Col("state").In(states),
	)
	if locales != nil {
		ds = ds.Where(goqu.T(alias).Col("locale").In(locales))
	}
	_, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (struct{}, error) {
		var (
			id           uuid.UUID
			name, locale string
			targets      = make([]any, len(read))
		)
		for i, f := range read {
			targets[i] = scanTarget(f)
		}
		if err := row.Scan(append([]any{&id, &name, &locale}, targets...)...); err != nil {
			return struct{}{}, err
		}
		v := values{}
		for i, f := range read {
			value, ok, err := jsonValue(targets[i])
			if err != nil {
				return struct{}{}, err
			}
			if ok {
				v[f.ID] = value
			}
		}
		add(id, state(name), locale, v)
		return struct{}{}, nil
	})
	return err
}

// loadLinks adds the targets of the fields with many targets.
func (w *work) loadLinks(
	ctx context.Context, t schema.ContentType, ids []uuid.UUID, states []string, out map[uuid.UUID]entryVersions,
) error {
	if !slices.ContainsFunc(t.Fields, func(f schema.Field) bool { return f.Linked() && !f.Hidden }) {
		return nil
	}
	ds := postgres.From("links").
		Select("source_id", "state", "field_id", goqu.COALESCE(goqu.C("locale"), ""),
			goqu.COALESCE(goqu.C("target_id"), goqu.C("target_asset"))).
		Where(goqu.C("source_id").In(ids), goqu.C("state").In(states), goqu.C("blocks_field_id").IsNull()).
		Order(goqu.C("source_id").Asc(), goqu.C("state").Asc(), goqu.C("field_id").Asc(), goqu.C("locale").Asc(),
			goqu.C("position").Asc())
	_, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (struct{}, error) {
		var (
			name, locale          string
			source, field, target uuid.UUID
		)
		if err := row.Scan(&source, &name, &field, &locale, &target); err != nil {
			return struct{}{}, err
		}
		f, ok := t.Field(field)
		v := out[source][state(name)]
		if !ok || f.Hidden || !f.Linked() || f.Translated != (locale != "") || v == nil {
			return struct{}{}, nil
		}
		into := v.shared
		if locale != "" {
			// A hidden language has no values here.
			into = v.locales[locale]
		}
		if into != nil {
			list, _ := into[f.ID].([]any)
			into[f.ID] = append(list, target.String())
		}
		return struct{}{}, nil
	})
	return err
}

// referencesOf gives the links of the visible fields of the versions.
func (c *catalog) referencesOf(t schema.ContentType, versions ...*version) []reference {
	var out []reference
	for _, v := range versions {
		if v == nil {
			continue
		}
		for _, f := range t.Fields {
			if f.Hidden {
				continue
			}
			out = append(out, c.references(f, v.shared[f.ID])...)
			for _, locale := range v.locales {
				out = append(out, c.references(f, locale[f.ID])...)
			}
		}
	}
	return out
}

// targets gives the entries that the values link to, by the ID of their type.
func (c *catalog) targets(t schema.ContentType, versions ...*version) map[uuid.UUID][]uuid.UUID {
	out := map[uuid.UUID][]uuid.UUID{}
	for _, r := range c.referencesOf(t, versions...) {
		if r.asset {
			continue
		}
		if to := r.field.Settings.Target; !slices.Contains(out[to], r.target) {
			out[to] = append(out[to], r.target)
		}
	}
	return out
}

// assetIDs gives the assets that the values have, each one time.
func (c *catalog) assetIDs(t schema.ContentType, versions ...*version) []uuid.UUID {
	var out []uuid.UUID
	for _, r := range c.referencesOf(t, versions...) {
		if r.asset {
			out = append(out, r.target)
		}
	}
	// The values of the languages have no order.
	slices.SortFunc(out, uuid.UUID.Compare)
	return slices.Compact(out)
}

// idsOf reads the ID or the list of IDs of a JSON value.
func idsOf(value any) []uuid.UUID {
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	var out []uuid.UUID
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			continue
		}
		if id, err := uuid.Parse(text); err == nil {
			out = append(out, id)
		}
	}
	return out
}
