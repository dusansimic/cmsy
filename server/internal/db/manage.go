package db

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// NewTenant is the input of CreateTenant.
type NewTenant struct {
	Slug          string
	Name          string
	DefaultLocale string
	// DefaultLocaleName is the name of that language. Empty means the code.
	DefaultLocaleName string
}

// CreateTenant makes the row, the role and the schema of a new tenant. The
// tenant is online only when all of it is complete. After an error nothing is
// left.
func (d *DB) CreateTenant(ctx context.Context, in NewTenant) (Tenant, error) {
	if err := in.validate(); err != nil {
		return Tenant{}, err
	}
	var tenant Tenant
	err := d.withLock(ctx, func() error {
		row, err := d.startTenant(ctx, in)
		if err != nil {
			return err
		}
		tenant, err = d.finishTenant(ctx, row, in.DefaultLocale, in.DefaultLocaleName)
		if err != nil {
			return errors.Join(err, d.removeUnfinished(context.WithoutCancel(ctx), row.ID))
		}
		return nil
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("create the tenant: %w", err)
	}
	return tenant, nil
}

// startTenant commits the row, the role and the empty schema. The migration
// version of the row is 0, so the next start removes it after a crash.
func (d *DB) startTenant(ctx context.Context, in NewTenant) (platformdb.PlatformTenant, error) {
	var row platformdb.PlatformTenant
	err := pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
		var err error
		row, err = platformdb.New(tx).InsertTenant(ctx, platformdb.InsertTenantParams{
			Key:  strings.ToLower(rand.Text()[:keyLength]),
			Slug: in.Slug,
			Name: in.Name,
		})
		if isSlugTaken(err) {
			return ErrSlugTaken
		}
		if err != nil {
			return err
		}
		schema, err := schemaName(row.Key)
		if err != nil {
			return err
		}
		name := pgx.Identifier{schema}.Sanitize()
		return execAll(ctx, tx,
			"CREATE ROLE "+name+" NOLOGIN",
			"GRANT "+runtimeRole+" TO "+name+" WITH INHERIT TRUE, SET FALSE",
			// The login role can switch to the tenant, but does not get its rights.
			"GRANT "+name+" TO CURRENT_USER WITH INHERIT FALSE, SET TRUE",
			"CREATE SCHEMA "+name,
			"GRANT USAGE ON SCHEMA "+name+" TO "+name,
			"ALTER DEFAULT PRIVILEGES IN SCHEMA "+name+" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO "+name,
		)
	})
	return row, err
}

// finishTenant migrates the schema and puts the tenant online.
func (d *DB) finishTenant(
	ctx context.Context, row platformdb.PlatformTenant, locale, localeName string,
) (Tenant, error) {
	schema, err := schemaName(row.Key)
	if err != nil {
		return Tenant{}, err
	}
	if err := d.migrateSchema(ctx, schema); err != nil {
		return Tenant{}, err
	}
	err = pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+pgx.Identifier{schema}.Sanitize()); err != nil {
			return err
		}
		err := tenantdb.New(tx).InsertLocale(ctx, tenantdb.InsertLocaleParams{
			Code:      locale,
			Name:      cmp.Or(localeName, locale),
			IsDefault: true,
		})
		if err != nil {
			return fmt.Errorf("add the default locale: %w", err)
		}
		err = platformdb.New(tx).SetTenantMigrationVersion(ctx, platformdb.SetTenantMigrationVersionParams{
			ID:               row.ID,
			MigrationVersion: d.tenantVersion,
		})
		if err != nil {
			return err
		}
		return addDeploymentEvent(ctx, tx, &row.ID, "tenant.created", map[string]string{
			"key": row.Key, "slug": row.Slug, "name": row.Name,
		})
	})
	if err != nil {
		return Tenant{}, err
	}
	row.MigrationVersion = d.tenantVersion
	return d.tenant(row), nil
}

// UpdateTenant changes the name and the slug of a tenant. The key does not
// change, so the data and the sessions stay.
func (d *DB) UpdateTenant(ctx context.Context, id uuid.UUID, slug, name string) (Tenant, error) {
	if err := validateTenant(slug, name); err != nil {
		return Tenant{}, err
	}
	var tenant Tenant
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		row, err := platformdb.New(tx).UpdateTenant(ctx, platformdb.UpdateTenantParams{
			ID:   id,
			Slug: slug,
			Name: name,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if isSlugTaken(err) {
			return ErrSlugTaken
		}
		if err != nil {
			return err
		}
		tenant = d.tenant(row)
		return AddAuditEvent(ctx, tx, &row.ID, "tenant.renamed", map[string]string{
			"slug": row.Slug, "name": row.Name,
		})
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("update the tenant: %w", err)
	}
	return tenant, nil
}

// SetTenantLimits changes the limits of a tenant. A limit below the current
// number only stops new things.
func (d *DB) SetTenantLimits(ctx context.Context, id uuid.UUID, limits Limits) (Tenant, error) {
	var tenant Tenant
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		row, err := platformdb.New(tx).SetTenantLimits(ctx, platformdb.SetTenantLimitsParams{
			ID:              id,
			MaxContentTypes: limits.ContentTypes,
			MaxFields:       limits.Fields,
			MaxBlockTypes:   limits.BlockTypes,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if err != nil {
			return err
		}
		tenant = d.tenant(row)
		return AddAuditEvent(ctx, tx, &row.ID, "tenant.limits_changed", map[string]string{
			"max_content_types": strconv.Itoa(int(limits.ContentTypes)),
			"max_fields":        strconv.Itoa(int(limits.Fields)),
			"max_block_types":   strconv.Itoa(int(limits.BlockTypes)),
		})
	})
	if err != nil {
		return Tenant{}, fmt.Errorf("set the limits: %w", err)
	}
	return tenant, nil
}

// CountTenantTables counts the tables in the schemas of all tenants.
func (d *DB) CountTenantTables(ctx context.Context) (int64, error) {
	var count int64
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		var err error
		count, err = platformdb.New(tx).CountTenantTables(ctx)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("count the tables: %w", err)
	}
	return count, nil
}

// DeleteTenant removes the schema, the role and all rows of a tenant. It first
// takes the tenant offline, and then removes it in parts. It returns
// ErrTenantBusy if other work uses the schema. If the first step did not
// commit, nothing changed. After it the tenant stays offline, and the next call
// or the next start removes the rest.
func (d *DB) DeleteTenant(ctx context.Context, id uuid.UUID) error {
	err := d.withLock(ctx, func() error {
		if err := d.takeOffline(ctx, id); err != nil {
			return err
		}
		// The deletion is decided. A client that goes away does not stop it.
		return d.removeUnfinished(context.WithoutCancel(ctx), id)
	})
	if isLockError(err) {
		err = fmt.Errorf("%w: %w", ErrTenantBusy, err)
	}
	if err != nil {
		return fmt.Errorf("delete the tenant: %w", err)
	}
	return nil
}

// takeOffline sets the migration version of the tenant to 0, when no work with
// its content types and entries runs. From then on no request of the tenant
// works, and the tenant is like one that was never complete.
func (d *DB) takeOffline(ctx context.Context, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
		if err := setLockTimeout(ctx, tx); err != nil {
			return err
		}
		q := platformdb.New(tx)
		row, err := q.GetTenant(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, schemaLock, schemaLockName(row.Key)); err != nil {
			return fmt.Errorf("lock the schema: %w", err)
		}
		if err := q.SetTenantMigrationVersion(ctx, platformdb.SetTenantMigrationVersionParams{ID: id}); err != nil {
			return err
		}
		// The rows of the tenant go away, so this is an event of the deployment.
		return addDeploymentEvent(ctx, tx, nil, "tenant.deleted", map[string]string{
			"key": row.Key, "slug": row.Slug, "name": row.Name,
		})
	})
}

// removeUnfinished removes a tenant with the migration version 0: it was never
// complete, or its deletion started. It does nothing for other tenants.
func (d *DB) removeUnfinished(ctx context.Context, id uuid.UUID) error {
	err := d.dropTypeTables(ctx, id)
	if err == nil {
		err = pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
			if err := setLockTimeout(ctx, tx); err != nil {
				return err
			}
			key, err := platformdb.New(tx).DeleteUnfinishedTenant(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			// The files stay for a while, then the job removes them.
			opts := &river.InsertOpts{ScheduledAt: time.Now().Add(FileDelay)}
			if err := d.InsertJob(ctx, tx, TenantFilesArgs{Key: key}, opts); err != nil {
				return err
			}
			return dropSchema(ctx, tx, key)
		})
	}
	if err != nil {
		return fmt.Errorf("remove the unfinished tenant: %w", err)
	}
	return nil
}

// dropTypeTables removes the tables of the content types of an unfinished
// tenant. One transaction for all of them can need more locks than Postgres
// has. A table with many relation fields needs thousands, so each table has its
// own transaction.
func (d *DB) dropTypeTables(ctx context.Context, id uuid.UUID) error {
	key, err := platformdb.New(d.owner).GetUnfinishedTenant(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	schema, err := schemaName(key)
	if err != nil {
		return err
	}
	// The language tables first, because they point to the other tables.
	rows, err := d.owner.Query(ctx,
		"SELECT tablename::text FROM pg_tables WHERE schemaname = $1 AND tablename ~ '^[cl]_' ORDER BY 1 DESC", schema)
	if err != nil {
		return fmt.Errorf("find the tables: %w", err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("find the tables: %w", err)
	}
	for _, table := range tables {
		err := pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
			if err := setLockTimeout(ctx, tx); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{schema, table}.Sanitize()+" CASCADE")
			return err
		})
		if err != nil {
			return fmt.Errorf("drop the table %s: %w", table, err)
		}
	}
	return nil
}

func isSlugTaken(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.ConstraintName == "tenants_slug_key"
}

// setLockTimeout limits the wait for objects that other work uses.
func setLockTimeout(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '3s'")
	return err
}

func isLockError(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	// lock_not_available and deadlock_detected.
	return ok && (pgErr.Code == "55P03" || pgErr.Code == "40P01")
}

// dropSchema removes the schema and the role of a tenant.
func dropSchema(ctx context.Context, tx pgx.Tx, key string) error {
	schema, err := schemaName(key)
	if err != nil {
		return err
	}
	name := pgx.Identifier{schema}.Sanitize()
	return execAll(ctx, tx,
		"DROP SCHEMA IF EXISTS "+name+" CASCADE",
		"DROP ROLE IF EXISTS "+name,
	)
}

// addDeploymentEvent writes to the audit log. It switches the transaction to the
// deployment role, because forced row-level security also stops the owner. So
// call it last.
func addDeploymentEvent(ctx context.Context, tx pgx.Tx, tenantID *uuid.UUID, action string, details map[string]string) error {
	if err := setDeploymentRole(ctx, tx); err != nil {
		return err
	}
	return AddAuditEvent(ctx, tx, tenantID, action, details)
}

func execAll(ctx context.Context, tx pgx.Tx, statements ...string) error {
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}
