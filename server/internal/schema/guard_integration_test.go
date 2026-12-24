//go:build integration

// Tests of what a change must refuse, and that nothing changes then.
package schema_test

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

func TestEditorCannotDoAdminSteps(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	e.create("product",
		field("title", schema.Text, translated),
		field("secret", schema.Text, hidden),
		field("code", schema.Text),
	)
	e.insert("product", published(values{"secret": "s", "code": "c"}, languages{"en": {"title": "a"}, "sr": {"title": "b"}}))
	harmless := e.edit("product", func(t *schema.ContentType) { t.Label = "New label" })

	public := e.edit("product", func(t *schema.ContentType) { t.Public = true })
	off := e.edit("product", func(t *schema.ContentType) { at(t, "title").Translated = false })
	remove := e.remove("product", "secret")
	newPublic := schema.Change{Type: newType("news")}
	newPublic.Type.Public = true
	// An admin step between harmless steps.
	mixed := e.remove("product", "secret")
	mixed.Type.Label = "New label"

	before := e.snapshot()
	for what, change := range map[string]schema.Change{
		"public": public, "translation off": off, "delete": remove, "a new public type": newPublic, "mixed": mixed,
	} {
		plan := e.plan(change)
		if !slices.ContainsFunc(plan.Steps, schema.Step.NeedsAdmin) {
			t.Errorf("%s: no step needs an admin: %v", what, stepNames(plan))
		}
		// The editor has the hash and confirms the names, as an admin would.
		_, err := e.engine.Apply(ctx, e.tenant, change, plan.Hash, confirmed(plan), false)
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_ADMIN_REQUIRED)
		// The hash of an admin plan does not open another change.
		_, err = e.engine.Apply(ctx, e.tenant, harmless, plan.Hash, confirmed(plan), false)
		wantReason(t, what+" with another change", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
		_, err = e.engine.Apply(ctx, e.tenant, change, e.plan(harmless).Hash, confirmed(plan), false)
		wantReason(t, what+" with a harmless hash", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	}
	// A field that is left out of the request is not deleted.
	left := e.remove("product", "secret")
	left.DeleteFields = nil
	if _, err := e.engine.Plan(ctx, e.tenant, left); err == nil {
		t.Error("a change without a field was planned")
	}
	if _, err := e.engine.Apply(ctx, e.tenant, left, "x", []string{"secret"}, false); err == nil {
		t.Error("a change without a field was applied")
	}
	e.unchanged(before)
	// The editor can do the harmless change.
	_, err := e.engine.Apply(ctx, e.tenant, harmless, e.plan(harmless).Hash, nil, false)
	must(t, err)
}

func TestFailureInTheMiddleChangesNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	e.create("product", field("a", schema.Text, required), field("b", schema.Integer), field("old", schema.Text, hidden))
	e.insert("product", published(values{"a": "1", "b": "2", "old": "3"}, nil))

	change := e.remove("product", "old")
	change.Type.Name = "item"
	at(&change.Type, "a").Name = "c"
	at(&change.Type, "c").Required, at(&change.Type, "b").Translated = false, true
	change.Type.Fields = append(change.Type.Fields, field("extra", schema.Text, translated))
	plan := e.plan(change)

	// A column that the engine does not know makes one of the last statements
	// fail: the rename of "a".
	e.exec(`ALTER TABLE c_product ADD COLUMN c int`)
	before := e.snapshot()
	_, err := e.engine.Apply(ctx, e.tenant, change, plan.Hash, confirmed(plan), true)
	if err == nil || detail(err) != nil {
		t.Errorf("apply = %v, want an error of the database", err)
	}
	e.unchanged(before)
	events := e.auditActions()
	if slices.Contains(events, "content_type.changed") {
		t.Errorf("audit log = %v", events)
	}
	e.exec(`ALTER TABLE c_product DROP COLUMN c`)
	e.apply(change)
}

// auditActions reads the actions of the audit log of the tenant.
// A change that needs too much time changes nothing.
func TestChangeThatNeedsTooMuchTime(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	product := e.create("product", field("name", schema.Text))
	change := e.edit("product", func(t *schema.ContentType) { t.Label = "New" })
	plan := e.plan(change)
	before := e.snapshot()
	const tooLarge = cmsyv1.ErrorReason_ERROR_REASON_CHANGE_TOO_LARGE
	apply := func(ctx context.Context) error {
		_, err := e.engine.Apply(ctx, e.tenant, change, plan.Hash, nil, true)
		return err
	}

	schema.SetTimeouts(&e.engine, time.Nanosecond, time.Nanosecond)
	_, err := e.engine.Plan(ctx, e.tenant, change)
	wantReason(t, "plan", err, tooLarge)
	wantReason(t, "apply", apply(ctx), tooLarge)
	wantReason(t, "delete a type", e.engine.DeleteType(ctx, e.tenant, product.ID, "product"), tooLarge)
	_, err = e.engine.AddLocale(ctx, e.tenant, "de", "Deutsch")
	wantReason(t, "add a language", err, tooLarge)
	_, err = e.engine.UpdateLocale(ctx, e.tenant, "sr", nil, new(true))
	wantReason(t, "change a language", err, tooLarge)
	wantReason(t, "default language", e.engine.SetDefaultLocale(ctx, e.tenant, "sr"), tooLarge)
	wantReason(t, "delete a language", e.engine.DeleteLocale(ctx, e.tenant, "sr", "sr"), tooLarge)
	e.unchanged(before)

	// The limit also stops a change in the middle.
	schema.SetTimeouts(&e.engine, time.Minute, 300*time.Millisecond)
	release := hold(t, e)
	defer release()
	wantReason(t, "apply that waits", apply(ctx), tooLarge)

	// A request that the client stops is not too large.
	schema.SetTimeouts(&e.engine, time.Minute, time.Minute)
	stopped, cancel := context.WithCancel(ctx)
	time.AfterFunc(300*time.Millisecond, cancel)
	if err := apply(stopped); !errors.Is(err, context.Canceled) {
		t.Errorf("apply of a stopped request = %v", err)
	}
	release()
	e.unchanged(before)
}

func (e *env) auditActions() []string {
	e.t.Helper()
	var out []string
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT action FROM platform.audit_log ORDER BY id")
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return out
}

func TestAuditEvents(t *testing.T) {
	ctx := db.WithActor(context.Background(), db.Actor{Kind: db.ActorUser, UserID: uuid.NewV7(), Name: "Ed"})
	e := newEnv(t)
	change := schema.Change{Type: newType("product", field("secret", schema.Text, hidden))}
	created, err := e.engine.Apply(ctx, e.tenant, change, e.plan(change).Hash, nil, true)
	must(t, err)
	remove := e.remove("product", "secret")
	_, err = e.engine.Apply(ctx, e.tenant, remove, e.plan(remove).Hash, []string{"secret"}, true)
	must(t, err)
	hide := e.edit("product", func(t *schema.ContentType) { t.Hidden = true })
	e.apply(hide)
	must(t, e.engine.DeleteType(ctx, e.tenant, created.ID, "product"))
	_, err = e.engine.AddLocale(ctx, e.tenant, "sr", "Srpski")
	must(t, err)
	_, err = e.engine.UpdateLocale(ctx, e.tenant, "sr", nil, new(true))
	must(t, err)
	must(t, e.engine.DeleteLocale(ctx, e.tenant, "sr", "sr"))

	var got []string
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT action || ' ' || actor_name || ' ' || (details - 'name')::text
			FROM platform.audit_log WHERE action <> 'tenant.created' ORDER BY id`)
		if err != nil {
			return err
		}
		got, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	want := []string{
		`content_type.created Ed {"type": "product", "steps": "create_type"}`,
		`content_type.changed Ed {"type": "product", "steps": "delete_field secret", "deleted_fields": "secret"}`,
		`content_type.changed  {"type": "product", "steps": "hide_type"}`,
		`content_type.deleted Ed {"type": "product"}`,
		`locale.added Ed {"code": "sr", "hidden": "false", "default": "false"}`,
		`locale.changed Ed {"code": "sr", "hidden": "true", "default": "false"}`,
		`locale.deleted Ed {"code": "sr", "hidden": "true", "default": "false"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit log =\n%s", strings.Join(got, "\n"))
	}
	version := e.strings("SELECT schema_version::text FROM platform.tenants WHERE id = $1", e.tenant.ID)
	// The first version is 1, and each of the seven changes adds one.
	if version[0] != "8" {
		t.Errorf("schema version = %v", version)
	}
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	person := e.create("person", field("name", schema.Text, required))
	_, err := e.d.SetTenantLimits(ctx, e.tenant.ID, db.Limits{ContentTypes: 3, Fields: 3, BlockTypes: 50})
	must(t, err)
	e.create("product", field("name", schema.Text), field("code", schema.Text), field("price", schema.Integer))
	before := e.snapshot()

	reason := map[string]cmsyv1.ErrorReason{
		"type name in use": cmsyv1.ErrorReason_ERROR_REASON_NAME_TAKEN,
		"field name twice": cmsyv1.ErrorReason_ERROR_REASON_NAME_TAKEN,
		"reserved field":   cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED,
		"system column":    cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED,
		"reserved type":    cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED,
		"too many fields":  cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED,
		"new type, fields": cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED,
		"old revision":     cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED,
		"other kind":       cmsyv1.ErrorReason_ERROR_REASON_CHANGE_NOT_POSSIBLE,
		"delete visible":   cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN,
		"new as type":      cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED,
		"bad pattern":      cmsyv1.ErrorReason_ERROR_REASON_INVALID_PATTERN,
	}
	fresh := func(change func(t *schema.ContentType)) schema.Change {
		c := schema.Change{Type: newType("news", field("title", schema.Text), field("n", schema.Integer))}
		change(&c.Type)
		return c
	}
	edit := func(change func(t *schema.ContentType)) schema.Change { return e.edit("product", change) }
	add := func(f schema.Field) schema.Change {
		return fresh(func(t *schema.ContentType) { t.Fields = append(t.Fields, f) })
	}
	deleteVisible := e.remove("product", "name")
	foreign := e.edit("product", func(t *schema.ContentType) { t.Fields[0].ID = e.typ("person").Fields[0].ID })
	unknownDelete := edit(func(*schema.ContentType) {})
	unknownDelete.DeleteFields = []uuid.UUID{e.typ("person").Fields[0].ID}
	minimum, maximum := int64(2), int64(1)

	changes := map[string]schema.Change{
		"type name in use": fresh(func(t *schema.ContentType) { t.Name = "product" }),
		"field name twice": add(field("title", schema.Integer)),
		"reserved field":   add(field("status", schema.Text)),
		"system column":    add(field("xmin", schema.Text)),
		"reserved type":    fresh(func(t *schema.ContentType) { t.Name = "constructor" }),
		"new as type":      fresh(func(t *schema.ContentType) { t.Name = "new" }),
		"too many fields":  edit(func(t *schema.ContentType) { t.Fields = append(t.Fields, field("more", schema.Text)) }),
		"new type, fields": fresh(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("a", schema.Text), field("b", schema.Text))
		}),
		"old revision":   edit(func(t *schema.ContentType) { t.Revision-- }),
		"other kind":     edit(func(t *schema.ContentType) { t.Kind = schema.Single }),
		"delete visible": deleteVisible,

		"bad type name":   fresh(func(t *schema.ContentType) { t.Name = "News" }),
		"long field name": add(field(strings.Repeat("a", 41), schema.Text)),
		"quoted name":     add(field(`a"b`, schema.Text)),
		"empty label":     fresh(func(t *schema.ContentType) { t.Label = "" }),
		"bad preview":     fresh(func(t *schema.ContentType) { t.PreviewURL = "javascript:alert(1)" }),
		"new revision":    fresh(func(t *schema.ContentType) { t.Revision = 1 }),
		"unknown type":    fresh(func(t *schema.ContentType) { t.ID = uuid.NewV7() }),
		"foreign field":   foreign,
		"foreign delete":  unknownDelete,
		"title not text":  edit(func(t *schema.ContentType) { t.TitleName = "price" }),
		"title unknown":   edit(func(t *schema.ContentType) { t.TitleName = "none" }),
		"title hidden":    edit(func(t *schema.ContentType) { t.TitleName, at(t, "name").Hidden = "name", true }),
		"bad pattern":     add(field("x", schema.Text, func(f *schema.Field) { f.Settings.Pattern = "(" })),
		"min above max":   add(field("x", schema.Integer, func(f *schema.Field) { f.Settings.MinInt, f.Settings.MaxInt = &minimum, &maximum })),
		"decimal limits":  add(field("x", schema.Decimal, func(f *schema.Field) { f.Settings.MinDecimal, f.Settings.MaxDecimal = "0.2", "0.10" })),
		"option twice":    add(field("x", schema.Select, options("a", "a"))),
		"no option":       add(field("x", schema.Select)),
		"no target":       add(field("x", schema.Relation)),
		"unknown target":  add(field("x", schema.Relation, target(schema.ContentType{ID: uuid.NewV7()}))),
		"wrong kind":      add(field("x", "blocks")),
		"source not text": add(field("x", schema.Slug, func(f *schema.Field) { f.Settings.SourceName = "n" })),
		"source unknown":  add(field("x", schema.Slug, func(f *schema.Field) { f.Settings.SourceName = "none" })),
	}
	for what, change := range changes {
		_, err := e.engine.Plan(ctx, e.tenant, change)
		if err == nil {
			t.Errorf("%s: accepted", what)
			continue
		}
		if want := reason[what]; detail(err).GetReason() != want {
			t.Errorf("%s: %v (%v), want %v", what, err, detail(err).GetReason(), want)
		}
		if _, err := e.engine.Apply(ctx, e.tenant, change, "x", nil, true); err == nil {
			t.Errorf("%s: applied", what)
		}
	}
	_, err = e.engine.Plan(ctx, e.tenant, changes["reserved field"])
	if detail(err).GetSubject() != "status" {
		t.Errorf("subject = %q", detail(err).GetSubject())
	}
	e.unchanged(before)

	// A relation keeps its target and its multiple setting.
	_, err = e.d.SetTenantLimits(ctx, e.tenant.ID, db.Limits{ContentTypes: 3, Fields: 10, BlockTypes: 50})
	must(t, err)
	e.apply(edit(func(t *schema.ContentType) { t.Fields = append(t.Fields, field("by", schema.Relation, target(person))) }))
	for what, change := range map[string]func(t *schema.ContentType){
		"multiple": func(t *schema.ContentType) { at(t, "by").Settings.Multiple = true },
		"target":   func(t *schema.ContentType) { at(t, "by").Settings.Target = t.ID },
	} {
		_, err := e.engine.Plan(ctx, e.tenant, edit(change))
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_NOT_POSSIBLE)
	}

	// A tenant over a lowered limit can change and delete, but not add.
	_, err = e.d.SetTenantLimits(ctx, e.tenant.ID, db.Limits{ContentTypes: 1, Fields: 1, BlockTypes: 50})
	must(t, err)
	e.apply(edit(func(t *schema.ContentType) { at(t, "price").Hidden = true }))
	e.apply(e.remove("product", "price"))
	_, err = e.engine.Plan(ctx, e.tenant, edit(func(t *schema.ContentType) { t.Fields = append(t.Fields, field("z", schema.Text)) }))
	wantReason(t, "add over the limit", err, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
	_, err = e.engine.Plan(ctx, e.tenant, fresh(func(*schema.ContentType) {}))
	wantReason(t, "type over the limit", err, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
}

// Each SQL keyword and each odd name that the name rule accepts works as the
// name of a type and of a field, also through renames and translation.
func TestKeywordsAsNames(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	_, err := e.d.SetTenantLimits(ctx, e.tenant.ID, db.Limits{ContentTypes: 500, Fields: 300, BlockTypes: 50})
	must(t, err)
	rule := regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	reserved := []string{"id", "type", "state", "locale", "status", "revision", "fields", "constructor"}
	names := []string{strings.Repeat("a", 40), "a__", "c_", "l_", "f_0", "pk_0_c", "oid"}
	for _, word := range e.strings("SELECT word FROM pg_get_keywords() ORDER BY word") {
		if rule.MatchString(word) && !slices.Contains(reserved, word) && !slices.Contains(names, word) {
			names = append(names, word)
		}
	}
	// A row of a table cannot take all names at once.
	n := 0
	for chunk := range slices.Chunk(names, 200) {
		var fields []schema.Field
		entryValues := values{}
		for i, name := range chunk {
			kind := []schema.FieldKind{schema.Text, schema.Integer, schema.Slug}[i%3]
			fields = append(fields, field(name, kind, required))
			entryValues[name] = "1"
		}
		typeName := []string{"select", "from", "where_", "join", "union_"}[n]
		e.create(typeName, fields...)
		e.insert(typeName, published(entryValues, nil))
		// Move all to the language table and give the type another keyword.
		e.apply(e.edit(typeName, func(t *schema.ContentType) {
			t.Name = []string{"table", "as", "in_", "is", "or_"}[n]
			for i := range t.Fields {
				t.Fields[i].Translated = true
			}
		}))
		n++
	}
	// A keyword is also good as the name of a type, and in a rename.
	e.create("user", field("order", schema.Text, translated, unique))
	change := e.edit("user", func(t *schema.ContentType) { t.Name = "group"; at(t, "order").Name = "when" })
	e.apply(change)
}

// Postgres counts deleted columns, so many changes of one type fill its table.
func TestColumnLimit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.create("product", field("name", schema.Text), field("title", schema.Text, translated))
	for _, table := range []string{"c_product", "l_product"} {
		e.exec(`DO $$ BEGIN FOR i IN 1..1495 LOOP
			EXECUTE 'ALTER TABLE ` + table + ` ADD COLUMN x int';
			EXECUTE 'ALTER TABLE ` + table + ` DROP COLUMN x';
		END LOOP; END $$`)
	}
	add := func(prefix string, n int, change ...func(*schema.Field)) schema.Change {
		return e.edit("product", func(t *schema.ContentType) {
			for i := range n {
				t.Fields = append(t.Fields, field(prefix+strconv.Itoa(i), schema.Text, change...))
			}
		})
	}
	// Each table has 1495 dropped columns, its keys and one field: 1498 or 1499.
	e.apply(add("a", 2))
	for what, change := range map[string]schema.Change{
		"base": add("b", 2),
		"lang": add("t", 3, translated),
		"move": e.edit("product", func(t *schema.ContentType) {
			for i := range t.Fields {
				t.Fields[i].Translated = true
			}
		}),
	} {
		_, err := e.engine.Plan(ctx, e.tenant, change)
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
		_, err = e.engine.Apply(ctx, e.tenant, change, "x", nil, true)
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
	}
	// Changes that add no column still work.
	e.apply(e.edit("product", func(t *schema.ContentType) { at(t, "name").Name, at(t, "name").Required = "n", true }))
}
