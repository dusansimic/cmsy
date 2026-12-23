package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(name string) string { return m[name] }
}

func TestVersion(t *testing.T) {
	var out strings.Builder
	if err := run(t.Context(), []string{"version"}, env(nil), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "dev\n" {
		t.Errorf("output = %q", out.String())
	}
}

func TestBadArguments(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {"version", "extra"}, {"admin"}, {"admin", "nope"}, {"admin", "reset-password", "extra"}} {
		if err := run(t.Context(), args, env(nil), &strings.Builder{}); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestHealthURL(t *testing.T) {
	tests := map[string]string{
		"":              "http://127.0.0.1:8080/healthz",
		":9000":         "http://127.0.0.1:9000/healthz",
		"0.0.0.0:9000":  "http://127.0.0.1:9000/healthz",
		"[::]:9000":     "http://[::1]:9000/healthz",
		"10.1.2.3:8080": "http://10.1.2.3:8080/healthz",
	}
	for listen, want := range tests {
		if got, err := healthURL(listen); err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v, want %q", listen, got, err, want)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	defer srv.Close()
	listen := env(map[string]string{"CMSY_LISTEN": strings.TrimPrefix(srv.URL, "http://")})

	if err := healthcheck(t.Context(), listen); err != nil {
		t.Errorf("healthy server: %v", err)
	}
	status = http.StatusServiceUnavailable
	if err := healthcheck(t.Context(), listen); err == nil {
		t.Error("unhealthy server was accepted")
	}
}
