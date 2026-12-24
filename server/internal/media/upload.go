package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
)

// nameHeader has the name of the uploaded file, percent-encoded.
const nameHeader = "Cmsy-File-Name"

// The limits of an upload.
const (
	// The largest number of uploads at the same time, in total, for one tenant
	// and for one user. Each uses memory for one part of a large file. The web
	// app sends maxUserUploads files at the same time.
	maxUploads       = 8
	maxTenantUploads = 4
	maxUserUploads   = 2
	// idleLimit is the longest time without data.
	idleLimit = 30 * time.Second
	// minSpeed, in bytes per second in each slowLimit, and maxUploadTime limit a
	// client that sends very slowly.
	minSpeed      = 32 << 10
	slowLimit     = time.Minute
	maxUploadTime = 6 * time.Hour
	// discardTime is the longest time to read the rest of a refused upload.
	discardTime = 5 * time.Minute
	// answerTimeout is the time to send the answer.
	answerTimeout = 30 * time.Second
)

// uploadTime is the longest time for a file of the size. It is much less than
// the age of the uploads that the daily cleanup removes.
func uploadTime(size int64) time.Duration {
	seconds := min(size/minSpeed, int64(maxUploadTime/time.Second))
	return min(time.Minute+time.Duration(seconds)*time.Second, maxUploadTime)
}

type uploadSlots struct {
	mu      sync.Mutex
	total   int
	tenants map[uuid.UUID]int
	users   map[uuid.UUID]int
}

func newUploadSlots() *uploadSlots {
	return &uploadSlots{tenants: map[uuid.UUID]int{}, users: map[uuid.UUID]int{}}
}

func (s *uploadSlots) acquire(tenant, user uuid.UUID) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= maxUploads || s.tenants[tenant] >= maxTenantUploads || s.users[user] >= maxUserUploads {
		return nil, false
	}
	s.total++
	s.tenants[tenant]++
	s.users[user]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.total--
		if s.tenants[tenant]--; s.tenants[tenant] == 0 {
			delete(s.tenants, tenant)
		}
		if s.users[user]--; s.users[user] == 0 {
			delete(s.users, user)
		}
	}, true
}

// errTooOld means that the daily cleanup removed the file of the upload.
var errTooOld = errors.New("the upload took too long, its file is removed")

// uploadError is an error of an upload for the client.
type uploadError struct {
	status int
	code   cmsyv1.UploadError
	// cause is only for the log.
	cause error
	// gone is true if the client stopped or is too slow.
	gone bool
}

func (e *uploadError) Error() string { return fmt.Sprintf("upload error %s: %v", e.code, e.cause) }

func refuse(status int, code cmsyv1.UploadError) *uploadError {
	return &uploadError{status: status, code: code}
}

func notFound() *uploadError {
	return refuse(http.StatusNotFound, cmsyv1.UploadError_UPLOAD_ERROR_NOT_FOUND)
}

func busy() *uploadError {
	return refuse(http.StatusServiceUnavailable, cmsyv1.UploadError_UPLOAD_ERROR_BUSY)
}

// uploadFailure changes an error into the answer.
func uploadFailure(err error) *uploadError {
	if refused, ok := errors.AsType[*uploadError](err); ok {
		return refused
	}
	switch {
	case errors.Is(err, db.ErrTenantNotFound):
		return notFound()
	case errors.Is(err, db.ErrTenantBusy), errors.Is(err, db.ErrTenantOffline), errors.Is(err, errBusy):
		return busy()
	case errors.Is(err, errTooManyPixels):
		return refuse(http.StatusUnprocessableEntity, cmsyv1.UploadError_UPLOAD_ERROR_TOO_MANY_PIXELS)
	case errors.Is(err, errBrokenImage):
		return &uploadError{status: http.StatusUnprocessableEntity, code: cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE, cause: err}
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return refuse(http.StatusUnauthorized, cmsyv1.UploadError_UPLOAD_ERROR_DENIED)
	case connect.CodePermissionDenied:
		return refuse(http.StatusForbidden, cmsyv1.UploadError_UPLOAD_ERROR_DENIED)
	}
	return &uploadError{status: http.StatusInternalServerError, code: cmsyv1.UploadError_UPLOAD_ERROR_UNSPECIFIED, cause: err}
}

// upload receives one file. The address names the tenant, and also the asset
// for a new version.
func (l *Library) upload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var asset *cmsyv1.Asset
	// The check of the session and the rights is the same as for an RPC.
	call, err := l.auth.AuthorizeHTTP(r, r.PathValue("tenant"), cmsyv1.Role_ROLE_WRITER)
	if err == nil {
		asset, err = l.receive(w, r, call)
		if err != nil && !uploadFailure(err).gone {
			l.discardRest(w, r)
		}
	}
	answer := &cmsyv1.UploadAnswer{Asset: asset}
	status := http.StatusOK
	if err != nil {
		failure := uploadFailure(err)
		status, answer.Error = failure.status, failure.code
		switch {
		case status == http.StatusInternalServerError && ctx.Err() == nil:
			slog.ErrorContext(ctx, "upload failed", "error", failure.cause)
		case failure.cause != nil:
			slog.DebugContext(ctx, "upload refused", "error", failure.cause)
		}
		if failure.code == cmsyv1.UploadError_UPLOAD_ERROR_BUSY {
			w.Header().Set("Retry-After", "5")
		}
	}
	body, err := protojson.Marshal(answer)
	if err != nil {
		slog.ErrorContext(ctx, "write the answer of an upload", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	// The time limit of the server counts from the start of the request.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(answerTimeout)); err != nil {
		slog.DebugContext(ctx, "set the time limit of the answer", "error", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		slog.DebugContext(ctx, "send the answer of an upload", "error", err)
	}
}

func newIdleReader(body io.Reader, controller *http.ResponseController, size int64) *idleReader {
	start := time.Now()
	return &idleReader{body: body, controller: controller, start: start, end: start.Add(uploadTime(size))}
}

// idleReader reads the body of a request. A client that sends nothing for
// idleLimit, or that is slower than minSpeed in a slowLimit, loses the upload.
// No time limit is after the end of the upload time.
type idleReader struct {
	body       io.Reader
	controller *http.ResponseController
	start, end time.Time
	// received are the bytes since the client was fast enough, and waited is
	// the time of the reads for them. The time in which the server does not
	// read, for example because the storage is slow, does not count.
	received int64
	waited   time.Duration
	// err is the first error that is not the end of the body.
	err error
}

func (r *idleReader) Read(p []byte) (int, error) {
	start := time.Now()
	deadline := start.Add(min(idleLimit, slowLimit-r.waited))
	if r.end.Before(deadline) {
		deadline = r.end
	}
	if err := r.controller.SetReadDeadline(deadline); err != nil {
		return 0, err
	}
	n, err := r.body.Read(p)
	r.received += int64(n)
	r.waited += time.Since(start)
	if r.received >= minSpeed*int64(slowLimit/time.Second) {
		r.received, r.waited = 0, 0
	}
	// After the end the server reads for the next request. That read has no
	// time limit from here.
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = err
	}
	return n, err
}

// uploadJob is one upload after the checks of the request.
type uploadJob struct {
	tenant db.Tenant
	user   uuid.UUID
	editor bool
	// replace is the asset that gets a new version, or nil.
	replace *uuid.UUID
}

// discardRest reads and throws away the rest of a refused upload. Some browsers,
// for example Firefox, lose the answer if the server closes the connection
// before they sent the whole file. It is only for a user with a session, and
// with limits of size and time.
func (l *Library) discardRest(w http.ResponseWriter, r *http.Request) {
	size := r.ContentLength
	// A client that waits for "100 Continue" did not send the body yet.
	if size < 0 || size > 2*l.maxUpload || r.Header.Get("Expect") != "" {
		return
	}
	body := newIdleReader(r.Body, http.NewResponseController(w), size)
	if end := body.start.Add(discardTime); end.Before(body.end) {
		body.end = end
	}
	if _, err := io.Copy(io.Discard, body); err != nil {
		slog.DebugContext(r.Context(), "read the rest of a refused upload", "error", err)
	}
}

// jobOf gives the upload of the caller, and the context for its changes.
func jobOf(ctx context.Context, call *auth.Call) (context.Context, uploadJob) {
	u := call.User
	job := uploadJob{
		tenant: *call.Tenant, user: u.ID,
		editor: u.Role == cmsyv1.Role_ROLE_EDITOR || u.Role == cmsyv1.Role_ROLE_ADMIN,
	}
	return db.WithActor(ctx, auth.Actor(u.Role, u.ID, u.Name, u.Email)), job
}

// checkAgain checks the session and the role once more, in the transaction that
// stores the file. An upload can take a long time and its end can wait, and the
// rights can change in that time.
func (l *Library) checkAgain(
	ctx context.Context, tx pgx.Tx, r *http.Request, job uploadJob,
) (context.Context, uploadJob, error) {
	call, err := l.auth.AuthorizeHTTPIn(ctx, tx, r, job.tenant, cmsyv1.Role_ROLE_WRITER)
	if err != nil {
		return ctx, job, err
	}
	ctx, next := jobOf(ctx, call)
	next.replace = job.replace
	return ctx, next, nil
}

func (l *Library) receive(w http.ResponseWriter, r *http.Request, call *auth.Call) (*cmsyv1.Asset, error) {
	ctx, job := jobOf(r.Context(), call)

	size := r.ContentLength
	switch {
	case size < 0:
		return nil, refuse(http.StatusLengthRequired, cmsyv1.UploadError_UPLOAD_ERROR_UNSPECIFIED)
	case size == 0:
		return nil, refuse(http.StatusBadRequest, cmsyv1.UploadError_UPLOAD_ERROR_EMPTY)
	case size > l.maxUpload:
		return nil, refuse(http.StatusRequestEntityTooLarge, cmsyv1.UploadError_UPLOAD_ERROR_TOO_LARGE)
	}
	badName := refuse(http.StatusBadRequest, cmsyv1.UploadError_UPLOAD_ERROR_NAME)
	decoded, err := url.PathUnescape(r.Header.Get(nameHeader))
	if err != nil {
		return nil, badName
	}
	name, ok := cleanName(decoded)
	if !ok {
		return nil, badName
	}
	// The kind of the asset that gets a new version.
	var kind string
	if text := r.PathValue("asset"); text != "" {
		id, err := uuid.Parse(text)
		if err != nil {
			return nil, notFound()
		}
		job.replace = &id
		// Before the body, so that a refused upload does not send it all.
		err = l.db.InTenantSchema(ctx, job.tenant, func(tx pgx.Tx, _ int64) error {
			kind, err = l.checkReplace(ctx, tx, job)
			return err
		})
		if err != nil {
			return nil, err
		}
	}

	release, ok := l.uploads.acquire(job.tenant.ID, job.user)
	if !ok {
		return nil, busy()
	}
	defer release()
	body := newIdleReader(r.Body, http.NewResponseController(w), size)
	ctx, cancel := context.WithDeadline(ctx, body.end)
	defer cancel()

	asset, err := l.store(ctx, r, job, body, name, kind, size)
	if body.err != nil {
		// The client stopped or is too slow.
		return nil, &uploadError{
			status: http.StatusBadRequest, code: cmsyv1.UploadError_UPLOAD_ERROR_UNSPECIFIED, cause: body.err, gone: true,
		}
	}
	return asset, err
}

// checkReplace tells if the user can give the asset a new version. It gives the
// kind of the asset. It locks the asset until the transaction ends.
func (l *Library) checkReplace(ctx context.Context, tx pgx.Tx, job uploadJob) (string, error) {
	row, err := tenantdb.New(tx).LockAsset(ctx, *job.replace)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", notFound()
	}
	if err != nil {
		return "", fmt.Errorf("find the asset: %w", err)
	}
	if job.editor {
		return row.Kind, nil
	}
	if row.CreatedBy == nil || *row.CreatedBy != job.user {
		return "", refuse(http.StatusForbidden, cmsyv1.UploadError_UPLOAD_ERROR_DENIED)
	}
	used, err := usedIn(ctx, tx, row.ID)
	if err != nil {
		return "", err
	}
	if used {
		return "", refuse(http.StatusForbidden, cmsyv1.UploadError_UPLOAD_ERROR_IN_USE)
	}
	return row.Kind, nil
}

// store puts the file into S3, checks a picture, and then writes the rows. It
// leaves nothing after an error.
func (l *Library) store(
	ctx context.Context, r *http.Request, job uploadJob, body io.Reader, name, kind string, size int64,
) (*cmsyv1.Asset, error) {
	start := make([]byte, min(size, sniffLength))
	if _, err := io.ReadFull(body, start); err != nil {
		return nil, &uploadError{status: http.StatusBadRequest, code: cmsyv1.UploadError_UPLOAD_ERROR_UNSPECIFIED, cause: err}
	}
	t := detect(start)
	if job.replace != nil && string(t.kind) != kind {
		return nil, refuse(http.StatusConflict, cmsyv1.UploadError_UPLOAD_ERROR_OTHER_KIND)
	}
	version := tenantdb.InsertAssetVersionParams{
		FileID: uuid.NewV4(), FileName: fitName(name, t.mime), MimeType: t.mime, Size: size, UserID: job.user,
	}
	if job.replace != nil {
		version.AssetID = *job.replace
	} else {
		version.AssetID = uuid.NewV7()
	}
	source := io.MultiReader(bytes.NewReader(start), body)

	// A copy of a picture for vips.
	var dir string
	var copied *os.File
	if t.raster() {
		var err error
		if dir, err = os.MkdirTemp("", "cmsy-upload-*"); err != nil {
			return nil, fmt.Errorf("make a temporary folder: %w", err)
		}
		defer removeFolder(ctx, dir)
		if copied, err = os.Create(filepath.Join(dir, "in")); err != nil { //nolint:gosec // a fixed name in our folder
			return nil, fmt.Errorf("make a temporary file: %w", err)
		}
		defer func() { _ = copied.Close() }()
		source = io.TeeReader(source, copied)
	}

	// The row comes before the file, so that the daily job knows each file that
	// has no version.
	err := l.db.InTenant(ctx, job.tenant, func(tx pgx.Tx) error {
		return tenantdb.New(tx).InsertPendingUpload(ctx, tenantdb.InsertPendingUploadParams{
			FileID: version.FileID, AssetID: version.AssetID,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("note the upload: %w", err)
	}
	key := fileKey(job.tenant.Key, version.AssetID, version.FileID, original)
	// Only a commit that can have worked keeps the file.
	keep := false
	defer func() {
		if !keep {
			l.discard(ctx, job.tenant, version.FileID, key)
		}
	}()
	if err := l.storage.Put(ctx, key, source, size, t.mime); err != nil {
		return nil, err
	}

	if t.raster() {
		if err := copied.Close(); err != nil {
			return nil, fmt.Errorf("write a temporary file: %w", err)
		}
		p, err := inspect(ctx, dir, t, l.pictures.upload)
		if err != nil {
			return nil, err
		}
		version.Width, version.Height = int32(p.width), int32(p.height) //nolint:gosec // at most maxPixels
		version.Resizable, version.Placeholder = !p.animated, p.placeholder
	}

	var (
		asset      *cmsyv1.Asset
		committing bool
	)
	err = l.db.InTenantSchema(ctx, job.tenant, func(tx pgx.Tx, _ int64) error {
		ctx, job, err := l.checkAgain(ctx, tx, r, job)
		if err != nil {
			return err
		}
		q := tenantdb.New(tx)
		// The daily job takes the row of an upload that is very old.
		rows, err := q.DeletePendingUpload(ctx, version.FileID)
		if err != nil {
			return fmt.Errorf("end the upload: %w", err)
		}
		if rows != 1 {
			return errTooOld
		}
		if job.replace == nil {
			version.Version = 1
			err := q.InsertAsset(ctx, tenantdb.InsertAssetParams{
				ID: version.AssetID, Kind: string(t.kind), UserID: job.user,
			})
			if err != nil {
				return fmt.Errorf("add the asset: %w", err)
			}
		} else {
			// Again, because the asset can have changed during the upload.
			if _, err := l.checkReplace(ctx, tx, job); err != nil {
				return err
			}
			next, err := q.NextAssetVersion(ctx, version.AssetID)
			if err != nil {
				return fmt.Errorf("add the version: %w", err)
			}
			version.Version = next
		}
		if err := q.InsertAssetVersion(ctx, version); err != nil {
			return fmt.Errorf("add the version: %w", err)
		}
		if job.replace != nil {
			err := db.AddAuditEvent(ctx, tx, &job.tenant.ID, "asset.replaced", map[string]string{
				"name": version.FileName, "asset": version.AssetID.String(),
			})
			if err != nil {
				return err
			}
			if err := l.announceChange(ctx, tx, job.tenant, version.AssetID); err != nil {
				return err
			}
		}
		viewer := Viewer{Tenant: job.tenant, User: job.user, Editor: job.editor}
		found, err := describeOne(ctx, tx, viewer, version.AssetID)
		if err != nil {
			return err
		}
		if job.replace != nil {
			if err := recordChange(ctx, tx, version.AssetID); err != nil {
				return err
			}
		}
		asset, committing = found, true
		return nil
	})
	if err != nil {
		if committing {
			// The answer of the commit is lost, so the rows can be there. The
			// daily job removes the file if they are not.
			keep = true
		}
		return nil, err
	}
	keep = true
	return asset, nil
}

func removeFolder(ctx context.Context, dir string) {
	if err := os.RemoveAll(dir); err != nil {
		slog.WarnContext(ctx, "cannot remove a temporary folder", "path", dir, "error", err)
	}
}
