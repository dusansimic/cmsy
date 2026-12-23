package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

var (
	// ErrTenantNotFound means that there is no such tenant.
	ErrTenantNotFound = errors.New("tenant not found")
	// ErrTenantOffline means that the schema of the tenant does not have all
	// migrations.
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
	// migrations.
	Online bool
	Limits Limits
}

// Limits is how much the tenant can make.
type Limits struct {
	ContentTypes int32
	// Fields is the limit for each content type.
	Fields int32
}

func (d *DB) tenant(row platformdb.PlatformTenant) Tenant {
	return Tenant{
		ID:        row.ID,
		Key:       row.Key,
		Slug:      row.Slug,
		Name:      row.Name,
		CreatedAt: row.CreatedAt,
		Online:    row.MigrationVersion >= d.tenantVersion,
		Limits:    Limits{ContentTypes: row.MaxContentTypes, Fields: row.MaxFields},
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
	return pgx.BeginFunc(ctx, d.app, func(tx pgx.Tx) error {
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
		return fn(tx)
	})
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
