package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/migrations"
)

const (
	// Each schema has its own goose version table.
	versionTable     = "goose_db_version"
	platformSchema   = "platform"
	migrationWorkers = 4
)

// Migrate applies the platform migrations, removes tenants that were never
// complete, migrates each old tenant and then checks the access rules. A tenant
// that fails is logged and stays offline. More than one server can start at the
// same time.
func (d *DB) Migrate(ctx context.Context) error {
	return d.withLock(ctx, func() error {
		if err := d.checkLoginRole(ctx); err != nil {
			return err
		}
		if err := d.checkRestoredRoles(ctx); err != nil {
			return err
		}
		// The version table is in this schema, because the login role has no
		// right to create tables in "public".
		if _, err := d.owner.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+platformSchema); err != nil {
			return fmt.Errorf("create the schema platform: %w", err)
		}
		files, err := migrations.Platform()
		if err != nil {
			return err
		}
		if err := d.up(ctx, platformSchema, files, goose.WithGoMigrations(d.riverTables())); err != nil {
			return err
		}
		if err := d.removeAllUnfinished(ctx); err != nil {
			return err
		}
		if err := d.migrateTenants(ctx); err != nil {
			return err
		}
		return d.checkRights(ctx)
	})
}

// checkLoginRole gives a clear message for a database that is not set up right.
func (d *DB) checkLoginRole(ctx context.Context) error {
	var (
		role, database           string
		createRole, createSchema bool
	)
	err := d.owner.QueryRow(ctx, `SELECT rolname, current_database(), rolsuper OR rolcreaterole,
			has_database_privilege(current_database(), 'CREATE')
		FROM pg_roles WHERE rolname = current_user`).Scan(&role, &database, &createRole, &createSchema)
	if err != nil {
		return fmt.Errorf("check the database role: %w", err)
	}
	quotedRole, quotedDatabase := pgx.Identifier{role}.Sanitize(), pgx.Identifier{database}.Sanitize()
	if !createRole {
		return fmt.Errorf("the database role %s needs CREATEROLE. Run: ALTER ROLE %s CREATEROLE", quotedRole, quotedRole)
	}
	if !createSchema {
		return fmt.Errorf("the database role %s needs CREATE on the database. Run: GRANT CREATE ON DATABASE %s TO %s",
			quotedRole, quotedDatabase, quotedRole)
	}

	rows, err := d.owner.Query(ctx, `SELECT rolname FROM pg_roles
		WHERE rolname = ANY($1) AND NOT pg_has_role(oid, 'MEMBER WITH ADMIN OPTION')`,
		[]string{runtimeRole, deploymentRole, jobsRole})
	if err != nil {
		return fmt.Errorf("check the database roles: %w", err)
	}
	foreign, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("check the database roles: %w", err)
	}
	if len(foreign) > 0 {
		return fmt.Errorf("the role %s exists, but the database role %s cannot manage it. "+
			"Another cmsy installation uses this Postgres server (each installation needs its own), "+
			"or the roles were restored wrong. See docs/backup.md",
			foreign[0], quotedRole)
	}
	return nil
}

// withLock runs fn while no other process changes the schemas of this database.
// It uses a Postgres session lock.
func (d *DB) withLock(ctx context.Context, fn func() error) (err error) {
	// A separate sql.DB, so that the lock does not take a connection of the pool.
	sqlDB := stdlib.OpenDB(*d.owner.Config().ConnConfig)
	defer func() { err = errors.Join(err, sqlDB.Close()) }()

	// The lock is taken here and not by the goose provider, because the
	// provider creates its version table before it takes the lock.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
	if err != nil {
		return err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect for the schema lock: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if err := locker.SessionLock(ctx, conn); err != nil {
		return fmt.Errorf("take the schema lock: %w", err)
	}
	defer func() { err = errors.Join(err, locker.SessionUnlock(context.WithoutCancel(ctx), conn)) }()
	return fn()
}

// up applies the migrations of one schema.
func (d *DB) up(
	ctx context.Context, schema string, files fs.FS, options ...goose.ProviderOption,
) (err error) {
	cfg := d.owner.Config().ConnConfig
	cfg.RuntimeParams["search_path"] = pgx.Identifier{schema}.Sanitize()
	sqlDB := stdlib.OpenDB(*cfg)
	defer func() { err = errors.Join(err, sqlDB.Close()) }()

	options = append(options, goose.WithTableName(schema+"."+versionTable), goose.WithSlog(slog.Default()))
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files, options...)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		slog.InfoContext(ctx, "applied migration", "schema", schema, "file", r.Source.Path, "duration", r.Duration)
	}
	return nil
}

// migrateSchema applies the tenant migrations to one tenant schema.
func (d *DB) migrateSchema(ctx context.Context, schema string) error {
	if err := d.up(ctx, schema, d.tenantFiles); err != nil {
		return err
	}
	// The default rights of the schema also cover the table of goose.
	name := pgx.Identifier{schema}.Sanitize()
	_, err := d.owner.Exec(ctx, "REVOKE ALL ON "+name+"."+versionTable+" FROM "+name)
	if err != nil {
		return fmt.Errorf("protect the migration table: %w", err)
	}
	return nil
}

func (d *DB) removeAllUnfinished(ctx context.Context) error {
	tenants, err := platformdb.New(d.owner).ListUnfinishedTenants(ctx)
	if err != nil {
		return fmt.Errorf("find unfinished tenants: %w", err)
	}
	for _, t := range tenants {
		if err := d.removeUnfinished(ctx, t.ID); err != nil {
			slog.ErrorContext(ctx, "cannot remove a tenant that was never complete", "tenant", t.Key, "error", err)
			continue
		}
		slog.WarnContext(ctx, "removed a tenant that was never complete", "tenant", t.Key)
	}
	return nil
}

func (d *DB) migrateTenants(ctx context.Context) error {
	// Current tenants are not in the list, so they need no connection.
	tenants, err := platformdb.New(d.owner).ListOutdatedTenants(ctx, d.tenantVersion)
	if err != nil {
		return fmt.Errorf("find tenants to migrate: %w", err)
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, migrationWorkers)
	for _, t := range tenants {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := d.migrateTenant(ctx, t.ID, t.Key); err != nil {
				slog.ErrorContext(ctx, "tenant migration failed, the tenant stays offline", "tenant", t.Key, "error", err)
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

func (d *DB) migrateTenant(ctx context.Context, id uuid.UUID, key string) error {
	schema, err := schemaName(key)
	if err != nil {
		return err
	}
	// Another server can run already. It must not change this schema at the
	// same time. The lock is on its own connection, because the pool is small.
	conn, err := pgx.ConnectConfig(ctx, d.owner.Config().ConnConfig)
	if err != nil {
		return fmt.Errorf("connect for the schema lock: %w", err)
	}
	// The close also releases the lock.
	defer func() {
		if err := conn.Close(context.WithoutCancel(ctx)); err != nil {
			slog.WarnContext(ctx, "close the connection of the schema lock", "tenant", key, "error", err)
		}
	}()
	if _, err := conn.Exec(ctx, schemaLockSession, schemaLockName(key)); err != nil {
		return fmt.Errorf("lock the schema: %w", err)
	}
	if err := d.migrateSchema(ctx, schema); err != nil {
		return err
	}
	return platformdb.New(d.owner).SetTenantMigrationVersion(ctx, platformdb.SetTenantMigrationVersionParams{
		ID:               id,
		MigrationVersion: d.tenantVersion,
	})
}
