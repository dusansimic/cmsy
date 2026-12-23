//go:build integration

package db_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

// contentStatements reads and writes the content table of a tenant schema.
func contentStatements(tenant db.Tenant) map[string]string {
	table := schemaOf(tenant) + ".locales"
	return map[string]string{
		"select": "SELECT code FROM " + table,
		"insert": "INSERT INTO " + table + " (code, name) VALUES ('fr', 'French')",
		"update": "UPDATE " + table + " SET name = 'changed'",
		"delete": "DELETE FROM " + table,
	}
}

const localeRows = "SELECT code || ' ' || name FROM locales ORDER BY code"

func TestTenantCannotUseAnotherSchema(t *testing.T) {
	d := open(t, testenv.Database(t))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "sr")

	for what, statement := range contentStatements(b) {
		wantCode(t, what, refused, run(t, d, a, statement))
	}

	// Without a schema name, the statements use only the own schema.
	if err := run(t, d, a, "UPDATE locales SET name = 'English'"); err != nil {
		t.Fatal(err)
	}
	if got := values(t, d, a, localeRows); !slices.Equal(got, []string{"en English"}) {
		t.Errorf("locales of a = %v", got)
	}
	if got := values(t, d, b, localeRows); !slices.Equal(got, []string{"sr sr"}) {
		t.Errorf("locales of b = %v", got)
	}
}

func TestTenantCannotUseAnotherPlatformRow(t *testing.T) {
	d := open(t, testenv.Database(t))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	const insert = "INSERT INTO platform.audit_log (tenant_id, action) VALUES ($1, 'test')"
	const owners = "SELECT DISTINCT tenant_id::text FROM platform.audit_log"

	if err := run(t, d, a, insert, a.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "insert for b", refused, run(t, d, a, insert, b.ID))
	wantCode(t, "insert for the deployment", refused, run(t, d, a, insert, nil))
	for _, tenant := range []db.Tenant{a, b} {
		if got := values(t, d, tenant, owners); !slices.Equal(got, []string{tenant.ID.String()}) {
			t.Errorf("tenant %s sees the rows of %v", tenant.Slug, got)
		}
	}

	// The audit log is append-only, and a tenant cannot change the tenant list.
	for what, statement := range map[string]string{
		"update audit_log":   "UPDATE platform.audit_log SET action = 'changed'",
		"delete audit_log":   "DELETE FROM platform.audit_log",
		"truncate audit_log": "TRUNCATE platform.audit_log",
		"insert tenants":     "INSERT INTO platform.tenants (key, slug, name) VALUES ('aaaaaaaaaa', 'c', 'c')",
		"update tenants":     "UPDATE platform.tenants SET name = 'changed'",
		"delete tenants":     "DELETE FROM platform.tenants",
		"read goose":         "SELECT * FROM platform.goose_db_version",
	} {
		wantCode(t, what, refused, run(t, d, a, statement))
	}
}

func TestForgottenTenantStepFails(t *testing.T) {
	ctx := t.Context()
	d := open(t, oneConnection(testenv.Database(t)))
	pool := d.AppPool()
	const read = "SELECT count(*) FROM platform.audit_log"
	const write = "INSERT INTO platform.audit_log (tenant_id, action) VALUES (uuidv7(), 'test')"
	exec := func(statement string) error {
		_, err := pool.Exec(ctx, statement)
		return err
	}

	// A new connection has never had a tenant. The table is empty here.
	wantCode(t, "read an empty table", unknownSetting, exec(read))
	wantCode(t, "write", unknownSetting, exec(write))

	// After a tenant transaction the setting is an empty string.
	tenant := create(t, d, "a", "en")
	if got := values(t, d, tenant, "SELECT code FROM locales"); len(got) != 1 {
		t.Fatalf("locales = %v", got)
	}
	wantCode(t, "read after a tenant", invalidText, exec(read))
	wantCode(t, "write after a tenant", invalidText, exec(write))
	// Postgres plans the policy before it checks the rights, so the error is the
	// same. TestTenantCannotUseAnotherPlatformRow checks the rights.
	wantCode(t, "update", invalidText, exec("UPDATE platform.audit_log SET action = 'changed'"))
	wantCode(t, "delete", invalidText, exec("DELETE FROM platform.audit_log"))

	wantCode(t, "content without a schema name", undefinedTable, exec("SELECT code FROM locales"))
	for what, statement := range contentStatements(tenant) {
		wantCode(t, what, refused, exec(statement))
	}
}

func TestDeploymentCannotReadContent(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a, _ := create(t, d, "a", "en"), create(t, d, "b", "en")
	exec := func(statement string) error {
		return d.InDeployment(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, statement)
			return err
		})
	}

	for what, statement := range contentStatements(a) {
		wantCode(t, what, refused, exec(statement))
	}
	wantCode(t, "goose table", refused, exec("SELECT * FROM "+schemaOf(a)+".goose_db_version"))
	wantCode(t, "update audit_log", refused, exec("UPDATE platform.audit_log SET action = 'changed'"))
	wantCode(t, "delete audit_log", refused, exec("DELETE FROM platform.audit_log"))

	// It sees all platform rows.
	var tenants int
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO platform.audit_log (action) VALUES ('test')"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT count(DISTINCT tenant_id) FROM platform.audit_log").Scan(&tenants)
	})
	if err != nil || tenants != 2 {
		t.Errorf("tenants in the audit log = %d, %v", tenants, err)
	}
}

// pgx caches prepared statements by their text, and search_path and the role
// change between tenants.
func TestStatementCacheKeepsTenantsApart(t *testing.T) {
	ctx := t.Context()
	d := open(t, oneConnection(testenv.Database(t)))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "sr")

	var first uint32
	// Postgres can use a generic plan after five executions.
	for i := range 20 {
		tenant, want := a, "en"
		if i%2 == 1 {
			tenant, want = b, "sr"
		}
		err := d.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			pid := tx.Conn().PgConn().PID()
			if first == 0 {
				first = pid
			}
			if pid != first {
				t.Errorf("round %d used another connection", i)
			}
			var code, owner string
			if err := tx.QueryRow(ctx, "SELECT code FROM locales").Scan(&code); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, "SELECT string_agg(DISTINCT tenant_id::text, ',') FROM platform.audit_log").Scan(&owner)
			if err != nil {
				return err
			}
			if code != want || owner != tenant.ID.String() {
				t.Errorf("round %d: tenant %s got %q and rows of %s", i, tenant.Slug, code, owner)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestConnectionIsCleanAfterATransaction(t *testing.T) {
	ctx := t.Context()
	d := open(t, oneConnection(testenv.Database(t)))
	tenant := create(t, d, "a", "en")

	type state struct {
		role, tenant, path string
		pid                uint32
	}
	read := func() state {
		t.Helper()
		var s state
		err := d.AppPool().QueryRow(ctx, `SELECT current_user, coalesce(current_setting('app.tenant_id', true), ''),
			current_setting('search_path'), pg_backend_pid()`).Scan(&s.role, &s.tenant, &s.path, &s.pid)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := read()
	if before.role != "cmsy_rt" || before.tenant != "" {
		t.Fatalf("new connection = %+v", before)
	}

	failed := errors.New("failed")
	inside := func(end func() error) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			var role string
			if err := tx.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil {
				return err
			}
			if role == "cmsy_rt" {
				t.Errorf("the role did not change")
			}
			return end()
		}
	}
	ends := map[string]struct {
		end  func() error
		want error
	}{
		"commit": {func() error { return nil }, nil},
		"error":  {func() error { return failed }, failed},
		"panic":  {func() error { panic(failed) }, failed},
	}
	transactions := map[string]func(func(pgx.Tx) error) error{
		"tenant":     func(fn func(pgx.Tx) error) error { return d.InTenant(ctx, tenant, fn) },
		"deployment": func(fn func(pgx.Tx) error) error { return d.InDeployment(ctx, fn) },
	}
	for kind, transaction := range transactions {
		for how, test := range ends {
			err := func() (err error) {
				defer func() {
					if value := recover(); value != nil {
						err, _ = value.(error)
					}
				}()
				return transaction(inside(test.end))
			}()
			if !errors.Is(err, test.want) {
				t.Errorf("%s %s: error = %v", kind, how, err)
			}
			if after := read(); after != before {
				t.Errorf("%s %s: connection = %+v, want %+v", kind, how, after, before)
			}
		}
	}
}

func TestTenantRoleCannotChangeItsSchema(t *testing.T) {
	d := open(t, testenv.Database(t))
	a := create(t, d, "a", "en")
	goose := schemaOf(a) + ".goose_db_version"

	for what, statement := range map[string]string{
		"create table":   "CREATE TABLE extra (id int)",
		"create schema":  "CREATE SCHEMA extra",
		"alter table":    "ALTER TABLE locales ADD COLUMN extra int",
		"drop table":     "DROP TABLE locales",
		"truncate":       "TRUNCATE locales",
		"read goose":     "SELECT * FROM " + goose,
		"insert goose":   "INSERT INTO " + goose + " (version_id, is_applied) VALUES (99, true)",
		"update goose":   "UPDATE " + goose + " SET version_id = 99",
		"delete goose":   "DELETE FROM " + goose,
		"create in path": "CREATE TABLE public.extra (id int)",
	} {
		wantCode(t, what, refused, run(t, d, a, statement))
	}
	wantCode(t, "bad language code", checkViolation,
		run(t, d, a, "INSERT INTO locales (code, name) VALUES ('en_US', 'x')"))
}

// These checks of the catalog are for the tables and rights of later phases too.
func TestCatalog(t *testing.T) {
	d := open(t, testenv.Database(t))
	create(t, d, "a", "en")
	list := func(query string) []string {
		t.Helper()
		rows, err := d.OwnerPool().Query(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	unprotected := list(`SELECT relname FROM pg_class
		WHERE relnamespace = 'platform'::regnamespace AND relkind IN ('r', 'p')
			AND relname NOT IN ('tenants', 'goose_db_version')
			AND NOT (relrowsecurity AND relforcerowsecurity)`)
	if len(unprotected) > 0 {
		t.Errorf("platform tables without forced row-level security: %v", unprotected)
	}

	rights := list(`SELECT r || ' on ' || n.nspname
		FROM pg_namespace n, unnest(ARRAY['cmsy_rt', 'cmsy_deploy']) r
		WHERE n.nspname LIKE 't\_%' AND (
			has_schema_privilege(r, n.oid, 'USAGE, CREATE')
			OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace = n.oid AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
				AND (has_table_privilege(r, c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN')
					OR has_any_column_privilege(r, c.oid, 'SELECT, INSERT, UPDATE, REFERENCES'))))`)
	if len(rights) > 0 {
		t.Errorf("rights on tenant schemas: %v", rights)
	}

	inherited := list(`SELECT a.roleid::regrole::text FROM pg_auth_members a JOIN pg_roles m ON m.oid = a.member
		WHERE m.rolname = current_user AND a.inherit_option`)
	if len(inherited) > 0 {
		t.Errorf("the login role inherits the rights of %v", inherited)
	}
}
