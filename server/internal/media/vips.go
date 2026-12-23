// The program vips reads and resizes the pictures. It runs in its own process
// with limits and with only the rights that it needs (package isolate),
// because the pictures can be hostile.

package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dusansimic/cmsy/server/internal/isolate"
)

const (
	// maxPixels is the largest picture that is accepted.
	maxPixels = 100_000_000
	// vipsTimeout is the longest run of one program.
	vipsTimeout = 20 * time.Second
	// The limits of one process. The largest picture needs about 1.3 GB of
	// address space.
	memoryLimit = 3 << 30
	fileLimit   = 1 << 30
	outputLimit = 8 << 10
)

// The programs that the package needs.
var programs = []string{"vipsthumbnail", "vipsheader"}

// CheckTools returns an error if a program for the pictures is missing or does
// not run. It warns if the system cannot isolate the programs fully.
func CheckTools(ctx context.Context) error {
	for _, name := range programs {
		if _, err := exec.LookPath(name); err != nil {
			return fmt.Errorf("the program %s is missing, it is necessary for pictures: %w", name, err)
		}
	}
	if missing := isolate.Missing(); missing != "" {
		slog.WarnContext(ctx, "the programs for pictures run with less isolation", "reason", missing)
	}
	dir, err := os.MkdirTemp("", "cmsy-check-*")
	if err != nil {
		return fmt.Errorf("make a temporary folder: %w", err)
	}
	defer removeFolder(ctx, dir)
	// It also shows that the isolation allows what the program needs.
	if _, _, err := run(ctx, dir, "vipsheader", "--version"); err != nil {
		return fmt.Errorf("the program vipsheader does not run: %w", err)
	}
	return nil
}

var (
	errBrokenImage   = errors.New("the picture is damaged")
	errTooManyPixels = errors.New("the picture has too many pixels")
)

// head keeps the first bytes that are written to it.
type head struct{ bytes.Buffer }

func (h *head) Write(p []byte) (int, error) {
	if room := outputLimit - h.Len(); room > 0 {
		h.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// processError means that the program ran and did not accept the picture.
type processError struct{ output string }

func (e processError) Error() string { return "vips: " + e.output }

// run runs a program of vips in the folder dir. The environment has only what
// vips needs, so it has no secret of the server.
func run(ctx context.Context, dir, program string, args ...string) (stdout, stderr string, err error) {
	path, err := exec.LookPath(program)
	if err != nil {
		return "", "", err
	}
	limited, cancel := context.WithTimeout(ctx, vipsTimeout)
	defer cancel()
	// The program and the arguments come from this package. No text of a user
	// is in them.
	cmd := isolate.Command(limited, isolate.Run{
		Path: path, Args: args, Dir: dir,
		Env: []string{
			// No loaders that are not safe for hostile files.
			"VIPS_BLOCK_UNTRUSTED=1",
			"VIPS_CONCURRENCY=2",
			"MALLOC_ARENA_MAX=2",
			"TMPDIR=" + dir,
		},
		Limits: isolate.Limits{
			Memory: memoryLimit, File: fileLimit, CPU: uint64(2 * vipsTimeout / time.Second),
		},
	})
	var out, problems head
	cmd.Stdout, cmd.Stderr = &out, &problems
	cmd.WaitDelay = time.Second

	err = cmd.Run()
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	output := strings.TrimSpace(problems.String())
	if isolate.SetupFailed(err) {
		return "", "", fmt.Errorf("start %s: %s", program, output)
	}
	if _, exited := errors.AsType[*exec.ExitError](err); exited || limited.Err() != nil {
		return "", "", processError{output + " (" + err.Error() + ")"}
	}
	if err != nil {
		return "", "", fmt.Errorf("run %s: %w", program, err)
	}
	return out.String(), problems.String(), nil
}

// readSmall reads the small picture. A longer file than a placeholder is cut,
// which makes it too long for one.
func readSmall(dir, name string) (data []byte, err error) {
	file, _, err := isolate.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	return io.ReadAll(io.LimitReader(file, maxPlaceholder))
}

// picture is what the server knows about a raster picture.
type picture struct {
	// width and height are after the rotation of the camera.
	width, height int
	animated      bool
	placeholder   string
}

var headerLine = regexp.MustCompile(`^in: ([0-9]+)x([0-9]+) [a-z]+, [0-9]+ bands?, [a-z0-9-]+, ([a-z0-9]+)`)

// Messages of a loader for a file that ends too early or has damaged data.
// vips gives only a warning for them. The last ones are from the PNG loader of
// the Debian version.
var truncated = []string{
	"premature end", "not enough data", "truncated", "unexpected end", "read error",
	"end of stream", "too short", "stream error", "zlib error",
}

// headerNumber reads one number of the header. 0 means that there is none.
func headerNumber(ctx context.Context, dir, name string) (int, error) {
	out, _, err := run(ctx, dir, "vipsheader", "-f", name, "in")
	if _, failed := errors.AsType[processError](err); failed {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// A value that is not a number is 0, which means none.
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n, nil
}

// inspect checks the raster picture in the file "in" of the folder dir. The
// size comes from the header, before the pixels are read. turn waits until a
// picture of this size can be processed.
func inspect(ctx context.Context, dir string, t fileType, turn turnFunc) (picture, error) {
	p, err := readPicture(ctx, dir, t, turn)
	if _, failed := errors.AsType[processError](err); failed {
		err = fmt.Errorf("%w: %w", errBrokenImage, err)
	}
	return p, err
}

// turnFunc is pictureQueue.upload.
type turnFunc func(ctx context.Context, pixels int64) (release func(), err error)

func readPicture(ctx context.Context, dir string, t fileType, turn turnFunc) (picture, error) {
	p, err := readHeader(ctx, dir, t, turn)
	if err != nil {
		return p, err
	}
	// Only the placeholder reads all pixels, so it needs a turn for them.
	release, err := turn(ctx, int64(p.width)*int64(p.height))
	if err != nil {
		return p, err
	}
	defer release()
	p.placeholder, err = placeholder(ctx, dir)
	return p, err
}

// readHeader reads the size of the picture, which needs little memory.
func readHeader(ctx context.Context, dir string, t fileType, turn turnFunc) (p picture, err error) {
	release, err := turn(ctx, 0)
	if err != nil {
		return p, err
	}
	defer release()
	out, _, err := run(ctx, dir, "vipsheader", "in")
	if err != nil {
		return p, err
	}
	m := headerLine.FindStringSubmatch(out)
	if m == nil || !slices.Contains(loaders[t.mime], m[3]) {
		return p, errBrokenImage
	}
	p.width, err = strconv.Atoi(m[1])
	if err != nil {
		return p, errTooManyPixels
	}
	p.height, err = strconv.Atoi(m[2])
	if err != nil {
		return p, errTooManyPixels
	}
	switch {
	case p.width < 1 || p.height < 1:
		return p, errBrokenImage
	case p.width > maxPixels/p.height:
		return p, errTooManyPixels
	}
	orientation, err := headerNumber(ctx, dir, "orientation")
	if err != nil {
		return p, err
	}
	// 5 to 8 turn the picture by 90 degrees.
	if orientation >= 5 && orientation <= 8 {
		p.width, p.height = p.height, p.width
	}
	pages, err := headerNumber(ctx, dir, "n-pages")
	if err != nil {
		return p, err
	}
	p.animated = pages > 1 || t.mime == "image/apng"
	return p, nil
}

// maxPlaceholder is the largest length of the data: address.
const maxPlaceholder = 500

// placeholder makes the very small picture. It reads all pixels, so it also
// finds damaged data.
func placeholder(ctx context.Context, dir string) (string, error) {
	for _, quality := range []string{"40", "10"} {
		_, problems, err := run(ctx, dir, "vipsthumbnail", "in[fail_on=error]", "--size", "16x64>",
			"-o", "small.webp[Q="+quality+",keep=none]", "--export-profile", "srgb")
		if err != nil {
			return "", err
		}
		problems = strings.ToLower(problems)
		if slices.ContainsFunc(truncated, func(s string) bool { return strings.Contains(problems, s) }) {
			return "", errBrokenImage
		}
		data, err := readSmall(dir, "small.webp")
		if err != nil {
			return "", fmt.Errorf("read the small picture: %w", err)
		}
		// Some versions end without an error and write nothing.
		if len(data) == 0 {
			return "", errBrokenImage
		}
		address := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(data)
		if len(address) < maxPlaceholder {
			return address, nil
		}
	}
	return "", nil
}
