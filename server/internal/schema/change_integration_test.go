//go:build integration

// One test for each row of the change table of the spec, and for each step
// that touches data. Each test has entries in draft and published form, two
// languages and empty values.
package schema_test

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// every makes a type with one field of each kind, shared and translated.
func (e *env) every(name string, translate bool) schema.ContentType {
	e.t.Helper()
	person := e.create(name+"_person", field("name", schema.Text))
	fields := []schema.Field{
		field("text", schema.Text, unique),
		field("long", schema.LongText),
		field("slug", schema.Slug),
		field("rich", schema.RichText),
		field("int", schema.Integer),
		field("dec", schema.Decimal),
		field("flag", schema.Boolean),
		field("day", schema.Date),
		field("moment", schema.DateTime),
		field("one", schema.Select, options("a", "b")),
		field("many", schema.Select, options("a", "b"), multiple),
		field("owner", schema.Relation, target(person)),
		field("friends", schema.Relation, target(person), multiple),
	}
	for i := range fields {
		fields[i].Translated = translate
	}
	return e.create(name, fields...)
}

func sample(n int, friends []uuid.UUID) values {
	s := strconv.Itoa(n)
	return values{
		"text": "text " + s, "long": "long " + s, "slug": "slug-" + s,
		"rich": `{"type": "doc"}`, "int": s, "dec": s + ".50", "flag": "true", "day": "2026-01-0" + s,
		"moment": "2026-01-02 03:04:05+00", "one": "a", "many": []string{"a", "b"},
		"owner": friends[0].String(), "friends": friends,
	}
}

func (e *env) people(typeName string) []uuid.UUID {
	e.t.Helper()
	return []uuid.UUID{
		e.insert(typeName, draft(values{"name": "Ana"}, nil)),
		e.insert(typeName, draft(values{"name": "Bo"}, nil)),
	}
}

func TestEveryKindCanTurnTranslationOnAndOff(t *testing.T) {
	e := newEnv(t, "sr", "de")
	e.every("page", false)
	friends := e.people("page_person")
	full := e.insert("page", published(sample(1, friends), nil))
	// A draft that differs from the published form, and an empty entry.
	changed := e.insert("page", entry{
		Draft:     &state{Shared: sample(2, []uuid.UUID{friends[1], friends[0]})},
		Published: &state{Shared: sample(3, friends)},
	})
	empty := e.insert("page", published(values{}, nil))

	on := e.edit("page", func(t *schema.ContentType) {
		for i := range t.Fields {
			t.Fields[i].Translated = true
		}
	})
	plan := e.plan(on)
	if got := affectedOf(t, plan, translateOn); got != 2 {
		t.Errorf("affected = %d, want 2", got)
	}
	e.apply(on)
	// The entries had no language, so the default language has the values.
	e.wantEntry("full", "page", full, published(values{}, languages{"en": sample(1, friends)}))
	e.wantEntry("changed", "page", changed, entry{
		Draft:     &state{Languages: languages{"en": sample(2, []uuid.UUID{friends[1], friends[0]})}},
		Published: &state{Languages: languages{"en": sample(3, friends)}},
	})
	e.wantEntry("empty", "page", empty, published(values{}, languages{"en": {}}))

	off := e.edit("page", func(t *schema.ContentType) {
		for i := range t.Fields {
			t.Fields[i].Translated = false
		}
	})
	plan = e.plan(off)
	if got := affectedOf(t, plan, translateOff); got != 0 {
		t.Errorf("affected = %d, want 0: there is only the default language", got)
	}
	e.apply(off)
	e.wantEntry("full", "page", full, published(sample(1, friends), nil))
	e.wantEntry("changed", "page", changed, entry{
		Draft:     &state{Shared: sample(2, []uuid.UUID{friends[1], friends[0]})},
		Published: &state{Shared: sample(3, friends)},
	})
	e.wantEntry("empty", "page", empty, published(values{}, nil))
}

func TestTurnTranslationOnCopiesToEachLanguage(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("title", schema.Text, translated, required),
		field("code", schema.Text, unique, required),
		field("friends", schema.Relation, target(person), multiple),
		field("note", schema.LongText),
	)
	both := e.insert("product", published(
		values{"code": "x1", "friends": friends, "note": "hello"},
		languages{"en": {"title": "Bread"}, "sr": {"title": "Hleb"}},
	))
	// The draft has one language, the published form only the other one.
	mixed := e.insert("product", entry{
		Draft:     &state{Shared: values{"code": "x2"}, Languages: languages{"sr": {"title": "So"}}},
		Published: &state{Shared: values{"code": "x3"}, Languages: languages{"en": {"title": "Salt"}}},
	})
	none := e.insert("product", draft(values{"code": "x4", "friends": friends[:1]}, nil))

	change := e.edit("product", func(t *schema.ContentType) {
		at(t, "code").Translated = true
		at(t, "friends").Translated = true
		at(t, "note").Translated = true
	})
	plan := e.plan(change)
	e.wantSteps(plan, translateOn, translateOn, translateOn)
	if plan.Steps[0].NeedsAdmin() || plan.Steps[0].DeletesData() {
		t.Error("turning translation on deletes nothing")
	}
	e.apply(change)

	copied := func(title string) values {
		return values{"title": title, "code": "x1", "friends": friends, "note": "hello"}
	}
	e.wantEntry("both", "product", both, published(values{},
		languages{"en": copied("Bread"), "sr": copied("Hleb")}))
	e.wantEntry("mixed", "product", mixed, entry{
		Draft:     &state{Languages: languages{"sr": {"title": "So", "code": "x2"}}},
		Published: &state{Languages: languages{"en": {"title": "Salt", "code": "x3"}}},
	})
	e.wantEntry("none", "product", none, draft(values{},
		languages{"en": {"code": "x4", "friends": friends[:1]}}))
}

func TestTurnTranslationOffKeepsTheDefaultLanguage(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("title", schema.Text, translated),
		field("friends", schema.Relation, target(person), multiple, translated),
		field("note", schema.Text, translated),
	)
	both := e.insert("product", published(values{}, languages{
		"en": {"title": "Bread", "friends": friends[:1]},
		"sr": {"title": "Hleb", "friends": friends[1:], "note": "only sr"},
	}))
	onlySr := e.insert("product", published(values{}, languages{"sr": {"title": "So", "friends": friends}}))
	onlyEn := e.insert("product", draft(values{}, languages{"en": {"title": "Salt"}}))

	change := e.edit("product", func(t *schema.ContentType) {
		at(t, "title").Translated = false
		at(t, "friends").Translated = false
	})
	plan := e.plan(change)
	e.wantSteps(plan, translateOff, translateOff)
	for _, s := range plan.Steps {
		if !s.NeedsAdmin() || !s.DeletesData() || s.Affected != 2 {
			t.Errorf("step %v: admin %v, data %v, affected %d", s, s.NeedsAdmin(), s.DeletesData(), s.Affected)
		}
	}
	_, err := e.engine.Apply(context.Background(), e.tenant, change, plan.Hash, []string{"title"}, true)
	wantReason(t, "one name is not confirmed", err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED)
	e.apply(change)
	// "note" stays translated, so the languages of the entries stay.
	e.wantEntry("both", "product", both, published(values{"title": "Bread", "friends": friends[:1]},
		languages{"en": {}, "sr": {"note": "only sr"}}))
	e.wantEntry("only sr", "product", onlySr, published(values{}, languages{"sr": {}}))
	e.wantEntry("only en", "product", onlyEn, draft(values{"title": "Salt"}, languages{"en": {}}))

	// With the last translated field the language table goes.
	e.apply(e.edit("product", func(t *schema.ContentType) { at(t, "note").Translated = false }))
	e.wantEntry("both", "product", both, published(values{"title": "Bread", "friends": friends[:1]}, nil))
}

func TestTurnTranslationOffWithoutADefaultValue(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product", field("title", schema.Text, translated, required))
	e.apply(e.edit("product", func(t *schema.ContentType) { t.TitleName = "title" }))
	e.insert("product", published(values{}, languages{"en": {"title": "Bread"}}))
	id := e.insert("product", published(values{}, languages{"sr": {"title": "Hleb"}}))

	change := e.edit("product", func(t *schema.ContentType) { at(t, "title").Translated = false })
	problem := e.blocked(change, missingValues, 1)
	if problem.Entries[0].ID != id || problem.Entries[0].Locale != "" || problem.Entries[0].Title != "Hleb" {
		t.Errorf("entry = %+v", problem.Entries[0])
	}
}

// The plan of a translation change is old when the default language changes,
// because the change then keeps other values.
func TestTranslationPlanDependsOnTheDefaultLanguage(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product", field("title", schema.Text, translated))
	change := e.edit("product", func(t *schema.ContentType) { at(t, "title").Translated = false })
	plan := e.plan(change)
	must(t, e.engine.SetDefaultLocale(context.Background(), e.tenant, "sr"))
	_, err := e.engine.Apply(context.Background(), e.tenant, change, plan.Hash, confirmed(plan), true)
	wantReason(t, "apply", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
}

func TestRenameKeepsData(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("a", schema.Text, unique, required),
		field("b", schema.Text, required),
		field("c", schema.Integer),
		field("ta", schema.Text, translated, required),
		field("tb", schema.Slug, translated),
		field("owner", schema.Relation, target(person)),
		field("friends", schema.Relation, target(person), multiple),
		field("gone", schema.Text, hidden),
		field("moved", schema.Text, required),
	)
	id := e.insert("product", published(
		values{"a": "A", "b": "B", "c": "3", "owner": friends[0].String(), "friends": friends, "gone": "G", "moved": "M"},
		languages{"en": {"ta": "TA", "tb": "tb"}, "sr": {"ta": "TAsr"}},
	))

	// Swap a and b. A chain: friends -> owner -> boss. A new field takes the
	// name of a deleted field, another the name of a renamed field, and "moved"
	// becomes translated with the old name of a translated field.
	change := e.remove("product", "gone")
	names := map[string]string{
		"a": "b", "b": "a", "ta": "tb", "tb": "ta", "owner": "boss", "friends": "owner", "moved": "mover",
	}
	for i := range change.Type.Fields {
		if name, ok := names[change.Type.Fields[i].Name]; ok {
			change.Type.Fields[i].Name = name
		}
	}
	at(&change.Type, "mover").Translated = true
	change.Type.Fields = append(change.Type.Fields,
		field("gone", schema.Text), field("moved", schema.Integer), field("friends", schema.Boolean))
	change.Type.Name = "item"
	e.apply(change)

	e.wantEntry("renamed", "item", id, published(
		values{"b": "A", "a": "B", "c": "3", "boss": friends[0].String(), "owner": friends},
		languages{"en": {"tb": "TA", "ta": "tb", "mover": "M"}, "sr": {"tb": "TAsr", "mover": "M"}},
	))
}

func TestRenameType(t *testing.T) {
	e := newEnv(t)
	e.create("product", field("title", schema.Text, translated), field("price", schema.Integer))
	id := e.insert("product", published(values{"price": "3"}, languages{"en": {"title": "Bread"}}))
	change := e.edit("product", func(t *schema.ContentType) { t.Name = "item" })
	e.wantSteps(e.plan(change), renameType)
	e.apply(change)
	// The old name is free for a new type, with new tables and indexes.
	e.create("product", field("title", schema.Text, translated))
	e.wantEntry("renamed", "item", id, published(values{"price": "3"}, languages{"en": {"title": "Bread"}}))
}

// Tables are named c_{name} and l_{name}. A name of a type cannot collide with
// another table or index.
func TestTypeNamesThatLookLikeObjects(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{
		"product", "product_l", "product_pkey", "l_product", "c_product", "content_types", "documents", "links",
	} {
		e.create(name, field("title", schema.Text, translated))
	}
}

func TestHideAndDeleteAField(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("title", schema.Text, translated, required),
		field("code", schema.Text, required),
		field("friends", schema.Relation, target(person), multiple),
	)
	id := e.insert("product", published(values{"code": "x", "friends": friends},
		languages{"en": {"title": "Bread"}, "sr": {"title": "Hleb"}}))
	other := e.insert("product", draft(values{}, nil))
	want := published(values{"code": "x", "friends": friends},
		languages{"en": {"title": "Bread"}, "sr": {"title": "Hleb"}})

	hide := e.edit("product", func(t *schema.ContentType) {
		for i := range t.Fields {
			t.Fields[i].Hidden = true
		}
	})
	plan := e.plan(hide)
	e.wantSteps(plan, hideField, hideField, hideField)
	for _, s := range plan.Steps {
		if s.Affected != 1 || s.NeedsAdmin() {
			t.Errorf("step %v: affected %d", s, s.Affected)
		}
	}
	e.apply(hide)
	e.wantEntry("hidden", "product", id, want)
	// A hidden field is not required.
	e.insert("product", published(values{}, languages{"en": {}}))

	remove := e.remove("product", "title", "code", "friends")
	plan = e.plan(remove)
	e.wantSteps(plan, deleteField, deleteField, deleteField)
	for _, s := range plan.Steps {
		if s.Affected != 1 || !s.NeedsAdmin() || !s.DeletesData() {
			t.Errorf("step %v: affected %d", s, s.Affected)
		}
	}
	e.apply(remove)
	e.wantEntry("deleted", "product", id, published(values{}, nil))
	e.wantEntry("draft", "product", other, draft(values{}, nil))
	if n := e.strings("SELECT count(*)::text FROM links"); n[0] != "0" {
		t.Errorf("links = %v", n)
	}
}

func TestMakeRequired(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("name", schema.Text, translated),
		field("price", schema.Decimal),
		field("friends", schema.Relation, target(person), multiple),
	)
	e.apply(e.edit("product", func(t *schema.ContentType) { t.TitleName = "name" }))
	full := e.insert("product", published(values{"price": "1", "friends": friends},
		languages{"en": {"name": "Bread"}, "sr": {"name": "Hleb"}}))
	lacking := e.insert("product", published(values{}, languages{"en": {"name": "Salt"}, "sr": {}}))
	// A draft can lack values.
	e.insert("product", draft(values{}, nil))

	change := e.edit("product", func(t *schema.ContentType) { at(t, "price").Required = true })
	e.wantSteps(e.plan(change), makeRequired)
	problem := e.blocked(change, missingValues, 1)
	if got := problem.Entries[0]; got.ID != lacking || got.Title != "Salt" || got.Locale != "" {
		t.Errorf("entry = %+v", got)
	}

	// The title is the one of the default language.
	change = e.edit("product", func(t *schema.ContentType) { at(t, "name").Required = true })
	problem = e.blocked(change, missingValues, 1)
	if got := problem.Entries[0]; got.ID != lacking || got.Title != "Salt" || got.Locale != "sr" {
		t.Errorf("entry = %+v", got)
	}
	// A relation with many targets has no constraint, but the same check.
	change = e.edit("product", func(t *schema.ContentType) { at(t, "friends").Required = true })
	e.blocked(change, missingValues, 1)

	e.exec("UPDATE l_product SET name = 'So' WHERE doc_id = '" + lacking.String() + "' AND locale = 'sr'")
	e.exec("UPDATE c_product SET price = 2 WHERE doc_id = '" + lacking.String() + "'")
	e.apply(e.edit("product", func(t *schema.ContentType) {
		at(t, "price").Required, at(t, "name").Required = true, true
	}))
	e.apply(e.edit("product", func(t *schema.ContentType) {
		at(t, "price").Required, at(t, "name").Required = false, false
	}))
	e.wantEntry("full", "product", full, published(values{"price": "1", "friends": friends},
		languages{"en": {"name": "Bread"}, "sr": {"name": "Hleb"}}))
}

func TestProblemsListTheFirstEntries(t *testing.T) {
	e := newEnv(t)
	e.create("product", field("price", schema.Integer))
	for range 25 {
		e.insert("product", published(values{}, nil))
	}
	change := e.edit("product", func(t *schema.ContentType) { at(t, "price").Required = true })
	if problem := e.blocked(change, missingValues, 25); len(problem.Entries) != 20 {
		t.Errorf("entries = %d", len(problem.Entries))
	}
}

func TestShowRequiredFieldAndAddRequiredField(t *testing.T) {
	e := newEnv(t)
	e.create("product", field("code", schema.Text, required, hidden))
	e.insert("product", published(values{}, nil))

	show := e.edit("product", func(t *schema.ContentType) { at(t, "code").Hidden = false })
	e.wantSteps(e.plan(show), showField)
	e.blocked(show, missingValues, 1)

	for _, f := range []schema.Field{
		field("price", schema.Integer, required),
		field("title", schema.Text, required, translated),
	} {
		e.blocked(e.edit("product", func(t *schema.ContentType) { t.Fields = append(t.Fields, f) }), missingValues, 1)
	}
}

func TestAddFieldsToATypeWithEntries(t *testing.T) {
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	e.create("product", field("price", schema.Integer))
	id := e.insert("product", published(values{"price": "2"}, nil))

	change := e.edit("product", func(t *schema.ContentType) {
		t.Fields = append(t.Fields,
			field("note", schema.Text, unique), field("title", schema.Text, translated, unique),
			field("owner", schema.Relation, target(person)))
	})
	e.wantSteps(e.plan(change), addField, addField, addField)
	e.apply(change)
	// The entry has the default language now, so it is not in no language.
	e.wantEntry("added", "product", id, published(values{"price": "2"}, languages{"en": {}}))
}

func TestAddARelationWithManyTargets(t *testing.T) {
	e := newEnv(t)
	person := e.create("person", field("name", schema.Text))
	e.create("product")
	id := e.insert("product", published(values{}, nil))
	e.apply(e.edit("product", func(t *schema.ContentType) {
		t.Fields = append(t.Fields, field("friends", schema.Relation, target(person), multiple, translated))
	}))
	e.wantEntry("added", "product", id, published(values{}, languages{"en": {}}))
}

func TestChangeFieldKind(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product",
		field("number", schema.Integer, required),
		field("name", schema.Text, unique),
		field("color", schema.Select, options("red", "blue"), required),
		field("tnumber", schema.Integer, translated),
		field("tcolor", schema.Select, options("red"), translated),
	)
	id := e.insert("product", published(
		values{"number": "9007199254740993", "name": "n", "color": "red"},
		languages{"en": {"tnumber": "1", "tcolor": "red"}, "sr": {}},
	))
	empty := e.insert("product", draft(values{}, nil))

	change := e.edit("product", func(t *schema.ContentType) {
		at(t, "number").Kind, at(t, "number").Name = schema.Decimal, "amount"
		at(t, "tnumber").Kind = schema.Decimal
		at(t, "name").Kind, at(t, "name").Settings.Unique = schema.LongText, false
		at(t, "color").Settings.Multiple = true
		// The kind and the translation change at the same time.
		at(t, "tcolor").Settings.Multiple, at(t, "tcolor").Translated = true, false
	})
	plan := e.plan(change)
	e.wantSteps(plan, renameField, changeKind, changeKind, removeUnique, changeKind, changeKind,
		translateOff, changeKind)
	e.apply(change)
	e.wantEntry("changed", "product", id, published(
		values{"amount": "9007199254740993", "name": "n", "color": []string{"red"}, "tcolor": []string{"red"}},
		languages{"en": {"tnumber": "1"}, "sr": {}},
	))
	e.wantEntry("empty", "product", empty, draft(values{}, nil))

	for what, change := range map[string]func(t *schema.ContentType){
		"decimal to integer": func(t *schema.ContentType) { at(t, "amount").Kind = schema.Integer },
		"long text to text":  func(t *schema.ContentType) { at(t, "name").Kind = schema.Text },
		"text to slug":       func(t *schema.ContentType) { at(t, "name").Kind = schema.Slug },
		"multiple to single": func(t *schema.ContentType) { at(t, "color").Settings.Multiple = false },
		"select to text":     func(t *schema.ContentType) { at(t, "color").Kind = schema.Text },
	} {
		_, err := e.engine.Plan(context.Background(), e.tenant, e.edit("product", change))
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_NOT_POSSIBLE)
	}
}

func TestUnique(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product", field("code", schema.Text), field("name", schema.Text, translated))
	// Drafts and published entries are counted apart, and each language too.
	a := e.insert("product", published(values{"code": "x"}, languages{"en": {"name": "n"}}))
	e.insert("product", entry{
		Draft:     &state{Shared: values{"code": "y"}, Languages: languages{"sr": {"name": "n"}}},
		Published: &state{Shared: values{"code": "z"}, Languages: languages{"en": {"name": "m"}}},
	})
	e.insert("product", published(values{}, languages{"en": {}}))
	e.insert("product", published(values{}, languages{"en": {}}))
	makeUnique := func(name string) schema.Change {
		return e.edit("product", func(t *schema.ContentType) { at(t, name).Settings.Unique = true })
	}
	e.wantSteps(e.plan(makeUnique("code")), addUnique)
	e.apply(makeUnique("code"))
	// "n" is in en and in sr, so it is unique in each language.
	e.apply(makeUnique("name"))
	e.apply(e.edit("product", func(t *schema.ContentType) { at(t, "code").Settings.Unique = false }))
	e.apply(e.edit("product", func(t *schema.ContentType) { at(t, "name").Settings.Unique = false }))

	e.exec("UPDATE c_product SET code = 'x' WHERE state = 'draft' AND code = 'y'")
	problem := e.blocked(makeUnique("code"), duplicateValues, 2)
	if len(problem.Entries) != 2 || problem.Entries[0].ID != a {
		t.Errorf("entries = %+v", problem.Entries)
	}
	// The translation goes off, and the default language has no duplicates.
	e.apply(e.edit("product", func(t *schema.ContentType) {
		at(t, "name").Settings.Unique, at(t, "name").Translated = true, false
	}))
}

// Translation on copies a shared value to each language of an entry. Two
// entries with different languages can then both have the value.
func TestUniqueWithTranslationOn(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product", field("name", schema.Text, translated), field("code", schema.Text))
	e.insert("product", draft(values{"code": "x"}, languages{"en": {}}))
	e.insert("product", draft(values{"code": "x"}, languages{"sr": {}}))
	change := func() schema.Change {
		return e.edit("product", func(t *schema.ContentType) {
			at(t, "code").Translated, at(t, "code").Settings.Unique = true, true
		})
	}
	e.insert("product", draft(values{"code": "x"}, languages{"sr": {}}))
	e.blocked(change(), duplicateValues, 2)
	e.exec("UPDATE c_product SET code = NULL WHERE doc_id IN (SELECT doc_id FROM l_product WHERE locale = 'en')")
	e.exec(`UPDATE c_product SET code = 'y' WHERE doc_id =
		(SELECT doc_id FROM l_product WHERE locale = 'sr' ORDER BY doc_id DESC LIMIT 1)`)
	e.apply(change())
}

func TestRemoveOptions(t *testing.T) {
	e := newEnv(t, "sr")
	e.create("product",
		field("one", schema.Select, options("a", "b", "c")),
		field("many", schema.Select, options("a", "b", "c"), multiple, translated),
	)
	id := e.insert("product", published(values{"one": "b"}, languages{"en": {"many": []string{"a", "b"}}}))
	e.insert("product", draft(values{"one": "a"}, languages{"sr": {"many": []string{"c"}}}))

	change := e.edit("product", func(t *schema.ContentType) {
		for _, name := range []string{"one", "many"} {
			at(t, name).Settings.Options = slices.DeleteFunc(slices.Clone(at(t, name).Settings.Options),
				func(o schema.Option) bool { return o.Value == "b" })
		}
	})
	plan := e.plan(change)
	e.wantSteps(plan, removeOptions, removeOptions)
	for _, s := range plan.Steps {
		if s.Affected != 1 {
			t.Errorf("step %v: affected %d", s, s.Affected)
		}
	}
	e.apply(change)
	e.wantEntry("kept", "product", id, published(values{"one": "b"}, languages{"en": {"many": []string{"a", "b"}}}))
}

func TestTypeSettingsAndOrder(t *testing.T) {
	e := newEnv(t)
	e.create("product", field("name", schema.Text), field("price", schema.Integer))
	id := e.insert("product", published(values{"name": "n", "price": "1"}, nil))
	steps := func(change func(t *schema.ContentType), want ...stepKind) {
		t.Helper()
		c := e.edit("product", change)
		e.wantSteps(e.plan(c), want...)
		e.apply(c)
	}
	steps(func(t *schema.ContentType) {
		t.Label, t.TitleName, t.PreviewURL = "Products", "name", "https://example.com/{id}"
	}, typeSettings)
	steps(func(t *schema.ContentType) { t.Public = true }, makePublic)
	steps(func(t *schema.ContentType) { t.Public = false }, makePrivate)
	steps(func(t *schema.ContentType) { t.Fields[0], t.Fields[1] = t.Fields[1], t.Fields[0] }, reorder)
	steps(func(t *schema.ContentType) {
		at(t, "name").Help, at(t, "price").Settings.MinInt = "Help", new(int64(1))
	}, fieldSettings, fieldSettings)
	// The title field and the source field keep their field through a rename.
	steps(func(t *schema.ContentType) {
		slug := field("slug", schema.Slug)
		slug.Settings.SourceName = "name"
		t.Fields = append(t.Fields, slug)
	}, addField)
	steps(func(t *schema.ContentType) {
		at(t, "name").Name, t.TitleName, at(t, "slug").Settings.SourceName = "title", "title", "title"
	}, renameField)
	saved := e.typ("product").Named()
	if saved.TitleName != "title" || saved.Fields[index(&saved, "slug")].Settings.SourceName != "title" {
		t.Errorf("saved = %+v", saved)
	}

	change := e.edit("product", func(*schema.ContentType) {})
	if plan := e.plan(change); len(plan.Steps) != 0 || plan.Hash != "" {
		t.Errorf("plan of no change = %+v", plan)
	}
	_, err := e.engine.Apply(context.Background(), e.tenant, change, "x", nil, true)
	if err == nil {
		t.Error("a change without steps was applied")
	}
	e.wantEntry("data", "product", id, published(values{"title": "n", "price": "1"}, nil))
}

func TestHideAndDeleteAType(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	category := e.create("category", field("name", schema.Text, translated))
	e.apply(e.edit("category", func(t *schema.ContentType) {
		t.Fields = append(t.Fields,
			field("parent", schema.Relation, target(category)),
			field("related", schema.Relation, target(category), multiple))
	}))
	product := e.create("product", field("category", schema.Relation, target(category)))
	root := e.insert("category", published(values{}, languages{"en": {"name": "Root"}}))
	child := e.insert("category", published(
		values{"parent": root.String(), "related": []uuid.UUID{root}}, languages{"sr": {"name": "Child"}}))
	e.exec("INSERT INTO links (source_id, state, field_id, position, target_id) SELECT '" + root.String() +
		"', 'draft', id, 0, '" + child.String() + "' FROM fields WHERE name = 'related'")
	kept := e.insert("product", published(values{}, nil))

	change := e.edit("category", func(t *schema.ContentType) { t.Hidden = true })
	plan := e.plan(change)
	e.wantSteps(plan, hideType)
	if plan.Steps[0].Affected != 2 {
		t.Errorf("affected = %d", plan.Steps[0].Affected)
	}
	err := e.engine.DeleteType(ctx, e.tenant, category.ID, "category")
	wantReason(t, "delete a visible type", err, cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN)
	e.apply(change)
	// A new field cannot link to a hidden type.
	_, err = e.engine.Plan(ctx, e.tenant, e.edit("product", func(t *schema.ContentType) {
		t.Fields = append(t.Fields, field("other", schema.Relation, target(category)))
	}))
	if err == nil {
		t.Error("a new field links to a hidden type")
	}

	entries, uses, err := e.engine.PlanTypeDeletion(ctx, e.tenant, category.ID)
	must(t, err)
	if entries != 2 || len(uses) != 1 || uses[0].TypeName != "product" || uses[0].FieldName != "category" {
		t.Errorf("plan = %d, %+v", entries, uses)
	}
	before := e.snapshot()
	err = e.engine.DeleteType(ctx, e.tenant, category.ID, "category")
	wantReason(t, "delete a used type", err, cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE)
	e.unchanged(before)
	// A hidden field also counts.
	e.apply(e.edit("product", func(t *schema.ContentType) { at(t, "category").Hidden = true }))
	err = e.engine.DeleteType(ctx, e.tenant, category.ID, "category")
	wantReason(t, "delete a type of a hidden field", err, cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE)
	e.apply(e.remove("product", "category"))
	before = e.snapshot()
	err = e.engine.DeleteType(ctx, e.tenant, category.ID, "categories")
	wantReason(t, "wrong name", err, cmsyv1.ErrorReason_ERROR_REASON_NAME_MISMATCH)
	e.unchanged(before)

	must(t, e.engine.DeleteType(ctx, e.tenant, category.ID, "category"))
	e.check()
	counts := e.strings(`SELECT (SELECT count(*) FROM documents)::text || ' ' || (SELECT count(*) FROM links)::text ||
		' ' || (SELECT count(*) FROM fields WHERE type_id <> '` + product.ID.String() + `')::text`)
	if counts[0] != "1 0 0" {
		t.Errorf("documents, links, fields = %v", counts)
	}
	e.wantEntry("other type", "product", kept, published(values{}, nil))

	change = e.edit("product", func(t *schema.ContentType) { t.Hidden = true })
	e.apply(change)
	change = e.edit("product", func(t *schema.ContentType) { t.Hidden = false })
	e.wantSteps(e.plan(change), showType)
	e.apply(change)
}

// The entries of a deleted type are removed after the change of the schema, so
// that the change does not wait for them.
func TestDeleteTypeRemovesItsEntriesInBatches(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	category := e.create("category", field("name", schema.Text))
	for _, name := range []string{"note", "old"} {
		e.create(name, field("about", schema.Relation, target(category)))
		e.apply(e.edit(name, func(t *schema.ContentType) { t.Hidden = true }))
	}
	note, old := e.typ("note"), e.typ("old")
	e.exec("INSERT INTO documents (type_id) SELECT '" + note.ID.String() + "' FROM generate_series(1, 1200)")
	e.exec("INSERT INTO documents (type_id) SELECT '" + old.ID.String() + "' FROM generate_series(1, 3)")
	kept := e.insert("category", published(values{"name": "a"}, nil))
	left := func() string {
		return e.strings("SELECT count(*)::text FROM documents WHERE type_id IS NULL")[0]
	}

	// A removal that fails does not fail the deletion: the type is gone.
	schema.SetCleanupTimeout(&e.engine, 0)
	must(t, e.engine.DeleteType(ctx, e.tenant, note.ID, "note"))
	e.check()
	if got := left(); got != "1200" {
		t.Errorf("entries of the deleted type = %s, want 1200", got)
	}
	// They are not entries of any type any more.
	if entries, _, err := e.engine.PlanTypeDeletion(ctx, e.tenant, old.ID); err != nil || entries != 3 {
		t.Errorf("entries of the other type = %d, %v", entries, err)
	}

	// A removal skips a row that other work has.
	schema.SetCleanupTimeout(&e.engine, time.Minute)
	conn := e.connect()
	defer func() { must(t, conn.Close(ctx)) }()
	tx, err := conn.Begin(ctx)
	must(t, err)
	_, err = tx.Exec(ctx, "SELECT FROM documents WHERE type_id IS NULL LIMIT 1 FOR UPDATE")
	must(t, err)
	schema.RemoveDeletedEntries(ctx, e.engine, e.tenant)
	if got := left(); got != "1" {
		t.Errorf("entries of the deleted types = %s, want only the locked one", got)
	}
	must(t, tx.Rollback(ctx))
	// The next deletion takes what is left.
	must(t, e.engine.DeleteType(ctx, e.tenant, old.ID, "old"))
	e.check()
	if got := left(); got != "0" {
		t.Errorf("entries of the deleted types = %s", got)
	}
	if got := e.strings("SELECT id::text FROM documents WHERE type_id IS NOT NULL"); !slices.Equal(got, []string{kept.String()}) {
		t.Errorf("other entries = %v", got)
	}
}

func TestLocales(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	person := e.create("person", field("name", schema.Text))
	friends := e.people("person")
	e.create("product",
		field("title", schema.Text, translated, required),
		field("shared", schema.Relation, target(person), multiple),
		field("local", schema.Relation, target(person), multiple, translated),
	)
	e.create("page", field("body", schema.LongText))
	page := e.insert("page", published(values{"body": "b"}, nil))
	both := e.insert("product", published(values{"shared": friends}, languages{
		"en": {"title": "Bread", "local": friends[:1]}, "sr": {"title": "Hleb", "local": friends[1:]},
	}))
	// Published only in sr, and a draft in en.
	onlySr := e.insert("product", entry{
		Draft: &state{
			Shared:    values{"shared": friends},
			Languages: languages{"en": {"title": "Salt"}, "sr": {"title": "So"}},
		},
		Published: &state{Shared: values{"shared": friends}, Languages: languages{"sr": {"title": "So"}}},
	})
	draftSr := e.insert("product", draft(values{}, languages{"sr": {"title": "Ulje"}}))

	locale, err := e.engine.AddLocale(ctx, e.tenant, "de-CH", "Deutsch")
	must(t, err)
	if locale.Code != "de-CH" || locale.IsDefault || locale.Hidden {
		t.Errorf("new locale = %+v", locale)
	}
	_, err = e.engine.AddLocale(ctx, e.tenant, "de-CH", "Deutsch")
	wantReason(t, "the same code", err, cmsyv1.ErrorReason_ERROR_REASON_NAME_TAKEN)
	for _, bad := range []string{"", "de_CH", "x\x00", "'; DROP TABLE locales; --"} {
		if _, err := e.engine.AddLocale(ctx, e.tenant, bad, "x"); err == nil {
			t.Errorf("the code %q was accepted", bad)
		}
	}
	if _, err := e.engine.AddLocale(ctx, e.tenant, "fr", "  "); err == nil {
		t.Error("an empty name was accepted")
	}

	_, err = e.engine.UpdateLocale(ctx, e.tenant, "en", nil, new(true))
	wantReason(t, "hide the default", err, cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE)
	err = e.engine.DeleteLocale(ctx, e.tenant, "en", "en")
	wantReason(t, "delete the default", err, cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE)
	err = e.engine.DeleteLocale(ctx, e.tenant, "sr", "sr")
	wantReason(t, "delete a visible language", err, cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN)
	_, err = e.engine.UpdateLocale(ctx, e.tenant, "sr", nil, new(true))
	must(t, err)
	// A new name from a page that is older than the change does not show the
	// language again.
	renamed, err := e.engine.UpdateLocale(ctx, e.tenant, "sr", new("Српски"), nil)
	must(t, err)
	if !renamed.Hidden || renamed.Name != "Српски" {
		t.Errorf("renamed = %+v", renamed)
	}
	renamed, err = e.engine.UpdateLocale(ctx, e.tenant, "sr", new("Srpski"), nil)
	must(t, err)
	if _, err := e.engine.UpdateLocale(ctx, e.tenant, "sr", nil, nil); err == nil {
		t.Error("a request without a change was accepted")
	}
	err = e.engine.SetDefaultLocale(ctx, e.tenant, "sr")
	wantReason(t, "a hidden default", err, cmsyv1.ErrorReason_ERROR_REASON_DEFAULT_LOCALE)
	err = e.engine.DeleteLocale(ctx, e.tenant, "sr", "srp")
	wantReason(t, "wrong code", err, cmsyv1.ErrorReason_ERROR_REASON_NAME_MISMATCH)
	must(t, e.engine.SetDefaultLocale(ctx, e.tenant, "de-CH"))
	must(t, e.engine.SetDefaultLocale(ctx, e.tenant, "en"))

	list, err := e.engine.Locales(ctx, e.tenant)
	must(t, err)
	var codes []string
	for _, l := range list {
		codes = append(codes, l.Code+" "+l.Name+" "+strconv.FormatBool(l.IsDefault)+" "+strconv.FormatBool(l.Hidden))
	}
	if want := []string{"en en true false", "sr Srpski false true", "de-CH Deutsch false false"}; !slices.Equal(codes, want) {
		t.Errorf("locales = %v", codes)
	}

	entries, err := e.engine.PlanLocaleDeletion(ctx, e.tenant, "sr")
	must(t, err)
	if entries != 3 {
		t.Errorf("entries = %d", entries)
	}
	must(t, e.engine.DeleteLocale(ctx, e.tenant, "sr", "sr"))
	e.check()
	e.wantEntry("both", "product", both,
		published(values{"shared": friends}, languages{"en": {"title": "Bread", "local": friends[:1]}}))
	// The published form had only sr, so the entry is not published any more.
	e.wantEntry("only sr", "product", onlySr,
		draft(values{"shared": friends}, languages{"en": {"title": "Salt"}}))
	e.wantEntry("draft in sr", "product", draftSr, draft(values{}, nil))
	e.wantEntry("no translation", "page", page, published(values{"body": "b"}, nil))
	_, err = e.engine.PlanLocaleDeletion(ctx, e.tenant, "sr")
	if err == nil {
		t.Error("the deleted language is there")
	}

	// At most 50 languages.
	for i := range 48 {
		_, err := e.engine.AddLocale(ctx, e.tenant, "x"+string(rune('a'+i/26))+string(rune('a'+i%26)), "x")
		must(t, err)
	}
	_, err = e.engine.AddLocale(ctx, e.tenant, "fr", "French")
	wantReason(t, "language 51", err, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
}
