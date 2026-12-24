//go:build integration

// Helpers for the tests of the content API, and a tenant with all field kinds.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

func (b *browser) tokens() cmsyv1connect.ApiTokenServiceClient {
	return cmsyv1connect.NewApiTokenServiceClient(b.rpc)
}

// apiToken makes a token of the tenant of the browser.
func apiToken(t testing.TB, b *browser, kind cmsyv1.ApiTokenKind) string {
	t.Helper()
	res, err := b.tokens().CreateApiToken(context.Background(), &cmsyv1.CreateApiTokenRequest{Name: "test", Kind: kind})
	must(t, err)
	return res.GetSecret()
}

// expire ends a token. Only the role of its tenant sees it, so the owner of
// the table turns the forced row-level security off for this one change.
func (a *app) expire(t testing.TB, token string) {
	t.Helper()
	a.sql(t, func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, "RESET ROLE"); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			const table = "ALTER TABLE platform.api_tokens "
			if _, err := tx.Exec(ctx, table+"NO FORCE ROW LEVEL SECURITY"); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE platform.api_tokens SET expires_at = now() - interval '1 second'
				WHERE hint = $1`, token[len(token)-4:])
			if err != nil || tag.RowsAffected() == 0 {
				return fmt.Errorf("no token got an end: %w", err)
			}
			_, err = tx.Exec(ctx, table+"FORCE ROW LEVEL SECURITY")
			return err
		})
	})
}

func publishedToken(t testing.TB, b *browser) string {
	t.Helper()
	return apiToken(t, b, cmsyv1.ApiTokenKind_API_TOKEN_KIND_PUBLISHED)
}

func previewToken(t testing.TB, b *browser) string {
	t.Helper()
	return apiToken(t, b, cmsyv1.ApiTokenKind_API_TOKEN_KIND_PREVIEW)
}

// apiGet reads a path of the content API of the tenant "a". An empty token sends
// none.
func (a *app) apiGet(t testing.TB, token, path string, header ...string) fetched {
	t.Helper()
	if token != "" {
		header = append(header, "Authorization", "Bearer "+token)
	}
	return a.get(t, "/api/v1/a"+path, header...)
}

// read gives the JSON of an answer with the status 200.
func (a *app) read(t testing.TB, token, path string) obj {
	t.Helper()
	res := a.apiGet(t, token, path)
	if res.status != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, res.status, res.body)
	}
	var out obj
	must(t, json.Unmarshal(res.body, &out))
	return out
}

// code gives the status and the code of a problem, for example "404 not_found".
func (a *app) code(t testing.TB, token, path string) string {
	t.Helper()
	return problemCode(t, a.apiGet(t, token, path))
}

func problemCode(t testing.TB, res fetched) string {
	t.Helper()
	var out struct {
		Code, Parameter string
		Status          int
	}
	if res.status >= http.StatusBadRequest {
		if got := res.header.Get("Content-Type"); got != "application/problem+json" {
			t.Errorf("the content type of an error is %q: %s", got, res.body)
		}
		must(t, json.Unmarshal(res.body, &out))
		if out.Status != res.status {
			t.Errorf("the problem has the status %d, the answer %d", out.Status, res.status)
		}
	}
	text := http.StatusText(res.status)
	if out.Code != "" {
		text = out.Code
	}
	if out.Parameter != "" {
		text += " " + out.Parameter
	}
	return text
}

// data gives the entries of a list answer.
func data(page obj) []obj {
	list, _ := page["data"].([]any)
	out := make([]obj, len(list))
	for i, e := range list {
		out[i], _ = e.(obj)
	}
	return out
}

func fieldsOf(entry obj) obj {
	out, _ := entry["fields"].(obj)
	return out
}

// apiTitles gives the title of each entry.
func apiTitles(entries []obj) []string {
	out := []string{}
	for _, e := range entries {
		title, _ := fieldsOf(e)["title"].(string)
		out = append(out, title)
	}
	return out
}

func query(pairs ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Add(pairs[i], pairs[i+1])
	}
	return "?" + q.Encode()
}

// Field kinds without a helper in the other tests.
func slugField(options ...fieldOption) *cmsyv1.Field {
	return newField("slug", &cmsyv1.Field{Settings: &cmsyv1.Field_Slug{Slug: &cmsyv1.SlugSettings{}}}, options)
}

func longField(name string, options ...fieldOption) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}}}, options)
}

func integerField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{}}}, nil)
}

func decimalField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{}}}, nil)
}

func booleanField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Boolean{Boolean: &cmsyv1.BooleanSettings{}}}, nil)
}

func dateField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Date{Date: &cmsyv1.DateSettings{}}}, nil)
}

func dateTimeField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_DateTime{DateTime: &cmsyv1.DateTimeSettings{}}}, nil)
}

func selectField(name string, many bool, values ...string) *cmsyv1.Field {
	options := &cmsyv1.SelectSettings{Multiple: many}
	for _, v := range values {
		options.Options = append(options.Options, &cmsyv1.SelectOption{Value: v, Label: v})
	}
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Select{Select: options}}, nil)
}

func publicType(t *cmsyv1.ContentType) { t.Public = true }

// site is a tenant with all field kinds: the public types "article", "author"
// and "home", the type "secret" that is not public, and the block types "card"
// and "section", whose blocks have cards.
type site struct {
	*cms
	published, preview string
	photo, clip        *cmsyv1.Asset
}

// newSite makes the types without entries.
func newSite(t *testing.T) *site {
	t.Helper()
	c := newCMS(t)
	s := &site{cms: c}
	s.published, s.preview = publishedToken(t, c.admin.browser), previewToken(t, c.admin.browser)
	s.photo = c.writer.upload(t, "photo.jpg", testfiles.JPEG(t, 40, 30))
	s.clip = c.writer.upload(t, "clip.jpg", testfiles.JPEG(t, 20, 10))

	secret := c.makeType("secret", textField("title"), slugField()).GetId()
	author := c.makeType("author", textField("title"), slugField(), mediaField("photo", false)).GetId()
	card := c.makeBlockType("card", textField("title"), relationField("person", author, false),
		mediaField("picture", false), relationField("hidden_person", secret, false))
	section := c.makeBlockType("section", textField("heading"), blocksField("cards", []*cmsyv1.ContentType{card}))
	article := c.makeType("article", textField("title", translated), slugField(translated),
		richField("body"), longField("summary", translated), integerField("views"), decimalField("price"),
		booleanField("featured"), dateField("day"), dateTimeField("at"), selectField("color", false, "red", "green"),
		selectField("tags", true, "a", "b", "c"), relationField("author", author, false),
		relationField("authors", author, true, translated), relationField("source", secret, false),
		relationField("sources", secret, true), mediaField("cover", false), mediaField("gallery", true),
		blocksField("content", []*cmsyv1.ContentType{section, card}))
	c.alter("article", func(t *cmsyv1.ContentType) {
		t.Fields = append(t.Fields, relationField("related", article.GetId(), true))
	})
	c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE, "home", textField("title"),
		relationField("featured", article.GetId(), false))
	for _, name := range []string{"author", "article", "home"} {
		c.alter(name, publicType)
	}
	return s
}

// put creates and publishes an entry, with the languages.
func (s *site) put(typ string, shared obj, languages map[string]obj) *cmsyv1.Entry {
	s.t.Helper()
	var locales []string
	for code := range languages {
		locales = append(locales, code)
	}
	return s.mustPublish(s.mustCreate(typ, shared, languages), locales...)
}

func newBlockID() string { return uuid.NewV7().String() }
