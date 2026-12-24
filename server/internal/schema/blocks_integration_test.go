//go:build integration

// Block types and blocks fields.
package schema_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

const (
	typeInUse      = cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE
	changeNotAble  = cmsyv1.ErrorReason_ERROR_REASON_CHANGE_NOT_POSSIBLE
	nameIsTaken    = cmsyv1.ErrorReason_ERROR_REASON_NAME_TAKEN
	overTheLimit   = cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED
	noReason       = cmsyv1.ErrorReason_ERROR_REASON_UNSPECIFIED
	levelViolation = "blocks can have only one level of blocks inside them"
)

// block is the JSON of one block with the values of fields by name.
func (e *env) block(typeName string, data map[string]any) map[string]any {
	e.t.Helper()
	t := e.typ(typeName)
	out := map[string]any{}
	for name, value := range data {
		out[t.Fields[index(&t, name)].ID.String()] = value
	}
	return map[string]any{"id": uuid.NewV7().String(), "type": t.ID.String(), "data": out}
}

func list(blocks ...any) string { return jsonText(blocks) }

// refused checks the reason of the plan of a change, and that the text of the
// error has the subject.
func (e *env) refused(what string, change schema.Change, reason cmsyv1.ErrorReason, subject string) {
	e.t.Helper()
	_, err := e.engine.Plan(context.Background(), e.tenant, change)
	switch {
	case err == nil:
		e.t.Errorf("%s: accepted", what)
	case detail(err).GetReason() != reason:
		e.t.Errorf("%s: %v (%v), want %v", what, err, detail(err).GetReason(), reason)
	case subject != "" && detail(err).GetSubject() != subject:
		e.t.Errorf("%s: subject %q, want %q", what, detail(err).GetSubject(), subject)
	}
}

func (e *env) links() string {
	e.t.Helper()
	return strings.Join(e.strings("SELECT count(*)::text FROM links"), "")
}

func TestBlockTypeRules(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	page := e.create("page", field("title", schema.Text))
	before := e.strings("SELECT relname::text FROM pg_class WHERE relnamespace = current_schema()::regnamespace ORDER BY 1")
	card := blockType("card", field("title", schema.Text), field("size", schema.Select, options("a", "b")),
		field("count", schema.Integer), field("note", schema.Text))
	card.TitleName = "title"
	stored := e.apply(schema.Change{Type: card})
	if stored.TitleField != stored.Fields[0].ID || stored.Kind != schema.Block {
		t.Errorf("the block type: %+v", stored)
	}
	after := e.strings("SELECT relname::text FROM pg_class WHERE relnamespace = current_schema()::regnamespace ORDER BY 1")
	if strings.Join(before, ",") != strings.Join(after, ",") {
		t.Errorf("a block type made tables: %v", after)
	}

	with := func(change func(t *schema.ContentType)) schema.Change {
		t := blockType("other", field("a", schema.Text))
		change(&t)
		return schema.Change{Type: t}
	}
	for what, change := range map[string]schema.Change{
		"public":     with(func(t *schema.ContentType) { t.Public = true }),
		"preview":    with(func(t *schema.ContentType) { t.PreviewURL = "https://example.com" }),
		"translated": with(func(t *schema.ContentType) { t.Fields[0].Translated = true }),
		"unique":     with(func(t *schema.ContentType) { t.Fields[0].Settings.Unique = true }),
		"slug":       with(func(t *schema.ContentType) { t.Fields = append(t.Fields, field("s", schema.Slug)) }),
		"no block types": with(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("b", schema.Blocks))
		}),
		"unknown block type": with(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("b", schema.Blocks, accepts(uuid.NewV7())))
		}),
		"a collection as a block type": with(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("b", schema.Blocks, accepts(page.ID)))
		}),
		"a block type two times": with(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("b", schema.Blocks, accepts(stored.ID, stored.ID)))
		}),
		"a relation to a block type": with(func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("r", schema.Relation, target(stored)))
		}),
		"a relation of a collection to a block type": e.edit("page", func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("r", schema.Relation, target(stored)))
		}),
	} {
		e.refused(what, change, noReason, "")
	}
	e.refused("the name of a collection", with(func(t *schema.ContentType) { t.Name = "page" }), nameIsTaken, "page")
	e.refused("the name of a block type", schema.Change{Type: newType("card")}, nameIsTaken, "card")

	// The stored values stay, so a kind changes only if the JSON has the same
	// form.
	edit := func(change func(t *schema.ContentType)) schema.Change { return e.edit("card", change) }
	e.refused("one value to many", edit(func(t *schema.ContentType) { at(t, "size").Settings.Multiple = true }),
		changeNotAble, "size")
	e.refused("text to integer", edit(func(t *schema.ContentType) { at(t, "note").Kind = schema.Integer }),
		changeNotAble, "note")
	e.apply(edit(func(t *schema.ContentType) {
		at(t, "count").Kind, at(t, "note").Kind = schema.Decimal, schema.LongText
		at(t, "note").Required = true
	}))

	// Block types have their own limit, and max_fields holds for them.
	_, err := e.d.SetTenantLimits(ctx, e.tenant.ID, db.Limits{ContentTypes: 1, Fields: 4, BlockTypes: 2})
	must(t, err)
	e.apply(schema.Change{Type: blockType("second")})
	e.refused("a third block type", schema.Change{Type: blockType("third")}, overTheLimit, "third")
	e.refused("a second content type", schema.Change{Type: newType("post")}, overTheLimit, "post")
	e.refused("a fifth field", edit(func(t *schema.ContentType) { t.Fields = append(t.Fields, field("z", schema.Text)) }),
		overTheLimit, "card")
}

func TestBlockLevels(t *testing.T) {
	e := newEnv(t)
	card := e.apply(schema.Change{Type: blockType("card", field("title", schema.Text))})
	hero := e.apply(schema.Change{Type: blockType("hero", field("cards", schema.Blocks, accepts(card.ID)))})
	other := e.apply(schema.Change{Type: blockType("other", field("title", schema.Text))})
	e.create("page", field("body", schema.Blocks, accepts(hero.ID, card.ID)))

	addBlocks := func(name string, ids ...uuid.UUID) schema.Change {
		return e.edit(name, func(t *schema.ContentType) {
			t.Fields = append(t.Fields, field("inner", schema.Blocks, accepts(ids...)))
		})
	}
	// A block type that a blocks field of a block type accepts gets no blocks.
	e.refused("blocks in a card", addBlocks("card", other.ID), changeNotAble, "inner")
	e.refused("a loop", addBlocks("card", card.ID), changeNotAble, "inner")
	e.refused("a loop of two", addBlocks("card", hero.ID), changeNotAble, "inner")
	e.refused("itself", addBlocks("other", other.ID), changeNotAble, "inner")
	e.refused("a type with blocks inside", addBlocks("other", hero.ID), changeNotAble, "inner")
	e.refused("a new type around", schema.Change{Type: blockType("wrap",
		field("inner", schema.Blocks, accepts(hero.ID)))}, changeNotAble, "inner")
	e.refused("more accepted types", e.edit("hero", func(t *schema.ContentType) {
		at(t, "cards").Settings.BlockTypes = []uuid.UUID{card.ID, hero.ID}
	}), changeNotAble, "cards")
	if _, err := e.engine.Plan(context.Background(), e.tenant, addBlocks("card", other.ID)); err == nil ||
		!strings.Contains(err.Error(), levelViolation) {
		t.Errorf("the text of the error: %v", err)
	}

	// Hidden fields and types count, because they can be shown again.
	e.apply(e.edit("hero", func(t *schema.ContentType) { at(t, "cards").Hidden = true }))
	e.refused("under a hidden field", addBlocks("card", other.ID), changeNotAble, "inner")
	e.apply(e.remove("hero", "cards"))
	e.apply(addBlocks("card", other.ID))
}

func TestDeleteBlockTypeAndCounts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "sr")
	leaf := e.apply(schema.Change{Type: blockType("leaf",
		field("title", schema.Text), field("size", schema.Select, options("a", "b", "c")), field("n", schema.Integer))})
	hero := e.apply(schema.Change{Type: blockType("hero", field("cards", schema.Blocks, accepts(leaf.ID)))})
	e.create("page", field("title", schema.Text),
		field("body", schema.Blocks, accepts(hero.ID, leaf.ID), translated),
		field("aside", schema.Blocks, accepts(hero.ID), hidden))

	nested := func(data map[string]any) any {
		inner := e.block("leaf", data)
		outer := e.block("hero", map[string]any{"cards": []any{inner}})
		return outer
	}
	top := e.block("leaf", map[string]any{"size": "b"})
	// A leaf inside a hero, in the draft of a language.
	e.insert("page", draft(values{}, languages{"sr": {"body": list(nested(map[string]any{"title": "x", "size": "a"}))}}))
	// A leaf on the top level, only in the published version.
	only := e.insert("page", entry{
		Draft:     &state{Languages: languages{"en": {}}},
		Published: &state{Languages: languages{"en": {"body": list(top)}}},
	})
	// A leaf in a hidden field, and in both versions: one entry.
	hiddenBlocks := list(nested(map[string]any{"n": "1"}))
	e.insert("page", published(values{"aside": hiddenBlocks}, languages{"en": {}}))
	// No blocks, and only a hero without cards.
	empty := e.block("hero", map[string]any{})
	e.insert("page", draft(values{}, languages{"en": {"body": list(empty)}}))
	e.insert("page", draft(values{}, nil))
	e.check()

	planned := func(change schema.Change, kind stepKind, want int64) {
		t.Helper()
		if got := affectedOf(t, e.plan(change), kind); got != want {
			t.Errorf("%v: affected = %d, want %d", kind, got, want)
		}
	}
	hide := func(name, fieldName string) schema.Change {
		return e.edit(name, func(t *schema.ContentType) { at(t, fieldName).Hidden = true })
	}
	planned(e.edit("leaf", func(t *schema.ContentType) { t.Hidden = true }), hideType, 3)
	planned(e.edit("hero", func(t *schema.ContentType) { t.Hidden = true }), hideType, 3)
	planned(hide("leaf", "title"), hideField, 1)
	planned(hide("leaf", "size"), hideField, 2)
	planned(hide("hero", "cards"), hideField, 2)
	planned(e.edit("leaf", func(t *schema.ContentType) { at(t, "n").Kind = schema.Decimal }), changeKind, 1)
	planned(e.edit("leaf", func(t *schema.ContentType) {
		at(t, "size").Settings.Options = at(t, "size").Settings.Options[1:]
	}), removeOptions, 1)

	uses := func(id uuid.UUID, wantEntries int64, wantFields int) {
		t.Helper()
		entries, fields, err := e.engine.PlanTypeDeletion(ctx, e.tenant, id)
		must(t, err)
		if entries != wantEntries || len(fields) != wantFields {
			t.Errorf("uses = %d entries, %+v, want %d entries and %d fields", entries, fields, wantEntries, wantFields)
		}
	}
	uses(leaf.ID, 3, 2)
	uses(hero.ID, 3, 2)

	remove := func(name string, id uuid.UUID) error { return e.engine.DeleteType(ctx, e.tenant, id, name) }
	wantReason(t, "delete a visible block type", remove("leaf", leaf.ID), cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN)
	e.apply(e.edit("leaf", func(t *schema.ContentType) { t.Hidden = true }))
	wantReason(t, "delete an accepted block type", remove("leaf", leaf.ID), typeInUse)

	// No field accepts the type any more, but the entries have its blocks.
	other := e.apply(schema.Change{Type: blockType("other")})
	e.apply(e.edit("hero", func(t *schema.ContentType) { at(t, "cards").Settings.BlockTypes = []uuid.UUID{other.ID} }))
	e.apply(e.edit("page", func(t *schema.ContentType) { at(t, "body").Settings.BlockTypes = []uuid.UUID{hero.ID} }))
	uses(leaf.ID, 3, 0)
	wantReason(t, "delete a block type with blocks", remove("leaf", leaf.ID), typeInUse)

	// Without the entry that only publishes a leaf, two entries remain.
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM documents WHERE id = $1", only)
		return err
	})
	uses(leaf.ID, 2, 0)
	// The values of a deleted blocks field are dead, also inside a block.
	e.apply(hide("hero", "cards"))
	wantReason(t, "delete with blocks in a hidden field", remove("leaf", leaf.ID), typeInUse)
	e.apply(e.remove("hero", "cards"))
	uses(leaf.ID, 0, 0)
	must(t, remove("leaf", leaf.ID))
	e.check()
}

func TestDeleteNestedBlocksFieldRemovesLinks(t *testing.T) {
	e := newEnv(t, "sr")
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO assets (id, kind) VALUES ('01890000-0000-7000-8000-000000000001', 'image')")
		return err
	})
	const asset = "01890000-0000-7000-8000-000000000001"
	card := e.apply(schema.Change{Type: blockType("card", field("pic", schema.Media))})
	hero := e.apply(schema.Change{Type: blockType("hero",
		field("pic", schema.Media), field("cards", schema.Blocks, accepts(card.ID)))})
	e.create("page", field("body", schema.Blocks, accepts(hero.ID)),
		field("local", schema.Blocks, accepts(hero.ID), translated))
	nested := func() string {
		inner := e.block("card", map[string]any{"pic": asset})
		outer := e.block("hero", map[string]any{"pic": asset, "cards": []any{inner}})
		return list(outer)
	}
	e.insert("page", published(values{"body": nested()}, languages{"en": {"local": nested()}, "sr": {"local": nested()}}))
	e.check()
	// Two states, three lists with two pictures.
	if got := e.links(); got != "12" {
		t.Fatalf("links = %s", got)
	}
	e.apply(e.edit("hero", func(t *schema.ContentType) { at(t, "cards").Hidden = true }))
	if got := e.links(); got != "12" {
		t.Errorf("links of a hidden field = %s", got)
	}
	e.apply(e.remove("hero", "cards"))
	if got := e.links(); got != "6" {
		t.Errorf("links after the deletion = %s", got)
	}
	e.apply(e.edit("page", func(t *schema.ContentType) { at(t, "body").Hidden = true }))
	e.apply(e.remove("page", "body"))
	if got := e.links(); got != "4" {
		t.Errorf("links without the field of the entry = %s", got)
	}
	wantReason(t, "delete a card that no field accepts", e.engine.DeleteType(context.Background(), e.tenant,
		card.ID, "card"), cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN)
}

// The deletion reads each value one time, also with statistics from a time
// without links of blocks. With a join, such statistics made Postgres read all
// values again for each link, for more than the time limit.
func TestDeleteNestedBlocksFieldIsFast(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO assets (id, kind) VALUES ('01890000-0000-7000-8000-000000000001', 'image')")
		return err
	})
	card := e.apply(schema.Change{Type: blockType("card", field("pic", schema.Media))})
	hero := e.apply(schema.Change{Type: blockType("hero", field("cards", schema.Blocks, accepts(card.ID)))})
	e.create("page", field("body", schema.Blocks, accepts(hero.ID)))
	cards := make([]any, 40)
	for i := range cards {
		cards[i] = e.block("card", map[string]any{"pic": "01890000-0000-7000-8000-000000000001"})
	}
	id := e.insert("page", published(values{"body": list(e.block("hero", map[string]any{"cards": cards}))}, nil))
	conn := e.connect()
	defer func() { must(t, conn.Close(ctx)) }()
	for _, statement := range []string{
		"ALTER TABLE links SET (autovacuum_enabled = false)",
		"CREATE TEMP TABLE k AS SELECT * FROM links",
		"DELETE FROM links",
		"ANALYZE links",
		"CREATE TEMP TABLE ids AS SELECT gen_random_uuid() AS id FROM generate_series(1, 1500)",
		"INSERT INTO documents (id, type_id, status, published_at, first_published_at) " +
			"SELECT ids.id, d.type_id, d.status, d.published_at, d.first_published_at FROM ids, documents d " +
			"WHERE d.id = '" + id.String() + "'",
		"INSERT INTO c_page (doc_id, state, body) SELECT ids.id, c.state, c.body FROM ids, c_page c " +
			"WHERE c.doc_id = '" + id.String() + "'",
		"INSERT INTO links SELECT (jsonb_populate_record(k, jsonb_build_object('source_id', s.id))).* FROM k, " +
			"(SELECT id FROM ids UNION ALL SELECT '" + id.String() + "') s",
	} {
		_, err := conn.Exec(ctx, statement)
		must(t, err)
	}
	e.apply(e.edit("hero", func(t *schema.ContentType) { at(t, "cards").Hidden = true }))
	change := e.remove("hero", "cards")
	plan := e.plan(change)
	// About 2 s. With a join it needed more than 15 s.
	schema.SetTimeouts(&e.engine, 10*time.Second, 10*time.Second)
	start := time.Now()
	_, err := e.engine.Apply(ctx, e.tenant, change, plan.Hash, confirmed(plan), true)
	must(t, err)
	t.Log("deleted in", time.Since(start))
	if got := e.links(); got != "0" {
		t.Errorf("links = %s", got)
	}
}
