//go:build integration

package db_test

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/schema/schematest"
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

// migrationsOfP4 are the tenant migrations before the media library.
func migrationsOfP4(t *testing.T) fs.FS {
	t.Helper()
	return someMigrations(t, "00001_locales.sql", "00002_content_types.sql", "00003_entries.sql")
}

// someMigrations are the tenant migrations with the names.
func someMigrations(t *testing.T, names ...string) fs.FS {
	t.Helper()
	files, err := migrations.Tenant()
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
	return out
}

// A tenant with entries and links keeps them, and then has a media library.
func TestUpgradeFromP4(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	old := open(t, url)
	if err := old.SetTenantMigrations(migrationsOfP4(t)); err != nil {
		t.Fatal(err)
	}
	a := create(t, old, "a", "en")
	apply := func(d *db.DB, change schema.Change) schema.ContentType {
		t.Helper()
		engine := schema.NewEngine(d)
		plan, err := engine.Plan(ctx, a, change)
		if err != nil {
			t.Fatal(err)
		}
		out, err := engine.Apply(ctx, a, change, plan.Hash, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	author := apply(old, schema.Change{Type: schema.ContentType{
		Kind: schema.Collection, Name: "author", Label: "Author",
		Fields: []schema.Field{{Name: "name", Label: "Name", Kind: schema.Text}},
	}})
	page := apply(old, schema.Change{Type: schema.ContentType{
		Kind: schema.Collection, Name: "page", Label: "Page",
		Fields: []schema.Field{
			{Name: "writer", Label: "Writer", Kind: schema.Relation, Settings: schema.Settings{Target: author.ID}},
			{
				Name: "others", Label: "Others", Kind: schema.Relation,
				Settings: schema.Settings{Target: author.ID, Multiple: true},
			},
		},
	}})
	const (
		ana  = "'01920000-0000-7000-8000-00000000000a'"
		home = "'01920000-0000-7000-8000-00000000000b'"
	)
	for _, statement := range []string{
		"INSERT INTO documents (id, type_id) VALUES (" + ana + ", '" + author.ID.String() + "')",
		"INSERT INTO documents (id, type_id) VALUES (" + home + ", '" + page.ID.String() + "')",
		"INSERT INTO " + author.Table() + " (doc_id, state, name) VALUES (" + ana + ", 'draft', 'Ana')",
		"INSERT INTO " + page.Table() + " (doc_id, state, writer) VALUES (" + home + ", 'draft', " + ana + ")",
		"INSERT INTO links (source_id, state, field_id, position, target_id) VALUES (" + home + ", 'draft', '" +
			page.Fields[1].ID.String() + "', 0, " + ana + ")",
	} {
		if err := run(t, old, a, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	d := open(t, url)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if !online(t, d, "a") {
		t.Fatal("the tenant is offline")
	}
	a, err := d.TenantBySlug(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	got := values(t, d, a, "SELECT p.writer::text || ' ' || l.target_id::text FROM "+page.Table()+" p "+
		"JOIN links l ON l.source_id = p.doc_id WHERE l.target_asset IS NULL")
	want := strings.Trim(ana, "'")
	if !slices.Equal(got, []string{want + " " + want}) {
		t.Errorf("links = %v", got)
	}

	page = page.Named()
	page.Fields = append(page.Fields,
		schema.Field{Name: "cover", Label: "Cover", Kind: schema.Media},
		schema.Field{Name: "files", Label: "Files", Kind: schema.Media, Settings: schema.Settings{Multiple: true}})
	page = apply(d, schema.Change{Type: page})
	const file = "'01920000-0000-7000-8000-00000000000c'"
	for _, statement := range []string{
		"INSERT INTO assets (id, kind) VALUES (" + file + ", 'file')",
		"UPDATE " + page.Table() + " SET cover = " + file,
		"INSERT INTO links (source_id, state, field_id, position, target_asset) VALUES (" + home + ", 'draft', '" +
			page.Fields[3].ID.String() + "', 0, " + file + ")",
	} {
		if err := run(t, d, a, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	// A used asset cannot go away, and a link has one target.
	for _, statement := range []string{
		"DELETE FROM assets",
		"UPDATE links SET target_asset = " + file + " WHERE target_id IS NOT NULL",
		"UPDATE links SET target_id = NULL WHERE target_id IS NOT NULL",
	} {
		if err := run(t, d, a, statement); err == nil {
			t.Errorf("%s worked", statement)
		}
	}
}

// A tenant with rich texts and links keeps them, and then has blocks.
func TestUpgradeFromEntriesWithRichText(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	old := open(t, url)
	err := old.SetTenantMigrations(someMigrations(t,
		"00001_locales.sql", "00002_content_types.sql", "00003_entries.sql", "00004_assets.sql"))
	if err != nil {
		t.Fatal(err)
	}
	a := create(t, old, "a", "en")
	apply := func(d *db.DB, change schema.Change) schema.ContentType {
		t.Helper()
		engine := schema.NewEngine(d)
		plan, err := engine.Plan(ctx, a, change)
		if err != nil {
			t.Fatal(err)
		}
		out, err := engine.Apply(ctx, a, change, plan.Hash, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	page := apply(old, schema.Change{Type: schema.ContentType{
		Kind: schema.Collection, Name: "page", Label: "Page",
		Fields: []schema.Field{
			{Name: "body", Label: "Body", Kind: schema.RichText},
			{Name: "files", Label: "Files", Kind: schema.Media, Settings: schema.Settings{Multiple: true}},
		},
	}})
	const (
		home = "'01920000-0000-7000-8000-00000000000b'"
		file = "'01920000-0000-7000-8000-00000000000c'"
		text = `{"type": "doc", "content": [{"type": "paragraph", "content": [{"text": "old", "type": "text"}]}]}`
	)
	for _, statement := range []string{
		"INSERT INTO documents (id, type_id) VALUES (" + home + ", '" + page.ID.String() + "')",
		"INSERT INTO " + page.Table() + " (doc_id, state, body) VALUES (" + home + ", 'draft', '" + text + "')",
		"INSERT INTO assets (id, kind) VALUES (" + file + ", 'file')",
		"INSERT INTO links (source_id, state, field_id, position, target_asset) VALUES (" + home + ", 'draft', '" +
			page.Fields[1].ID.String() + "', 0, " + file + ")",
	} {
		if err := run(t, old, a, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	d := open(t, url)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if !online(t, d, "a") {
		t.Fatal("the tenant is offline")
	}
	a, err = d.TenantBySlug(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}

	hero := apply(d, schema.Change{Type: schema.ContentType{
		Kind: schema.Block, Name: "hero", Label: "Hero",
		Fields: []schema.Field{{Name: "heading", Label: "Heading", Kind: schema.Text}},
	}})
	next := page.Named()
	next.Fields = append(next.Fields, schema.Field{
		Name: "sections", Label: "Sections", Kind: schema.Blocks,
		Settings: schema.Settings{BlockTypes: []uuid.UUID{hero.ID}},
	})
	// The rich text also gets languages.
	next.Fields[0].Translated = true
	page = apply(d, schema.Change{Type: next})
	got := values(t, d, a, "SELECT body::text FROM "+page.LanguageTable()+" WHERE locale = 'en'")
	if !slices.Equal(got, []string{text}) {
		t.Errorf("body = %v", got)
	}
	if got := values(t, d, a, "SELECT count(*)::text FROM links"); !slices.Equal(got, []string{"1"}) {
		t.Errorf("links = %v", got)
	}
	if err := d.InTenantSchema(ctx, a, func(tx pgx.Tx, _ int64) error { return schematest.Check(ctx, tx) }); err != nil {
		t.Error(err)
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
	if err != nil || current.Limits != (db.Limits{ContentTypes: 30, Fields: 100, BlockTypes: 50}) {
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
