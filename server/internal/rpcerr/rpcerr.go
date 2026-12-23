// Package rpcerr makes the errors of the RPC API. Each domain error has a
// reason, so that a client can translate it.
package rpcerr

import (
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// New makes an error with a reason. The message goes to the client.
func New(code connect.Code, reason cmsyv1.ErrorReason, message string) *connect.Error {
	return withDetail(connect.NewError(code, message), &cmsyv1.ErrorDetail{Reason: reason})
}

// About is like New, and names the content type, field or language with the
// problem.
func About(code connect.Code, reason cmsyv1.ErrorReason, subject, message string) *connect.Error {
	return withDetail(connect.NewError(code, message), &cmsyv1.ErrorDetail{Reason: reason, Subject: subject})
}

// RateLimited tells the client how long it must wait.
func RateLimited(wait time.Duration) *connect.Error {
	// Round up, so that the client does not try too early.
	seconds := int64((wait + time.Second - 1) / time.Second)
	return withDetail(
		connect.NewError(connect.CodeResourceExhausted, "too many attempts, try again later"),
		&cmsyv1.ErrorDetail{Reason: cmsyv1.ErrorReason_ERROR_REASON_RATE_LIMITED, RetryAfterSeconds: seconds},
	)
}

// NotFound is the error for a thing that does not exist.
func NotFound(what string) *connect.Error {
	return connect.NewError(connect.CodeNotFound, what+" not found")
}

// Invalid is the error for wrong input.
func Invalid(message string) *connect.Error {
	return connect.NewError(connect.CodeInvalidArgument, message)
}

// Translate changes an error of the package db into an error of the API. It
// returns other errors without a change.
func Translate(err error) error {
	if _, ok := errors.AsType[*connect.Error](err); ok {
		return err
	}
	switch {
	case errors.Is(err, db.ErrTenantNotFound):
		return NotFound("tenant")
	case errors.Is(err, db.ErrTenantOffline):
		return New(connect.CodeUnavailable, cmsyv1.ErrorReason_ERROR_REASON_TENANT_OFFLINE, "the tenant is offline")
	case errors.Is(err, db.ErrTenantBusy):
		return New(connect.CodeUnavailable, cmsyv1.ErrorReason_ERROR_REASON_TENANT_BUSY, db.ErrTenantBusy.Error())
	case errors.Is(err, db.ErrSlugTaken):
		return New(connect.CodeAlreadyExists, cmsyv1.ErrorReason_ERROR_REASON_SLUG_TAKEN, db.ErrSlugTaken.Error())
	default:
		return err
	}
}

func withDetail(err *connect.Error, detail *cmsyv1.ErrorDetail) *connect.Error {
	d, packErr := connectproto.NewErrorDetail(detail)
	if packErr != nil {
		return err
	}
	return err.WithDetail(d)
}
