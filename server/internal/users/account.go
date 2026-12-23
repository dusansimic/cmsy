package users

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

type setupService struct{ *service }

type authService struct{ *service }

// The methods of a login, as the audit log names them.
const (
	methodPassword = "password"
	methodProvider = "provider"
)

func (s setupService) GetSetupState(ctx context.Context, _ *cmsyv1.GetSetupStateRequest) (*cmsyv1.GetSetupStateResponse, error) {
	var required bool
	err := s.db.InDeployment(ctx, func(tx pgx.Tx) error {
		var err error
		required, err = setupRequired(ctx, platformdb.New(tx))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.GetSetupStateResponse{SetupRequired: required}, nil
}

func (s setupService) CompleteSetup(ctx context.Context, req *cmsyv1.CompleteSetupRequest) (*cmsyv1.CompleteSetupResponse, error) {
	call := asDeployment(auth.CallFrom(ctx))
	email := strings.ToLower(req.GetEmail())
	name, err := cleanName(req.GetName())
	if err != nil {
		return nil, err
	}
	setupDone := rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_SETUP_DONE,
		"the setup is already done")
	link, err := s.findLink(ctx, call, purposeSetup, req.GetToken(), func(q *platformdb.Queries) error {
		required, err := setupRequired(ctx, q)
		if err == nil && !required {
			return setupDone
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(ctx, req.GetPassword())
	if err != nil {
		return nil, err
	}

	var user platformdb.PlatformUser
	var token string
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		// The user first: a unique index makes a second setup wait here, before
		// it holds a lock on a link.
		inserted, err := q.InsertUser(ctx, platformdb.InsertUserParams{
			Email: email, Name: name, Role: auth.RoleDeploymentAdmin, Status: auth.StatusActive,
		})
		if isUniqueViolation(err) {
			return setupDone
		}
		if err != nil {
			return err
		}
		if err := useLink(ctx, q, call, purposeSetup, link.TokenHash); err != nil {
			return err
		}
		if err := q.DeleteSetupLinks(ctx); err != nil {
			return err
		}
		user, token, err = s.signIn(ctx, tx, call, inserted.ID, &hash, "setup.completed", "")
		return err
	})
	if err != nil {
		return nil, err
	}
	s.auth.SetSessionCookie(ctx, call, token)
	return &cmsyv1.CompleteSetupResponse{User: userMessage(user)}, nil
}

func (s authService) GetLoginPage(ctx context.Context, _ *cmsyv1.GetLoginPageRequest) (*cmsyv1.GetLoginPageResponse, error) {
	call, tenant, err := asTenant(auth.CallFrom(ctx))
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.GetLoginPageResponse{TenantName: tenant.Name, TenantSlug: tenant.Slug, PasswordLogin: true}
	if !tenant.Online {
		return res, nil
	}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		row, err := platformdb.New(tx).GetProvider(ctx, tenant.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err == nil && row.Enabled {
			res.ProviderLabel = buttonLabel(row)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s authService) Login(ctx context.Context, req *cmsyv1.LoginRequest) (*cmsyv1.LoginResponse, error) {
	call := auth.CallFrom(ctx)
	if err := call.Scope(); err != nil {
		return nil, err
	}
	email := strings.ToLower(req.GetEmail())
	keys := auth.LoginKeys(accountKey(call.SessionTenant(), email), call.IP)
	if wait := s.logins.Try(keys...); wait > 0 {
		return nil, rpcerr.RateLimited(wait)
	}

	// An unknown user and a wrong password give the same error after the same
	// time.
	var found platformdb.PlatformUser
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		var err error
		if tenantID := call.SessionTenant(); tenantID != nil {
			found, err = q.GetUserByEmail(ctx, platformdb.GetUserByEmailParams{TenantID: tenantID, Email: email})
		} else {
			found, err = q.GetDeploymentAdminByEmail(ctx, email)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	ok, rehash, err := auth.CheckPassword(ctx, value(found.PasswordHash), req.GetPassword())
	if err != nil {
		// Nothing was checked, so this is no failed login.
		s.logins.Cancel(keys...)
		return nil, err
	}
	if !ok {
		return nil, rpcerr.New(connect.CodeUnauthenticated, cmsyv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS,
			"the email or the password is wrong")
	}
	s.logins.Succeeded(keys...)
	if wait := s.signIns.Try(signInKey(found.ID, call.IP)); wait > 0 {
		return nil, rpcerr.RateLimited(wait)
	}

	hash := found.PasswordHash
	if rehash {
		newHash, err := auth.HashPassword(ctx, req.GetPassword())
		if err != nil {
			return nil, err
		}
		hash = &newHash
	}

	var user platformdb.PlatformUser
	var token string
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		locked, err := platformdb.New(tx).LockUser(ctx,
			platformdb.LockUserParams{ID: found.ID, TenantID: call.SessionTenant()})
		if err != nil {
			return err
		}
		// A reset can happen between the check of the password and here.
		if value(locked.PasswordHash) != value(found.PasswordHash) {
			return passwordChanged()
		}
		if err := statusError(locked.Status); err != nil {
			return err
		}
		user, token, err = s.signIn(ctx, tx, call, locked.ID, hash, "user.login", methodPassword)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.auth.SetSessionCookie(ctx, call, token)
	return &cmsyv1.LoginResponse{User: userMessage(user)}, nil
}

func (s authService) Logout(ctx context.Context, _ *cmsyv1.LogoutRequest) (*cmsyv1.LogoutResponse, error) {
	call := auth.CallFrom(ctx)
	if err := call.Scope(); err != nil {
		return nil, err
	}
	if err := s.auth.EndCurrentSession(ctx, call); err != nil {
		return nil, err
	}
	return &cmsyv1.LogoutResponse{}, nil
}

func (s authService) GetInvite(ctx context.Context, req *cmsyv1.GetInviteRequest) (*cmsyv1.GetInviteResponse, error) {
	call, tenant, err := asTenant(auth.CallFrom(ctx))
	if err != nil {
		return nil, err
	}
	invite, err := s.findLink(ctx, call, purposeInvite, req.GetToken(), nil)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.GetInviteResponse{
		Email:      value(invite.Email),
		Name:       invite.Name,
		TenantName: tenant.Name,
		Role:       auth.RoleOf(value(invite.Role)),
	}, nil
}

func (s authService) AcceptInvite(ctx context.Context, req *cmsyv1.AcceptInviteRequest) (*cmsyv1.AcceptInviteResponse, error) {
	call, tenant, err := asTenant(auth.CallFrom(ctx))
	if err != nil {
		return nil, err
	}
	name, err := cleanName(req.GetName())
	if err != nil {
		return nil, err
	}
	invite, err := s.findLink(ctx, call, purposeInvite, req.GetToken(), nil)
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(ctx, req.GetPassword())
	if err != nil {
		return nil, err
	}

	var user platformdb.PlatformUser
	var token string
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		// A login at the provider must not add a waiting user between the delete
		// and the insert below.
		if err := q.LockProvider(ctx, tenant.ID); err != nil {
			return err
		}
		if err := useLink(ctx, q, call, purposeInvite, invite.TokenHash); err != nil {
			return err
		}
		// The invite wins over a person who only asked for access. An approval at
		// the same time wins only if it is first: then the insert fails.
		removed, err := q.DeleteUserWithoutLogin(ctx,
			platformdb.DeleteUserWithoutLoginParams{TenantID: &tenant.ID, Email: value(invite.Email)})
		found := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		inserted, err := q.InsertUser(ctx, platformdb.InsertUserParams{
			TenantID: &tenant.ID, Email: value(invite.Email), Name: name,
			Role: value(invite.Role), Status: auth.StatusActive,
		})
		if isUniqueViolation(err) {
			return emailTaken()
		}
		if err != nil {
			return err
		}
		user, token, err = s.signIn(ctx, tx, call, inserted.ID, &hash, "invite.accepted", "")
		if err != nil || !found {
			return err
		}
		ctx := db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, user.Email))
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "user.access_request_removed", userDetails(removed))
	})
	if err != nil {
		return nil, err
	}
	s.auth.SetSessionCookie(ctx, call, token)
	return &cmsyv1.AcceptInviteResponse{User: userMessage(user)}, nil
}

func (s authService) ResetPassword(ctx context.Context, req *cmsyv1.ResetPasswordRequest) (*cmsyv1.ResetPasswordResponse, error) {
	call := auth.CallFrom(ctx)
	if err := call.Scope(); err != nil {
		return nil, err
	}
	link, err := s.findLink(ctx, call, purposePasswordReset, req.GetToken(), nil)
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(ctx, req.GetPassword())
	if err != nil {
		return nil, err
	}

	var user platformdb.PlatformUser
	var token string
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		tenantID := call.SessionTenant()
		// A login at the provider that runs now must not use the identity that
		// this reset removes. The deployment admin has no provider.
		if tenantID != nil {
			if err := q.LockProvider(ctx, *tenantID); err != nil {
				return err
			}
		}
		// The user first, then the link: the same order as CreatePasswordReset.
		locked, err := q.LockUser(ctx, platformdb.LockUserParams{ID: *link.UserID, TenantID: tenantID})
		if err != nil {
			return err
		}
		if err := statusError(locked.Status); err != nil {
			return err
		}
		if err := useLink(ctx, q, call, purposePasswordReset, link.TokenHash); err != nil {
			return err
		}
		err = q.DeletePasswordResets(ctx, platformdb.DeletePasswordResetsParams{UserID: &locked.ID, TenantID: tenantID})
		if err != nil {
			return err
		}
		err = q.DeleteUserSessions(ctx, platformdb.DeleteUserSessionsParams{UserID: locked.ID, TenantID: tenantID})
		if err != nil {
			return err
		}
		// The account can be stolen, so the reset ends each way in. A user without
		// a password can only log in with the provider and keeps it.
		var unlinked int64
		if tenantID != nil && locked.PasswordHash != nil {
			unlinked, err = q.DeleteIdentity(ctx,
				platformdb.DeleteIdentityParams{UserID: locked.ID, TenantID: *tenantID})
			if err != nil {
				return err
			}
		}
		user, token, err = s.signIn(ctx, tx, call, locked.ID, &hash, "user.password_reset", "")
		if err != nil || unlinked == 0 {
			return err
		}
		ctx := db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, user.Email))
		return db.AddAuditEvent(ctx, tx, tenantID, "user.provider_unlinked", userDetails(user))
	})
	if err != nil {
		return nil, err
	}
	s.auth.SetSessionCookie(ctx, call, token)
	return &cmsyv1.ResetPasswordResponse{User: userMessage(user)}, nil
}

// signIn sets the password hash and the login time, makes a session and writes
// the event. The method of a login is in the event. The transaction must hold
// the lock of the user row.
func (s *service) signIn(
	ctx context.Context, tx pgx.Tx, call *auth.Call, id uuid.UUID, passwordHash *string, action, method string,
) (platformdb.PlatformUser, string, error) {
	now := time.Now()
	tenantID := call.SessionTenant()
	user, err := platformdb.New(tx).SetUserLogin(ctx, platformdb.SetUserLoginParams{
		ID: id, TenantID: tenantID, Now: &now, PasswordHash: passwordHash,
	})
	if err != nil {
		return user, "", err
	}
	token, err := s.auth.StartSession(ctx, tx, call, id)
	if err != nil {
		return user, "", err
	}
	ctx = db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, user.Email))
	details := userDetails(user)
	if method != "" {
		details["method"] = method
	}
	return user, token, db.AddAuditEvent(ctx, tx, tenantID, action, details)
}

// findLink reads an unused one-time link of the scope of the call, and counts
// wrong links of the address. check can be nil. It runs before the read.
func (s *service) findLink(
	ctx context.Context, call *auth.Call, purpose, token string, check func(*platformdb.Queries) error,
) (platformdb.PlatformInvite, error) {
	var link platformdb.PlatformInvite
	address := auth.AddressKey(call.IP)
	if wait := s.links.Try(address); wait > 0 {
		return link, rpcerr.RateLimited(wait)
	}
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		if check != nil {
			if err := check(q); err != nil {
				return err
			}
		}
		var err error
		link, err = q.GetInvite(ctx, platformdb.GetInviteParams{
			TokenHash: auth.HashToken(token), Purpose: purpose, TenantID: call.SessionTenant(), Now: time.Now(),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return invalidLink()
		}
		return err
	})
	if err == nil {
		s.links.Succeeded(address)
	}
	return link, err
}

// useLink deletes the link. It fails if another request used it first.
func useLink(ctx context.Context, q *platformdb.Queries, call *auth.Call, purpose string, hash []byte) error {
	_, err := q.UseInvite(ctx, platformdb.UseInviteParams{
		TokenHash: hash, Purpose: purpose, TenantID: call.SessionTenant(), Now: time.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidLink()
	}
	return err
}

func setupRequired(ctx context.Context, q *platformdb.Queries) (bool, error) {
	_, err := q.GetDeploymentAdmin(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return false, err
}

// asDeployment makes a call for the account of the deployment admin.
func asDeployment(call *auth.Call) *auth.Call {
	c := *call
	c.Deployment = true
	return &c
}

// asTenant makes a call for an account of the tenant of the call.
func asTenant(call *auth.Call) (*auth.Call, db.Tenant, error) {
	tenant, err := call.TargetTenant()
	c := *call
	c.Deployment = false
	return &c, tenant, err
}

// signInKey names a user and an address in the limiter of successful logins.
// It has the ID, because the provider can change the email.
func signInKey(userID uuid.UUID, ip netip.Addr) string {
	return userID.String() + " " + auth.AddressKey(ip)
}

// accountKey names an account in the rate limiter.
func accountKey(tenantID *uuid.UUID, email string) string {
	if tenantID == nil {
		return "/" + email
	}
	return tenantID.String() + "/" + email
}

func passwordChanged() error {
	return connect.NewError(connect.CodeAborted, "the password changed at the same time, try again")
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func userDetails(u platformdb.PlatformUser) map[string]string {
	return map[string]string{"user_id": u.ID.String(), "email": u.Email, "role": u.Role}
}
