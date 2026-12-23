package media

import (
	"strings"
	"testing"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

func TestDetect(t *testing.T) {
	for head, want := range map[string]struct {
		mime   string
		kind   schema.AssetKind
		inline bool
	}{
		"\x89PNG\r\n\x1a\n":                         {"image/png", schema.AssetImage, true},
		"\xff\xd8\xff\xe0":                          {"image/jpeg", schema.AssetImage, true},
		`<svg xmlns="http://www.w3.org/2000/svg"/>`: {"image/svg+xml", schema.AssetImage, true},
		"<!DOCTYPE html><script>":                   {"text/html", schema.AssetFile, false},
		"  <html><body>":                            {"text/html", schema.AssetFile, false},
		"<!-- c --><script>alert(1)":                {"text/html", schema.AssetFile, false},
		`<?xml version="1.0"?><a/>`:                 {"text/xml", schema.AssetFile, false},
		"#EXTM3U\n":                                 {"application/vnd.apple.mpegurl", schema.AssetFile, false},
		"%PDF-1.7\n":                                {"application/pdf", schema.AssetFile, true},
		"plain text":                                {"text/plain", schema.AssetFile, false},
		"\x00\x01\x02":                              {"application/octet-stream", schema.AssetFile, false},
		"\xff\xfb\x90\x64\x00\x00\x00\x00":          {"audio/mpeg", schema.AssetAudio, true},
	} {
		got := detect([]byte(head))
		if got.mime != want.mime || got.kind != want.kind || inline(got.mime) != want.inline {
			t.Errorf("%q: %+v, inline %v", head, got, inline(got.mime))
		}
	}
}

func TestFileNames(t *testing.T) {
	for _, bad := range []string{
		"", " ", ".", "..", "a/b", `a\b`, "a\x00", "a\tb", "a\u202egpj.exe", "\xff", strings.Repeat("a", 201),
	} {
		if _, ok := cleanName(bad); ok {
			t.Errorf("cleanName(%q) accepted it", bad)
		}
	}
	if got, ok := cleanName("  Šuma (1).jpg "); !ok || got != "Šuma (1).jpg" {
		t.Errorf("cleanName = %q, %v", got, ok)
	}
	long := strings.Repeat("š", 200)
	for _, c := range []struct{ name, mime, want string }{
		{"a.JPG", "image/jpeg", "a.JPG"},
		{"a.jpeg", "image/jpeg", "a.jpeg"},
		{"a.png", "image/jpeg", "a.jpg"},
		{"a.html", "image/png", "a.png"},
		{"a.final", "image/png", "a.final.png"},
		{"a", "image/webp", "a.webp"},
		{".htaccess", "image/png", ".htaccess.png"},
		{long, "image/png", strings.Repeat("š", 196) + ".png"},
		{"a.pdf", "image/svg+xml", "a.svg"},
		{"a.md", "text/plain", "a.md"},
		{"a.docx", "application/zip", "a.docx"},
		{"a.html", "text/plain", "a.html.txt"},
		{"a.svg", "text/plain", "a.svg.txt"},
		{"a.png", "text/html", "a.png.html"},
		{"a.jpg", "application/octet-stream", "a.jpg.bin"},
		{"a.exe", "application/pdf", "a.exe.pdf"},
	} {
		got := fitName(c.name, c.mime)
		if got != c.want {
			t.Errorf("fitName(%q, %s) = %q, want %q", c.name, c.mime, got, c.want)
		}
		if _, ok := cleanName(got); !ok {
			t.Errorf("fitName(%q, %s) gives a wrong name %q", c.name, c.mime, got)
		}
	}
}

// The daily job stops only unfinished uploads that have the form of our keys.
func TestOwnKey(t *testing.T) {
	asset, file := uuid.NewV7(), uuid.NewV4()
	for _, name := range []string{original, "w640.webp", "w320.jpg", "w1280.avif"} {
		if key := fileKey("abcdefghij", asset, file, name); !OwnKey(key) {
			t.Errorf("OwnKey(%q) refused it", key)
		}
	}
	key := fileKey("abcdefghij", asset, file, original)
	for _, other := range []string{
		"", "abcdefghij/x", key + "/x", "x/" + key, key + "x", strings.ToUpper(key),
		fileKey("abcdefghij", asset, file, "w640.png"), fileKey("short", asset, file, original),
		assetFolder("abcdefghij", asset) + original,
	} {
		if OwnKey(other) {
			t.Errorf("OwnKey(%q) accepted it", other)
		}
	}
}

// A picture can have the bytes of a PDF in its first kilobyte, for example in a
// comment. A PDF has them there, and no signature of a picture before.
func TestDetectPDFInPicture(t *testing.T) {
	const inside = "\x00\x00\x00\x40 %PDF-1.7 "
	for head, want := range map[string]string{
		"\x89PNG\r\n\x1a\n" + inside:                        "image/png",
		"\xff\xd8\xff\xfe" + inside:                         "image/jpeg",
		"GIF87a" + inside:                                   "image/gif",
		"GIF89a" + inside:                                   "image/gif",
		"RIFF\x40\x00\x00\x00WEBPVP8 " + inside:             "image/webp",
		"\x00\x00\x00\x1cftypavif\x00\x00\x00\x00" + inside: "image/avif",
		"\x00\x00\x00\x1cftypavis\x00\x00\x00\x00" + inside: "image/avif",
		"%PDF-1.7\n":                                        "application/pdf",
		// Viewers also accept some bytes before the start.
		"\xef\xbb\xbf\r\n%PDF-1.7\n":                "application/pdf",
		strings.Repeat(" ", 1100) + "%PDF-1.7\n":    "text/plain",
		strings.Repeat("\x00", 1100) + "%PDF-1.7\n": "application/octet-stream",
	} {
		if got := detect([]byte(head)).mime; got != want {
			t.Errorf("%q: %s, want %s", head[:min(len(head), 40)], got, want)
		}
	}
}
