//go:build integration

package server

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// setHidden hides or shows one field of the type "page".
func (c *cms) setHidden(name string, hidden bool) {
	c.t.Helper()
	c.alter("page", func(t *cmsyv1.ContentType) {
		for _, f := range t.GetFields() {
			if f.GetName() == name {
				f.Hidden = hidden
			}
		}
	})
}

// column reads one column of the rows of an entry, as "state locale value".
func (c *cms) column(table, column string, e *cmsyv1.Entry) []string {
	c.t.Helper()
	locale := "''"
	if table[0] == 'l' {
		locale = "locale"
	}
	return c.tenantRows(table, `SELECT concat_ws(' ', state, nullif(`+locale+`, ''), coalesce("`+column+`"::text, '-'))
		FROM `+table+` WHERE doc_id = $1 ORDER BY 1`, e.GetId())
}

// tenantRows reads rows with the role of the tenant that has the table.
func (c *cms) tenantRows(table, query string, args ...any) []string {
	c.t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, c.app.databaseURL)
	must(c.t, err)
	defer func() { must(c.t, conn.Close(ctx)) }()
	var schema string
	must(c.t, conn.QueryRow(ctx, `SELECT n.nspname FROM pg_class r JOIN pg_namespace n ON n.oid = r.relnamespace
		WHERE r.relname = $1`, table).Scan(&schema))
	_, err = conn.Exec(ctx, "SET ROLE "+schema)
	must(c.t, err)
	_, err = conn.Exec(ctx, "SET search_path = "+schema)
	must(c.t, err)
	rows, err := conn.Query(ctx, query, args...)
	must(c.t, err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(c.t, err)
	return out
}

// Hidden fields are not in answers, not accepted, not published and not checked.
func TestEntryHiddenFields(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	author := c.makeType("author", textField("title")).GetId()
	c.makeType("page",
		textField("title", translated),
		textField("code", unique),
		textField("note", translated, required),
		relationField("one", author, false),
		relationField("many", author, true),
	)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil)
	bob := c.mustCreate("author", obj{"title": "Bob"}, nil)
	a, b := ana.GetId(), bob.GetId()
	e := c.mustCreate("page", obj{"code": "old", "one": a, "many": []any{a}},
		map[string]obj{"en": {"title": "T", "note": "old note"}})
	e = c.mustPublish(e, "en")
	e = c.mustSave(c.writer, e, obj{"code": "new", "one": b, "many": []any{b}},
		map[string]obj{"en": {"note": "new note"}})
	ids := map[string]string{}
	for _, name := range []string{"code", "note", "one", "many"} {
		ids[name] = c.fieldID("page", name)
		c.setHidden(name, true)
	}

	got := c.get(e.GetId())
	equal(t, "draft", c.values(e, got.GetDraft()), map[string]obj{"": {}, "en": {"title": "T"}})
	equal(t, "published", c.values(e, got.GetPublished()), map[string]obj{"": {}, "en": {"title": "T"}})
	equal(t, "related", len(got.GetRelated()), 0)
	for name, id := range ids {
		data := c.data("page", obj{name: "x"})
		changes := &cmsyv1.EntryVersion{Shared: data}
		if name == "note" {
			changes = &cmsyv1.EntryVersion{Locales: []*cmsyv1.LocaleValues{{Locale: "en", Values: data}}}
		}
		_, err := c.writer.entries.SaveEntry(ctx, &cmsyv1.SaveEntryRequest{
			Id: e.GetId(), Revision: e.GetRevision(), Changes: changes,
		})
		wantReason(t, id, err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	}

	// Links of hidden fields still stop the deletion.
	err := c.remove(c.editor, ana)
	wantReason(t, "delete", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
	uses, err := c.writer.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: a})
	must(t, err)
	equal(t, "uses", uses.GetTotal(), int64(2))
	for _, u := range uses.GetUses() {
		if u.GetFieldLabel() != "The one" && u.GetFieldLabel() != "The many" {
			t.Fatalf("label %q", u.GetFieldLabel())
		}
		equal(t, "in published", u.GetInPublished(), true)
		equal(t, "in draft", u.GetInDraft(), false)
	}

	// The hidden values do not stop publishing: a required field without value
	// in a new language, and a unique value that another entry has.
	other := c.mustCreate("page", nil, map[string]obj{"en": {"title": "Other"}})
	c.mustPublish(other, "en")
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"title": "T2"}, "sr": {"title": "S"}})
	res, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: e.GetId()})
	must(t, err)
	equal(t, "check", len(res.GetErrors()), 0)
	e = c.mustPublish(e, "en", "sr")
	equal(t, "published", c.values(e, e.GetPublished()),
		map[string]obj{"": {}, "en": {"title": "T2"}, "sr": {"title": "S"}})
	// The published values of the hidden fields did not change. The status
	// compares only what publishing copies, so the entry has no changes.
	equal(t, "status", e.GetStatus(), statusPublished)
	equal(t, "code", c.column("c_page", "code", e), []string{"draft new", "published old"})
	equal(t, "one", c.column("c_page", "one", e), []string{"draft " + b, "published " + a})
	equal(t, "note", c.column("l_page", "note", e),
		[]string{"draft en new note", "draft sr -", "published en old note", "published sr -"})
	equal(t, "many", c.links("page", e), []string{"draft " + b, "published " + a})

	// The values come back when the fields are shown.
	for name := range ids {
		if name != "note" {
			c.setHidden(name, false)
		}
	}
	got = c.get(e.GetId())
	equal(t, "published", c.values(e, got.GetPublished())[""],
		obj{"code": "old", "one": a, "many": []any{a}})
	equal(t, "draft", c.values(e, got.GetDraft())[""], obj{"code": "new", "one": b, "many": []any{b}})
	e = c.mustPublish(got, "en")
	equal(t, "published", c.values(e, e.GetPublished())[""], obj{"code": "new", "one": b, "many": []any{b}})
	// The field "note" is still hidden and differs.
	equal(t, "status", e.GetStatus(), statusPublished)
}

// links gives the links of an entry, as "state target".
func (c *cms) links(typ string, e *cmsyv1.Entry) []string {
	c.t.Helper()
	return c.tenantRows("c_"+typ, `SELECT state || ' ' || target_id FROM links WHERE source_id = $1 ORDER BY 1`, e.GetId())
}

func TestEntryHiddenTypeAndLanguage(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	author := c.makeType("author", textField("title")).GetId()
	c.makeType("page", textField("title", translated), relationField("one", author, false))
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil)
	ana = c.ready(c.writer, ana, true)
	e := c.mustCreate("page", obj{"one": ana.GetId()}, map[string]obj{"en": {"title": "T"}, "sr": {"title": "S"}})
	e = c.mustPublish(e, "en", "sr")
	// The draft of "sr" has a change that is never published.
	e = c.mustSave(c.writer, e, nil, map[string]obj{"sr": {"title": "S2"}})
	equal(t, "status", e.GetStatus(), statusChanged)

	// A hidden type: its entries do not exist.
	c.alter("author", func(t *cmsyv1.ContentType) { t.Hidden = true })
	id := &cmsyv1.GetEntryRequest_Id{Id: ana.GetId()}
	_, err := c.writer.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: id})
	wantCode(t, "get", err, connect.CodeNotFound)
	_, err = c.save(c.writer, ana, obj{"title": "x"}, nil)
	wantCode(t, "save", err, connect.CodeNotFound)
	_, err = c.publish(c.editor, ana)
	wantCode(t, "publish", err, connect.CodeNotFound)
	wantCode(t, "delete", c.remove(c.editor, ana), connect.CodeNotFound)
	_, err = c.create(c.writer, "author", nil, nil)
	wantCode(t, "create", err, connect.CodeNotFound)
	_, err = c.writer.entries.ListEntries(ctx, &cmsyv1.ListEntriesRequest{TypeId: author})
	wantCode(t, "list", err, connect.CodeNotFound)
	ready, err := c.editor.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{})
	must(t, err)
	equal(t, "ready", len(ready.GetItems()), 0)
	counts, err := c.editor.entries.GetReviewCounts(ctx, &cmsyv1.GetReviewCountsRequest{})
	must(t, err)
	equal(t, "count", counts.GetReady(), int64(0))
	equal(t, "related", len(c.get(e.GetId()).GetRelated()), 0)
	c.alter("author", func(t *cmsyv1.ContentType) { t.Hidden = false })
	ready, err = c.editor.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{})
	must(t, err)
	equal(t, "ready", len(ready.GetItems()), 1)

	// An entry of a hidden type still uses its targets.
	c.alter("page", func(t *cmsyv1.ContentType) { t.Hidden = true })
	uses, err := c.writer.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: ana.GetId()})
	must(t, err)
	equal(t, "uses", uses.GetTotal(), int64(1))
	equal(t, "user", uses.GetUses()[0].GetEntry().GetId(), e.GetId())
	wantReason(t, "delete", c.remove(c.editor, ana), cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
	c.alter("page", func(t *cmsyv1.ContentType) { t.Hidden = false })

	// A hidden language: not in answers, not accepted, its published values stay.
	_, err = c.editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{Code: "sr", Hidden: new(true)})
	must(t, err)
	got := c.get(e.GetId())
	equal(t, "draft", len(got.GetDraft().GetLocales()), 1)
	equal(t, "published", len(got.GetPublished().GetLocales()), 1)
	list := c.list(&cmsyv1.ListEntriesRequest{TypeId: c.types["page"].GetId()})
	equal(t, "languages", list.GetEntries()[0].GetPublishedLocales(), []string{"en"})
	_, err = c.save(c.writer, got, nil, map[string]obj{"sr": {"title": "x"}})
	wantReason(t, "save", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	_, err = c.publish(c.editor, got, "sr")
	wantReason(t, "publish", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	got = c.mustSave(c.writer, got, nil, map[string]obj{"en": {"title": "T2"}})
	got = c.mustPublish(got, "en")
	equal(t, "status", got.GetStatus(), statusPublished)
	equal(t, "rows", c.column("l_page", "title", e),
		[]string{"draft en T2", "draft sr S2", "published en T2", "published sr S"})
	// Unpublishing the last visible language keeps the hidden one.
	got = c.unpublish(got, "en")
	equal(t, "rows", c.column("l_page", "title", e), []string{"draft en T2", "draft sr S2", "published sr S"})
	// Unpublishing the full entry takes all languages.
	c.unpublish(got)
	equal(t, "rows", c.column("l_page", "title", e), []string{"draft en T2", "draft sr S2"})
}

func TestEntryLanguages(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	c.makeType("page", textField("title", translated), textField("code"))
	_, err := c.create(c.writer, "page", obj{"code": "x"}, nil)
	wantCode(t, "create without a language", err, connect.CodeInvalidArgument)
	e := c.mustCreate("page", nil, map[string]obj{"en": {"title": "T"}, "sr": {"title": "S"}})
	e = c.mustPublish(e, "en")
	_, err = c.save(c.writer, e, nil, nil, "en")
	wantReason(t, "remove published", err, cmsyv1.ErrorReason_ERROR_REASON_LOCALE_PUBLISHED)
	_, err = c.save(c.writer, e, nil, map[string]obj{"sr": {"title": "x"}}, "sr")
	wantCode(t, "change and remove", err, connect.CodeInvalidArgument)
	e = c.mustSave(c.writer, e, nil, nil, "sr")
	equal(t, "languages", len(e.GetDraft().GetLocales()), 1)
	equal(t, "status", e.GetStatus(), statusPublished)
	// One language must stay.
	e = c.unpublish(e)
	_, err = c.save(c.writer, e, nil, nil, "en")
	wantCode(t, "remove the last", err, connect.CodeInvalidArgument)
	equal(t, "revision", c.get(e.GetId()).GetRevision(), e.GetRevision())
	// One language can take the place of another in one save.
	e = c.mustSave(c.writer, e, nil, map[string]obj{"sr": {}}, "en")
	equal(t, "draft", c.values(e, e.GetDraft()), map[string]obj{"": {}, "sr": {}})
	_, err = c.publish(c.editor, e, "en")
	wantCode(t, "publish a missing language", err, connect.CodeInvalidArgument)

	// Deleting a language: an entry that loses its last published language
	// becomes a draft.
	e = c.mustPublish(e, "sr")
	two := c.mustCreate("page", nil, map[string]obj{"en": {"title": "T"}, "sr": {"title": "S"}})
	two = c.mustPublish(two, "en", "sr")
	_, err = c.admin.locales.DeleteLocale(ctx, &cmsyv1.DeleteLocaleRequest{Code: "sr", ConfirmCode: "sr"})
	wantCode(t, "delete a visible language", err, connect.CodeFailedPrecondition)
	_, err = c.editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{Code: "sr", Hidden: new(true)})
	must(t, err)
	_, err = c.admin.locales.DeleteLocale(ctx, &cmsyv1.DeleteLocaleRequest{Code: "sr", ConfirmCode: "sr"})
	must(t, err)
	got := c.get(e.GetId())
	equal(t, "status", got.GetStatus(), statusDraft)
	if got.GetPublished() != nil {
		t.Fatal("a published version stays")
	}
	equal(t, "status", c.get(two.GetId()).GetStatus(), statusPublished)
	// The entry without a language can get one.
	got = c.mustSave(c.writer, got, obj{"code": "c"}, nil)
	got = c.mustSave(c.writer, got, nil, map[string]obj{"en": {"title": "back"}})
	c.mustPublish(got, "en")
}

// IDs of another tenant or of another type give nothing.
func TestEntryIsolation(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	author := c.makeType("author", textField("title")).GetId()
	other := c.makeType("other", textField("title")).GetId()
	c.makeType("page", textField("title"), relationField("one", author, false))
	c.app.tenant(t, c.root, "b")
	b := c.app.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil)
	wrong := c.mustCreate("other", obj{"title": "No"}, nil)
	page := c.mustCreate("page", obj{"one": ana.GetId()}, nil)
	page = c.ready(c.writer, page, true)

	_, err := c.save(c.writer, page, obj{"one": wrong.GetId()}, nil)
	wantReason(t, "wrong type", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)

	id, rev := page.GetId(), page.GetRevision()
	calls := map[string]func() error{
		"get": func() error {
			_, err := b.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{Entry: &cmsyv1.GetEntryRequest_Id{Id: id}})
			return err
		},
		"single": func() error {
			_, err := b.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{
				Entry: &cmsyv1.GetEntryRequest_SingleTypeId{SingleTypeId: other},
			})
			return err
		},
		"list": func() error {
			_, err := b.entries.ListEntries(ctx, &cmsyv1.ListEntriesRequest{TypeId: author})
			return err
		},
		"create": func() error {
			_, err := b.entries.CreateEntry(ctx, &cmsyv1.CreateEntryRequest{TypeId: author})
			return err
		},
		"save": func() error {
			_, err := b.entries.SaveEntry(ctx, &cmsyv1.SaveEntryRequest{Id: id, Revision: rev})
			return err
		},
		"delete": func() error {
			_, err := b.entries.DeleteEntry(ctx, &cmsyv1.DeleteEntryRequest{Id: id, Revision: rev})
			return err
		},
		"uses": func() error {
			_, err := b.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: ana.GetId()})
			return err
		},
		"check": func() error {
			_, err := b.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: id})
			return err
		},
		"publish": func() error {
			_, err := b.entries.PublishEntry(ctx, &cmsyv1.PublishEntryRequest{Id: id, Revision: rev})
			return err
		},
		"unpublish": func() error {
			_, err := b.entries.UnpublishEntry(ctx, &cmsyv1.UnpublishEntryRequest{Id: id, Revision: rev})
			return err
		},
		"ready": func() error {
			_, err := b.entries.SetReady(ctx, &cmsyv1.SetReadyRequest{Id: id, Revision: rev})
			return err
		},
		"send back": func() error {
			_, err := b.entries.SendBack(ctx, &cmsyv1.SendBackRequest{Id: id, Revision: rev, Note: "x"})
			return err
		},
	}
	for name, call := range calls {
		wantCode(t, name, call(), connect.CodeNotFound)
	}
	items, err := b.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{})
	must(t, err)
	equal(t, "ready", len(items.GetItems()), 0)
	// The session of a tenant does not work on another tenant.
	_, err = c.writer.on("b").entries.ListReady(ctx, &cmsyv1.ListReadyRequest{})
	wantCode(t, "other host", err, connect.CodeUnauthenticated)
}

// The changes of a type work with entries that the API made, and the entries
// can be read, saved and published after each change.
func TestEntryAfterSchemaChanges(t *testing.T) {
	c := newCMS(t)
	author := c.makeType("author", textField("title")).GetId()
	c.makeType("page",
		textField("title", translated, required),
		textField("name"),
		textField("local", translated),
		newField("count", &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{}}}, nil),
		newField("tag", &cmsyv1.Field{Settings: &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{
			Options: []*cmsyv1.SelectOption{{Value: "a", Label: "A"}},
		}}}, nil),
		relationField("one", author, false),
	)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil).GetId()
	e := c.mustCreate("page", obj{"name": "n", "count": "5", "tag": "a", "one": ana},
		map[string]obj{"en": {"title": "T", "local": "l"}, "sr": {"title": "S", "local": "m"}})
	e = c.mustPublish(e, "en", "sr")
	// A second entry has only a draft, in the other language.
	draftOnly := c.mustCreate("page", nil, map[string]obj{"sr": {"title": "only"}})

	field := func(t *cmsyv1.ContentType, name string) *cmsyv1.Field {
		for _, f := range t.GetFields() {
			if f.GetName() == name {
				return f
			}
		}
		panic(name)
	}
	// works reads both entries, saves a change and publishes it.
	works := func(step string, shared, en obj) {
		t.Helper()
		got := c.get(e.GetId())
		if got.GetPublished() == nil {
			t.Fatal(step, "no published version")
		}
		e = c.mustSave(c.writer, got, shared, map[string]obj{"en": en})
		out, err := c.publish(c.editor, e, "en")
		if err != nil {
			t.Fatal(step, err, detail(err).GetFieldErrors())
		}
		e = out
		equal(t, step+": status", e.GetStatus(), statusPublished)
		equal(t, step+": versions", c.values(e, e.GetPublished())[""], c.values(e, e.GetDraft())[""])
		equal(t, step+": versions en", c.values(e, e.GetPublished())["en"], c.values(e, e.GetDraft())["en"])
		c.mustSave(c.writer, c.get(draftOnly.GetId()), nil, map[string]obj{"sr": {"title": step}})
		c.list(&cmsyv1.ListEntriesRequest{TypeId: e.GetTypeId(), Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC})
	}

	c.alter("page", func(t *cmsyv1.ContentType) { t.Name = "post" })
	works("rename the type", obj{"name": "n2"}, obj{"title": "T2"})
	// The names of aliases in queries are free for fields.
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "name").Name = "title_value" })
	works("rename a field", obj{"title_value": "n3"}, nil)
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "title_value").Name = "d" })
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "count").Hidden = true })
	works("hide", obj{"d": "n4"}, nil)
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "count").Hidden = false })
	equal(t, "count", c.values(e, c.get(e.GetId()).GetDraft())[""]["count"], any("5"))
	works("show", obj{"count": "6"}, nil)

	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "d").Translated = true })
	equal(t, "value of the languages", c.values(e, c.get(e.GetId()).GetPublished())["sr"]["d"], any("n4"))
	works("translation on", nil, obj{"d": "en value"})
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "d").Translated = false })
	equal(t, "value of the default", c.values(e, c.get(e.GetId()).GetDraft())[""]["d"], any("en value"))
	works("translation off", obj{"d": "shared"}, nil)

	c.alter("post", func(t *cmsyv1.ContentType) {
		field(t, "count").Settings = &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{}}
		f := field(t, "tag")
		f.Settings = &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{
			Options: f.GetSelect().GetOptions(), Multiple: true,
		}}
		field(t, "local").Settings = &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}}
	})
	got := c.values(e, c.get(e.GetId()).GetPublished())
	equal(t, "count", got[""]["count"], any("6"))
	equal(t, "tag", got[""]["tag"], any([]any{"a"}))
	equal(t, "local", got["sr"]["local"], any("m"))
	works("kind change", obj{"count": "6.50", "tag": []any{}}, obj{"local": "long"})

	// The type gets its first translated field, and loses its last one.
	c.types["author"] = c.clone("author")
	a := c.get(ana)
	c.mustPublish(a)
	c.alter("author", func(t *cmsyv1.ContentType) { field(t, "title").Translated = true })
	a = c.get(ana)
	equal(t, "published", c.values(a, a.GetPublished()), map[string]obj{"": {}, "en": {"title": "Ana"}})
	a = c.mustSave(c.writer, a, nil, map[string]obj{"sr": {"title": "Ана"}})
	c.mustPublish(a, "en", "sr")
	c.alter("author", func(t *cmsyv1.ContentType) { field(t, "title").Translated = false })
	a = c.get(ana)
	equal(t, "published", c.values(a, a.GetPublished()), map[string]obj{"": {"title": "Ana"}})
	a = c.mustSave(c.writer, a, obj{"title": "Ana B"}, nil)
	equal(t, "status", c.mustPublish(a).GetStatus(), statusPublished)

	// A request with a field that was deleted is refused.
	old := c.data("post", obj{"one": ana})
	c.alter("post", func(t *cmsyv1.ContentType) { field(t, "one").Hidden = true })
	id := c.fieldID("post", "one")
	current := c.clone("post")
	parsed := c.types["post"]
	parsed.Fields = parsed.Fields[:0]
	for _, f := range current.GetFields() {
		if f.GetId() != id {
			parsed.Fields = append(parsed.Fields, f)
		}
	}
	_, err := change(t, c.admin.browser, &cmsyv1.TypeChange{Type: parsed, DeleteFieldIds: []string{id}})
	must(t, err)
	_, err = c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
		Id: e.GetId(), Revision: c.get(e.GetId()).GetRevision(), Changes: &cmsyv1.EntryVersion{Shared: old},
	})
	wantReason(t, "deleted field", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
}

// A type whose only translated fields are hidden has no languages for the API.
// The rows of the languages stay right, so that the field can come back.
func TestEntryOnlyTranslatedFieldHidden(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	c.makeType("page", textField("title"), textField("intro", translated))
	old := c.mustCreate("page", obj{"title": "old"}, map[string]obj{"en": {"intro": "x"}, "sr": {"intro": "y"}})
	old = c.mustPublish(old, "en")
	c.setHidden("intro", true)

	e := c.mustCreate("page", obj{"title": "new"}, nil)
	equal(t, "row of the default language", c.column("l_page", "intro", e), []string{"draft en -"})
	equal(t, "draft", c.values(e, e.GetDraft()), map[string]obj{"": {"title": "new"}})
	e = c.mustSave(c.writer, e, obj{"title": "newer"}, nil)
	_, err := c.save(c.writer, e, nil, map[string]obj{"en": {}})
	wantReason(t, "languages in a save", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)

	checked, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: e.GetId()})
	must(t, err)
	equal(t, "problems", len(checked.GetErrors()), 0)
	_, err = c.publish(c.editor, e, "en")
	wantReason(t, "languages in a publishing", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	e = c.mustPublish(e)
	equal(t, "status", e.GetStatus(), statusPublished)
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{"": {"title": "newer"}})
	equal(t, "published rows", c.column("l_page", "intro", e), []string{"draft en -", "published en -"})

	// An older entry publishes all its languages, also the one that was not
	// published before. Hidden values are not copied.
	got := c.mustPublish(c.get(old.GetId()))
	equal(t, "status", got.GetStatus(), statusPublished)
	equal(t, "old rows", c.column("l_page", "intro", got), []string{
		"draft en x", "draft sr y", "published en x", "published sr -",
	})

	listed := c.list(&cmsyv1.ListEntriesRequest{TypeId: c.types["page"].GetId(), Locale: "sr"})
	equal(t, "entries", len(listed.GetEntries()), 2)
	for _, s := range listed.GetEntries() {
		equal(t, "languages in the list", len(s.GetDraftLocales())+len(s.GetPublishedLocales()), 0)
	}

	got = c.unpublish(got)
	equal(t, "status", got.GetStatus(), statusDraft)
	equal(t, "old rows", c.column("l_page", "intro", got), []string{"draft en x", "draft sr y"})
	must(t, c.remove(c.editor, got))

	c.setHidden("intro", false)
	e = c.get(e.GetId())
	equal(t, "draft", c.values(e, e.GetDraft()), map[string]obj{"": {"title": "newer"}, "en": {}})
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"intro": "back"}, "sr": {"intro": "nazad"}})
	e = c.mustPublish(e, "en", "sr")
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{
		"": {"title": "newer"}, "en": {"intro": "back"}, "sr": {"intro": "nazad"},
	})
}
