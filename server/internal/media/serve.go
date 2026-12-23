// The public address of the files. It reads no cookie.

package media

import (
	"context"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/storage"
)

const (
	// An address with a version never gives another file.
	cacheForever = "public, max-age=31536000, immutable"
	// contentPolicy stops scripts and requests of a file that the browser shows.
	contentPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	// mediaPolicy is for video and audio. A browser shows such a file in its own
	// page, which loads the file again. Without these two additions Chrome does
	// not play it. Scripts stay off.
	mediaPolicy = "default-src 'none'; media-src 'self'; style-src 'unsafe-inline'; sandbox allow-same-origin"
	// sendIdle is the longest wait for a client to take more data.
	sendIdle = 2 * time.Minute
)

// serve gives a file of a version, or a resized picture of it.
func (l *Library) serve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tenant, err := l.db.TenantByKey(ctx, r.PathValue("tenant"))
	if errors.Is(err, db.ErrTenantNotFound) || err == nil && !tenant.Online {
		missing(w)
		return
	}
	if err != nil {
		fail(ctx, w, err)
		return
	}
	id, err := uuid.Parse(r.PathValue("asset"))
	// One form of each address.
	if err != nil || id.String() != r.PathValue("asset") {
		missing(w)
		return
	}
	number, _, _ := strings.Cut(r.PathValue("version"), "-")
	version, err := strconv.ParseInt(number, 10, 32)
	if err != nil || version < 1 || strconv.FormatInt(version, 10) != number {
		missing(w)
		return
	}
	var file tenantdb.GetAssetFileRow
	// The transaction ends before the file is sent.
	err = l.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
		file, err = tenantdb.New(tx).GetAssetFile(ctx, tenantdb.GetAssetFileParams{
			AssetID: id, Version: int32(version), //nolint:gosec // checked above
		})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, db.ErrTenantNotFound) || errors.Is(err, db.ErrTenantOffline) {
		missing(w)
		return
	}
	if err != nil {
		fail(ctx, w, err)
		return
	}
	// An address with another file ID is from a database that was restored.
	if r.PathValue("version") != versionPart(int32(version), file.FileID) {
		missing(w)
		return
	}
	if r.PathValue("name") != file.FileName {
		// The name of the newest version can change.
		target := assetURL(tenant.Key, id, int32(version), file.FileID, file.FileName)
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		w.Header().Set("Cache-Control", "no-cache")
		// The target starts with "/media/" and a checked tenant key.
		http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // see above
		return
	}
	size, err := resizeParams(r.URL.Query())
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	key := fileKey(tenant.Key, id, file.FileID, original)
	if size == nil || !file.Resizable {
		l.send(w, r, key, file.MimeType, file.FileName)
		return
	}
	size.width = effectiveWidth(size.width, int(file.Width))
	l.sendResized(w, r, tenant, id, file, *size)
}

// assetURL is the address of one version of a file, without the host.
func assetURL(tenantKey string, asset uuid.UUID, version int32, file uuid.UUID, name string) string {
	return "/media/" + tenantKey + "/" + asset.String() + "/" + versionPart(version, file) + "/" + url.PathEscape(name)
}

// versionPart names one version in the address. After a restore of an older
// database, a version number is used again. The start of the random file ID
// keeps the address new, so a cache never gives another file.
func versionPart(version int32, file uuid.UUID) string {
	return strconv.Itoa(int(version)) + "-" + file.String()[:8]
}

// send sends the object with the key. It answers requests for a part of it.
func (l *Library) send(w http.ResponseWriter, r *http.Request, key, mimeType, name string) {
	object, err := l.storage.Open(r.Context(), key)
	if errors.Is(err, storage.ErrNotFound) {
		slog.ErrorContext(r.Context(), "a file is missing in the storage", "key", key)
		missing(w)
		return
	}
	if err != nil {
		fail(r.Context(), w, err)
		return
	}
	l.sendObject(w, r, object, mimeType, name)
}

func (l *Library) sendObject(w http.ResponseWriter, r *http.Request, object *storage.Reader, mimeType, name string) {
	defer func() {
		if err := object.Close(); err != nil {
			slog.DebugContext(r.Context(), "close a file of the storage", "error", err)
		}
	}()
	disposition := "attachment"
	if inline(mimeType) {
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", mimeType)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	policy := contentPolicy
	if kind := kindOf(mimeType); kind == schema.AssetVideo || kind == schema.AssetAudio {
		policy = mediaPolicy
	}
	h.Set("Content-Security-Policy", policy)
	h.Set("X-Content-Type-Options", "nosniff")
	// A website can show a file, for example a PDF, in a frame. A file has no
	// actions that a hidden frame could trick a user into. All other addresses
	// refuse frames.
	h.Del("X-Frame-Options")
	// A file with the policy "sandbox" has an origin of its own, so this header
	// protects nothing. With both headers, WebKit can crash when the user leaves
	// the file.
	h.Del("Cross-Origin-Opener-Policy")
	// A website on another address shows the file.
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Cache-Control", cacheForever)
	h.Set("ETag", `"`+strings.Trim(object.ETag, `"`)+`"`)
	// Many parts in one request would need many requests to the storage. A
	// browser asks for one part.
	if strings.Contains(r.Header.Get("Range"), ",") {
		r.Header.Del("Range")
	}
	http.ServeContent(&movingDeadline{ResponseWriter: w, controller: http.NewResponseController(w)},
		r, "", object.Modified, object)
}

// movingDeadline moves the time limit of the answer while data flows, so that a
// large file also reaches a slow client.
type movingDeadline struct {
	http.ResponseWriter
	controller *http.ResponseController
}

func (w *movingDeadline) Write(p []byte) (int, error) {
	if err := w.controller.SetWriteDeadline(time.Now().Add(sendIdle)); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(p)
}

// missing answers for an address without a file. The asset can come back, for
// example after a restore, so no cache keeps the answer.
func missing(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "not found", http.StatusNotFound)
}

func fail(ctx context.Context, w http.ResponseWriter, err error) {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case ctx.Err() != nil:
		return
	case errors.Is(err, errBusy), errors.Is(err, db.ErrTenantBusy):
		w.Header().Set("Retry-After", "5")
		http.Error(w, "the server is busy, try again", http.StatusServiceUnavailable)
	default:
		slog.ErrorContext(ctx, "cannot send a file", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

// resizeParams reads ?w= and &format=. It gives nil without them.
func resizeParams(query url.Values) (*resize, error) {
	width, format := query["w"], query["format"]
	switch {
	case len(width) == 0 && len(format) == 0:
		return nil, nil
	case len(width) != 1 || len(format) > 1:
		return nil, errors.New("give w one time, and format at most one time")
	}
	n, err := strconv.Atoi(width[0])
	if err != nil || !slices.Contains(widths, n) || strconv.Itoa(n) != width[0] {
		return nil, errors.New("w must be 320, 640, 960, 1280, 1920 or 2560")
	}
	out := &resize{width: n, format: "webp"}
	if len(format) == 1 {
		out.format = format[0]
	}
	if _, ok := formats[out.format]; !ok {
		return nil, errors.New("format must be webp, avif or jpeg")
	}
	return out, nil
}
