//go:build integration

package server

import (
	"log/slog"
	"strings"
	"testing"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

// A wrong CMSY_SECRET_KEY stops nothing, so the start says that stored secrets
// cannot be read.
func TestStartWarnsAboutLostSecrets(t *testing.T) {
	s := newSSO(t)
	s.save(t, "a")
	admin := s.member(t, s.root, "a", cmsyv1.Role_ROLE_ADMIN)
	h := addHook(t, admin.browser, "https://example.com/hook", 0, published)
	addHook(t, admin.browser, "https://example.com/other", 0, published)

	// start starts one more server with the key and gives its warning about
	// the secrets.
	start := func(key string) string {
		t.Helper()
		logs := &syncBuffer{}
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer slog.SetDefault(previous)
		cfg := testConfig(s.databaseURL, testenv.VersityGW(t))
		cfg.SecretKey = []byte(key)
		other, err := New(t.Context(), cfg, "test")
		must(t, err)
		other.Close()
		for line := range strings.Lines(logs.String()) {
			if strings.Contains(line, "CMSY_SECRET_KEY") {
				if strings.Contains(line, "whsec_") || strings.Contains(line, oidcSecret) || strings.Contains(line, h.secret) {
					t.Errorf("the log has a secret: %s", line)
				}
				return line
			}
		}
		return ""
	}
	const right, wrong = "0123456789abcdef0123456789abcdef", "another-0123456789abcdef01234567"

	if line := start(right); line != "" {
		t.Errorf("with the right key: %s", line)
	}
	line := start(wrong)
	for _, part := range []string{"level=WARN", "login_providers=1", "webhooks=2"} {
		if !strings.Contains(line, part) {
			t.Errorf("with a wrong key: %q does not have %q", line, part)
		}
	}
}
