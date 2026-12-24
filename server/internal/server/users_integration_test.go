//go:build integration

package server

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

func disable(t *testing.T, by *browser, id string) error {
	t.Helper()
	_, err := by.users.DisableUser(t.Context(), &cmsyv1.DisableUserRequest{UserId: id})
	return err
}

func setRole(t *testing.T, by *browser, id string, role cmsyv1.Role) error {
	t.Helper()
	_, err := by.users.ChangeUserRole(t.Context(), &cmsyv1.ChangeUserRoleRequest{UserId: id, Role: role})
	return err
}

func TestUserManagement(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	a.tenant(t, root, "atelier")
	boss := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_WRITER)
	stranger := a.member(t, root, "atelier", cmsyv1.Role_ROLE_ADMIN)

	// A tenant admin cannot reach the users of another tenant.
	wantCode(t, "another tenant", disable(t, stranger.browser, ana.id), connect.CodeNotFound)
	wantCode(t, "the deployment admin at another tenant", disable(t, root.on("atelier"), ana.id), connect.CodeNotFound)
	admin := a.strings(t, "SELECT id::text FROM platform.users WHERE tenant_id IS NULL")[0]
	wantCode(t, "the deployment admin as a target", disable(t, root.on("bakery"), admin), connect.CodeNotFound)

	// A new role works at once.
	_, err := ana.users.ListUsers(ctx, &cmsyv1.ListUsersRequest{})
	wantCode(t, "a writer", err, connect.CodePermissionDenied)
	must(t, setRole(t, boss.browser, ana.id, cmsyv1.Role_ROLE_ADMIN))
	_, err = ana.users.ListUsers(ctx, &cmsyv1.ListUsersRequest{})
	must(t, err)
	must(t, setRole(t, boss.browser, ana.id, cmsyv1.Role_ROLE_WRITER))

	// Disable ends the access and the sessions.
	must(t, disable(t, boss.browser, ana.id))
	wantCode(t, "disabled", ana.signedIn(), connect.CodeUnauthenticated)
	if n := a.strings(t, "SELECT id::text FROM platform.sessions WHERE user_id = $1", ana.id); len(n) != 0 {
		t.Errorf("sessions = %v", n)
	}
	wantReason(t, "disable again", disable(t, boss.browser, ana.id), cmsyv1.ErrorReason_ERROR_REASON_INVALID_STATUS)
	_, err = boss.users.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: ana.id})
	wantReason(t, "reset of a disabled user", err, cmsyv1.ErrorReason_ERROR_REASON_INVALID_STATUS)
	list, err := boss.users.ListUsers(ctx, &cmsyv1.ListUsersRequest{Status: cmsyv1.UserStatus_USER_STATUS_DISABLED})
	must(t, err)
	if len(list.GetUsers()) != 1 || list.GetUsers()[0].GetId() != ana.id {
		t.Errorf("disabled users = %v", list.GetUsers())
	}
	enabled, err := boss.users.EnableUser(ctx, &cmsyv1.EnableUserRequest{UserId: ana.id})
	must(t, err)
	if enabled.GetUser().GetStatus() != cmsyv1.UserStatus_USER_STATUS_ACTIVE {
		t.Errorf("user = %v", enabled.GetUser())
	}
	// Enable does not bring back a session.
	wantCode(t, "enabled", ana.signedIn(), connect.CodeUnauthenticated)
	must(t, ana.login(ana.email, testPassword))

	// Reject, then approve with a role. Without a role it is writer.
	_, err = boss.users.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: ana.id})
	must(t, err)
	wantCode(t, "rejected", ana.signedIn(), connect.CodeUnauthenticated)
	approved, err := boss.users.ApproveUser(ctx, &cmsyv1.ApproveUserRequest{UserId: ana.id})
	must(t, err)
	if approved.GetUser().GetRole() != cmsyv1.Role_ROLE_WRITER {
		t.Errorf("user = %v", approved.GetUser())
	}
	_, err = boss.users.ApproveUser(ctx, &cmsyv1.ApproveUserRequest{UserId: ana.id})
	wantReason(t, "approve an active user", err, cmsyv1.ErrorReason_ERROR_REASON_INVALID_STATUS)

	// Waiting users of all tenants.
	a.exec(t, "UPDATE platform.users SET status = 'pending' WHERE id = $1", ana.id)
	waiting, err := root.tenants.ListWaitingUsers(ctx, &cmsyv1.ListWaitingUsersRequest{})
	must(t, err)
	if len(waiting.GetUsers()) != 1 || waiting.GetUsers()[0].GetTenantSlug() != "bakery" ||
		waiting.GetUsers()[0].GetUser().GetId() != ana.id {
		t.Errorf("waiting = %v", waiting.GetUsers())
	}
	tenants, err := root.tenants.ListTenants(ctx, &cmsyv1.ListTenantsRequest{})
	must(t, err)
	if got := tenants.GetTenants()[1]; got.GetSlug() != "bakery" || got.GetUserCount() != 1 || got.GetPendingCount() != 1 {
		t.Errorf("tenant = %v", got)
	}
	approved, err = root.on("bakery").users.ApproveUser(ctx,
		&cmsyv1.ApproveUserRequest{UserId: ana.id, Role: cmsyv1.Role_ROLE_EDITOR})
	must(t, err)
	if approved.GetUser().GetRole() != cmsyv1.Role_ROLE_EDITOR {
		t.Errorf("user = %v", approved.GetUser())
	}

	// An admin sees and ends the sessions of a user.
	must(t, ana.login(ana.email, testPassword))
	other := a.browser(t, "bakery")
	must(t, other.login(ana.email, testPassword))
	sessions, err := boss.users.ListUserSessions(ctx, &cmsyv1.ListUserSessionsRequest{UserId: ana.id})
	must(t, err)
	if len(sessions.GetSessions()) != 2 || sessions.GetSessions()[0].GetCurrent() {
		t.Fatalf("sessions = %v", sessions.GetSessions())
	}
	_, err = stranger.users.ListUserSessions(ctx, &cmsyv1.ListUserSessionsRequest{UserId: ana.id})
	wantCode(t, "sessions at another tenant", err, connect.CodeNotFound)
	id := sessions.GetSessions()[0].GetId()
	_, err = stranger.users.EndUserSession(ctx, &cmsyv1.EndUserSessionRequest{UserId: ana.id, SessionId: id})
	wantCode(t, "end at another tenant", err, connect.CodeNotFound)
	_, err = boss.users.EndUserSession(ctx, &cmsyv1.EndUserSessionRequest{UserId: ana.id, SessionId: id})
	must(t, err)
	wantCode(t, "the newest session", other.signedIn(), connect.CodeUnauthenticated)
	must(t, ana.signedIn())
	_, err = boss.users.EndUserSessions(ctx, &cmsyv1.EndUserSessionsRequest{UserId: ana.id})
	must(t, err)
	wantCode(t, "all sessions", ana.signedIn(), connect.CodeUnauthenticated)

	// The own name.
	renamed, err := boss.profile.UpdateName(ctx, &cmsyv1.UpdateNameRequest{Name: "  Boss  "})
	must(t, err)
	if renamed.GetUser().GetName() != "Boss" {
		t.Errorf("name = %q", renamed.GetUser().GetName())
	}
}

func TestLastAdmin(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	first := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	lastAdmin := cmsyv1.ErrorReason_ERROR_REASON_LAST_ADMIN

	wantReason(t, "disable self", disable(t, first.browser, first.id), lastAdmin)
	wantReason(t, "demote self", setRole(t, first.browser, first.id, cmsyv1.Role_ROLE_EDITOR), lastAdmin)
	_, err := first.users.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: first.id})
	wantReason(t, "reject self", err, lastAdmin)
	// A change that keeps an admin is allowed.
	must(t, setRole(t, first.browser, first.id, cmsyv1.Role_ROLE_ADMIN))
	// The deployment admin can.
	must(t, setRole(t, root.on("bakery"), first.id, cmsyv1.Role_ROLE_WRITER))
	must(t, setRole(t, root.on("bakery"), first.id, cmsyv1.Role_ROLE_ADMIN))

	second := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	activeAdmins := func() []string {
		t.Helper()
		return a.strings(t, "SELECT id::text FROM platform.users WHERE role = 'admin' AND status = 'active'")
	}
	// Two changes at the same time must not leave the tenant without an admin.
	race := func(step string, change func(by member, other member) error) {
		t.Helper()
		for range 10 {
			var (
				wg   sync.WaitGroup
				errs [2]error
			)
			pair := [2]member{first, second}
			for i := range errs {
				wg.Go(func() { errs[i] = change(pair[i], pair[1-i]) })
			}
			wg.Wait()
			if (errs[0] == nil) == (errs[1] == nil) {
				t.Fatalf("%s: %v, %v", step, errs[0], errs[1])
			}
			for _, err := range errs {
				code := connect.CodeOf(err)
				if err != nil && reason(err) != lastAdmin && code != connect.CodePermissionDenied &&
					code != connect.CodeUnauthenticated {
					t.Fatalf("%s: %v", step, err)
				}
			}
			if n := activeAdmins(); len(n) != 1 {
				t.Fatalf("%s: active admins = %v", step, n)
			}
			// Restore both admins.
			for _, m := range pair {
				a.exec(t, "UPDATE platform.users SET role = 'admin', status = 'active' WHERE id = $1", m.id)
				must(t, m.login(m.email, testPassword))
			}
		}
	}
	race("demote each other", func(by, other member) error {
		return setRole(t, by.browser, other.id, cmsyv1.Role_ROLE_WRITER)
	})
	race("disable each other", func(by, other member) error { return disable(t, by.browser, other.id) })
	race("demote self", func(by, _ member) error { return setRole(t, by.browser, by.id, cmsyv1.Role_ROLE_WRITER) })
}

func TestFormerAdminCannotUseOldLinks(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	a.tenant(t, root, "bakery")
	stays := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	invalid := cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID

	for name, remove := range map[string]func(id string) error{
		"disabled": func(id string) error { return disable(t, stays.browser, id) },
		"demoted":  func(id string) error { return setRole(t, stays.browser, id, cmsyv1.Role_ROLE_WRITER) },
	} {
		former := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
		link := invite(t, former.browser, "bakery", name+"@example.com", cmsyv1.Role_ROLE_ADMIN)
		reset, err := former.users.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: stays.id})
		must(t, err)
		kept := invite(t, stays.browser, "bakery", name+"-kept@example.com", cmsyv1.Role_ROLE_WRITER)

		must(t, remove(former.id))
		visitor := a.browser(t, "bakery")
		_, err = visitor.auth.GetInvite(ctx, &cmsyv1.GetInviteRequest{Token: link})
		wantReason(t, name+": invite", err, invalid)
		_, err = visitor.auth.ResetPassword(ctx,
			&cmsyv1.ResetPasswordRequest{Token: token(t, reset.GetLink()), Password: "a new long password"})
		wantReason(t, name+": reset", err, invalid)
		_, err = visitor.auth.GetInvite(ctx, &cmsyv1.GetInviteRequest{Token: kept})
		must(t, err)
	}
}

func TestTenants(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	bakery := a.tenant(t, root, "bakery")
	if !bakery.GetOnline() || bakery.GetName() != "BAKERY" || bakery.GetCreatedAt() == nil {
		t.Errorf("tenant = %v", bakery)
	}
	_, err := root.tenants.CreateTenant(ctx, &cmsyv1.CreateTenantRequest{Slug: "bakery", Name: "x", DefaultLocale: "en"})
	wantReason(t, "a taken slug", err, cmsyv1.ErrorReason_ERROR_REASON_SLUG_TAKEN)
	for name, req := range map[string]*cmsyv1.CreateTenantRequest{
		"slug":   {Slug: "Bad Slug", Name: "x", DefaultLocale: "en"},
		"name":   {Slug: "x", Name: "  ", DefaultLocale: "en"},
		"locale": {Slug: "x", Name: "x", DefaultLocale: "english"},
	} {
		_, err := root.tenants.CreateTenant(ctx, req)
		wantCode(t, "wrong "+name, err, connect.CodeInvalidArgument)
	}
	atelier := a.tenant(t, root, "atelier")
	ana := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)

	_, err = root.tenants.UpdateTenant(ctx, &cmsyv1.UpdateTenantRequest{TenantId: bakery.GetId(), Slug: "atelier", Name: "x"})
	wantReason(t, "rename to a taken slug", err, cmsyv1.ErrorReason_ERROR_REASON_SLUG_TAKEN)
	updated, err := root.tenants.UpdateTenant(ctx,
		&cmsyv1.UpdateTenantRequest{TenantId: bakery.GetId(), Slug: "bread", Name: "Bread"})
	must(t, err)
	if got := updated.GetTenant(); got.GetSlug() != "bread" || got.GetName() != "Bread" || got.GetUserCount() != 1 {
		t.Errorf("tenant = %v", got)
	}
	// The session stays, because the cookie has the key of the tenant.
	must(t, ana.on("bread").signedIn())
	wantCode(t, "the old slug", ana.signedIn(), connect.CodeNotFound)

	remove := func(id, slug string) error {
		_, err := root.tenants.DeleteTenant(ctx, &cmsyv1.DeleteTenantRequest{TenantId: id, ConfirmSlug: slug})
		return err
	}
	wantReason(t, "wrong slug", remove(bakery.GetId(), "bakery"), cmsyv1.ErrorReason_ERROR_REASON_SLUG_MISMATCH)
	must(t, remove(bakery.GetId(), "bread"))
	wantCode(t, "a deleted tenant", remove(bakery.GetId(), "bread"), connect.CodeNotFound)
	for _, table := range []string{"users", "sessions", "invites"} {
		if n := a.strings(t, "SELECT id::text FROM platform."+table+" WHERE tenant_id = $1", bakery.GetId()); len(n) != 0 {
			t.Errorf("%s of the deleted tenant = %v", table, n)
		}
	}
	list, err := root.tenants.ListTenants(ctx, &cmsyv1.ListTenantsRequest{})
	must(t, err)
	if len(list.GetTenants()) != 1 || list.GetTenants()[0].GetId() != atelier.GetId() {
		t.Errorf("tenants = %v", list.GetTenants())
	}

	// The log of the deployment has its own events and the new tenants. The events
	// of the deleted tenant are gone.
	events, err := root.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{})
	must(t, err)
	var actions []string
	for _, e := range events.GetEvents() {
		actions = append(actions, e.GetAction())
		if e.GetActorKind() != cmsyv1.ActorKind_ACTOR_KIND_DEPLOYMENT_ADMIN || e.GetActorName() != "Root" ||
			e.GetActorUserId() == "" {
			t.Errorf("event = %v", e)
		}
	}
	if want := []string{"tenant.deleted", "tenant.created", "setup.completed"}; !slices.Equal(actions, want) {
		t.Errorf("actions = %v", actions)
	}
}

// The audit log has each step, and no secret is in it or in the server log.
func TestAuditLogAndNoSecrets(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	root := a.admin(t)
	bakery := a.tenant(t, root, "bakery")
	a.tenant(t, root, "atelier")

	secrets := []string{testPassword, "a second long password", "a wrong long password", "$argon2id$", root.cookie(t, "cmsy_admin")}
	cookie := "cmsy_" + a.key(t, bakery.GetId())

	boss := a.member(t, root, "bakery", cmsyv1.Role_ROLE_ADMIN)
	inviteToken := invite(t, boss.browser, "bakery", "ana@example.com", cmsyv1.Role_ROLE_WRITER)
	ana := a.browser(t, "bakery")
	res, err := ana.auth.AcceptInvite(ctx,
		&cmsyv1.AcceptInviteRequest{Token: inviteToken, Name: "Ana", Password: testPassword})
	must(t, err)
	id := res.GetUser().GetId()
	secrets = append(secrets, inviteToken, ana.cookie(t, cookie), boss.cookie(t, cookie))

	must(t, a.browser(t, "bakery").login("ana@example.com", testPassword))
	_ = a.browser(t, "bakery").login("ana@example.com", "a wrong long password")
	_, err = ana.profile.ChangePassword(ctx,
		&cmsyv1.ChangePasswordRequest{CurrentPassword: testPassword, NewPassword: "a second long password"})
	must(t, err)
	link, err := boss.users.CreatePasswordReset(ctx, &cmsyv1.CreatePasswordResetRequest{UserId: id})
	must(t, err)
	resetToken := token(t, link.GetLink())
	_, err = ana.auth.ResetPassword(ctx,
		&cmsyv1.ResetPasswordRequest{Token: resetToken, Password: "a second long password"})
	must(t, err)
	secrets = append(secrets, resetToken, ana.cookie(t, cookie))
	// A request that fails must not log its input.
	_, err = ana.auth.AcceptInvite(ctx, &cmsyv1.AcceptInviteRequest{Token: inviteToken, Name: "x", Password: "short-pw"})
	wantCode(t, "a short password", err, connect.CodeInvalidArgument)
	if strings.Contains(err.Error(), "short-pw") {
		t.Errorf("the error has the password: %v", err)
	}

	must(t, disable(t, boss.browser, id))
	_, err = boss.users.EnableUser(ctx, &cmsyv1.EnableUserRequest{UserId: id})
	must(t, err)
	must(t, setRole(t, boss.browser, id, cmsyv1.Role_ROLE_EDITOR))
	_, err = boss.users.RejectUser(ctx, &cmsyv1.RejectUserRequest{UserId: id})
	must(t, err)
	_, err = boss.users.ApproveUser(ctx, &cmsyv1.ApproveUserRequest{UserId: id})
	must(t, err)
	unused := invite(t, boss.browser, "bakery", "bo@example.com", cmsyv1.Role_ROLE_WRITER)
	secrets = append(secrets, unused)
	invites, err := boss.users.ListInvites(ctx, &cmsyv1.ListInvitesRequest{})
	must(t, err)
	_, err = boss.users.RevokeInvite(ctx, &cmsyv1.RevokeInviteRequest{InviteId: invites.GetInvites()[0].GetId()})
	must(t, err)
	_, err = root.tenants.UpdateTenant(ctx,
		&cmsyv1.UpdateTenantRequest{TenantId: bakery.GetId(), Slug: "bakery", Name: "Bread"})
	must(t, err)

	// Pages of the log of the tenant.
	var events []*cmsyv1.AuditEvent
	page := ""
	for {
		res, err := boss.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{PageSize: 4, PageToken: page})
		must(t, err)
		if len(res.GetEvents()) == 0 || len(res.GetEvents()) > 4 {
			t.Fatalf("page of %d events", len(res.GetEvents()))
		}
		events = append(events, res.GetEvents()...)
		if page = res.GetNextPageToken(); page == "" {
			break
		}
	}
	var actions []string
	for _, e := range events {
		actions = append(actions, e.GetAction())
	}
	slices.Reverse(actions)
	want := []string{
		"tenant.created", "invite.created", "invite.accepted", "invite.created", "invite.accepted", "user.login",
		"user.password_changed", "user.password_reset_created", "user.password_reset", "user.disabled",
		"user.enabled", "user.role_changed", "user.rejected", "user.approved", "invite.created", "invite.revoked",
		"tenant.renamed",
	}
	if !slices.Equal(actions, want) {
		t.Errorf("actions = %v", actions)
	}
	// The log of a tenant has names of content, so the deployment admin does not
	// read it.
	_, err = root.on("bakery").audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{})
	wantCode(t, "the deployment admin", err, connect.CodePermissionDenied)
	own, err := root.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{})
	must(t, err)
	if len(own.GetEvents()) == 0 {
		t.Error("the log of the deployment is empty")
	}
	_, err = boss.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{PageToken: "nothing"})
	wantCode(t, "a wrong page token", err, connect.CodeInvalidArgument)

	all := a.strings(t, "SELECT row_to_json(audit_log)::text FROM platform.audit_log")
	audit, err := json.Marshal(all)
	must(t, err)
	log := a.logs.String()
	if !strings.Contains(log, "/rpc/cmsy.v1.AuthService/AcceptInvite") {
		t.Fatal("the log of the server was not captured")
	}
	for i, secret := range secrets {
		if secret == "" {
			t.Fatalf("secret %d is empty", i)
		}
		if strings.Contains(string(audit), secret) {
			t.Errorf("the audit log has the secret %d", i)
		}
		if strings.Contains(log, secret) {
			t.Errorf("the server log has the secret %d", i)
		}
	}
}
