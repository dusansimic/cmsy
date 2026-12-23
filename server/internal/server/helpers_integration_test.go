//go:build integration

// Helpers for tests over HTTP: a running server, and browsers with their own
// cookies.
package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/testenv"
	"github.com/dusansimic/cmsy/server/internal/users"
)

const (
	testPassword = "a long test password"
	adminEmail   = "root@example.com"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// app is a running server with a new database.
type app struct {
	server      *Server
	url         string
	databaseURL string
	publicURL   *url.URL
	logs        *syncBuffer
	people      atomic.Int64
}

// newApp starts a server. It keeps the log of the test in app.logs, so tests
// that use it cannot run in parallel.
func newApp(t *testing.T, change ...func(*config.Config)) *app {
	t.Helper()
	logs := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	cfg := testConfig(testenv.Database(t), testenv.VersityGW(t))
	for _, f := range change {
		f(&cfg)
	}
	s, err := New(t.Context(), cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	return &app{server: s, url: serve(t, s), databaseURL: cfg.DatabaseURL, publicURL: cfg.PublicURL, logs: logs}
}

// browser is one client with cookies and the headers of the web app.
type browser struct {
	app *app
	jar http.CookieJar
	// tenant and deployment are the headers Cmsy-Tenant and Cmsy-Actor.
	tenant     string
	deployment bool
	header     http.Header

	rpc       *connect.Client
	setup     cmsyv1connect.SetupServiceClient
	auth      cmsyv1connect.AuthServiceClient
	profile   cmsyv1connect.ProfileServiceClient
	users     cmsyv1connect.UserServiceClient
	tenants   cmsyv1connect.TenantServiceClient
	audit     cmsyv1connect.AuditServiceClient
	providers cmsyv1connect.ProviderServiceClient
	schema    cmsyv1connect.SchemaServiceClient
	locales   cmsyv1connect.LocaleServiceClient
	entries   cmsyv1connect.EntryServiceClient
	assets    cmsyv1connect.AssetServiceClient
}

func (b *browser) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for name, values := range b.header {
		r.Header[name] = values
	}
	if b.tenant != "" {
		r.Header.Set("Cmsy-Tenant", b.tenant)
	}
	if b.deployment {
		r.Header.Set("Cmsy-Actor", "deployment")
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (a *app) newBrowser(jar http.CookieJar, tenant string, deployment bool) *browser {
	b := &browser{app: a, jar: jar, tenant: tenant, deployment: deployment, header: http.Header{}}
	// The web app reads answers of any size, for example a large entry.
	b.rpc = connect.NewClient(connecthttp.NewTransport(&http.Client{Jar: jar, Transport: b}, a.url+"/rpc",
		connecthttp.WithReadMaxBytes(32<<20)))
	b.setup = cmsyv1connect.NewSetupServiceClient(b.rpc)
	b.auth = cmsyv1connect.NewAuthServiceClient(b.rpc)
	b.profile = cmsyv1connect.NewProfileServiceClient(b.rpc)
	b.users = cmsyv1connect.NewUserServiceClient(b.rpc)
	b.tenants = cmsyv1connect.NewTenantServiceClient(b.rpc)
	b.audit = cmsyv1connect.NewAuditServiceClient(b.rpc)
	b.providers = cmsyv1connect.NewProviderServiceClient(b.rpc)
	b.schema = cmsyv1connect.NewSchemaServiceClient(b.rpc)
	b.locales = cmsyv1connect.NewLocaleServiceClient(b.rpc)
	b.entries = cmsyv1connect.NewEntryServiceClient(b.rpc)
	b.assets = cmsyv1connect.NewAssetServiceClient(b.rpc)
	return b
}

// browser returns a new browser without cookies for the tenant.
func (a *app) browser(t testing.TB, tenant string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return a.newBrowser(jar, tenant, false)
}

// deploymentBrowser returns a new browser that acts as the deployment admin.
func (a *app) deploymentBrowser(t testing.TB) *browser {
	t.Helper()
	b := a.browser(t, "")
	b.deployment = true
	return b
}

// on returns a browser with the same cookies that names the tenant.
func (b *browser) on(tenant string) *browser {
	return b.app.newBrowser(b.jar, tenant, b.deployment)
}

func (b *browser) address(t testing.TB) *url.URL {
	t.Helper()
	u, err := url.Parse(b.app.url)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// cookie returns the value of the cookie, or "".
func (b *browser) cookie(t testing.TB, name string) string {
	t.Helper()
	for _, c := range b.jar.Cookies(b.address(t)) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func (b *browser) setCookie(t testing.TB, name, value string) {
	t.Helper()
	cookie := &http.Cookie{Name: name, Value: value, Path: "/"} //nolint:gosec // A cookie of a test client.
	b.jar.SetCookies(b.address(t), []*http.Cookie{cookie})
}

// token returns the secret of a one-time link.
func token(t testing.TB, link string) string {
	t.Helper()
	_, fragment, ok := strings.Cut(link, "#")
	if !ok || fragment == "" {
		t.Fatalf("link without a token: %q", link)
	}
	return fragment
}

func (a *app) setupToken(t testing.TB) string {
	t.Helper()
	link, err := users.NewSetupLink(context.Background(), a.server.db, a.publicURL)
	if err != nil {
		t.Fatal(err)
	}
	return token(t, link)
}

// admin completes the setup and returns the browser of the deployment admin.
func (a *app) admin(t testing.TB) *browser {
	t.Helper()
	b := a.deploymentBrowser(t)
	_, err := b.setup.CompleteSetup(context.Background(), &cmsyv1.CompleteSetupRequest{
		Token: a.setupToken(t), Email: adminEmail, Name: "Root", Password: testPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// tenant makes a tenant and returns its message.
func (a *app) tenant(t testing.TB, admin *browser, slug string) *cmsyv1.Tenant {
	t.Helper()
	res, err := admin.tenants.CreateTenant(context.Background(), &cmsyv1.CreateTenantRequest{
		Slug: slug, Name: strings.ToUpper(slug), DefaultLocale: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.GetTenant()
}

// member is a user with its own browser.
type member struct {
	*browser
	id, email string
}

// invite makes an invite and returns its token. inviter is the deployment admin
// or a tenant admin.
func invite(t testing.TB, inviter *browser, slug, email string, role cmsyv1.Role) string {
	t.Helper()
	res, err := inviter.on(slug).users.InviteUser(context.Background(),
		&cmsyv1.InviteUserRequest{Email: email, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return token(t, res.GetLink())
}

// member invites a user and accepts the invite in a new browser.
func (a *app) member(t testing.TB, admin *browser, slug string, role cmsyv1.Role) member {
	t.Helper()
	email := "user" + strconv.FormatInt(a.people.Add(1), 10) + "@example.com"
	b := a.browser(t, slug)
	res, err := b.auth.AcceptInvite(context.Background(), &cmsyv1.AcceptInviteRequest{
		Token: invite(t, admin, slug, email, role), Name: "Person", Password: testPassword,
	})
	if err != nil {
		t.Fatal(err)
	}
	return member{browser: b, id: res.GetUser().GetId(), email: email}
}

func (b *browser) login(email, password string) error {
	_, err := b.auth.Login(context.Background(), &cmsyv1.LoginRequest{Email: email, Password: password})
	return err
}

// signedIn returns the error of a call that needs a session.
func (b *browser) signedIn() error {
	_, err := b.profile.GetMe(context.Background(), &cmsyv1.GetMeRequest{})
	return err
}

// reason returns the reason of the error detail, if there is one.
func reason(err error) cmsyv1.ErrorReason {
	return detail(err).GetReason()
}

func detail(err error) *cmsyv1.ErrorDetail {
	connectErr, ok := errors.AsType[*connect.Error](err)
	if !ok {
		return nil
	}
	for _, d := range connectErr.Details() {
		message, err := connectproto.UnmarshalErrorDetail(d)
		if err != nil {
			continue
		}
		if found, ok := message.(*cmsyv1.ErrorDetail); ok {
			return found
		}
	}
	return nil
}

func wantCode(t testing.TB, step string, err error, code connect.Code) {
	t.Helper()
	if err == nil || connect.CodeOf(err) != code {
		t.Errorf("%s: %v, want the code %v", step, err, code)
	}
}

func wantReason(t testing.TB, step string, err error, want cmsyv1.ErrorReason) {
	t.Helper()
	if err == nil || reason(err) != want {
		t.Errorf("%s: %v (%v), want %v", step, err, reason(err), want)
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// sql runs fn with a connection that can change all rows, also columns that
// cmsy itself cannot change. Only for tests.
func (a *app) sql(t testing.TB, fn func(ctx context.Context, conn *pgx.Conn) error) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, a.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { must(t, conn.Close(ctx)) }()
	// The owner of the tables can give the rights. Row-level security is forced
	// also for the owner, so the deployment role reads the rows.
	for _, statement := range []string{
		"GRANT ALL ON ALL TABLES IN SCHEMA platform TO cmsy_deploy",
		"SET ROLE cmsy_deploy",
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := fn(ctx, conn); err != nil {
		t.Fatal(err)
	}
}

func (a *app) exec(t testing.TB, statement string, args ...any) {
	t.Helper()
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) error {
		tag, err := conn.Exec(ctx, statement, args...)
		if err == nil && tag.RowsAffected() == 0 {
			return errors.New("no row changed: " + statement)
		}
		return err
	})
}

// strings returns the first column of all rows.
func (a *app) strings(t testing.TB, query string, args ...any) []string {
	t.Helper()
	var values []string
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		values, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return values
}

// oldHash is an argon2id hash with weaker parameters than cmsy uses now.
func oldHash(password string) string {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(password), salt, 1, 8*1024, 1, 32)
	return "$argon2id$v=19$m=8192,t=1,p=1$" + base64.RawStdEncoding.EncodeToString(salt) +
		"$" + base64.RawStdEncoding.EncodeToString(key)
}
