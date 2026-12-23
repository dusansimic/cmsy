package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

const (
	// A session ends after this time without use.
	idleTimeout = 7 * 24 * time.Hour
	// A session ends after this time in total.
	sessionLifetime = 30 * 24 * time.Hour
	// last_used_at changes at most this often.
	touchInterval = 5 * time.Minute
	// maxSessions is the most sessions of one user. A new one ends the oldest.
	maxSessions = 50

	maxUserAgent = 256
	adminCookie  = "cmsy_admin"
)

// IdleSince is the oldest last use of a session that is still valid.
func IdleSince(now time.Time) time.Time {
	return now.Add(-idleTimeout)
}

func needsTouch(now, lastUsed time.Time) bool {
	return now.Sub(lastUsed) >= touchInterval
}

// browserName is the name of a cookie in the browser. The prefix __Host- stops
// other hosts of the domain from setting the cookie.
func (a *Auth) browserName(name string) string {
	if a.secure {
		return "__Host-" + name
	}
	return name
}

// cookieName is the name of the session cookie. It has the key of the tenant,
// so one browser can use two tenants.
func cookieName(call *Call) string {
	if call.Deployment {
		return adminCookie
	}
	return "cmsy_" + call.Tenant.Key
}

func (a *Auth) cookie(call *Call, value string, maxAge int) *http.Cookie {
	return a.newCookie(cookieName(call), value, maxAge)
}

func (a *Auth) newCookie(name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure is false only for an http public URL, for local use.
		Name:     a.browserName(name),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.secure,
	}
}

// readCookie is the value of a cookie of the request, or "".
func (c *Call) readCookie(name string) string {
	request := http.Request{Header: http.Header{"Cookie": c.cookies}}
	cookie, err := request.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// sessionToken is the hash of the token in the cookie of the scope of the call,
// or nil.
func (a *Auth) sessionToken(call *Call) []byte {
	if !call.Deployment && call.Tenant == nil {
		return nil
	}
	value := call.readCookie(a.browserName(cookieName(call)))
	if value == "" {
		return nil
	}
	return HashToken(value)
}

// SessionCookie holds the token of StartSession. Give it to the browser after
// the commit.
func (a *Auth) SessionCookie(call *Call, token string) *http.Cookie {
	return a.cookie(call, token, int(sessionLifetime/time.Second))
}

// SetSessionCookie gives the token of StartSession to the browser of an RPC.
// Call it after the commit.
func (a *Auth) SetSessionCookie(ctx context.Context, call *Call, token string) {
	SetCookie(ctx, a.SessionCookie(call, token))
}

// ClearSessionCookie removes the cookie from the browser.
func (a *Auth) ClearSessionCookie(ctx context.Context, call *Call) {
	SetCookie(ctx, a.cookie(call, "", -1))
}

// SetCookie adds a cookie to the answer of an RPC.
func SetCookie(ctx context.Context, cookie *http.Cookie) {
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Add("Set-Cookie", cookie.String())
	}
}

// loginCookie names the cookie of one login attempt at a provider. Each attempt
// has its own, so two tabs do not replace the cookie of each other.
func loginCookie(call *Call, attempt string) string {
	return "cmsy_" + call.Tenant.Key + "_login_" + attempt
}

// LoginCookie binds a login attempt to the browser. A negative maxAge removes
// it. It is Lax, so that the browser sends it on the way back from the
// provider.
func (a *Auth) LoginCookie(call *Call, attempt, value string, maxAge time.Duration) *http.Cookie {
	return a.newCookie(loginCookie(call, attempt), value, int(maxAge/time.Second))
}

// LoginCookieValue is the value of LoginCookie in the request, or "".
func (a *Auth) LoginCookieValue(call *Call, attempt string) string {
	return call.readCookie(a.browserName(loginCookie(call, attempt)))
}

// StartSession makes a session for the user with a new token. It also removes
// the old session of this browser, the sessions that ended and the oldest
// sessions of a user who has too many.
//
// The transaction must hold the lock of the user row (LockUser or an update).
// So a session cannot appear after a password reset or a disable.
func (a *Auth) StartSession(ctx context.Context, tx pgx.Tx, call *Call, userID uuid.UUID) (token string, err error) {
	q := platformdb.New(tx)
	tenantID, now := call.SessionTenant(), time.Now()
	err = q.DeleteExpiredSessions(ctx, platformdb.DeleteExpiredSessionsParams{
		TenantID: tenantID, Now: now, IdleSince: IdleSince(now),
	})
	if err != nil {
		return "", fmt.Errorf("delete old sessions: %w", err)
	}
	if old := a.sessionToken(call); old != nil {
		err = q.DeleteSessionByToken(ctx, platformdb.DeleteSessionByTokenParams{TokenHash: old, TenantID: tenantID})
		if err != nil {
			return "", fmt.Errorf("delete the old session: %w", err)
		}
	}
	token, hash := NewToken()
	_, err = q.InsertSession(ctx, platformdb.InsertSessionParams{
		TokenHash: hash,
		TenantID:  tenantID,
		UserID:    userID,
		Now:       now,
		ExpiresAt: now.Add(sessionLifetime),
		UserAgent: shorten(call.UserAgent),
		Ip:        call.IP.String(),
	})
	if err != nil {
		return "", fmt.Errorf("make the session: %w", err)
	}
	err = q.DeleteOldSessions(ctx,
		platformdb.DeleteOldSessionsParams{UserID: userID, TenantID: tenantID, Keep: maxSessions})
	if err != nil {
		return "", fmt.Errorf("delete the oldest sessions: %w", err)
	}
	return token, nil
}

// EndCurrentSession deletes the session of the cookie, if there is one, and
// removes the cookie.
func (a *Auth) EndCurrentSession(ctx context.Context, call *Call) error {
	if token := a.sessionToken(call); token != nil {
		err := call.Tx(ctx, a.db, func(tx pgx.Tx) error {
			return platformdb.New(tx).DeleteSessionByToken(ctx,
				platformdb.DeleteSessionByTokenParams{TokenHash: token, TenantID: call.SessionTenant()})
		})
		if err != nil {
			return fmt.Errorf("end the session: %w", err)
		}
	}
	a.ClearSessionCookie(ctx, call)
	return nil
}

// signedInUser returns the user of the cookie, or nil without a valid session.
func (a *Auth) signedInUser(ctx context.Context, call *Call) (*User, error) {
	if a.sessionToken(call) == nil {
		return nil, nil
	}
	var user *User
	err := call.Tx(ctx, a.db, func(tx pgx.Tx) error {
		var err error
		user, err = a.SessionUser(ctx, tx, call)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the session: %w", err)
	}
	return user, nil
}

// SessionUser is signedInUser in the transaction of the caller.
func (a *Auth) SessionUser(ctx context.Context, tx pgx.Tx, call *Call) (*User, error) {
	token := a.sessionToken(call)
	if token == nil {
		return nil, nil
	}
	q := platformdb.New(tx)
	tenantID, now := call.SessionTenant(), time.Now()
	row, err := q.GetSession(ctx, platformdb.GetSessionParams{
		TokenHash: token, TenantID: tenantID, Now: now, IdleSince: IdleSince(now),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user := &User{ID: row.UserID, Email: row.Email, Name: row.Name, Role: RoleOf(row.Role), SessionID: row.SessionID}
	if !needsTouch(now, row.LastUsedAt) {
		return user, nil
	}
	return user, q.TouchSession(ctx, platformdb.TouchSessionParams{TokenHash: token, TenantID: tenantID, Now: now})
}

// shorten cuts the user agent to a length that the database can keep.
func shorten(s string) string {
	s = strings.ToValidUTF8(s, "")
	for len(s) > maxUserAgent {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}
