// Package content reads and writes the entries of the content types. It is the
// only code that uses the tables of the entries, the table documents and the
// table links, except the schema engine and the media library, which reads
// where assets are used.
//
// The parts are: the codec (values and columns), the read path (query.go and
// load.go), the validation, the writes, publishing, review and the RPC service.
package content

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// state is one of the two versions of an entry.
type state string

const (
	draft     state = "draft"
	published state = "published"
)

// The statuses of documents.status.
const (
	statusDraft     = "draft"
	statusPublished = "published"
	statusChanged   = "changed"
)

// Dynamic queries are described each time. The same text can have other column
// types in another tenant or after a change, so pgx must not cache them.
const noCache = pgx.QueryExecModeDescribeExec

// Service reads and changes the entries of the tenants.
type Service struct {
	db    *db.DB
	cache catalogCache
}

// NewService makes a Service.
func NewService(database *db.DB) *Service { return &Service{db: database} }

// work is one transaction for the entries of a tenant.
type work struct {
	db     *db.DB
	tenant db.Tenant
	tx     pgx.Tx
	q      *tenantdb.Queries
	*catalog
	feed feed
}

// do runs fn in one transaction. The types and the languages cannot change
// until it ends.
func (s *Service) do(ctx context.Context, tenant db.Tenant, fn func(w *work) error) error {
	return s.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, version int64) error {
		cat, err := s.cache.get(ctx, tx, tenant.ID, version)
		if err != nil {
			return err
		}
		w := &work{db: s.db, tenant: tenant, tx: tx, q: tenantdb.New(tx), catalog: cat}
		if err := fn(w); err != nil {
			return err
		}
		return w.record(ctx)
	})
}

// lockMode is how a transaction holds an entry.
type lockMode int

const (
	forRead lockMode = iota
	forWrite
	forDeletion
)

func entryNotFound() error { return rpcerr.NotFound("entry") }

// entry locks an entry and gives its type. An entry of a hidden type does not
// exist for the caller.
func (w *work) entry(ctx context.Context, id uuid.UUID, mode lockMode) (tenantdb.Document, schema.ContentType, error) {
	read := w.q.ReadDocument
	switch mode {
	case forWrite:
		read = w.q.LockDocument
	case forDeletion:
		read = w.q.LockDocumentForDeletion
	}
	doc, err := read(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return doc, schema.ContentType{}, entryNotFound()
	}
	if err != nil {
		return doc, schema.ContentType{}, fmt.Errorf("find the entry: %w", err)
	}
	if doc.TypeID == nil {
		return doc, schema.ContentType{}, entryNotFound()
	}
	t, ok := w.visibleType(*doc.TypeID)
	if !ok {
		return doc, t, entryNotFound()
	}
	return doc, t, nil
}

// changedEntry locks an entry for a change of the draft that the user saw.
func (w *work) changedEntry(
	ctx context.Context, id uuid.UUID, revision int64,
) (tenantdb.Document, schema.ContentType, error) {
	doc, t, err := w.entry(ctx, id, forWrite)
	if err != nil {
		return doc, t, err
	}
	if doc.Revision != revision {
		return doc, t, entryChanged()
	}
	return doc, t, nil
}

func entryChanged() error {
	return rpcerr.New(connect.CodeAborted, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED,
		"somebody else changed the entry, load it again")
}

// schemaChanged means that the client uses an old type or old languages.
func schemaChanged(subject string) error {
	return rpcerr.About(connect.CodeAborted, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED, subject,
		"the content type or the languages changed, load them again")
}

// invalidEntry has all problems of the values.
func invalidEntry(code connect.Code, problems []*cmsyv1.FieldError) error {
	result := connect.NewError(code, "some values are wrong")
	detail, err := connectproto.NewErrorDetail(&cmsyv1.ErrorDetail{
		Reason:      cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID,
		FieldErrors: problems,
	})
	if err != nil {
		return result
	}
	return result.WithDetail(detail)
}

// hasLanguages tells if the type has languages for the API: a visible field is
// translated. A type whose translated fields are all hidden has none, but it
// keeps its language table (schema.ContentType.Translated) and its rows.
func hasLanguages(t schema.ContentType) bool {
	return slices.ContainsFunc(t.Fields, func(f schema.Field) bool { return f.Translated && !f.Hidden })
}

// visibleFields gives the fields of one table that are not hidden.
func visibleFields(t schema.ContentType, translated bool) []schema.Field {
	return slices.DeleteFunc(slices.Clone(t.Fields), func(f schema.Field) bool {
		return f.Hidden || f.Translated != translated
	})
}
