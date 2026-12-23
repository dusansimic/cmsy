//go:build integration

package db_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

var withNotes = map[string]string{"00099_notes.sql": "CREATE TABLE notes (body text NOT NULL);"}

// newer is a server that has one more tenant migration.
func newer(t *testing.T, url string) *db.DB {
	t.Helper()
	d := open(t, url)
	if err := d.SetTenantMigrations(tenantFiles(t, withNotes)); err != nil {
		t.Fatal(err)
	}
	return d
}

func online(t *testing.T, d *db.DB, slug string) bool {
	t.Helper()
	tenant, err := d.TenantBySlug(t.Context(), slug)
	if err != nil {
		t.Fatal(err)
	}
	err = d.InTenant(t.Context(), tenant, func(pgx.Tx) error { return nil })
	if err != nil && !errors.Is(err, db.ErrTenantOffline) {
		t.Fatal(err)
	}
	if tenant.Online != (err == nil) {
		t.Errorf("%s: Online = %v, but InTenant = %v", slug, tenant.Online, err)
	}
	return err == nil
}

func TestNewMigrationReachesOldTenants(t *testing.T) {
	url := testenv.Database(t)
	old := open(t, url)
	a, b := create(t, old, "a", "en"), create(t, old, "b", "en")

	d := newer(t, url)
	if online(t, d, "a") {
		t.Error("an old tenant is online before the migration")
	}
	if err := d.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, tenant := range []db.Tenant{a, b, create(t, d, "c", "en")} {
		if !online(t, d, tenant.Slug) {
			t.Fatalf("%s is offline", tenant.Slug)
		}
		// The new table has the rights of the schema.
		for _, statement := range []string{
			"INSERT INTO notes VALUES ('x')", "SELECT * FROM notes", "UPDATE notes SET body = 'y'", "DELETE FROM notes",
		} {
			if err := run(t, d, tenant, statement); err != nil {
				t.Errorf("%s: %v", statement, err)
			}
		}
		wantCode(t, "goose table", refused, run(t, d, tenant, "DELETE FROM goose_db_version"))
	}
	// An older server keeps a newer tenant online.
	if !online(t, old, "a") {
		t.Error("the older server sees the tenant as offline")
	}
}

func TestBrokenTenantStaysOffline(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	old := open(t, url)
	a := create(t, old, "a", "en")
	create(t, old, "b", "en")
	// The new migration cannot make its table in the schema of a.
	if _, err := old.OwnerPool().Exec(ctx, "CREATE TABLE "+schemaOf(a)+".notes (other int)"); err != nil {
		t.Fatal(err)
	}

	d := newer(t, url)
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("one broken tenant stopped the start: %v", err)
	}
	if online(t, d, "a") || !online(t, d, "b") {
		t.Error("want a offline and b online")
	}
	if err := d.CheckTenants(ctx); !errors.Is(err, db.ErrTenantOffline) || !strings.HasSuffix(err.Error(), ": a") {
		t.Errorf("CheckTenants = %v, want only a", err)
	}

	if _, err := old.OwnerPool().Exec(ctx, "DROP TABLE "+schemaOf(a)+".notes"); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if !online(t, d, "a") {
		t.Error("a is offline after the repair")
	}
	if err := d.CheckTenants(ctx); err != nil {
		t.Errorf("CheckTenants after the repair = %v", err)
	}
}

func TestTwoStartsMigrateAtTheSameTime(t *testing.T) {
	url := testenv.Database(t)
	old := open(t, url)
	slugs := []string{"a", "b", "c", "d", "e", "f"}
	for _, slug := range slugs {
		create(t, old, slug, "en")
	}

	servers := []*db.DB{newer(t, url), newer(t, url)}
	errs := make([]error, len(servers))
	var wg sync.WaitGroup
	for i, d := range servers {
		wg.Go(func() { errs[i] = d.Migrate(t.Context()) })
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	for _, slug := range slugs {
		if !online(t, servers[0], slug) {
			t.Errorf("%s is offline", slug)
			continue
		}
		tenant, err := servers[0].TenantBySlug(t.Context(), slug)
		if err != nil {
			t.Fatal(err)
		}
		applied := one[int](t, old, "SELECT count(*) FROM "+schemaOf(tenant)+".goose_db_version WHERE version_id = 99")
		if applied != 1 {
			t.Errorf("%s: migration 99 applied %d times", slug, applied)
		}
	}
}
