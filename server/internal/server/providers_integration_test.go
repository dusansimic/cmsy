//go:build integration

// Tests of the login with an OIDC provider, with the fake provider of the
// package oidctest.
package server

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/oidctest"
)

const (
	oidcClient = "cmsy-test"
	oidcSecret = "cmsy-test-client-secret-value"
)

// sso is a running server with one tenant and a fake provider.
type sso struct {
	*app
	root *browser
	// issuer is the address of the fake provider.
	issuer string
	key    string
	ips    int
}

// newSSO starts a server with the tenant "a". It trusts the local proxy, so
// that each browser can have its own address and limit.
func newSSO(t *testing.T) *sso {
	t.Helper()
	fake, err := oidctest.New(oidcClient, oidcSecret)
	must(t, err)
	provider := httptest.NewServer(fake)
	t.Cleanup(provider.Close)

	a := newApp(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	})
	s := &sso{app: a, root: a.admin(t), issuer: provider.URL}
	s.key = a.key(t, a.tenant(t, s.root, "a").GetId())
	return s
}

// settings are the settings of the fake provider as "other OIDC".
func (s *sso) settings(change ...func(*cmsyv1.SaveProviderRequest)) *cmsyv1.SaveProviderRequest {
	req := &cmsyv1.SaveProviderRequest{
		Preset: cmsyv1.ProviderPreset_PROVIDER_PRESET_OIDC, Issuer: s.issuer,
		ClientId: oidcClient, ClientSecret: oidcSecret, Enabled: true,
	}
	for _, f := range change {
		f(req)
	}
	return req
}

func (s *sso) save(t testing.TB, slug string, change ...func(*cmsyv1.SaveProviderRequest)) *cmsyv1.SaveProviderResponse {
	t.Helper()
	res, err := s.root.on(slug).providers.SaveProvider(context.Background(), s.settings(change...))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// visitor is a new browser of the tenant with its own address.
func (s *sso) visitor(t testing.TB, slug string) *browser {
	t.Helper()
	b := s.browser(t, slug)
	s.newAddress(b)
	return b
}

// address gives the browser its own address.
func (s *sso) newAddress(b *browser) {
	s.ips++
	b.header.Set("X-Forwarded-For", "10.0."+strconv.Itoa(s.ips/250)+"."+strconv.Itoa(s.ips%250+1))
}

// person is what a person enters at the fake provider.
func person(sub, email string, more ...string) url.Values {
	v := url.Values{"sub": {sub}, "email": {email}, "email_verified": {"true"}}
	for pair := range slices.Chunk(more, 2) {
		v.Set(pair[0], strings.Join(pair[1:], ""))
	}
	return v
}

var noRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// authorize opens the address of the provider with the answers of the person,
// and returns the callback address.
func authorize(t testing.TB, authURL string, answers url.Values) *url.URL {
	t.Helper()
	u, err := url.Parse(authURL)
	must(t, err)
	q := u.Query()
	maps.Copy(q, answers)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u.String(), nil)
	must(t, err)
	res, err := (&http.Client{CheckRedirect: noRedirect}).Do(req)
	must(t, err)
	must(t, res.Body.Close())
	location, err := res.Location()
	if err != nil {
		t.Fatalf("the provider answers %d for %s", res.StatusCode, u)
	}
	return location
}

// follow opens the callback address as a browser does: with its cookies and
// without the headers of the web app. It returns the status and the next page.
func (b *browser) follow(callback *url.URL) (int, string, error) {
	target, err := url.Parse(b.app.url)
	if err != nil {
		return 0, "", err
	}
	target.Path, target.RawQuery = callback.Path, callback.RawQuery
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, "", err
	}
	maps.Copy(req.Header, b.header)
	res, err := (&http.Client{Jar: b.jar, CheckRedirect: noRedirect}).Do(req)
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, res.Header.Get("Location"), res.Body.Close()
}

// land is the page after the callback.
func (b *browser) land(t testing.TB, callback *url.URL) string {
	t.Helper()
	status, location, err := b.follow(callback)
	must(t, err)
	if status != http.StatusSeeOther {
		t.Errorf("callback status = %d", status)
	}
	return location
}

// startLogin starts a login and returns the callback address.
func (b *browser) startLogin(t testing.TB, answers url.Values) *url.URL {
	t.Helper()
	res, err := b.auth.StartProviderLogin(context.Background(), &cmsyv1.StartProviderLoginRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return authorize(t, res.GetUrl(), answers)
}

func (b *browser) providerLogin(t testing.TB, answers url.Values) string {
	t.Helper()
	return b.land(t, b.startLogin(t, answers))
}

func (b *browser) startLink(t testing.TB, answers url.Values) *url.URL {
	t.Helper()
	res, err := b.profile.StartProviderLink(context.Background(),
		&cmsyv1.StartProviderLinkRequest{CurrentPassword: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	return authorize(t, res.GetUrl(), answers)
}

func (b *browser) link(t testing.TB, answers url.Values) string {
	t.Helper()
	return b.land(t, b.startLink(t, answers))
}

func (b *browser) me(t testing.TB) *cmsyv1.GetMeResponse {
	t.Helper()
	me, err := b.profile.GetMe(context.Background(), &cmsyv1.GetMeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return me
}

func want(t testing.TB, step, got, expected string) {
	t.Helper()
	if got != expected {
		t.Errorf("%s: %q, want %q", step, got, expected)
	}
}

// user returns one user of the tenant "a".
func (s *sso) user(t testing.TB, email string) *cmsyv1.User {
	t.Helper()
	res, err := s.root.on("a").users.ListUsers(context.Background(), &cmsyv1.ListUsersRequest{})
	must(t, err)
	for _, u := range res.GetUsers() {
		if u.GetEmail() == email {
			return u
		}
	}
	t.Fatalf("no user %s", email)
	return nil
}

func (s *sso) approve(t testing.TB, email string) {
	t.Helper()
	_, err := s.root.on("a").users.ApproveUser(context.Background(),
		&cmsyv1.ApproveUserRequest{UserId: s.user(t, email).GetId()})
	must(t, err)
}

func (s *sso) count(t testing.TB, table string) int {
	t.Helper()
	n, err := strconv.Atoi(s.strings(t, "SELECT count(*)::text FROM platform."+table)[0])
	must(t, err)
	return n
}

// events reads the audit log of the tenant "a", the newest first. It reads the
// table: the deployment admin cannot read the log, and another user would change
// what the tests count.
func (s *sso) events(t testing.TB, action string) []*cmsyv1.AuditEvent {
	t.Helper()
	rows := s.strings(t, `SELECT json_strip_nulls(json_build_object(
			'action', l.action, 'details', l.details, 'actorUserId', l.actor_user_id))::text
		FROM platform.audit_log l JOIN platform.tenants t ON t.id = l.tenant_id
		WHERE t.slug = 'a' AND l.action = $1 ORDER BY l.id DESC`, action)
	events := make([]*cmsyv1.AuditEvent, len(rows))
	for i, row := range rows {
		events[i] = &cmsyv1.AuditEvent{}
		must(t, protojson.Unmarshal([]byte(row), events[i]))
	}
	return events
}

func TestProviderSettings(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	admin := s.root.on("a")

	res, err := admin.providers.GetProvider(ctx, &cmsyv1.GetProviderRequest{})
	must(t, err)
	callback := s.publicURL.String() + "/auth/callback/" + s.key
	if res.GetSettings() != nil || res.GetCallbackUrl() != callback {
		t.Errorf("no provider = %v", res)
	}

	for name, change := range map[string]func(*cmsyv1.SaveProviderRequest){
		"no secret":            func(r *cmsyv1.SaveProviderRequest) { r.ClientSecret = "" },
		"no client ID":         func(r *cmsyv1.SaveProviderRequest) { r.ClientId = "  " },
		"http on the internet": func(r *cmsyv1.SaveProviderRequest) { r.Issuer = "http://id.example.com" },
		"no issuer":            func(r *cmsyv1.SaveProviderRequest) { r.Issuer = "" },
		"wrong domain":         func(r *cmsyv1.SaveProviderRequest) { r.AllowedDomains = []string{"*"} },
		"no preset":            func(r *cmsyv1.SaveProviderRequest) { r.Preset = 0 },
	} {
		_, err := admin.providers.SaveProvider(ctx, s.settings(change))
		wantCode(t, name, err, connect.CodeInvalidArgument)
	}

	saved := s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) {
		r.AllowedDomains = []string{"Example.com", "@example.org"}
	})
	settings := saved.GetSettings()
	if settings.GetIssuer() != s.issuer || !settings.GetClientSecretSet() || saved.GetCallbackUrl() != callback ||
		!slices.Equal(settings.GetAllowedDomains(), []string{"example.com", "example.org"}) {
		t.Errorf("saved = %v", saved)
	}
	stored := s.strings(t, "SELECT encode(client_secret, 'escape') FROM platform.idps")
	if len(stored) != 1 || strings.Contains(stored[0], oidcSecret) {
		t.Errorf("stored secret = %q", stored)
	}

	// An empty secret keeps the saved one, and the login still works with it.
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.ClientSecret, r.ButtonLabel = "", "Company login" })
	page, err := s.visitor(t, "a").auth.GetLoginPage(ctx, &cmsyv1.GetLoginPageRequest{})
	must(t, err)
	want(t, "label", page.GetProviderLabel(), "Company login")
	want(t, "login", s.visitor(t, "a").providerLogin(t, person("s", "s@example.com")), "/t/a/waiting")

	// The saved secret never goes to another issuer.
	_, err = admin.providers.SaveProvider(ctx, s.settings(func(r *cmsyv1.SaveProviderRequest) {
		r.ClientSecret, r.Issuer = "", s.issuer+"/other"
	}))
	wantCode(t, "new issuer without a secret", err, connect.CodeInvalidArgument)

	for preset, issuer := range map[cmsyv1.ProviderPreset]string{
		cmsyv1.ProviderPreset_PROVIDER_PRESET_AUTHENTIK: s.issuer + "/application/o/cms/",
		cmsyv1.ProviderPreset_PROVIDER_PRESET_KEYCLOAK:  s.issuer + "/realms/cms",
		cmsyv1.ProviderPreset_PROVIDER_PRESET_GOOGLE:    "https://accounts.google.com",
	} {
		got := s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) {
			r.Preset, r.Address, r.Application = preset, s.issuer+"/", "cms"
		})
		want(t, preset.String(), got.GetSettings().GetIssuer(), issuer)
		if preset != cmsyv1.ProviderPreset_PROVIDER_PRESET_GOOGLE {
			want(t, preset.String()+" login", s.visitor(t, "a").providerLogin(t,
				person("p"+preset.String(), strconv.Itoa(int(preset))+"@example.com")), "/t/a/waiting")
		}
	}

	_, err = admin.providers.DeleteProvider(ctx, &cmsyv1.DeleteProviderRequest{})
	must(t, err)
	_, err = admin.providers.DeleteProvider(ctx, &cmsyv1.DeleteProviderRequest{})
	wantCode(t, "delete again", err, connect.CodeNotFound)
	if s.count(t, "idps")+s.count(t, "user_identities")+s.count(t, "login_attempts") != 0 {
		t.Error("rows stay after the delete")
	}
	_, err = s.visitor(t, "a").auth.StartProviderLogin(ctx, &cmsyv1.StartProviderLoginRequest{})
	wantCode(t, "login without a provider", err, connect.CodeNotFound)
	_, err = admin.providers.StartProviderTest(ctx, &cmsyv1.StartProviderTestRequest{})
	wantCode(t, "test without a provider", err, connect.CodeNotFound)

	// The log names the settings that changed, never a value.
	saves := s.events(t, "provider.saved")
	first := saves[len(saves)-1].GetDetails()["changed"]
	if !strings.Contains(first, "client_secret") || !strings.Contains(first, "issuer") {
		t.Errorf("first save = %q", first)
	}
	want(t, "second save", saves[len(saves)-2].GetDetails()["changed"], "button_label, allowed_domains")
	if len(s.events(t, "provider.deleted")) != 1 {
		t.Error("no event for the delete")
	}
}

func TestProviderLogin(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")

	first := s.visitor(t, "a")
	ana := person("ana", "Ana@Example.com", "name", "Ana A")
	want(t, "new user", first.providerLogin(t, ana), "/t/a/waiting")
	if first.cookie(t, "cmsy_"+s.key) != "" {
		t.Error("a pending user has a session")
	}
	user := s.user(t, "ana@example.com")
	if user.GetStatus() != cmsyv1.UserStatus_USER_STATUS_PENDING || user.GetRole() != cmsyv1.Role_ROLE_WRITER ||
		user.GetName() != "Ana A" || user.GetHasPassword() || user.GetEmailUnverified() {
		t.Errorf("user = %v", user)
	}
	want(t, "still pending", s.visitor(t, "a").providerLogin(t, ana), "/t/a/waiting")

	s.approve(t, "ana@example.com")
	b := s.visitor(t, "a")
	want(t, "approved", b.providerLogin(t, ana), "/t/a")
	me := b.me(t)
	if !me.GetProviderLinked() || me.GetUser().GetHasPassword() || me.GetUser().GetLastLoginAt() == nil {
		t.Errorf("me = %v", me)
	}
	wantReason(t, "password of a provider user", b.login("ana@example.com", testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)

	// The identity is the sub. The email follows only if it is verified and free.
	s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	taken := s.strings(t, "SELECT email FROM platform.users WHERE password_hash IS NOT NULL AND tenant_id IS NOT NULL")[0]
	for _, step := range []struct {
		answers url.Values
		email   string
	}{
		{person("ana", "new@example.com"), "new@example.com"},
		{person("ana", "other@example.com", "email_verified", ""), "new@example.com"},
		{person("ana", taken), "new@example.com"},
		{person("ana", ""), "new@example.com"},
	} {
		b := s.visitor(t, "a")
		want(t, "known identity", b.providerLogin(t, step.answers), "/t/a")
		want(t, "email", b.me(t).GetUser().GetEmail(), step.email)
	}
	if n := len(s.events(t, "user.email_changed")); n != 1 {
		t.Errorf("email events = %d", n)
	}

	admin := s.root.on("a").users
	_, err := admin.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: user.GetId()})
	must(t, err)
	want(t, "disabled", s.visitor(t, "a").providerLogin(t, ana), "/t/a/login?error=account_disabled")
	_, err = admin.EnableUser(ctx, &cmsyv1.EnableUserRequest{UserId: user.GetId()})
	must(t, err)
	_, err = admin.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: user.GetId()})
	must(t, err)
	want(t, "rejected", s.visitor(t, "a").providerLogin(t, ana), "/t/a/login?error=account_rejected")
	s.approve(t, "new@example.com")

	b = s.visitor(t, "a")
	want(t, "approved again", b.providerLogin(t, person("ana", "new@example.com")), "/t/a")
	_, err = b.profile.UnlinkProvider(ctx, &cmsyv1.UnlinkProviderRequest{})
	wantReason(t, "unlink without a password", err, cmsyv1.ErrorReason_ERROR_REASON_NO_PASSWORD)

	// A reset link of an admin gives a password. Then the user can unlink.
	reset, err := admin.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: user.GetId()})
	must(t, err)
	_, err = b.auth.ResetPassword(ctx,
		&cmsyv1.ResetPasswordRequest{Token: token(t, reset.GetLink()), Password: testPassword})
	must(t, err)
	_, err = b.profile.UnlinkProvider(ctx, &cmsyv1.UnlinkProviderRequest{})
	must(t, err)
	if b.me(t).GetProviderLinked() {
		t.Error("still linked")
	}
	_, err = b.profile.UnlinkProvider(ctx, &cmsyv1.UnlinkProviderRequest{})
	wantCode(t, "unlink again", err, connect.CodeNotFound)
	// No automatic link by the email.
	want(t, "after unlink", s.visitor(t, "a").providerLogin(t, person("ana", "new@example.com")),
		"/t/a/login?error=email_exists")

	for _, action := range []string{"user.access_requested", "user.provider_unlinked"} {
		if n := len(s.events(t, action)); n != 1 {
			t.Errorf("%s = %d", action, n)
		}
	}
	methods := map[string]int{}
	for _, e := range s.events(t, "user.login") {
		methods[e.GetDetails()["method"]]++
	}
	if methods["provider"] != 6 {
		t.Errorf("logins = %v", methods)
	}
}

func TestProviderLoginRefused(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	login := func(answers url.Values) string {
		t.Helper()
		b := s.visitor(t, "a")
		location := b.providerLogin(t, answers)
		if b.cookie(t, "cmsy_"+s.key) != "" {
			t.Errorf("%s: a session cookie", location)
		}
		return location
	}
	const failed = "/t/a/login?error=provider_error"

	want(t, "no email", login(person("a", "")), "/t/a/login?error=email_missing")
	want(t, "no real email", login(person("a", "not an email")), "/t/a/login?error=email_missing")
	want(t, "refused", login(url.Values{"refuse": {"true"}}), failed)
	for _, c := range []string{
		oidctest.CaseWrongIssuer, oidctest.CaseWrongNonce, oidctest.CaseExpired, oidctest.CaseHS256,
		oidctest.CaseWrongSub,
	} {
		want(t, c, login(person("a", "a@example.com", "case", c)), failed)
	}
	if n := s.count(t, "user_identities"); n != 0 {
		t.Fatalf("identities = %d", n)
	}

	// An open invite does not log in and gives no role.
	invite(t, s.root, "a", "invited@example.com", cmsyv1.Role_ROLE_ADMIN)
	want(t, "invited", login(person("i", "invited@example.com")), "/t/a/waiting")
	if role := s.user(t, "invited@example.com").GetRole(); role != cmsyv1.Role_ROLE_WRITER {
		t.Errorf("role = %v", role)
	}
	want(t, "email of another user", login(person("j", "Invited@Example.com")), "/t/a/login?error=email_exists")

	// Without a domain list an unverified email can ask, and is marked.
	want(t, "not verified", login(person("u", "u@example.com", "email_verified", "")), "/t/a/waiting")
	if !s.user(t, "u@example.com").GetEmailUnverified() {
		t.Error("the unverified email is not marked")
	}
	waiting, err := s.root.tenants.ListWaitingUsers(ctx, &cmsyv1.ListWaitingUsersRequest{})
	must(t, err)
	if !slices.ContainsFunc(waiting.GetUsers(), func(u *cmsyv1.WaitingUser) bool {
		return u.GetUser().GetEmailUnverified()
	}) {
		t.Errorf("waiting = %v", waiting)
	}
	want(t, "userinfo", login(person("w", "w@example.com", "case", oidctest.CaseUserinfo)), "/t/a/waiting")
	if s.user(t, "w@example.com").GetEmailUnverified() {
		t.Error("the verified email of userinfo is marked")
	}

	// The waiting list has a limit.
	s.exec(t, `INSERT INTO platform.users (tenant_id, email, name, role, status)
		SELECT id, 'p' || n || '@example.com', 'x', 'writer', 'pending'
		FROM platform.tenants, generate_series(1, 197) n`)
	want(t, "full", login(person("x", "x@example.com")), "/t/a/login?error=too_many_pending")

	// A wrong secret, and a secret that was copied from another tenant.
	s.tenant(t, s.root, "b")
	s.save(t, "b", func(r *cmsyv1.SaveProviderRequest) { r.ClientSecret = "a wrong secret" })
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.ClientSecret = "a wrong secret" })
	want(t, "wrong secret", login(person("k", "k@example.com")), failed)
	s.save(t, "b")
	s.exec(t, `UPDATE platform.idps SET client_secret = (SELECT i.client_secret FROM platform.idps i
		JOIN platform.tenants t ON t.id = i.tenant_id WHERE t.slug = 'b')
		WHERE tenant_id = (SELECT id FROM platform.tenants WHERE slug = 'a')`)
	want(t, "copied secret", login(person("k", "k@example.com")), "/t/a/login?error=server_error")
	if !strings.Contains(s.logs.String(), "cannot decrypt the secret") {
		t.Error("the log does not explain the wrong key")
	}

	// A discovery problem stops the start. It is not kept.
	for name, path := range map[string]string{"issuer": oidctest.PathWrongIssuer, "HS256": oidctest.PathHS256} {
		s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.Issuer = s.issuer + "/" + path })
		_, err := s.visitor(t, "a").auth.StartProviderLogin(ctx, &cmsyv1.StartProviderLoginRequest{})
		wantReason(t, name, err, cmsyv1.ErrorReason_ERROR_REASON_PROVIDER_UNAVAILABLE)
	}
}

func TestProviderStartLimit(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	b := s.visitor(t, "a")
	start := func() error {
		_, err := b.auth.StartProviderLogin(ctx, &cmsyv1.StartProviderLoginRequest{})
		return err
	}
	for range 30 {
		must(t, start())
	}
	wantReason(t, "too many", start(), cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)
}

func TestProviderDomainList(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	const (
		waiting    = "/waiting"
		notAllowed = "/login?error=domain_not_allowed"
		unverified = "/login?error=email_not_verified"
	)
	people := []struct {
		name    string
		answers url.Values
		// plain is the result without trust_emails, trusted with it. The rule of
		// Google depends on its issuer, which the fake provider cannot have: the
		// package idp tests it.
		plain, trusted string
	}{
		{"listed domain", person("1", "a@example.com", "hd", "example.com"), waiting, waiting},
		{"other domain", person("2", "a@other.org"), notAllowed, notAllowed},
		{"subdomain", person("3", "a@sub.example.com", "hd", "sub.example.com"), notAllowed, notAllowed},
		{"not verified", person("4", "b@example.com", "email_verified", ""), unverified, waiting},
		{"hd only", person("5", "c@other.org", "hd", "example.com"), notAllowed, notAllowed},
		{"gmail", person("6", "d@gmail.com"), waiting, waiting},
	}

	for i, preset := range []cmsyv1.ProviderPreset{
		cmsyv1.ProviderPreset_PROVIDER_PRESET_AUTHENTIK, cmsyv1.ProviderPreset_PROVIDER_PRESET_KEYCLOAK,
		cmsyv1.ProviderPreset_PROVIDER_PRESET_OIDC,
	} {
		for _, trust := range []bool{false, true} {
			slug := "t" + strconv.Itoa(i) + strconv.FormatBool(trust)
			s.tenant(t, s.root, slug)
			s.save(t, slug, func(r *cmsyv1.SaveProviderRequest) {
				r.AllowedDomains, r.TrustEmails = []string{"example.com", "gmail.com"}, trust
				r.Address, r.Application, r.Preset = s.issuer, "cms", preset
			})
			for _, p := range people {
				expected := p.plain
				if trust {
					expected = p.trusted
				}
				want(t, preset.String()+" "+p.name+" trust="+strconv.FormatBool(trust),
					s.visitor(t, slug).providerLogin(t, p.answers), "/t/"+slug+expected)
			}
		}
	}

	// The list does not remove an active user.
	s.save(t, "a")
	want(t, "new", s.visitor(t, "a").providerLogin(t, person("z", "z@other.org")), "/t/a/waiting")
	s.approve(t, "z@other.org")
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.AllowedDomains = []string{"example.com"} })
	want(t, "known", s.visitor(t, "a").providerLogin(t, person("z", "z@other.org")), "/t/a")

	// It limits also who can connect an account.
	member := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	s.newAddress(member.browser)
	want(t, "link", member.link(t, person("m", "m@other.org")), "/t/a/profile?error=domain_not_allowed")
	if member.me(t).GetProviderLinked() {
		t.Error("linked")
	}
	_, err := member.auth.Logout(ctx, &cmsyv1.LogoutRequest{})
	must(t, err)
}

func TestProviderLink(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_EDITOR)
	bob := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)

	if ana.me(t).GetProviderLinked() {
		t.Error("linked before the link")
	}
	// Two attempts, so that the second one finds the first link.
	link := ana.startLink(t, person("ana", "other@example.net"))
	second := ana.startLink(t, person("second", "x@example.net"))
	want(t, "link", ana.land(t, link), "/t/a/profile?linked=1")
	me := ana.me(t)
	if !me.GetProviderLinked() || me.GetUser().GetEmail() != ana.email {
		t.Errorf("me = %v", me)
	}
	want(t, "another identity", ana.land(t, second), "/t/a/profile?error=already_linked")
	_, err := ana.profile.StartProviderLink(ctx, &cmsyv1.StartProviderLinkRequest{CurrentPassword: testPassword})
	wantCode(t, "link again", err, connect.CodeFailedPrecondition)
	want(t, "identity of another user", bob.link(t, person("ana", "y@example.net")),
		"/t/a/profile?error=identity_in_use")

	b := s.visitor(t, "a")
	want(t, "login", b.providerLogin(t, person("ana", "other@example.net", "email_verified", "")), "/t/a")
	if got := b.me(t).GetUser(); got.GetId() != ana.id || got.GetRole() != cmsyv1.Role_ROLE_EDITOR {
		t.Errorf("user = %v", got)
	}

	// The user must still have the session at the callback.
	pending := bob.startLink(t, person("bob", "bob@example.net"))
	_, err = s.root.on("a").users.EndUserSessions(ctx, &cmsyv1.EndUserSessionsRequest{UserId: bob.id})
	must(t, err)
	want(t, "session ended", bob.land(t, pending), "/t/a/profile?error=attempt_expired")
	must(t, bob.login(bob.email, testPassword))
	pending = bob.startLink(t, person("bob", "bob@example.net"))
	// Another user logs in with the same browser.
	must(t, bob.login(ana.email, testPassword))
	want(t, "another user", bob.land(t, pending), "/t/a/profile?error=attempt_expired")
	if n := s.count(t, "user_identities"); n != 1 {
		t.Errorf("identities = %d", n)
	}
	if n := len(s.events(t, "user.provider_linked")); n != 1 {
		t.Errorf("events = %d", n)
	}
}

func TestProviderAttempts(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	other := s.app.key(t, s.tenant(t, s.root, "b").GetId())
	s.save(t, "b")
	bob := person("bob", "bob@example.com")
	want(t, "new", s.visitor(t, "a").providerLogin(t, bob), "/t/a/waiting")
	s.approve(t, "bob@example.com")
	const expired = "/t/a/login?error=attempt_expired"

	b := s.visitor(t, "a")
	callback := b.startLogin(t, bob)
	// The link of another browser logs nobody in, and it stays usable.
	stranger := s.visitor(t, "a")
	want(t, "no cookie", stranger.land(t, callback), expired)
	// A browser with its own attempt, and a forged cookie with the right name.
	stranger.startLogin(t, bob)
	for _, c := range b.jar.Cookies(b.address(t)) {
		if strings.Contains(c.Name, "_login_") {
			stranger.setCookie(t, c.Name, "forged")
		}
	}
	want(t, "forged cookie", stranger.land(t, callback), expired)
	if stranger.cookie(t, "cmsy_"+s.key) != "" {
		t.Error("the stranger has a session")
	}
	want(t, "own browser", b.land(t, callback), "/t/a")
	want(t, "again", b.land(t, callback), expired)
	noState := *callback
	noState.RawQuery = ""
	want(t, "no state", b.land(t, &noState), expired)

	// An attempt of tenant b does not work for tenant a.
	c := s.visitor(t, "b")
	foreign := c.startLogin(t, person("q", "q@example.com"))
	for _, cookie := range c.jar.Cookies(c.address(t)) {
		if name, ok := strings.CutPrefix(cookie.Name, "cmsy_"+other+"_login_"); ok {
			c.setCookie(t, "cmsy_"+s.key+"_login_"+name, cookie.Value)
		}
	}
	moved := *foreign
	moved.Path = "/auth/callback/" + s.key
	want(t, "other tenant", c.land(t, &moved), expired)
	want(t, "right tenant", c.land(t, foreign), "/t/b/waiting")
	// No tenant, and addresses that cannot be a key.
	for _, key := range []string{"0000000000", "\x00", "\xff"} {
		unknown := *callback
		unknown.Path = "/auth/callback/" + key
		if status, _, err := b.follow(&unknown); err != nil || status != http.StatusNotFound {
			t.Errorf("unknown tenant %q: %d, %v", key, status, err)
		}
	}

	// One state, two requests at once.
	for range 3 {
		b := s.visitor(t, "a")
		callback := b.startLogin(t, bob)
		var (
			wg    sync.WaitGroup
			pages [2]string
			errs  [2]error
		)
		for i := range pages {
			wg.Go(func() { _, pages[i], errs[i] = b.follow(callback) })
		}
		wg.Wait()
		must(t, errors.Join(errs[0], errs[1]))
		slices.Sort(pages[:])
		if pages != [2]string{"/t/a", expired} {
			t.Errorf("parallel = %v", pages)
		}
	}

	// Two tabs, and the first one finishes last.
	tabs := s.visitor(t, "a")
	one, two := tabs.startLogin(t, bob), tabs.startLogin(t, bob)
	want(t, "second tab", tabs.land(t, two), "/t/a")
	want(t, "first tab", tabs.land(t, one), "/t/a")
	must(t, tabs.signedIn())

	old := b.startLogin(t, bob)
	s.exec(t, "UPDATE platform.login_attempts SET expires_at = now() - interval '1 second'")
	want(t, "expired", b.land(t, old), expired)
	b.startLogin(t, bob)
	if n := s.strings(t, "SELECT purpose FROM platform.login_attempts WHERE expires_at < now() AND tenant_id = (SELECT id FROM platform.tenants WHERE slug = 'a')"); len(n) != 0 {
		t.Errorf("old attempts stay: %v", n)
	}

	// A provider that was disabled in the meantime.
	late := b.startLogin(t, bob)
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.Enabled = false })
	want(t, "disabled provider", b.land(t, late), "/t/a/login?error=provider_error")
	page, err := b.auth.GetLoginPage(ctx, &cmsyv1.GetLoginPageRequest{})
	must(t, err)
	want(t, "label", page.GetProviderLabel(), "")
	_, err = b.auth.StartProviderLogin(ctx, &cmsyv1.StartProviderLoginRequest{})
	wantCode(t, "start with a disabled provider", err, connect.CodeNotFound)
}

func TestProviderIssuerChange(t *testing.T) {
	s := newSSO(t)
	s.save(t, "a")
	bob := person("bob", "bob@example.com")
	want(t, "new", s.visitor(t, "a").providerLogin(t, bob), "/t/a/waiting")
	s.approve(t, "bob@example.com")

	// Another client of the same issuer keeps the connections.
	res := s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.ClientId = "another client" })
	if res.GetRemovedConnections() != 0 || s.count(t, "user_identities") != 1 {
		t.Errorf("new client: %v", res)
	}
	s.save(t, "a")

	b := s.visitor(t, "a")
	before := b.startLogin(t, bob)
	res = s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.Issuer = s.issuer + "/second" })
	if res.GetRemovedConnections() != 1 || s.count(t, "user_identities") != 0 {
		t.Errorf("new issuer: %v", res)
	}
	want(t, "attempt of the old issuer", b.land(t, before), "/t/a/login?error=attempt_expired")
	// The same sub of the new issuer is nobody.
	want(t, "same sub", b.providerLogin(t, bob), "/t/a/login?error=email_exists")
}

func TestProviderTest(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	admin := s.root.on("a")
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) {
		r.Enabled, r.AllowedDomains = false, []string{"example.com"}
	})
	start := func() *cmsyv1.StartProviderTestResponse {
		t.Helper()
		res, err := admin.providers.StartProviderTest(ctx, &cmsyv1.StartProviderTestRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	result := func(id string) *cmsyv1.GetProviderTestResponse {
		t.Helper()
		// The result page has no tenant header.
		res, err := s.root.providers.GetProviderTest(ctx, &cmsyv1.GetProviderTestRequest{TestId: id})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	run := func(answers url.Values) *cmsyv1.GetProviderTestResponse {
		t.Helper()
		res := start()
		waiting := result(res.GetTestId())
		if waiting.GetState() != cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_WAITING {
			t.Errorf("before the login: %v", waiting)
		}
		want(t, "test page", s.root.land(t, authorize(t, res.GetUrl(), answers)),
			"/admin/provider-test?id="+res.GetTestId())
		return result(res.GetTestId())
	}
	check := func(step string, res *cmsyv1.GetProviderTestResponse, problems ...cmsyv1.ProviderProblem) {
		t.Helper()
		state := cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_PASSED
		if len(problems) > 0 {
			state = cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_FAILED
		}
		if res.GetState() != state || !slices.Equal(res.GetProblems(), problems) || res.GetTenantSlug() != "a" {
			t.Errorf("%s: %v, want %v", step, res, problems)
		}
	}
	sessions := s.count(t, "sessions")

	good := run(person("ana", "ana@example.com", "name", strings.Repeat("n", 600)))
	check("good", good)
	claims := good.GetClaims()
	if claims["sub"] != "ana" || claims["email"] != "ana@example.com" || claims["email_verified"] != "true" ||
		len(claims["name"]) != 500 || claims["nonce"] != "" {
		t.Errorf("claims = %v", claims)
	}
	login := cmsyv1.ProviderProblem_PROVIDER_PROBLEM_LOGIN_FAILED
	for name, tt := range map[string]struct {
		answers  url.Values
		problems []cmsyv1.ProviderProblem
	}{
		"refused": {url.Values{"refuse": {"true"}}, []cmsyv1.ProviderProblem{login}},
		"nonce":   {person("a", "a@example.com", "case", oidctest.CaseWrongNonce), []cmsyv1.ProviderProblem{login}},
		"HS256": {
			person("a", "a@example.com", "case", oidctest.CaseHS256),
			[]cmsyv1.ProviderProblem{cmsyv1.ProviderProblem_PROVIDER_PROBLEM_SIGNING_ALGORITHM},
		},
		"issuer": {
			person("a", "a@example.com", "case", oidctest.CaseWrongIssuer),
			[]cmsyv1.ProviderProblem{cmsyv1.ProviderProblem_PROVIDER_PROBLEM_ISSUER_MISMATCH},
		},
		"no email": {person("a", ""), []cmsyv1.ProviderProblem{cmsyv1.ProviderProblem_PROVIDER_PROBLEM_EMAIL_MISSING}},
		"not verified": {
			person("a", "a@example.com", "email_verified", ""),
			[]cmsyv1.ProviderProblem{cmsyv1.ProviderProblem_PROVIDER_PROBLEM_EMAIL_NOT_VERIFIED},
		},
		"domain": {
			person("a", "a@other.org"),
			[]cmsyv1.ProviderProblem{cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DOMAIN_NOT_ALLOWED},
		},
	} {
		check(name, run(tt.answers), tt.problems...)
	}

	// A test makes no user, identity or session.
	if n := s.count(t, "user_identities"); n != 0 || s.count(t, "sessions") != sessions || s.count(t, "users") != 1 {
		t.Errorf("identities %d, sessions %d, users %d", n, s.count(t, "sessions"), s.count(t, "users"))
	}

	// One time, and only the browser that started it.
	res := start()
	callback := authorize(t, res.GetUrl(), person("a", "a@example.com"))
	want(t, "another browser", s.visitor(t, "a").land(t, callback), "/t/a/login?error=attempt_expired")
	check("own browser", func() *cmsyv1.GetProviderTestResponse {
		want(t, "own browser", s.root.land(t, callback), "/admin/provider-test?id="+res.GetTestId())
		return result(res.GetTestId())
	}())
	want(t, "again", s.root.land(t, callback), "/t/a/login?error=attempt_expired")

	s.tenant(t, s.root, "b")
	_, err := s.root.on("b").providers.GetProviderTest(ctx, &cmsyv1.GetProviderTestRequest{TestId: res.GetTestId()})
	wantCode(t, "test of another tenant", err, connect.CodeNotFound)
	for _, id := range []string{"nothing", "0199a000-0000-7000-8000-000000000000"} {
		_, err := s.root.providers.GetProviderTest(ctx, &cmsyv1.GetProviderTestRequest{TestId: id})
		wantCode(t, id, err, connect.CodeNotFound)
	}

	// Problems of the discovery are a result too.
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for issuer, problem := range map[string]cmsyv1.ProviderProblem{
		closed.URL: cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED,
		s.issuer + "/" + oidctest.PathWrongIssuer: cmsyv1.ProviderProblem_PROVIDER_PROBLEM_ISSUER_MISMATCH,
		s.issuer + "/" + oidctest.PathHS256:       cmsyv1.ProviderProblem_PROVIDER_PROBLEM_SIGNING_ALGORITHM,
	} {
		s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.Issuer = issuer })
		res := start()
		want(t, "url", res.GetUrl(), s.publicURL.String()+"/admin/provider-test?id="+res.GetTestId())
		check(problem.String(), result(res.GetTestId()), problem)
	}
	s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.ClientSecret = "a wrong secret" })
	check("wrong secret", run(person("a", "a@example.com")), login)
}

func TestProviderSecretsStaySecret(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	admin := s.root.on("a")
	var answers []string
	keep := func(m proto.Message, err error) {
		t.Helper()
		must(t, err)
		body, err := protojson.Marshal(m)
		must(t, err)
		answers = append(answers, string(body))
	}
	keep(admin.providers.SaveProvider(ctx, s.settings()))
	keep(admin.providers.GetProvider(ctx, &cmsyv1.GetProviderRequest{}))
	res, err := admin.providers.StartProviderTest(ctx, &cmsyv1.StartProviderTestRequest{})
	keep(res, err)
	b := s.visitor(t, "a")
	testCallback := authorize(t, res.GetUrl(), person("a", "a@example.com"))
	s.root.land(t, testCallback)
	keep(admin.providers.GetProviderTest(ctx, &cmsyv1.GetProviderTestRequest{TestId: res.GetTestId()}))
	callback := b.startLogin(t, person("a", "a@example.com"))
	b.land(t, callback)
	boss := s.member(t, s.root, "a", cmsyv1.Role_ROLE_ADMIN)
	keep(boss.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{}))
	refused := b.startLogin(t, person("a", "a@example.com", "case", oidctest.CaseExpired))
	b.land(t, refused)
	keep(admin.providers.DeleteProvider(ctx, &cmsyv1.DeleteProviderRequest{}))

	secrets := []string{oidcSecret}
	for _, u := range []*url.URL{testCallback, callback, refused} {
		secrets = append(secrets, u.Query().Get("code"), u.Query().Get("state"))
	}
	for _, secret := range secrets {
		if strings.Contains(s.logs.String(), secret) {
			t.Errorf("the log has %q", secret)
		}
		for _, answer := range answers {
			if strings.Contains(answer, secret) && secret == oidcSecret {
				t.Errorf("an answer has the secret: %s", answer)
			}
		}
	}
}
