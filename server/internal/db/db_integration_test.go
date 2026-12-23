//go:build integration

package db_test

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/migrations"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// SQLSTATE codes.
const (
	refused        = "42501" // insufficient_privilege, also row-level security
	undefinedTable = "42P01"
	unknownSetting = "42704"
	invalidText    = "22P02"
	checkViolation = "23514"
)

func open(t *testing.T, url string) *db.DB {
	t.Helper()
	d, err := db.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// oneConnection limits the application pool to one connection.
func oneConnection(url string) string { return url + "&pool_max_conns=1" }

func create(t *testing.T, d *db.DB, slug, locale string) db.Tenant {
	t.Helper()
	tenant, err := d.CreateTenant(t.Context(), db.NewTenant{Slug: slug, Name: "Name of " + slug, DefaultLocale: locale})
	if err != nil {
		t.Fatal(err)
	}
	return tenant
}

// run executes one statement for the tenant.
func run(t *testing.T, d *db.DB, tenant db.Tenant, statement string, args ...any) error {
	t.Helper()
	return d.InTenant(t.Context(), tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), statement, args...)
		return err
	})
}

// values returns the first column of the rows of a query for the tenant.
func values(t *testing.T, d *db.DB, tenant db.Tenant, query string) []string {
	t.Helper()
	var out []string
	err := d.InTenant(t.Context(), tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(t.Context(), query)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

// one returns one value of a query as the login role.
func one[T any](t *testing.T, d *db.DB, query string, args ...any) T {
	t.Helper()
	var out T
	if err := d.OwnerPool().QueryRow(t.Context(), query, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

func wantCode(t *testing.T, what, code string, err error) {
	t.Helper()
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != code {
		t.Errorf("%s: error = %v, want SQLSTATE %s", what, err, code)
	}
}

// schemaOf returns the quoted schema name of a tenant.
func schemaOf(tenant db.Tenant) string { return pgx.Identifier{"t_" + tenant.Key}.Sanitize() }

// tenantObjects counts the tenant schemas of the database, the tenant roles of
// the server, and the tenant rows.
func tenantObjects(t *testing.T, d *db.DB) (schemas, roles, rows int) {
	t.Helper()
	return one[int](t, d, `SELECT count(*) FROM pg_namespace WHERE nspname LIKE 't\_%'`),
		one[int](t, d, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 't\_%'`),
		one[int](t, d, `SELECT count(*) FROM platform.tenants`)
}

// exists tells if the schema, the role and the row of a key are there.
func exists(t *testing.T, d *db.DB, key string) (schema, role, row bool) {
	t.Helper()
	return one[bool](t, d, `SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname = 't_' || $1)`, key),
		one[bool](t, d, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = 't_' || $1)`, key),
		one[bool](t, d, `SELECT EXISTS (SELECT FROM platform.tenants WHERE key = $1)`, key)
}

// tenantFiles returns the real tenant migrations and the extra files.
func tenantFiles(t *testing.T, extra map[string]string) fs.FS {
	t.Helper()
	files, err := migrations.Tenant()
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = &fstest.MapFile{Data: data}
	}
	for name, sql := range extra {
		out[name] = &fstest.MapFile{Data: []byte("-- +goose Up\n" + sql)}
	}
	return out
}

func TestMigrateTwice(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.EmptyDatabase(t))

	if one[bool](t, d, "SELECT rolsuper FROM pg_roles WHERE rolname = current_user") {
		t.Fatal("the test role must not be a superuser")
	}

	for range 2 {
		if err := d.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}

	files, err := migrations.Platform()
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	applied := one[int](t, d, `SELECT count(*) FROM platform.goose_db_version WHERE version_id > 0`)
	// The tables of River are a migration in Go.
	if applied != len(names)+1 {
		t.Errorf("applied migrations = %d, want %d", applied, len(names)+1)
	}
	locks := one[int](t, d, `SELECT count(*) FROM pg_locks
		WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
	if locks != 0 {
		t.Errorf("advisory locks after migration = %d", locks)
	}
}

func TestTemplateIsMigrated(t *testing.T) {
	d := open(t, testenv.Database(t))
	owner := one[string](t, d, "SELECT nspowner::regrole::text FROM pg_namespace WHERE nspname = 'platform'")
	if owner != "cmsy" {
		t.Errorf("owner of the schema platform = %q", owner)
	}
}

func TestStartChecks(t *testing.T) {
	// The roles of cmsy exist on the server after this, made by another login role.
	testenv.Database(t)

	tests := []struct {
		name        string
		attributes  string
		grantCreate bool
		want        string
	}{
		{"no CREATEROLE", "", true, "needs CREATEROLE"},
		{"no CREATE on the database", "CREATEROLE", false, "needs CREATE on the database"},
		{"another installation", "CREATEROLE", true, "Another cmsy installation"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d := open(t, testenv.EmptyDatabaseForNewRole(t, test.attributes, test.grantCreate))
			err := d.Migrate(t.Context())
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("Migrate = %v, want %q", err, test.want)
			}
			if one[bool](t, d, "SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname = 'platform')") {
				t.Error("the check did not come before the migrations")
			}
		})
	}
}
