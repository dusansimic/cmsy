//go:build integration

// The content API: rights, the form of the answers and the parameters.
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// Each path with each kind of access.
func TestAPIRights(t *testing.T) {
	s := newSite(t)
	a := s.app
	article := s.put("article", nil, map[string]obj{"en": {"title": "One", "slug": "one"}}).GetId()
	secret := s.put("secret", obj{"title": "S", "slug": "s"}, nil).GetId()
	s.put("home", obj{"title": "Home"}, nil)

	a.tenant(t, s.root, "b")
	foreign := publishedToken(t, a.member(t, s.root, "b", cmsyv1.Role_ROLE_ADMIN).browser)
	expired := publishedToken(t, s.admin.browser)
	a.expire(t, expired)
	deleted := publishedToken(t, s.admin.browser)
	list, err := s.admin.tokens().ListApiTokens(context.Background(), &cmsyv1.ListApiTokensRequest{})
	must(t, err)
	_, err = s.admin.tokens().DeleteApiToken(context.Background(), &cmsyv1.DeleteApiTokenRequest{
		Id: list.GetTokens()[0].GetId(),
	})
	must(t, err)

	public := []string{
		"/content/article", "/content/article/" + article, "/content/home", "/sync/article", "/schema", "/openapi.json",
	}
	private := []string{"/content/secret", "/content/secret/" + secret, "/sync/secret"}
	unknown := []string{"/content/nothing", "/content/nothing/" + article, "/sync/nothing", "/content/card"}

	wrong := []string{
		"cmsy_pub_" + strings.Repeat("A", 43), "cmsy_pre_" + s.published[len("cmsy_pub_"):], s.published + "x",
		"session", foreign, expired, deleted,
	}
	for _, path := range slices.Concat(public, private, unknown) {
		want := map[string]string{"": "OK", s.published: "OK", s.preview: "OK"}
		if slices.Contains(private, path) {
			want[""] = "token_required"
		}
		if slices.Contains(unknown, path) {
			want = map[string]string{"": "token_required", s.published: "not_found", s.preview: "not_found"}
		}
		for _, token := range wrong {
			want[token] = "invalid_token"
		}
		for token, code := range want {
			if got := a.code(t, token, path); got != code {
				t.Errorf("GET %s with %.12q: %s, want %s", path, token, got, code)
			}
		}
	}
	// A type that does not exist and one that is not public look the same.
	if x, y := a.apiGet(t, "", "/content/secret"), a.apiGet(t, "", "/content/nothing"); string(x.body) != string(y.body) {
		t.Errorf("the answers differ: %s and %s", x.body, y.body)
	}

	// Drafts need a preview token. The other parameters do not matter before that.
	for _, path := range []string{
		"/content/article", "/content/article/" + article, "/content/home", "/content/article?locale=nothing&x=1",
	} {
		if strings.Contains(path, "?") {
			path += "&status=draft"
		} else {
			path += "?status=draft"
		}
		if got := a.code(t, "", path); got != "token_required" {
			t.Errorf("drafts without a token at %s: %s", path, got)
		}
		if got := a.code(t, s.published, path); got != "preview_token_required" {
			t.Errorf("drafts with a published token at %s: %s", path, got)
		}
	}
	if got := a.code(t, s.preview, "/content/article?status=draft"); got != "OK" {
		t.Errorf("drafts with a preview token: %s", got)
	}

	// Other forms of the header, and cookies, give no access.
	for _, header := range []string{"Basic abc", "Bearer", s.published, "Bearer  " + s.published} {
		if got := problemCode(t, a.get(t, "/api/v1/a/content/article", "Authorization", header)); got != "invalid_token" {
			t.Errorf("the header %.20q: %s", header, got)
		}
	}
	if got := problemCode(t, a.get(t, "/api/v1/a/content/article", "Authorization", "bearer "+s.published)); got != "OK" {
		t.Errorf("the scheme in lower case: %s", got)
	}
	cookie := "__Host-cmsy_session=" + s.admin.cookie(t, "cmsy_session")
	for _, c := range s.admin.jar.Cookies(s.admin.address(t)) {
		cookie = c.Name + "=" + c.Value
	}
	if got := problemCode(t, a.get(t, "/api/v1/a/content/secret", "Cookie", cookie)); got != "token_required" {
		t.Errorf("with a session cookie: %s", got)
	}
	// No token in the address.
	if got := a.code(t, "", "/content/secret?access_token="+s.published); got != "token_required" {
		t.Errorf("a token in the address: %s", got)
	}
	if got := a.code(t, "", "/content/article?token="+s.published); got != "invalid_parameter token" {
		t.Errorf("a token in the address of a public type: %s", got)
	}

	for _, path := range []string{"/api/v1/nothing/content/article", "/api/v1/%00/schema", "/api/v1/%ff/schema"} {
		if got := problemCode(t, a.get(t, path)); got != "not_found" {
			t.Errorf("GET %s: %s", path, got)
		}
	}
	for _, path := range []string{
		"", "/content", "/content/article/not-an-id", "/content/article/" + secret,
		"/content/home/" + article, "/content/%00", "/sync", "/other",
	} {
		want := "not_found"
		if strings.HasPrefix(path, "/content/%00") {
			want = "token_required"
		}
		if got := a.code(t, "", path); got != want {
			t.Errorf("GET %q: %s, want %s", path, got, want)
		}
	}
	if strings.Contains(a.logs.String(), s.published) || strings.Contains(a.logs.String(), s.preview) {
		t.Error("a token is in the log")
	}
}

func TestAPIHTTP(t *testing.T) {
	s := newSite(t)
	a := s.app
	entry := s.put("article", nil, map[string]obj{"en": {"title": "One", "slug": "one"}})
	path := "/content/article/" + entry.GetId()

	first := a.apiGet(t, "", path)
	tag := first.header.Get("ETag")
	checks := map[string][2]string{
		"Cache-Control":                 {first.header.Get("Cache-Control"), "public, s-maxage=60, stale-while-revalidate=300"},
		"Vary":                          {first.header.Get("Vary"), "Authorization"},
		"Access-Control-Allow-Origin":   {first.header.Get("Access-Control-Allow-Origin"), "*"},
		"Access-Control-Expose-Headers": {first.header.Get("Access-Control-Expose-Headers"), "ETag, Retry-After"},
		"Content-Type":                  {first.header.Get("Content-Type"), "application/json"},
		"token":                         {a.apiGet(t, s.published, path).header.Get("Cache-Control"), "private, no-cache"},
		"draft":                         {a.apiGet(t, s.preview, path+"?status=draft").header.Get("Cache-Control"), "no-store"},
		"error":                         {a.apiGet(t, "", "/content/secret").header.Get("Cache-Control"), "no-store"},
		"challenge":                     {a.apiGet(t, "", "/content/secret").header.Get("WWW-Authenticate"), "Bearer"},
		"wrong": {
			a.apiGet(t, "cmsy_pub_x", path).header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`,
		},
		"scope": {
			a.apiGet(t, s.published, path+"?status=draft").header.Get("WWW-Authenticate"),
			`Bearer error="insufficient_scope"`,
		},
		"credentials": {first.header.Get("Access-Control-Allow-Credentials"), ""},
		"cookie":      {first.header.Get("Set-Cookie"), ""},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s: %q, want %q", name, c[0], c[1])
		}
	}
	if len(tag) < 10 || !strings.HasPrefix(tag, `"`) {
		t.Fatalf("the ETag is %q", tag)
	}

	for _, value := range []string{tag, "W/" + tag, `"x", ` + tag, "*"} {
		res := a.apiGet(t, "", path, "If-None-Match", value)
		if res.status != http.StatusNotModified || len(res.body) != 0 || res.header.Get("ETag") != tag {
			t.Errorf("If-None-Match %s: %d %s", value, res.status, res.body)
		}
	}
	if res := a.apiGet(t, "", path, "If-None-Match", `"x"`); res.status != http.StatusOK {
		t.Errorf("another tag: %d", res.status)
	}
	// The tag is of the body, so it changes with the content.
	s.mustPublish(s.mustSave(s.writer, s.get(entry.GetId()), nil, map[string]obj{"en": {"title": "Two"}}), "en")
	if got := a.apiGet(t, "", path, "If-None-Match", tag); got.status != http.StatusOK || got.header.Get("ETag") == tag {
		t.Errorf("after a change: %d %s", got.status, got.header.Get("ETag"))
	}

	head := a.fetch(t, http.MethodHead, "/api/v1/a"+path)
	if head.status != http.StatusOK || len(head.body) != 0 || head.header.Get("ETag") == "" ||
		head.header.Get("Content-Length") == "0" {
		t.Errorf("HEAD: %d %q %v", head.status, head.body, head.header)
	}
	preflight := a.fetch(t, http.MethodOptions, "/api/v1/a"+path, "Origin", "https://bakery.example",
		"Access-Control-Request-Method", "GET", "Access-Control-Request-Headers", "authorization",
		"Sec-Fetch-Site", "cross-site")
	if preflight.status != http.StatusNoContent || preflight.header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(preflight.header.Get("Access-Control-Allow-Headers"), "Authorization") ||
		preflight.header.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("preflight: %d %v", preflight.status, preflight.header)
	}
	other := a.apiGet(t, "", path, "Origin", "https://bakery.example", "Sec-Fetch-Site", "cross-site")
	if other.status != http.StatusOK {
		t.Errorf("a request of another website: %d %s", other.status, other.body)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		res := a.fetch(t, method, "/api/v1/a"+path)
		if res.status != http.StatusMethodNotAllowed || problemCode(t, res) != "method_not_allowed" ||
			res.header.Get("Allow") == "" {
			t.Errorf("%s: %d %s", method, res.status, res.body)
		}
	}
}

// The form of an entry.
func TestAPIEntries(t *testing.T) {
	s := newSite(t)
	a := s.app
	ana := s.put("author", obj{"title": "Ana", "slug": "ana", "photo": s.photo.GetId()}, nil).GetId()
	draftAuthor := s.mustCreate("author", obj{"title": "Draft", "slug": "draft"}, nil).GetId()
	_, err := s.editor.assets.UpdateAsset(context.Background(), &cmsyv1.UpdateAssetRequest{
		Id: s.photo.GetId(), Revision: s.photo.GetRevision(), Focus: &cmsyv1.FocusPoint{X: 0.25, Y: 1},
		AltTexts: []*cmsyv1.AltText{{Locale: "en", Text: "A face"}, {Locale: "sr", Text: "Lice"}},
	})
	must(t, err)

	body := obj{"type": "doc", "content": []any{
		obj{"type": "paragraph", "content": []any{
			obj{"type": "text", "text": "a<b", "marks": []any{obj{"type": "bold"}}},
		}},
		obj{"type": "image", "attrs": obj{"asset": s.photo.GetId()}},
	}}
	inner := s.block("card", obj{"title": "Inner", "person": draftAuthor})
	section := s.block("section", obj{"heading": "Head", "cards": []any{inner}})
	card := s.block("card", obj{"title": "Card", "person": ana, "picture": s.clip.GetId()})
	both := s.put("article", obj{
		"body": body, "views": "5", "price": "1.50", "featured": false, "day": "2026-01-02",
		"at": "2026-01-02T03:04:05.5+01:00", "tags": []any{"b", "a"}, "author": ana,
		"gallery": []any{s.clip.GetId(), s.photo.GetId()}, "content": []any{section, card},
	}, map[string]obj{
		"en": {"title": "Hello", "slug": "hello", "authors": []any{draftAuthor, ana}},
		"sr": {"title": "Zdravo", "slug": "zdravo"},
	})
	english := s.put("article", nil, map[string]obj{"en": {"title": "Only English", "slug": "only"}}).GetId()

	// An entry without values has null or an empty list, and no hidden part.
	got := a.read(t, "", "/content/article/"+english)
	wantSame(t, "an empty entry", fieldsOf(got), obj{
		"title": "Only English", "slug": "only", "body": nil, "summary": nil, "views": nil, "price": nil,
		"featured": nil, "day": nil, "at": nil, "color": nil, "tags": []any{}, "author": nil, "authors": []any{},
		"source": nil, "sources": []any{}, "cover": nil, "gallery": []any{}, "content": []any{}, "related": []any{},
	})
	if got["locale"] != "en" || got["type"] != "article" || got["status"] != nil || got["published_at"] == nil {
		t.Errorf("the entry is %v", got)
	}

	path := "/content/article/" + both.GetId()
	got = a.read(t, "", path)
	fields := fieldsOf(got)
	authorRef := obj{"id": ana, "type": "author"}
	wantSame(t, "values", obj{
		"views": fields["views"], "price": fields["price"], "featured": fields["featured"], "day": fields["day"],
		"at": fields["at"], "tags": fields["tags"], "author": fields["author"], "authors": fields["authors"],
	}, obj{
		"views": "5", "price": "1.50", "featured": false, "day": "2026-01-02", "at": "2026-01-02T02:04:05.5Z",
		"tags": []any{"b", "a"}, "author": authorRef,
		// The author that is not published is left out.
		"authors": []any{authorRef},
	})
	blocks, _ := fields["content"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("the blocks are %v", blocks)
	}
	first, second := blocks[0].(obj), blocks[1].(obj)
	cards := first["data"].(obj)["cards"].([]any)
	wantSame(t, "a block inside a block", cards, []any{obj{
		"id": inner["id"], "type": "card",
		"data": obj{"title": "Inner", "person": nil, "picture": nil, "hidden_person": nil},
	}})
	picture, _ := second["data"].(obj)["picture"].(obj)
	if first["type"] != "section" || second["type"] != "card" || picture["file_name"] != "clip.jpg" {
		t.Errorf("the blocks are %v", blocks)
	}
	gallery, _ := fields["gallery"].([]any)
	if len(gallery) != 2 || gallery[0].(obj)["file_name"] != "clip.jpg" {
		t.Fatalf("the gallery is %v", gallery)
	}
	photo := gallery[1].(obj)
	wantSame(t, "a file", obj{
		"kind": photo["kind"], "mime_type": photo["mime_type"], "width": photo["width"], "height": photo["height"],
		"focus": photo["focus"], "alt": photo["alt"], "resizable": photo["resizable"],
	}, obj{
		"kind": "image", "mime_type": "image/jpeg", "width": 40.0, "height": 30.0,
		"focus": obj{"x": 0.25, "y": 1.0}, "alt": "A face", "resizable": true,
	})
	address, _ := photo["url"].(string)
	file, ok := strings.CutPrefix(address, a.publicURL.String())
	if !ok || a.get(t, file).status != http.StatusOK {
		t.Errorf("the address of the file is %q", address)
	}

	// The picture of a rich text has its address, in JSON and in HTML.
	doc, _ := fields["body"].(obj)
	attrs, _ := doc["content"].([]any)[1].(obj)["attrs"].(obj)
	wantSame(t, "the picture", attrs, obj{
		"asset": s.photo.GetId(), "src": address, "alt": "A face", "width": 40.0, "height": 30.0,
	})
	html := `<p><strong>a&lt;b</strong></p><img src="` + address + `" alt="A face" width="40" height="30" loading="lazy">`
	if got := fieldsOf(a.read(t, "", path+"?richtext=html"))["body"]; got != html {
		t.Errorf("the HTML is %v", got)
	}
	rich, _ := fieldsOf(a.read(t, "", path+"?richtext=both"))["body"].(obj)
	if rich["html"] != html || rich["json"] == nil {
		t.Errorf("both forms: %v", rich)
	}

	// Languages.
	sr := a.read(t, "", path+"?locale=sr")
	if sr["locale"] != "sr" || fieldsOf(sr)["title"] != "Zdravo" || fieldsOf(sr)["summary"] != nil {
		t.Errorf("sr: %v", sr)
	}
	if got := fieldsOf(sr)["gallery"].([]any)[1].(obj)["alt"]; got != "Lice" {
		t.Errorf("the alternative text in sr: %v", got)
	}
	if got := a.code(t, "", "/content/article/"+english+"?locale=sr"); got != "not_found" {
		t.Errorf("an entry without the language: %s", got)
	}
	back := a.read(t, "", "/content/article/"+english+"?locale=sr&fallback=default")
	if back["locale"] != "en" || fieldsOf(back)["title"] != "Only English" {
		t.Errorf("fallback: %v", back)
	}
	list := data(a.read(t, "", "/content/article?locale=sr&sort=title"))
	wantSame(t, "the list in sr", apiTitles(list), []string{"Zdravo"})
	list = data(a.read(t, "", "/content/article?locale=sr&fallback=default&sort=title"))
	wantSame(t, "the list with fallback", apiTitles(list), []string{"Only English", "Zdravo"})
	// A type without languages takes the parameters and has no language.
	author := a.read(t, "", "/content/author/"+ana+"?locale=sr&fallback=default")
	if author["locale"] != nil || fieldsOf(author)["title"] != "Ana" {
		t.Errorf("an author: %v", author)
	}

	// include.
	got = a.read(t, "", path+"?include=author,author.photo,content.person,authors")
	included, _ := fieldsOf(got)["author"].(obj)
	if fieldsOf(included)["title"] != "Ana" || included["published_at"] == nil ||
		fieldsOf(included)["photo"].(obj)["alt"] != "A face" {
		t.Errorf("the included author is %v", included)
	}
	if many := fieldsOf(got)["authors"].([]any); len(many) != 1 || fieldsOf(many[0].(obj))["title"] != "Ana" {
		t.Errorf("the included authors are %v", many)
	}
	person, _ := fieldsOf(got)["content"].([]any)[1].(obj)["data"].(obj)["person"].(obj)
	if fieldsOf(person)["title"] != "Ana" {
		t.Errorf("the person of the card is %v", person)
	}

	// fields.
	wantSame(t, "only some fields", fieldsOf(a.read(t, "", path+"?fields=views,title")),
		obj{"title": "Hello", "views": "5"})

	// Publishing again keeps the time of the first publishing. A draft does not
	// show, also not its time.
	before := a.read(t, "", path)
	saved := s.mustSave(s.writer, s.get(both.GetId()), obj{"views": "6"}, nil)
	if after := a.read(t, "", path); after["updated_at"] != before["updated_at"] || fieldsOf(after)["views"] != "5" {
		t.Errorf("a draft changed the published entry: %v", after)
	}
	draft := a.read(t, s.preview, path+"?status=draft")
	if draft["status"] != "changed" || fieldsOf(draft)["views"] != "6" || draft["updated_at"] == before["updated_at"] {
		t.Errorf("the draft is %v", draft)
	}
	s.mustPublish(saved, "en", "sr")
	after := a.read(t, "", path)
	if after["published_at"] != before["published_at"] || after["updated_at"] == before["updated_at"] ||
		fieldsOf(after)["views"] != "6" {
		t.Errorf("published again: %v, before %v", after, before)
	}
	drafts := data(a.read(t, s.preview, "/content/author?status=draft&sort=title"))
	wantSame(t, "the drafts", apiTitles(drafts), []string{"Ana", "Draft"})
	if drafts[1]["published_at"] != nil || drafts[1]["status"] != "draft" {
		t.Errorf("a draft that was never published: %v", drafts[1])
	}

	// A type of the kind single.
	if got := a.code(t, "", "/content/home"); got != "not_found" {
		t.Errorf("a single type without a published entry: %s", got)
	}
	home := s.put("home", obj{"title": "Start", "featured": both.GetId()}, nil)
	one := a.read(t, "", "/content/home?include=featured.author")
	featured, _ := fieldsOf(one)["featured"].(obj)
	if one["id"] != home.GetId() || fieldsOf(fieldsOf(featured)["author"].(obj))["title"] != "Ana" {
		t.Errorf("the single entry: %v", one)
	}
}

func wantSame(t testing.TB, what string, got, want any) {
	t.Helper()
	x, err := json.Marshal(got)
	must(t, err)
	y, err := json.Marshal(want)
	must(t, err)
	if string(x) != string(y) {
		t.Errorf("%s: %s, want %s", what, x, y)
	}
}

// Nothing that the website cannot see is in any answer.
func TestAPIShowsNothingHidden(t *testing.T) {
	s := newSite(t)
	a := s.app
	ctx := context.Background()
	_, err := s.editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "fr", Name: "LEAK_language"})
	must(t, err)
	gone := s.makeType("leaktype", textField("title")).GetId()
	block := s.makeBlockType("leakblock", textField("title"))
	s.alter("article", func(t *cmsyv1.ContentType) {
		t.Fields = append(t.Fields, textField("leakfield"), relationField("leakrelation", gone, false))
		for _, f := range t.Fields {
			if f.GetName() == "content" {
				f.GetBlocks().BlockTypeIds = append(f.GetBlocks().BlockTypeIds, block.GetId())
			}
		}
	})
	s.alter("card", func(t *cmsyv1.ContentType) { t.Fields = append(t.Fields, textField("leakpart")) })

	gonePublished := s.put("leaktype", obj{"title": "LEAK_hidden_type"}, nil).GetId()
	secret := s.put("secret", obj{"title": "PRIVATE_entry", "slug": "private-entry"}, nil).GetId()
	hiddenAuthor := s.mustCreate("author", obj{"title": "LEAK_unpublished", "slug": "u"}, nil).GetId()
	draftOnly := s.mustCreate("article", nil, map[string]obj{"en": {"title": "LEAK_draft", "slug": "leak-draft"}})
	removed := s.put("article", nil, map[string]obj{"en": {"title": "LEAK_removed", "slug": "leak-removed"}})
	s.unpublish(removed)

	card := s.block("card", obj{"title": "shown", "leakpart": "LEAK_hidden_part", "person": hiddenAuthor, "hidden_person": secret})
	entry := s.put("article", obj{
		"leakfield": "LEAK_hidden_field", "leakrelation": gonePublished, "source": secret, "sources": []any{secret},
		"author": hiddenAuthor, "related": []any{draftOnly.GetId(), removed.GetId()},
		"content": []any{card, s.block("leakblock", obj{"title": "LEAK_hidden_block"})},
	}, map[string]obj{
		"en": {"title": "Shown", "slug": "shown"},
		"fr": {"title": "LEAK_hidden_language", "slug": "fr"},
		"sr": {"title": "LEAK_unpublished_language", "slug": "leak-sr"},
	})
	s.unpublish(s.get(entry.GetId()), "sr")

	s.setFieldHidden("article", "leakfield", true)
	s.setFieldHidden("article", "leakrelation", true)
	s.setFieldHidden("card", "leakpart", true)
	s.alter("leakblock", func(t *cmsyv1.ContentType) { t.Hidden = true })
	s.alter("leaktype", func(t *cmsyv1.ContentType) { t.Hidden = true })
	_, err = s.editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{
		Code: "fr", Name: proto.String("LEAK_language"), Hidden: proto.Bool(true),
	})
	must(t, err)

	include := "include=author,author.photo,related,content.person,content.hidden_person,source,sources"
	paths := []string{
		"/content/article", "/content/article/" + entry.GetId(), "/content/article?richtext=both&fallback=default&locale=sr",
		"/content/home", "/sync/article", "/sync/article?locale=sr", "/sync/article?locale=sr&fallback=default",
		"/sync/author", "/schema", "/openapi.json",
		"/content/article" + query("filter[content][null]", "false", "filter[title][contains]", "h"),
	}
	refused := map[string]string{
		"/content/article?filter%5Bleakfield%5D%5Beq%5D=x":         "invalid_parameter filter[leakfield][eq]",
		"/content/article?filter%5Bleakrelation%5D%5Bnull%5D=true": "invalid_parameter filter[leakrelation][null]",
		"/content/article?sort=leakfield":                          "invalid_parameter sort",
		"/content/article?fields=leakfield":                        "invalid_parameter fields",
		"/content/article?include=leakrelation":                    "invalid_parameter include",
		"/content/article?include=content.leakpart":                "invalid_parameter include",
		"/content/article?locale=fr":                               "invalid_parameter locale",
		"/content/leaktype":                                        "not_found",
		"/content/leakblock":                                       "not_found",
		"/sync/leaktype":                                           "not_found",
		"/content/article/" + draftOnly.GetId():                    "not_found",
		"/content/article/" + removed.GetId():                      "not_found",
		"/content/article/" + gonePublished:                        "not_found",
	}
	for _, token := range []string{"", s.published, s.preview} {
		all := paths
		// Without a token, the private type cannot be included.
		if token != "" {
			all = append(slices.Clone(all), "/content/article?"+include, "/content/article?"+include+"&locale=en")
		} else {
			all = append(slices.Clone(all), "/content/article?include=author,author.photo,related,content.person")
		}
		for _, path := range all {
			res := a.apiGet(t, token, path)
			if res.status != http.StatusOK && (path != "/content/home" || res.status != http.StatusNotFound) {
				t.Errorf("GET %s: %d %s", path, res.status, res.body)
			}
			text := string(res.body)
			marks := []string{"LEAK_", "leakfield", "leakrelation", "leakpart", "leakblock", "leaktype", "leak-"}
			if token == "" {
				marks = append(marks, "PRIVATE_", "private-entry", `"secret"`, "entry.secret", "ref.secret", `"fr"`, secret)
			}
			marks = append(marks, hiddenAuthor, draftOnly.GetId())
			for _, mark := range marks {
				// The IDs of entries that were removed are in the change feed.
				if strings.HasPrefix(path, "/sync/") && mark == draftOnly.GetId() {
					continue
				}
				if strings.Contains(text, mark) {
					t.Errorf("GET %s with %.8q shows %q: %s", path, token, mark, text)
				}
			}
		}
		for path, want := range refused {
			got := a.code(t, token, path)
			// Without a token, a type that does not exist needs a token.
			if token == "" && (strings.Contains(path, "leaktype") || strings.Contains(path, "leakblock")) &&
				!strings.Contains(path, "content/article") {
				want = "token_required"
			}
			if got != want {
				t.Errorf("GET %s with %.8q: %s, want %s", path, token, got, want)
			}
		}
	}
	// Drafts show what is not published, but nothing hidden.
	for _, path := range []string{"/content/article?status=draft&" + include, "/content/article?status=draft&locale=sr&fallback=default"} {
		text := string(a.apiGet(t, s.preview, path).body)
		for _, mark := range []string{
			"LEAK_hidden", "LEAK_language", "leakfield", "leakrelation", "leakpart", "leakblock", "leaktype",
		} {
			if strings.Contains(text, mark) {
				t.Errorf("GET %s shows %q: %s", path, mark, text)
			}
		}
		if !strings.Contains(text, "LEAK_draft") {
			t.Errorf("the drafts are not in %s: %s", path, text)
		}
	}
}

func TestAPIParameters(t *testing.T) {
	s := newSite(t)
	a := s.app
	for _, path := range []string{"/schema?locale=en", "/openapi.json?x=1"} {
		if got := a.code(t, "", path); !strings.HasPrefix(got, "invalid_parameter ") {
			t.Errorf("GET %s: %s", path, got)
		}
	}
	ana := s.put("author", obj{"title": "Ana", "slug": "ana"}, nil).GetId()
	for _, slug := range []string{"one", "two", "three"} {
		s.put("article", obj{"author": ana}, map[string]obj{"en": {"title": slug, "slug": slug}})
	}
	bad := func(path, want string) {
		t.Helper()
		if got := a.code(t, s.preview, path); got != want {
			t.Errorf("GET %s: %s, want %s", path, got, want)
		}
	}
	for path, parameter := range map[string]string{
		"?nothing=1": "nothing", "?locale=en&locale=en": "locale", "?locale=": "locale", "?locale=de": "locale",
		"?fallback=en": "fallback", "?richtext=xml": "richtext", "?fields=": "fields", "?fields=title,,slug": "fields",
		"?fields=nothing": "fields", "?limit=0": "limit", "?limit=101": "limit", "?limit=x": "limit",
		"?limit=05": "limit", "?status=all": "status", "?sort=nothing": "sort", "?sort=body": "sort",
		"?sort=tags": "sort", "?sort=author": "sort", "?sort=title,title": "sort",
		"?sort=title,-title": "sort", "?sort=title,views,day,at": "sort", "?cursor=x": "cursor",
		"?since=x": "since", "?include=title": "include", "?include=author.title": "include",
		"?include=related.related.related": "include", "?include=content": "include",
		"?include=author.photo.title": "include", "?include=author&fields=title": "include",
		"?include=a,b,c,d,e,f,g,h,i,j,k": "include", "?filter=1": "filter",
		"?filter%5Btitle%5D=x": "filter[title]", "?%zz": "", "?a;b": "",
		query("filter[nothing][eq]", "1"):                         "filter[nothing][eq]",
		query("filter[title][lt]", "1"):                           "filter[title][lt]",
		query("filter[body][eq]", "1"):                            "filter[body][eq]",
		query("filter[views][eq]", "1.5"):                         "filter[views][eq]",
		query("filter[views][in]", "1,x"):                         "filter[views][in]",
		query("filter[price][eq]", "1e3"):                         "filter[price][eq]",
		query("filter[day][gt]", "2026"):                          "filter[day][gt]",
		query("filter[at][gt]", "2026-01-01"):                     "filter[at][gt]",
		query("filter[author][eq]", "ana"):                        "filter[author][eq]",
		query("filter[id][eq]", "1"):                              "filter[id][eq]",
		query("filter[id][null]", "true"):                         "filter[id][null]",
		query("filter[slug][eq]", "A B"):                          "filter[slug][eq]",
		query("filter[title][eq]", ""):                            "filter[title][eq]",
		query("filter[title][eq]", "a\x00"):                       "filter[title][eq]",
		query("filter[title][contains]", ""):                      "filter[title][contains]",
		query("filter[title][in]", `a\b`):                         "filter[title][in]",
		query("filter[title][in]", strings.Repeat("a,", 100)+"a"): "filter[title][in]",
		query("filter[featured][eq]", "yes"):                      "filter[featured][eq]",
		query("filter[author][null]", "1"):                        "filter[author][null]",
		query("filter[published_at][eq]", "now"):                  "filter[published_at][eq]",
	} {
		bad("/content/article"+path, strings.TrimSpace("invalid_parameter "+parameter))
	}
	many := []string{}
	for _, op := range []string{"eq", "ne", "lt", "lte", "gt", "gte", "null"} {
		for _, name := range []string{"views", "price", "day"} {
			value := map[string]string{"views": "1", "price": "1", "day": "2026-01-01"}[name]
			if op == "null" {
				value = "true"
			}
			many = append(many, "filter["+name+"]["+op+"]", value)
		}
	}
	bad("/content/article"+query(many...), "invalid_parameter filter")
	bad("/content/article/"+ana+"?limit=1", "invalid_parameter limit")
	bad("/content/home?sort=title", "invalid_parameter sort")
	bad("/content/home?cursor=x", "invalid_parameter cursor")
	bad("/sync/article?include=author", "invalid_parameter include")
	bad("/sync/article?sort=title", "invalid_parameter sort")
	bad("/sync/article?status=published", "invalid_parameter status")
	bad("/sync/article?limit=501", "invalid_parameter limit")
	bad("/sync/article?since=x", "invalid_parameter since")
	bad("/schema?locale=en", "invalid_parameter locale")
	bad("/openapi.json?x=1", "invalid_parameter x")

	// A cursor is only for the request that gave it.
	page := a.read(t, "", "/content/article?limit=2&sort=title")
	cursor, _ := page["next_cursor"].(string)
	if cursor == "" {
		t.Fatalf("there is no cursor: %v", page)
	}
	next := a.read(t, "", "/content/article"+query("limit", "1", "sort", "title", "cursor", cursor))
	wantSame(t, "the next page", apiTitles(data(next)), []string{"two"})
	if next["next_cursor"] != nil {
		t.Errorf("a cursor after the last page: %v", next["next_cursor"])
	}
	for _, other := range [][]string{
		{"sort", "-title"},
		{"sort", "title", "locale", "sr"},
		{"sort", "title", "filter[title][ne]", "x"},
		{"sort", "title,id"},
	} {
		bad("/content/article"+query(append(other, "cursor", cursor)...), "invalid_parameter cursor")
	}
	bad("/content/author"+query("sort", "title", "cursor", cursor), "invalid_parameter cursor")
	bad("/content/article"+query("sort", "title", "cursor", cursor+"x"), "invalid_parameter cursor")
}

// An answer includes at most 1000 entries. Each of them counts at each place.
func TestAPIIncludeLimit(t *testing.T) {
	s := newSite(t)
	a := s.app
	cards := []any{}
	for i := range 11 {
		id := s.put("author", obj{"title": "P", "slug": "p-" + strconv.Itoa(i)}, nil).GetId()
		cards = append(cards, s.block("card", obj{"person": id}))
	}
	// The same 11 authors in each of 91 entries: 1001 places.
	for i := range 91 {
		for _, c := range cards {
			c.(obj)["id"] = newBlockID()
		}
		s.put("article", obj{"content": cards}, map[string]obj{"en": {"title": "t", "slug": "t-" + strconv.Itoa(i)}})
	}
	if got := a.code(t, "", "/content/article?limit=90&include=content.person"); got != "OK" {
		t.Errorf("990 included entries: %s", got)
	}
	if got := a.code(t, "", "/content/article?limit=91&include=content.person"); got != "too_many_included" {
		t.Errorf("1001 included entries: %s", got)
	}
	// An included entry counts again for each entry that has it.
	first := data(a.read(t, "", "/content/article?limit=1&fields=title"))[0]["id"]
	for i := range 2 {
		list := []any{}
		for _, e := range data(a.read(t, "", "/content/article?limit=50&sort=published_at&fields=title")) {
			list = append(list, e["id"])
		}
		s.put("article", obj{"related": list}, map[string]obj{"en": {"title": "wide", "slug": "w-" + strconv.Itoa(i)}})
	}
	if got := a.code(t, "", "/content/article/"+first.(string)+"?include=related.content.person"); got != "OK" {
		t.Errorf("one entry: %s", got)
	}
	path := "/content/article" + query("include", "related.content.person", "filter[title][eq]", "wide")
	if got := a.code(t, "", path); got != "too_many_included" {
		t.Errorf("a nested include: %s", got)
	}
}
