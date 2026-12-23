package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

const (
	// jobsRole and riverSchema are also in the platform migrations. The job
	// queue River has its own schema and role.
	jobsRole    = "cmsy_jobs"
	riverSchema = "river"
	// riverMigration is the version of the platform migration that runs the
	// migrations of River up to riverVersion. A newer River needs a new platform
	// migration with a higher riverVersion.
	riverMigration = 6
	riverVersion   = 8

	jobsConns = 6
)

// FileDelay is how long the files of a deleted thing stay in S3.
const FileDelay = 7 * 24 * time.Hour

// TenantFilesArgs is the job that removes the files of a deleted tenant.
type TenantFilesArgs struct {
	Key string `json:"key"`
}

// Kind is the name of the job in the queue.
func (TenantFilesArgs) Kind() string { return "cmsy.tenant_files" }

// newInserter makes the client that only adds jobs. It needs no pool.
func newInserter() (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(nil), &river.Config{Schema: riverSchema})
}

// InsertJob adds a job in the transaction, so the job exists only if the change
// commits. In a transaction of a tenant, the arguments must have the field
// tenant_id with the ID of that tenant.
func (d *DB) InsertJob(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) error {
	if _, err := d.inserter.InsertTx(ctx, tx, args, opts); err != nil {
		return fmt.Errorf("add the job %s: %w", args.Kind(), err)
	}
	return nil
}

// NewJobClient makes a client that works on jobs. It has its own pool with the
// role of the workers. Call closePool after the client stopped.
func (d *DB) NewJobClient(
	ctx context.Context, cfg *river.Config,
) (client *river.Client[pgx.Tx], closePool func(), err error) {
	poolCfg := d.app.Config()
	poolCfg.ConnConfig.RuntimeParams["role"] = jobsRole
	poolCfg.MaxConns, poolCfg.MinConns, poolCfg.MinIdleConns = jobsConns, 0, 0
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, nil, fmt.Errorf("create the Postgres pool of the jobs: %w", err)
	}
	cfg.Schema = riverSchema
	client, err = river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("create the job client: %w", err)
	}
	return client, pool.Close, nil
}

// riverTables is the platform migration that makes the tables of River. River
// commits each of its migrations, so it cannot run in a transaction.
func (d *DB) riverTables() *goose.Migration {
	return goose.NewGoMigration(riverMigration, &goose.GoFunc{RunDB: func(ctx context.Context, _ *sql.DB) error {
		if _, err := d.owner.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+riverSchema); err != nil {
			return fmt.Errorf("create the schema river: %w", err)
		}
		migrator, err := rivermigrate.New(riverpgxv5.New(d.owner), &rivermigrate.Config{Schema: riverSchema})
		if err != nil {
			return err
		}
		_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, &rivermigrate.MigrateOpts{TargetVersion: riverVersion})
		return err
	}}, nil)
}
