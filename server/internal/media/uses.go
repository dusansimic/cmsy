// Where assets are used: the media columns of the content types and the table
// links, which also has the pictures of rich texts and blocks, in drafts and
// published versions, also in hidden fields and types.

package media

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// Dynamic queries are described each time. The same text can have other column
// types in another tenant or after a change, so pgx must not cache them.
const noCache = pgx.QueryExecModeDescribeExec

// Conditions of usedBy on the column with the asset.
const (
	anyAsset    = "IS NOT NULL"
	listedAsset = "= ANY(@assets::uuid[])"
	thisAsset   = "= x.id"
)

// usedBy selects asset_id, doc_id, field_id and state of each use, in one
// query. match is the condition on the column with the asset.
func usedBy(types []schema.ContentType, match string) string {
	condition := func(column string) string { return column + " " + match }
	// For a picture inside a block, the field is the blocks field of the entry.
	parts := []string{"SELECT target_asset AS asset_id, source_id AS doc_id, " +
		"coalesce(blocks_field_id, field_id) AS field_id, state FROM links WHERE " + condition("target_asset")}
	for _, t := range types {
		// A block type has no table.
		if t.Kind == schema.Block {
			continue
		}
		for _, f := range t.Fields {
			if f.Kind != schema.Media || f.Linked() {
				continue
			}
			table := t.Table()
			if f.Translated {
				table = t.LanguageTable()
			}
			column := pgx.Identifier{f.Name}.Sanitize()
			// The ID of a field comes from the database.
			parts = append(parts, "SELECT "+column+", doc_id, '"+f.ID.String()+"'::uuid, state FROM "+
				pgx.Identifier{table}.Sanitize()+" WHERE "+condition(column))
		}
	}
	return strings.Join(parts, " UNION ALL ")
}

// inUse gives the assets of ids that an entry uses.
func inUse(ctx context.Context, tx pgx.Tx, types []schema.ContentType, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	// One index search for each asset, which stops at the first use. A query of
	// all uses of all the assets takes 20 times as long.
	rows, err := tx.Query(ctx, "SELECT x.id FROM unnest(@assets::uuid[]) x(id) WHERE EXISTS ("+
		usedBy(types, thisAsset)+")", noCache, pgx.NamedArgs{"assets": ids})
	if err != nil {
		return nil, fmt.Errorf("find the uses of the assets: %w", err)
	}
	var id uuid.UUID
	_, err = pgx.ForEachRow(rows, []any{&id}, func() error {
		out[id] = true
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find the uses of the assets: %w", err)
	}
	return out, nil
}

// usedIn tells if an entry uses the asset.
func usedIn(ctx context.Context, tx pgx.Tx, id uuid.UUID) (bool, error) {
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return false, err
	}
	used, err := inUse(ctx, tx, types, []uuid.UUID{id})
	return used[id], err
}

// publishedUse tells if a published entry uses the asset.
func publishedUse(ctx context.Context, tx pgx.Tx, id uuid.UUID) (used bool, err error) {
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return false, err
	}
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM ("+usedBy(types, listedAsset)+
		") u WHERE u.state = 'published')", noCache, pgx.NamedArgs{"assets": []uuid.UUID{id}}).Scan(&used)
	if err != nil {
		return false, fmt.Errorf("find the published uses of the asset: %w", err)
	}
	return used, nil
}

// Use is one field of one entry that has the asset.
type Use struct {
	Entry uuid.UUID
	// Type is nil for an entry of a deleted type.
	Type                 *uuid.UUID
	Field                uuid.UUID
	InDraft, InPublished bool
}

// Uses finds the uses of the asset. It returns at most limit of them, and the
// total.
func Uses(
	ctx context.Context, tx pgx.Tx, types []schema.ContentType, id uuid.UUID, limit int,
) ([]Use, int64, error) {
	rows, err := tx.Query(ctx, `SELECT u.doc_id, d.type_id, u.field_id,
	bool_or(u.state = 'draft'), bool_or(u.state = 'published'), count(*) OVER ()
	FROM (`+usedBy(types, listedAsset)+`) u JOIN documents d ON d.id = u.doc_id
	GROUP BY u.doc_id, d.type_id, u.field_id ORDER BY u.doc_id, u.field_id LIMIT @limit`,
		noCache, pgx.NamedArgs{"assets": []uuid.UUID{id}, "limit": limit})
	if err != nil {
		return nil, 0, fmt.Errorf("find the uses of the asset: %w", err)
	}
	var total int64
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (u Use, err error) {
		err = row.Scan(&u.Entry, &u.Type, &u.Field, &u.InDraft, &u.InPublished, &total)
		return u, err
	})
	if err != nil {
		return nil, 0, fmt.Errorf("find the uses of the asset: %w", err)
	}
	return out, total, nil
}
