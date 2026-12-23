// Package users has the accounts: setup, login, invites, the own profile and
// the management of the users of a tenant.
package users

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/idp"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/secret"
)

// The values of the column "purpose" of platform.invites.
const (
	purposeSetup         = "setup"
	purposeInvite        = "invite"
	purposePasswordReset = "password_reset"
)

const (
	linkLifetime  = 7 * 24 * time.Hour
	resetLifetime = 24 * time.Hour
	// failedLinks is the limit of wrong one-time links of one address.
	failedLinks = 20
	// signInsPerUser limits the successful logins of a user from one address.
	// Each one makes a session and an event in the audit log.
	signInsPerUser = 60
)

type service struct {
	db        *db.DB
	auth      *auth.Auth
	publicURL *url.URL
	// logins limits wrong passwords, links wrong one-time links.
	logins *auth.Limiter
	links  *auth.Limiter
	// starts limits the logins at a provider, signIns the successful logins.
	starts  *auth.Limiter
	signIns *auth.Limiter
	// secrets encrypts the client secrets.
	secrets   *secret.Box
	providers *idp.Client
	// maxUpload is only for the answer of GetMe.
	maxUpload int64
}

// SecretPurpose names the key of the client secrets of the providers.
const SecretPurpose = "provider client secret"

// CallbackRoute is the route of the handler that Register returns.
const CallbackRoute = "GET /auth/callback/{tenant_key}"

// Register adds the services of this package to the server. It returns the
// handler of the return from a login provider.
func Register(
	rpc *connect.Server, database *db.DB, authz *auth.Auth, publicURL *url.URL, secrets *secret.Box,
	maxUpload int64,
) http.Handler {
	s := &service{
		db:        database,
		auth:      authz,
		publicURL: publicURL,
		logins:    auth.NewLoginLimiter(),
		links:     auth.NewLimiter(failedLinks),
		starts:    auth.NewLimiter(startsPerAddress),
		signIns:   auth.NewLimiter(signInsPerUser),
		secrets:   secrets,
		providers: idp.NewClient(),
		maxUpload: maxUpload,
	}
	cmsyv1connect.RegisterSetupServiceHandler(rpc, setupService{service: s})
	cmsyv1connect.RegisterAuthServiceHandler(rpc, authService{service: s})
	cmsyv1connect.RegisterProfileServiceHandler(rpc, profileService{service: s})
	cmsyv1connect.RegisterUserServiceHandler(rpc, userService{service: s})
	cmsyv1connect.RegisterProviderServiceHandler(rpc, providerService{service: s})
	return http.HandlerFunc(s.callback)
}

func userMessage(u platformdb.PlatformUser) *cmsyv1.User {
	return &cmsyv1.User{
		Id:          u.ID.String(),
		Email:       u.Email,
		Name:        u.Name,
		Role:        auth.RoleOf(u.Role),
		Status:      auth.StatusOf(u.Status),
		HasPassword: u.PasswordHash != nil,
		CreatedAt:   timestamppb.New(u.CreatedAt),
		LastLoginAt: optionalTime(u.LastLoginAt),

		EmailUnverified: u.EmailUnverified,
	}
}

func sessionMessages(rows []platformdb.PlatformSession, current uuid.UUID) []*cmsyv1.Session {
	sessions := make([]*cmsyv1.Session, len(rows))
	for i, row := range rows {
		sessions[i] = &cmsyv1.Session{
			Id:         row.ID.String(),
			CreatedAt:  timestamppb.New(row.CreatedAt),
			LastUsedAt: timestamppb.New(row.LastUsedAt),
			ExpiresAt:  timestamppb.New(row.ExpiresAt),
			UserAgent:  row.UserAgent,
			Ip:         row.Ip,
			Current:    row.ID == current,
		}
	}
	return sessions
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// cleanName removes the space around a name and refuses an empty name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", rpcerr.Invalid("the name is empty")
	}
	return name, nil
}

// parseID reads an ID that protovalidate checked.
func parseID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.UUID{}, rpcerr.Invalid("the ID is wrong")
	}
	return parsed, nil
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505"
}

func invalidLink() error {
	return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_INVITE_INVALID,
		"the link is wrong, used or too old")
}

func emailTaken() error {
	return rpcerr.New(connect.CodeAlreadyExists, cmsyv1.ErrorReason_ERROR_REASON_EMAIL_TAKEN,
		"a user with this email exists already")
}

func invalidStatus() error {
	return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_INVALID_STATUS,
		"the status of the user does not allow this")
}

// statusError refuses a user who is not active. Only call it after the person
// proved to be the user, because it tells the status.
func statusError(status string) error {
	switch status {
	case auth.StatusActive:
		return nil
	case auth.StatusPending:
		return rpcerr.New(connect.CodePermissionDenied, cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_PENDING,
			"the account waits for approval")
	case auth.StatusRejected:
		return rpcerr.New(connect.CodePermissionDenied, cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_REJECTED,
			"the account is rejected")
	default:
		return rpcerr.New(connect.CodePermissionDenied, cmsyv1.ErrorReason_ERROR_REASON_ACCOUNT_DISABLED,
			"the account is disabled")
	}
}
