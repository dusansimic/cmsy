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

// cookieName has the key of the tenant, so one browser can use two tenants.
// The prefix __Host- stops other hosts of the domain from setting the cookie.
func (a *Auth) cookieName(call *Call) string {
	name := adminCookie
	if !call.Deployment {
		name = "cmsy_" + call.Tenant.Key
	}
	if a.secure {
		return "__Host-" + name
	}
	return name
}

func (a *Auth) cookie(call *Call, value string, maxAge int) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure is false only for an http public URL, for local use.
		Name:     a.cookieName(call),
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   a.secure,
	}
}

// sessionToken is the hash of the token in the cookie of the scope of the call,
// or nil.
func (a *Auth) sessionToken(ctx context.Context, call *Call) []byte {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok || (!call.Deployment && call.Tenant == nil) {
		return nil
	}
	request := http.Request{Header: http.Header{"Cookie": info.RequestHeader().Values("Cookie")}}
	cookie, err := request.Cookie(a.cookieName(call))
	if err != nil || cookie.Value == "" {
		return nil
	}
	return HashToken(cookie.Value)
}

// SetSessionCookie gives the token of StartSession to the browser. Call it
// after the commit.
func (a *Auth) SetSessionCookie(ctx context.Context, call *Call, token string) {
	setCookie(ctx, a.cookie(call, token, int(sessionLifetime/time.Second)))
}

// ClearSessionCookie removes the cookie from the browser.
func (a *Auth) ClearSessionCookie(ctx context.Context, call *Call) {
	setCookie(ctx, a.cookie(call, "", -1))
}

func setCookie(ctx context.Context, cookie *http.Cookie) {
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		info.ResponseHeader().Add("Set-Cookie", cookie.String())
	}
}

// StartSession makes a session for the user with a new token. It also removes
// the old session of this browser and the sessions that ended.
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
	if old := a.sessionToken(ctx, call); old != nil {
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
	return token, nil
}

// EndCurrentSession deletes the session of the cookie, if there is one, and
// removes the cookie.
func (a *Auth) EndCurrentSession(ctx context.Context, call *Call) error {
	if token := a.sessionToken(ctx, call); token != nil {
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
	token := a.sessionToken(ctx, call)
	if token == nil {
		return nil, nil
	}
	var user *User
	err := call.Tx(ctx, a.db, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		tenantID, now := call.SessionTenant(), time.Now()
		row, err := q.GetSession(ctx, platformdb.GetSessionParams{
			TokenHash: token, TenantID: tenantID, Now: now, IdleSince: IdleSince(now),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		user = &User{
			ID: row.UserID, Email: row.Email, Name: row.Name, Role: RoleOf(row.Role), SessionID: row.SessionID,
		}
		if !needsTouch(now, row.LastUsedAt) {
			return nil
		}
		return q.TouchSession(ctx, platformdb.TouchSessionParams{TokenHash: token, TenantID: tenantID, Now: now})
	})
	if err != nil {
		return nil, fmt.Errorf("read the session: %w", err)
	}
	return user, nil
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
