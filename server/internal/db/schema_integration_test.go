//go:build integration

package db_test

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/migrations"
)

// wantReadOnlyDefinitions checks that the tenant role reads the definitions of
// content types and languages, but cannot write them.
func wantReadOnlyDefinitions(t *testing.T, d *db.DB, tenant db.Tenant) {
	t.Helper()
	for _, table := range []string{"content_types", "fields", "locales"} {
		if err := run(t, d, tenant, "SELECT * FROM "+table); err != nil {
			t.Errorf("%s: select %s: %v", tenant.Slug, table, err)
		}
	}
	for what, statement := range map[string]string{
		"insert type":   "INSERT INTO content_types (kind, name, label) VALUES ('single', 'x', 'x')",
		"update type":   "UPDATE content_types SET public = true",
		"delete type":   "DELETE FROM content_types",
		"insert field":  "INSERT INTO fields (type_id, name, label, kind, position) VALUES (uuidv7(), 'x', 'x', 'text', 0)",
		"update field":  "UPDATE fields SET name = 'x'",
		"delete field":  "DELETE FROM fields",
		"insert locale": "INSERT INTO locales (code, name) VALUES ('fr', 'French')",
		"update locale": "UPDATE locales SET name = 'x'",
		"delete locale": "DELETE FROM locales",
		"truncate":      "TRUNCATE content_types CASCADE",
		"schema limits": "UPDATE platform.tenants SET max_fields = 500",
		"version":       "UPDATE platform.tenants SET schema_version = 1",
	} {
		wantCode(t, tenant.Slug+" "+what, refused, run(t, d, tenant, statement))
	}
	// The tables of the entries are for the tenant role.
	for _, statement := range []string{"DELETE FROM documents", "DELETE FROM links"} {
		if err := run(t, d, tenant, statement); err != nil {
			t.Errorf("%s: %s: %v", tenant.Slug, statement, err)
		}
	}
}

// migrationsOfP2 are the tenant migrations before content types.
func migrationsOfP2(t *testing.T) fs.FS {
	t.Helper()
	files, err := migrations.Tenant()
	if err != nil {
		t.Fatal(err)
	}
	first, err := fs.ReadFile(files, "00001_locales.sql")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"00001_locales.sql": &fstest.MapFile{Data: first}}
}

func TestUpgradeFromP2(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	old := open(t, url)
	if err := old.SetTenantMigrations(migrationsOfP2(t)); err != nil {
		t.Fatal(err)
	}
	a := create(t, old, "a", "sr")
	// P2 gave the tenant role all rights on the languages.
	if err := run(t, old, a, "INSERT INTO locales (code, name, position) VALUES ('en', 'English', 1)"); err != nil {
		t.Fatal(err)
	}

	d := open(t, url)
	if online(t, d, "a") {
		t.Fatal("an old tenant is online before the migration")
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if !online(t, d, "a") {
		t.Fatal("the tenant is offline")
	}
	b := create(t, d, "b", "en")
	for _, tenant := range []db.Tenant{a, b} {
		wantReadOnlyDefinitions(t, d, tenant)
	}

	const locales = "SELECT code || ' ' || is_default::text || ' ' || hidden::text FROM locales ORDER BY position"
	if got := values(t, d, a, locales); !slices.Equal(got, []string{"sr true false", "en false false"}) {
		t.Errorf("locales = %v", got)
	}
	current, err := d.TenantBySlug(ctx, "a")
	if err != nil || current.Limits != (db.Limits{ContentTypes: 30, Fields: 100}) {
		t.Errorf("limits = %+v, %v", current.Limits, err)
	}

	// The engine works with the upgraded tenant.
	engine := schema.NewEngine(d)
	change := schema.Change{Type: schema.ContentType{
		Kind: schema.Collection, Name: "page", Label: "Page",
		Fields: []schema.Field{{Name: "title", Label: "Title", Kind: schema.Text, Translated: true}},
	}}
	plan, err := engine.Plan(ctx, a, change)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(ctx, a, change, plan.Hash, nil, true); err != nil {
		t.Fatal(err)
	}
	wantReadOnlyDefinitions(t, d, a)
}

// A server does not change the tables of a tenant that has another version of
// the migrations, also not a newer one.
func TestChangeSchemaRefusesAnotherVersion(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a := create(t, d, "a", "en")
	for _, step := range []int{1, -2} {
		tag, err := d.OwnerPool().Exec(ctx,
			"UPDATE platform.tenants SET migration_version = migration_version + $1 WHERE id = $2", step, a.ID)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("change the version: %v, %v", tag, err)
		}
		err = d.ChangeSchema(ctx, a, func(pgx.Tx, db.Tenant) (db.SchemaEvent, error) {
			t.Error("the change ran")
			return db.SchemaEvent{Action: "test"}, nil
		})
		if !errors.Is(err, db.ErrTenantOffline) {
			t.Errorf("version %+d: %v", step, err)
		}
	}
}
