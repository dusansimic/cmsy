package users

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

type userService struct{ *service }

// change is one change of the users of a tenant.
type change struct {
	tx     pgx.Tx
	q      *platformdb.Queries
	call   *auth.Call
	tenant db.Tenant
	// admins are the active admins. Their rows are locked.
	admins []uuid.UUID
}

// manage runs fn in one transaction that holds the lock of the provider and the
// locks of the active admins of the tenant. The locks are in the order of the
// IDs. So two admins who change each other at the same time wait for each other,
// and one of them then sees that it is not an admin.
func (s userService) manage(ctx context.Context, fn func(change) error) error {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return err
	}
	return call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		// The order of the locks is: provider, admins, user, link. An accept of
		// an invite locks the link before the user, but it has this lock first.
		if err := q.LockProvider(ctx, tenant.ID); err != nil {
			return err
		}
		admins, err := q.LockActiveAdmins(ctx, &tenant.ID)
		if err != nil {
			return err
		}
		if !call.Deployment && !slices.Contains(admins, call.User.ID) {
			return connect.NewError(connect.CodePermissionDenied, "you cannot do this")
		}
		return fn(change{tx: tx, q: q, call: call, tenant: tenant, admins: admins})
	})
}

// user locks a user of the tenant.
func (c change) user(ctx context.Context, id uuid.UUID) (platformdb.PlatformUser, error) {
	user, err := c.q.LockUser(ctx, platformdb.LockUserParams{ID: id, TenantID: &c.tenant.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return user, rpcerr.NotFound("user")
	}
	return user, err
}

func (c change) audit(ctx context.Context, action string, details map[string]string) error {
	return db.AddAuditEvent(ctx, c.tx, &c.tenant.ID, action, details)
}

// access is a change of the status or the role of a user.
type access struct {
	// from are the statuses that allow the change. Empty allows all.
	from []string
	// status and role are the new values. Empty keeps the old one.
	status, role string
	action       string
	// signOut ends all sessions and password reset links of the user.
	signOut bool
}

func (s userService) setAccess(ctx context.Context, userID string, a access) (*cmsyv1.User, error) {
	id, err := parseID(userID)
	if err != nil {
		return nil, err
	}
	var user platformdb.PlatformUser
	err = s.manage(ctx, func(c change) error {
		old, err := c.user(ctx, id)
		if err != nil {
			return err
		}
		if len(a.from) > 0 && !slices.Contains(a.from, old.Status) {
			return invalidStatus()
		}
		role, status := a.role, a.status
		if role == "" {
			role = old.Role
		}
		if status == "" {
			status = old.Status
		}

		losesAdmin := slices.Contains(c.admins, old.ID) && (role != auth.RoleAdmin || status != auth.StatusActive)
		if losesAdmin && !c.call.Deployment && len(c.admins) == 1 {
			return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_LAST_ADMIN,
				"the tenant needs an active admin")
		}

		user, err = c.q.SetUserAccess(ctx, platformdb.SetUserAccessParams{
			ID: old.ID, TenantID: &c.tenant.ID, Role: role, Status: status,
		})
		if err != nil {
			return err
		}
		if a.signOut {
			if err := c.signOut(ctx, old.ID); err != nil {
				return err
			}
			err = c.q.DeletePasswordResets(ctx,
				platformdb.DeletePasswordResetsParams{UserID: &old.ID, TenantID: &c.tenant.ID})
			if err != nil {
				return err
			}
		}
		// An unused invite would bring the user back with its role. A rejected
		// request keeps it: an invite wins over a person who only asked.
		if old.Status != auth.StatusPending || user.Status != auth.StatusRejected {
			err = c.q.DeleteInviteByEmail(ctx,
				platformdb.DeleteInviteByEmailParams{TenantID: &c.tenant.ID, Email: &user.Email})
			if err != nil {
				return err
			}
		}
		if losesAdmin {
			// Else a former admin could come back with a link that they made.
			err = c.q.DeleteLinksMadeBy(ctx,
				platformdb.DeleteLinksMadeByParams{CreatedBy: &old.ID, TenantID: &c.tenant.ID})
			if err != nil {
				return err
			}
		}
		details := userDetails(user)
		if old.Role != user.Role {
			details["old_role"] = old.Role
		}
		return c.audit(ctx, a.action, details)
	})
	if err != nil {
		return nil, err
	}
	return userMessage(user), nil
}

func (c change) signOut(ctx context.Context, userID uuid.UUID) error {
	return c.q.DeleteUserSessions(ctx,
		platformdb.DeleteUserSessionsParams{UserID: userID, TenantID: &c.tenant.ID})
}

func (s userService) ListUsers(ctx context.Context, req *cmsyv1.ListUsersRequest) (*cmsyv1.ListUsersResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	var status *string
	if name := auth.StatusName(req.GetStatus()); name != "" {
		status = &name
	}
	var rows []platformdb.PlatformUser
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		rows, err = platformdb.New(tx).ListUsers(ctx, platformdb.ListUsersParams{TenantID: &tenant.ID, Status: status})
		return err
	})
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListUsersResponse{}
	for _, row := range rows {
		res.Users = append(res.Users, userMessage(row))
	}
	return res, nil
}

func (s userService) InviteUser(ctx context.Context, req *cmsyv1.InviteUserRequest) (*cmsyv1.InviteUserResponse, error) {
	email := strings.ToLower(req.GetEmail())
	role := auth.RoleName(req.GetRole())
	name := strings.TrimSpace(req.GetName())
	token, hash := auth.NewToken()
	var invite platformdb.PlatformInvite
	var slug string
	err := s.manage(ctx, func(c change) error {
		slug = c.tenant.Slug
		user, err := c.q.GetUserByEmail(ctx, platformdb.GetUserByEmailParams{TenantID: &c.tenant.ID, Email: email})
		if err == nil && !onlyAskedForAccess(user) {
			return emailTaken()
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		now := time.Now()
		err = c.q.DeleteExpiredInvites(ctx, platformdb.DeleteExpiredInvitesParams{TenantID: &c.tenant.ID, Now: now})
		if err != nil {
			return err
		}
		err = c.q.DeleteInviteByEmail(ctx, platformdb.DeleteInviteByEmailParams{TenantID: &c.tenant.ID, Email: &email})
		if err != nil {
			return err
		}
		invite, err = c.q.InsertInvite(ctx, platformdb.InsertInviteParams{
			Purpose: purposeInvite, TenantID: &c.tenant.ID, Email: &email, Name: name, Role: &role,
			TokenHash: hash, CreatedBy: &c.call.User.ID, CreatedAt: now, ExpiresAt: now.Add(linkLifetime),
		})
		if isUniqueViolation(err) {
			return connect.NewError(connect.CodeAborted, "another invite for this email was made at the same time")
		}
		if err != nil {
			return err
		}
		return c.audit(ctx, "invite.created", map[string]string{"email": email, "role": role})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.InviteUserResponse{
		Invite: inviteMessage(invite),
		Link:   auth.Link(s.publicURL, "/t/"+slug+"/invite", token),
	}, nil
}

// onlyAskedForAccess is true for a user who never got in. Anyone can ask for
// access with the email of another person, so an invite wins. AcceptInvite
// removes this user. The query DeleteUserWithoutLogin has the same rule.
func onlyAskedForAccess(u platformdb.PlatformUser) bool {
	return u.LastLoginAt == nil && (u.Status == auth.StatusPending || u.Status == auth.StatusRejected)
}

func (s userService) ListInvites(ctx context.Context, _ *cmsyv1.ListInvitesRequest) (*cmsyv1.ListInvitesResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	var rows []platformdb.PlatformInvite
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		rows, err = platformdb.New(tx).ListInvites(ctx,
			platformdb.ListInvitesParams{TenantID: &tenant.ID, Now: time.Now()})
		return err
	})
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListInvitesResponse{}
	for _, row := range rows {
		res.Invites = append(res.Invites, inviteMessage(row))
	}
	return res, nil
}

func (s userService) RevokeInvite(ctx context.Context, req *cmsyv1.RevokeInviteRequest) (*cmsyv1.RevokeInviteResponse, error) {
	id, err := parseID(req.GetInviteId())
	if err != nil {
		return nil, err
	}
	err = s.manage(ctx, func(c change) error {
		invite, err := c.q.RevokeInvite(ctx, platformdb.RevokeInviteParams{ID: id, TenantID: &c.tenant.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("invite")
		}
		if err != nil {
			return err
		}
		return c.audit(ctx, "invite.revoked",
			map[string]string{"email": value(invite.Email), "role": value(invite.Role)})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.RevokeInviteResponse{}, nil
}

func (s userService) ApproveUser(ctx context.Context, req *cmsyv1.ApproveUserRequest) (*cmsyv1.ApproveUserResponse, error) {
	role := auth.RoleName(req.GetRole())
	if role == "" {
		role = auth.RoleWriter
	}
	user, err := s.setAccess(ctx, req.GetUserId(), access{
		from:   []string{auth.StatusPending, auth.StatusRejected},
		status: auth.StatusActive, role: role, action: "user.approved",
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ApproveUserResponse{User: user}, nil
}

func (s userService) RejectUser(ctx context.Context, req *cmsyv1.RejectUserRequest) (*cmsyv1.RejectUserResponse, error) {
	user, err := s.setAccess(ctx, req.GetUserId(), access{
		from:   []string{auth.StatusPending, auth.StatusActive},
		status: auth.StatusRejected, action: "user.rejected", signOut: true,
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.RejectUserResponse{User: user}, nil
}

func (s userService) DisableUser(ctx context.Context, req *cmsyv1.DisableUserRequest) (*cmsyv1.DisableUserResponse, error) {
	user, err := s.setAccess(ctx, req.GetUserId(), access{
		from:   []string{auth.StatusActive},
		status: auth.StatusDisabled, action: "user.disabled", signOut: true,
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DisableUserResponse{User: user}, nil
}

func (s userService) EnableUser(ctx context.Context, req *cmsyv1.EnableUserRequest) (*cmsyv1.EnableUserResponse, error) {
	user, err := s.setAccess(ctx, req.GetUserId(), access{
		from:   []string{auth.StatusDisabled},
		status: auth.StatusActive, action: "user.enabled",
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.EnableUserResponse{User: user}, nil
}

func (s userService) ChangeUserRole(ctx context.Context, req *cmsyv1.ChangeUserRoleRequest) (*cmsyv1.ChangeUserRoleResponse, error) {
	user, err := s.setAccess(ctx, req.GetUserId(), access{
		role: auth.RoleName(req.GetRole()), action: "user.role_changed",
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ChangeUserRoleResponse{User: user}, nil
}

func (s userService) CreatePasswordReset(ctx context.Context, req *cmsyv1.CreatePasswordResetRequest) (*cmsyv1.CreatePasswordResetResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	token, hash := auth.NewToken()
	var slug string
	var expires time.Time
	err = s.manage(ctx, func(c change) error {
		slug = c.tenant.Slug
		// Else a stolen admin session could set a new password without the old
		// one. The deployment admin is another account.
		if !c.call.Deployment && id == c.call.User.ID {
			return connect.NewError(connect.CodePermissionDenied, "change your own password in your profile")
		}
		user, err := c.user(ctx, id)
		if err != nil {
			return err
		}
		if user.Status != auth.StatusActive {
			return invalidStatus()
		}
		expires, err = insertPasswordReset(ctx, c.q, &c.tenant.ID, user.ID, &c.call.User.ID, hash)
		if err != nil {
			return err
		}
		return c.audit(ctx, "user.password_reset_created", userDetails(user))
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.CreatePasswordResetResponse{
		Link:      auth.Link(s.publicURL, "/t/"+slug+"/reset", token),
		ExpiresAt: timestamppb.New(expires),
	}, nil
}

func (s userService) ListUserSessions(ctx context.Context, req *cmsyv1.ListUserSessionsRequest) (*cmsyv1.ListUserSessionsResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	var rows []platformdb.PlatformSession
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		_, err := q.GetUser(ctx, platformdb.GetUserParams{ID: id, TenantID: &tenant.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("user")
		}
		if err != nil {
			return err
		}
		rows, err = listSessions(ctx, q, id, &tenant.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ListUserSessionsResponse{Sessions: sessionMessages(rows, call.User.SessionID)}, nil
}

func (s userService) EndUserSession(ctx context.Context, req *cmsyv1.EndUserSessionRequest) (*cmsyv1.EndUserSessionResponse, error) {
	userID, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	sessionID, err := parseID(req.GetSessionId())
	if err != nil {
		return nil, err
	}
	err = s.manage(ctx, func(c change) error {
		return deleteSession(ctx, c.q, userID, &c.tenant.ID, sessionID)
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.EndUserSessionResponse{}, nil
}

func (s userService) EndUserSessions(ctx context.Context, req *cmsyv1.EndUserSessionsRequest) (*cmsyv1.EndUserSessionsResponse, error) {
	id, err := parseID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	err = s.manage(ctx, func(c change) error {
		if _, err := c.user(ctx, id); err != nil {
			return err
		}
		return c.signOut(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.EndUserSessionsResponse{}, nil
}

func inviteMessage(i platformdb.PlatformInvite) *cmsyv1.Invite {
	return &cmsyv1.Invite{
		Id:        i.ID.String(),
		Email:     value(i.Email),
		Name:      i.Name,
		Role:      auth.RoleOf(value(i.Role)),
		CreatedAt: timestamppb.New(i.CreatedAt),
		ExpiresAt: timestamppb.New(i.ExpiresAt),
	}
}
