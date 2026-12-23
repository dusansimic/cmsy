//go:build integration

// Tests of the rules that keep a second way into an account closed, and that
// let an invite win over a person who only asked for access.
package server

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// race holds the lock of the user row, starts first and then second, and
// releases the lock when both wait for a lock. So first is before second.
func (a *app) race(t *testing.T, email string, first, second func()) {
	t.Helper()
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) (err error) {
		var wg sync.WaitGroup
		// After the rollback, which lets the calls continue.
		defer wg.Wait()
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() {
			if rollback := tx.Rollback(ctx); !errors.Is(rollback, pgx.ErrTxClosed) {
				err = errors.Join(err, rollback)
			}
		}()
		if _, err := tx.Exec(ctx, "SELECT FROM platform.users WHERE email = $1 FOR UPDATE", email); err != nil {
			return err
		}
		for i, call := range []func(){first, second} {
			wg.Go(call)
			for deadline, n := time.Now().Add(10*time.Second), 0; n <= i; {
				if time.Now().After(deadline) {
					return errors.New("the call does not wait for a lock")
				}
				time.Sleep(10 * time.Millisecond)
				err := tx.QueryRow(ctx, "SELECT count(DISTINCT pid) FROM pg_locks WHERE NOT granted").Scan(&n)
				if err != nil {
					return err
				}
			}
		}
		return tx.Commit(ctx)
	})
}

// acceptNew accepts an invite in a new browser of the tenant "a".
func (s *sso) acceptNew(t testing.TB, token string) (*browser, *cmsyv1.User, error) {
	t.Helper()
	b := s.visitor(t, "a")
	res, err := b.auth.AcceptInvite(context.Background(),
		&cmsyv1.AcceptInviteRequest{Token: token, Name: "Invited", Password: testPassword})
	return b, res.GetUser(), err
}

func (s *sso) resetPassword(t testing.TB, userID string) (*browser, *cmsyv1.ResetPasswordRequest) {
	t.Helper()
	res, err := s.root.on("a").users.CreatePasswordReset(context.Background(),
		&cmsyv1.CreatePasswordResetRequest{UserId: userID})
	must(t, err)
	return s.visitor(t, "a"), &cmsyv1.ResetPasswordRequest{Token: token(t, res.GetLink()), Password: testPassword}
}

func TestProviderLinkNeedsPassword(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	start := func(b *browser, password string) error {
		_, err := b.profile.StartProviderLink(ctx, &cmsyv1.StartProviderLinkRequest{CurrentPassword: password})
		return err
	}
	change := func(b *browser, password string) error {
		_, err := b.profile.ChangePassword(ctx,
			&cmsyv1.ChangePasswordRequest{CurrentPassword: password, NewPassword: "another long password"})
		return err
	}

	wantCode(t, "no password in the request", start(ana.browser, ""), connect.CodeInvalidArgument)
	wrong := start(ana.browser, "wrong password here")
	wantReason(t, "wrong password", wrong, cmsyv1.ErrorReason_ERROR_REASON_WRONG_PASSWORD)
	wantCode(t, "wrong password", wrong, connect.CodeInvalidArgument)
	must(t, ana.signedIn())
	if n := s.count(t, "login_attempts"); n != 0 {
		t.Errorf("attempts = %d", n)
	}
	must(t, start(ana.browser, testPassword))

	// The same limit as for a change of the password.
	bob := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	for range 3 {
		wantReason(t, "guess", start(bob.browser, "wrong password here"),
			cmsyv1.ErrorReason_ERROR_REASON_WRONG_PASSWORD)
	}
	for range 2 {
		wantReason(t, "guess", change(bob.browser, "wrong password here"),
			cmsyv1.ErrorReason_ERROR_REASON_WRONG_PASSWORD)
	}
	wantReason(t, "link while blocked", start(bob.browser, testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)
	wantReason(t, "change while blocked", change(bob.browser, testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)

	s.exec(t, "UPDATE platform.users SET password_hash = NULL WHERE id = $1", ana.id)
	wantReason(t, "no password", start(ana.browser, testPassword), cmsyv1.ErrorReason_ERROR_REASON_NO_PASSWORD)
	if n := s.count(t, "login_attempts"); n != 1 {
		t.Errorf("attempts = %d", n)
	}
}

func TestResetRemovesProvider(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	identity := person("ana", ana.email)
	s.newAddress(ana.browser)
	want(t, "link", ana.link(t, identity), "/t/a/profile?linked=1")
	other := s.visitor(t, "a")
	want(t, "provider login", other.providerLogin(t, identity), "/t/a")
	unlinked := func() int { return len(s.events(t, "user.provider_unlinked")) }

	b, req := s.resetPassword(t, ana.id)
	_, err := b.auth.ResetPassword(ctx, req)
	must(t, err)
	if b.me(t).GetProviderLinked() || s.count(t, "user_identities") != 0 || unlinked() != 1 {
		t.Errorf("identities %d, events %d", s.count(t, "user_identities"), unlinked())
	}
	event := s.events(t, "user.provider_unlinked")[0]
	if event.GetActorUserId() != ana.id || event.GetDetails()["email"] != ana.email {
		t.Errorf("event = %v", event)
	}
	wantCode(t, "session of the provider", other.signedIn(), connect.CodeUnauthenticated)
	want(t, "old identity", s.visitor(t, "a").providerLogin(t, identity), "/t/a/login?error=email_exists")

	// Without a connection there is nothing to remove.
	b, req = s.resetPassword(t, ana.id)
	_, err = b.auth.ResetPassword(ctx, req)
	must(t, err)
	if unlinked() != 1 {
		t.Errorf("events = %d", unlinked())
	}

	// A user without a password keeps the only way in.
	po := person("po", "po@example.com")
	want(t, "new", s.visitor(t, "a").providerLogin(t, po), "/t/a/waiting")
	s.approve(t, "po@example.com")
	id := s.user(t, "po@example.com").GetId()
	b, req = s.resetPassword(t, id)
	_, err = b.auth.ResetPassword(ctx, req)
	must(t, err)
	if !b.me(t).GetProviderLinked() || unlinked() != 1 {
		t.Errorf("the connection is gone, events %d", unlinked())
	}
	want(t, "provider only", s.visitor(t, "a").providerLogin(t, po), "/t/a")

	// Now the user has a password. A login at the provider that runs at the
	// same time as the reset does not get in.
	b, req = s.resetPassword(t, id)
	late := s.visitor(t, "a")
	callback := late.startLogin(t, po)
	var (
		page               string
		resetErr, loginErr error
	)
	s.race(t, "po@example.com",
		func() { _, resetErr = b.auth.ResetPassword(ctx, req) },
		func() { _, page, loginErr = late.follow(callback) },
	)
	must(t, errors.Join(resetErr, loginErr))
	want(t, "login during the reset", page, "/t/a/login?error=email_exists")
	wantCode(t, "no session", late.signedIn(), connect.CodeUnauthenticated)
	if s.count(t, "user_identities") != 0 || unlinked() != 2 {
		t.Errorf("identities %d, events %d", s.count(t, "user_identities"), unlinked())
	}
}

func TestInviteWinsOverAccessRequest(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	s.tenant(t, s.root, "b")
	s.save(t, "b")
	admin := s.root.on("a").users
	invited := func(email string) error {
		_, err := admin.InviteUser(ctx, &cmsyv1.InviteUserRequest{Email: email, Role: cmsyv1.Role_ROLE_EDITOR})
		return err
	}

	// Somebody asks for access with the email of another person. The person of
	// tenant b has the same email and stays.
	want(t, "other tenant", s.visitor(t, "b").providerLogin(t, person("x", "eve@example.com")), "/t/b/waiting")
	for _, rejected := range []bool{false, true} {
		email, sub := "eve@example.com", "eve"
		if rejected {
			email, sub = "rex@example.com", "rex"
		}
		stranger := person(sub, email)
		want(t, "request", s.visitor(t, "a").providerLogin(t, stranger), "/t/a/waiting")
		old := s.user(t, email).GetId()
		if rejected {
			_, err := admin.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: old})
			must(t, err)
		}
		b, user, err := s.acceptNew(t, invite(t, s.root, "a", email, cmsyv1.Role_ROLE_EDITOR))
		must(t, err)
		must(t, b.signedIn())
		if user.GetId() == old || user.GetStatus() != cmsyv1.UserStatus_USER_STATUS_ACTIVE ||
			user.GetRole() != cmsyv1.Role_ROLE_EDITOR || b.me(t).GetProviderLinked() {
			t.Errorf("user = %v", user)
		}
		events := s.events(t, "user.access_request_removed")
		if len(events) == 0 || events[0].GetDetails()["email"] != email || events[0].GetDetails()["user_id"] != old ||
			events[0].GetActorUserId() != user.GetId() {
			t.Errorf("events = %v", events)
		}
		late := s.visitor(t, "a")
		want(t, "stranger later", late.providerLogin(t, stranger), "/t/a/login?error=email_exists")
	}
	if n := len(s.strings(t, "SELECT email FROM platform.users WHERE email = 'eve@example.com'")); n != 2 {
		t.Errorf("users with the email = %d, want one in each tenant", n)
	}
	if n := s.count(t, "user_identities"); n != 1 {
		t.Errorf("identities = %d, want the one of tenant b", n)
	}

	// The invited person uses the provider button first.
	early := invite(t, s.root, "a", "ina@example.com", cmsyv1.Role_ROLE_WRITER)
	want(t, "button first", s.visitor(t, "a").providerLogin(t, person("ina", "ina@example.com")), "/t/a/waiting")
	_, _, err := s.acceptNew(t, early)
	must(t, err)

	// A user who was active keeps the email.
	for _, name := range []string{"active", "disabled", "rejected"} {
		email := name + "@example.com"
		old := invite(t, s.root, "a", email, cmsyv1.Role_ROLE_WRITER)
		answers := person(name, email)
		want(t, "request", s.visitor(t, "a").providerLogin(t, answers), "/t/a/waiting")
		s.approve(t, email)
		id := s.user(t, email).GetId()
		switch name {
		case "disabled":
			_, err := admin.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: id})
			must(t, err)
		case "rejected":
			want(t, "login", s.visitor(t, "a").providerLogin(t, answers), "/t/a")
			_, err := admin.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: id})
			must(t, err)
		}
		wantReason(t, "invite "+name, invited(email), cmsyv1.ErrorReason_ERROR_REASON_EMAIL_TAKEN)
		// The approval ended the invite.
		_, _, err := s.acceptNew(t, old)
		wantReason(t, "old invite "+name, err, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
		if got := s.user(t, email).GetId(); got != id {
			t.Errorf("%s: the user changed", name)
		}
	}
	if n := len(s.events(t, "user.access_request_removed")); n != 3 {
		t.Errorf("events = %d", n)
	}
}

func TestInviteAndOtherWorkAtTheSameTime(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	boss := s.member(t, s.root, "a", cmsyv1.Role_ROLE_ADMIN)
	request := func(email string) (string, string) {
		t.Helper()
		token := invite(t, s.root, "a", email, cmsyv1.Role_ROLE_WRITER)
		want(t, "request", s.visitor(t, "a").providerLogin(t, person(email, email)), "/t/a/waiting")
		return s.user(t, email).GetId(), token
	}
	ids := func(email string) []string {
		return s.strings(t, "SELECT id::text FROM platform.users WHERE email = $1", email)
	}

	for _, approveFirst := range []bool{true, false} {
		email := "second@example.com"
		if approveFirst {
			email = "first@example.com"
		}
		id, token := request(email)
		var approveErr, acceptErr error
		approve := func() {
			_, approveErr = boss.users.ApproveUser(ctx, &cmsyv1.ApproveUserRequest{UserId: id})
		}
		b := s.visitor(t, "a")
		accept := func() {
			_, acceptErr = b.auth.AcceptInvite(ctx,
				&cmsyv1.AcceptInviteRequest{Token: token, Name: "Invited", Password: testPassword})
		}
		if approveFirst {
			s.race(t, email, approve, accept)
			must(t, approveErr)
			wantReason(t, "accept after the approval", acceptErr, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
			if got := ids(email); !slices.Equal(got, []string{id}) {
				t.Errorf("users = %v", got)
			}
		} else {
			s.race(t, email, accept, approve)
			must(t, acceptErr)
			wantCode(t, "approval after the accept", approveErr, connect.CodeNotFound)
			if got := ids(email); len(got) != 1 || got[0] == id {
				t.Errorf("users = %v", got)
			}
		}
	}

	// A login of the waiting user while the invite removes the user.
	const email = "third@example.com"
	_, token := request(email)
	b, late := s.visitor(t, "a"), s.visitor(t, "a")
	callback := late.startLogin(t, person(email, email))
	var (
		page                string
		acceptErr, loginErr error
	)
	s.race(t, email,
		func() {
			_, acceptErr = b.auth.AcceptInvite(ctx,
				&cmsyv1.AcceptInviteRequest{Token: token, Name: "Invited", Password: testPassword})
		},
		func() { _, page, loginErr = late.follow(callback) },
	)
	must(t, errors.Join(acceptErr, loginErr))
	want(t, "login during the accept", page, "/t/a/login?error=email_exists")
}

// ask is a person who asks for access with the provider.
func (s *sso) ask(t testing.TB, sub, email string) {
	t.Helper()
	want(t, "request of "+email, s.visitor(t, "a").providerLogin(t, person(sub, email)), "/t/a/waiting")
}

// enter logs the person in with the provider in a new browser.
func (s *sso) enter(t testing.TB, sub, email string) {
	t.Helper()
	want(t, "login of "+email, s.visitor(t, "a").providerLogin(t, person(sub, email)), "/t/a")
}

func TestOldInviteDoesNotBringAUserBack(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	admin := s.root.on("a").users
	refused := func(step, token string) {
		t.Helper()
		_, user, err := s.acceptNew(t, token)
		wantReason(t, step, err, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID)
		if err == nil {
			t.Errorf("%s: a new account: %v", step, user)
		}
	}

	// The approval ends the invite. Else it works again when the provider
	// gives another email to the user.
	early := invite(t, s.root, "a", "mal@example.com", cmsyv1.Role_ROLE_ADMIN)
	s.ask(t, "mal", "mal@example.com")
	s.approve(t, "mal@example.com")
	s.enter(t, "mal", "mal@example.com")
	s.enter(t, "mal", "mal2@example.com")
	_, err := admin.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: s.user(t, "mal2@example.com").GetId()})
	must(t, err)
	refused("disabled user", early)

	// A user who never logged in, and is rejected after the approval.
	early = invite(t, s.root, "a", "nia@example.com", cmsyv1.Role_ROLE_ADMIN)
	s.ask(t, "nia", "nia@example.com")
	s.approve(t, "nia@example.com")
	_, err = admin.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: s.user(t, "nia@example.com").GetId()})
	must(t, err)
	refused("rejected user", early)

	// An invite that was made for an email before the user got it.
	for name, change := range map[string]func(id string) error{
		"disable": func(id string) error {
			_, err := admin.DisableUser(ctx, &cmsyv1.DisableUserRequest{UserId: id})
			return err
		},
		"role": func(id string) error {
			_, err := admin.ChangeUserRole(ctx,
				&cmsyv1.ChangeUserRoleRequest{UserId: id, Role: cmsyv1.Role_ROLE_EDITOR})
			return err
		},
		"reject": func(id string) error {
			_, err := admin.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: id})
			return err
		},
	} {
		first, next := name+"@example.com", name+"2@example.com"
		s.ask(t, name, first)
		s.approve(t, first)
		late := invite(t, s.root, "a", next, cmsyv1.Role_ROLE_ADMIN)
		s.enter(t, name, next)
		must(t, change(s.user(t, next).GetId()))
		if n := s.strings(t, "SELECT email FROM platform.invites WHERE email = $1", next); len(n) != 0 {
			t.Errorf("%s: the invite stays", name)
			continue
		}
		refused(name, late)
	}
}

func TestPasswordChangeEndsTheProvider(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	change := func(b *browser, current, next string) error {
		_, err := b.profile.ChangePassword(ctx,
			&cmsyv1.ChangePasswordRequest{CurrentPassword: current, NewPassword: next})
		return err
	}
	unlinked := func() int { return len(s.events(t, "user.provider_unlinked")) }

	// A thief with the password connects an own account of the provider.
	thief := person("thief", "thief@example.net")
	s.newAddress(ana.browser)
	want(t, "link", ana.link(t, thief), "/t/a/profile?linked=1")
	other := s.visitor(t, "a")
	want(t, "provider login", other.providerLogin(t, thief), "/t/a")
	// The provider never changes the email of a user with a password.
	want(t, "email", ana.me(t).GetUser().GetEmail(), ana.email)

	const second = "another long password"
	must(t, change(ana.browser, testPassword, second))
	must(t, ana.signedIn())
	wantCode(t, "session of the thief", other.signedIn(), connect.CodeUnauthenticated)
	if ana.me(t).GetProviderLinked() || s.count(t, "user_identities") != 0 || unlinked() != 1 {
		t.Errorf("identities %d, events %d", s.count(t, "user_identities"), unlinked())
	}
	want(t, "old identity", s.visitor(t, "a").providerLogin(t, thief), "/t/a/waiting")

	// Without a connection there is nothing to remove.
	must(t, change(ana.browser, second, testPassword))
	if unlinked() != 1 {
		t.Errorf("events = %d", unlinked())
	}

	// A login at the provider that runs at the same time does not get in.
	own := person("own", ana.email)
	s.newAddress(ana.browser)
	want(t, "link again", ana.link(t, own), "/t/a/profile?linked=1")
	late := s.visitor(t, "a")
	callback := late.startLogin(t, own)
	var (
		page                string
		changeErr, loginErr error
	)
	s.race(t, ana.email,
		func() { changeErr = change(ana.browser, testPassword, second) },
		func() { _, page, loginErr = late.follow(callback) },
	)
	must(t, errors.Join(changeErr, loginErr))
	want(t, "login during the change", page, "/t/a/login?error=email_exists")
	wantCode(t, "no session", late.signedIn(), connect.CodeUnauthenticated)

	// The deployment admin has no provider.
	must(t, change(s.root, testPassword, second))
}

// A damaged hash is an error of the server: no password was checked. Such an
// attempt does not count against the account.
func TestFailedCheckIsNoFailedLogin(t *testing.T) {
	a := newApp(t)
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_WRITER)
	a.exec(t, "UPDATE platform.users SET password_hash = 'damaged' WHERE id = $1", ana.id)
	b := a.browser(t, "bakery")
	for range 7 {
		wantCode(t, "login", b.login(ana.email, testPassword), connect.CodeInternal)
		_, err := ana.profile.ChangePassword(t.Context(), &cmsyv1.ChangePasswordRequest{
			CurrentPassword: testPassword, NewPassword: "another long password",
		})
		wantCode(t, "change", err, connect.CodeInternal)
	}
}

func TestSignInsOfAUserAreLimited(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	identity := person("ana", ana.email)
	s.newAddress(ana.browser)
	want(t, "link", ana.link(t, identity), "/t/a/profile?linked=1")

	from := func(address string) *browser {
		b := s.browser(t, "a")
		b.header.Set("X-Forwarded-For", address)
		return b
	}
	var first, last *browser
	for i := range 60 {
		last = from("10.9.0.1")
		must(t, last.login(ana.email, testPassword))
		if i == 0 {
			first = last
		}
	}
	sessions := s.strings(t, "SELECT id::text FROM platform.sessions WHERE user_id = $1", ana.id)
	if len(sessions) != 50 {
		t.Errorf("sessions = %d, want 50", len(sessions))
	}
	wantCode(t, "the oldest session", first.signedIn(), connect.CodeUnauthenticated)
	must(t, last.signedIn())

	events := len(s.events(t, "user.login"))
	wantReason(t, "too many logins", from("10.9.0.1").login(ana.email, testPassword),
		cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED)
	want(t, "too many logins with the provider", from("10.9.0.1").providerLogin(t, identity),
		"/t/a/login?error=too_many_logins")
	if n := len(s.events(t, "user.login")); n != events {
		t.Errorf("events %d, then %d", events, n)
	}
	// Another address and another user can log in.
	must(t, from("10.9.0.2").login(ana.email, testPassword))
	bob := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	must(t, from("10.9.0.1").login(bob.email, testPassword))
	_, err := ana.profile.GetMe(ctx, &cmsyv1.GetMeRequest{})
	wantCode(t, "the session of the invite", err, connect.CodeUnauthenticated)
}

// An admin session alone must not set a new password for its own account.
func TestNoResetLinkForTheOwnAccount(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	boss := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	other := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	reset := func(by *browser, id string) error {
		_, err := by.users.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: id})
		return err
	}
	wantCode(t, "own account", reset(boss.browser, boss.id), connect.CodePermissionDenied)
	if n := a.strings(t, "SELECT id::text FROM platform.invites WHERE purpose = 'password_reset'"); len(n) != 0 {
		t.Errorf("links = %v", n)
	}
	must(t, reset(other.browser, boss.id))
	must(t, reset(root.on("bakery"), boss.id))
}

func TestProviderChangeRemovesAccessRequests(t *testing.T) {
	s := newSSO(t)
	ctx := t.Context()
	s.save(t, "a")
	s.tenant(t, s.root, "b")
	s.save(t, "b")
	admin := s.root.on("a")
	emails := func() []string {
		t.Helper()
		return s.strings(t, `SELECT u.email FROM platform.users u JOIN platform.tenants t ON t.id = u.tenant_id
			WHERE t.slug = 'a' ORDER BY u.email`)
	}
	want(t, "other tenant", s.visitor(t, "b").providerLogin(t, person("b", "b@example.com")), "/t/b/waiting")
	s.ask(t, "active", "active@example.com")
	s.approve(t, "active@example.com")
	s.ask(t, "rejected", "rejected@example.com")
	_, err := admin.users.RejectUser(ctx,
		&cmsyv1.RejectUserRequest{UserId: s.user(t, "rejected@example.com").GetId()})
	must(t, err)
	s.ask(t, "waiting", "waiting@example.com")
	waiting := s.user(t, "waiting@example.com").GetId()

	res := s.save(t, "a", func(r *cmsyv1.SaveProviderRequest) { r.Issuer = s.issuer + "/second" })
	if res.GetRemovedConnections() != 3 {
		t.Errorf("removed connections = %d", res.GetRemovedConnections())
	}
	kept := []string{"active@example.com", "rejected@example.com"}
	if got := emails(); !slices.Equal(got, kept) {
		t.Errorf("users after the new issuer = %v", got)
	}
	events := s.events(t, "user.access_request_removed")
	if len(events) != 1 || events[0].GetDetails()["user_id"] != waiting {
		t.Errorf("events = %v", events)
	}
	// The person can ask again.
	s.ask(t, "waiting", "waiting@example.com")

	_, err = admin.providers.DeleteProvider(ctx, &cmsyv1.DeleteProviderRequest{})
	must(t, err)
	if got := emails(); !slices.Equal(got, kept) {
		t.Errorf("users after the delete = %v", got)
	}
	if n := len(s.events(t, "user.access_request_removed")); n != 2 {
		t.Errorf("events = %d", n)
	}
	// The other tenant keeps its request.
	if n := s.strings(t, "SELECT email FROM platform.users WHERE email = 'b@example.com'"); len(n) != 1 {
		t.Errorf("users of b = %v", n)
	}
}

func TestUnlinkEndsTheOtherSessions(t *testing.T) {
	s := newSSO(t)
	s.save(t, "a")
	ana := s.member(t, s.root, "a", cmsyv1.Role_ROLE_WRITER)
	identity := person("ana", ana.email)
	s.newAddress(ana.browser)
	want(t, "link", ana.link(t, identity), "/t/a/profile?linked=1")
	other := s.visitor(t, "a")
	want(t, "provider login", other.providerLogin(t, identity), "/t/a")

	_, err := ana.profile.UnlinkProvider(t.Context(), &cmsyv1.UnlinkProviderRequest{})
	must(t, err)
	must(t, ana.signedIn())
	wantCode(t, "another session", other.signedIn(), connect.CodeUnauthenticated)
}
