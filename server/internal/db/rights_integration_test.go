//go:build integration

package db_test

import (
	"context"
	"errors"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

var update = flag.Bool("update", false, "write rights.txt again")

// The start check compares with the file rights.txt. A migration that changes a
// grant or a policy must also change the file.
func TestAccessRulesFile(t *testing.T) {
	// The other databases of the tests do not start with an old rights.txt.
	d := open(t, testenv.EmptyDatabase(t))
	if err := d.Migrate(t.Context()); err != nil && !*update {
		t.Fatalf("if a migration changed a rule, run this test with -update and read the difference: %v", err)
	}
	rules, err := d.PlatformRules(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(rules, "\n") + "\n"
	if *update {
		if err := os.WriteFile("rights.txt", []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile("rights.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("rights.txt is old. Run this test with -update and read the difference. Got:\n%s", got)
	}
}

// exec runs statements as the login role, which owns the objects.
func exec(t *testing.T, d *db.DB, statements ...string) {
	t.Helper()
	for _, statement := range statements {
		if _, err := d.OwnerPool().Exec(context.Background(), statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

// A damaged shared schema stops the start.
func TestStartRefusesMissingPlatformRules(t *testing.T) {
	for name, damage := range map[string]string{
		"policy":             "DROP POLICY tenant ON platform.users",
		"restrictive policy": "DROP POLICY never_logged_in ON platform.users",
		"row-level security": "ALTER TABLE platform.sessions DISABLE ROW LEVEL SECURITY",
		"forced security":    "ALTER TABLE platform.users NO FORCE ROW LEVEL SECURITY",
		"schema grant":       "REVOKE USAGE ON SCHEMA platform FROM cmsy_rt",
		"table grant":        "REVOKE SELECT ON platform.tenants FROM cmsy_deploy",
		"column grant":       "REVOKE UPDATE (role) ON platform.users FROM cmsy_rt",
		"queue policy":       "DROP POLICY tenant ON river.river_job",
		"queue grant":        "REVOKE INSERT ON river.river_job FROM cmsy_rt",
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t, testenv.Database(t))
			exec(t, d, damage)
			err := d.Migrate(t.Context())
			if err == nil || !strings.Contains(err.Error(), "access rules") || !strings.Contains(err.Error(), "docs/backup.md") {
				t.Errorf("Migrate = %v, want an error about the access rules", err)
			}
		})
	}
}

// A damaged tenant is offline, and the other tenants work.
func TestStartTakesDamagedTenantOffline(t *testing.T) {
	// $t is the damaged tenant and $o the other one.
	for name, damage := range map[string][]string{
		"schema grant":       {"REVOKE USAGE ON SCHEMA $t FROM $t"},
		"table grant":        {"REVOKE SELECT ON $t.documents FROM $t"},
		"default rights":     {"ALTER DEFAULT PRIVILEGES IN SCHEMA $t REVOKE ALL ON TABLES FROM $t"},
		"platform rights":    {"REVOKE cmsy_rt FROM $t"},
		"login role":         {"REVOKE $t FROM CURRENT_USER"},
		"member of a tenant": {"GRANT $o TO $t"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			url := testenv.Database(t)
			first := open(t, url)
			damaged, other := create(t, first, "damaged", "en"), create(t, first, "other", "en")
			replace := strings.NewReplacer("$t", schemaOf(damaged), "$o", schemaOf(other))
			for _, statement := range damage {
				exec(t, first, replace.Replace(statement))
			}

			d := open(t, url)
			if err := d.Migrate(ctx); err != nil {
				t.Fatalf("Migrate = %v", err)
			}
			err := d.CheckTenants(ctx)
			if !errors.Is(err, db.ErrTenantOffline) || !strings.HasSuffix(err.Error(), ": damaged") {
				t.Errorf("CheckTenants = %v, want only the damaged tenant", err)
			}
			noop := func(pgx.Tx) error { return nil }
			if err := d.InTenant(ctx, damaged, noop); !errors.Is(err, db.ErrTenantOffline) {
				t.Errorf("InTenant of the damaged tenant = %v", err)
			}
			err = d.InTenantSchema(ctx, damaged, func(pgx.Tx, int64) error { return nil })
			if !errors.Is(err, db.ErrTenantOffline) {
				t.Errorf("InTenantSchema of the damaged tenant = %v", err)
			}
			if err := d.InTenant(ctx, other, noop); err != nil {
				t.Errorf("InTenant of the other tenant = %v", err)
			}
		})
	}
}

// Objects that a person added, for example a view for reports, have another
// owner. They do not stop cmsy.
func TestStartWithExtraObjects(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	first := open(t, url)
	tenant := create(t, first, "acme", "en")
	testenv.Superuser(t, url,
		"CREATE VIEW platform.report AS SELECT slug FROM platform.tenants",
		"CREATE TABLE platform.notes (note text)",
		"CREATE VIEW river.report AS SELECT kind FROM river.river_job",
		"CREATE TABLE "+schemaOf(tenant)+".report AS SELECT id FROM "+schemaOf(tenant)+".documents",
		"CREATE SEQUENCE "+schemaOf(tenant)+".numbers",
	)

	d := open(t, url)
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("Migrate = %v", err)
	}
	if err := d.CheckTenants(ctx); err != nil {
		t.Errorf("CheckTenants = %v", err)
	}
}

// An extra object does not hide a missing object of cmsy, and each object of
// cmsy needs the right owner.
func TestStartChecksObjectsOfCMSY(t *testing.T) {
	for name, damage := range map[string]struct{ statement, want string }{
		"missing table": {"DROP TABLE river.river_migration", "missing: object river.river_migration"},
		"other owner":   {"ALTER TABLE platform.sessions OWNER TO postgres", "does not own platform.sessions"},
	} {
		t.Run(name, func(t *testing.T) {
			url := testenv.Database(t)
			d := open(t, url)
			testenv.Superuser(t, url, "CREATE TABLE platform.notes (note text)", damage.statement)
			err := d.Migrate(t.Context())
			if err == nil || !strings.Contains(err.Error(), damage.want) {
				t.Errorf("Migrate = %v, want %q", err, damage.want)
			}
		})
	}
}

// The start check knows the tables of a tenant schema by their names. A
// migration that adds a table must also add it to the list.
func TestTenantTableList(t *testing.T) {
	d := open(t, testenv.Database(t))
	tenant := create(t, d, "acme", "en")
	var got []string
	rows, err := d.OwnerPool().Query(t.Context(), `SELECT tablename FROM pg_tables
		WHERE schemaname = $1 AND tablename <> 'goose_db_version' ORDER BY 1`, "t_"+tenant.Key)
	if err == nil {
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil {
		t.Fatal(err)
	}
	if want := slices.Sorted(slices.Values(db.TenantTables)); !slices.Equal(got, want) {
		t.Errorf("tables = %v, the list has %v", got, want)
	}
}

// Texts of cmsy need UTF-8, also in the sort order of the content API.
func TestStartRefusesOtherEncodings(t *testing.T) {
	d, err := db.Open(t.Context(), testenv.DatabaseWithEncoding(t, "SQL_ASCII"))
	if err == nil {
		d.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "SQL_ASCII") || !strings.Contains(err.Error(), "UTF8") {
		t.Errorf("Open = %v, want an error about the encoding", err)
	}
}
