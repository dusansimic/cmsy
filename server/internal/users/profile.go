package users

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

type profileService struct{ *service }

func (s profileService) GetMe(ctx context.Context, _ *cmsyv1.GetMeRequest) (*cmsyv1.GetMeResponse, error) {
	call := auth.CallFrom(ctx)
	var user platformdb.PlatformUser
	var linked bool
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		var err error
		user, err = q.GetUser(ctx, platformdb.GetUserParams{ID: call.User.ID, TenantID: call.SessionTenant()})
		if err != nil || call.Deployment {
			return err
		}
		linked, err = q.HasIdentity(ctx, platformdb.HasIdentityParams{UserID: user.ID, TenantID: call.Tenant.ID})
		return err
	})
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.GetMeResponse{User: userMessage(user), ProviderLinked: linked, MaxUploadBytes: s.maxUpload}
	if !call.Deployment {
		res.Tenant = &cmsyv1.TenantInfo{Slug: call.Tenant.Slug, Name: call.Tenant.Name}
	}
	return res, nil
}

func (s profileService) UpdateName(ctx context.Context, req *cmsyv1.UpdateNameRequest) (*cmsyv1.UpdateNameResponse, error) {
	call := auth.CallFrom(ctx)
	name, err := cleanName(req.GetName())
	if err != nil {
		return nil, err
	}
	var user platformdb.PlatformUser
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		user, err = platformdb.New(tx).SetUserName(ctx,
			platformdb.SetUserNameParams{ID: call.User.ID, TenantID: call.SessionTenant(), Name: name})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.UpdateNameResponse{User: userMessage(user)}, nil
}

func (s profileService) ChangePassword(ctx context.Context, req *cmsyv1.ChangePasswordRequest) (*cmsyv1.ChangePasswordResponse, error) {
	call := auth.CallFrom(ctx)
	tenantID := call.SessionTenant()
	user, err := s.checkCurrentPassword(ctx, call, req.GetCurrentPassword())
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(ctx, req.GetNewPassword())
	if err != nil {
		return nil, err
	}

	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		// A login at the provider that runs now must not use the identity that
		// this change removes. The deployment admin has no provider.
		if tenantID != nil {
			if err := q.LockProvider(ctx, *tenantID); err != nil {
				return err
			}
		}
		locked, err := q.LockUser(ctx, platformdb.LockUserParams{ID: user.ID, TenantID: tenantID})
		if err != nil {
			return err
		}
		if value(locked.PasswordHash) != *user.PasswordHash {
			return passwordChanged()
		}
		if err := statusError(locked.Status); err != nil {
			return err
		}
		err = q.SetUserPassword(ctx, platformdb.SetUserPasswordParams{ID: user.ID, TenantID: tenantID, PasswordHash: &hash})
		if err != nil {
			return err
		}
		err = q.DeleteUserSessions(ctx, platformdb.DeleteUserSessionsParams{
			UserID: user.ID, TenantID: tenantID, Keep: call.User.SessionID,
		})
		if err != nil {
			return err
		}
		err = q.DeletePasswordResets(ctx, platformdb.DeletePasswordResetsParams{UserID: &user.ID, TenantID: tenantID})
		if err != nil {
			return err
		}
		// A thief with the old password can have connected an account.
		var unlinked int64
		if tenantID != nil {
			unlinked, err = q.DeleteIdentity(ctx,
				platformdb.DeleteIdentityParams{UserID: user.ID, TenantID: *tenantID})
			if err != nil {
				return err
			}
		}
		err = db.AddAuditEvent(ctx, tx, tenantID, "user.password_changed", userDetails(locked))
		if err != nil || unlinked == 0 {
			return err
		}
		return db.AddAuditEvent(ctx, tx, tenantID, "user.provider_unlinked", userDetails(locked))
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ChangePasswordResponse{}, nil
}

// checkCurrentPassword checks the password of the signed-in user, for a change
// that a stolen session alone must not make. It returns the user.
func (s *service) checkCurrentPassword(
	ctx context.Context, call *auth.Call, password string,
) (platformdb.PlatformUser, error) {
	var user platformdb.PlatformUser
	tenantID := call.SessionTenant()
	// A stolen session must not allow many guesses of the password.
	keys := auth.LoginKeys(accountKey(tenantID, call.User.Email), call.IP)
	if wait := s.logins.Try(keys...); wait > 0 {
		return user, rpcerr.RateLimited(wait)
	}
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		user, err = platformdb.New(tx).GetUser(ctx, platformdb.GetUserParams{ID: call.User.ID, TenantID: tenantID})
		return err
	})
	if err != nil {
		return user, err
	}
	if user.PasswordHash == nil {
		s.logins.Cancel(keys...)
		return user, rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_NO_PASSWORD,
			"this account has no password")
	}
	ok, _, err := auth.CheckPassword(ctx, *user.PasswordHash, password)
	if err != nil {
		// Nothing was checked, so this is no wrong password.
		s.logins.Cancel(keys...)
		return user, err
	}
	if !ok {
		// Not "unauthenticated": the session is still good.
		return user, rpcerr.New(connect.CodeInvalidArgument, cmsyv1.ErrorReason_ERROR_REASON_WRONG_PASSWORD,
			"the current password is wrong")
	}
	s.logins.Succeeded(keys...)
	return user, nil
}

func (s profileService) ListMySessions(ctx context.Context, _ *cmsyv1.ListMySessionsRequest) (*cmsyv1.ListMySessionsResponse, error) {
	call := auth.CallFrom(ctx)
	var rows []platformdb.PlatformSession
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		rows, err = listSessions(ctx, platformdb.New(tx), call.User.ID, call.SessionTenant())
		return err
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ListMySessionsResponse{Sessions: sessionMessages(rows, call.User.SessionID)}, nil
}

func (s profileService) EndMySession(ctx context.Context, req *cmsyv1.EndMySessionRequest) (*cmsyv1.EndMySessionResponse, error) {
	call := auth.CallFrom(ctx)
	id, err := parseID(req.GetSessionId())
	if err != nil {
		return nil, err
	}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		return deleteSession(ctx, platformdb.New(tx), call.User.ID, call.SessionTenant(), id)
	})
	if err != nil {
		return nil, err
	}
	if id == call.User.SessionID {
		s.auth.ClearSessionCookie(ctx, call)
	}
	return &cmsyv1.EndMySessionResponse{}, nil
}

func (s profileService) EndMyOtherSessions(ctx context.Context, _ *cmsyv1.EndMyOtherSessionsRequest) (*cmsyv1.EndMyOtherSessionsResponse, error) {
	call := auth.CallFrom(ctx)
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		return platformdb.New(tx).DeleteUserSessions(ctx, platformdb.DeleteUserSessionsParams{
			UserID: call.User.ID, TenantID: call.SessionTenant(), Keep: call.User.SessionID,
		})
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.EndMyOtherSessionsResponse{}, nil
}
