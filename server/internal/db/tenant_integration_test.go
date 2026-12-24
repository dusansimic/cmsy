//go:build integration

package db_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
			if err := d.SetTenantMigrations(tenantFiles(t, map[string]string{"00099_broken.sql": sql})); err != nil {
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

	// Work with content types and entries holds the schema of the tenant.
	release := holdSchema(t, d, a)
	err := d.DeleteTenant(ctx, a.ID)
	release()
	if !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("DeleteTenant = %v", err)
	}
	if after, err := d.TenantByID(ctx, a.ID); err != nil || !after.Online {
		t.Errorf("after a refused delete: %+v, %v", after, err)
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

// holdSchema runs work of the tenant that lasts until release is called.
func holdSchema(t *testing.T, d *db.DB, tenant db.Tenant) (release func()) {
	t.Helper()
	ctx := context.Background()
	started, stop, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- d.InTenantSchema(ctx, tenant, func(pgx.Tx, int64) error {
			close(started)
			<-stop
			return nil
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	return sync.OnceFunc(func() {
		close(stop)
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

// One tenant cannot take all connections with work that waits for its schema.
func TestOneTenantLeavesConnectionsForOthers(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t)+"&pool_max_conns=4")
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	noop := func(pgx.Tx, int64) error { return nil }

	started, stop := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(stop) })
	var wg sync.WaitGroup
	defer wg.Wait()
	defer release()
	wg.Go(func() {
		err := d.ChangeSchema(context.Background(), a, func(pgx.Tx, db.Tenant) (db.SchemaEvent, error) {
			close(started)
			<-stop
			return db.SchemaEvent{Action: "test"}, nil
		})
		if err != nil {
			t.Error(err)
		}
	})
	<-started
	for range 12 {
		wg.Go(func() {
			if err := d.InTenantSchema(ctx, a, noop); err != nil && !errors.Is(err, db.ErrTenantBusy) {
				t.Error(err)
			}
		})
	}
	// The callers of a wait now.
	time.Sleep(300 * time.Millisecond)

	start := time.Now()
	err := d.InTenantSchema(ctx, b, noop)
	if waited := time.Since(start); err != nil || waited > time.Second {
		t.Errorf("the other tenant waited %v: %v", waited, err)
	}
}

// typeTables makes tables like those of content types, without the schema
// engine. Each table has relation fields, which are the most expensive to drop.
func typeTables(t *testing.T, d *db.DB, tenant db.Tenant, names []string, relations int) {
	t.Helper()
	schema := schemaOf(tenant)
	for _, name := range names {
		var columns, indexes strings.Builder
		for i := range relations {
			fmt.Fprintf(&columns, ", f%d uuid REFERENCES %s.documents", i, schema)
			fmt.Fprintf(&indexes, "CREATE INDEX ON %s.%s (f%d);", schema, name, i)
		}
		_, err := d.OwnerPool().Exec(t.Context(), fmt.Sprintf(
			"CREATE TABLE %s.%s (doc_id uuid PRIMARY KEY REFERENCES %s.documents ON DELETE CASCADE%s); %s",
			schema, name, schema, columns.String(), indexes.String()))
		if err != nil {
			t.Fatal(err)
		}
	}
}

// One transaction that drops all these tables needs more locks than Postgres
// has.
func TestDeleteTenantWithManyTables(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a := create(t, d, "a", "en")
	names := make([]string, 29)
	for i := range names {
		names[i] = fmt.Sprintf("c_t%d", i)
	}
	typeTables(t, d, a, names, 100)
	// The most fields that a type can have.
	typeTables(t, d, a, []string{"c_wide"}, 400)

	if err := d.DeleteTenant(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if schema, role, row := exists(t, d, a.Key); schema || role || row {
		t.Errorf("deleted tenant: schema %v, role %v, row %v", schema, role, row)
	}
}

func TestDeletionThatStopsHalfway(t *testing.T) {
	ways := map[string]func(*db.DB, db.Tenant) error{
		"a second deletion": func(d *db.DB, a db.Tenant) error { return d.DeleteTenant(context.Background(), a.ID) },
		"the next start":    func(d *db.DB, _ db.Tenant) error { return d.Migrate(context.Background()) },
	}
	for name, finish := range ways {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			d := open(t, testenv.Database(t))
			a := create(t, d, "a", "en")
			typeTables(t, d, a, []string{"c_first", "l_first", "c_second"}, 1)

			// A lock of one table stops the deletion between the tables.
			tx, err := d.OwnerPool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			if _, err := tx.Exec(ctx, "LOCK TABLE "+schemaOf(a)+".c_first IN ACCESS SHARE MODE"); err != nil {
				t.Fatal(err)
			}
			if err := d.DeleteTenant(ctx, a.ID); !errors.Is(err, db.ErrTenantBusy) {
				t.Fatalf("DeleteTenant = %v", err)
			}

			tables := func() int {
				return one[int](t, d, `SELECT count(*) FROM pg_tables
					WHERE schemaname = 't_' || $1 AND tablename IN ('c_first', 'l_first', 'c_second')`, a.Key)
			}
			if n := tables(); n != 1 {
				t.Errorf("tables of types = %d, want only the locked one", n)
			}
			after, err := d.TenantByID(ctx, a.ID)
			if err != nil || after.Online {
				t.Errorf("tenant = %+v, %v, want offline", after, err)
			}
			// No request of the tenant works, so no session does.
			if err := d.InTenant(ctx, a, func(pgx.Tx) error { return nil }); !errors.Is(err, db.ErrTenantOffline) {
				t.Errorf("InTenant = %v", err)
			}
			err = d.InTenantSchema(ctx, a, func(pgx.Tx, int64) error { return nil })
			if !errors.Is(err, db.ErrTenantOffline) {
				t.Errorf("InTenantSchema = %v", err)
			}
			_, err = d.CreateTenant(ctx, db.NewTenant{Slug: "a", Name: "A", DefaultLocale: "en"})
			if !errors.Is(err, db.ErrSlugTaken) {
				t.Errorf("the slug is free too early: %v", err)
			}

			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err := finish(d, a); err != nil {
				t.Fatal(err)
			}
			if schema, role, row := exists(t, d, a.Key); schema || role || row {
				t.Errorf("after %s: schema %v, role %v, row %v", name, schema, role, row)
			}
		})
	}
}

// A Postgres row cannot hold more fields.
func TestFieldLimitHasAMaximum(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	a := create(t, d, "a", "en")
	got, err := d.SetTenantLimits(ctx, a.ID, db.Limits{ContentTypes: 500, Fields: 300, BlockTypes: 500})
	if err != nil || got.Limits.Fields != 300 {
		t.Errorf("300 fields = %+v, %v", got.Limits, err)
	}
	_, err = d.SetTenantLimits(ctx, a.ID, db.Limits{ContentTypes: 500, Fields: 301, BlockTypes: 500})
	wantCode(t, "401 fields", checkViolation, err)
}

func TestNameOfTheFirstLanguage(t *testing.T) {
	ctx := t.Context()
	d := open(t, testenv.Database(t))
	for slug, test := range map[string]struct{ name, want string }{
		"named":   {"Serbian (Latin)", "Serbian (Latin)"},
		"unnamed": {"", "sr-Latn"},
	} {
		tenant, err := d.CreateTenant(ctx, db.NewTenant{
			Slug: slug, Name: slug, DefaultLocale: "sr-Latn", DefaultLocaleName: test.name,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := values(t, d, tenant, "SELECT name FROM locales"); !slices.Equal(got, []string{test.want}) {
			t.Errorf("%s: names = %v", slug, got)
		}
	}
	for _, bad := range []string{"  ", "a\x00", "\xff", strings.Repeat("x", 101)} {
		_, err := d.CreateTenant(ctx, db.NewTenant{Slug: "bad", Name: "Bad", DefaultLocale: "en", DefaultLocaleName: bad})
		if !errors.Is(err, db.ErrInvalidTenant) {
			t.Errorf("the name %q = %v", bad, err)
		}
	}
}
