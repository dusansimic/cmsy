// The transactions of the content API.

package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// readWait is how long a request of the content API waits for a free place.
	readWait = time.Second
	// readStatementTimeout is the longest run of one query of the content API.
	readStatementTimeout = "5s"
)

// readers gives the number of places of the content API for one tenant: a part
// of the places of work, so that the other pages of the tenant stay usable.
func readers(work int) int { return max(1, work*3/5) }

// ReadTenantSchema is InTenantSchema for the content API. It can use only some
// of the places of InTenantSchema, waits only a short time for one and limits
// the time of each statement. A request without a place gives ErrTenantBusy.
func (d *DB) ReadTenantSchema(ctx context.Context, tenant Tenant, fn func(tx pgx.Tx, schemaVersion int64) error) error {
	waiting, cancel := context.WithTimeout(ctx, readWait)
	defer cancel()
	release, err := d.reads.enter(waiting, tenant.ID)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return ErrTenantBusy
	}
	if err != nil {
		return err
	}
	defer release()
	return d.InTenantSchema(ctx, tenant, func(tx pgx.Tx, version int64) error {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '"+readStatementTimeout+"'"); err != nil {
			return fmt.Errorf("limit the time of statements: %w", err)
		}
		return fn(tx, version)
	})
}
