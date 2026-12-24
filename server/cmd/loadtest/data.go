// The data. Tenants, types and some entries of each tenant come from the RPC
// API. SQL then makes copies of these entries in the same tables, also in the
// change feed, so that many entries need little time.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/structpb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
)

// parallel is how many tenants get their data at the same time.
const parallel = 8

const password = "a long password of the load test"

var locales = []string{"en", "sr"}

type state struct {
	Stack   stack     `json:"stack"`
	Tenants []*tenant `json:"tenants"`
	// Sample are published articles of the first tenant.
	Sample []string `json:"sample"`
}

type tenant struct {
	Slug   string               `json:"slug"`
	Key    string               `json:"key"`
	Cookie string               `json:"cookie"`
	Types  map[string]entryType `json:"types"`
	// Articles are published articles that the RPC API made.
	Articles []string `json:"articles"`
	// entries are the entries by the name of their type, published and not.
	entries, drafts map[string][]string
	assets          []string
}

type entryType struct {
	ID string `json:"id"`
	// Fields are the IDs of the fields by name.
	Fields map[string]string `json:"fields"`
}

// make starts the containers and makes the data.
func (s *state) make(ctx context.Context, o options) error {
	start := time.Now()
	if _, err := s.Stack.compose(ctx, "up", "--detach", "--wait", "--wait-timeout", "300"); err != nil {
		return err
	}
	address, err := s.Stack.address(ctx, "cmsy", "8080")
	if err != nil {
		return err
	}
	base := "http://" + address
	token, err := s.Stack.setupToken(ctx)
	if err != nil {
		return err
	}
	root := &user{base: base, deployment: true}
	_, err = cmsyv1connect.NewSetupServiceClient(root.rpc()).CompleteSetup(ctx, &cmsyv1.CompleteSetupRequest{
		Token: token, Email: "root@example.com", Name: "Root", Password: password,
	})
	if err != nil {
		return fmt.Errorf("make the deployment admin: %w", err)
	}

	// One after the other: the server makes one tenant at a time.
	tenants := cmsyv1connect.NewTenantServiceClient(root.rpc())
	for i := range o.tenants {
		slug := fmt.Sprintf("load-%03d", i)
		_, err := tenants.CreateTenant(ctx, &cmsyv1.CreateTenantRequest{
			Slug: slug, Name: "Load " + slug, DefaultLocale: locales[0],
		})
		if err != nil {
			return fmt.Errorf("make the tenant %s: %w", slug, err)
		}
		s.Tenants = append(s.Tenants, &tenant{Slug: slug, Types: map[string]entryType{}})
	}
	log.Printf("%d tenants after %s", o.tenants, time.Since(start).Round(time.Second))

	if err := s.each(ctx, func(ctx context.Context, i int, t *tenant) error {
		if err := t.fill(ctx, root, i == 0); err != nil {
			return fmt.Errorf("fill the tenant %s: %w", t.Slug, err)
		}
		return nil
	}); err != nil {
		return err
	}
	log.Printf("types and first entries after %s", time.Since(start).Round(time.Second))
	return s.copies(ctx, o)
}

func (s *state) each(ctx context.Context, fn func(context.Context, int, *tenant) error) error {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(parallel)
	for i, t := range s.Tenants {
		group.Go(func() error { return fn(ctx, i, t) })
	}
	return group.Wait()
}

// fill makes the languages, the user, the types, a picture and some entries of
// one tenant with the RPC API.
func (t *tenant) fill(ctx context.Context, root *user, large bool) error {
	base := root.base
	admin := &user{base: base, tenant: t.Slug, deployment: true, cookie: root.cookie}
	invite, err := cmsyv1connect.NewUserServiceClient(admin.rpc()).InviteUser(ctx, &cmsyv1.InviteUserRequest{
		Email: "admin@" + t.Slug + ".example.com", Role: cmsyv1.Role_ROLE_ADMIN,
	})
	if err != nil {
		return fmt.Errorf("invite the admin: %w", err)
	}
	link, err := url.Parse(invite.GetLink())
	if err != nil {
		return err
	}
	u := &user{base: base, tenant: t.Slug}
	_, err = cmsyv1connect.NewAuthServiceClient(u.rpc()).AcceptInvite(ctx, &cmsyv1.AcceptInviteRequest{
		Token: link.Fragment, Name: "Admin", Password: password,
	})
	if err != nil {
		return fmt.Errorf("accept the invite: %w", err)
	}
	t.Cookie = u.cookie
	_, err = cmsyv1connect.NewLocaleServiceClient(u.rpc()).AddLocale(ctx,
		&cmsyv1.AddLocaleRequest{Code: locales[1], Name: "Serbian"})
	if err != nil {
		return fmt.Errorf("add the language: %w", err)
	}
	if err := t.makeTypes(ctx, u); err != nil {
		return err
	}
	picture, err := upload(ctx, u)
	if err != nil {
		return fmt.Errorf("upload a picture: %w", err)
	}
	t.assets = []string{picture}
	return t.makeEntries(ctx, u, large)
}

// The settings of fields.
func field(name string) *cmsyv1.Field {
	return &cmsyv1.Field{Name: name, Label: strings.ToUpper(name[:1]) + name[1:]}
}

func text(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{}}
	return f
}

func slug() *cmsyv1.Field {
	f := field("slug")
	f.Settings = &cmsyv1.Field_Slug{Slug: &cmsyv1.SlugSettings{}}
	return f
}

func long(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}}
	return f
}

func rich(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_RichText{RichText: &cmsyv1.RichTextSettings{}}
	return f
}

func integer(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{}}
	return f
}

func boolean(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_Boolean{Boolean: &cmsyv1.BooleanSettings{}}
	return f
}

func dateTime(name string) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_DateTime{DateTime: &cmsyv1.DateTimeSettings{}}
	return f
}

func media(name string, multiple bool) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_Media{Media: &cmsyv1.MediaSettings{Multiple: multiple}}
	return f
}

func relation(name string, target entryType, multiple bool) *cmsyv1.Field {
	f := field(name)
	f.Settings = &cmsyv1.Field_Relation{Relation: &cmsyv1.RelationSettings{TargetTypeId: target.ID, Multiple: multiple}}
	return f
}

func translated(f *cmsyv1.Field) *cmsyv1.Field {
	f.Translated = true
	return f
}

// makeTypes makes 10 content types and 2 block types.
func (t *tenant) makeTypes(ctx context.Context, u *user) error {
	client := cmsyv1connect.NewSchemaServiceClient(u.rpc())
	add := func(name string, kind cmsyv1.ContentTypeKind, title string, fields ...*cmsyv1.Field) error {
		change := &cmsyv1.TypeChange{Type: &cmsyv1.ContentType{
			Name: name, Label: name, Kind: kind, TitleField: title, Fields: fields,
			Public: kind != cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_BLOCK,
		}}
		plan, err := client.PlanChange(ctx, &cmsyv1.PlanChangeRequest{Change: change})
		if err != nil {
			return fmt.Errorf("plan the type %s: %w", name, err)
		}
		made, err := client.ApplyChange(ctx, &cmsyv1.ApplyChangeRequest{
			Change: change, PlanHash: plan.GetPlan().GetHash(),
		})
		if err != nil {
			return fmt.Errorf("make the type %s: %w", name, err)
		}
		out := entryType{ID: made.GetType().GetId(), Fields: map[string]string{}}
		for _, f := range made.GetType().GetFields() {
			out.Fields[f.GetName()] = f.GetId()
		}
		t.Types[name] = out
		return nil
	}
	const (
		collection = cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION
		single     = cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE
		block      = cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_BLOCK
	)
	tags := field("tags")
	tags.Settings = &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{Multiple: true, Options: []*cmsyv1.SelectOption{
		{Value: "news", Label: "News"}, {Value: "guide", Label: "Guide"}, {Value: "story", Label: "Story"},
	}}}
	price := field("price")
	price.Settings = &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{}}

	for _, make := range []func() error{
		func() error { return add("category", collection, "name", translated(text("name")), translated(slug())) },
		func() error {
			return add("person", collection, "name", text("name"), media("picture", false), translated(long("bio")))
		},
		func() error { return add("hero", block, "", text("heading"), media("image", false), long("text")) },
		func() error {
			return add("quote", block, "", long("quote"), relation("person", t.Types["person"], false))
		},
		func() error {
			blocks := field("blocks")
			blocks.Settings = &cmsyv1.Field_Blocks{Blocks: &cmsyv1.BlocksSettings{
				BlockTypeIds: []string{t.Types["hero"].ID, t.Types["quote"].ID},
			}}
			return add("article", collection, "title", translated(text("title")), translated(slug()),
				translated(long("summary")), translated(rich("body")), relation("category", t.Types["category"], false),
				relation("authors", t.Types["person"], true), media("cover", false), tags, integer("rating"),
				dateTime("date"), boolean("featured"), translated(blocks))
		},
		func() error { return add("page", collection, "title", translated(text("title")), translated(slug())) },
		func() error {
			return add("product", collection, "name", translated(text("name")), slug(), price,
				media("image", false), translated(rich("description")))
		},
		func() error {
			return add("event", collection, "title", translated(text("title")), dateTime("starts"), text("place"))
		},
		func() error {
			return add("faq", collection, "question", translated(text("question")), translated(rich("answer")),
				integer("position"))
		},
		func() error {
			return add("job", collection, "title", translated(text("title")), translated(rich("description")),
				boolean("open"))
		},
		func() error { return add("gallery", collection, "title", text("title"), media("pictures", true)) },
		func() error { return add("site", single, "name", text("name"), translated(long("about"))) },
	} {
		if err := make(); err != nil {
			return err
		}
	}
	return nil
}

func upload(ctx context.Context, u *user) (string, error) {
	picture := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for x := range 640 {
		for y := range 480 {
			picture.Set(x, y, color.RGBA{R: uint8(x / 3), G: uint8(y / 2), B: 128, A: 255})
		}
	}
	var body bytes.Buffer
	if err := png.Encode(&body, picture); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.base+"/upload/"+u.tenant, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cmsy-File-Name", "picture.png")
	res, err := (&http.Client{Transport: u}).Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	var answer struct {
		Asset struct {
			ID string `json:"id"`
		} `json:"asset"`
	}
	if err := json.NewDecoder(res.Body).Decode(&answer); err != nil || res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d: %w", res.StatusCode, err)
	}
	return answer.Asset.ID, nil
}

var words = strings.Fields(`bread morning river garden quiet market letter window summer station forest
	paper harbor orange simple winter signal bridge copper meadow candle journey`)

func sentence(n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = words[anyOf(len(words))]
	}
	return strings.ToUpper(out[0][:1]) + strings.Join(out, " ")[1:]
}

// richText makes a rich text of some KB: headings, paragraphs and a list.
func richText() map[string]any {
	node := func(kind string, content ...any) map[string]any {
		return map[string]any{"type": kind, "content": content}
	}
	leaf := func(value string) map[string]any { return map[string]any{"type": "text", "text": value} }
	paragraph := func() map[string]any { return node("paragraph", leaf(sentence(45)+". ")) }
	var content []any
	for range 3 {
		heading := node("heading", leaf(sentence(4)))
		heading["attrs"] = map[string]any{"level": 2}
		content = append(content, heading, paragraph(), paragraph(), paragraph(),
			node("bulletList", node("listItem", paragraph())))
	}
	return node("doc", content...)
}

// values are the values of an entry by the names of the fields.
type values map[string]any

func (e entryType) byID(v values) (*structpb.Struct, error) {
	out := map[string]any{}
	for name, value := range v {
		id, ok := e.Fields[name]
		if !ok {
			return nil, fmt.Errorf("there is no field %s", name)
		}
		out[id] = value
	}
	return structpb.NewStruct(out)
}

// create makes an entry of the type, with the values of each language if byLocale
// is not nil. publish makes it visible on the website.
func (t *tenant) create(
	ctx context.Context, u *user, name string, shared values, byLocale func(locale string) values, publish bool,
) error {
	typ := t.Types[name]
	version := &cmsyv1.EntryVersion{}
	var (
		err  error
		used []string
	)
	if version.Shared, err = typ.byID(shared); err != nil {
		return err
	}
	if byLocale != nil {
		used = locales
		for _, code := range locales {
			v, err := typ.byID(byLocale(code))
			if err != nil {
				return err
			}
			version.Locales = append(version.Locales, &cmsyv1.LocaleValues{Locale: code, Values: v})
		}
	}
	client := u.entries()
	made, err := client.CreateEntry(ctx, &cmsyv1.CreateEntryRequest{TypeId: typ.ID, Values: version})
	if err != nil {
		return fmt.Errorf("make an entry of %s: %w", name, err)
	}
	id := made.GetEntry().GetId()
	if !publish {
		t.drafts[name] = append(t.drafts[name], id)
		return nil
	}
	_, err = client.PublishEntry(ctx, &cmsyv1.PublishEntryRequest{
		Id: id, Revision: made.GetEntry().GetRevision(), Locales: used,
	})
	if err != nil {
		return fmt.Errorf("publish an entry of %s: %w", name, err)
	}
	t.entries[name] = append(t.entries[name], id)
	return nil
}

func (t *tenant) makeEntries(ctx context.Context, u *user, large bool) error {
	t.entries, t.drafts = map[string][]string{}, map[string][]string{}
	picture := t.assets[0]
	for i := range 3 {
		name := func(code string) values {
			return values{"name": sentence(2), "slug": fmt.Sprintf("category-%s-%d", code, i)}
		}
		if err := t.create(ctx, u, "category", nil, name, true); err != nil {
			return err
		}
		err := t.create(ctx, u, "person", values{"name": sentence(2), "picture": picture},
			func(string) values { return values{"bio": sentence(30)} }, true)
		if err != nil {
			return err
		}
	}
	people := t.entries["person"]
	// The first tenant has more variety, and also drafts.
	published, drafts := 5, 0
	if large {
		published, drafts = 40, 4
	}
	for i := range published + drafts {
		block := func(typ string, v values) (map[string]any, error) {
			data, err := t.Types[typ].byID(v)
			if err != nil {
				return nil, err
			}
			return map[string]any{"id": uuid.New().String(), "type": t.Types[typ].ID, "data": data.AsMap()}, nil
		}
		hero, err := block("hero", values{"heading": sentence(5), "image": picture, "text": sentence(40)})
		if err != nil {
			return err
		}
		quote, err := block("quote", values{"quote": sentence(25), "person": people[i%len(people)]})
		if err != nil {
			return err
		}
		shared := values{
			"category": t.entries["category"][i%3], "authors": []any{people[i%3], people[(i+1)%3]}, "cover": picture,
			"tags": []any{[]string{"news", "guide", "story"}[i%3]}, "rating": fmt.Sprint(i % 100),
			"date": time.Now().Add(-time.Duration(i) * time.Hour).UTC().Format(time.RFC3339), "featured": i%10 == 0,
		}
		err = t.create(ctx, u, "article", shared, func(code string) values {
			return values{
				"title": sentence(4), "slug": fmt.Sprintf("article-%s-%d", code, i), "summary": sentence(30),
				"body": richText(), "blocks": []any{hero, quote},
			}
		}, i < published)
		if err != nil {
			return err
		}
	}
	t.Articles = t.entries["article"]
	for i := range 2 {
		for name, shared := range map[string]values{
			"page": nil,
			"product": {
				"slug": fmt.Sprintf("product-%d", i), "price": fmt.Sprintf("%d.50", i+1), "image": picture,
			},
			"event": {"starts": time.Now().UTC().Format(time.RFC3339), "place": sentence(2)},
		} {
			err := t.create(ctx, u, name, shared, func(code string) values {
				switch name {
				case "page":
					return values{"title": sentence(3), "slug": fmt.Sprintf("page-%s-%d", code, i)}
				case "product":
					return values{"name": sentence(3), "description": richText()}
				default:
					return values{"title": sentence(3)}
				}
			}, true)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// The statements make copies of the entries $2 of one type, until there are $1
// more. The table copies says which entry is a copy of which.
const newCopies = `INSERT INTO copies
SELECT uuidv7(), p.id, n, now() - make_interval(secs => n * 60)
FROM generate_series(1, $1::int) AS n
JOIN unnest($2::uuid[]) WITH ORDINALITY AS p (id, i) ON p.i = n % cardinality($2::uuid[]) + 1`

const copyDocuments = `INSERT INTO documents
SELECT (jsonb_populate_record(d, jsonb_build_object('id', c.id, 'created_at', c.at, 'updated_at', c.at,
	'first_published_at', CASE WHEN d.first_published_at IS NOT NULL THEN c.at END,
	'published_at', CASE WHEN d.published_at IS NOT NULL THEN c.at END))).*
FROM copies c JOIN documents d ON d.id = c.proto`

// copyValues copies the rows of a table of a type. A title, a name and a slug
// get the number of the copy. $1 has the pictures for the field "cover".
const copyValues = `INSERT INTO %[1]s
SELECT (jsonb_populate_record(r, jsonb_strip_nulls(jsonb_build_object('doc_id', c.id,
	'title', (to_jsonb(r) ->> 'title') || ' ' || c.n, 'name', (to_jsonb(r) ->> 'name') || ' ' || c.n,
	'slug', (to_jsonb(r) ->> 'slug') || '-' || c.n, 'rating', c.n %% 100, 'date', c.at,
	'cover', ($1::uuid[])[c.n %% cardinality($1::uuid[]) + 1])))).*
FROM copies c JOIN %[1]s r ON r.doc_id = c.proto`

const copyLinks = `INSERT INTO links
SELECT (jsonb_populate_record(l, jsonb_build_object('source_id', c.id))).*
FROM copies c JOIN links l ON l.source_id = c.proto`

const copyChanges = `INSERT INTO changes (type_id, doc_id, seq, changed_at)
SELECT d.type_id, d.id, k.last + row_number() OVER (ORDER BY c.n DESC), c.at
FROM copies c JOIN documents d ON d.id = c.id CROSS JOIN change_counter k
WHERE d.status <> 'draft'`

const raiseCounter = `UPDATE change_counter SET last = greatest(last, (SELECT max(seq) FROM changes))`

// copyEntries makes count more entries of the type from the entries protos.
func copyEntries(
	ctx context.Context, conn *pgx.Conn, t *tenant, name string, protos []string, count int,
) error {
	if count <= 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if err := enter(ctx, tx, t); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, newCopies, count, protos); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, copyDocuments); err != nil {
			return err
		}
		for _, table := range []string{"c_" + name, "l_" + name} {
			var found bool
			err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", "t_"+t.Key+"."+table).Scan(&found)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			if _, err := tx.Exec(ctx, fmt.Sprintf(copyValues, table), t.assets); err != nil {
				return fmt.Errorf("copy the rows of %s: %w", table, err)
			}
		}
		for _, statement := range []string{copyLinks, copyChanges, raiseCounter} {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
}

// enter sets the schema of the tenant and makes the table of the copies.
func enter(ctx context.Context, tx pgx.Tx, t *tenant) error {
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+pgx.Identifier{"t_" + t.Key}.Sanitize()); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "CREATE TEMP TABLE copies (id uuid, proto uuid, n int, at timestamptz) ON COMMIT DROP")
	return err
}

// copyAssets makes rows of count more pictures. They have no files: the content
// API reads only the rows.
func copyAssets(ctx context.Context, conn *pgx.Conn, t *tenant, count int) error {
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if err := enter(ctx, tx, t); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, newCopies, count, t.assets); err != nil {
			return err
		}
		for _, statement := range []string{
			`INSERT INTO assets SELECT (jsonb_populate_record(a, jsonb_build_object('id', c.id, 'created_at', c.at))).*
				FROM copies c JOIN assets a ON a.id = c.proto`,
			`INSERT INTO asset_versions
				SELECT (jsonb_populate_record(v, jsonb_build_object('asset_id', c.id, 'file_id', uuidv4()))).*
				FROM copies c JOIN asset_versions v ON v.asset_id = c.proto`,
			`INSERT INTO asset_texts SELECT a.id, l.code, 'A picture of the load test' FROM assets a, locales l`,
		} {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, "SELECT id::text FROM assets ORDER BY id")
		if err != nil {
			return err
		}
		t.assets, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
}

func (s stack) superuser(ctx context.Context) (*pgx.Conn, error) {
	address, err := s.address(ctx, "postgres", "5432")
	if err != nil {
		return nil, err
	}
	return pgx.Connect(ctx, (&url.URL{
		Scheme: "postgres", User: url.UserPassword("postgres", s.Env["POSTGRES_PASSWORD"]), Host: address,
		Path: "/cmsy", RawQuery: "sslmode=disable",
	}).String())
}

// copies makes the entries of the tenant with the number i. The first tenant has
// o.entries published articles, the second half as many, 10 more have a
// twentieth and all others 20.
func (t *tenant) copies(ctx context.Context, s stack, o options, i int) error {
	conn, err := s.superuser(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	count := 20
	wanted := map[string]int{}
	switch {
	case i == 0:
		count = o.entries
		wanted["page"], wanted["product"], wanted["event"] = 500, 500, 500
		if err := copyAssets(ctx, conn, t, 999); err != nil {
			return fmt.Errorf("copy the pictures: %w", err)
		}
	case i == 1:
		count = o.entries / 2
	case i < 12:
		count = o.entries / 20
	}
	wanted["article"] = count - len(t.entries["article"])
	for name, n := range wanted {
		if err := copyEntries(ctx, conn, t, name, t.entries[name], n); err != nil {
			return err
		}
	}
	if drafts := t.drafts["article"]; len(drafts) > 0 {
		return copyEntries(ctx, conn, t, "article", drafts, o.entries/20)
	}
	return nil
}

// copies makes the large number of entries.
func (s *state) copies(ctx context.Context, o options) error {
	conn, err := s.Stack.superuser(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	rows, err := conn.Query(ctx, "SELECT key FROM platform.tenants ORDER BY slug")
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(keys) != len(s.Tenants) {
		return fmt.Errorf("the database has %d tenants", len(keys))
	}
	if err := s.each(ctx, func(ctx context.Context, i int, t *tenant) error {
		t.Key = keys[i]
		if err := t.copies(ctx, s.Stack, o, i); err != nil {
			return fmt.Errorf("copy the entries of %s: %w", t.Slug, err)
		}
		return nil
	}); err != nil {
		return err
	}
	// As the autovacuum does later.
	if _, err := conn.Exec(ctx, "VACUUM (ANALYZE)"); err != nil {
		return err
	}
	first := pgx.Identifier{"t_" + s.Tenants[0].Key}.Sanitize()
	rows, err = conn.Query(ctx, fmt.Sprintf(`SELECT d.id::text FROM %[1]s.documents d
		JOIN %[1]s.content_types t ON t.id = d.type_id
		WHERE t.name = 'article' AND d.status <> 'draft' ORDER BY random() LIMIT 1000`, first))
	if err != nil {
		return err
	}
	s.Sample, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return err
}

func anyOf(n int) int { return rand.IntN(n) } //nolint:gosec // Test data, not a secret.
