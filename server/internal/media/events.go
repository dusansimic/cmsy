// The events of the webhooks.

package media

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/webhooks/outbox"
)

// announceChange tells the webhooks that the asset changed, if a published
// entry uses it.
func (l *Library) announceChange(ctx context.Context, tx pgx.Tx, tenant db.Tenant, id uuid.UUID) error {
	event := outbox.Event{Type: outbox.AssetChanged, Asset: &outbox.Asset{ID: id}}
	return outbox.EmitIf(ctx, tx, l.db, outbox.Tenant{ID: tenant.ID, Slug: tenant.Slug}, event,
		func() (bool, error) { return publishedUse(ctx, tx, id) })
}

// textsChange tells if setTexts with texts changes something.
func textsChange(ctx context.Context, tx pgx.Tx, id uuid.UUID, texts []*cmsyv1.AltText) (bool, error) {
	if len(texts) == 0 {
		return false, nil
	}
	codes := make([]string, len(texts))
	for i, t := range texts {
		codes[i] = t.GetLocale()
	}
	rows, err := tenantdb.New(tx).ListAssetTexts(ctx, tenantdb.ListAssetTextsParams{
		Ids: []uuid.UUID{id}, Locales: codes,
	})
	if err != nil {
		return false, fmt.Errorf("read the alternative texts: %w", err)
	}
	before := make(map[string]string, len(rows))
	for _, row := range rows {
		before[row.Locale] = row.Text
	}
	for _, t := range texts {
		// An empty text removes the row.
		after := t.GetText()
		if strings.TrimSpace(after) == "" {
			after = ""
		}
		if before[t.GetLocale()] != after {
			return true, nil
		}
	}
	return false, nil
}
