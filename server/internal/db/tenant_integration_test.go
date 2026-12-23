//go:build integration

package db_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestCreateTenant(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	in := db.NewTenant{Slug: "bakery", Name: "Bakery", DefaultLocale: "sr-Latn"}
	tenant, err := d.CreateTenant(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if tenant.Slug != in.Slug || tenant.Name != in.Name || !tenant.Online || len(tenant.Key) != 10 {
		t.Errorf("tenant = %+v", tenant)
	}

	found, err := d.TenantBySlug(ctx, "bakery")
	if err != nil || found != tenant {
		t.Errorf("TenantBySlug = %+v, %v", found, err)
	}
	if _, err := d.TenantBySlug(ctx, "nothing"); !errors.Is(err, db.ErrTenantNotFound) {
		t.Errorf("unknown slug: %v", err)
	}
	other := create(t, d, "atelier", "en")
	all, err := d.ListTenants(ctx)
	if err != nil || !slices.Equal(all, []db.Tenant{other, tenant}) {
		t.Errorf("ListTenants = %+v, %v", all, err)
	}

	locales := values(t, d, tenant, "SELECT code || ' ' || is_default::text FROM locales")
	if !slices.Equal(locales, []string{"sr-Latn true"}) {
		t.Errorf("locales = %v", locales)
	}
	events := values(t, d, tenant, "SELECT action || ' ' || (details->>'slug') FROM platform.audit_log")
	if !slices.Equal(events, []string{"tenant.created bakery"}) {
		t.Errorf("audit log = %v", events)
	}

	// The key must also match, not only the ID.
	wrong := tenant
	wrong.Key = other.Key
	err = d.InTenant(ctx, wrong, func(pgx.Tx) error {
		t.Error("fn ran")
		return nil
	})
	if !errors.Is(err, db.ErrTenantNotFound) {
		t.Errorf("wrong key: %v", err)
	}
}

func TestCreateTenantRefusesInput(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	create(t, d, "bakery", "en")
	schemas, roles, rows := tenantObjects(t, d)

	_, err := d.CreateTenant(ctx, db.NewTenant{Slug: "bakery", Name: "Second", DefaultLocale: "en"})
	if !errors.Is(err, db.ErrSlugTaken) {
		t.Errorf("duplicate slug: %v", err)
	}
	_, err = d.CreateTenant(ctx, db.NewTenant{Slug: "Bad Slug", Name: "x", DefaultLocale: "en"})
	if !errors.Is(err, db.ErrInvalidTenant) {
		t.Errorf("bad input: %v", err)
	}
	if s, r, n := tenantObjects(t, d); s != schemas || r != roles || n != rows {
		t.Errorf("objects = %d %d %d, want %d %d %d", s, r, n, schemas, roles, rows)
	}
}

func TestCreateTenantsAtTheSameTime(t *testing.T) {
	d := open(t, testenv.Database(t))
	slugs := []string{"one", "two", "same", "same"}
	errs := make([]error, len(slugs))
	var wg sync.WaitGroup
	for i, slug := range slugs {
		wg.Go(func() {
			_, errs[i] = d.CreateTenant(t.Context(), db.NewTenant{Slug: slug, Name: slug, DefaultLocale: "en"})
		})
	}
	wg.Wait()

	if errs[0] != nil || errs[1] != nil {
		t.Errorf("different slugs: %v, %v", errs[0], errs[1])
	}
	first, second := errs[2], errs[3]
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, db.ErrSlugTaken) {
		t.Errorf("same slug: %v, %v", errs[2], errs[3])
	}
	if n := one[int](t, d, "SELECT count(*) FROM platform.tenants WHERE migration_version > 0"); n != 3 {
		t.Errorf("tenants = %d", n)
	}
}

func TestFailedCreateLeavesNothing(t *testing.T) {
	for name, sql := range map[string]string{
		"in a migration":            "SELECT nothing;",
		"after the migrations":      "DROP TABLE locales;",
		"when the request is ended": "SELECT pg_sleep(30);",
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t, testenv.Database(t))
			if err := d.SetTenantMigrations(tenantFiles(t, map[string]string{"00002_broken.sql": sql})); err != nil {
				t.Fatal(err)
			}
			schemas, roles, rows := tenantObjects(t, d)

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, err := d.CreateTenant(ctx, db.NewTenant{Slug: "bakery", Name: "Bakery", DefaultLocale: "en"})
			if err == nil {
				t.Fatal("a broken migration was accepted")
			}
			if s, r, n := tenantObjects(t, d); s != schemas || r != roles || n != rows {
				t.Errorf("objects = %d %d %d, want %d %d %d", s, r, n, schemas, roles, rows)
			}
		})
	}
}

func TestStartRemovesAnUnfinishedTenant(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	complete := create(t, d, "complete", "en")
	_, key, err := d.StartTenant(ctx, db.NewTenant{Slug: "crashed", Name: "Crashed", DefaultLocale: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if schema, role, row := exists(t, d, key); !schema || !role || !row {
		t.Fatalf("before the start: schema %v, role %v, row %v", schema, role, row)
	}
	unfinished, err := d.TenantBySlug(ctx, "crashed")
	if err != nil || unfinished.Online {
		t.Errorf("unfinished tenant = %+v, %v", unfinished, err)
	}
	if err := d.InTenant(ctx, unfinished, func(pgx.Tx) error { return nil }); !errors.Is(err, db.ErrTenantOffline) {
		t.Errorf("InTenant of an unfinished tenant = %v", err)
	}

	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if schema, role, row := exists(t, d, key); schema || role || row {
		t.Errorf("after the start: schema %v, role %v, row %v", schema, role, row)
	}
	if schema, role, row := exists(t, d, complete.Key); !schema || !role || !row {
		t.Errorf("complete tenant: schema %v, role %v, row %v", schema, role, row)
	}
}

func TestDeleteTenant(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "sr")

	if err := d.DeleteTenant(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if schema, role, row := exists(t, d, a.Key); schema || role || row {
		t.Errorf("deleted tenant: schema %v, role %v, row %v", schema, role, row)
	}
	if err := d.InTenant(ctx, a, func(pgx.Tx) error { return nil }); !errors.Is(err, db.ErrTenantNotFound) {
		t.Errorf("InTenant after delete = %v", err)
	}

	var events []string
	err := d.InDeployment(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT action || ' ' || coalesce(tenant_id::text, 'deployment') || ' ' ||
			(details->>'slug') || ' ' || (details->>'key') || ' ' || (details->>'name')
			FROM platform.audit_log ORDER BY created_at`)
		if err != nil {
			return err
		}
		events, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	want := []string{
		"tenant.created " + b.ID.String() + " b " + b.Key + " Name of b",
		"tenant.deleted deployment a " + a.Key + " Name of a",
	}
	if err != nil || !slices.Equal(events, want) {
		t.Errorf("audit log = %v, %v", events, err)
	}

	if got := values(t, d, b, "SELECT code FROM locales"); !slices.Equal(got, []string{"sr"}) {
		t.Errorf("other tenant: locales = %v", got)
	}
	create(t, d, "a", "en")
	if err := d.DeleteTenant(ctx, uuid.NewV7()); !errors.Is(err, db.ErrTenantNotFound) {
		t.Errorf("unknown tenant: %v", err)
	}
}

func TestDeleteBusyTenant(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a := create(t, d, "a", "en")

	holding, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- d.InTenant(ctx, a, func(tx pgx.Tx) error {
			// The lock of the table stays until the transaction ends.
			_, err := tx.Exec(ctx, "SELECT * FROM locales")
			close(holding)
			<-release
			return err
		})
	}()
	select {
	case <-holding:
	case err := <-done:
		t.Fatal(err)
	}

	err := d.DeleteTenant(ctx, a.ID)
	close(release)
	if !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("DeleteTenant = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if schema, role, row := exists(t, d, a.Key); !schema || !role || !row {
		t.Errorf("after a refused delete: schema %v, role %v, row %v", schema, role, row)
	}
	if got := values(t, d, a, "SELECT action FROM platform.audit_log"); !slices.Equal(got, []string{"tenant.created"}) {
		t.Errorf("audit log = %v", got)
	}
	if err := d.DeleteTenant(ctx, a.ID); err != nil {
		t.Errorf("delete again: %v", err)
	}
}
