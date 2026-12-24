package db

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/webhooks/outbox"
)

// Each tenant has one Postgres advisory lock for its schema. A change of the
// schema takes it exclusive, work with entries takes it shared. The argument of
// the queries is schemaLockName.
const (
	schemaLock       = "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))"
	schemaLockShared = "SELECT pg_advisory_xact_lock_shared(hashtextextended($1, 0))"
	// schemaLockSession stays until the connection is closed.
	schemaLockSession = "SELECT pg_advisory_lock(hashtextextended($1, 0))"
)

func schemaLockName(key string) string { return "cmsy.schema:" + key }

// schemaTimeout is the longest wait for a lock of a tenant schema.
const schemaTimeout = 3 * time.Second

// SchemaEvent is the audit event of a change of a tenant schema.
type SchemaEvent struct {
	Action  string
	Details map[string]string
}

// ChangeSchema runs fn in one transaction that can change the schema of the
// tenant. It uses the login role, which owns the tables. While fn runs, no
// other change of the schema and no InTenantSchema of the tenant runs. The
// schema version goes up, the event goes to the audit log of the tenant, and the
// webhooks get the event schema.changed.
// An error from fn rolls all of it back. ErrTenantBusy means that a lock was
// not free in time.
//
// It does not take the lock of the migrations, so tenants do not wait for each
// other. The order of the locks is: advisory lock of the tenant, row of the
// tenant, tables. A deletion of the tenant takes the row and then the tables.
func (d *DB) ChangeSchema(ctx context.Context, tenant Tenant, fn func(pgx.Tx, Tenant) (SchemaEvent, error)) error {
	schema, err := schemaName(tenant.Key)
	if err != nil {
		return ErrTenantNotFound
	}
	if d.isDamaged(tenant.Key) {
		return ErrTenantOffline
	}
	release, err := d.changes.enter(ctx, tenant.ID)
	if err != nil {
		return err
	}
	defer release()

	err = d.commitChange(ctx, func(tx pgx.Tx) error {
		if err := setLockTimeout(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, schemaLock, schemaLockName(tenant.Key)); err != nil {
			return fmt.Errorf("lock the schema: %w", err)
		}
		row, err := platformdb.New(tx).LockTenantSchema(ctx, platformdb.LockTenantSchemaParams{
			ID: tenant.ID, Key: tenant.Key,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the tenant: %w", err)
		}
		// An older server does not know the schema of a newer tenant.
		if row.MigrationVersion != d.tenantVersion {
			return ErrTenantOffline
		}
		if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+pgx.Identifier{schema}.Sanitize()); err != nil {
			return err
		}
		event, err := fn(tx, d.tenant(row))
		if err != nil {
			return err
		}
		if err := platformdb.New(tx).NextSchemaVersion(ctx, row.ID); err != nil {
			return fmt.Errorf("raise the schema version: %w", err)
		}
		if err := addDeploymentEvent(ctx, tx, &row.ID, event.Action, event.Details); err != nil {
			return err
		}
		// Here the transaction has the deployment role. The owner of the tables
		// sees no webhook.
		changed := outbox.Event{Type: outbox.SchemaChanged}
		return outbox.Emit(ctx, tx, d, outbox.Tenant{ID: row.ID, Slug: row.Slug}, changed)
	})
	if isLockError(err) {
		err = fmt.Errorf("%w: %w", ErrTenantBusy, err)
	}
	return err
}

// commitChange is like pgx.BeginTxFunc, but the end of ctx does not stop a
// commit that started. So an error always means that nothing changed.
func (d *DB) commitChange(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := d.owner.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	// It does nothing after the commit.
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit(context.WithoutCancel(ctx))
}

// limiter lets at most size callers of one tenant work at the same time.
type limiter struct {
	size int
	// slots has a channel for each tenant ID.
	slots sync.Map
}

// enter waits for a free slot, so that the caller does not hold a connection
// while it waits. Call release at the end of the work.
func (l *limiter) enter(ctx context.Context, tenantID uuid.UUID) (release func(), err error) {
	value, _ := l.slots.LoadOrStore(tenantID, make(chan struct{}, l.size))
	slots := value.(chan struct{})
	timeout := time.NewTimer(schemaTimeout)
	defer timeout.Stop()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-timeout.C:
		return nil, ErrTenantBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// enterSchema is EnterTenant with the schema version.
const enterSchema = `SELECT migration_version, schema_version,
	set_config('role', $1::text, true),
	set_config('app.tenant_id', id::text, true),
	set_config('search_path', $1::text, true)
FROM platform.tenants
WHERE id = $2 AND key = $3`

// InTenantSchema is like InTenant, but the schema of the tenant cannot change
// until fn returns. schemaVersion is the version of that schema. All work with
// content types and entries uses it. A lock that is not free in time gives
// ErrTenantBusy. One tenant can use only a part of the connections for it, so
// fn must not call InTenantSchema again.
func (d *DB) InTenantSchema(ctx context.Context, tenant Tenant, fn func(tx pgx.Tx, schemaVersion int64) error) error {
	schema, err := schemaName(tenant.Key)
	if err != nil {
		return ErrTenantNotFound
	}
	if d.isDamaged(tenant.Key) {
		return ErrTenantOffline
	}
	release, err := d.work.enter(ctx, tenant.ID)
	if err != nil {
		return err
	}
	defer release()
	options := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	var version int64
	err = d.inEntered(ctx, schema, options, func(tx pgx.Tx) error {
		var migration int64
		// One round trip, but each statement has its own snapshot. So the
		// version is read after the lock is taken.
		batch := &pgx.Batch{}
		batch.Queue("SET LOCAL lock_timeout = '3s'")
		batch.Queue(schemaLockShared, schemaLockName(tenant.Key))
		batch.Queue(enterSchema, schema, tenant.ID, tenant.Key).QueryRow(func(row pgx.Row) error {
			var role, tenantID, path string
			return row.Scan(&migration, &version, &role, &tenantID, &path)
		})
		err := tx.SendBatch(ctx, batch).Close()
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if err != nil {
			return fmt.Errorf("enter the tenant %s: %w", tenant.Key, err)
		}
		if migration < d.tenantVersion {
			return ErrTenantOffline
		}
		return nil
	}, func(tx pgx.Tx) error { return fn(tx, version) })
	if isLockError(err) {
		err = fmt.Errorf("%w: %w", ErrTenantBusy, err)
	}
	return err
}
