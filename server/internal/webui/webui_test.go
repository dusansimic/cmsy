package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	handler := Handler(fstest.MapFS{
		"index.html":        {Data: []byte("<html>app</html>")},
		"favicon.svg":       {Data: []byte("<svg/>")},
		"assets/app-a1b.js": {Data: []byte("app()")},
		".gitkeep":          {},
	})
	const immutable = "public, max-age=31536000, immutable"

	tests := []struct {
		method, path string
		status       int
		body, cache  string
	}{
		{"GET", "/", 200, "<html>app</html>", "no-cache"},
		{"GET", "/index.html", 200, "<html>app</html>", "no-cache"},
		{"GET", "/t/bakery/login", 200, "<html>app</html>", "no-cache"},
		{"GET", "/favicon.svg", 200, "<svg/>", "no-cache"},
		{"GET", "/.gitkeep", 200, "<html>app</html>", "no-cache"},
		{"GET", "/../../etc/passwd", 200, "<html>app</html>", "no-cache"},
		{"HEAD", "/", 200, "", "no-cache"},
		{"GET", "/assets/app-a1b.js", 200, "app()", immutable},
		{"GET", "/assets/old-hash.js", 404, "404 page not found\n", ""},
		{"POST", "/", 405, "method not allowed\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := rec.Body.String(); got != tt.body {
				t.Errorf("body = %q, want %q", got, tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
		})
	}
}

func TestHandlerWithoutBuild(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not built") {
		t.Errorf("status = %d, body = %q", rec.Code, rec.Body)
	}
}

func TestDist(t *testing.T) {
	if _, err := Dist(); err != nil {
		t.Fatal(err)
	}
}
