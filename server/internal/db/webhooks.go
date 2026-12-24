package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

// WakeWebhooks tells the dispatcher of the webhooks in this process that there
// is new work. Without a dispatcher it does nothing. It can run before the
// transaction of the work commits.
func (d *DB) WakeWebhooks() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// WebhookWakes gets a value after WakeWebhooks.
func (d *DB) WebhookWakes() <-chan struct{} { return d.wake }

// WebhookWork finds the work of the webhooks of all tenants.
type WebhookWork func(ctx context.Context, now time.Time) ([]platformdb.FindWebhookWorkRow, error)

// OpenWebhookWork gives a WebhookWork with its own connection and the role of
// the jobs, which can read no address, secret or content. Call closePool after
// the last use.
func (d *DB) OpenWebhookWork(ctx context.Context) (work WebhookWork, closePool func(), err error) {
	cfg := d.app.Config()
	cfg.ConnConfig.RuntimeParams["role"] = jobsRole
	cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns = 1, 0, 0
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("create the Postgres pool of the webhooks: %w", err)
	}
	return platformdb.New(pool).FindWebhookWork, pool.Close, nil
}
