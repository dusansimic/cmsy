//go:build integration

package db_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

// Postgres can keep an old list of the roles of a connection, if a role changes
// while it builds that list. The connection then refuses a new tenant.
func TestNewTenantWorksOnEveryConnection(t *testing.T) {
	const connections, roles = 4, 1000
	ctx := t.Context()
	d := open(t, fmt.Sprintf("%s&pool_max_conns=%d", testenv.Database(t), connections))
	base := create(t, d, "base", "en")
	// With many roles, the list is slow to build, so the change hits it often.
	// Roles are for the whole server, so they go away at the end.
	exec := func(ctx context.Context, statement string) {
		t.Helper()
		if _, err := d.OwnerPool().Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	each := func(statement string) string {
		return fmt.Sprintf("DO $$ BEGIN FOR i IN 1..%d LOOP %s; END LOOP; END $$", roles, statement)
	}
	exec(ctx, each(`EXECUTE format('CREATE ROLE many_%s', i);
		EXECUTE format('GRANT many_%s TO CURRENT_USER WITH INHERIT FALSE, SET TRUE', i)`))
	t.Cleanup(func() { exec(context.Background(), each(`EXECUTE format('DROP ROLE many_%s', i)`)) })

	noop := func(pgx.Tx) error { return nil }
	start := time.Now()
	for round := 0; !t.Failed() && time.Since(start) < 3*time.Second; round++ {
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range connections {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
					}
					if err := d.InTenant(context.Background(), base, noop); err != nil {
						t.Error(err)
						return
					}
				}
			})
		}
		// The connections build their lists again after this change, and the new
		// tenant comes in that time.
		exec(ctx, "REVOKE SET OPTION FOR many_1 FROM CURRENT_USER")
		exec(ctx, "GRANT many_1 TO CURRENT_USER WITH INHERIT FALSE, SET TRUE")
		time.Sleep(time.Duration(round%20) * time.Millisecond)
		// Only the role and the empty schema, so InTenant says "offline" after
		// it entered.
		id, _, err := d.StartTenant(ctx, db.NewTenant{Slug: fmt.Sprintf("t%d", round), Name: "T", DefaultLocale: "en"})
		close(stop)
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
		tenant, err := d.TenantByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		// Both ways to enter a tenant.
		for i := range connections {
			wg.Go(func() {
				var err error
				if i%2 == 0 {
					err = d.InTenant(ctx, tenant, noop)
				} else {
					err = d.InTenantSchema(ctx, tenant, func(pgx.Tx, int64) error { return nil })
				}
				if !errors.Is(err, db.ErrTenantOffline) {
					t.Errorf("round %d: %v", round, err)
				}
			})
		}
		wg.Wait()
	}
}

// A role that the login role cannot use stays refused. Each try uses another
// connection, and fn never runs.
func TestRefusedTenantRole(t *testing.T) {
	ctx := t.Context()
	d := open(t, oneConnection(testenv.Database(t)))
	a, b := create(t, d, "a", "en"), create(t, d, "b", "en")
	role := schemaOf(a)
	if _, err := d.OwnerPool().Exec(ctx, "REVOKE "+role+" FROM CURRENT_USER"); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for what, enter := range map[string]func() error{
		"InTenant": func() error {
			return d.InTenant(ctx, a, func(pgx.Tx) error { ran++; return nil })
		},
		"InTenantSchema": func() error {
			return d.InTenantSchema(ctx, a, func(pgx.Tx, int64) error { ran++; return nil })
		},
	} {
		before := d.AppPool().Stat().AcquireCount()
		wantCode(t, what, refused, enter())
		if tries := d.AppPool().Stat().AcquireCount() - before; tries != 3 {
			t.Errorf("%s: %d tries, want 3", what, tries)
		}
	}
	if ran != 0 {
		t.Errorf("fn ran %d times", ran)
	}
	// The other tenant works. An error of fn does not start it again.
	err := d.InTenant(ctx, b, func(tx pgx.Tx) error {
		ran++
		_, err := tx.Exec(ctx, "SELECT * FROM "+role+".locales")
		return err
	})
	wantCode(t, "another schema", refused, err)
	if ran != 1 {
		t.Errorf("fn ran %d times, want 1", ran)
	}
}
