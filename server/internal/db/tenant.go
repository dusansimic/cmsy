package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

var (
	// ErrTenantNotFound means that there is no such tenant.
	ErrTenantNotFound = errors.New("tenant not found")
	// ErrTenantOffline means that the schema of the tenant does not have all
	// migrations, or that its access rules are wrong.
	ErrTenantOffline = errors.New("tenant is offline")
	// ErrTenantBusy means that other work uses the schema of the tenant.
	ErrTenantBusy = errors.New("the tenant is in use, try again later")
	// ErrSlugTaken means that another tenant has the slug.
	ErrSlugTaken = errors.New("a tenant with this slug exists already")
	// ErrInvalidTenant means that the input for a new tenant is wrong.
	ErrInvalidTenant = errors.New("invalid tenant")
)

// Tenant is one tenant of the installation.
type Tenant struct {
	ID        uuid.UUID
	Key       string
	Slug      string
	Name      string
	CreatedAt time.Time
	// Online is false while the schema of the tenant does not have all
	// migrations, or if the start check found wrong access rules.
	Online bool
	Limits Limits
}

// Limits is how much the tenant can make.
type Limits struct {
	ContentTypes int32
	// Fields is the limit for each content type and each block type.
	Fields int32
	// BlockTypes do not count for ContentTypes.
	BlockTypes int32
}

func (d *DB) tenant(row platformdb.PlatformTenant) Tenant {
	return Tenant{
		ID:        row.ID,
		Key:       row.Key,
		Slug:      row.Slug,
		Name:      row.Name,
		CreatedAt: row.CreatedAt,
		Online:    row.MigrationVersion >= d.tenantVersion && !d.isDamaged(row.Key),
		Limits:    Limits{ContentTypes: row.MaxContentTypes, Fields: row.MaxFields, BlockTypes: row.MaxBlockTypes},
	}
}

// TenantBySlug returns the tenant with the slug.
func (d *DB) TenantBySlug(ctx context.Context, slug string) (Tenant, error) {
	row, err := platformdb.New(d.app).GetTenantBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrTenantNotFound
	}
	if err != nil {
		return Tenant{}, fmt.Errorf("find the tenant: %w", err)
	}
	return d.tenant(row), nil
}

// TenantByID returns the tenant with the ID.
func (d *DB) TenantByID(ctx context.Context, id uuid.UUID) (Tenant, error) {
	row, err := platformdb.New(d.app).GetTenant(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrTenantNotFound
	}
	if err != nil {
		return Tenant{}, fmt.Errorf("find the tenant: %w", err)
	}
	return d.tenant(row), nil
}

// TenantByKey returns the tenant with the key.
func (d *DB) TenantByKey(ctx context.Context, key string) (Tenant, error) {
	// The key can come from an address, with any bytes.
	if !keyPattern.MatchString(key) {
		return Tenant{}, ErrTenantNotFound
	}
	row, err := platformdb.New(d.app).GetTenantByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, ErrTenantNotFound
	}
	if err != nil {
		return Tenant{}, fmt.Errorf("find the tenant: %w", err)
	}
	return d.tenant(row), nil
}

// ListTenants returns all tenants, for the deployment admin.
func (d *DB) ListTenants(ctx context.Context) ([]Tenant, error) {
	var tenants []Tenant
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		rows, err := platformdb.New(tx).ListTenants(ctx)
		for _, row := range rows {
			tenants = append(tenants, d.tenant(row))
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("list the tenants: %w", err)
	}
	return tenants, nil
}

// CheckTenants returns ErrTenantOffline with the slugs if a tenant is offline.
func (d *DB) CheckTenants(ctx context.Context) error {
	tenants, err := d.ListTenants(ctx)
	if err != nil {
		return err
	}
	var offline []string
	for _, tenant := range tenants {
		if !tenant.Online {
			offline = append(offline, tenant.Slug)
		}
	}
	if len(offline) > 0 {
		return fmt.Errorf("%w: %s", ErrTenantOffline, strings.Join(offline, ", "))
	}
	return nil
}

// InTenant runs fn in one transaction that can use only the data of the tenant.
// An error from fn rolls the transaction back.
func (d *DB) InTenant(ctx context.Context, tenant Tenant, fn func(pgx.Tx) error) error {
	schema, err := schemaName(tenant.Key)
	if err != nil {
		return ErrTenantNotFound
	}
	if d.isDamaged(tenant.Key) {
		return ErrTenantOffline
	}
	return d.inEntered(ctx, schema, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// All settings are local to the transaction.
		row, err := platformdb.New(tx).EnterTenant(ctx, platformdb.EnterTenantParams{
			SchemaName: schema,
			ID:         tenant.ID,
			Key:        tenant.Key,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTenantNotFound
		}
		if err != nil {
			return fmt.Errorf("enter the tenant %s: %w", tenant.Key, err)
		}
		if row.MigrationVersion < d.tenantVersion {
			return ErrTenantOffline
		}
		return nil
	}, fn)
}

// enterTries is how many connections can refuse the role of a tenant before the
// error stays.
const enterTries = 3

// inEntered runs fn in one transaction of the app pool, after enter switched it
// to the role of the tenant with the schema.
//
// If a role changes while Postgres builds the list of the roles that a
// connection can use, Postgres keeps the old list (roles_is_member_of in
// acl.c). That connection refuses a new tenant until the next change of a role.
// So cmsy closes it and takes another one. fn did not run then.
func (d *DB) inEntered(
	ctx context.Context, schema string, options pgx.TxOptions, enter, fn func(pgx.Tx) error,
) error {
	for try := 1; ; try++ {
		refused := false
		err := pgx.BeginTxFunc(ctx, d.app, options, func(tx pgx.Tx) error {
			if err := enter(tx); err != nil {
				if refused = isRoleRefused(err, schema); refused {
					// The pool removes a closed connection.
					_ = tx.Conn().Close(ctx)
				}
				return err
			}
			return fn(tx)
		})
		if !refused || try == enterTries {
			return err
		}
		slog.DebugContext(ctx, "a connection refused the role of the tenant, try another one", "schema", schema, "try", try)
	}
}

// isRoleRefused tells if the error is "permission denied to set role". The
// language of the message depends on Postgres, but the name is always in it.
func isRoleRefused(err error, role string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	// insufficient_privilege.
	return ok && pgErr.Code == "42501" && strings.Contains(pgErr.Message, role)
}

// InDeployment runs fn in one transaction for the deployment admin. It can use
// all rows of the schema "platform" and no tenant schema.
func (d *DB) InDeployment(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.app, func(tx pgx.Tx) error {
		if err := setDeploymentRole(ctx, tx); err != nil {
			return err
		}
		return fn(tx)
	})
}

func setDeploymentRole(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+deploymentRole); err != nil {
		return fmt.Errorf("switch to the deployment role: %w", err)
	}
	return nil
}
