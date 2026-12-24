//go:build integration

package db_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

// The requests of the content API of one tenant use only some of its places, and
// their statements end after a time.
func TestReadTenantSchema(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	noop := func(pgx.Tx, int64) error { return nil }

	// Readers that stay take places until one gets none.
	release := make(chan struct{})
	entered := make(chan error)
	var group sync.WaitGroup
	defer group.Wait()
	defer close(release)
	places := 0
	for ; places < 100; places++ {
		group.Go(func() {
			err := d.ReadTenantSchema(ctx, a, func(pgx.Tx, int64) error {
				entered <- nil
				<-release
				return nil
			})
			if err != nil {
				entered <- err
			}
		})
		if err := <-entered; err != nil {
			if !errors.Is(err, db.ErrTenantBusy) {
				t.Fatal(err)
			}
			break
		}
	}
	if places == 0 || places >= 100 {
		t.Fatalf("%d places", places)
	}
	// The admin pages of the same tenant and the API of another one still work.
	short := time.Now()
	if err := d.InTenantSchema(ctx, a, noop); err != nil {
		t.Errorf("InTenantSchema: %v", err)
	}
	if err := d.ReadTenantSchema(ctx, b, noop); err != nil {
		t.Errorf("another tenant: %v", err)
	}
	if took := time.Since(short); took > time.Second {
		t.Errorf("they waited %v", took)
	}

	start := time.Now()
	err := d.ReadTenantSchema(ctx, b, func(tx pgx.Tx, _ int64) error {
		_, err := tx.Exec(ctx, "SELECT pg_sleep(10)")
		return err
	})
	wantCode(t, "a long statement", "57014", err)
	if took := time.Since(start); took > 8*time.Second {
		t.Errorf("it ran %v", took)
	}
	// The limit is only for that transaction.
	got := values(t, d, b, "SELECT current_setting('statement_timeout')")
	if slices.Equal(got, []string{"5s"}) {
		t.Errorf("statement_timeout stays %v", got)
	}
}

// The migration of the change feed gives each published entry a number.
func TestUpgradeToChanges(t *testing.T) {
	ctx := t.Context()
	url := testenv.Database(t)
	old := open(t, url)
	err := old.SetTenantMigrations(someMigrations(t, "00001_locales.sql", "00002_content_types.sql",
		"00003_entries.sql", "00004_assets.sql", "00005_blocks.sql"))
	if err != nil {
		t.Fatal(err)
	}
	a := create(t, old, "a", "en")
	engine := schema.NewEngine(old)
	change := schema.Change{Type: schema.ContentType{
		Kind: schema.Collection, Name: "page", Label: "Page",
		Fields: []schema.Field{{Name: "title", Label: "Title", Kind: schema.Text}},
	}}
	plan, err := engine.Plan(ctx, a, change)
	if err != nil {
		t.Fatal(err)
	}
	page, err := engine.Apply(ctx, a, change, plan.Hash, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	// Two published entries, one of them with a newer draft, and a draft.
	for _, entry := range [][3]string{
		{"01920000-0000-7000-8000-000000000001", "published", "2026-02-01"},
		{"01920000-0000-7000-8000-000000000002", "changed", "2026-01-01"},
		{"01920000-0000-7000-8000-000000000003", "draft", ""},
	} {
		err := run(t, old, a, `INSERT INTO documents (id, type_id, status, published_at, first_published_at)
			VALUES ($1, $2, $3, nullif($4, '')::timestamptz, nullif($4, '')::timestamptz)`,
			entry[0], page.ID, entry[1], entry[2])
		if err != nil {
			t.Fatal(err)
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
	got := values(t, d, a, "SELECT right(doc_id::text, 1) || ' ' || seq::text FROM changes ORDER BY seq")
	if want := []string{"2 1", "1 2"}; !slices.Equal(got, want) {
		t.Errorf("changes = %v, want %v", got, want)
	}
	got = values(t, d, a, "SELECT last::text || ' ' || removed_through::text FROM change_counter")
	if want := []string{"2 0"}; !slices.Equal(got, want) {
		t.Errorf("counter = %v, want %v", got, want)
	}
	// The tenant cannot remove the counter or add one.
	for _, statement := range []string{"DELETE FROM change_counter", "INSERT INTO change_counter (one) VALUES (true)"} {
		wantCode(t, statement, "42501", run(t, d, a, statement))
	}
}
