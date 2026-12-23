package users

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/idp"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// The values of the column "purpose" of platform.login_attempts.
const (
	purposeLogin = "login"
	purposeLink  = "link"
	purposeTest  = "test"
)

const (
	attemptLifetime = 10 * time.Minute
	// startsPerAddress limits the logins of one address that are not complete.
	// It also limits the new users that one address can make.
	startsPerAddress = 30
	// maxPending is the most users of a tenant that the provider login can add
	// to the waiting list.
	maxPending = 200
	maxLogged  = 500
)

// attempt is what differs between the logins at a provider.
type attempt struct {
	purpose string
	// userID is the user of a link.
	userID *uuid.UUID
	testID *uuid.UUID
	// result is the result of a test that failed at once.
	result []byte
}

// secrets are the random values of one attempt.
type secrets struct {
	state, browser, nonce, verifier string
}

// insertAttempt saves a new attempt and removes the old ones.
func (s *service) insertAttempt(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp, a attempt,
) (secrets, error) {
	state, stateHash := auth.NewToken()
	browser, browserHash := auth.NewToken()
	nonce, _ := auth.NewToken()
	v := secrets{state: state, browser: browser, nonce: nonce, verifier: oauth2.GenerateVerifier()}
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		now := time.Now()
		err := q.DeleteExpiredAttempts(ctx, platformdb.DeleteExpiredAttemptsParams{TenantID: tenant.ID, Now: now})
		if err != nil {
			return err
		}
		return q.InsertLoginAttempt(ctx, platformdb.InsertLoginAttemptParams{
			StateHash: stateHash, BrowserHash: browserHash, TenantID: tenant.ID, IdpID: row.ID,
			Purpose: a.purpose, Nonce: v.nonce, PkceVerifier: v.verifier,
			UserID: a.userID, TestID: a.testID, TestResult: a.result,
			CreatedAt: now, ExpiresAt: now.Add(attemptLifetime),
		})
	})
	if err != nil {
		return secrets{}, fmt.Errorf("save the login attempt: %w", err)
	}
	return v, nil
}

// startAttempt saves an attempt, binds it to the browser and returns the
// address of the provider.
func (s *service) startAttempt(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp, provider *idp.Provider, a attempt,
) (string, error) {
	v, err := s.insertAttempt(ctx, call, tenant, row, a)
	if err != nil {
		return "", err
	}
	// The cookie has the key of the tenant also for the deployment admin.
	auth.SetCookie(ctx, s.auth.LoginCookie(call, attemptName(auth.HashToken(v.state)), v.browser, attemptLifetime))
	return provider.AuthURL(idp.Flow{
		ClientID: row.ClientID, RedirectURL: s.callbackURL(tenant), Nonce: v.nonce, Verifier: v.verifier,
	}, v.state), nil
}

// attemptName names the cookie of an attempt.
func attemptName(stateHash []byte) string {
	return hex.EncodeToString(stateHash[:8])
}

// startForUser starts a login or a link of a user.
func (s *service) startForUser(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp, a attempt,
) (string, error) {
	if wait := s.starts.Try(auth.AddressKey(call.IP)); wait > 0 {
		return "", rpcerr.RateLimited(wait)
	}
	provider, err := s.providers.Cached(ctx, row.ID, row.UpdatedAt, row.Issuer)
	if failure, ok := errors.AsType[*idp.Error](err); ok {
		logProviderError(ctx, tenant, failure)
		return "", rpcerr.New(connect.CodeUnavailable, cmsyv1.ErrorReason_ERROR_REASON_PROVIDER_UNAVAILABLE,
			"the login provider does not answer correctly")
	}
	if err != nil {
		return "", err
	}
	return s.startAttempt(ctx, call, tenant, row, provider, a)
}

// enabledProvider reads the provider that the users can use.
func enabledProvider(ctx context.Context, q *platformdb.Queries, tenantID uuid.UUID) (platformdb.PlatformIdp, error) {
	row, err := q.GetProvider(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.Enabled) {
		return row, rpcerr.NotFound("provider")
	}
	return row, err
}

func (s authService) StartProviderLogin(ctx context.Context, _ *cmsyv1.StartProviderLoginRequest) (*cmsyv1.StartProviderLoginResponse, error) {
	call, tenant, err := asTenant(auth.CallFrom(ctx))
	if err != nil {
		return nil, err
	}
	var row platformdb.PlatformIdp
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		row, err = enabledProvider(ctx, platformdb.New(tx), tenant.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	url, err := s.startForUser(ctx, call, tenant, row, attempt{purpose: purposeLogin})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.StartProviderLoginResponse{Url: url}, nil
}

func (s profileService) StartProviderLink(ctx context.Context, req *cmsyv1.StartProviderLinkRequest) (*cmsyv1.StartProviderLinkResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	// A change or reset of the password after this check ends the other
	// sessions, and the callback needs the session.
	if _, err := s.checkCurrentPassword(ctx, call, req.GetCurrentPassword()); err != nil {
		return nil, err
	}
	var row platformdb.PlatformIdp
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		var err error
		if row, err = enabledProvider(ctx, q, tenant.ID); err != nil {
			return err
		}
		linked, err := q.HasIdentity(ctx, platformdb.HasIdentityParams{UserID: call.User.ID, TenantID: tenant.ID})
		if err == nil && linked {
			return connect.NewError(connect.CodeFailedPrecondition, "the account is connected already")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	url, err := s.startForUser(ctx, call, tenant, row, attempt{purpose: purposeLink, userID: &call.User.ID})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.StartProviderLinkResponse{Url: url}, nil
}

func (s profileService) UnlinkProvider(ctx context.Context, _ *cmsyv1.UnlinkProviderRequest) (*cmsyv1.UnlinkProviderResponse, error) {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return nil, err
	}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		// A login at the provider that runs now must not use the old identity.
		if err := q.LockProvider(ctx, tenant.ID); err != nil {
			return err
		}
		user, err := q.LockUser(ctx, platformdb.LockUserParams{ID: call.User.ID, TenantID: &tenant.ID})
		if err != nil {
			return err
		}
		// Else the user could not log in again.
		if user.PasswordHash == nil {
			return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_NO_PASSWORD,
				"this account has no password")
		}
		n, err := q.DeleteIdentity(ctx, platformdb.DeleteIdentityParams{UserID: user.ID, TenantID: tenant.ID})
		if err != nil {
			return err
		}
		if n == 0 {
			return rpcerr.NotFound("provider connection")
		}
		// A login with the removed account can still have a session.
		err = q.DeleteUserSessions(ctx, platformdb.DeleteUserSessionsParams{
			UserID: user.ID, TenantID: &tenant.ID, Keep: call.User.SessionID,
		})
		if err != nil {
			return err
		}
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "user.provider_unlinked", userDetails(user))
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.UnlinkProviderResponse{}, nil
}

// testResult is the stored result of a test without claims.
func testResult(problems ...cmsyv1.ProviderProblem) ([]byte, error) {
	res := &cmsyv1.GetProviderTestResponse{State: cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_PASSED, Problems: problems}
	if len(problems) > 0 {
		res.State = cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_FAILED
	}
	return protojson.Marshal(res)
}

func logProviderError(ctx context.Context, tenant db.Tenant, err error) {
	slog.WarnContext(ctx, "the login provider failed", "tenant", tenant.Slug, "error", shortText(err.Error(), maxLogged))
}

// shortText makes text of a provider safe to keep: valid, without NUL and not
// longer than limit characters.
func shortText(s string, limit int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}
