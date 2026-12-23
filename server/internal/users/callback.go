package users

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/idp"
)

// codeError is a failure with a code for the web app. auth.proto lists them.
type codeError string

func (e codeError) Error() string { return string(e) }

const (
	codeAttemptExpired codeError = "attempt_expired"
	codeProvider       codeError = "provider_error"
	codeEmailExists    codeError = "email_exists"
	codeTooManyPending codeError = "too_many_pending"
	codeIdentityInUse  codeError = "identity_in_use"
	codeAlreadyLinked  codeError = "already_linked"
	codeTooManyLogins  codeError = "too_many_logins"
	codeServer         codeError = "server_error"
)

const (
	maxClaims     = 30
	maxClaimValue = 500
	maxName       = 200
)

// errorCode is the code of an error. An error without a code is logged.
func errorCode(ctx context.Context, tenant db.Tenant, err error) codeError {
	if code, ok := errors.AsType[codeError](err); ok {
		return code
	}
	switch {
	case errors.Is(err, idp.ErrEmailMissing):
		return "email_missing"
	case errors.Is(err, idp.ErrEmailNotVerified):
		return "email_not_verified"
	case errors.Is(err, idp.ErrDomain):
		return "domain_not_allowed"
	}
	if failure, ok := errors.AsType[*idp.Error](err); ok {
		logProviderError(ctx, tenant, failure)
		return codeProvider
	}
	slog.ErrorContext(ctx, "login with the provider failed", "tenant", tenant.Slug, "error", err)
	return codeServer
}

// statusCode refuses a user who is disabled or rejected.
func statusCode(status string) error {
	switch status {
	case auth.StatusRejected:
		return codeError("account_rejected")
	case auth.StatusDisabled:
		return codeError("account_disabled")
	default:
		return nil
	}
}

// callbackURL is where the provider of the tenant returns to. It has the key
// of the tenant, so a new slug does not break the settings of the provider.
func (s *service) callbackURL(tenant db.Tenant) string {
	return s.publicURL.Scheme + "://" + s.publicURL.Host + "/auth/callback/" + tenant.Key
}

// callback is the return from the provider. It always redirects to a page of
// the web app, so it takes no address from the request.
func (s *service) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tenant, err := s.db.TenantByKey(ctx, r.PathValue("tenant_key"))
	if errors.Is(err, db.ErrTenantNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "login with the provider failed", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	call := s.auth.HTTPCall(r, tenant)
	// The slug is checked: it has only a-z, 0-9 and hyphens.
	http.Redirect(w, r, s.finish(ctx, w, r, call, tenant), http.StatusSeeOther) //nolint:gosec // A local path.
}

// finish completes the attempt of the state and returns the path of the next
// page.
func (s *service) finish(
	ctx context.Context, w http.ResponseWriter, r *http.Request, call *auth.Call, tenant db.Tenant,
) string {
	home := "/t/" + tenant.Slug
	loginError := func(code codeError) string { return home + "/login?error=" + string(code) }

	query := r.URL.Query()
	stateHash := auth.HashToken(query.Get("state"))
	name := attemptName(stateHash)
	browser := s.auth.LoginCookieValue(call, name)
	if query.Get("state") == "" || browser == "" {
		return loginError(codeAttemptExpired)
	}
	http.SetCookie(w, s.auth.LoginCookie(call, name, "", -time.Second))

	a, row, err := s.takeAttempt(ctx, call, tenant, stateHash, auth.HashToken(browser))
	if err != nil {
		return loginError(errorCode(ctx, tenant, err))
	}
	claims, err := s.exchange(ctx, tenant, row, a, query.Get("code"), query.Get("error"), query.Get("error_description"))

	switch a.Purpose {
	case purposeTest:
		if err := s.finishTest(ctx, call, tenant, row, a, claims, err); err != nil {
			return loginError(errorCode(ctx, tenant, err))
		}
		return testPath(*a.TestID)
	case purposeLink:
		if err == nil {
			err = s.finishLink(ctx, call, tenant, row, *a.UserID, claims)
		}
		if err != nil {
			return home + "/profile?error=" + string(errorCode(ctx, tenant, err))
		}
		s.starts.Succeeded(auth.AddressKey(call.IP))
		return home + "/profile?linked=1"
	default:
		var token string
		if err == nil {
			token, err = s.finishLogin(ctx, call, tenant, row, claims)
		}
		if err != nil {
			return loginError(errorCode(ctx, tenant, err))
		}
		// No session: the user waits for approval.
		if token == "" {
			return home + "/waiting"
		}
		http.SetCookie(w, s.auth.SessionCookie(call, token))
		s.starts.Succeeded(auth.AddressKey(call.IP))
		return home
	}
}

// takeAttempt uses up the attempt. It works one time, and only in the browser
// that started it.
func (s *service) takeAttempt(
	ctx context.Context, call *auth.Call, tenant db.Tenant, stateHash, browserHash []byte,
) (a platformdb.PlatformLoginAttempt, row platformdb.PlatformIdp, err error) {
	waiting, err := protojson.Marshal(&cmsyv1.GetProviderTestResponse{
		State: cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_WAITING,
	})
	if err != nil {
		return a, row, err
	}
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		now := time.Now()
		var err error
		a, err = q.TakeLoginAttempt(ctx, platformdb.TakeLoginAttemptParams{
			StateHash: stateHash, BrowserHash: browserHash, TenantID: tenant.ID, Now: now,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			a, err = q.TakeTestAttempt(ctx, platformdb.TakeTestAttemptParams{
				TestResult: waiting, StateHash: stateHash, BrowserHash: browserHash, TenantID: tenant.ID, Now: now,
			})
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return codeAttemptExpired
		}
		if err != nil {
			return err
		}
		// The attempt goes away with its provider, so there is one.
		row, err = q.GetProvider(ctx, tenant.ID)
		return err
	})
	return a, row, err
}

// exchange asks the provider who the person is.
func (s *service) exchange(
	ctx context.Context, tenant db.Tenant, row platformdb.PlatformIdp, a platformdb.PlatformLoginAttempt,
	code, failure, description string,
) (idp.Claims, error) {
	var none idp.Claims
	// A test works also for a provider that the users cannot use yet.
	if a.Purpose != purposeTest && !row.Enabled {
		return none, codeProvider
	}
	if failure != "" || code == "" {
		return none, idp.Refused(shortText(failure, maxLogged), shortText(description, maxLogged))
	}
	provider, err := s.providers.Cached(ctx, row.ID, row.UpdatedAt, row.Issuer)
	if err != nil {
		return none, err
	}
	secret, err := s.secrets.Open(tenant.ID, row.ClientSecret)
	if err != nil {
		return none, err
	}
	return provider.Exchange(ctx, idp.Flow{
		ClientID: row.ClientID, ClientSecret: string(secret), RedirectURL: s.callbackURL(tenant),
		Nonce: a.Nonce, Verifier: a.PkceVerifier,
	}, code)
}

// lockProvider stops changes of the provider until the transaction ends. It
// fails if the settings changed after the login used them: an identity of an
// old issuer must not be used or saved.
func lockProvider(ctx context.Context, q *platformdb.Queries, row platformdb.PlatformIdp) error {
	if err := q.LockProvider(ctx, row.TenantID); err != nil {
		return err
	}
	current, err := q.GetProvider(ctx, row.TenantID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !current.UpdatedAt.Equal(row.UpdatedAt)) {
		return codeAttemptExpired
	}
	return err
}

func domainRule(row platformdb.PlatformIdp) idp.DomainRule {
	return idp.DomainRule{Issuer: row.Issuer, Allowed: row.AllowedDomains, TrustEmails: row.TrustEmails}
}

// finishLogin logs in the user of the identity, or adds a new user to the
// waiting list. The token is empty if the user waits for approval.
//
// A user is found only by the identity (provider, sub), never by the email.
func (s *service) finishLogin(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp, claims idp.Claims,
) (token string, err error) {
	err = call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		if err := lockProvider(ctx, q, row); err != nil {
			return err
		}
		identity, err := q.GetIdentity(ctx, platformdb.GetIdentityParams{
			IdpID: row.ID, Subject: claims.Subject, TenantID: tenant.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return requestAccess(ctx, tx, tenant, row, claims)
		}
		if err != nil {
			return err
		}
		user, err := q.LockUser(ctx, platformdb.LockUserParams{ID: identity.UserID, TenantID: &tenant.ID})
		if err != nil {
			return err
		}
		if err := statusCode(user.Status); err != nil {
			return err
		}
		if user.Status == auth.StatusPending {
			return nil
		}
		// The domain list limits who can ask for access. It does not remove the
		// approval of an active user.
		if err := takeEmail(ctx, tx, tenant, row, user, claims); err != nil {
			return err
		}
		if s.signIns.Try(signInKey(user.ID, call.IP)) > 0 {
			return codeTooManyLogins
		}
		_, token, err = s.signIn(ctx, tx, call, user.ID, user.PasswordHash, "user.login", methodProvider)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// takeEmail stores the email of the provider, if it is verified or trusted and
// no other user has it. Else the user keeps the old one. A user with a password
// always keeps it: a connection that a thief made must not move the account.
func takeEmail(
	ctx context.Context, tx pgx.Tx, tenant db.Tenant, row platformdb.PlatformIdp,
	user platformdb.PlatformUser, claims idp.Claims,
) error {
	trusted := claims.EmailVerified || row.TrustEmails
	if claims.Email == "" || !trusted ||
		(claims.Email == user.Email && !user.EmailUnverified) ||
		(claims.Email != user.Email && user.PasswordHash != nil) {
		return nil
	}
	// A savepoint: another user can have the email.
	err := pgx.BeginFunc(ctx, tx, func(nested pgx.Tx) error {
		return platformdb.New(nested).SetUserEmail(ctx,
			platformdb.SetUserEmailParams{ID: user.ID, TenantID: &tenant.ID, Email: claims.Email})
	})
	if isUniqueViolation(err) {
		return nil
	}
	if err != nil || claims.Email == user.Email {
		return err
	}
	details := userDetails(user)
	details["old_email"], details["email"] = user.Email, claims.Email
	ctx = db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, claims.Email))
	return db.AddAuditEvent(ctx, tx, &tenant.ID, "user.email_changed", details)
}

// requestAccess makes a pending user for a person whom the tenant does not
// know. An invite does not count here: only its link accepts it.
func requestAccess(
	ctx context.Context, tx pgx.Tx, tenant db.Tenant, row platformdb.PlatformIdp, claims idp.Claims,
) error {
	q := platformdb.New(tx)
	if claims.Email == "" {
		return idp.ErrEmailMissing
	}
	if err := domainRule(row).Check(claims); err != nil {
		return err
	}
	// No automatic link: the user logs in with the password and connects.
	_, err := q.GetUserByEmail(ctx, platformdb.GetUserByEmailParams{TenantID: &tenant.ID, Email: claims.Email})
	if err == nil {
		return codeEmailExists
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// The lock of the provider makes the count and the insert one step.
	pending, err := q.CountPendingUsers(ctx, &tenant.ID)
	if err != nil {
		return err
	}
	if pending >= maxPending {
		return codeTooManyPending
	}
	user, err := q.InsertUser(ctx, platformdb.InsertUserParams{
		TenantID: &tenant.ID, Email: claims.Email, Name: providerName(claims),
		Role: auth.RoleWriter, Status: auth.StatusPending,
		EmailUnverified: !claims.EmailVerified && !row.TrustEmails,
	})
	if isUniqueViolation(err) {
		return codeEmailExists
	}
	if err != nil {
		return err
	}
	err = q.InsertIdentity(ctx, platformdb.InsertIdentityParams{
		IdpID: row.ID, Subject: claims.Subject, TenantID: tenant.ID, UserID: user.ID,
	})
	if err != nil {
		return err
	}
	ctx = db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, user.Email))
	return db.AddAuditEvent(ctx, tx, &tenant.ID, "user.access_requested", userDetails(user))
}

// providerName is the name of a new user. It is never empty.
func providerName(claims idp.Claims) string {
	local, _, _ := strings.Cut(claims.Email, "@")
	for _, name := range []string{claims.Name, claims.PreferredUsername} {
		name = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, strings.ToValidUTF8(name, ""))
		if name = strings.TrimSpace(shortText(name, maxName)); name != "" {
			return name
		}
	}
	return shortText(local, maxName)
}

// finishLink connects the user of the attempt with the identity.
func (s *service) finishLink(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp,
	userID uuid.UUID, claims idp.Claims,
) error {
	return call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		if err := lockProvider(ctx, q, row); err != nil {
			return err
		}
		user, err := q.LockUser(ctx, platformdb.LockUserParams{ID: userID, TenantID: &tenant.ID})
		if err != nil {
			return err
		}
		// The user must still be signed in, in this browser.
		session, err := s.auth.SessionUser(ctx, tx, call)
		if err != nil {
			return err
		}
		if session == nil || session.ID != user.ID {
			return codeAttemptExpired
		}
		if err := domainRule(row).Check(claims); err != nil {
			return err
		}
		identity, err := q.GetIdentity(ctx, platformdb.GetIdentityParams{
			IdpID: row.ID, Subject: claims.Subject, TenantID: tenant.ID,
		})
		if err == nil && identity.UserID == user.ID {
			return nil
		}
		if err == nil {
			return codeIdentityInUse
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		err = q.InsertIdentity(ctx, platformdb.InsertIdentityParams{
			IdpID: row.ID, Subject: claims.Subject, TenantID: tenant.ID, UserID: user.ID,
		})
		// The identity of the subject is free, so the user has another one.
		if isUniqueViolation(err) {
			return codeAlreadyLinked
		}
		if err != nil {
			return err
		}
		ctx := db.WithActor(ctx, auth.Actor(auth.RoleOf(user.Role), user.ID, user.Name, user.Email))
		return db.AddAuditEvent(ctx, tx, &tenant.ID, "user.provider_linked", userDetails(user))
	})
}

// finishTest saves what a login would do. It makes no user, identity or
// session.
func (s *service) finishTest(
	ctx context.Context, call *auth.Call, tenant db.Tenant, row platformdb.PlatformIdp,
	a platformdb.PlatformLoginAttempt, claims idp.Claims, failure error,
) error {
	var problems []cmsyv1.ProviderProblem
	if failure != nil {
		problem := cmsyv1.ProviderProblem_PROVIDER_PROBLEM_LOGIN_FAILED
		if known, ok := errors.AsType[*idp.Error](failure); ok {
			problem = known.Problem
			logProviderError(ctx, tenant, known)
		} else {
			slog.ErrorContext(ctx, "the test of the login provider failed", "tenant", tenant.Slug, "error", failure)
		}
		problems = []cmsyv1.ProviderProblem{problem}
	} else {
		if claims.Email == "" {
			problems = append(problems, cmsyv1.ProviderProblem_PROVIDER_PROBLEM_EMAIL_MISSING)
		}
		switch err := domainRule(row).Check(claims); {
		case errors.Is(err, idp.ErrEmailNotVerified):
			problems = append(problems, cmsyv1.ProviderProblem_PROVIDER_PROBLEM_EMAIL_NOT_VERIFIED)
		case errors.Is(err, idp.ErrDomain):
			problems = append(problems, cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DOMAIN_NOT_ALLOWED)
		}
	}
	res := &cmsyv1.GetProviderTestResponse{
		State:    cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_PASSED,
		Problems: problems,
		Claims:   claimText(claims.All),
	}
	if len(problems) > 0 {
		res.State = cmsyv1.ProviderTestState_PROVIDER_TEST_STATE_FAILED
	}
	result, err := protojson.Marshal(res)
	if err != nil {
		return err
	}
	return call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		return platformdb.New(tx).SetTestResult(ctx,
			platformdb.SetTestResultParams{StateHash: a.StateHash, TenantID: tenant.ID, TestResult: result})
	})
}

// claimText shows the claims of the provider, with a limit for the number and
// the length. The claims that only protect the protocol are left out.
func claimText(claims map[string]any) map[string]string {
	// The claims that matter for cmsy are first, so the limit keeps them.
	keys := []string{"iss", "sub", "aud", "email", "email_verified", "hd", "name", "preferred_username"}
	for _, key := range slices.Sorted(maps.Keys(claims)) {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	text := map[string]string{}
	for _, key := range keys {
		value, ok := claims[key]
		if !ok || key == "nonce" || key == "at_hash" || key == "c_hash" || len(text) == maxClaims {
			continue
		}
		s, ok := value.(string)
		if !ok {
			encoded, err := json.Marshal(value)
			if err != nil {
				continue
			}
			s = string(encoded)
		}
		text[shortText(key, maxClaimValue)] = shortText(s, maxClaimValue)
	}
	return text
}
