// The errors of the content API, as application/problem+json (RFC 9457). The
// texts are in English. They have no internal details.

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/db"
)

// problem is an error answer. Code names the kind of the error for programs.
type problem struct {
	Type   string `json:"type"`
	Code   string `json:"code"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	// Parameter is the wrong parameter of the query.
	Parameter string `json:"parameter,omitempty"`
}

func (p *problem) Error() string { return p.Code + ": " + p.Detail }

// The codes of the errors.
const (
	codeNotFound         = "not_found"
	codeTokenRequired    = "token_required"
	codeInvalidToken     = "invalid_token"
	codePreviewRequired  = "preview_token_required"
	codeInvalidParameter = "invalid_parameter"
	codeTooManyIncluded  = "too_many_included"
	codeTooLarge         = "answer_too_large"
	codeSyncExpired      = "sync_expired"
	codeMethod           = "method_not_allowed"
	codeTenantOffline    = "tenant_offline"
	codeBusy             = "busy"
	codeInternal         = "internal"
)

func newProblem(status int, code, detail string) *problem {
	return &problem{Type: "about:blank", Code: code, Title: http.StatusText(status), Status: status, Detail: detail}
}

func notFound(detail string) *problem { return newProblem(http.StatusNotFound, codeNotFound, detail) }

// tokenRequired is the same for a type that is not public and for one that does
// not exist, so that nobody can find the names of types.
func tokenRequired() *problem {
	return newProblem(http.StatusUnauthorized, codeTokenRequired, "This request needs a token.")
}

func invalidToken() *problem {
	return newProblem(http.StatusUnauthorized, codeInvalidToken, "The token is not valid.")
}

func wrongParameter(name, detail string) *problem {
	p := newProblem(http.StatusBadRequest, codeInvalidParameter, detail)
	p.Parameter = name
	return p
}

// The message of Postgres for statement_timeout.
const queryCanceled = "57014"

// problemOf gives the answer for an error. An unknown error goes to the log, and
// the client gets no details.
func problemOf(ctx context.Context, err error) *problem {
	if p, ok := errors.AsType[*problem](err); ok {
		return p
	}
	if p, ok := errors.AsType[*content.ParamError](err); ok {
		return wrongParameter(p.Param, p.Message)
	}
	pgErr, isPostgres := errors.AsType[*pgconn.PgError](err)
	switch {
	case errors.Is(err, db.ErrTenantNotFound):
		return notFound("There is no such tenant.")
	case errors.Is(err, db.ErrTenantOffline):
		return newProblem(http.StatusServiceUnavailable, codeTenantOffline, "The tenant is offline.")
	case errors.Is(err, db.ErrTenantBusy), isPostgres && pgErr.Code == queryCanceled:
		return newProblem(http.StatusServiceUnavailable, codeBusy, "The server is busy. Try again.")
	}
	// A client that went away is not an error of the server.
	if ctx.Err() == nil {
		slog.ErrorContext(ctx, "request of the content API failed", "error", err)
	}
	return newProblem(http.StatusInternalServerError, codeInternal, "Internal error.")
}
