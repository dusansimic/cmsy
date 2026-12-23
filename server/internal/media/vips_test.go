package media

// These tests run the programs of vips in the isolation. They run with the vips
// of the development tools, and with the one of the image ("mise run
// test:image"): the versions differ, and the check for damaged pictures reads
// the texts of vips.

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

// needVips skips the test on a computer without vips. In the image vips must be
// there.
func needVips(t *testing.T) {
	t.Helper()
	for _, name := range programs {
		if _, err := exec.LookPath(name); err != nil {
			if os.Getenv("CMSY_TEST_IMAGE") != "" {
				t.Fatal(err)
			}
			t.Skip("no " + name)
		}
	}
}

// folderWith gives a new folder with the data in the file "in".
func folderWith(t *testing.T, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "in"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// converted is the picture in another format, made by vips.
func converted(t *testing.T, data []byte, name string) []byte {
	t.Helper()
	dir := folderWith(t, data)
	if _, _, err := run(context.Background(), dir, "vipsthumbnail", "in", "--size", "4000x4000>", "-o", name); err != nil {
		t.Fatalf("make %s: %v", name, err)
	}
	file, _, _ := strings.Cut(name, "[")
	out, err := os.ReadFile(filepath.Join(dir, file)) //nolint:gosec // our file
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// goodPictures are pictures of each format that vips reads.
func goodPictures(t *testing.T) map[string][]byte {
	t.Helper()
	seeThrough := image.NewNRGBA(image.Rect(0, 0, 500, 300))
	for y := range 300 {
		for x := range 250 {
			seeThrough.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 90, A: 200})
		}
	}
	png := testfiles.PNG(t, testfiles.Noise(600, 400))
	return map[string][]byte{
		"jpeg":            testfiles.JPEG(t, 600, 400),
		"turned jpeg":     testfiles.Photo(t, 600, 400),
		"progressive":     converted(t, png, "out.jpg[interlace]"),
		"grey jpeg":       converted(t, png, "out.jpg[Q=50]"),
		"png":             png,
		"transparent png": testfiles.PNG(t, seeThrough),
		"interlaced png":  converted(t, png, "out.png[interlace]"),
		"webp":            converted(t, png, "out.webp"),
		"lossless webp":   converted(t, png, "out.webp[lossless]"),
		"avif":            converted(t, png, "out.avif[bitdepth=8]"),
		"gif":             testfiles.GIF(t, 1),
		"animated gif":    testfiles.GIF(t, 100),
	}
}

func TestPictures(t *testing.T) {
	needVips(t)
	ctx := context.Background()
	for name, data := range goodPictures(t) {
		t.Run(name, func(t *testing.T) {
			kind := detect(data[:min(len(data), sniffLength)])
			dir := folderWith(t, data)
			// The turns say how many pixels the work reads.
			var pixels []int64
			q := newPictureQueue()
			p, err := inspect(ctx, dir, kind, func(ctx context.Context, n int64) (func(), error) {
				pixels = append(pixels, n)
				return q.upload(ctx, n)
			})
			if err != nil {
				t.Fatalf("%s: %v", kind.mime, err)
			}
			if want := []int64{0, int64(p.width) * int64(p.height)}; !slices.Equal(pixels, want) || q.running != 0 {
				t.Errorf("turns for %v pixels, want %v, %d still run", pixels, want, q.running)
			}
			if p.width < 1 || p.height < 1 || p.placeholder == "" || p.animated != (name == "animated gif") {
				t.Errorf("%dx%d animated=%v placeholder=%d", p.width, p.height, p.animated, len(p.placeholder))
			}
			if name == "turned jpeg" && (p.width != 400 || p.height != 600) {
				t.Errorf("the rotation: %dx%d", p.width, p.height)
			}
			if p.animated {
				return
			}
			for format, f := range formats {
				out, err := resizeFile(ctx, dir, 320, f)
				if err != nil {
					t.Fatalf("%s: %v", format, err)
				}
				small, err := os.ReadFile(filepath.Join(dir, out)) //nolint:gosec // our file
				if err != nil {
					t.Fatal(err)
				}
				if got := detect(small[:min(len(small), sniffLength)]).mime; got != f.mime {
					t.Errorf("%s gives %s", format, got)
				}
			}
		})
	}
}

func TestDamagedPictures(t *testing.T) {
	needVips(t)
	good := goodPictures(t)
	type damaged struct {
		data []byte
		want error
	}
	cases := map[string]damaged{
		"bomb":         {testfiles.Bomb(t, 20000, 20000, 20000), errTooManyPixels},
		"huge header":  {testfiles.Bomb(t, 100000, 100000, 1), errTooManyPixels},
		"wide header":  {testfiles.Bomb(t, 0x7fffffff, 0x7fffffff, 0), errBrokenImage},
		"false size":   {testfiles.WithSize(t, good["jpeg"], 65000, 65000), errTooManyPixels},
		"longer jpeg":  {testfiles.WithSize(t, good["jpeg"], 4000, 3000), errBrokenImage},
		"missing rows": {testfiles.Bomb(t, 5000, 5000, 10), errBrokenImage},
		"polyglot gif": {[]byte("GIF89a<!DOCTYPE html><script>alert(1)</script>"), errBrokenImage},
		"cut gif":      {testfiles.GIF(t, 100)[:200], errBrokenImage},
		"only png":     {[]byte("\x89PNG\r\n\x1a\n"), errBrokenImage},
		"only jpeg":    {[]byte("\xff\xd8\xff"), errBrokenImage},
		"only webp":    {[]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), errBrokenImage},
		"only avif":    {[]byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00avifmif1"), errBrokenImage},
	}
	// Each format, cut in the middle and near the end. Of an animation only the
	// first frame is read, so a cut after it is not found.
	for name, data := range good {
		if name == "gif" || name == "animated gif" {
			continue
		}
		cases[name+", half"] = damaged{data[:len(data)/2], errBrokenImage}
		cases[name+", most"] = damaged{data[:len(data)*9/10], errBrokenImage}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := inspect(context.Background(), folderWith(t, tc.data), detect(tc.data[:min(len(tc.data), sniffLength)]),
				newPictureQueue().upload)
			if !errors.Is(err, tc.want) {
				t.Errorf("%v, want %v", err, tc.want)
			}
		})
	}
}
