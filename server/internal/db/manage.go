package db

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// NewTenant is the input of CreateTenant.
type NewTenant struct {
	Slug          string
	Name          string
	DefaultLocale string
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
		tenant, err = d.finishTenant(ctx, row, in.DefaultLocale)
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
func (d *DB) finishTenant(ctx context.Context, row platformdb.PlatformTenant, locale string) (Tenant, error) {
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
			Name:      locale,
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

// DeleteTenant removes the schema, the role and all rows of a tenant. It changes
// nothing and returns ErrTenantBusy if other work uses the schema.
func (d *DB) DeleteTenant(ctx context.Context, id uuid.UUID) error {
	err := d.withLock(ctx, func() error {
		return pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
			if err := setLockTimeout(ctx, tx); err != nil {
				return err
			}
			row, err := platformdb.New(tx).DeleteTenant(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrTenantNotFound
			}
			if err != nil {
				return err
			}
			if err := dropSchema(ctx, tx, row.Key); err != nil {
				return err
			}
			// The rows of the tenant are gone, so this is an event of the deployment.
			return addDeploymentEvent(ctx, tx, nil, "tenant.deleted", map[string]string{
				"key": row.Key, "slug": row.Slug, "name": row.Name,
			})
		})
	})
	if isLockError(err) {
		err = fmt.Errorf("%w: %w", ErrTenantBusy, err)
	}
	if err != nil {
		return fmt.Errorf("delete the tenant: %w", err)
	}
	return nil
}

// removeUnfinished removes a tenant that was never online. It does nothing for
// other tenants.
func (d *DB) removeUnfinished(ctx context.Context, id uuid.UUID) error {
	err := pgx.BeginFunc(ctx, d.owner, func(tx pgx.Tx) error {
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
		return dropSchema(ctx, tx, key)
	})
	if err != nil {
		return fmt.Errorf("remove the unfinished tenant: %w", err)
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
