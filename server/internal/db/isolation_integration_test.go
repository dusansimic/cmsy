//go:build integration

package db_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"uuid"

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
	if got := values(t, d, a, localeRows); !slices.Equal(got, []string{"en en"}) {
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

// The database keeps users, links and sessions apart, also if a query forgets
// its tenant condition.
func TestAccountTables(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	deployment := func(statement string, args ...any) error {
		return d.InDeployment(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, statement, args...)
			return err
		})
	}
	const insertUser = `INSERT INTO platform.users (id, tenant_id, email, name, role, status)
		VALUES ($1, $2, $3, 'x', $4, 'active')`
	userA, userB, root := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	for _, args := range [][]any{
		{userA, a.ID, "x@example.com", "admin"},
		{userB, b.ID, "x@example.com", "writer"},
		{root, nil, "x@example.com", "deployment_admin"},
	} {
		if err := deployment(insertUser, args...); err != nil {
			t.Fatal(err)
		}
	}

	const insertSession = `INSERT INTO platform.sessions
		(token_hash, tenant_id, user_id, created_at, last_used_at, expires_at, user_agent, ip)
		VALUES (sha256(uuidv7()::text::bytea), $1, $2, now(), now(), now(), '', '')`
	const insertReset = `INSERT INTO platform.invites (purpose, tenant_id, user_id, token_hash, created_at, expires_at)
		VALUES ('password_reset', $1, $2, sha256(uuidv7()::text::bytea), now(), now())`
	if err := run(t, d, a, insertSession, a.ID, userA); err != nil {
		t.Fatal(err)
	}

	// A row cannot point to a user of another tenant or of the deployment.
	const foreignKey = "23503"
	for what, err := range map[string]error{
		"session of b's user":                 run(t, d, a, insertSession, a.ID, userB),
		"reset of b's user":                   run(t, d, a, insertReset, a.ID, userB),
		"deployment session of a tenant user": deployment(insertSession, nil, userA),
		"deployment reset of a tenant user":   deployment(insertReset, nil, userA),
		"tenant session of the admin":         deployment(insertSession, a.ID, root),
	} {
		wantCode(t, what, foreignKey, err)
	}
	wantCode(t, "a user in b", refused, run(t, d, a, insertUser, uuid.NewV7(), b.ID, "y@example.com", "writer"))
	wantCode(t, "a deployment admin", refused,
		run(t, d, a, insertUser, uuid.NewV7(), nil, "y@example.com", "deployment_admin"))
	wantCode(t, "a session in b", refused, run(t, d, a, insertSession, b.ID, userB))
	wantCode(t, "a second deployment admin", "23505",
		deployment(insertUser, uuid.NewV7(), nil, "y@example.com", "deployment_admin"))
	wantCode(t, "the same email", "23505", run(t, d, a, insertUser, uuid.NewV7(), a.ID, "x@example.com", "writer"))

	if got := values(t, d, a, "SELECT id::text FROM platform.users"); !slices.Equal(got, []string{userA.String()}) {
		t.Errorf("a sees the users %v", got)
	}
	for what, statement := range map[string]string{
		"move a user":    "UPDATE platform.users SET tenant_id = NULL",
		"change session": "UPDATE platform.sessions SET expires_at = now()",
	} {
		wantCode(t, what, refused, run(t, d, a, statement))
		wantCode(t, what+" as the deployment", refused, deployment(statement))
	}
	// The login with a provider changes the email, only in the own tenant.
	const changeEmail = "UPDATE platform.users SET email = 'y@example.com'"
	wantCode(t, "change email as the deployment", refused, deployment(changeEmail))
	if err := run(t, d, a, changeEmail); err != nil {
		t.Fatal(err)
	}
	if got := values(t, d, b, "SELECT email FROM platform.users"); !slices.Equal(got, []string{"x@example.com"}) {
		t.Errorf("emails of b = %v", got)
	}

	// A tenant and the deployment can delete only a user who asked for access
	// and never logged in.
	for i, c := range []struct {
		status   string
		loggedIn bool
	}{
		{"pending", false}, {"rejected", false}, {"active", false}, {"disabled", false}, {"rejected", true},
	} {
		for _, tenant := range []db.Tenant{a, b} {
			err := deployment(`INSERT INTO platform.users (tenant_id, email, name, role, status, last_login_at)
				VALUES ($1, $2, 'x', 'writer', $3, CASE WHEN $4 THEN now() END)`,
				tenant.ID, strconv.Itoa(i)+"@example.com", c.status, c.loggedIn)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := run(t, d, a, "DELETE FROM platform.users"); err != nil {
		t.Fatal(err)
	}
	const emails = "SELECT email FROM platform.users ORDER BY email"
	kept := []string{"2@example.com", "3@example.com", "4@example.com", "y@example.com"}
	if got := values(t, d, a, emails); !slices.Equal(got, kept) {
		t.Errorf("a keeps %v", got)
	}
	if got := values(t, d, b, emails); len(got) != 6 {
		t.Errorf("b keeps %v", got)
	}
	if err := deployment("DELETE FROM platform.users"); err != nil {
		t.Fatal(err)
	}
	kept = []string{"2@example.com", "3@example.com", "4@example.com", "x@example.com"}
	if got := values(t, d, b, emails); !slices.Equal(got, kept) {
		t.Errorf("b keeps after the deployment %v", got)
	}
}

// The database keeps providers, identities and login attempts apart.
func TestProviderTables(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	deployment := func(statement string, args ...any) error {
		return d.InDeployment(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, statement, args...)
			return err
		})
	}
	userA, userB, root := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	idpA, idpB := uuid.NewV7(), uuid.NewV7()
	for _, args := range [][]any{
		{userA, a.ID, "writer"}, {userB, b.ID, "writer"}, {root, nil, "deployment_admin"},
	} {
		err := deployment(`INSERT INTO platform.users (id, tenant_id, email, name, role, status)
			VALUES ($1, $2, 'x@example.com', 'x', $3, 'active')`, args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	for id, tenant := range map[uuid.UUID]uuid.UUID{idpA: a.ID, idpB: b.ID} {
		err := deployment(`INSERT INTO platform.idps (id, tenant_id, preset, issuer, client_id, client_secret, updated_at)
			VALUES ($1, $2, 'oidc', 'https://id.example.com', 'c', 's', now())`, id, tenant)
		if err != nil {
			t.Fatal(err)
		}
	}

	const identity = `INSERT INTO platform.user_identities (idp_id, subject, tenant_id, user_id)
		VALUES ($1, $2, $3, $4)`
	const foreignKey = "23503"
	wantCode(t, "user of another tenant", foreignKey, run(t, d, a, identity, idpA, "s", a.ID, userB))
	wantCode(t, "provider of another tenant", foreignKey, run(t, d, a, identity, idpB, "s", a.ID, userA))
	wantCode(t, "the deployment admin", foreignKey, run(t, d, a, identity, idpA, "s", a.ID, root))
	wantCode(t, "a row of b", refused, run(t, d, a, identity, idpB, "s", b.ID, userB))
	if err := run(t, d, a, identity, idpA, "s", a.ID, userA); err != nil {
		t.Fatal(err)
	}

	const attempt = `INSERT INTO platform.login_attempts
		(state_hash, browser_hash, tenant_id, idp_id, purpose, nonce, pkce_verifier, user_id, created_at, expires_at)
		VALUES (sha256(uuidv7()::text::bytea), sha256(''), $1, $2, 'link', 'n', 'v', $3, now(), now())`
	wantCode(t, "link of another user", foreignKey, run(t, d, a, attempt, a.ID, idpA, userB))
	wantCode(t, "attempt at another provider", foreignKey, run(t, d, a, attempt, a.ID, idpB, userA))
	wantCode(t, "attempt in b", refused, run(t, d, a, attempt, b.ID, idpB, userB))
	if err := run(t, d, a, attempt, a.ID, idpA, userA); err != nil {
		t.Fatal(err)
	}

	if got := values(t, d, a, "SELECT id::text FROM platform.idps"); !slices.Equal(got, []string{idpA.String()}) {
		t.Errorf("a sees the providers %v", got)
	}
	for _, table := range []string{"user_identities", "login_attempts"} {
		if got := values(t, d, b, "SELECT user_id::text FROM platform."+table); len(got) != 0 {
			t.Errorf("b sees %s of a: %v", table, got)
		}
	}
	for what, statement := range map[string]string{
		"change the provider": "UPDATE platform.idps SET enabled = true",
		"delete the provider": "DELETE FROM platform.idps",
		"move an identity":    "UPDATE platform.user_identities SET subject = 'other'",
		"change an attempt":   "UPDATE platform.login_attempts SET expires_at = now()",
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

	// The log of a tenant has names of its content. The deployment writes to it,
	// but reads only that the tenant was made or renamed.
	var events []string
	err = d.InDeployment(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO platform.audit_log (tenant_id, action) VALUES ($1, 'asset.deleted')", a.ID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT DISTINCT action FROM platform.audit_log ORDER BY action")
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil || !slices.Equal(events, []string{"tenant.created", "test"}) {
		t.Errorf("events that the deployment sees: %v, %v", events, err)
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
	// Only the login role writes the languages, and the database checks the code.
	_, err := d.OwnerPool().Exec(t.Context(), "INSERT INTO "+schemaOf(a)+".locales (code, name) VALUES ('en_US', 'x')")
	wantCode(t, "bad language code", checkViolation, err)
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
		FROM pg_namespace n, unnest(ARRAY['cmsy_rt', 'cmsy_deploy', 'cmsy_jobs']) r
		WHERE n.nspname LIKE 't\_%' AND (
			has_schema_privilege(r, n.oid, 'USAGE, CREATE')
			OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace = n.oid AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
				AND (has_table_privilege(r, c.oid, 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN')
					OR has_any_column_privilege(r, c.oid, 'SELECT, INSERT, UPDATE, REFERENCES'))))`)
	if len(rights) > 0 {
		t.Errorf("rights on tenant schemas: %v", rights)
	}

	// The role of the jobs finds the work of the webhooks of all tenants. It
	// reads nothing else of the platform, and writes nothing.
	jobs := list(`SELECT c.relname || '.' || a.attname FROM pg_class c
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.relnamespace = 'platform'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm')
			AND (has_column_privilege('cmsy_jobs', c.oid, a.attnum, 'SELECT, INSERT, UPDATE, REFERENCES')
				OR has_table_privilege('cmsy_jobs', c.oid, 'DELETE, TRUNCATE, TRIGGER, MAINTAIN'))
		ORDER BY c.relname, a.attname`)
	want := []string{
		"webhook_deliveries.claimed_until", "webhook_deliveries.id", "webhook_deliveries.next_attempt_at",
		"webhook_deliveries.status", "webhook_deliveries.tenant_id", "webhook_deliveries.webhook_id",
		"webhook_events.tenant_id", "webhook_events.webhook_id",
	}
	if !slices.Equal(jobs, want) {
		t.Errorf("rights of cmsy_jobs on the platform: %v", jobs)
	}

	inherited := list(`SELECT a.roleid::regrole::text FROM pg_auth_members a JOIN pg_roles m ON m.oid = a.member
		WHERE m.rolname = current_user AND a.inherit_option`)
	if len(inherited) > 0 {
		t.Errorf("the login role inherits the rights of %v", inherited)
	}
}
