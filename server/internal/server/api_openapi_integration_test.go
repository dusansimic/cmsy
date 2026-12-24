//go:build integration

// /openapi.json is a valid OpenAPI 3.1 document, and the answers match its
// schemas.
package server

import (
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/santhosh-tekuri/jsonschema/v6"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// document is the OpenAPI document of one kind of access.
type document struct {
	raw      obj
	compiler *jsonschema.Compiler
}

func (a *app) openAPI(t testing.TB, token string) document {
	t.Helper()
	res := a.apiGet(t, token, "/openapi.json")
	if res.status != 200 {
		t.Fatalf("/openapi.json: %d %s", res.status, res.body)
	}
	loaded, err := openapi3.NewLoader().LoadFromData(res.body)
	must(t, err)
	if err := loaded.Validate(context.Background()); err != nil {
		t.Fatalf("the OpenAPI document is not valid: %v\n%s", err, res.body)
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(res.body))
	must(t, err)
	d := document{compiler: jsonschema.NewCompiler()}
	d.raw, _ = value.(map[string]any)
	d.compiler.AssertFormat()
	must(t, d.compiler.AddResource("openapi.json", value))
	return d
}

// pointer writes a part of a JSON pointer.
var pointer = strings.NewReplacer("~", "~0", "/", "~1", "{", "%7B", "}", "%7D")

// check validates the answer of a request against the schema of the operation
// in the document. template is the path in the document.
func (d document) check(t testing.TB, a *app, token, template, path string) {
	t.Helper()
	res := a.apiGet(t, token, path)
	content := "application/json"
	if res.status >= 400 {
		content = "application/problem+json"
	}
	at := "openapi.json#/paths/" + pointer.Replace(template) + "/get/responses/" +
		strconv.Itoa(res.status) + "/content/" + pointer.Replace(content) + "/schema"
	schema, err := d.compiler.Compile(at)
	if err != nil {
		t.Errorf("GET %s: %d has no schema: %v: %s", path, res.status, err, res.body)
		return
	}
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(res.body))
	must(t, err)
	if err := schema.Validate(value); err != nil {
		t.Errorf("GET %s does not match its schema: %v\n%s", path, err, res.body)
	}
}

// parameters gives the names of the query parameters of an operation.
func (d document) parameters(template string) []string {
	var out []string
	list, _ := d.raw["paths"].(map[string]any)[template].(map[string]any)["get"].(map[string]any)["parameters"].([]any)
	for _, p := range list {
		if p := p.(map[string]any); p["in"] == "query" {
			out = append(out, p["name"].(string))
		}
	}
	return out
}

func TestAPIOpenAPI(t *testing.T) {
	s := newSite(t)
	a := s.app
	ana := s.put("author", obj{"title": "Ana", "slug": "ana", "photo": s.photo.GetId()}, nil).GetId()
	secret := s.put("secret", obj{"title": "S", "slug": "s"}, nil).GetId()
	body := obj{"type": "doc", "content": []any{
		obj{"type": "heading", "attrs": obj{"level": 2}, "content": []any{obj{"type": "text", "text": "H"}}},
		obj{"type": "image", "attrs": obj{"asset": s.photo.GetId()}},
	}}
	card := s.block("card", obj{"title": "Card", "person": ana, "picture": s.clip.GetId(), "hidden_person": secret})
	section := s.block("section", obj{"heading": "Head", "cards": []any{s.block("card", obj{"person": ana})}})
	full := s.put("article", obj{
		"body": body, "views": "-5", "price": "1.50", "featured": true, "day": "2026-01-02",
		"at": "2026-01-02T03:04:05.000001Z", "color": "red", "tags": []any{"a"}, "author": ana, "source": secret,
		"sources": []any{secret}, "cover": s.photo.GetId(), "gallery": []any{s.clip.GetId()},
		"content": []any{section, card},
	}, map[string]obj{
		"en": {"title": "Full", "slug": "full", "summary": "Sum", "authors": []any{ana}},
	}).GetId()
	s.put("article", obj{"related": []any{full}}, map[string]obj{"en": {"title": "Empty", "slug": "empty"}})
	s.put("home", obj{"title": "Home", "featured": full}, nil)
	removed := s.put("article", nil, map[string]obj{"en": {"title": "Removed", "slug": "removed"}})
	s.unpublish(removed)

	for _, token := range []string{"", s.published, s.preview} {
		d := a.openAPI(t, token)
		include := "include=author.photo,related.author,content.person,authors"
		if token != "" {
			include += ",source,sources,content.hidden_person"
		}
		for template, paths := range map[string][]string{
			"/content/article": {
				"/content/article", "/content/article?" + include, "/content/article?richtext=html&" + include,
				"/content/article?richtext=both&fields=body,content", "/content/article?limit=1&sort=title",
				"/content/article?x=1",
			},
			"/content/article/{id}": {
				"/content/article/" + full, "/content/article/" + full + "?" + include,
				"/content/article/" + removed.GetId(),
			},
			"/content/author":      {"/content/author"},
			"/content/author/{id}": {"/content/author/" + ana},
			"/content/home":        {"/content/home", "/content/home?include=featured.author"},
			"/sync/article":        {"/sync/article", "/sync/article?limit=1"},
			"/sync/author":         {"/sync/author?richtext=html"},
			"/schema":              {"/schema"},
			"/openapi.json":        {"/openapi.json"},
		} {
			for _, path := range paths {
				d.check(t, a, token, template, path)
				if token == s.preview && !strings.HasPrefix(template, "/sync") && !strings.Contains(template, "schema") &&
					!strings.Contains(template, "openapi") && !strings.Contains(path, "x=1") {
					join := "?"
					if strings.Contains(path, "?") {
						join = "&"
					}
					if !strings.Contains(path, removed.GetId()) {
						d.check(t, a, token, template, path+join+"status=draft")
					}
				}
			}
		}

		// Each documented parameter exists, and a preview has status.
		names := d.parameters("/content/article")
		if slices.Contains(names, "status") != (token != "") {
			t.Errorf("status with %.8q: %v", token, names)
		}
		for _, name := range []string{"filter[views][gte]", "filter[tags][contains]", "filter[content][null]", "sort", "cursor"} {
			if !slices.Contains(names, name) {
				t.Errorf("the parameter %s is not in the document", name)
			}
		}
		values := map[string]string{
			"eq": "1", "ne": "1", "in": "1", "lt": "1", "lte": "1", "gt": "1", "gte": "1", "null": "true",
			"contains": "a",
		}
		special := map[string]string{
			"day": "2026-01-01", "at": "2026-01-01T00:00:00Z", "published_at": "2026-01-01T00:00:00Z",
			"updated_at": "2026-01-01T00:00:00Z", "id": full, "author": ana, "authors": ana, "source": secret,
			"sources": secret, "cover": s.photo.GetId(), "gallery": s.photo.GetId(), "related": full, "featured": "true",
		}
		for _, name := range names {
			field, op, ok := strings.Cut(strings.TrimPrefix(name, "filter["), "][")
			if !ok {
				continue
			}
			op = strings.TrimSuffix(op, "]")
			value := values[op]
			if v, found := special[field]; found && op != "null" {
				value = v
			}
			if got := a.code(t, token, "/content/article"+query(name, value)); got != "OK" {
				t.Errorf("the documented parameter %s=%s: %s", name, value, got)
			}
		}
	}

	// Without a token, only the public types are in the documents.
	for _, path := range []string{"/schema", "/openapi.json"} {
		if text := string(a.apiGet(t, "", path).body); strings.Contains(text, `"secret"`) {
			t.Errorf("%s shows the type that is not public: %s", path, text)
		}
		if text := string(a.apiGet(t, s.published, path).body); !strings.Contains(text, "secret") {
			t.Errorf("%s with a token does not show all types", path)
		}
	}
	for _, name := range []string{"article", "author", "home"} {
		s.alter(name, func(t *cmsyv1.ContentType) { t.Public = false })
	}
	for _, path := range []string{"/schema", "/openapi.json"} {
		if got := a.code(t, "", path); got != "token_required" {
			t.Errorf("%s without a public type: %s", path, got)
		}
	}
}
