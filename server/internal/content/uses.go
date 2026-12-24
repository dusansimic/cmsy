// The entries that link to an entry.

package content

import (
	"context"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// use is one field of one entry that links to the entry.
type use struct {
	source uuid.UUID
	// typeID is nil for an entry of a deleted type.
	typeID               *uuid.UUID
	field                uuid.UUID
	inDraft, inPublished bool
}

// uses finds the other entries that link to the entry, in the draft or in the
// published version, also through hidden fields, hidden languages and hidden
// types. It returns at most limit of them, and the total.
func (w *work) uses(ctx context.Context, t schema.ContentType, id uuid.UUID, limit uint) ([]use, int64, error) {
	parts := w.linksTo(t, id)
	u := func(column string) any { return goqu.T("u").Col(column) }
	ds := postgres.From(parts.As("u")).
		Join(goqu.T("documents").As(documentAlias), goqu.On(goqu.T(documentAlias).Col("id").Eq(u("doc_id")))).
		Select(
			u("doc_id"), goqu.T(documentAlias).Col("type_id"), u("field_id"),
			goqu.L("bool_or(? = 'draft')", u("state")), goqu.L("bool_or(? = 'published')", u("state")),
			goqu.L("count(*) OVER ()"),
		).
		GroupBy(u("doc_id"), goqu.T(documentAlias).Col("type_id"), u("field_id")).
		Order(goqu.T("u").Col("doc_id").Asc(), goqu.T("u").Col("field_id").Asc()).
		Limit(limit)
	var total int64
	out, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (x use, err error) {
		err = row.Scan(&x.source, &x.typeID, &x.field, &x.inDraft, &x.inPublished, &total)
		return x, err
	})
	return out, total, err
}

// linksTo selects doc_id, field_id and state of each link of another entry to
// the entry, also through hidden fields, hidden languages and hidden types.
func (w *work) linksTo(t schema.ContentType, id uuid.UUID) *goqu.SelectDataset {
	// Relations with many targets, and relations inside blocks, whose use has the
	// blocks field of the entry. A link to an asset has no target_id.
	parts := postgres.From("links").
		Select(goqu.C("source_id").As("doc_id"), goqu.L("coalesce(blocks_field_id, field_id)").As("field_id"),
			goqu.C("state")).
		Where(goqu.C("target_id").Eq(id), goqu.C("source_id").Neq(id))
	// Relations with one target are columns of their types.
	for _, source := range w.types {
		// A block type has no table.
		if source.Kind == schema.Block {
			continue
		}
		for _, f := range source.Fields {
			if f.Kind != schema.Relation || f.Linked() || f.Settings.Target != t.ID {
				continue
			}
			table := source.Table()
			if f.Translated {
				table = source.LanguageTable()
			}
			parts = parts.UnionAll(postgres.From(table).
				Select(goqu.C("doc_id"), goqu.L("?::uuid", f.ID), goqu.C("state")).
				Where(goqu.C(f.Name).Eq(id), goqu.C("doc_id").Neq(id)))
		}
	}
	return parts
}

// fieldLabel finds the label of a field of any type.
func (w *work) fieldLabel(id uuid.UUID) string {
	for _, t := range w.types {
		if f, ok := t.Field(id); ok {
			return f.Label
		}
	}
	return ""
}
