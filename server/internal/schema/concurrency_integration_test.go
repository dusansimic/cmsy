//go:build integration

package schema_test

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/schema/schematest"
)

// writeEntry inserts an entry of the first type, with the types of the same
// transaction, as the entry code of a later phase does it.
func writeEntry(ctx context.Context, d *db.DB, tenant db.Tenant, n int) error {
	return d.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		types, err := schema.Load(ctx, tx)
		if err != nil {
			return err
		}
		locale, err := tenantdb.New(tx).GetDefaultLocale(ctx)
		if err != nil {
			return err
		}
		t := types[0]
		shared, translatedValues := values{}, values{}
		for _, f := range t.Fields {
			switch {
			case f.Translated:
				translatedValues[f.Name] = "value " + strconv.Itoa(n)
			default:
				shared[f.Name] = "value " + strconv.Itoa(n)
			}
		}
		var langs languages
		if t.Translated() {
			langs = languages{locale: translatedValues}
		}
		_, err = schematest.InsertEntry(ctx, tx, t, published(shared, langs))
		return err
	})
}

// randomChange changes the text fields of the type.
func randomChange(r *rand.Rand, t schema.ContentType, name string) schema.Change {
	change := schema.Change{Type: t.Named()}
	fields := &change.Type.Fields
	if len(*fields) < 3 {
		*fields = append(*fields, field(name, schema.Text, unique))
		return change
	}
	i := r.IntN(len(*fields))
	f := &(*fields)[i]
	switch r.IntN(5) {
	case 0:
		*fields = append(*fields, field(name, schema.Text, func(f *schema.Field) { f.Translated = r.IntN(2) == 0 }))
	case 1:
		f.Name = name
	case 2:
		f.Translated = !f.Translated
	case 3:
		f.Hidden = !f.Hidden
	case 4:
		if !f.Hidden {
			f.Hidden = true
		} else {
			change.DeleteFields = append(change.DeleteFields, f.ID)
			*fields = slices.Delete(*fields, i, i+1)
		}
	}
	return change
}

func TestManyChangesAtTheSameTime(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	// Many application connections, so that the tenant work really overlaps.
	d := open(t, e.url+"&pool_max_conns=20")
	engine := schema.NewEngine(d)
	e.create("product", field("name", schema.Text), field("title", schema.Text, translated))

	var (
		applied, stale, busy, written atomic.Int64
		counter                       atomic.Int64
		wg                            sync.WaitGroup
	)
	// expected counts the errors that concurrent work can cause.
	expected := func(what string, err error, more ...cmsyv1.ErrorReason) bool {
		switch {
		case err == nil:
			return false
		case errors.Is(err, db.ErrTenantBusy):
			busy.Add(1)
		case detail(err).GetReason() == cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED:
			stale.Add(1)
		case slices.Contains(more, detail(err).GetReason()):
		default:
			t.Errorf("%s: %v", what, err)
		}
		return true
	}
	for worker := range 6 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(1, uint64(worker))) //nolint:gosec // A fixed seed for a test.
			for range 25 {
				types, _, err := engine.Types(ctx, e.tenant)
				if expected("types", err) {
					continue
				}
				change := randomChange(r, types[0], "f"+strconv.FormatInt(counter.Add(1), 10))
				plan, err := engine.Plan(ctx, e.tenant, change)
				// Entries can stop a change, for example a unique field.
				if expected("plan", err) || len(plan.Problems) > 0 {
					continue
				}
				_, err = engine.Apply(ctx, e.tenant, change, plan.Hash, confirmed(plan), true)
				if !expected("apply", err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED) {
					applied.Add(1)
				}
			}
		})
	}
	for _, code := range []string{"de", "fr"} {
		wg.Go(func() {
			for range 8 {
				_, err := engine.AddLocale(ctx, e.tenant, code, code)
				expected("add "+code, err)
				expected("default", engine.SetDefaultLocale(ctx, e.tenant, code), cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE)
				expected("default", engine.SetDefaultLocale(ctx, e.tenant, "en"))
				_, err = engine.UpdateLocale(ctx, e.tenant, code, nil, new(true))
				expected("hide "+code, err, cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE)
				expected("delete "+code, engine.DeleteLocale(ctx, e.tenant, code, code),
					cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE, cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN)
			}
		})
	}
	for worker := range 6 {
		wg.Go(func() {
			for i := range 40 {
				err := writeEntry(ctx, d, e.tenant, worker*1000+i)
				// Two writers can choose the same value of a unique field, which
				// is not the case here: each number is used one time.
				if !expected("write", err) {
					written.Add(1)
				}
			}
		})
	}
	wg.Wait()
	e.check()
	t.Logf("applied %d, stale %d, busy %d, written %d", applied.Load(), stale.Load(), busy.Load(), written.Load())
	if applied.Load() == 0 || written.Load() == 0 {
		t.Error("no work was done")
	}
}

func TestTwoAppliesOfOnePlan(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.create("product", field("name", schema.Text))
	for i := range 5 {
		change := e.edit("product", func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("f"+strconv.Itoa(i), schema.Text))
		})
		plan := e.plan(change)
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for j := range errs {
			wg.Go(func() { _, errs[j] = e.engine.Apply(ctx, e.tenant, change, plan.Hash, nil, true) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("results = %v", errs)
		}
		wantReason(t, "the other apply", errors.Join(errs...), cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
		e.check()
	}
}

// hold runs a read of the tenant that lasts until release is called.
func hold(t *testing.T, e *env) (release func()) {
	t.Helper()
	started, stop, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- e.d.InTenantSchema(context.Background(), e.tenant, func(tx pgx.Tx, _ int64) error {
			_, err := schema.Load(context.Background(), tx)
			close(started)
			<-stop
			return err
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	return sync.OnceFunc(func() {
		close(stop)
		must(t, <-done)
	})
}

func TestAReadStopsOnlyChangesOfItsTenant(t *testing.T) {
	ctx := context.Background()
	a := newEnv(t)
	b := newTenant(t, a.url, a.d, "b")
	a.create("product", field("name", schema.Text))
	b.create("product", field("name", schema.Text))
	change := func(e *env) schema.Change {
		return e.edit("product", func(t *schema.ContentType) { t.Label = "New" })
	}
	ofA, ofB := change(a), change(b)
	planA, planB := a.plan(ofA), b.plan(ofB)

	release := hold(t, a)
	defer release()
	start := time.Now()
	_, err := b.engine.Apply(ctx, b.tenant, ofB, planB.Hash, nil, true)
	must(t, err)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("the change of b waited %v", waited)
	}
	_, err = a.engine.Apply(ctx, a.tenant, ofA, planA.Hash, nil, true)
	if !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("a change during a read = %v", err)
	}
	// Other reads of the tenant still run.
	release()
	_, err = a.engine.Apply(ctx, a.tenant, ofA, planA.Hash, nil, true)
	must(t, err)
}

// block runs a change of the schema that lasts until release is called.
func block(t *testing.T, e *env) (release func()) {
	t.Helper()
	started, stop, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- e.d.ChangeSchema(context.Background(), e.tenant, func(_ pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
			close(started)
			<-stop
			return db.SchemaEvent{Action: "test"}, nil
		})
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal(err)
	}
	return sync.OnceFunc(func() {
		close(stop)
		must(t, <-done)
	})
}

func TestWorkWaitsForAChange(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	var before int64
	version := func() (v int64, err error) {
		err = e.d.InTenantSchema(ctx, e.tenant, func(_ pgx.Tx, got int64) error {
			v = got
			return nil
		})
		return v, err
	}
	before, err := version()
	must(t, err)

	// A read that started during a change sees the version after the change.
	release := block(t, e)
	result := make(chan int64, 1)
	go func() {
		v, err := version()
		if err != nil {
			t.Error(err)
		}
		result <- v
	}()
	time.Sleep(300 * time.Millisecond)
	select {
	case v := <-result:
		t.Fatalf("the read did not wait, version %d", v)
	default:
	}
	release()
	if v := <-result; v != before+1 {
		t.Errorf("version = %d, want %d", v, before+1)
	}

	// The wait has a limit.
	release = block(t, e)
	defer release()
	_, err = version()
	if !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("a read during a long change = %v", err)
	}
	_, err = e.engine.AddLocale(ctx, e.tenant, "sr", "Srpski")
	if !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("a second change = %v", err)
	}
}

func TestDeleteTenantDuringAChange(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	release := block(t, e)
	defer release()
	// The deletion waits for the row of the tenant and gives up.
	if err := e.d.DeleteTenant(ctx, e.tenant.ID); !errors.Is(err, db.ErrTenantBusy) {
		t.Errorf("delete during a long change = %v", err)
	}
	// The deletion goes on when the change ends.
	result := make(chan error, 1)
	go func() { result <- e.d.DeleteTenant(ctx, e.tenant.ID) }()
	time.Sleep(300 * time.Millisecond)
	release()
	must(t, <-result)
	_, err := e.engine.AddLocale(ctx, e.tenant, "sr", "Srpski")
	if !errors.Is(err, db.ErrTenantNotFound) {
		t.Errorf("change of a deleted tenant = %v", err)
	}
}

func TestChangesAndDeletionOfTenantsAtTheSameTime(t *testing.T) {
	ctx := context.Background()
	first := newEnv(t)
	for i := range 8 {
		e := newTenant(t, first.url, first.d, "t"+strconv.Itoa(i))
		e.create("product", field("title", schema.Text))
		change := e.edit("product", func(t *schema.ContentType) { at(t, "title").Translated = true })
		plan := e.plan(change)
		var (
			wg                      sync.WaitGroup
			applyError, deleteError error
		)
		wg.Go(func() { _, applyError = e.engine.Apply(ctx, e.tenant, change, plan.Hash, nil, true) })
		wg.Go(func() {
			// Start at different times of the change.
			time.Sleep(time.Duration(i) * 3 * time.Millisecond)
			deleteError = e.d.DeleteTenant(ctx, e.tenant.ID)
		})
		wg.Wait()
		if applyError != nil && !errors.Is(applyError, db.ErrTenantBusy) && !errors.Is(applyError, db.ErrTenantNotFound) {
			t.Errorf("apply = %v", applyError)
		}
		if deleteError != nil && !errors.Is(deleteError, db.ErrTenantBusy) {
			t.Errorf("delete = %v", deleteError)
		}
		if deleteError == nil {
			left := first.strings("SELECT count(*)::text FROM pg_namespace WHERE nspname = 't_' || $1", e.tenant.Key)
			if left[0] != "0" {
				t.Error("the schema of a deleted tenant is there")
			}
		}
	}
}
