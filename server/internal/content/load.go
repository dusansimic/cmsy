// The read path of the values of one entry.

package content

import (
	"context"
	"maps"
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

// load reads the versions of an entry. A version that does not exist is not in
// the result.
func (w *work) load(
	ctx context.Context, t schema.ContentType, id uuid.UUID, states ...state,
) (map[state]*version, error) {
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = string(s)
	}
	out := map[state]*version{}
	err := w.loadRows(ctx, t.Table(), visibleFields(t, false), id, names, nil, func(s state, _ string, v values) {
		out[s] = &version{shared: v, locales: map[string]values{}}
	})
	if err != nil {
		return nil, err
	}
	if hasLanguages(t) {
		err = w.loadRows(ctx, t.LanguageTable(), visibleFields(t, true), id, names, w.languages,
			func(s state, locale string, v values) {
				if out[s] != nil {
					out[s].locales[locale] = v
				}
			})
		if err != nil {
			return nil, err
		}
	}
	return out, w.loadLinks(ctx, t, id, names, out)
}

// loadRows reads the columns of the fields from one table of a type. locales is
// nil for the table of the shared fields.
func (w *work) loadRows(
	ctx context.Context, table string, fields []schema.Field, id uuid.UUID, states, locales []string,
	add func(s state, locale string, v values),
) error {
	const alias = sharedAlias
	columns := []any{goqu.T(alias).Col("state")}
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
		goqu.T(alias).Col("doc_id").Eq(id),
		goqu.T(alias).Col("state").In(states),
	)
	if locales != nil {
		ds = ds.Where(goqu.T(alias).Col("locale").In(locales))
	}
	_, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (struct{}, error) {
		var (
			name, locale string
			targets      = make([]any, len(read))
		)
		for i, f := range read {
			targets[i] = scanTarget(f)
		}
		if err := row.Scan(append([]any{&name, &locale}, targets...)...); err != nil {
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
		add(state(name), locale, v)
		return struct{}{}, nil
	})
	return err
}

// loadLinks adds the targets of the fields with many targets.
func (w *work) loadLinks(
	ctx context.Context, t schema.ContentType, id uuid.UUID, states []string, out map[state]*version,
) error {
	if !slices.ContainsFunc(t.Fields, func(f schema.Field) bool { return f.Linked() && !f.Hidden }) {
		return nil
	}
	ds := postgres.From("links").
		Select("state", "field_id", goqu.COALESCE(goqu.C("locale"), ""), goqu.COALESCE(goqu.C("target_id"), goqu.C("target_asset"))).
		Where(goqu.C("source_id").Eq(id), goqu.C("state").In(states)).
		Order(goqu.C("state").Asc(), goqu.C("field_id").Asc(), goqu.C("locale").Asc(), goqu.C("position").Asc())
	_, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (struct{}, error) {
		var (
			name, locale  string
			field, target uuid.UUID
		)
		if err := row.Scan(&name, &field, &locale, &target); err != nil {
			return struct{}{}, err
		}
		f, ok := t.Field(field)
		v := out[state(name)]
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

// targets gives the entries that the values link to, by the ID of their type.
func targets(t schema.ContentType, versions ...*version) map[uuid.UUID][]uuid.UUID {
	out := map[uuid.UUID][]uuid.UUID{}
	add := func(f schema.Field, value any) {
		list, ok := value.([]any)
		if !ok {
			list = []any{value}
		}
		for _, item := range list {
			text, ok := item.(string)
			if !ok {
				continue
			}
			id, err := uuid.Parse(text)
			if err == nil && !slices.Contains(out[f.Settings.Target], id) {
				out[f.Settings.Target] = append(out[f.Settings.Target], id)
			}
		}
	}
	for _, v := range versions {
		if v == nil {
			continue
		}
		for _, f := range t.Fields {
			if f.Kind != schema.Relation || f.Hidden {
				continue
			}
			add(f, v.shared[f.ID])
			for _, locale := range v.locales {
				add(f, locale[f.ID])
			}
		}
	}
	return out
}

// assetIDs gives the assets that the values have, each one time.
func assetIDs(t schema.ContentType, versions ...*version) []uuid.UUID {
	var out []uuid.UUID
	for _, v := range versions {
		if v == nil {
			continue
		}
		for _, f := range t.Fields {
			if f.Kind != schema.Media || f.Hidden {
				continue
			}
			for _, row := range append(slices.Collect(maps.Values(v.locales)), v.shared) {
				for _, id := range idsOf(row[f.ID]) {
					if !slices.Contains(out, id) {
						out = append(out, id)
					}
				}
			}
		}
	}
	// The values of the languages have no order.
	slices.SortFunc(out, uuid.UUID.Compare)
	return out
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
