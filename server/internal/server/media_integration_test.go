//go:build integration

package server

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

// keyOf returns the key of the tenant from the address of an asset.
func keyOf(t testing.TB, a *cmsyv1.Asset) string {
	t.Helper()
	parts := strings.Split(a.GetUrl(), "/")
	if len(parts) != 6 || parts[1] != "media" {
		t.Fatalf("the address %q has another form", a.GetUrl())
	}
	return parts[2]
}

func wantHeaders(t testing.TB, res fetched, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got := res.header.Get(name); got != value {
			t.Errorf("%s is %q, want %q", name, got, value)
		}
	}
}

const (
	forever = "public, max-age=31536000, immutable"
	sandbox = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
)

func TestMediaUploadAndServe(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	original := testfiles.Photo(t, 800, 600)
	asset := c.writer.upload(t, "My photo čć.jpg", original)

	if asset.GetWidth() != 600 || asset.GetHeight() != 800 {
		t.Errorf("size %dx%d, want the size after the rotation", asset.GetWidth(), asset.GetHeight())
	}
	if asset.GetKind() != cmsyv1.AssetKind_ASSET_KIND_IMAGE || asset.GetMimeType() != "image/jpeg" ||
		!asset.GetResizable() || !asset.GetMine() || !asset.GetCanChange() || asset.GetInUse() ||
		asset.GetVersion() != 1 || asset.GetSize() != int64(len(original)) || asset.GetCreatedByName() != "Person" {
		t.Errorf("asset: %v", asset)
	}
	if p := asset.GetPlaceholder(); !strings.HasPrefix(p, "data:image/webp;base64,") || len(p) >= 500 {
		t.Errorf("placeholder: %q", p)
	}
	key := keyOf(t, asset)
	start := a.owner(t, "SELECT left(file_id::text, 8) FROM t_"+key+".asset_versions WHERE asset_id = $1::text::uuid",
		asset.GetId())[0]
	equal(t, "version of the file ID", a.owner(t, "SELECT uuid_extract_version(file_id)::text FROM t_"+key+
		".asset_versions WHERE asset_id = $1::text::uuid", asset.GetId()), []string{"4"})
	if want := "/media/" + key + "/" + asset.GetId() + "/1-" + start + "/" + url.PathEscape("My photo čć.jpg"); asset.GetUrl() != want {
		t.Errorf("url %q, want %q", asset.GetUrl(), want)
	}

	t.Run("original", func(t *testing.T) {
		res := a.get(t, asset.GetUrl())
		if res.status != http.StatusOK || !bytes.Equal(res.body, original) {
			t.Fatalf("status %d, %d bytes", res.status, len(res.body))
		}
		wantHeaders(t, res, map[string]string{
			"Content-Type": "image/jpeg", "Cache-Control": forever, "X-Content-Type-Options": "nosniff",
			"Content-Security-Policy": sandbox, "Cross-Origin-Resource-Policy": "cross-origin",
			"Set-Cookie": "", "Accept-Ranges": "bytes", "X-Frame-Options": "", "Cross-Origin-Opener-Policy": "",
		})
		// Only a file can be in a frame.
		for _, path := range []string{"/", "/media/a/b", "/upload/a", asset.GetUrl() + "x"} {
			wantHeaders(t, a.get(t, path), map[string]string{
				"X-Frame-Options": "DENY", "Cross-Origin-Opener-Policy": "same-origin",
			})
		}
		if d := res.header.Get("Content-Disposition"); !strings.HasPrefix(d, "inline;") {
			t.Errorf("Content-Disposition is %q", d)
		}
		etag := res.header.Get("ETag")
		if len(etag) < 3 {
			t.Fatalf("ETag is %q", etag)
		}
		if res := a.get(t, asset.GetUrl(), "If-None-Match", etag); res.status != http.StatusNotModified {
			t.Errorf("If-None-Match: %d", res.status)
		}
		head := a.fetch(t, http.MethodHead, asset.GetUrl())
		if head.status != http.StatusOK || len(head.body) != 0 ||
			head.header.Get("Content-Length") != strconv.Itoa(len(original)) {
			t.Errorf("HEAD: %d, %v", head.status, head.header)
		}
		part := a.get(t, asset.GetUrl(), "Range", "bytes=10-19")
		if part.status != http.StatusPartialContent || !bytes.Equal(part.body, original[10:20]) {
			t.Errorf("range: %d, %x", part.status, part.body)
		}
		end := a.get(t, asset.GetUrl(), "Range", "bytes=-5")
		if end.status != http.StatusPartialContent || !bytes.Equal(end.body, original[len(original)-5:]) {
			t.Errorf("suffix range: %d, %x", end.status, end.body)
		}
		many := a.get(t, asset.GetUrl(), "Range", "bytes=0-1,4-5")
		if many.status != http.StatusOK || !bytes.Equal(many.body, original) {
			t.Errorf("two ranges: %d", many.status)
		}
		if res := a.get(t, asset.GetUrl(), "Range", "bytes=99999999-"); res.status != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("range after the end: %d", res.status)
		}
		// A visitor with a session cookie gets the same.
		res = a.get(t, asset.GetUrl(), "Cookie", "cmsy_session=wrong")
		if res.status != http.StatusOK {
			t.Errorf("with a wrong cookie: %d", res.status)
		}
	})

	t.Run("other addresses", func(t *testing.T) {
		base := "/media/" + key + "/" + asset.GetId()
		version := strings.Split(asset.GetUrl(), "/")[4]
		tag := strings.TrimPrefix(version, "1-")
		wrong := a.get(t, base+"/"+version+"/other.jpg?w=320")
		if wrong.status != http.StatusFound || wrong.header.Get("Location") != asset.GetUrl()+"?w=320" ||
			wrong.header.Get("Cache-Control") != "no-cache" {
			t.Errorf("wrong name: %d %v", wrong.status, wrong.header)
		}
		for _, path := range []string{
			base + "/2-" + tag + "/x.jpg",
			base + "/0-" + tag + "/x.jpg",
			base + "/01-" + tag + "/x.jpg",
			base + "/99999999999-" + tag + "/x.jpg",
			// The number alone, or with another start of a file ID.
			base + "/1/x.jpg",
			base + "/1-/x.jpg",
			base + "/1-00000000/x.jpg",
			base + "/1-" + tag[:7] + "/x.jpg",
			base + "/" + version + "0/x.jpg",
			base + "/" + version + "-/x.jpg",
			base + "/" + strings.ToUpper(version) + "A/x.jpg",
			base + "/" + tag + "/x.jpg",
			"/media/" + key + "/" + strings.ToUpper(asset.GetId()) + "/" + version + "/x.jpg",
			"/media/" + key + "/urn:uuid:" + asset.GetId() + "/" + version + "/x.jpg",
			"/media/" + key + "/01920000-0000-7000-8000-000000000000/" + version + "/x.jpg",
			"/media/aaaaaaaaaa/" + asset.GetId() + "/" + version + "/x.jpg",
			"/media/a/" + asset.GetId() + "/" + version + "/x.jpg",
			"/media/%00/" + asset.GetId() + "/" + version + "/x.jpg",
		} {
			res := a.get(t, path)
			if res.status != http.StatusNotFound || res.header.Get("Cache-Control") != "no-store" {
				t.Errorf("%s: %d %q", path, res.status, res.header.Get("Cache-Control"))
			}
		}
		// The name never gives a way to another file.
		for _, name := range []string{"..%2F..%2Foriginal", "%00", "original"} {
			if res := a.get(t, base+"/"+version+"/"+name); res.status != http.StatusFound {
				t.Errorf("name %s: %d", name, res.status)
			}
		}
	})

	t.Run("resize", func(t *testing.T) {
		if info := pictureInfo(t, original); !strings.Contains(info, testfiles.SecretPlace) || !strings.Contains(info, "GPSLatitude") {
			t.Fatalf("the test photo has no metadata: %s", info)
		}
		for _, query := range []string{
			"w=321", "w=0", "w=-320", "w=0320", "w=320&w=640", "format=webp", "w=320&format=png", "w=320&format=",
			"w=320&format=webp&format=avif", "w=", "w=100000",
		} {
			res := a.get(t, asset.GetUrl()+"?"+query)
			if res.status != http.StatusBadRequest || res.header.Get("Cache-Control") != "no-store" {
				t.Errorf("?%s: %d", query, res.status)
			}
		}
		for _, tc := range []struct{ query, mime, extension, size, loader string }{
			{"w=320", "image/webp", ".webp", "320x427", "webpload"},
			{"w=320&format=webp", "image/webp", ".webp", "320x427", "webpload"},
			{"w=320&format=avif", "image/avif", ".avif", "320x427", "heifload"},
			{"w=320&format=jpeg", "image/jpeg", ".jpg", "320x427", "jpegload"},
			// Never larger than the original.
			{"w=640", "image/webp", ".webp", "600x800", "webpload"},
			{"w=2560", "image/webp", ".webp", "600x800", "webpload"},
		} {
			res := a.get(t, asset.GetUrl()+"?"+tc.query)
			if res.status != http.StatusOK {
				t.Fatalf("?%s: %d %s\n%s", tc.query, res.status, res.body, a.logs.String())
			}
			wantHeaders(t, res, map[string]string{
				"Content-Type": tc.mime, "Cache-Control": forever, "Content-Security-Policy": sandbox,
			})
			if d := res.header.Get("Content-Disposition"); !strings.HasSuffix(d, tc.extension) &&
				!strings.HasSuffix(d, tc.extension+`"`) {
				t.Errorf("?%s: Content-Disposition is %q", tc.query, d)
			}
			info := pictureInfo(t, res.body)
			if !strings.HasPrefix(info, ": "+tc.size+" ") || !strings.Contains(info, tc.loader) {
				t.Errorf("?%s: %s", tc.query, info)
			}
			for _, secret := range []string{testfiles.SecretPlace, "GPS", "exif-"} {
				if strings.Contains(info, secret) || bytes.Contains(res.body, []byte(testfiles.SecretPlace)) {
					t.Errorf("?%s: the picture has metadata %q: %s", tc.query, secret, info)
				}
			}
		}
		// Each picture is stored one time.
		var names []string
		for _, k := range a.files(t) {
			names = append(names, k[strings.LastIndex(k, "/")+1:])
		}
		slices.Sort(names)
		equal(t, "files", names, []string{"original", "w320.avif", "w320.jpg", "w320.webp", "w640.webp"})
	})

	t.Run("many requests at once", func(t *testing.T) {
		other := c.writer.upload(t, "big.jpg", testfiles.JPEG(t, 2000, 1500))
		var wg sync.WaitGroup
		bodies := make([][]byte, 20)
		for i := range bodies {
			wg.Go(func() {
				res := a.get(t, other.GetUrl()+"?w=1280&format=avif")
				if res.status != http.StatusOK {
					t.Errorf("status %d %s", res.status, res.body)
				}
				bodies[i] = res.body
			})
		}
		wg.Wait()
		for _, b := range bodies {
			if !bytes.Equal(b, bodies[0]) {
				t.Fatal("the answers differ")
			}
		}
	})

	t.Run("transparency", func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 400, 100))
		for y := range 100 {
			for x := 200; x < 400; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: 200, A: 255})
			}
		}
		seeThrough := c.writer.upload(t, "clear.png", testfiles.PNG(t, img))
		for _, format := range []string{"webp", "avif"} {
			info := pictureInfo(t, a.get(t, seeThrough.GetUrl()+"?w=320&format="+format).body)
			if !strings.Contains(info, " 4 bands") {
				t.Errorf("%s lost the transparency: %s", format, info)
			}
		}
		flat, err := jpeg.Decode(bytes.NewReader(a.get(t, seeThrough.GetUrl()+"?w=320&format=jpeg").body))
		must(t, err)
		if r, g, b, _ := flat.At(20, 40).RGBA(); r < 0xf800 || g < 0xf800 || b < 0xf800 {
			t.Errorf("jpeg has %x %x %x where the picture is transparent, want white", r, g, b)
		}
	})

	t.Run("new version", func(t *testing.T) {
		next := testfiles.JPEG(t, 500, 400)
		res := c.writer.send(t, "a", asset.GetId(), "next.jpeg", bytes.NewReader(next))
		if res.status != http.StatusOK {
			t.Fatalf("%d %v", res.status, res.answer)
		}
		v2 := res.answer.GetAsset()
		if v2.GetId() != asset.GetId() || v2.GetVersion() != 2 || v2.GetRevision() <= asset.GetRevision() ||
			v2.GetWidth() != 500 || v2.GetFileName() != "next.jpeg" {
			t.Errorf("new version: %v", v2)
		}
		// A website keeps the old address until its next build.
		if res := a.get(t, asset.GetUrl()); !bytes.Equal(res.body, original) {
			t.Errorf("the old version: %d", res.status)
		}
		if res := a.get(t, v2.GetUrl()); !bytes.Equal(res.body, next) {
			t.Errorf("the new version: %d", res.status)
		}
		events := a.strings(t, "SELECT action FROM platform.audit_log WHERE action LIKE 'asset.%'")
		equal(t, "audit", events, []string{"asset.replaced"})
	})

	t.Run("change and list", func(t *testing.T) {
		got, err := c.writer.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: asset.GetId()})
		must(t, err)
		now := got.GetAsset()
		old := now.GetRevision()
		name := "renamed.html"
		updated, err := c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
			Id: asset.GetId(), Revision: old, FileName: &name,
			Focus: &cmsyv1.FocusPoint{X: 0.25, Y: 0.75},
			AltTexts: []*cmsyv1.AltText{
				{Locale: "en", Text: "A green field_100%"}, {Locale: "sr", Text: "Zeleno polje"},
			},
		})
		must(t, err)
		u := updated.GetAsset()
		if u.GetFileName() != "renamed.jpg" || u.GetFocus().GetX() != 0.25 || u.GetFocus().GetY() != 0.75 ||
			len(u.GetAltTexts()) != 2 || u.GetRevision() <= old {
			t.Errorf("updated: %v", u)
		}
		_, err = c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{Id: asset.GetId(), Revision: old})
		wantReason(t, "old revision", err, cmsyv1.ErrorReason_ERROR_REASON_ASSET_CHANGED)
		_, err = c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
			Id: asset.GetId(), Revision: u.GetRevision(), AltTexts: []*cmsyv1.AltText{{Locale: "de", Text: "x"}},
		})
		wantReason(t, "language", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
		bad := "a\u202egpj.exe"
		_, err = c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
			Id: asset.GetId(), Revision: u.GetRevision(), FileName: &bad,
		})
		wantCode(t, "bidi name", err, connect.CodeInvalidArgument)
		res, err := c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
			Id: asset.GetId(), Revision: u.GetRevision(), AltTexts: []*cmsyv1.AltText{{Locale: "sr"}},
		})
		must(t, err)
		equal(t, "texts", len(res.GetAsset().GetAltTexts()), 1)

		names := func(in *cmsyv1.ListAssetsRequest) []string {
			t.Helper()
			var out []string
			for {
				page, err := c.writer.assets.ListAssets(ctx, in)
				must(t, err)
				for _, a := range page.GetAssets() {
					out = append(out, a.GetFileName())
				}
				if in.PageToken = page.GetNextPageToken(); in.PageToken == "" {
					return out
				}
			}
		}
		c.editor.upload(t, "Notes.txt", []byte("some notes"))
		byTime := []string{"Notes.txt", "clear.png", "big.jpg", "renamed.jpg"}
		equal(t, "newest", names(&cmsyv1.ListAssetsRequest{}), byTime)
		equal(t, "newest in pages", names(&cmsyv1.ListAssetsRequest{PageSize: 1}), byTime)
		byName := []string{"big.jpg", "clear.png", "Notes.txt", "renamed.jpg"}
		equal(t, "by name", names(&cmsyv1.ListAssetsRequest{Sort: cmsyv1.AssetSort_ASSET_SORT_NAME}), byName)
		equal(t, "by name in pages", names(&cmsyv1.ListAssetsRequest{
			Sort: cmsyv1.AssetSort_ASSET_SORT_NAME, PageSize: 3,
		}), byName)
		equal(t, "mine", names(&cmsyv1.ListAssetsRequest{Mine: true}), byTime[1:])
		equal(t, "kind", names(&cmsyv1.ListAssetsRequest{
			Kinds: []cmsyv1.AssetKind{cmsyv1.AssetKind_ASSET_KIND_FILE},
		}), byTime[:1])
		equal(t, "search name", names(&cmsyv1.ListAssetsRequest{Search: "NOTE"}), byTime[:1])
		equal(t, "search text", names(&cmsyv1.ListAssetsRequest{Search: "field_100%"}), byTime[3:])
		equal(t, "search signs", names(&cmsyv1.ListAssetsRequest{Search: "%"}), byTime[3:])
		equal(t, "search none", names(&cmsyv1.ListAssetsRequest{Search: `\`}), []string(nil))
		for _, token := range []string{"x", "e30", "bnVsbA"} {
			_, err := c.writer.assets.ListAssets(ctx, &cmsyv1.ListAssetsRequest{PageToken: token, Sort: 1})
			wantCode(t, "token "+token, err, connect.CodeInvalidArgument)
		}

		// A hidden language is not in the answers, and its texts go away with it.
		_, err = c.editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "de", Name: "Deutsch"})
		must(t, err)
		_, err = c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
			Id: asset.GetId(), Revision: res.GetAsset().GetRevision(),
			AltTexts: []*cmsyv1.AltText{{Locale: "de", Text: "Feld"}},
		})
		must(t, err)
		_, err = c.editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{Code: "de", Hidden: new(true)})
		must(t, err)
		got, err = c.writer.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: asset.GetId()})
		must(t, err)
		equal(t, "visible texts", len(got.GetAsset().GetAltTexts()), 1)
		equal(t, "hidden search", names(&cmsyv1.ListAssetsRequest{Search: "Feld"}), []string(nil))
		_, err = c.admin.locales.DeleteLocale(ctx, &cmsyv1.DeleteLocaleRequest{Code: "de", ConfirmCode: "de"})
		must(t, err)
		rows := a.owner(t, "SELECT locale FROM t_"+key+".asset_texts")
		equal(t, "texts after the deletion of the language", rows, []string{"en"})
	})
}

// Hostile files are refused, or are stored as files that never run.
func TestMediaHostileFiles(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	c := newCMS(t)
	a := c.app
	photograph := testfiles.JPEG(t, 400, 300)
	picture := testfiles.PNG(t, testfiles.Noise(400, 300))

	for name, tc := range map[string]struct {
		file   []byte
		status int
		code   cmsyv1.UploadError
	}{
		"bomb.png":               {testfiles.Bomb(t, 20000, 20000, 20000), 422, cmsyv1.UploadError_UPLOAD_ERROR_TOO_MANY_PIXELS},
		"huge.png":               {testfiles.Bomb(t, 100000, 100000, 1), 422, cmsyv1.UploadError_UPLOAD_ERROR_TOO_MANY_PIXELS},
		"wide.png":               {testfiles.Bomb(t, 0x7fffffff, 0x7fffffff, 0), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"lies.jpg":               {testfiles.WithSize(t, photograph, 65000, 65000), 422, cmsyv1.UploadError_UPLOAD_ERROR_TOO_MANY_PIXELS},
		"longer.jpg":             {testfiles.WithSize(t, photograph, 4000, 3000), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"short.png":              {testfiles.Bomb(t, 5000, 5000, 10), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"cut.jpg":                {photograph[:len(photograph)/2], 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"cut.png":                {picture[:len(picture)/2], 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"cut.gif":                {testfiles.GIF(t, 100)[:200], 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"polyglot.gif":           {[]byte("GIF89a" + htmlPage), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"nothing.png":            {[]byte("\x89PNG\r\n\x1a\n"), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"nothing.jpg":            {[]byte("\xff\xd8\xff"), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"nothing.webp":           {[]byte("RIFF\x10\x00\x00\x00WEBPVP8 "), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"nothing.avif":           {[]byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00avifmif1"), 422, cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE},
		"empty.jpg":              {nil, 400, cmsyv1.UploadError_UPLOAD_ERROR_EMPTY},
		"../up.jpg":              {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		`a\b.jpg`:                {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		"line\nend.jpg":          {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		"   ":                    {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		"..":                     {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		"a\u202egpj.exe":         {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		"\xff\xfe.jpg":           {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
		strings.Repeat("x", 201): {photograph, 400, cmsyv1.UploadError_UPLOAD_ERROR_NAME},
	} {
		c.writer.refused(t, name, "", name, tc.file, tc.status, tc.code)
	}
	equal(t, "files after the refused uploads", a.files(t), []string{})
	equal(t, "rows", a.owner(t, "SELECT file_name FROM t_"+a.strings(t, "SELECT key FROM platform.tenants")[0]+".asset_versions"), []string{})

	for _, tc := range []struct {
		name     string
		file     []byte
		kind     cmsyv1.AssetKind
		mime     string
		stored   string
		inline   bool
		resizing bool
	}{
		{"evil.svg", []byte(hostileSVG), cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/svg+xml", "evil.svg", true, false},
		// The content gives the type, never the name.
		{"evil.jpg", []byte(htmlPage), cmsyv1.AssetKind_ASSET_KIND_FILE, "text/html", "evil.jpg.html", false, false},
		{"evil", []byte(htmlPage), cmsyv1.AssetKind_ASSET_KIND_FILE, "text/html", "evil", false, false},
		{"text.html", []byte("just text"), cmsyv1.AssetKind_ASSET_KIND_FILE, "text/plain", "text.html.txt", false, false},
		{"script.svg", []byte("alert(1)"), cmsyv1.AssetKind_ASSET_KIND_FILE, "text/plain", "script.svg.txt", false, false},
		{
			"page.xml", []byte(`<?xml version="1.0"?><x:script xmlns:x="http://www.w3.org/1999/xhtml">alert(1)</x:script>`),
			cmsyv1.AssetKind_ASSET_KIND_FILE, "text/xml", "page.xml", false, false,
		},
		{"readme.md", []byte("# Title"), cmsyv1.AssetKind_ASSET_KIND_FILE, "text/plain", "readme.md", false, false},
		{"picture.html", picture, cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/png", "picture.png", true, true},
		{"photo", photograph, cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/jpeg", "photo.jpg", true, true},
		{
			"joined.jpg", append(bytes.Clone(photograph), htmlPage...), cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/jpeg",
			"joined.jpg", true, true,
		},
		{"frames.gif", testfiles.GIF(t, 3000), cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/gif", "frames.gif", true, false},
		{"doc.exe", []byte("%PDF-1.7\n%%EOF\n"), cmsyv1.AssetKind_ASSET_KIND_FILE, "application/pdf", "doc.exe.pdf", true, false},
		// A photo with these bytes in a comment is a photo.
		{
			"note.jpg", withComment(photograph, "%PDF-1.7"), cmsyv1.AssetKind_ASSET_KIND_IMAGE, "image/jpeg",
			"note.jpg", true, true,
		},
		{"clip.mp3", []byte(webm), cmsyv1.AssetKind_ASSET_KIND_VIDEO, "video/webm", "clip.webm", true, false},
		{
			"list.m3u8", []byte("#EXTM3U\n#EXTINF:1,\nhttp://127.0.0.1:1/a.ts\n"), cmsyv1.AssetKind_ASSET_KIND_FILE,
			"application/vnd.apple.mpegurl", "list.m3u8", false, false,
		},
		{
			"data.bin",
			[]byte{0, 1, 2, 3, 0xfe},
			cmsyv1.AssetKind_ASSET_KIND_FILE, "application/octet-stream", "data.bin",
			false, false,
		},
	} {
		asset := c.writer.upload(t, tc.name, tc.file)
		if asset.GetKind() != tc.kind || asset.GetMimeType() != tc.mime || asset.GetFileName() != tc.stored ||
			asset.GetResizable() != tc.resizing {
			t.Errorf("%s: %v %s %s resizable=%v", tc.name, asset.GetKind(), asset.GetMimeType(), asset.GetFileName(),
				asset.GetResizable())
		}
		res := a.get(t, asset.GetUrl())
		disposition := "attachment;"
		if tc.inline {
			disposition = "inline;"
		}
		if res.status != http.StatusOK || !bytes.Equal(res.body, tc.file) ||
			!strings.HasPrefix(res.header.Get("Content-Disposition"), disposition) {
			t.Errorf("%s: %d %q", tc.name, res.status, res.header.Get("Content-Disposition"))
		}
		policy := sandbox
		if tc.kind == cmsyv1.AssetKind_ASSET_KIND_VIDEO {
			// So that Chrome plays it in its own page.
			policy = "default-src 'none'; media-src 'self'; style-src 'unsafe-inline'; sandbox allow-same-origin"
		}
		wantHeaders(t, res, map[string]string{"Content-Security-Policy": policy, "X-Content-Type-Options": "nosniff"})
		if got := res.header.Get("Content-Type"); got != tc.mime {
			t.Errorf("%s: Content-Type is %q", tc.name, got)
		}
		if !tc.resizing {
			// A file that cannot be resized is given as it is.
			res = a.get(t, asset.GetUrl()+"?w=320&format=jpeg")
			if res.status != http.StatusOK || !bytes.Equal(res.body, tc.file) {
				t.Errorf("%s with ?w: %d", tc.name, res.status)
			}
		}
		if tc.name == "joined.jpg" {
			res = a.get(t, asset.GetUrl()+"?w=320")
			if bytes.Contains(res.body, []byte("<script>")) {
				t.Error("the resized picture has the text after the picture")
			}
		}
	}
	// The programs and the uploads remove their temporary files.
	left, err := os.ReadDir(temp)
	must(t, err)
	for _, e := range left {
		if strings.HasPrefix(e.Name(), "cmsy-") {
			t.Errorf("the temporary folder %s stays", e.Name())
		}
	}
	if strings.Contains(a.logs.String(), "level=ERROR") {
		t.Error(a.logs.String())
	}
}

func TestMediaUploadRefused(t *testing.T) {
	c := newCMS(t)
	a := c.app
	photograph := testfiles.JPEG(t, 40, 30)
	mine := c.writer.upload(t, "mine.jpg", photograph)
	theirs := c.editor.upload(t, "theirs.jpg", photograph)
	before := a.files(t)

	post := func(step string, b *browser, slug string, status int, change ...func(*http.Request)) {
		t.Helper()
		res := b.send(t, slug, "", "a.jpg", bytes.NewReader(photograph), change...)
		if res.status != status {
			t.Errorf("%s: %d %v, want %d", step, res.status, res.answer, status)
		}
		if status != http.StatusForbidden && status != http.StatusOK && res.answer.GetAsset() != nil {
			t.Errorf("%s: an asset", step)
		}
	}
	post("without a session", a.browser(t, "a"), "a", http.StatusUnauthorized)
	a.tenant(t, c.root, "b")
	post("another tenant", c.writer.browser, "b", http.StatusUnauthorized)
	post("no tenant", c.writer.browser, "nothing", http.StatusNotFound)
	post("another origin", c.writer.browser, "a", http.StatusForbidden, func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example.com")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	post("another origin of an old browser", c.writer.browser, "a", http.StatusForbidden, func(r *http.Request) {
		r.Header.Set("Origin", "https://evil.example.com")
	})
	post("deployment admin header", c.root, "a", http.StatusUnauthorized, func(r *http.Request) {
		r.Header.Set("Cmsy-Actor", "deployment")
	})
	post("chunked", c.writer.browser, "a", http.StatusLengthRequired, func(r *http.Request) {
		r.ContentLength = -1
		r.Body = io.NopCloser(bytes.NewReader(photograph))
		r.GetBody = nil
	})
	equal(t, "files", a.files(t), before)

	// A writer replaces only an own upload that no entry uses.
	c.writer.refused(t, "of another user", theirs.GetId(), "a.jpg", photograph, 403,
		cmsyv1.UploadError_UPLOAD_ERROR_DENIED)
	c.writer.refused(t, "other kind", mine.GetId(), "a.txt", []byte("text"), 409,
		cmsyv1.UploadError_UPLOAD_ERROR_OTHER_KIND)
	c.writer.refused(t, "unknown", "01920000-0000-7000-8000-000000000000", "a.jpg", photograph, 404,
		cmsyv1.UploadError_UPLOAD_ERROR_NOT_FOUND)
	c.writer.refused(t, "not an ID", "x", "a.jpg", photograph, 404, cmsyv1.UploadError_UPLOAD_ERROR_NOT_FOUND)
	c.writer.refused(t, "damaged", mine.GetId(), "a.jpg", photograph[:len(photograph)/2], 422,
		cmsyv1.UploadError_UPLOAD_ERROR_BROKEN_IMAGE)
	equal(t, "files", a.files(t), before)

	ctx := context.Background()
	rename := "x.jpg"
	_, err := c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
		Id: theirs.GetId(), Revision: theirs.GetRevision(), FileName: &rename,
	})
	wantReason(t, "update", err, cmsyv1.ErrorReason_ERROR_REASON_NOT_OWN_ASSET)
	wantCode(t, "update", err, connect.CodePermissionDenied)
	_, err = c.writer.assets.DeleteAsset(ctx, &cmsyv1.DeleteAssetRequest{Id: theirs.GetId()})
	wantReason(t, "delete", err, cmsyv1.ErrorReason_ERROR_REASON_NOT_OWN_ASSET)

	c.makeType("page", textField("title"), mediaField("image", false))
	c.mustCreate("page", obj{"title": "One", "image": mine.GetId()}, nil)
	c.writer.refused(t, "in use", mine.GetId(), "a.jpg", photograph, 403, cmsyv1.UploadError_UPLOAD_ERROR_IN_USE)
	_, err = c.writer.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
		Id: mine.GetId(), Revision: mine.GetRevision(), FileName: &rename,
	})
	wantReason(t, "update used", err, cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	_, err = c.writer.assets.DeleteAsset(ctx, &cmsyv1.DeleteAssetRequest{Id: mine.GetId()})
	wantReason(t, "delete used", err, cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	got, err := c.writer.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: mine.GetId()})
	must(t, err)
	if got.GetAsset().GetCanChange() || !got.GetAsset().GetInUse() {
		t.Errorf("used asset: %v", got.GetAsset())
	}
	for name, b := range map[string]member{"editor": c.editor, "admin": c.admin} {
		res := b.send(t, "a", mine.GetId(), "b.jpg", bytes.NewReader(photograph))
		if res.status != http.StatusOK {
			t.Errorf("%s replaces a used asset: %d %v", name, res.status, res.answer)
		}
		post(name, b.browser, "a", http.StatusOK)
	}
}

func TestMediaUploadLimit(t *testing.T) {
	c := newCMS(t)
	// The same database with a small limit.
	small := newApp(t, func(cfg *config.Config) { cfg.DatabaseURL, cfg.MaxUpload = c.app.databaseURL, 1000 })
	writer := small.newBrowser(c.writer.jar, "a", false)
	writer.refused(t, "too large", "", "a.bin", make([]byte, 1001), 413, cmsyv1.UploadError_UPLOAD_ERROR_TOO_LARGE)
	writer.upload(t, "a.bin", make([]byte, 1000))
}

// stall starts an upload of the writer, sends a part of the body and then
// waits.
func (c *cms) stall(t *testing.T, name string, size int, part []byte) net.Conn {
	t.Helper()
	return stall(t, c.writer.browser, name, size, part)
}

// stall is cms.stall for any user of the tenant "a".
func stall(t *testing.T, b *browser, name string, size int, part []byte) net.Conn {
	t.Helper()
	address := b.address(t)
	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", address.Host)
	must(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	cookie := ""
	for _, k := range b.jar.Cookies(address) {
		cookie += k.Name + "=" + k.Value + "; "
	}
	head := "POST /upload/a HTTP/1.1\r\nHost: " + address.Host + "\r\nCookie: " + cookie +
		"\r\nCmsy-File-Name: " + name + "\r\nContent-Length: " + strconv.Itoa(size) + "\r\n\r\n"
	_, err = conn.Write(append([]byte(head), part...))
	must(t, err)
	return conn
}

// Some browsers lose the answer if the server closes the connection before they
// sent the whole file. So the server reads the rest of a refused upload, but
// only for a user with a session.
func TestMediaRefusedBodyIsRead(t *testing.T) {
	c := newCMS(t)
	const size = 4_000_000
	body := make([]byte, size)

	// status reads the status of the answer, or 0 if there is none yet.
	status := func(conn net.Conn, wait time.Duration) int {
		t.Helper()
		must(t, conn.SetReadDeadline(time.Now().Add(wait)))
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return 0
		}
		must(t, err)
		must(t, res.Body.Close())
		return res.StatusCode
	}

	// A name with a folder is refused before the body.
	conn := c.stall(t, "a%2Fb.bin", size, body[:size/2])
	if got := status(conn, time.Second); got != 0 {
		t.Errorf("an answer before the body ended: %d", got)
	}
	_, err := conn.Write(body[size/2:])
	must(t, err)
	if got := status(conn, 30*time.Second); got != http.StatusBadRequest {
		t.Errorf("after the body: %d", got)
	}

	// Much more than the limit is not read.
	conn = c.stall(t, "a.bin", 1<<40, body[:1000])
	if got := status(conn, 30*time.Second); got != http.StatusRequestEntityTooLarge {
		t.Errorf("much too large: %d", got)
	}

	// Without a session the answer comes at once.
	c.writer.jar, err = cookiejar.New(nil)
	must(t, err)
	conn = c.stall(t, "a.bin", size, body[:1000])
	if got := status(conn, 30*time.Second); got != http.StatusUnauthorized {
		t.Errorf("without a session: %d", got)
	}
}

// An upload that stops in the middle leaves no file and no row. A client that
// sends nothing does not hold its place.
func TestMediaInterruptedUpload(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	c := newCMS(t)
	a := c.app
	photograph := testfiles.JPEG(t, 400, 300)
	part := photograph[:5000]
	// probe sends a damaged picture, which leaves nothing. It tells if there is
	// a place for an upload.
	probe := func() int {
		res := c.editor.send(t, "a", "", "b.jpg", bytes.NewReader(part))
		switch {
		case res.status == http.StatusServiceUnavailable && res.header.Get("Retry-After") != "" &&
			res.answer.GetError() == cmsyv1.UploadError_UPLOAD_ERROR_BUSY:
		case res.status == http.StatusUnprocessableEntity:
		default:
			t.Fatalf("probe: %d %v", res.status, res.answer)
		}
		return res.status
	}

	// Two uploads of one user take all its places. Other users go on.
	var stalled []net.Conn
	for range 2 {
		stalled = append(stalled, c.stall(t, "a.jpg", len(photograph), part))
	}
	// A probe takes a place for a moment, so it waits for the two.
	time.Sleep(time.Second)
	own := func() int { return c.writer.send(t, "a", "", "b.jpg", bytes.NewReader(part)).status }
	a.waitFor(t, "the user has no place", func() bool { return own() == http.StatusServiceUnavailable })
	equal(t, "another user", probe(), http.StatusUnprocessableEntity)
	// Two more of another user take all places of the tenant.
	other := a.member(t, c.root, "a", cmsyv1.Role_ROLE_WRITER)
	for range 2 {
		stalled = append(stalled, stall(t, other.browser, "a.jpg", len(photograph), part))
	}
	time.Sleep(time.Second)
	a.waitFor(t, "the uploads hold the places", func() bool { return probe() == http.StatusServiceUnavailable })
	// The clients go away.
	for _, conn := range stalled {
		must(t, conn.Close())
	}
	a.waitFor(t, "the places are free", func() bool { return probe() == http.StatusUnprocessableEntity })

	// A large file, which goes to the storage in parts.
	answered := func() int { return strings.Count(a.logs.String(), "path=/upload/a status=400") }
	before := answered()
	large := c.stall(t, "large.bin", 19_000_000, make([]byte, 17_000_000))
	must(t, large.Close())
	a.waitFor(t, "the end of the large upload", func() bool { return answered() > before })
	// The daily job stops an upload in parts that could not be stopped at once.
	left, err := a.server.jobs.Storage.AbortUploads(context.Background(), time.Now().Add(time.Hour), media.OwnKey)
	must(t, err)
	t.Logf("unfinished uploads in parts: %d", left)

	// A client that stays but sends nothing gets an answer after the idle time.
	start := time.Now()
	silent := c.stall(t, "silent.jpg", len(photograph), part)
	must(t, silent.SetReadDeadline(time.Now().Add(time.Minute)))
	answer, err := io.ReadAll(silent)
	must(t, err)
	if !strings.HasPrefix(string(answer), "HTTP/1.1 400 ") || time.Since(start) < 25*time.Second {
		t.Errorf("a silent client after %s: %q", time.Since(start), answer)
	}

	equal(t, "files", a.files(t), []string{})
	key := a.strings(t, "SELECT key FROM platform.tenants")[0]
	equal(t, "rows", a.owner(t, "SELECT id::text FROM t_"+key+".assets"), []string{})
	equal(t, "noted uploads", a.pending(t, key), []string{})
	entries, err := os.ReadDir(temp)
	must(t, err)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "cmsy-") {
			t.Errorf("the temporary folder %s stays", e.Name())
		}
	}
}
