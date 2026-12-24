// The change feed of the content API.

package media

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/changefeed"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// recordChange puts the published entries that use the asset into the change
// feed, because they show another asset than before. It must be the last step
// that writes in the transaction.
func recordChange(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return changefeed.Record(ctx, tx, func() ([]changefeed.Entry, error) {
		types, err := schema.Load(ctx, tx)
		if err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, "SELECT DISTINCT d.type_id, d.id FROM ("+usedBy(types, listedAsset)+
			") u JOIN documents d ON d.id = u.doc_id"+
			" WHERE u.state = 'published' AND d.type_id IS NOT NULL ORDER BY d.id",
			noCache, pgx.NamedArgs{"assets": []uuid.UUID{id}})
		if err != nil {
			return nil, fmt.Errorf("find the entries of the asset: %w", err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[changefeed.Entry])
		if err != nil {
			return nil, fmt.Errorf("find the entries of the asset: %w", err)
		}
		return out, nil
	})
}
