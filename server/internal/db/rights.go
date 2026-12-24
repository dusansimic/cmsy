// The start check of the access rules.
//
// pg_dump saves no roles. A restore into a Postgres server without them makes
// the data again, but not the grants and the row-level security policies. No
// migration runs again, so cmsy must notice it at the start.

package db

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
)

// platformRules has the objects and the access rules of the schemas "platform"
// and "river" after all migrations. A test makes it from a new database and fails if it is old:
//
//	go test -tags integration -run TestAccessRulesFile ./internal/db -update
//
//go:embed rights.txt
var platformRules string

const restoreHelp = "Restore the roles first and then the database again. " +
	"See https://github.com/dusansimic/cmsy/blob/main/docs/backup.md"

// objectRule starts the line of an object in rights.txt.
const objectRule = "object "

// TenantTables are the tables that the tenant migrations make. The schema
// engine also makes the tables c_{type} and l_{type}.
var TenantTables = []string{
	"asset_texts", "asset_versions", "assets", "change_counter", "changes", "content_types",
	"documents", "fields", "links", "locales", "pending_uploads",
}

var fixedRoles = []string{runtimeRole, deploymentRole, jobsRole}

// platformRulesQuery gives one line for each object of the schemas $2 and for
// each of their rules for the roles $1.
const platformRulesQuery = `
WITH ns AS (
	SELECT oid, nspname, nspacl FROM pg_namespace WHERE nspname = ANY($2)
), rel AS (
	SELECT c.oid, ns.nspname || '.' || c.relname AS name, c.relacl, c.relrowsecurity, c.relforcerowsecurity
	FROM pg_class c JOIN ns ON ns.oid = c.relnamespace
	WHERE c.relkind IN ('r', 'p', 'v', 'm', 'S')
), own AS (
	SELECT oid, rolname FROM pg_roles WHERE rolname = ANY($1)
)
SELECT 'object ' || name FROM rel
UNION ALL
SELECT format('schema %s %s %s', ns.nspname, a.privilege_type, own.rolname)
FROM ns, aclexplode(ns.nspacl) a JOIN own ON own.oid = a.grantee
UNION ALL
SELECT format('table %s %s %s', rel.name, a.privilege_type, own.rolname)
FROM rel, aclexplode(rel.relacl) a JOIN own ON own.oid = a.grantee
UNION ALL
SELECT format('column %s.%s %s %s', rel.name, c.attname, a.privilege_type, own.rolname)
FROM rel JOIN pg_attribute c ON c.attrelid = rel.oid AND NOT c.attisdropped,
	aclexplode(c.attacl) a JOIN own ON own.oid = a.grantee
UNION ALL
SELECT 'row-security ' || name FROM rel WHERE relrowsecurity
UNION ALL
SELECT 'force-row-security ' || name FROM rel WHERE relforcerowsecurity
UNION ALL
SELECT format('policy %s %s %s %s %s', rel.name, p.polname, p.polcmd,
	CASE WHEN p.polpermissive THEN 'permissive' ELSE 'restrictive' END,
	(SELECT string_agg(rolname, ',' ORDER BY rolname) FROM pg_roles WHERE oid = ANY(p.polroles)))
FROM pg_policy p JOIN rel ON rel.oid = p.polrelid
ORDER BY 1`

// platformProblemsQuery finds what must not be: a role of cmsy with too many
// rights, and objects of cmsy that cmsy does not own. $2 has the schemas of cmsy
// and $3 its objects in them. Objects that a person added are not checked.
const platformProblemsQuery = `
SELECT format('the role %s is a superuser or ignores row-level security', rolname)
FROM pg_roles WHERE rolname = ANY($1) AND (rolsuper OR rolbypassrls)
UNION ALL
SELECT format('the login role of cmsy cannot switch to the role %s', rolname)
FROM pg_roles WHERE rolname = ANY($1) AND NOT pg_has_role(oid, 'SET')
UNION ALL
SELECT format('the role %s is a member of the role %s', u.rolname, g.rolname)
FROM pg_auth_members m
JOIN pg_roles u ON u.oid = m.member
JOIN pg_roles g ON g.oid = m.roleid
WHERE u.rolname = ANY($1)
	AND (g.rolname = ANY($1) OR g.rolname IN (SELECT 't_' || key FROM platform.tenants))
UNION ALL
SELECT format('the login role of cmsy does not own the schema %s', nspname)
FROM pg_namespace WHERE nspname = ANY($2) AND NOT pg_has_role(nspowner, 'USAGE')
UNION ALL
SELECT format('the login role of cmsy does not own %s.%s', n.nspname, c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname || '.' || c.relname = ANY($3) AND NOT pg_has_role(c.relowner, 'USAGE')`

// tenantProblemsQuery gives the first problem of each tenant that has one. $1
// has the fixed roles, $2 is cmsy_rt and $3 has the tables of the tenant
// migrations. Tables that a person added are not checked.
const tenantProblemsQuery = `
WITH t AS (
	SELECT key, 't_' || key AS name FROM platform.tenants WHERE migration_version > 0
), own AS (
	SELECT name FROM t UNION ALL SELECT unnest($1::text[])
), wrong_table AS (
	-- All tenants in one pass: pg_class has no index for the schema, so a
	-- query for each tenant reads all of it each time.
	SELECT DISTINCT t.key
	FROM t
	JOIN pg_roles r ON r.rolname = t.name
	JOIN pg_namespace n ON n.nspname = t.name
	JOIN pg_class c ON c.relnamespace = n.oid
	WHERE c.relkind IN ('r', 'p') AND (c.relname = ANY($3) OR c.relname ~ '^[cl]_')
		AND (NOT pg_has_role(c.relowner, 'USAGE') OR NOT has_table_privilege(r.oid, c.oid, 'SELECT'))
), found AS (
	SELECT t.key, CASE
		WHEN r.oid IS NULL THEN 'the role is missing'
		WHEN r.rolsuper OR r.rolbypassrls THEN 'the role is a superuser or ignores row-level security'
		WHEN NOT pg_has_role(r.oid, 'SET') OR NOT pg_has_role(r.oid, 'MEMBER WITH ADMIN OPTION')
			THEN 'the login role of cmsy cannot switch to the role or manage it'
		WHEN NOT pg_has_role(r.oid, $2, 'USAGE') THEN 'the role does not have the rights of ' || $2
		WHEN EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid
			WHERE m.member = r.oid AND g.rolname <> $2 AND g.rolname IN (SELECT name FROM own))
			THEN 'the role is a member of another role of cmsy'
		WHEN n.oid IS NULL THEN 'the schema is missing'
		WHEN NOT pg_has_role(n.nspowner, 'USAGE') THEN 'the login role of cmsy does not own the schema'
		WHEN NOT has_schema_privilege(r.oid, n.oid, 'USAGE') THEN 'the role cannot use the schema'
		WHEN NOT EXISTS (SELECT FROM pg_default_acl d, aclexplode(d.defaclacl) a
			WHERE d.defaclnamespace = n.oid AND d.defaclobjtype = 'r' AND a.grantee = r.oid)
			THEN 'the default rights for new tables are missing'
		WHEN t.key IN (SELECT key FROM wrong_table) THEN 'a table of cmsy has the wrong owner or rights'
	END AS problem
	FROM t
	LEFT JOIN pg_roles r ON r.rolname = t.name
	LEFT JOIN pg_namespace n ON n.nspname = t.name
)
SELECT key, problem FROM found WHERE problem IS NOT NULL ORDER BY key`

// checkRestoredRoles runs before the migrations. A database with data and
// without the roles is a restore that is not complete. A migration would give a
// message that does not say this.
func (d *DB) checkRestoredRoles(ctx context.Context) error {
	var migrated bool
	err := d.owner.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", platformSchema+".tenants").Scan(&migrated)
	if err != nil {
		return fmt.Errorf("check the database: %w", err)
	}
	if !migrated {
		return nil
	}
	// The migration that makes platform.tenants also makes these two roles.
	rows, err := d.owner.Query(ctx, `SELECT name FROM unnest($1::text[]) AS name
		WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = name)`, []string{runtimeRole, deploymentRole})
	if err != nil {
		return fmt.Errorf("check the database roles: %w", err)
	}
	missing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("check the database roles: %w", err)
	}
	if len(missing) > 0 {
		return fmt.Errorf("the database has data of cmsy, but the role %s does not exist. %s", missing[0], restoreHelp)
	}
	return nil
}

// checkRights runs after the migrations. A problem of the shared schemas is an
// error. A tenant with a problem stays offline, and the others work.
func (d *DB) checkRights(ctx context.Context) error {
	schemas := []string{platformSchema, riverSchema}
	var objects []string
	for rule := range strings.Lines(platformRules) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(rule), objectRule); ok {
			objects = append(objects, name)
		}
	}
	problems, err := d.stringRows(ctx, platformProblemsQuery, fixedRoles, schemas, objects)
	if err != nil {
		return fmt.Errorf("check the access rules: %w", err)
	}
	found, err := d.stringRows(ctx, platformRulesQuery, fixedRoles, schemas)
	if err != nil {
		return fmt.Errorf("check the access rules: %w", err)
	}
	have := make(map[string]bool, len(found))
	for _, rule := range found {
		have[rule] = true
	}
	for rule := range strings.Lines(platformRules) {
		if rule = strings.TrimSpace(rule); !have[rule] {
			problems = append(problems, "missing: "+rule)
		}
	}
	if len(problems) > 0 {
		for _, problem := range problems {
			slog.ErrorContext(ctx, "access rules of the database", "problem", problem)
		}
		return fmt.Errorf("the database does not have all access rules of cmsy, so cmsy does not start. "+
			"Problems: %d, the first one: %s. This happens after a restore without the roles, "+
			"or if an owner or a right was changed by hand. %s",
			len(problems), problems[0], restoreHelp)
	}
	return d.checkTenantRights(ctx)
}

func (d *DB) checkTenantRights(ctx context.Context) error {
	rows, err := d.owner.Query(ctx, tenantProblemsQuery, fixedRoles, runtimeRole, TenantTables)
	if err != nil {
		return fmt.Errorf("check the access rules of the tenants: %w", err)
	}
	var key, problem string
	_, err = pgx.ForEachRow(rows, []any{&key, &problem}, func() error {
		d.damaged.Store(key, struct{}{})
		slog.ErrorContext(ctx, "the tenant stays offline, its access rules are wrong. "+restoreHelp,
			"tenant", key, "problem", problem)
		return nil
	})
	if err != nil {
		return fmt.Errorf("check the access rules of the tenants: %w", err)
	}
	return nil
}

func (d *DB) stringRows(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := d.owner.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// isDamaged tells if the start check found a problem in the tenant.
func (d *DB) isDamaged(key string) bool {
	_, damaged := d.damaged.Load(key)
	return damaged
}
