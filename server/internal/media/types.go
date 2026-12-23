package media

import (
	"bytes"
	"mime"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// sniffLength is how many bytes at the start of a file give its type.
const sniffLength = 4096

// The pictures that the browser shows. SVG is not for vips.
const svg = "image/svg+xml"

// loaders are the loaders of vips that can read a picture of each type. A file
// that vips reads with another loader is damaged or has a false start.
var loaders = map[string][]string{
	"image/jpeg": {"jpegload", "uhdrload"},
	"image/png":  {"pngload"},
	"image/apng": {"pngload"},
	"image/webp": {"webpload"},
	"image/gif":  {"gifload"},
	"image/avif": {"heifload"},
}

// fileType is what the content of a file says. The name and the headers of a
// request never give the type.
type fileType struct {
	mime string
	kind schema.AssetKind
}

// raster tells if vips reads the file.
func (t fileType) raster() bool { return loaders[t.mime] != nil }

// pdfSignature starts a PDF. Viewers accept it at any place in the first
// kilobyte, and the detector looks there too.
var pdfSignature = []byte("%PDF-")

// rasterStart tells if the file starts with the signature of a raster picture.
func rasterStart(head []byte) bool {
	at := func(offset int, signature string) bool {
		return len(head) >= offset && bytes.HasPrefix(head[offset:], []byte(signature))
	}
	return at(0, "\x89PNG\r\n\x1a\n") || at(0, "\xff\xd8\xff") || at(0, "GIF87a") || at(0, "GIF89a") ||
		at(0, "RIFF") && at(8, "WEBP") || at(4, "ftypavif") || at(4, "ftypavis")
}

// detect reads the type from the start of a file.
func detect(head []byte) fileType {
	// A picture can have the bytes of a PDF in its data, for example in a
	// comment of a photo. Its own signature at the start counts more.
	if rasterStart(head) {
		head = bytes.ReplaceAll(head, pdfSignature, make([]byte, len(pdfSignature)))
	}
	name, _, err := mime.ParseMediaType(mimetype.Detect(head).String())
	if err != nil {
		name = "application/octet-stream"
	}
	return fileType{mime: name, kind: kindOf(name)}
}

func kindOf(name string) schema.AssetKind {
	switch {
	case name == svg || loaders[name] != nil:
		return schema.AssetImage
	// A playlist is a text with addresses.
	case strings.Contains(name, "mpegurl"):
		return schema.AssetFile
	case strings.HasPrefix(name, "video/"):
		return schema.AssetVideo
	case strings.HasPrefix(name, "audio/"):
		return schema.AssetAudio
	default:
		return schema.AssetFile
	}
}

// inline tells if the browser can show the file. All other files are downloads,
// so that a file such as HTML never runs on the address of cmsy.
func inline(name string) bool {
	return kindOf(name) != schema.AssetFile || name == "application/pdf"
}

// extensions are the endings of the names of the files that the browser shows.
// The first is the usual one.
var extensions = map[string][]string{
	"image/jpeg":       {".jpg", ".jpeg", ".jfif", ".jpe"},
	"image/png":        {".png"},
	"image/apng":       {".png", ".apng"},
	"image/webp":       {".webp"},
	"image/avif":       {".avif"},
	"image/gif":        {".gif"},
	svg:                {".svg"},
	"application/pdf":  {".pdf"},
	"video/mp4":        {".mp4", ".m4v"},
	"video/quicktime":  {".mov", ".qt"},
	"video/webm":       {".webm"},
	"video/x-matroska": {".mkv"},
	"video/ogg":        {".ogv", ".ogg"},
	"audio/mpeg":       {".mp3"},
	"audio/mp4":        {".m4a", ".mp4"},
	"audio/x-m4a":      {".m4a", ".mp4"},
	"audio/ogg":        {".ogg", ".oga", ".opus"},
	"audio/wav":        {".wav"},
	"audio/flac":       {".flac"},
}

// active are the endings of files that a browser runs when a user opens them
// from the disk.
var active = []string{".html", ".htm", ".xhtml", ".xht", ".shtml", ".svg", ".svgz", ".xml", ".xsl", ".js", ".mjs"}

// knownExtension tells if the ending belongs to a type, so that a false ending
// is replaced and not kept.
func knownExtension(ext string) bool {
	for _, list := range extensions {
		if slices.Contains(list, ext) {
			return true
		}
	}
	return slices.Contains(active, ext) || ext == ".bin" || ext == ".txt"
}

const maxNameLength = 200

// cleanName checks a file name. It never has a folder.
func cleanName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || name == "" || name == "." || name == ".." ||
		utf8.RuneCountInString(name) > maxNameLength {
		return "", false
	}
	bad := func(r rune) bool {
		// The controls of the text direction can show a false ending.
		return r == '/' || r == '\\' || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}
	if strings.ContainsFunc(name, bad) {
		return "", false
	}
	return name, true
}

// fitName gives the name an ending that agrees with the type of the content.
func fitName(name, mimeType string) string {
	ext := path.Ext(name)
	lower := strings.ToLower(ext)
	usual := ""
	if m := mimetype.Lookup(mimeType); m != nil {
		usual = m.Extension()
	}
	allowed := extensions[mimeType]
	switch {
	case inline(mimeType):
		if len(allowed) == 0 {
			allowed = []string{usual}
		}
		if slices.Contains(allowed, lower) || allowed[0] == "" {
			return name
		}
		return withExtension(name, ext, allowed[0], knownExtension(lower))
	case lower == usual || !slices.Contains(active, lower) && !shownExtension(lower):
		// For other files the content says less than the name, for example for
		// a Markdown text or a file of an office program.
		return name
	default:
		switch {
		case usual != "":
		case strings.HasPrefix(mimeType, "text/"):
			usual = ".txt"
		default:
			usual = ".bin"
		}
		return withExtension(name, ext, usual, false)
	}
}

func shownExtension(ext string) bool {
	for _, list := range extensions {
		if slices.Contains(list, ext) {
			return true
		}
	}
	return false
}

// withExtension adds the ending, or replaces the old one.
func withExtension(name, old, ext string, replace bool) string {
	base := name
	if replace && len(old) < len(name) {
		base = strings.TrimSuffix(name, old)
	}
	runes := []rune(base)
	if room := maxNameLength - utf8.RuneCountInString(ext); len(runes) > room {
		runes = runes[:room]
	}
	return string(runes) + ext
}
