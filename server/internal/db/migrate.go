package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/dusansimic/cmsy/server/migrations"
)

const versionTable = "platform.goose_db_version"

// Migrate applies the platform migrations. A Postgres session lock makes it
// safe to start more than one server at the same time.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (err error) {
	files, err := migrations.Platform()
	if err != nil {
		return err
	}
	// A separate sql.DB, so that the lock does not take a connection of the pool.
	sqlDB := stdlib.OpenDB(*pool.Config().ConnConfig)
	defer func() { err = errors.Join(err, sqlDB.Close()) }()

	// The lock is taken here and not by the goose provider, because the
	// provider creates its version table before it takes the lock.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
	if err != nil {
		return err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect for migrations: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if err := locker.SessionLock(ctx, conn); err != nil {
		return fmt.Errorf("lock for migrations: %w", err)
	}
	defer func() { err = errors.Join(err, locker.SessionUnlock(context.WithoutCancel(ctx), conn)) }()

	// The version table is in this schema, because the login role has no
	// right to create tables in "public".
	if _, err := conn.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS platform"); err != nil {
		return fmt.Errorf("create the schema platform: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, files,
		goose.WithTableName(versionTable), goose.WithSlog(slog.Default()))
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		slog.InfoContext(ctx, "applied migration", "file", r.Source.Path, "duration", r.Duration)
	}
	return nil
}
