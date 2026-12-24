// Package db connects to Postgres, runs the migrations and keeps the tenants
// apart. Queries run through DB.InTenant or DB.InDeployment. No code outside
// this package gets a connection pool.
package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river"

	"github.com/dusansimic/cmsy/server/internal/retry"
	"github.com/dusansimic/cmsy/server/migrations"
)

const (
	// minVersion is Postgres 18, in the format of server_version_num.
	minVersion = 180000

	// runtimeRole and deploymentRole are also in the platform migrations.
	runtimeRole    = "cmsy_rt"
	deploymentRole = "cmsy_deploy"

	ownerConns = 4
	// minAppConns is the smallest app pool if the connection string does not set
	// its size.
	minAppConns = 10
)

// DB is the database of cmsy.
type DB struct {
	// owner connects as the login role. It is only for migrations and DDL.
	owner *pgxpool.Pool
	// app connects as the role cmsy_rt. It cannot connect before Migrate made
	// that role.
	app *pgxpool.Pool

	tenantFiles fs.FS
	// tenantVersion is the newest version in tenantFiles.
	tenantVersion int64
	// changes and work limit the connections that the schema of one tenant
	// holds, and reads those of the content API. See ChangeSchema,
	// InTenantSchema and ReadTenantSchema.
	changes, work, reads limiter
	// damaged has the keys of the tenants whose access rules are wrong. The
	// start check fills it.
	damaged sync.Map
	// inserter adds jobs to the queue.
	inserter *river.Client[pgx.Tx]
	// wake is for the dispatcher of the webhooks.
	wake chan struct{}
}

// Open makes the connection pools. It waits a limited time for Postgres to
// start. It refuses a server that is too old and a database that is not UTF-8.
func Open(ctx context.Context, databaseURL string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid Postgres connection string")
	}
	d := &DB{wake: make(chan struct{}, 1)}
	if d.inserter, err = newInserter(); err != nil {
		return nil, fmt.Errorf("create the job client: %w", err)
	}
	files, err := migrations.Tenant()
	if err != nil {
		return nil, err
	}
	if err := d.setTenantMigrations(files); err != nil {
		return nil, err
	}

	ownerCfg := cfg.Copy()
	ownerCfg.MaxConns, ownerCfg.MinConns, ownerCfg.MinIdleConns = ownerConns, 0, 0
	d.owner, err = pgxpool.NewWithConfig(ctx, ownerCfg)
	if err != nil {
		return nil, fmt.Errorf("create the Postgres pool: %w", err)
	}

	var (
		version  int
		encoding string
	)
	err = retry.Do(ctx, "Postgres", func(ctx context.Context) error {
		return d.owner.QueryRow(ctx, `SELECT current_setting('server_version_num')::int,
			current_setting('server_encoding')`).Scan(&version, &encoding)
	})
	if err == nil {
		err = checkVersion(version)
	}
	if err == nil {
		err = checkEncoding(encoding)
	}
	if err != nil {
		d.owner.Close()
		return nil, err
	}

	appCfg := cfg.Copy()
	appCfg.ConnConfig.RuntimeParams["role"] = runtimeRole
	setDefaults(appCfg.ConnConfig.RuntimeParams)
	appCfg.MaxConns = appConns(databaseURL, appCfg.MaxConns)
	// One change at a time, so that waiting changes of one tenant do not take all
	// owner connections. Other work can use half of the app pool.
	d.changes.size, d.work.size = 1, max(1, int(appCfg.MaxConns)/2)
	d.reads.size = readers(d.work.size)
	d.app, err = pgxpool.NewWithConfig(ctx, appCfg)
	if err != nil {
		d.owner.Close()
		return nil, fmt.Errorf("create the Postgres pool: %w", err)
	}
	return d, nil
}

// setDefaults sets the planner settings of the app pool that the connection
// string does not have. The queries of cmsy give few rows. For them a parallel
// plan or a compiled (JIT) one costs more time than it saves: with 10,000
// entries, sorted lists were two times slower with parallel plans.
func setDefaults(params map[string]string) {
	for name, value := range map[string]string{"jit": "off", "max_parallel_workers_per_gather": "0"} {
		if _, set := params[name]; !set {
			params[name] = value
		}
	}
}

// appConns is the size of the app pool. size is the size that pgxpool gives.
func appConns(databaseURL string, size int32) int32 {
	// pgxpool removes its own settings, pgx does not.
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return size
	}
	if _, set := cfg.RuntimeParams["pool_max_conns"]; set {
		return size
	}
	return max(size, minAppConns)
}

// Close releases the connections.
func (d *DB) Close() {
	d.app.Close()
	d.owner.Close()
}

// Ping checks that the application can reach Postgres.
func (d *DB) Ping(ctx context.Context) error {
	return d.app.Ping(ctx)
}

func (d *DB) setTenantMigrations(files fs.FS) error {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	var newest int64
	for _, name := range names {
		version, err := goose.NumericComponent(name)
		if err != nil {
			return fmt.Errorf("tenant migration %s: %w", name, err)
		}
		newest = max(newest, version)
	}
	if newest == 0 {
		return errors.New("there are no tenant migrations")
	}
	d.tenantFiles, d.tenantVersion = files, newest
	return nil
}

func checkEncoding(encoding string) error {
	if encoding != "UTF8" {
		return fmt.Errorf("the database has the encoding %s, but cmsy needs UTF8. "+
			"Make a new database with ENCODING 'UTF8' TEMPLATE template0", encoding)
	}
	return nil
}

func checkVersion(num int) error {
	if num < minVersion {
		return fmt.Errorf("the server is Postgres %d.%d, but cmsy needs Postgres 18 or later", num/10000, num%10000)
	}
	return nil
}
