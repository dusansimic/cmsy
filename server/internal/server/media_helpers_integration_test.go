//go:build integration

// Helpers for the tests of the media library: test files, the upload and the
// public address.
package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/storage"
)

const (
	hostileSVG = `<?xml version="1.0"?>
<!DOCTYPE svg [<!ENTITY a SYSTEM "file:///etc/passwd">]>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="10" height="10">
<script>alert(document.cookie)</script><image xlink:href="http://127.0.0.1:1/x.png"/><text>&a;</text></svg>`
	htmlPage = `<!DOCTYPE html><html><body><script>alert(document.cookie)</script></body></html>`
	// A file that starts as a WebM video.
	webm = "\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm" +
		"\x42\x87\x81\x04\x42\x85\x81\x02"
)

// uploaded is the answer of an upload.
type uploaded struct {
	status int
	answer *cmsyv1.UploadAnswer
	header http.Header
}

// send sends an upload. asset is empty for a new asset. change can change the
// request.
func (b *browser) send(
	t testing.TB, slug, asset, name string, body io.Reader, change ...func(*http.Request),
) uploaded {
	t.Helper()
	address := b.app.url + "/upload/" + slug
	if asset != "" {
		address += "/" + asset
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, address, body)
	must(t, err)
	req.Header.Set("Cmsy-File-Name", url.PathEscape(name))
	for _, f := range change {
		f(req)
	}
	res, err := (&http.Client{Jar: b.jar, Timeout: time.Minute}).Do(req)
	must(t, err)
	defer func() { must(t, res.Body.Close()) }()
	raw, err := io.ReadAll(res.Body)
	must(t, err)
	out := uploaded{status: res.StatusCode, header: res.Header}
	if res.Header.Get("Content-Type") == "application/json" {
		out.answer = &cmsyv1.UploadAnswer{}
		must(t, protojson.Unmarshal(raw, out.answer))
	}
	return out
}

// upload adds a new asset to the tenant of the browser.
func (b *browser) upload(t testing.TB, name string, file []byte) *cmsyv1.Asset {
	t.Helper()
	res := b.send(t, b.tenant, "", name, bytes.NewReader(file))
	if res.status != http.StatusOK {
		t.Fatalf("upload of %s: %d %v", name, res.status, res.answer)
	}
	return res.answer.GetAsset()
}

// refused checks that an upload fails in the expected way.
func (b *browser) refused(
	t testing.TB, step, asset, name string, file []byte, status int, code cmsyv1.UploadError,
) {
	t.Helper()
	res := b.send(t, b.tenant, asset, name, bytes.NewReader(file))
	if res.status != status || res.answer.GetError() != code || res.answer.GetAsset() != nil {
		t.Errorf("%s: %d %v, want %d %v", step, res.status, res.answer, status, code)
	}
}

type fetched struct {
	status int
	header http.Header
	body   []byte
}

// fetch reads a public address as a visitor without cookies. It does not follow
// a redirect.
func (a *app) fetch(t testing.TB, method, path string, header ...string) fetched {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, a.url+path, nil)
	must(t, err)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	client := &http.Client{
		Timeout:       time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	must(t, err)
	defer func() { must(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	must(t, err)
	return fetched{res.StatusCode, res.Header, body}
}

func (a *app) get(t testing.TB, path string, header ...string) fetched {
	t.Helper()
	return a.fetch(t, http.MethodGet, path, header...)
}

// files returns the keys of all files in the storage, sorted.
func (a *app) files(t testing.TB) []string {
	t.Helper()
	keys := []string{}
	must(t, a.server.jobs.Storage.List(context.Background(), "", func(o storage.Object) error {
		keys = append(keys, o.Key)
		return nil
	}))
	slices.Sort(keys)
	return keys
}

// pictureInfo gives all header fields of a picture, as vips reads them.
func pictureInfo(t testing.TB, data []byte) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "picture")
	must(t, os.WriteFile(file, data, 0o600))
	out, err := exec.CommandContext(context.Background(), "vipsheader", "-a", file).CombinedOutput() //nolint:gosec // our file
	if err != nil {
		t.Fatalf("vipsheader: %v: %s", err, out)
	}
	// The first line starts with the name of the file.
	return strings.TrimPrefix(string(out), file)
}

// owner runs a statement as the login role of cmsy, which owns the tables of
// the tenants and of the jobs. It returns the first column.
func (a *app) owner(t testing.TB, query string, args ...any) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, a.databaseURL)
	must(t, err)
	defer func() { must(t, conn.Close(ctx)) }()
	rows, err := conn.Query(ctx, query, args...)
	must(t, err)
	values, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(t, err)
	return values
}

// withComment adds a comment segment to a JPEG file.
func withComment(jpeg []byte, text string) []byte {
	out := append([]byte{}, jpeg[:2]...)
	// The length of the segment counts its own two bytes.
	out = append(out, 0xff, 0xfe)
	out = binary.BigEndian.AppendUint16(out, uint16(len(text)+2)) //nolint:gosec // The test texts are a few bytes long.
	out = append(out, text...)
	return append(out, jpeg[2:]...)
}

// pending gives the files of the uploads that the tenant with the key notes.
func (a *app) pending(t testing.TB, key string) []string {
	t.Helper()
	return a.owner(t, "SELECT file_id::text FROM t_"+key+".pending_uploads ORDER BY 1")
}

// runJob makes the jobs of the kind due now and waits until they are done.
func (a *app) runJob(t testing.TB, kind string) {
	t.Helper()
	a.waitFor(t, "there is a job "+kind, func() bool {
		return len(a.owner(t, `UPDATE river.river_job SET state = 'available', scheduled_at = now(),
			finalized_at = NULL, attempt = 0 WHERE kind = $1 AND state <> 'running' RETURNING kind`, kind)) > 0
	})
	a.waitFor(t, "the job "+kind, func() bool {
		return len(a.owner(t, "SELECT kind FROM river.river_job WHERE kind = $1 AND state <> 'completed'", kind)) == 0
	})
}

func (a *app) waitFor(t testing.TB, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(time.Minute); !done(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timeout: %s\n%s", what, a.logs.String())
		}
	}
}

func mediaField(name string, many bool, options ...fieldOption) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Media{
		Media: &cmsyv1.MediaSettings{Multiple: many},
	}}, options)
}
