//go:build integration

package db_test

import (
	"testing"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestMigrateTwice(t *testing.T) {
	ctx := t.Context()
	pool, err := db.Open(ctx, testenv.EmptyDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var superuser bool
	if err := pool.QueryRow(ctx, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user").Scan(&superuser); err != nil {
		t.Fatal(err)
	}
	if superuser {
		t.Fatal("the test role must not be a superuser")
	}

	for range 2 {
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}

	var applied, locks int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM platform.goose_db_version WHERE version_id > 0`).Scan(&applied)
	if err != nil || applied != 1 {
		t.Errorf("applied migrations = %d, %v", applied, err)
	}
	err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&locks)
	if err != nil || locks != 0 {
		t.Errorf("advisory locks after migration = %d, %v", locks, err)
	}
}

func TestTemplateIsMigrated(t *testing.T) {
	pool, err := db.Open(t.Context(), testenv.Database(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var owner string
	err = pool.QueryRow(t.Context(),
		"SELECT nspowner::regrole::text FROM pg_namespace WHERE nspname = 'platform'").Scan(&owner)
	if err != nil || owner != "cmsy" {
		t.Errorf("owner of the schema platform = %q, %v", owner, err)
	}
}
