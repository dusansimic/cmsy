package auth

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/dusansimic/cmsy/server/internal/db"
)

func TestSessionTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		used := time.Now()
		time.Sleep(5*time.Minute - time.Second)
		if needsTouch(time.Now(), used) {
			t.Error("touch before 5 minutes")
		}
		time.Sleep(time.Second)
		if !needsTouch(time.Now(), used) {
			t.Error("no touch after 5 minutes")
		}
		// A session is valid while its last use is after IdleSince.
		time.Sleep(7*24*time.Hour - 5*time.Minute - time.Second)
		if !used.After(IdleSince(time.Now())) {
			t.Error("idle before 7 days")
		}
		time.Sleep(time.Second)
		if used.After(IdleSince(time.Now())) {
			t.Error("not idle after 7 days")
		}
	})
}

func TestSessionCookie(t *testing.T) {
	tenant := &Call{Tenant: &db.Tenant{Key: "k3f9x2abcd"}}
	deployment := &Call{Deployment: true, Tenant: tenant.Tenant}
	tests := map[string]struct {
		publicURL string
		call      *Call
		want      string
	}{
		"tenant over http": {
			"http://localhost:5173", tenant,
			"cmsy_k3f9x2abcd=v; Path=/; Max-Age=2592000; HttpOnly; SameSite=Lax",
		},
		"tenant over https": {
			"https://cms.example.com", tenant,
			"__Host-cmsy_k3f9x2abcd=v; Path=/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax",
		},
		"deployment admin": {
			"https://cms.example.com", deployment,
			"__Host-cmsy_admin=v; Path=/; Max-Age=2592000; HttpOnly; Secure; SameSite=Lax",
		},
	}
	for name, tt := range tests {
		public, err := url.Parse(tt.publicURL)
		if err != nil {
			t.Fatal(err)
		}
		a := New(nil, public, nil)
		got := a.cookie(tt.call, "v", int(sessionLifetime/time.Second))
		if got.String() != tt.want {
			t.Errorf("%s: %q", name, got.String())
		}
		if err := got.Valid(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		removed := a.cookie(tt.call, "", -1)
		if removed.Name != got.Name || removed.MaxAge != -1 || removed.SameSite != http.SameSiteLaxMode {
			t.Errorf("%s: removal cookie %q", name, removed.String())
		}
	}
}

func TestShortenUserAgent(t *testing.T) {
	got := shorten(strings.Repeat("a", maxUserAgent-1) + "žž\xff")
	if len(got) > maxUserAgent || !utf8.ValidString(got) || got != strings.Repeat("a", maxUserAgent-1) {
		t.Errorf("%d bytes: %q", len(got), got)
	}
}
