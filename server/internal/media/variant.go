// The resized pictures. Each is made at its first request and then stays in S3.

package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/isolate"
	"github.com/dusansimic/cmsy/server/internal/storage"
)

// widths are the only widths, so that nobody can make the server store any
// number of pictures.
var widths = []int{320, 640, 960, 1280, 1920, 2560}

type format struct {
	mime, extension string
	// options are the options of the saver of vips. keep=none removes all
	// metadata, for example the place where a photo was made.
	options string
	// maxHeight is the limit of the format.
	maxHeight int
}

// The qualities look alike. The effort of AVIF keeps a picture of 1920 pixels
// below one second.
var formats = map[string]format{
	"webp": {"image/webp", ".webp", "Q=80,effort=4,keep=none", 16383},
	"avif": {"image/avif", ".avif", "Q=55,effort=2,bitdepth=8,keep=none", 16383},
	// JPEG has no transparency, so it gets white.
	"jpeg": {"image/jpeg", ".jpg", "Q=82,optimize_coding,keep=none,background=255", 65500},
}

// resize is a request for a smaller picture.
type resize struct {
	width  int
	format string
}

// effectiveWidth is the width of the stored picture. Widths above the width of
// the original give the same picture, which is not larger than the original.
func effectiveWidth(requested, original int) int {
	if original < 1 || requested <= original {
		return requested
	}
	i := slices.IndexFunc(widths, func(w int) bool { return w >= original })
	if i < 0 {
		return requested
	}
	return widths[i]
}

const (
	// resizeTimeout is the longest time to make one picture.
	resizeTimeout = time.Minute
	// failureTime is how long a picture that did not work is not tried again.
	failureTime = time.Minute
	maxFailures = 1000
)

// failures remembers pictures that vips cannot make, so that requests for them
// do not use the processor again and again.
type failures struct {
	mu   sync.Mutex
	keys map[string]time.Time
}

func (f *failures) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Since(f.keys[key]) < failureTime
}

func (f *failures) add(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil || len(f.keys) >= maxFailures {
		f.keys = map[string]time.Time{}
	}
	f.keys[key] = time.Now()
}

var errCannotResize = errors.New("the picture cannot be resized")

func (l *Library) sendResized(
	w http.ResponseWriter, r *http.Request, tenant db.Tenant, asset uuid.UUID, file tenantdb.GetAssetFileRow,
	size resize,
) {
	ctx := r.Context()
	f := formats[size.format]
	key := fileKey(tenant.Key, asset, file.FileID, "w"+strconv.Itoa(size.width)+f.extension)
	name := strings.TrimSuffix(file.FileName, path.Ext(file.FileName)) + f.extension
	object, err := l.storage.Open(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		source := fileKey(tenant.Key, asset, file.FileID, original)
		pixels := int64(file.Width) * int64(file.Height)
		err = errCannotResize
		if !l.failed.has(key) {
			err = l.resizing.do(ctx, key,
				func(ctx context.Context) (func(), error) { return l.pictures.request(ctx, tenant.ID, pixels) },
				func(ctx context.Context) error {
					ctx, cancel := context.WithTimeout(ctx, resizeTimeout)
					defer cancel()
					return l.makeResized(ctx, source, key, size.width, f)
				})
		}
		// The wait can be longer than the time limit of the server.
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(sendIdle)); err != nil {
			slog.DebugContext(ctx, "set the time limit of the answer", "error", err)
		}
		if err == nil {
			object, err = l.storage.Open(ctx, key)
		}
	}
	if errors.Is(err, errCannotResize) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		fail(ctx, w, err)
		return
	}
	l.sendObject(w, r, object, f.mime, name)
}

// makeResized stores the picture source with the width as key. The caller has a
// turn of the queue.
func (l *Library) makeResized(ctx context.Context, source, key string, width int, f format) error {
	// Another run can have made it just now.
	if _, err := l.storage.Stat(ctx, key); !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	dir, err := os.MkdirTemp("", "cmsy-resize-*")
	if err != nil {
		return fmt.Errorf("make a temporary folder: %w", err)
	}
	defer removeFolder(ctx, dir)
	if err := l.download(ctx, source, filepath.Join(dir, "in")); err != nil {
		return err
	}
	out, err := resizeFile(ctx, dir, width, f)
	if _, failed := errors.AsType[processError](err); failed {
		l.failed.add(key)
		slog.WarnContext(ctx, "cannot resize a picture", "key", key, "error", err)
		return errCannotResize
	}
	if err != nil {
		return err
	}
	result, size, err := isolate.Open(filepath.Join(dir, out))
	if err != nil {
		return fmt.Errorf("read the resized picture: %w", err)
	}
	defer func() { _ = result.Close() }()
	// An empty file is never stored, because it would stay for ever.
	if size == 0 {
		l.failed.add(key)
		return errCannotResize
	}
	return l.storage.Put(ctx, key, result, size, f.mime)
}

// resizeFile makes a smaller picture of the file "in" of the folder dir. It
// gives the name of the new file.
func resizeFile(ctx context.Context, dir string, width int, f format) (string, error) {
	out := "out" + f.extension
	_, _, err := run(ctx, dir, "vipsthumbnail", "in",
		"--size", strconv.Itoa(width)+"x"+strconv.Itoa(f.maxHeight)+">",
		"-o", out+"["+f.options+"]", "--export-profile", "srgb")
	return out, err
}

func (l *Library) download(ctx context.Context, key, file string) (err error) {
	object, err := l.storage.Open(ctx, key)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, object.Close()) }()
	out, err := os.Create(file) //nolint:gosec // a fixed name in our folder
	if err != nil {
		return fmt.Errorf("make a temporary file: %w", err)
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := io.Copy(out, object); err != nil {
		return fmt.Errorf("copy the file: %w", err)
	}
	return nil
}
