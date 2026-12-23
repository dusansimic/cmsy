// Package db connects to Postgres and runs the migrations.
package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dusansimic/cmsy/server/internal/retry"
)

// minVersion is Postgres 18, in the format of server_version_num.
const minVersion = 180000

// Open makes a connection pool. It waits a limited time for Postgres to start
// and refuses a server that is too old.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid Postgres connection string")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create the Postgres pool: %w", err)
	}

	var version int
	err = retry.Do(ctx, "Postgres", func(ctx context.Context) error {
		return pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version)
	})
	if err == nil {
		err = checkVersion(version)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func checkVersion(num int) error {
	if num < minVersion {
		return fmt.Errorf("the server is Postgres %d.%d, but cmsy needs Postgres 18 or later", num/10000, num%10000)
	}
	return nil
}
