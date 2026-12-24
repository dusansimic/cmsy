//go:build integration

// The background jobs, which remove files. A wrong removal cannot be repaired.
package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

func (a *app) put(t testing.TB, keys ...string) {
	t.Helper()
	for _, key := range keys {
		must(t, a.server.jobs.Storage.Put(context.Background(), key, strings.NewReader("x"), 1, "text/plain"))
	}
}

func without(all []string, remove ...string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(k string) bool { return slices.Contains(remove, k) })
}

// under gives the keys that start with the prefix.
func under(all []string, prefix string) []string {
	return slices.DeleteFunc(slices.Clone(all), func(k string) bool { return !strings.HasPrefix(k, prefix) })
}

func TestMediaFileRemoval(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	gone := c.writer.upload(t, "gone.png", testfiles.PNG(t, testfiles.Noise(400, 300)))
	stays := c.writer.upload(t, "stays.png", testfiles.PNG(t, testfiles.Noise(400, 300)))
	c.writer.send(t, "a", gone.GetId(), "gone2.png", strings.NewReader(string(testfiles.PNG(t, testfiles.Noise(40, 30)))))
	equal(t, "resize", a.get(t, gone.GetUrl()+"?w=320").status, 200)
	equal(t, "resize", a.get(t, stays.GetUrl()+"?w=320").status, 200)
	key := keyOf(t, gone)
	all := a.files(t)
	goneFiles := under(all, key+"/"+gone.GetId()+"/")
	equal(t, "files of the asset", len(goneFiles), 3)

	must(t, deleteAsset(c.writer, gone.GetId()))
	// The address stops at once, the files stay for 7 days.
	res := a.get(t, gone.GetUrl())
	if res.status != 404 || res.header.Get("Cache-Control") != "no-store" {
		t.Errorf("deleted: %d", res.status)
	}
	equal(t, "deleted resize", a.get(t, gone.GetUrl()+"?w=320").status, 404)
	equal(t, "files", a.files(t), all)
	due := a.owner(t, `SELECT (scheduled_at - now() BETWEEN interval '6 days 23 hours' AND interval '7 days')::text
		FROM river.river_job WHERE kind = 'cmsy.asset_files'`)
	equal(t, "time of the job", due, []string{"true"})
	equal(t, "audit", a.strings(t, "SELECT action FROM platform.audit_log WHERE action = 'asset.deleted'"),
		[]string{"asset.deleted"})

	// A role of a tenant sees only its own jobs and cannot make others.
	a.tenant(t, c.root, "b")
	tenant, err := a.server.db.TenantBySlug(ctx, "b")
	must(t, err)
	must(t, a.server.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM river.river_job").Scan(&n); err != nil {
			return err
		}
		equal(t, "jobs of others", n, 0)
		return nil
	}))
	err = a.server.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO river.river_job (kind, args, max_attempts)
			VALUES ('cmsy.tenant_files', json_build_object('tenant_id', gen_random_uuid(), 'key', $1::text), 1)`, key)
		return err
	})
	if err == nil {
		t.Error("a tenant made a job of another tenant")
	}

	// The job never removes the files of an asset that exists.
	stayID := uuid.MustParse(stays.GetId())
	own, err := a.server.db.TenantBySlug(ctx, "a")
	must(t, err)
	if err := a.server.jobs.Media.RemoveDeletedAsset(ctx, own, stayID); err == nil {
		t.Error("removed the files of an asset that exists")
	}
	for _, wrong := range []string{key, "", "a", "aaaaaaaaaa/x", "../aaaaaaa"} {
		if err := a.server.jobs.Media.RemoveTenantFiles(ctx, wrong); err == nil {
			t.Errorf("RemoveTenantFiles(%q) worked", wrong)
		}
	}
	equal(t, "files", a.files(t), all)

	// The job also works after some files are gone already.
	must(t, a.server.jobs.Storage.Delete(ctx, goneFiles[0]))
	a.runJob(t, "cmsy.asset_files")
	equal(t, "files after the job", a.files(t), without(all, goneFiles...))
	a.runJob(t, "cmsy.asset_files")
	equal(t, "files after the job ran again", a.files(t), without(all, goneFiles...))
}

// note adds the row of an upload that did not end.
func (a *app) note(t testing.TB, key, asset, file string) {
	t.Helper()
	a.owner(t, "INSERT INTO t_"+key+".pending_uploads (file_id, asset_id) VALUES ($1::text::uuid, $2::text::uuid)"+
		" RETURNING file_id::text", file, asset)
}

// fileID gives the file ID of the newest version of the asset.
func (a *app) fileID(t testing.TB, asset *cmsyv1.Asset) string {
	t.Helper()
	return a.owner(t, "SELECT file_id::text FROM t_"+keyOf(t, asset)+".asset_versions"+
		" WHERE asset_id = $1::text::uuid ORDER BY version DESC LIMIT 1", asset.GetId())[0]
}

func TestMediaAbandonedUploads(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	stays := c.writer.upload(t, "stays.png", testfiles.PNG(t, testfiles.Noise(400, 300)))
	equal(t, "resize", a.get(t, stays.GetUrl()+"?w=320").status, 200)
	waits := c.writer.upload(t, "waits.txt", []byte("waits for its job"))
	must(t, deleteAsset(c.writer, waits.GetId()))
	key := keyOf(t, stays)
	equal(t, "noted uploads", a.pending(t, key), []string{})
	equal(t, "files", len(a.files(t)), 3)

	// A new version and a new asset whose uploads did not end.
	next, lost, fresh := uuid.New().String(), uuid.New().String(), uuid.NewV7().String()
	abandoned := []string{
		key + "/" + stays.GetId() + "/" + next + "/original",
		key + "/" + fresh + "/" + lost + "/original",
	}
	// Files without a row stay. An older copy of the database does not know the
	// newer files.
	unknown := []string{
		key + "/" + stays.GetId() + "/" + uuid.New().String() + "/original",
		key + "/" + uuid.NewV7().String() + "/" + uuid.New().String() + "/original",
		key + "/notes.txt",
	}
	a.put(t, abandoned...)
	a.put(t, unknown...)
	a.note(t, key, stays.GetId(), next)
	a.note(t, key, fresh, lost)
	// A row whose file has a version costs no file.
	a.note(t, key, stays.GetId(), a.fileID(t, stays))
	all := a.files(t)

	tenant, err := a.server.db.TenantBySlug(ctx, "a")
	must(t, err)
	library := a.server.jobs.Media
	n, err := library.RemoveAbandonedUploads(ctx, tenant, time.Now().Add(-23*time.Hour))
	must(t, err)
	equal(t, "young uploads", n, 0)
	a.runJob(t, "cmsy.daily")
	equal(t, "files", a.files(t), all)
	equal(t, "noted uploads", len(a.pending(t, key)), 3)

	a.owner(t, "UPDATE t_"+key+".pending_uploads SET started_at = now() - interval '25 hours' RETURNING file_id::text")
	a.runJob(t, "cmsy.daily")
	equal(t, "files", a.files(t), without(all, abandoned...))
	equal(t, "noted uploads", a.pending(t, key), []string{})
	equal(t, "address", a.get(t, stays.GetUrl()).status, 200)
}

// An older copy of the database runs once with the same bucket. Then the right
// database runs again.
func TestMediaOlderDatabase(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	old := c.writer.upload(t, "old.txt", []byte("old"))
	fresh := c.writer.upload(t, "fresh.txt", []byte("after the backup"))
	key := keyOf(t, old)
	// The older database does not have the newer rows.
	a.owner(t, "CREATE TABLE t_"+key+".keep AS SELECT * FROM t_"+key+".asset_versions WHERE asset_id = $1::text::uuid", fresh.GetId())
	a.owner(t, "DELETE FROM t_"+key+".asset_versions WHERE asset_id = $1::text::uuid RETURNING file_name", fresh.GetId())
	tenant, err := a.server.db.TenantBySlug(ctx, "a")
	must(t, err)
	// Also days later.
	n, err := a.server.jobs.Media.RemoveAbandonedUploads(ctx, tenant, time.Now().Add(3*24*time.Hour))
	must(t, err)
	equal(t, "removed", n, 0)
	a.runJob(t, "cmsy.daily")
	a.owner(t, "INSERT INTO t_"+key+".asset_versions SELECT * FROM t_"+key+".keep RETURNING file_name")
	equal(t, "old", a.get(t, old.GetUrl()).status, 200)
	equal(t, "fresh", a.get(t, fresh.GetUrl()).status, 200)
}

// After a restore, a version number is used again. The address must be new,
// because caches keep a file for a year.
func TestMediaVersionAfterRestore(t *testing.T) {
	c := newCMS(t)
	a := c.app
	one := c.writer.upload(t, "p.txt", []byte("one"))
	key := keyOf(t, one)
	two := c.writer.send(t, "a", one.GetId(), "p.txt", strings.NewReader("two")).answer.GetAsset()
	equal(t, "version 2", string(a.get(t, two.GetUrl()).body), "two")
	// The restored database does not have version 2.
	a.owner(t, "DELETE FROM t_"+key+".asset_versions WHERE version = 2 RETURNING file_name")
	a.owner(t, "UPDATE t_"+key+".assets SET version = 1 RETURNING kind")
	again := c.writer.send(t, "a", one.GetId(), "p.txt", strings.NewReader("other")).answer.GetAsset()
	equal(t, "number", again.GetVersion(), int32(2))
	if again.GetUrl() == two.GetUrl() {
		t.Errorf("the address %s names two files", again.GetUrl())
	}
	equal(t, "new address", string(a.get(t, again.GetUrl()).body), "other")
	equal(t, "old address", a.get(t, two.GetUrl()).status, 404)
}

// failingS3 is a proxy to the storage that can refuse deletions.
func failingS3(t *testing.T, endpoint string) (string, *atomic.Bool) {
	t.Helper()
	refuse := &atomic.Bool{}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: "http", Host: endpoint})
		// The signature has the host of the request.
		r.Out.Host = r.In.Host
	}}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() && (r.Method == http.MethodDelete || r.URL.Query().Has("delete")) {
			http.Error(w, "refused by the test", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://"), refuse
}

// A removal that fails keeps the row, so the next day does it.
func TestMediaRemovalFails(t *testing.T) {
	ctx := context.Background()
	var refuse *atomic.Bool
	a := newApp(t, func(cfg *config.Config) {
		cfg.S3.Endpoint, refuse = failingS3(t, cfg.S3.Endpoint)
	})
	root := a.admin(t)
	a.tenant(t, root, "a")
	writer := a.member(t, root, "a", cmsyv1.Role_ROLE_WRITER)
	key := a.strings(t, "SELECT key FROM platform.tenants")[0]

	// The upload fails, and its file cannot be removed at once.
	refuse.Store(true)
	photograph := testfiles.JPEG(t, 400, 300)
	writer.refused(t, "cut", "", "cut.jpg", photograph[:len(photograph)/2], 422,
		cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE)
	equal(t, "files", len(a.files(t)), 1)
	equal(t, "noted uploads", len(a.pending(t, key)), 1)

	tenant, err := a.server.db.TenantBySlug(ctx, "a")
	must(t, err)
	later := time.Now().Add(25 * time.Hour)
	if n, err := a.server.jobs.Media.RemoveAbandonedUploads(ctx, tenant, later); err == nil || n != 0 {
		t.Errorf("removed %d, %v", n, err)
	}
	equal(t, "files", len(a.files(t)), 1)
	equal(t, "noted uploads", len(a.pending(t, key)), 1)

	refuse.Store(false)
	n, err := a.server.jobs.Media.RemoveAbandonedUploads(ctx, tenant, later)
	must(t, err)
	equal(t, "removed", n, 1)
	equal(t, "files", a.files(t), []string{})
	equal(t, "noted uploads", a.pending(t, key), []string{})
}

// An upload is so slow that the daily job takes its row. It must not add a
// version for a file that the job removes.
func TestMediaVerySlowUpload(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	key := a.strings(t, "SELECT key FROM platform.tenants")[0]
	tenant, err := a.server.db.TenantBySlug(ctx, "a")
	must(t, err)
	r, w := io.Pipe()
	done := make(chan uploaded, 1)
	body := bytes.Repeat([]byte("slow"), 5000)
	go func() {
		done <- c.writer.send(t, "a", "", "slow.txt", r, func(q *http.Request) { q.ContentLength = int64(len(body)) })
	}()
	_, err = w.Write(body[:10000])
	must(t, err)
	// The row is there before the file.
	a.waitFor(t, "the upload is noted", func() bool { return len(a.pending(t, key)) == 1 })
	equal(t, "files", a.files(t), []string{})

	_, err = a.server.jobs.Media.RemoveAbandonedUploads(ctx, tenant, time.Now().Add(time.Hour))
	must(t, err)
	_, err = w.Write(body[10000:])
	must(t, err)
	must(t, w.Close())
	res := <-done
	if res.status != http.StatusInternalServerError || res.answer.GetAsset() != nil {
		t.Errorf("upload: %d %v", res.status, res.answer)
	}
	equal(t, "files", a.files(t), []string{})
	equal(t, "rows", a.owner(t, "SELECT id::text FROM t_"+key+".assets"), []string{})
}

// The rights are checked again after the body, because they can change while
// the file comes.
func TestMediaRightsDuringUpload(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	asset := c.writer.upload(t, "used.txt", []byte("good"))
	key := keyOf(t, asset)
	c.makeType("page", textField("title"), mediaField("file", false))
	c.mustCreate("page", obj{"title": "One", "file": asset.GetId()}, nil)
	before := a.files(t)

	for name, tc := range map[string]struct {
		change func(editor member) error
		status int
	}{
		"demoted": {func(editor member) error {
			_, err := c.admin.users.ChangeUserRole(ctx,
				&cmsyv1.ChangeUserRoleRequest{UserId: editor.id, Role: cmsyv1.Role_ROLE_WRITER})
			return err
		}, http.StatusForbidden},
		"disabled": {func(editor member) error {
			_, err := c.admin.users.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: editor.id})
			return err
		}, http.StatusUnauthorized},
		"signed out": {func(editor member) error {
			_, err := editor.auth.Logout(ctx, &cmsyv1.LogoutRequest{})
			return err
		}, http.StatusUnauthorized},
	} {
		editor := a.member(t, c.root, "a", cmsyv1.Role_ROLE_EDITOR)
		// The cookies of the upload stay, also after the sign-out.
		jar, err := cookiejar.New(nil)
		must(t, err)
		jar.SetCookies(editor.address(t), editor.jar.Cookies(editor.address(t)))
		upload := &browser{app: a, jar: jar, tenant: "a"}

		r, w := io.Pipe()
		done := make(chan uploaded, 1)
		body := bytes.Repeat([]byte("bad "), 5000)
		go func() {
			done <- upload.send(t, "a", asset.GetId(), "used.txt", r,
				func(q *http.Request) { q.ContentLength = int64(len(body)) })
		}()
		_, err = w.Write(body[:10000])
		must(t, err)
		a.waitFor(t, "the upload runs", func() bool { return len(a.pending(t, key)) == 1 })
		must(t, tc.change(editor))
		_, err = w.Write(body[10000:])
		must(t, err)
		must(t, w.Close())
		res := <-done
		if res.status != tc.status || res.answer.GetError() != cmsyv1.UploadError_UPLOAD_ERROR_DENIED {
			t.Errorf("%s: %d %v", name, res.status, res.answer)
		}
		equal(t, name+": files", a.files(t), before)
		equal(t, name+": noted uploads", a.pending(t, key), []string{})
		equal(t, name+": versions", len(a.owner(t, "SELECT file_name FROM t_"+key+".asset_versions")), 1)
	}
}

// A change of the schema makes the end of an upload wait. A user who is
// disabled in that time cannot store the file.
func TestMediaDisabledWhileUploadWaits(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	key := a.strings(t, "SELECT key FROM platform.tenants")[0]
	writer := a.member(t, c.root, "a", cmsyv1.Role_ROLE_WRITER)

	// The lock that a change of the schema takes.
	conn, err := pgx.Connect(ctx, a.databaseURL)
	must(t, err)
	defer func() { must(t, conn.Close(ctx)) }()
	_, err = conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", "cmsy.schema:"+key)
	must(t, err)

	done := make(chan uploaded, 1)
	go func() { done <- writer.send(t, "a", "", "late.txt", strings.NewReader("late")) }()
	a.waitFor(t, "the upload waits for the schema", func() bool {
		return len(a.strings(t, "SELECT pid::text FROM pg_locks WHERE locktype = 'advisory' AND NOT granted")) == 1
	})
	_, err = c.admin.users.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: writer.id})
	must(t, err)
	_, err = conn.Exec(ctx, "SELECT pg_advisory_unlock_all()")
	must(t, err)

	res := <-done
	if res.status != http.StatusUnauthorized || res.answer.GetError() != cmsyv1.UploadError_UPLOAD_ERROR_DENIED {
		t.Errorf("upload: %d %v", res.status, res.answer)
	}
	equal(t, "files", a.files(t), []string{})
	equal(t, "rows", a.owner(t, "SELECT id::text FROM t_"+key+".assets"), []string{})
	equal(t, "noted uploads", a.pending(t, key), []string{})
}

// A page with new pictures is opened for the first time, on a small machine.
// All of them come, and another tenant can upload in that time.
func TestMediaManyNewPictures(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(2))
	c := newCMS(t)
	a := c.app
	picture := testfiles.JPEG(t, 2000, 1500)
	var urls []string
	for range 30 {
		urls = append(urls, c.writer.upload(t, "p.jpg", picture).GetUrl()+"?w=1280&format=avif")
	}
	a.tenant(t, c.root, "b")
	other := a.member(t, c.root, "b", cmsyv1.Role_ROLE_WRITER)
	var (
		wg    sync.WaitGroup
		done  atomic.Int32
		start = time.Now()
	)
	for _, u := range urls {
		wg.Go(func() {
			if res := a.get(t, u); res.status != http.StatusOK {
				t.Errorf("%s: %d %s", u, res.status, res.body)
			}
			done.Add(1)
		})
	}
	time.Sleep(300 * time.Millisecond)
	res := other.send(t, "b", "", "mine.jpg", bytes.NewReader(testfiles.JPEG(t, 300, 200)))
	if res.status != http.StatusOK {
		t.Errorf("upload of another tenant: %d %v", res.status, res.answer)
	}
	// The upload does not wait for the pictures before it in the queue.
	if n := done.Load(); n >= 25 {
		t.Errorf("the upload ended after %d of 30 pictures", n)
	}
	wg.Wait()
	t.Logf("30 pictures in %s", time.Since(start))
}

func TestMediaTenantRemoval(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	b := a.tenant(t, c.root, "b")
	admin := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	stays := c.writer.upload(t, "stays.txt", []byte("stays"))
	gone := admin.upload(t, "gone.txt", []byte("gone"))
	alsoGone := admin.upload(t, "also.txt", []byte("gone"))
	must(t, deleteAsset(admin, alsoGone.GetId()))
	all := a.files(t)
	equal(t, "files", len(all), 3)

	_, err := c.root.tenants.DeleteTenant(ctx, &cmsyv1.DeleteTenantRequest{TenantId: b.GetId(), ConfirmSlug: "b"})
	must(t, err)
	equal(t, "address", a.get(t, gone.GetUrl()).status, 404)
	equal(t, "files", a.files(t), all)
	due := a.owner(t, `SELECT (scheduled_at - now() BETWEEN interval '6 days 23 hours' AND interval '7 days')::text
		FROM river.river_job WHERE kind = 'cmsy.tenant_files'`)
	equal(t, "time of the job", due, []string{"true"})

	// The job of the deleted asset has nothing to do.
	a.runJob(t, "cmsy.asset_files")
	equal(t, "files", a.files(t), all)
	a.runJob(t, "cmsy.tenant_files")
	equal(t, "files", a.files(t), under(all, keyOf(t, stays)+"/"))
	a.runJob(t, "cmsy.tenant_files")
	equal(t, "address of the other tenant", a.get(t, stays.GetUrl()).status, 200)
}

func TestMediaDailyCleanup(t *testing.T) {
	c := newCMS(t)
	a := c.app
	invite(t, c.root, "a", "late@example.com", cmsyv1.Role_ROLE_WRITER)
	invite(t, c.root, "a", "soon@example.com", cmsyv1.Role_ROLE_WRITER)
	a.exec(t, "UPDATE platform.invites SET expires_at = now() - interval '1 hour' WHERE email = 'late@example.com'")
	invites := a.strings(t, "SELECT email FROM platform.invites WHERE email IN ('late@example.com', 'soon@example.com')")
	equal(t, "invites", len(invites), 2)
	other := a.browser(t, "a")
	must(t, other.login(c.writer.email, testPassword))
	sessions := len(a.strings(t, "SELECT id::text FROM platform.sessions"))
	a.exec(t, `UPDATE platform.sessions SET expires_at = now() - interval '1 hour'
		WHERE id = (SELECT max(id::text)::uuid FROM platform.sessions)`)

	a.runJob(t, "cmsy.daily")
	equal(t, "invites", a.strings(t,
		"SELECT email FROM platform.invites WHERE email IN ('late@example.com', 'soon@example.com')"),
		[]string{"soon@example.com"})
	equal(t, "sessions", len(a.strings(t, "SELECT id::text FROM platform.sessions")), sessions-1)
	must(t, c.writer.signedIn())
	if logs := a.logs.String(); strings.Contains(logs, "level=ERROR") {
		t.Error(logs)
	}
}

// A job that was due while the server was stopped, or that ran when the server
// stopped, runs after the start.
func TestMediaJobsAfterRestart(t *testing.T) {
	logs := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	cfg := testConfig(testenv.Database(t), testenv.VersityGW(t))

	start := func() (*app, func()) {
		s, err := New(t.Context(), cfg, "test")
		must(t, err)
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		must(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- s.Serve(ctx, listener) }()
		stop := sync.OnceFunc(func() {
			cancel()
			if err := <-done; err != nil {
				t.Errorf("Serve: %v", err)
			}
			s.Close()
		})
		t.Cleanup(stop)
		return &app{
			server: s, url: "http://" + listener.Addr().String(), databaseURL: cfg.DatabaseURL,
			publicURL: cfg.PublicURL, logs: logs,
		}, stop
	}

	first, stop := start()
	root := first.admin(t)
	first.tenant(t, root, "a")
	writer := first.member(t, root, "a", cmsyv1.Role_ROLE_WRITER)
	due := writer.upload(t, "due.txt", []byte("due"))
	running := writer.upload(t, "running.txt", []byte("running"))
	must(t, deleteAsset(writer, due.GetId()))
	must(t, deleteAsset(writer, running.GetId()))
	stopping := time.Now()
	stop()
	if d := time.Since(stopping); d > 15*time.Second {
		t.Errorf("the stop took %s", d)
	}
	equal(t, "files", len(first.files(t)), 2)
	first.owner(t, `UPDATE river.river_job SET state = 'available', scheduled_at = now()
		WHERE kind = 'cmsy.asset_files' AND args->>'asset_id' = $1 RETURNING kind`, due.GetId())
	// As if the server had crashed while the job ran.
	first.owner(t, `UPDATE river.river_job SET state = 'running', attempt = 1, attempted_at = now() - interval '2 hours',
		attempted_by = '{gone}', scheduled_at = now() - interval '2 hours'
		WHERE kind = 'cmsy.asset_files' AND args->>'asset_id' = $1 RETURNING kind`, running.GetId())

	second, _ := start()
	second.waitFor(t, "both files are removed", func() bool { return len(second.files(t)) == 0 })
}
