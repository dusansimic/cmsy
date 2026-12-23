// Package webui serves the web app that is built into the binary.
//
// The folder dist is empty in git. The image build copies the output of
// "pnpm --dir web build" into it before "go build".
package webui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var embedded embed.FS

const index = "index.html"

// Dist returns the files of the built web app.
func Dist() (fs.FS, error) {
	return fs.Sub(embedded, "dist")
}

// Handler serves a single page app. Unknown paths get index.html, so that the
// app can handle its own routes.
func Handler(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")

		// The names of the files in assets/ contain a hash of their content.
		if strings.HasPrefix(name, "assets/") {
			if !serve(w, r, files, name, "public, max-age=31536000, immutable") {
				http.NotFound(w, r)
			}
			return
		}
		if name != "" && !strings.HasPrefix(path.Base(name), ".") && serve(w, r, files, name, "no-cache") {
			return
		}
		if !serve(w, r, files, index, "no-cache") {
			http.Error(w, "the web app is not built into this binary", http.StatusNotFound)
		}
	})
}

// serve writes one file. It returns false if there is no such file.
func serve(w http.ResponseWriter, r *http.Request, files fs.FS, name, cacheControl string) bool {
	info, err := fs.Stat(files, name)
	if err != nil || info.IsDir() {
		return false
	}
	content, err := fs.ReadFile(files, name)
	if err != nil {
		return false
	}
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
	return true
}
