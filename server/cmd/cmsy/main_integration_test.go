//go:build integration

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestAdminResetPassword(t *testing.T) {
	databaseURL := testenv.Database(t)
	settings := env(map[string]string{"DATABASE_URL": databaseURL, "CMSY_PUBLIC_URL": "https://cms.example.com"})
	reset := func() (string, error) {
		var out strings.Builder
		err := run(t.Context(), []string{"admin", "reset-password"}, settings, &out)
		return out.String(), err
	}

	if _, err := reset(); err == nil || !strings.Contains(err.Error(), "no deployment admin") {
		t.Errorf("without an admin: %v", err)
	}
	addAdmin(t.Context(), t, databaseURL)
	out, err := reset()
	if err != nil || !strings.Contains(out, "\nhttps://cms.example.com/admin/reset#") {
		t.Errorf("output = %q, %v", out, err)
	}
}

func addAdmin(ctx context.Context, t *testing.T, databaseURL string) {
	t.Helper()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	for _, statement := range []string{
		"SET ROLE cmsy_deploy",
		`INSERT INTO platform.users (email, name, role, status)
			VALUES ('root@example.com', 'Root', 'deployment_admin', 'active')`,
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
}
