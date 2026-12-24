//go:build integration

package db

import (
	"context"
	"io/fs"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"
)

// These functions are only for the integration tests.

func (d *DB) OwnerPool() *pgxpool.Pool { return d.owner }

func (d *DB) AppPool() *pgxpool.Pool { return d.app }

func (d *DB) SetTenantMigrations(files fs.FS) error { return d.setTenantMigrations(files) }

// StartTenant does only the first step of CreateTenant, like a crash after it.
func (d *DB) StartTenant(ctx context.Context, in NewTenant) (uuid.UUID, string, error) {
	row, err := d.startTenant(ctx, in)
	return row.ID, row.Key, err
}

// PlatformRules returns the access rules that the start check reads.
func (d *DB) PlatformRules(ctx context.Context) ([]string, error) {
	return d.stringRows(ctx, platformRulesQuery, fixedRoles, []string{platformSchema, riverSchema})
}
