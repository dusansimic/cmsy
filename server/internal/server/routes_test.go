package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
)

func testHandler(t *testing.T, checks map[string]check) http.Handler {
	t.Helper()
	handler, err := newHandler(handlerConfig{
		version:   "1.2.3",
		publicURL: &url.URL{Scheme: "https", Host: "cms.example.com"},
		web:       fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}},
		checks:    checks,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func request(t *testing.T, h http.Handler, method, target string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader("{}"))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestRoutes(t *testing.T) {
	h := testHandler(t, nil)
	tests := []struct {
		method, path string
		status       int
		app          bool
	}{
		{"GET", "/", 200, true},
		{"GET", "/admin/tenants", 200, true},
		{"GET", "/healthz", 200, false},
		{"GET", "/rpc/", 404, false},
		{"GET", "/rpc/cmsy.v1.SystemService/Missing", 404, false},
		{"GET", "/rpc/cmsy.v1.Missing/Get", 404, false},
		{"GET", "/api/", 404, false},
		{"GET", "/api/v1/entries", 404, false},
		{"POST", "/api/v1/entries", 404, false},
	}
	for _, tt := range tests {
		rec := request(t, h, tt.method, tt.path, nil)
		if rec.Code != tt.status {
			t.Errorf("%s %s: status = %d, want %d", tt.method, tt.path, rec.Code, tt.status)
		}
		if got := strings.Contains(rec.Body.String(), "<html>"); got != tt.app {
			t.Errorf("%s %s: web app = %v, want %v", tt.method, tt.path, got, tt.app)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s %s: security headers are missing", tt.method, tt.path)
		}
	}
}

func TestGetInfo(t *testing.T) {
	srv := httptest.NewServer(testHandler(t, nil))
	defer srv.Close()

	client := cmsyv1connect.NewSystemServiceClient(
		connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL+"/rpc")))
	res, err := client.GetInfo(t.Context(), &cmsyv1.GetInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetVersion() != "1.2.3" {
		t.Errorf("version = %q", res.GetVersion())
	}
}

func TestCrossOrigin(t *testing.T) {
	h := testHandler(t, nil)
	const path = "/rpc/cmsy.v1.SystemService/GetInfo"
	tests := map[string]struct {
		header map[string]string
		status int
	}{
		"not a browser":  {nil, 200},
		"same origin":    {map[string]string{"Sec-Fetch-Site": "same-origin"}, 200},
		"public address": {map[string]string{"Origin": "https://cms.example.com", "Sec-Fetch-Site": "cross-site"}, 200},
		"other site":     {map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, 403},
		"old browser":    {map[string]string{"Origin": "https://evil.example"}, 403},
	}
	for name, tt := range tests {
		header := map[string]string{"Content-Type": "application/json"}
		for k, v := range tt.header {
			header[k] = v
		}
		if rec := request(t, h, http.MethodPost, path, header); rec.Code != tt.status {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tt.status, rec.Body)
		}
	}
}

func TestReadiness(t *testing.T) {
	ok := func(context.Context) error { return nil }
	broken := func(context.Context) error { return errors.New("dial tcp 10.0.0.7:5432: refused") }

	tests := map[string]struct {
		checks map[string]check
		status int
		want   readyResponse
	}{
		"ready": {
			map[string]check{"postgres": ok, "s3": ok},
			200,
			readyResponse{Status: "ok", Checks: map[string]string{"postgres": "ok", "s3": "ok"}},
		},
		"not ready": {
			map[string]check{"postgres": broken, "s3": ok},
			503,
			readyResponse{Status: "unavailable", Checks: map[string]string{"postgres": "failed", "s3": "ok"}},
		},
	}
	for name, tt := range tests {
		rec := request(t, testHandler(t, tt.checks), http.MethodGet, "/readyz", nil)
		if rec.Code != tt.status {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, tt.status)
		}
		if strings.Contains(rec.Body.String(), "10.0.0.7") {
			t.Errorf("%s: the body shows an internal error: %s", name, rec.Body)
		}
		var got readyResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Status != tt.want.Status || got.Checks["postgres"] != tt.want.Checks["postgres"] ||
			got.Checks["s3"] != tt.want.Checks["s3"] {
			t.Errorf("%s: body = %+v, want %+v", name, got, tt.want)
		}
	}
}

// Browsers must keep using https, but only for this host name.
func TestStrictTransportSecurity(t *testing.T) {
	for scheme, want := range map[string]string{"https": "max-age=31536000", "http": ""} {
		h, err := newHandler(handlerConfig{
			publicURL: &url.URL{Scheme: scheme, Host: "cms.example.com"},
			web:       fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/", "/healthz", "/api/v1/nothing"} {
			if got := request(t, h, "GET", path, nil).Header().Get("Strict-Transport-Security"); got != want {
				t.Errorf("%s %s: header = %q, want %q", scheme, path, got, want)
			}
		}
	}
}
