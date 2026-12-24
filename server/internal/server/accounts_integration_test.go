//go:build integration

package server

import (
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/users"
)

const day = 24 * time.Hour

func TestSetup(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	b := a.deploymentBrowser(t)

	state, err := b.setup.GetSetupState(ctx, &cmsyv1.GetSetupStateRequest{})
	must(t, err)
	if !state.GetSetupRequired() {
		t.Error("setup is not needed on a new installation")
	}
	// The start writes the link to the log.
	_, line, ok := strings.Cut(a.logs.String(), a.publicURL.String()+"/setup#")
	if !ok {
		t.Fatalf("no setup link in the log: %s", a.logs)
	}
	fromStart, _, _ := strings.Cut(strings.Fields(line)[0], `"`)
	later := a.setupToken(t)

	request := func(token string) *cmsyv1.CompleteSetupRequest {
		return &cmsyv1.CompleteSetupRequest{Token: token, Email: "Root@Example.com", Name: " Root ", Password: testPassword}
	}
	_, err = b.setup.CompleteSetup(ctx, request("wrong-token"))
	wantReason(t, "wrong token", err, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
	for name, bad := range map[string]*cmsyv1.CompleteSetupRequest{
		"short password": {Token: fromStart, Email: adminEmail, Name: "Root", Password: "short"},
		"bad email":      {Token: fromStart, Email: "root", Name: "Root", Password: testPassword},
		"empty name":     {Token: fromStart, Email: adminEmail, Name: "   ", Password: testPassword},
	} {
		_, err := b.setup.CompleteSetup(ctx, bad)
		wantCode(t, name, err, connect.CodeInvalidArgument)
	}

	// The older link still works.
	res, err := b.setup.CompleteSetup(ctx, request(fromStart))
	must(t, err)
	user := res.GetUser()
	if user.GetEmail() != adminEmail || user.GetName() != "Root" ||
		user.GetRole() != cmsyv1.Role_ROLE_DEPLOYMENT_ADMIN || !user.GetHasPassword() {
		t.Errorf("user = %v", user)
	}
	if b.cookie(t, "cmsy_admin") == "" {
		t.Error("no session cookie")
	}
	must(t, b.signedIn())

	state, err = b.setup.GetSetupState(ctx, &cmsyv1.GetSetupStateRequest{})
	must(t, err)
	if state.GetSetupRequired() {
		t.Error("setup is still needed")
	}
	_, err = b.setup.CompleteSetup(ctx, request(later))
	wantReason(t, "second setup", err, cmsyv1.ErrorReason_ERROR_REASON_SETUP_DONE)
	link, err := users.NewSetupLink(ctx, a.server.db, a.publicURL)
	must(t, err)
	if link != "" {
		t.Errorf("a new setup link after the setup: %q", link)
	}
	if n := a.strings(t, "SELECT id::text FROM platform.invites"); len(n) != 0 {
		t.Errorf("setup links stay: %v", n)
	}
}

func TestSetupInParallel(t *testing.T) {
	for _, name := range []string{"two links", "one link"} {
		a := newApp(t)
		tokens := [2]string{a.setupToken(t), a.setupToken(t)}
		if name == "one link" {
			tokens[1] = tokens[0]
		}
		var (
			wg   sync.WaitGroup
			errs [2]error
		)
		browsers := [2]*browser{a.deploymentBrowser(t), a.deploymentBrowser(t)}
		for i := range errs {
			wg.Go(func() {
				_, errs[i] = browsers[i].setup.CompleteSetup(t.Context(), &cmsyv1.CompleteSetupRequest{
					Token: tokens[i], Email: []string{"one@example.com", "two@example.com"}[i],
					Name: "Root", Password: testPassword,
				})
			})
		}
		wg.Wait()

		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("%s: %v, %v", name, errs[0], errs[1])
		}
		for _, err := range errs {
			if err != nil && reason(err) != cmsyv1.ErrorReason_ERROR_REASON_SETUP_DONE &&
				reason(err) != cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID {
				t.Errorf("%s: %v", name, err)
			}
		}
		if n := a.strings(t, "SELECT email FROM platform.users"); len(n) != 1 {
			t.Errorf("%s: admins = %v", name, n)
		}
	}
}

func TestLogin(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	tenant := a.tenant(t, root, "bakery")
	// A capital letter in the invite and in the login is the same address.
	first := a.browser(t, "bakery")
	res, err := first.auth.AcceptInvite(ctx, &cmsyv1.AcceptInviteRequest{
		Token: invite(t, root, "bakery", "Ana@Example.com", cmsyv1.Role_ROLE_EDITOR), Name: "Ana", Password: testPassword,
	})
	must(t, err)
	if res.GetUser().GetEmail() != "ana@example.com" || res.GetUser().GetRole() != cmsyv1.Role_ROLE_EDITOR {
		t.Errorf("user = %v", res.GetUser())
	}
	_, err = root.on("bakery").users.InviteUser(ctx,
		&cmsyv1.InviteUserRequest{Email: "ANA@example.com", Role: cmsyv1.Role_ROLE_WRITER})
	wantReason(t, "invite of an email that exists", err, cmsyv1.ErrorReason_ERROR_REASON_EMAIL_TAKEN)

	page, err := a.browser(t, "bakery").auth.GetLoginPage(ctx, &cmsyv1.GetLoginPageRequest{})
	must(t, err)
	if page.GetTenantName() != "BAKERY" || page.GetTenantSlug() != "bakery" || !page.GetPasswordLogin() ||
		page.GetProviderLabel() != "" {
		t.Errorf("login page = %v", page)
	}
	_, err = a.browser(t, "nothing").auth.GetLoginPage(ctx, &cmsyv1.GetLoginPageRequest{})
	wantCode(t, "unknown tenant", err, connect.CodeNotFound)

	b := a.browser(t, "bakery")
	wrong := b.login("ana@example.com", "wrong password here")
	unknown := b.login("nobody@example.com", "wrong password here")
	wantReason(t, "wrong password", wrong, cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
	wantCode(t, "wrong password", wrong, connect.CodeUnauthenticated)
	if wrong.Error() != unknown.Error() {
		t.Errorf("an unknown user differs: %v / %v", wrong, unknown)
	}
	// The deployment admin is not a user of the tenant, and the reverse.
	wantReason(t, "admin at a tenant", b.login(adminEmail, testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
	wantReason(t, "tenant user as deployment admin", a.deploymentBrowser(t).login("ana@example.com", testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)

	must(t, b.login("ANA@Example.com", testPassword))
	must(t, b.signedIn())
	if b.cookie(t, "cmsy_"+a.key(t, tenant.GetId())) == "" {
		t.Error("the cookie has not the key of the tenant")
	}
	me, err := b.profile.GetMe(ctx, &cmsyv1.GetMeRequest{})
	must(t, err)
	if me.GetTenant().GetSlug() != "bakery" || me.GetUser().GetLastLoginAt() == nil {
		t.Errorf("me = %v", me)
	}
	rootMe, err := root.on("bakery").profile.GetMe(ctx, &cmsyv1.GetMeRequest{})
	must(t, err)
	if rootMe.GetTenant() != nil || rootMe.GetUser().GetEmail() != adminEmail {
		t.Errorf("me as the deployment admin = %v", rootMe)
	}

	// The status is visible only with the right password.
	for status, want := range map[string]cmsyv1.ErrorReason{
		"pending":  cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_PENDING,
		"disabled": cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_DISABLED,
		"rejected": cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_REJECTED,
	} {
		a.exec(t, "UPDATE platform.users SET status = $1 WHERE email = 'ana@example.com'", status)
		other := a.browser(t, "bakery")
		wantReason(t, status, other.login("ana@example.com", testPassword), want)
		wantReason(t, status+" with a wrong password", other.login("ana@example.com", "wrong password here"),
			cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
		if other.cookie(t, "cmsy_"+a.key(t, tenant.GetId())) != "" {
			t.Errorf("%s: a session cookie", status)
		}
		wantCode(t, status+" with a session", b.signedIn(), connect.CodeUnauthenticated)
	}
}

// key returns the key of a tenant.
func (a *app) key(t *testing.T, id string) string {
	t.Helper()
	keys := a.strings(t, "SELECT key FROM platform.tenants WHERE id = $1", id)
	if len(keys) != 1 {
		t.Fatalf("keys = %v", keys)
	}
	return keys[0]
}

func TestLoginRateLimit(t *testing.T) {
	a := newApp(t)
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_WRITER)
	b := a.browser(t, "bakery")

	// Parallel attempts cannot pass the limit.
	var (
		wg   sync.WaitGroup
		errs [12]error
	)
	for i := range errs {
		wg.Go(func() { errs[i] = b.login(ana.email, "wrong password here") })
	}
	wg.Wait()
	checked := 0
	for _, err := range errs {
		switch reason(err) {
		case cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS:
			checked++
		case cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED:
		default:
			t.Errorf("attempt: %v", err)
		}
	}
	if checked != 5 {
		t.Errorf("checked passwords = %d, want 5", checked)
	}
	err := b.login(ana.email, testPassword)
	wantReason(t, "right password while blocked", err, cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)
	wantCode(t, "right password while blocked", err, connect.CodeResourceExhausted)
	if s := detail(err).GetRetryAfterSeconds(); s < 14*60 || s > 15*60 {
		t.Errorf("retry after %d seconds", s)
	}
}

func TestSessions(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	bakery := a.tenant(t, root, "bakery")
	atelier := a.tenant(t, root, "atelier")
	cookie := "cmsy_" + a.key(t, bakery.GetId())
	otherCookie := "cmsy_" + a.key(t, atelier.GetId())
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)

	// A cookie that someone else put into the browser does not become a session.
	b := a.browser(t, "bakery")
	b.setCookie(t, cookie, "a-token-of-an-attacker")
	wantCode(t, "a made up cookie", b.signedIn(), connect.CodeUnauthenticated)
	must(t, b.login(ana.email, testPassword))
	first := b.cookie(t, cookie)
	if first == "" || first == "a-token-of-an-attacker" {
		t.Errorf("cookie = %q", first)
	}
	// Each login makes a new token and ends the old session of the browser.
	must(t, b.login(ana.email, testPassword))
	second := b.cookie(t, cookie)
	if second == first || second == "" {
		t.Errorf("second cookie = %q", second)
	}
	old := a.browser(t, "bakery")
	old.setCookie(t, cookie, first)
	wantCode(t, "the old token", old.signedIn(), connect.CodeUnauthenticated)

	// A token works only for its own scope.
	forged := a.browser(t, "atelier")
	forged.setCookie(t, otherCookie, second)
	wantCode(t, "the cookie of another tenant", forged.signedIn(), connect.CodeUnauthenticated)
	asAdmin := a.deploymentBrowser(t)
	asAdmin.setCookie(t, "cmsy_admin", second)
	wantCode(t, "a tenant token as the deployment admin", asAdmin.signedIn(), connect.CodeUnauthenticated)
	asAdmin.setCookie(t, cookie, second)
	wantCode(t, "a tenant cookie with Cmsy-Actor", asAdmin.on("bakery").signedIn(), connect.CodeUnauthenticated)
	asTenant := a.browser(t, "bakery")
	asTenant.setCookie(t, cookie, root.cookie(t, "cmsy_admin"))
	wantCode(t, "the admin token as a tenant user", asTenant.signedIn(), connect.CodeUnauthenticated)
	_, err := b.on("atelier").profile.GetMe(ctx, &cmsyv1.GetMeRequest{})
	wantCode(t, "another tenant", err, connect.CodeUnauthenticated)

	// The list and the end of own sessions.
	sessions, err := b.profile.ListMySessions(ctx, &cmsyv1.ListMySessionsRequest{})
	must(t, err)
	current := 0
	var other string
	for _, s := range sessions.GetSessions() {
		if s.GetCurrent() {
			current++
		} else {
			other = s.GetId()
		}
		if s.GetIp() != "127.0.0.1" || !strings.HasPrefix(s.GetUserAgent(), "connect") {
			t.Errorf("session = %v", s)
		}
	}
	if current != 1 || len(sessions.GetSessions()) != 2 {
		t.Fatalf("sessions = %v", sessions.GetSessions())
	}
	_, err = b.profile.EndMySession(ctx, &cmsyv1.EndMySessionRequest{SessionId: other})
	must(t, err)
	wantCode(t, "an ended session", ana.signedIn(), connect.CodeUnauthenticated)
	_, err = b.profile.EndMySession(ctx, &cmsyv1.EndMySessionRequest{SessionId: other})
	wantCode(t, "end it again", err, connect.CodeNotFound)
	must(t, ana.login(ana.email, testPassword))
	_, err = b.profile.EndMyOtherSessions(ctx, &cmsyv1.EndMyOtherSessionsRequest{})
	must(t, err)
	wantCode(t, "after end others", ana.signedIn(), connect.CodeUnauthenticated)
	must(t, b.signedIn())

	// Idle and old sessions end.
	age := func(column string, age time.Duration) {
		t.Helper()
		a.exec(t, "UPDATE platform.sessions SET "+column+" = $1 WHERE tenant_id = $2", time.Now().Add(-age), bakery.GetId())
	}
	age("last_used_at", 6*day)
	must(t, b.signedIn())
	if used := a.strings(t, "SELECT (last_used_at > now() - interval '1 minute')::text FROM platform.sessions WHERE tenant_id = $1",
		bakery.GetId()); len(used) != 1 || used[0] != "true" {
		t.Errorf("last_used_at was not updated: %v", used)
	}
	age("last_used_at", 4*time.Minute)
	must(t, b.signedIn())
	if used := a.strings(t, "SELECT (last_used_at > now() - interval '1 minute')::text FROM platform.sessions WHERE tenant_id = $1",
		bakery.GetId()); len(used) != 1 || used[0] != "false" {
		t.Errorf("last_used_at changed before 5 minutes: %v", used)
	}
	age("last_used_at", 7*day+time.Minute)
	wantCode(t, "idle for 7 days", b.signedIn(), connect.CodeUnauthenticated)
	// Not the same session: the daily job can remove it at any time from now on.
	must(t, b.login(ana.email, testPassword))
	age("expires_at", time.Second)
	wantCode(t, "older than 30 days", b.signedIn(), connect.CodeUnauthenticated)

	// A new login removes the sessions that ended.
	must(t, ana.login(ana.email, testPassword))
	if n := a.strings(t, "SELECT id::text FROM platform.sessions WHERE tenant_id = $1", bakery.GetId()); len(n) != 1 {
		t.Errorf("sessions = %v", n)
	}
	// The life of a session is 30 days.
	if life := a.strings(t, "SELECT (expires_at - created_at)::text FROM platform.sessions WHERE tenant_id = $1",
		bakery.GetId()); life[0] != "30 days" {
		t.Errorf("life = %v", life)
	}

	// Logout ends the session and removes the cookie.
	value := ana.cookie(t, cookie)
	_, err = ana.auth.Logout(ctx, &cmsyv1.LogoutRequest{})
	must(t, err)
	if ana.cookie(t, cookie) != "" {
		t.Error("the cookie stays")
	}
	old.setCookie(t, cookie, value)
	wantCode(t, "after logout", old.signedIn(), connect.CodeUnauthenticated)
	_, err = ana.auth.Logout(ctx, &cmsyv1.LogoutRequest{})
	must(t, err)
}

func TestClientAddressBehindAProxy(t *testing.T) {
	for name, tt := range map[string]struct {
		trusted []netip.Prefix
		want    string
	}{
		"trusted":     {[]netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, "198.51.100.7"},
		"not trusted": {nil, "127.0.0.1"},
	} {
		a := newApp(t, func(c *config.Config) { c.TrustedProxies = tt.trusted })
		root := a.admin(t)
		b := a.deploymentBrowser(t)
		b.header.Set("X-Forwarded-For", "203.0.113.1, 198.51.100.7")
		must(t, b.login(adminEmail, testPassword))
		ips := a.strings(t, "SELECT ip FROM platform.sessions ORDER BY created_at DESC LIMIT 1")
		if len(ips) != 1 || ips[0] != tt.want {
			t.Errorf("%s: ip = %v", name, ips)
		}
		must(t, root.signedIn())
	}
}

func TestInvites(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	a.tenant(t, root, "atelier")
	admins := root.on("bakery")
	b := a.browser(t, "bakery")
	accept := func(b *browser, token string) error {
		_, err := b.auth.AcceptInvite(ctx, &cmsyv1.AcceptInviteRequest{Token: token, Name: "Person", Password: testPassword})
		return err
	}

	old := invite(t, root, "bakery", "ana@example.com", cmsyv1.Role_ROLE_WRITER)
	res, err := admins.users.InviteUser(ctx,
		&cmsyv1.InviteUserRequest{Email: "ANA@example.com", Name: "Ana", Role: cmsyv1.Role_ROLE_ADMIN})
	must(t, err)
	if !strings.HasPrefix(res.GetLink(), a.publicURL.String()+"/t/bakery/invite#") {
		t.Errorf("link = %q", res.GetLink())
	}
	if d := res.GetInvite().GetExpiresAt().AsTime().Sub(res.GetInvite().GetCreatedAt().AsTime()); d != 7*day {
		t.Errorf("valid for %v", d)
	}
	current := token(t, res.GetLink())
	list, err := admins.users.ListInvites(ctx, &cmsyv1.ListInvitesRequest{})
	must(t, err)
	if len(list.GetInvites()) != 1 || list.GetInvites()[0].GetEmail() != "ana@example.com" {
		t.Errorf("invites = %v", list.GetInvites())
	}
	wantReason(t, "a replaced invite", accept(b, old), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
	wantReason(t, "at another tenant", accept(a.browser(t, "atelier"), current),
		cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	info, err := b.auth.GetInvite(ctx, &cmsyv1.GetInviteRequest{Token: current})
	must(t, err)
	if info.GetEmail() != "ana@example.com" || info.GetName() != "Ana" || info.GetTenantName() != "BAKERY" ||
		info.GetRole() != cmsyv1.Role_ROLE_ADMIN {
		t.Errorf("invite = %v", info)
	}
	must(t, accept(b, current))
	must(t, b.signedIn())
	wantReason(t, "used twice", accept(a.browser(t, "bakery"), current), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	// Two requests with one link make one user.
	once := invite(t, root, "bakery", "bo@example.com", cmsyv1.Role_ROLE_WRITER)
	var (
		wg   sync.WaitGroup
		errs [4]error
	)
	for i := range errs {
		browser := a.browser(t, "bakery")
		wg.Go(func() { errs[i] = accept(browser, once) })
	}
	wg.Wait()
	accepted := 0
	for _, err := range errs {
		if err == nil {
			accepted++
		} else {
			wantReason(t, "parallel", err, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
		}
	}
	if accepted != 1 {
		t.Errorf("accepted %d times", accepted)
	}

	expired := invite(t, root, "bakery", "cy@example.com", cmsyv1.Role_ROLE_WRITER)
	a.exec(t, "UPDATE platform.invites SET expires_at = now() WHERE email = 'cy@example.com'")
	wantReason(t, "expired", accept(a.browser(t, "bakery"), expired), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	revoked := invite(t, root, "bakery", "di@example.com", cmsyv1.Role_ROLE_WRITER)
	list, err = admins.users.ListInvites(ctx, &cmsyv1.ListInvitesRequest{})
	must(t, err)
	if len(list.GetInvites()) != 1 {
		t.Fatalf("invites = %v", list.GetInvites())
	}
	id := list.GetInvites()[0].GetId()
	_, err = root.on("atelier").users.RevokeInvite(ctx, &cmsyv1.RevokeInviteRequest{InviteId: id})
	wantCode(t, "revoke at another tenant", err, connect.CodeNotFound)
	_, err = admins.users.RevokeInvite(ctx, &cmsyv1.RevokeInviteRequest{InviteId: id})
	must(t, err)
	wantReason(t, "revoked", accept(a.browser(t, "bakery"), revoked), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	// Wrong links are limited for each address.
	var last error
	for range 25 {
		_, last = b.auth.GetInvite(ctx, &cmsyv1.GetInviteRequest{Token: "a-guess"})
	}
	wantReason(t, "many wrong links", last, cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)
}

func TestPasswords(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_WRITER)
	second := a.browser(t, "bakery")
	must(t, second.login(ana.email, testPassword))

	// Change with the current password. It ends the other sessions.
	const changed = "another long password"
	change := func(current string) error {
		_, err := ana.profile.ChangePassword(ctx,
			&cmsyv1.ChangePasswordRequest{CurrentPassword: current, NewPassword: changed})
		return err
	}
	err := change("wrong password here")
	wantReason(t, "wrong current password", err, cmsyv1.ErrorReason_ERROR_REASON_WRONG_PASSWORD)
	must(t, second.signedIn())
	must(t, change(testPassword))
	must(t, ana.signedIn())
	wantCode(t, "another session", second.signedIn(), connect.CodeUnauthenticated)
	must(t, second.login(ana.email, changed))

	// A reset link ends all sessions. A new link replaces the old one.
	reset := func() string {
		t.Helper()
		res, err := root.on("bakery").users.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: ana.id})
		must(t, err)
		if !strings.HasPrefix(res.GetLink(), a.publicURL.String()+"/t/bakery/reset#") {
			t.Errorf("link = %q", res.GetLink())
		}
		if d := time.Until(res.GetExpiresAt().AsTime()); d < 23*time.Hour || d > day {
			t.Errorf("valid for %v", d)
		}
		return token(t, res.GetLink())
	}
	old, current := reset(), reset()
	use := func(b *browser, token string) error {
		_, err := b.auth.ResetPassword(ctx, &cmsyv1.ResetPasswordRequest{Token: token, Password: "a reset long password"})
		return err
	}
	b := a.browser(t, "bakery")
	wantReason(t, "a replaced link", use(b, old), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
	wantReason(t, "as the deployment admin", use(a.deploymentBrowser(t), current),
		cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
	must(t, use(b, current))
	must(t, b.signedIn())
	wantCode(t, "session 1", ana.signedIn(), connect.CodeUnauthenticated)
	wantCode(t, "session 2", second.signedIn(), connect.CodeUnauthenticated)
	wantReason(t, "old password", second.login(ana.email, changed), cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
	wantReason(t, "used twice", use(a.browser(t, "bakery"), current), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	expired := reset()
	a.exec(t, "UPDATE platform.invites SET expires_at = now() WHERE purpose = 'password_reset'")
	wantReason(t, "expired", use(a.browser(t, "bakery"), expired), cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)

	// A user without a password cannot set one.
	a.exec(t, "UPDATE platform.users SET password_hash = NULL WHERE id = $1", ana.id)
	_, err = b.profile.ChangePassword(ctx,
		&cmsyv1.ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: changed})
	wantReason(t, "no password", err, cmsyv1.ErrorReason_ERROR_REASON_NO_PASSWORD)
	wantReason(t, "login without a password", a.browser(t, "bakery").login(ana.email, testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)

	// The recovery of the deployment admin.
	link, err := users.NewAdminResetLink(ctx, a.server.db, a.publicURL)
	must(t, err)
	if !strings.HasPrefix(link, a.publicURL.String()+"/admin/reset#") {
		t.Errorf("link = %q", link)
	}
	wantReason(t, "admin link at a tenant", use(a.browser(t, "bakery"), token(t, link)),
		cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
	recovered := a.deploymentBrowser(t)
	must(t, use(recovered, token(t, link)))
	must(t, recovered.signedIn())
	wantCode(t, "the old admin session", root.signedIn(), connect.CodeUnauthenticated)
}

func TestPasswordHashWithOldParameters(t *testing.T) {
	a := newApp(t)
	a.admin(t)
	a.exec(t, "UPDATE platform.users SET password_hash = $1", oldHash(testPassword))
	must(t, a.deploymentBrowser(t).login(adminEmail, testPassword))
	hash := a.strings(t, "SELECT password_hash FROM platform.users")
	if !strings.HasPrefix(hash[0], "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q", hash[0])
	}
	must(t, a.deploymentBrowser(t).login(adminEmail, testPassword))
}

func TestCrossOriginAndCaching(t *testing.T) {
	a := newApp(t)
	root := a.admin(t)
	call := func(method string, header map[string]string) (int, string) {
		t.Helper()
		target := a.url + "/rpc/cmsy.v1.ProfileService/GetMe"
		if method == http.MethodGet {
			target += "?connect=v1&encoding=json&message=%7B%7D"
		}
		var body io.Reader
		if method == http.MethodPost {
			body = strings.NewReader("{}")
		}
		req, err := http.NewRequestWithContext(t.Context(), method, target, body)
		must(t, err)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := (&http.Client{Jar: root.jar}).Do(req)
		must(t, err)
		must(t, res.Body.Close())
		return res.StatusCode, res.Header.Get("Cache-Control")
	}
	actor := map[string]string{"Cmsy-Actor": "deployment"}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if status, cache := call(method, actor); status != http.StatusOK || cache != "no-store" {
			t.Errorf("%s: %d, Cache-Control %q", method, status, cache)
		}
	}
	status, _ := call(http.MethodPost, map[string]string{"Cmsy-Actor": "deployment", "Sec-Fetch-Site": "cross-site"})
	if status != http.StatusForbidden {
		t.Errorf("a POST from another site: %d", status)
	}
	if status, _ := call(http.MethodPost, map[string]string{"Cmsy-Actor": "admin"}); status != http.StatusBadRequest {
		t.Errorf("a wrong actor: %d", status)
	}
}
