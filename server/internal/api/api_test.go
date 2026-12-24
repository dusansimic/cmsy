package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// wantProblem gives the problem of an error, and stops for another error.
func wantProblem(t testing.TB, err error) *problem {
	t.Helper()
	p, ok := errors.AsType[*problem](err)
	if !ok {
		t.Fatalf("got %v, want a problem", err)
	}
	return p
}

func TestParseParams(t *testing.T) {
	got, err := parseParams("locale=sr&fallback=default&richtext=both&fields=a,b&include=a.b&status=draft"+
		"&limit=100&cursor=c&sort=-a,id&filter[a][eq]=x&filter[a][ne]=", listParams, maxLimit)
	if err != nil {
		t.Fatal(err)
	}
	want := params{
		locale: "sr", fallback: true, richText: richBoth, fields: []string{"a", "b"}, include: []string{"a.b"},
		draft: true, limit: 100, cursor: "c", sort: []string{"-a", "id"},
		filters: []content.Filter{{Name: "a", Op: "eq", Value: "x"}, {Name: "a", Op: "ne", Value: ""}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if got, err := parseParams("", entryParams, 0); err != nil || got.richText != richJSON || got.draft {
		t.Errorf("no parameters: %+v, %v", got, err)
	}

	for query, parameter := range map[string]string{
		"x=1": "x", "token=a": "token", "Locale=en": "Locale", "locale=en&locale=en": "locale", "locale=": "locale",
		"fallback=en": "fallback", "richtext=xml": "richtext", "status=all": "status", "fields=a,": "fields",
		"limit=0": "limit", "limit=101": "limit", "limit=+1": "limit", "limit=01": "limit", "limit=a": "limit",
		"since=a": "since", "filter=1": "filter", "filter[a]=1": "filter[a]", "filter[A][eq]=1": "filter[A][eq]",
		"filter[a][eq]=1&filter[a][eq]=2": "filter[a][eq]", "locale=%zz": "",
	} {
		_, err := parseParams(query, listParams, maxLimit)
		if p := wantProblem(t, err); p.Status != http.StatusBadRequest || p.Parameter != parameter {
			t.Errorf("%q: %d %q, want 400 %q", query, p.Status, p.Parameter, parameter)
		}
	}
	// The feed has no include, filters or cursor.
	for _, query := range []string{"include=a", "cursor=a", "sort=id", "status=draft", "filter[a][eq]=1"} {
		if _, err := parseParams(query, syncParams, maxSyncLimit); err == nil {
			t.Errorf("the feed accepts %q", query)
		}
	}
}

// Any query gives the parameters in their limits, or a 400.
func FuzzParseParams(f *testing.F) {
	for _, seed := range []string{
		"", "locale=sr&fallback=default", "limit=100&cursor=abc&sort=-a,b,c", "filter[a][in]=1,2&filter[b][null]=true",
		"fields=a,b&include=c.d&richtext=html&status=draft", "since=abc&limit=500", "a;b", "%", "filter[][]=",
	} {
		f.Add(seed)
	}
	routes := []struct {
		allowed []string
		most    int
	}{{entryParams, 0}, {listParams, maxLimit}, {syncParams, maxSyncLimit}}
	f.Fuzz(func(t *testing.T, query string) {
		for _, route := range routes {
			got, err := parseParams(query, route.allowed, route.most)
			if err != nil {
				if p := wantProblem(t, err); p.Status != http.StatusBadRequest {
					t.Fatalf("%q: status %d", query, p.Status)
				}
				continue
			}
			if got.limit < 0 || got.limit > route.most || len(got.filters) > content.MaxFilters ||
				!slices.Contains([]string{richJSON, richHTML, richBoth}, got.richText) {
				t.Fatalf("%q: %+v", query, got)
			}
			if !slices.Contains(route.allowed, paramCursor) && (got.cursor != "" || got.filters != nil || got.sort != nil) {
				t.Fatalf("%q: a parameter of another route: %+v", query, got)
			}
		}
	})
}

// Any token of the feed is refused or read without a change.
func FuzzReadPosition(f *testing.F) {
	f.Add(position{Origin: "o", Schema: 3, Seq: 5, Start: 2, Hash: "h"}.token())
	f.Add(base64.RawURLEncoding.EncodeToString([]byte(`{"n":-1}`)))
	f.Add("not a token")
	f.Fuzz(func(t *testing.T, token string) {
		p, ok := readPosition(token)
		if !ok {
			return
		}
		if p.Seq < 0 || p.Start < 0 {
			t.Fatalf("%q: %+v", token, p)
		}
		// Unknown members and long values can make a second form longer than the
		// limit, which only a changed token has.
		again, ok := readPosition(p.token())
		if ok && again != p {
			t.Fatalf("%q: %+v and %+v", token, p, again)
		}
	})
}

func TestPositionCheck(t *testing.T) {
	feed := content.Feed{ID: uuid.NewV4(), Last: 10, RemovedThrough: 4}
	from := origin(feed, "https://cms.example.com")
	restored, moved := feed, feed
	restored.Table++
	moved.ID = uuid.NewV4()
	good := position{Origin: from, Schema: 2, Seq: 10}
	for name, tc := range map[string]struct {
		change  func(*position)
		expired bool
	}{
		"the newest":                  {func(*position) {}, false},
		"at the removed number":       {func(p *position) { p.Seq = 4 }, false},
		"before the removed number":   {func(p *position) { p.Seq = 3 }, true},
		"a first read in pages":       {func(p *position) { p.Seq, p.Start = 1, 9 }, false},
		"a first read before removal": {func(p *position) { p.Seq, p.Start = 1, 3 }, true},
		"after the newest":            {func(p *position) { p.Seq = 11 }, true},
		"another feed":                {func(p *position) { p.Origin = origin(moved, "https://cms.example.com") }, true},
		"a restored table":            {func(p *position) { p.Origin = origin(restored, "https://cms.example.com") }, true},
		"another public address":      {func(p *position) { p.Origin = origin(feed, "https://new.example.com") }, true},
		"other types":                 {func(p *position) { p.Schema = 1 }, true},
	} {
		p := good
		tc.change(&p)
		err := p.check(from, feed, 2)
		if tc.expired != (err != nil) {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil {
			if p := wantProblem(t, err); p.Status != http.StatusGone || p.Code != codeSyncExpired {
				t.Errorf("%s: %d %s", name, p.Status, p.Code)
			}
		}
	}
}

func TestParseInclude(t *testing.T) {
	relation := func(name string, target uuid.UUID) schema.Field {
		return schema.Field{Name: name, Kind: schema.Relation, Settings: schema.Settings{Target: target}}
	}
	author := schema.ContentType{ID: uuid.NewV4(), Name: "author", Public: true}
	secret := schema.ContentType{ID: uuid.NewV4(), Name: "secret"}
	author.Fields = []schema.Field{
		{Name: "photo", Kind: schema.Media}, relation("boss", author.ID), {Name: "name", Kind: schema.Text},
	}
	quote := schema.ContentType{
		ID: uuid.NewV4(), Name: "quote", Kind: schema.Block, Fields: []schema.Field{relation("by", author.ID)},
	}
	blocks := schema.Field{Name: "body", Kind: schema.Blocks, Settings: schema.Settings{BlockTypes: []uuid.UUID{quote.ID}}}
	hidden := relation("old", author.ID)
	hidden.Hidden = true
	fields := []schema.Field{
		relation("author", author.ID), relation("secret", secret.ID), {Name: "cover", Kind: schema.Media}, blocks, hidden,
	}
	types := typeSet{types: []schema.ContentType{author, secret, quote}}

	for _, paths := range [][]string{
		{"author"},
		{"cover"},
		{"author.photo"},
		{"author.boss"},
		{"body.by"},
		{"body.by.photo"},
		{"body.by.boss"},
		{"secret"},
		{"author", "author.boss", "author.photo"},
	} {
		if _, err := parseInclude(types, fields, paths); err != nil {
			t.Errorf("%v: %v", paths, err)
		}
	}
	got, err := parseInclude(types, fields, []string{"author.photo", "author", "body.by"})
	if want := "author(photo())body(by())"; err != nil || got.key() != want {
		t.Errorf("got %q, %v; want %q", got.key(), err, want)
	}
	for _, paths := range [][]string{
		{""},
		{"x"},
		{"old"},
		{"body"},
		{"cover.x"},
		{"author.name"},
		{"author.boss.boss"},
		{"body.x"},
		{"body.by.boss.boss"},
		slices.Repeat([]string{"author"}, maxIncludePaths+1),
	} {
		_, err := parseInclude(types, fields, paths)
		if p := wantProblem(t, err); p.Status != http.StatusBadRequest {
			t.Errorf("%v: %d", paths, p.Status)
		}
	}
	types.anonymous = true
	_, err = parseInclude(types, fields, []string{"secret"})
	if p := wantProblem(t, err); p.Status != http.StatusUnauthorized {
		t.Errorf("a type that is not public: %d", p.Status)
	}
}

func TestMatches(t *testing.T) {
	for header, want := range map[string]bool{
		`"a"`: true, `W/"a"`: true, `"b", "a"`: true, "*": true, `"b"`: false, "a": false, "": false,
	} {
		if got := matches([]string{header}, `"a"`); got != want {
			t.Errorf("%q: %v", header, got)
		}
	}
}

func TestBearer(t *testing.T) {
	read := func(values ...string) (string, error) {
		return bearer(http.Header{"Authorization": values})
	}
	if token, err := read(); err != nil || token != "" {
		t.Errorf("no header: %q, %v", token, err)
	}
	for _, value := range []string{"Bearer cmsy_pub_x", "bearer cmsy_pre_x"} {
		if token, err := read(value); err != nil || token == "" {
			t.Errorf("%q: %v", value, err)
		}
	}
	for _, values := range [][]string{
		{""}, {"cmsy_pub_x"}, {"Basic cmsy_pub_x"}, {"Bearer "}, {"Bearer x"}, {"Bearer cmsy_pub_x", "Bearer cmsy_pub_x"},
	} {
		if _, err := read(values...); err == nil {
			t.Errorf("%q is accepted", values)
		}
	}
}

func TestProblemOf(t *testing.T) {
	for err, want := range map[error]string{
		db.ErrTenantNotFound:                              "404 not_found",
		db.ErrTenantOffline:                               "503 tenant_offline",
		fmt.Errorf("read: %w", db.ErrTenantBusy):          "503 busy",
		&pgconn.PgError{Code: queryCanceled}:              "503 busy",
		&content.ParamError{Param: "sort", Message: "no"}: "400 invalid_parameter",
		errors.New("the password of the database"):        "500 internal",
	} {
		got := problemOf(t.Context(), err)
		if text := fmt.Sprintf("%d %s", got.Status, got.Code); text != want {
			t.Errorf("%v: %s, want %s", err, text, want)
		}
		if strings.Contains(got.Detail, "password") {
			t.Errorf("internal details in %q", got.Detail)
		}
	}
}

// A required field can have no value in an answer, for example a relation whose
// target is not published.
func TestRequiredCanBeNull(t *testing.T) {
	author := schema.ContentType{ID: uuid.New(), Name: "author"}
	c := &call{types: typeSet{types: []schema.ContentType{author}}}
	for _, f := range []schema.Field{
		{Kind: schema.Text},
		{Kind: schema.Relation},
		{Kind: schema.Media},
		{Kind: schema.RichText},
		{Kind: schema.Boolean},
	} {
		f.Name, f.Required, f.Settings.Target = "f", true, author.ID
		text, err := json.Marshal(c.valueSchema(f))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), `"null"`) || !c.fieldJSON(f).Nullable {
			t.Errorf("%s: the value cannot be null: %s", f.Kind, text)
		}
	}
}
