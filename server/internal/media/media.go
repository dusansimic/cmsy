// Package media is the media library: the upload of files, their public
// address, the resized pictures and the AssetService.
//
// A file in S3 has no meaning without its row in asset_versions. An upload
// writes a row in pending_uploads, stores the file and then adds the version. A
// deletion removes the row first, and a job removes the file later.
package media

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/storage"
)

// Library is the media library of all tenants.
type Library struct {
	db      *db.DB
	storage *storage.Storage
	auth    *auth.Auth
	// maxUpload is the largest size of a file in bytes.
	maxUpload int64

	uploads *uploadSlots
	// pictures limits the processes of vips.
	pictures *pictureQueue
	// Only one run makes a resized picture, all requests for it wait.
	resizing flights
	failed   failures
}

// New makes a Library.
func New(database *db.DB, files *storage.Storage, authz *auth.Auth, maxUpload int64) *Library {
	return &Library{
		db: database, storage: files, auth: authz, maxUpload: maxUpload,
		uploads: newUploadSlots(), pictures: newPictureQueue(),
	}
}

// MaxUpload is the largest size of an uploaded file in bytes.
func (l *Library) MaxUpload() int64 { return l.maxUpload }

// Entries tells which entries use an asset. Package content implements it.
type Entries interface {
	AssetUses(ctx context.Context, tenant db.Tenant, id uuid.UUID) (*cmsyv1.ListAssetUsesResponse, error)
}

// Register adds the AssetService to the server.
func (l *Library) Register(rpc *connect.Server, entries Entries) {
	cmsyv1connect.RegisterAssetServiceHandler(rpc, assetService{library: l, entries: entries})
}

// Routes adds the plain HTTP addresses of the library.
func (l *Library) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /upload/{tenant}", l.upload)
	mux.HandleFunc("POST /upload/{tenant}/{asset}", l.upload)
	mux.HandleFunc("GET /media/{tenant}/{asset}/{version}/{name}", l.serve)
}

// cleanupTimeout is for the removal of files after a failed upload.
const cleanupTimeout = 30 * time.Second

// discard removes the file of a failed upload, and then its row in
// pending_uploads. After an error the row stays, and the daily job does it later.
func (l *Library) discard(ctx context.Context, tenant db.Tenant, file uuid.UUID, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	err := l.storage.Delete(ctx, key)
	if err == nil {
		err = l.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			_, err := tenantdb.New(tx).DeletePendingUpload(ctx, file)
			return err
		})
	}
	// The rows of a deleted tenant are gone, and a job removes its files.
	if err != nil && !errors.Is(err, db.ErrTenantNotFound) {
		slog.WarnContext(ctx, "a failed upload is removed later", "key", key, "error", err)
	}
}
