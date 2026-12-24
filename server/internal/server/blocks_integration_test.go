//go:build integration

// Blocks in entries: saving, publishing, references and separation.
package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"

	"google.golang.org/protobuf/types/known/structpb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

// pages makes the block types "card" and "hero" with cards inside, and the
// type "page".
func pages(c *cms) {
	c.makeType("author", textField("title"))
	card := c.makeBlockType("card", textField("title", required), mediaField("pic", false),
		richField("body"), relationField("by", c.types["author"].GetId(), false),
		newField("count", &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{}}}, nil))
	hero := c.makeBlockType("hero", textField("headline"), blocksField("cards", []*cmsyv1.ContentType{card}),
		mediaField("gallery", true))
	c.makeType("page", textField("title"), richField("text"),
		blocksField("body", []*cmsyv1.ContentType{hero, card}),
		blocksField("local", []*cmsyv1.ContentType{hero}, translated))
}

func (c *cms) png(size int) string {
	c.t.Helper()
	return c.writer.upload(c.t, "a.png", testfiles.PNG(c.t, testfiles.Noise(size, size))).GetId()
}

func (c *cms) wantInUse(step string, assets ...string) {
	c.t.Helper()
	for _, id := range assets {
		wantReason(c.t, step, deleteAsset(c.editor, id), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	}
}

// A page with blocks inside a block is saved, published and read again.
func TestBlocksSaveAndPublish(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	pages(c)
	pic, inRich, inGallery, inText, inLocal := c.png(10), c.png(11), c.png(12), c.png(13), c.png(14)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil).GetId()

	nested := c.block("card", obj{"title": "one", "pic": pic, "by": ana, "count": "007"})
	other := c.block("card", obj{"title": "two", "body": picture(inRich)})
	hero := c.block("hero", obj{"headline": "h", "cards": []any{nested, other}, "gallery": []any{inGallery}})
	top := c.block("card", obj{"title": "top"})
	local := c.block("hero", obj{"cards": []any{c.block("card", obj{"title": "sr", "pic": inLocal})}})
	page := c.mustCreate("page", obj{"title": "A", "body": []any{hero, top}, "text": picture(inText)},
		map[string]obj{"en": {}, "sr": {"local": []any{local}}})
	c.consistent("create")

	nested["data"].(obj)[c.fieldID("card", "count")] = "7"
	want := []any{hero, top}
	equal(t, "draft", c.value(page, page.GetDraft(), "", "body"), any(want))
	equal(t, "local", c.value(page, page.GetDraft(), "sr", "local"), any([]any{local}))
	equal(t, "related assets", relatedIDs(page), sorted(pic, inRich, inGallery, inText, inLocal))
	equal(t, "related", len(page.GetRelated()), 1)
	equal(t, "related entry", page.GetRelated()[0].GetId(), ana)

	checked, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: page.GetId()})
	must(t, err)
	equal(t, "problems", c.blockProblems(checked.GetErrors()), []string(nil))
	equal(t, "unpublished targets", len(checked.GetUnpublishedTargets()), 1)
	page = c.mustPublish(page, "en", "sr")
	c.consistent("publish")
	page = c.get(page.GetId())
	equal(t, "status", page.GetStatus(), statusPublished)
	equal(t, "published", c.values(page, page.GetPublished()), c.values(page, page.GetDraft()))
	equal(t, "published body", c.value(page, page.GetPublished(), "", "body"), any(want))

	// The same value in another form changes nothing.
	again := c.value(page, page.GetDraft(), "", "body")
	list(list(again)[0].(map[string]any)["data"].(map[string]any)[c.fieldID("hero", "cards")])[0].(map[string]any)["data"].(map[string]any)[c.fieldID("card", "count")] = "0007"
	saved := c.mustSave(c.writer, page, obj{"body": again}, map[string]obj{"sr": {"local": []any{local}}})
	equal(t, "revision", saved.GetRevision(), page.GetRevision())
	equal(t, "status", saved.GetStatus(), statusPublished)

	// A change inside a nested block, and back.
	nested["data"].(obj)[c.fieldID("card", "title")] = "changed"
	page = c.mustSave(c.writer, page, obj{"body": want}, nil)
	equal(t, "status", page.GetStatus(), statusChanged)
	nested["data"].(obj)[c.fieldID("card", "title")] = "one"
	page = c.mustSave(c.writer, page, obj{"body": want}, nil)
	equal(t, "status back", page.GetStatus(), statusPublished)
	// The order of blocks is a change.
	page = c.mustSave(c.writer, page, obj{"body": []any{top, hero}}, nil)
	equal(t, "status of the order", page.GetStatus(), statusChanged)
	page = c.mustSave(c.writer, page, obj{"body": want}, nil)
	equal(t, "status back", page.GetStatus(), statusPublished)

	// The uses have the label of the blocks field of the entry.
	uses, err := c.writer.assets.ListAssetUses(ctx, &cmsyv1.ListAssetUsesRequest{Id: inRich})
	must(t, err)
	equal(t, "uses", uses.GetTotal(), int64(1))
	equal(t, "label", uses.GetUses()[0].GetFieldLabel(), "The body")
	entryUses, err := c.writer.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: ana})
	must(t, err)
	equal(t, "entry uses", entryUses.GetTotal(), int64(1))
	equal(t, "entry label", entryUses.GetUses()[0].GetFieldLabel(), "The body")
	author := c.get(ana)
	wantReason(t, "delete the author", c.remove(c.editor, author), cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
	c.wantInUse("used in both versions", pic, inRich, inGallery, inText, inLocal)

	// Pictures that only the published version has.
	page = c.mustSave(c.writer, page, obj{"body": []any{}, "text": nil}, map[string]obj{"sr": {"local": nil}})
	c.consistent("empty draft")
	equal(t, "empty", c.value(page, page.GetDraft(), "", "body"), nil)
	c.wantInUse("only published", pic, inRich, inGallery, inText, inLocal)
	c.mustPublish(page, "en", "sr")
	c.consistent("publish the empty draft")
	for _, id := range []string{pic, inRich, inGallery, inText, inLocal} {
		must(t, deleteAsset(c.editor, id))
	}
	must(t, c.remove(c.editor, c.get(ana)))
	c.consistent("end")
}

// A picture that only a hidden part has cannot be deleted. Hidden parts stay
// in the draft, and do not go to the website.
func TestBlocksHiddenParts(t *testing.T) {
	c := newCMS(t)
	pages(c)
	pic, inRich := c.png(10), c.png(11)
	nested := c.block("card", obj{"title": "one", "pic": pic, "body": picture(inRich)})
	hero := c.block("hero", obj{"headline": "h", "cards": []any{nested}})
	top := c.block("card", obj{"title": "top"})
	page := c.mustCreate("page", obj{"body": []any{hero, top}}, map[string]obj{"en": {}})

	c.setFieldHidden("card", "pic", true)
	c.setFieldHidden("card", "body", true)
	got := c.get(page.GetId())
	inner := list(c.cards(list(c.value(got, got.GetDraft(), "", "body"))[0], "hero"))[0]
	equal(t, "answer without hidden values", len(inner.(map[string]any)["data"].(map[string]any)), 1)
	equal(t, "related", relatedIDs(got), []string{})
	// The client sends the answer back with a change. The card moves to the top
	// level, and keeps its hidden values.
	moved := inner.(map[string]any)
	moved["data"].(map[string]any)[c.fieldID("card", "title")] = "moved"
	got = c.mustSave(c.writer, got, obj{"body": []any{moved, top}}, nil)
	c.consistent("move with hidden values")
	c.wantInUse("only in a hidden field", pic, inRich)

	got = c.mustPublish(got, "en")
	c.consistent("publish with hidden fields")
	equal(t, "status", got.GetStatus(), statusPublished)
	// Shown again without a publication, the values are not on the website.
	c.setFieldHidden("card", "pic", false)
	c.setFieldHidden("card", "body", false)
	got = c.get(page.GetId())
	published := list(c.value(got, got.GetPublished(), "", "body"))[0].(map[string]any)["data"].(map[string]any)
	equal(t, "published", published, map[string]any{c.fieldID("card", "title"): "moved"})
	draft := list(c.value(got, got.GetDraft(), "", "body"))[0].(map[string]any)["data"].(map[string]any)
	equal(t, "draft", draft[c.fieldID("card", "pic")], any(pic))

	// A hidden block type: its blocks have no data in answers, stay in the draft
	// and are not published.
	c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = true })
	got = c.get(page.GetId())
	blocks := list(c.value(got, got.GetDraft(), "", "body"))
	equal(t, "data of a hidden type", blocks[0].(map[string]any)["data"], any(map[string]any{}))
	got = c.mustSave(c.writer, got, obj{"body": []any{blocks[1], blocks[0], c.block("hero", nil)}}, nil)
	_, err := c.save(c.writer, got, obj{"body": []any{c.block("card", nil)}}, nil)
	c.wantProblems("a new block of a hidden type", err, fmt.Sprintf("body BLOCK_TYPE in %s of body",
		detail(err).GetFieldErrors()[0].GetBlockId()))
	c.wantInUse("only in a block of a hidden type", pic, inRich)
	got = c.mustPublish(got, "en")
	c.consistent("publish with a hidden type")
	equal(t, "status", got.GetStatus(), statusPublished)
	equal(t, "published blocks", len(list(c.value(got, got.GetPublished(), "", "body"))), 1)
	c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = false })
	got = c.get(page.GetId())
	equal(t, "published after the type is back", len(list(c.value(got, got.GetPublished(), "", "body"))), 1)
	draftBlocks := list(c.value(got, got.GetDraft(), "", "body"))
	equal(t, "draft blocks", len(draftBlocks), 3)
	equal(t, "kept data", draftBlocks[1].(map[string]any)["data"].(map[string]any)[c.fieldID("card", "pic")], any(pic))

	// A required blocks field is empty without the blocks of a hidden type.
	c.alter("page", func(t *cmsyv1.ContentType) {
		for _, f := range t.Fields {
			f.Required = f.GetName() == "body"
		}
	})
	c.mustSave(c.writer, got, obj{"body": []any{draftBlocks[1]}}, nil)
	c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = true })
	_, err = c.publish(c.editor, c.get(page.GetId()), "en")
	c.wantProblems("required with hidden blocks", err, "body REQUIRED")
	c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = false })

	// The deletion of a field frees its files, also before the next save.
	c.deleteField("card", "body")
	c.consistent("delete a field of a block type")
	must(t, deleteAsset(c.editor, inRich))
	c.wantInUse("the other field", pic)
	got = c.mustSave(c.writer, c.get(page.GetId()), obj{"title": "after"}, nil)
	got = c.mustPublish(got, "en")
	c.deleteField("card", "pic")
	must(t, deleteAsset(c.editor, pic))
	c.consistent("end")
	// The stored JSON still has the values of the deleted fields.
	got = c.get(got.GetId())
	equal(t, "answer", list(c.value(got, got.GetDraft(), "", "body"))[0].(map[string]any)["data"], any(map[string]any{
		c.fieldID("card", "title"): "moved",
	}))
	equal(t, "status", got.GetStatus(), statusPublished)
}

func TestBlockErrors(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	pages(c)
	pic := c.png(10)
	text := c.writer.upload(t, "a.txt", []byte("a")).GetId()
	other := c.makeBlockType("other", textField("title"))
	const nothing = "01920000-0000-7000-8000-000000000000"
	body := func(blocks ...any) obj { return obj{"body": blocks} }
	fail := func(step string, shared obj, want ...string) {
		t.Helper()
		_, err := c.create(c.writer, "page", shared, map[string]obj{"en": {}})
		c.wantProblems(step, err, want...)
	}
	in := func(problem string, block obj) string { return problem + " in " + block["id"].(string) + " of body" }

	card := c.block("card", obj{"pic": nothing})
	hero := c.block("hero", obj{"cards": []any{card}})
	fail("unknown asset", body(hero), in("pic TARGET", card))
	card = c.block("card", obj{"by": nothing})
	fail("unknown entry", body(card), in("by TARGET", card))
	card = c.block("card", obj{"body": picture(nothing)})
	fail("unknown picture", body(card), in("body TARGET", card))
	fail("unknown picture in a rich text", obj{"text": picture(nothing)}, "text TARGET")
	card = c.block("card", obj{"count": "x"})
	hero = c.block("hero", obj{"cards": []any{card}})
	fail("wrong value", body(hero), in("count INVALID", card))
	unknown := obj{"id": uuid.NewV7().String(), "type": nothing, "data": obj{}}
	fail("unknown block type", body(unknown), in("body BLOCK_TYPE", unknown))
	wrong := c.block("other", nil)
	fail("a type that the field does not accept", body(wrong), in("body BLOCK_TYPE", wrong))
	inner := c.block("hero", nil)
	hero = c.block("hero", obj{"cards": []any{inner}})
	fail("a hero in a hero", body(hero), in("cards BLOCK_TYPE", inner))
	twice := c.block("card", nil)
	fail("one ID two times", body(twice, c.block("hero", obj{"cards": []any{twice}})), "body INVALID")
	fail("not a list", obj{"body": "x"}, "body INVALID")
	fail("not a block", body("x"), "body INVALID")
	extra := c.block("card", nil)
	extra["more"] = 1
	fail("an unknown key of a block", body(extra), "body INVALID")
	many := make([]any, 501)
	for i := range many {
		many[i] = c.block("card", nil)
	}
	fail("too many blocks", obj{"body": many}, "body TOO_LONG 500")
	large := make([]any, 11)
	for i := range large {
		large[i] = c.block("card", obj{"body": obj{"type": "doc", "content": []any{obj{
			"type": "paragraph", "content": []any{obj{"type": "text", "text": strings.Repeat("x", 100_000)}},
		}}}})
	}
	fail("too large", obj{"body": large}, "body TOO_LONG 1000000")

	// A value of a field that the block type does not have.
	old := c.block("card", nil)
	old["data"].(obj)[nothing] = "x"
	_, err := c.create(c.writer, "page", body(old), map[string]obj{"en": {}})
	wantReason(t, "a field that does not exist", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)

	// A draft accepts values that break the rules. The publication does not.
	empty := c.block("card", nil)
	wrongKind := c.block("card", obj{"title": "t", "pic": text, "body": picture(pic, text)})
	hero = c.block("hero", obj{"cards": []any{empty, wrongKind}, "gallery": []any{text, pic}})
	page := c.mustCreate("page", obj{"body": []any{hero}, "text": picture(text)}, map[string]obj{"en": {}})
	c.consistent("draft with problems")
	want := []string{
		"text ASSET_KIND", in("title REQUIRED", empty), in("body ASSET_KIND", wrongKind),
	}
	_, err = c.publish(c.editor, page, "en")
	got := c.blockProblems(detail(err).GetFieldErrors())
	slices.Sort(got)
	slices.Sort(want)
	// A media field without a list of kinds takes each kind of file.
	equal(t, "publish", got, want)
	checked, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: page.GetId()})
	must(t, err)
	got = c.blockProblems(checked.GetErrors())
	slices.Sort(got)
	equal(t, "check", got, want)

	// A block of a type that the field does not accept any more stays in the
	// draft, and stops the publication.
	top := c.block("card", obj{"title": "t"})
	page = c.mustSave(c.writer, page, obj{"body": []any{top}, "text": nil}, nil)
	c.alter("page", func(t *cmsyv1.ContentType) {
		for _, f := range t.Fields {
			if f.GetName() == "body" {
				f.GetBlocks().BlockTypeIds = []string{other.GetId()}
			}
		}
	})
	page = c.mustSave(c.writer, page, obj{"body": []any{top, c.block("other", nil)}}, nil)
	_, err = c.publish(c.editor, page, "en")
	c.wantProblems("removed type", err, in("body BLOCK_TYPE", top))
	_, err = c.save(c.writer, page, body(top, c.block("card", nil)), nil)
	equal(t, "a new block of a removed type", len(detail(err).GetFieldErrors()), 1)
	c.consistent("end")
}

// A client with old types, or with an old answer, does not know a value that
// is shown again. Its save must not remove it.
func TestBlocksKeepValuesOfOldClients(t *testing.T) {
	c := newCMS(t)
	pages(c)
	pic := c.png(10)
	nested := c.block("card", obj{"title": "nested", "count": "2"})
	hero := c.block("hero", obj{"headline": "h", "cards": []any{nested}})
	top := c.block("card", obj{"title": "top", "pic": pic})
	page := c.mustCreate("page", obj{"body": []any{top, hero}}, map[string]obj{"en": {}})
	body := func(e *cmsyv1.Entry) []any { return list(c.value(e, e.GetDraft(), "", "body")) }
	refused := func(step string, old *cmsyv1.Entry, blocks []any) {
		t.Helper()
		before := c.get(old.GetId())
		_, err := c.save(c.writer, old, obj{"body": blocks}, nil)
		wantReason(t, step, err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
		after := c.get(old.GetId())
		if after.GetRevision() != before.GetRevision() {
			t.Errorf("%s: something was saved", step)
		}
	}
	// old gives the answer while the part is hidden. The part is shown again
	// before the client saves.
	old := func(hide func(hidden bool)) *cmsyv1.Entry {
		hide(true)
		e := c.get(page.GetId())
		hide(false)
		return e
	}

	field := old(func(hidden bool) { c.setFieldHidden("card", "count", hidden) })
	refused("a field", field, body(field))
	list2 := old(func(hidden bool) { c.setFieldHidden("hero", "cards", hidden) })
	refused("a blocks field inside a block", list2, body(list2))
	title := old(func(hidden bool) { c.setFieldHidden("card", "pic", hidden) })
	refused("a media field", title, body(title))
	typ := old(func(hidden bool) {
		c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = hidden })
	})
	refused("a block type", typ, body(typ))
	// A block that moves in the list keeps the rule.
	moved := list(c.cards(body(field)[1], "hero"))[0]
	refused("a moved block", field, []any{moved, body(field)[0]})

	// null removes a value. A field without a stored value needs no key, and a
	// new block needs none.
	current := c.get(page.GetId())
	blocks := body(current)
	data := blocks[0].(map[string]any)["data"].(map[string]any)
	data[c.fieldID("card", "pic")] = nil
	blocks = append(blocks, c.block("card", nil), c.block("hero", nil))
	saved := c.mustSave(c.writer, current, obj{"body": blocks}, nil)
	equal(t, "removed", body(saved)[0].(map[string]any)["data"], any(map[string]any{c.fieldID("card", "title"): "top"}))
	cards := list(c.cards(body(saved)[1], "hero"))
	cards[0].(map[string]any)["data"].(map[string]any)[c.fieldID("card", "count")] = nil
	blocks = body(saved)
	blocks[1].(map[string]any)["data"].(map[string]any)[c.fieldID("hero", "cards")] = nil
	saved = c.mustSave(c.writer, saved, obj{"body": blocks}, nil)
	equal(t, "removed list", c.cards(body(saved)[1], "hero"), nil)
	c.consistent("end")
}

// More than 500 blocks is one problem of the field of the entry. A client
// could not leave out a block of an inner list and go on.
func TestBlocksTooManyNamesTheField(t *testing.T) {
	c := newCMS(t)
	pages(c)
	hero := func(n int) obj {
		cards := make([]any, n)
		for i := range cards {
			cards[i] = c.block("card", nil)
		}
		return c.block("hero", obj{"cards": cards})
	}
	_, err := c.create(c.writer, "page", obj{"body": []any{hero(250), hero(249)}}, map[string]obj{"en": {}})
	c.wantProblems("one more than the limit", err, "body TOO_LONG 500")
}

// A block type with blocks cannot be deleted.
func TestDeleteBlockTypeWithEntries(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	pages(c)
	page := c.mustCreate("page", obj{"body": []any{
		c.block("hero", obj{"cards": []any{c.block("card", obj{"title": "a"})}}),
	}}, map[string]obj{"en": {}})
	card := c.types["card"].GetId()
	res, err := c.admin.schema.PlanTypeDeletion(ctx, &cmsyv1.PlanTypeDeletionRequest{TypeId: card})
	must(t, err)
	equal(t, "entries", res.GetEntryCount(), int64(1))
	equal(t, "uses", len(res.GetUsedBy()), 2)
	wantReason(t, "used by a field", c.deleteType("card"), cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE)
	must(t, c.remove(c.editor, c.get(page.GetId())))
	c.deleteField("hero", "cards")
	c.alter("page", func(t *cmsyv1.ContentType) {
		for _, f := range t.Fields {
			if f.GetName() == "body" {
				f.GetBlocks().BlockTypeIds = []string{c.types["hero"].GetId()}
			}
		}
	})
	must(t, c.deleteType("card"))
	c.consistent("end")
}

// Saves of blocks against the deletion of their picture: only one of them
// works.
func TestBlocksAgainstAssetDeletion(t *testing.T) {
	c := newCMS(t)
	pages(c)
	page := c.mustCreate("page", nil, map[string]obj{"en": {}})
	var deleted, used int
	for i := range 24 {
		id := c.writer.upload(t, "a.txt", []byte("a")).GetId()
		card := c.block("card", obj{"pic": id})
		if i%2 == 1 {
			card = c.block("card", obj{"body": picture(id)})
		}
		changes := c.version("page", obj{"body": []any{c.block("hero", obj{"cards": []any{card}})}}, nil)
		var saveErr, deleteErr error
		var saved *cmsyv1.Entry
		var wg sync.WaitGroup
		wg.Go(func() {
			res, err := c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
				Id: page.GetId(), Revision: page.GetRevision(), Changes: changes,
			})
			saved, saveErr = res.GetEntry(), err
		})
		wg.Go(func() {
			// Later in each round, so that the save wins sometimes.
			time.Sleep(time.Duration(i) * time.Millisecond)
			deleteErr = deleteAsset(c.editor, id)
		})
		wg.Wait()
		switch {
		case saveErr == nil && reason(deleteErr) == cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE:
			used++
			page = saved
		case deleteErr == nil && reason(saveErr) == cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID:
			deleted++
		default:
			t.Fatalf("save: %v, delete: %v", saveErr, deleteErr)
		}
	}
	t.Logf("the deletion won %d times, the use %d times", deleted, used)
	c.consistent("end")
}

// Changes of the block types and of the blocks field come at the same time as
// saves. Each request works or says that it can be sent again.
func TestBlocksAgainstSchemaChanges(t *testing.T) {
	c := newCMS(t)
	pages(c)
	pic := c.png(10)
	var entries []*cmsyv1.Entry
	for range 4 {
		entries = append(entries, c.mustCreate("page", nil, map[string]obj{"en": {}}))
	}
	var changes []*cmsyv1.EntryVersion
	for range entries {
		changes = append(changes, c.version("page", obj{"body": []any{
			c.block("hero", obj{"cards": []any{c.block("card", obj{"title": "t", "pic": pic})}}),
		}}, nil))
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	counts := map[string]int{}
	for i, e := range entries {
		wg.Go(func() {
			revision := e.GetRevision()
			for n := 0; ; n++ {
				select {
				case <-done:
					return
				default:
				}
				// An empty value and the blocks again, so that each save writes.
				sent := changes[i]
				if n%2 == 1 {
					sent = &cmsyv1.EntryVersion{Shared: &structpb.Struct{Fields: map[string]*structpb.Value{
						c.fieldID("page", "body"): structpb.NewNullValue(),
					}}}
				}
				res, err := c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
					Id: e.GetId(), Revision: revision, Changes: sent,
				})
				mu.Lock()
				switch {
				case err == nil:
					counts["saved"]++
					revision = res.GetEntry().GetRevision()
				case reason(err) == cmsyv1.ErrorReason_ERROR_REASON_TENANT_BUSY:
					counts["busy"]++
				default:
					counts[fmt.Sprintf("%v %v", err, c.blockProblems(detail(err).GetFieldErrors()))]++
				}
				mu.Unlock()
			}
		})
	}
	for range 4 {
		time.Sleep(50 * time.Millisecond)
		c.alter("card", func(t *cmsyv1.ContentType) { t.Fields[0].Required = !t.Fields[0].Required })
		c.alter("page", func(t *cmsyv1.ContentType) {
			for _, f := range t.Fields {
				if f.GetName() == "body" {
					f.Label += "."
				}
			}
		})
		c.alter("card", func(t *cmsyv1.ContentType) { t.Fields = append(t.Fields, textField("f"+fmt.Sprint(len(t.Fields)))) })
		c.consistent("during the saves")
	}
	close(done)
	wg.Wait()
	t.Log(counts)
	for key := range counts {
		if key != "saved" && key != "busy" {
			t.Errorf("%d times: %s", counts[key], key)
		}
	}
	c.consistent("end")
}

// The IDs in blocks give nothing of another tenant.
func TestBlocksIsolation(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	pages(c)
	a := c.app
	a.tenant(t, c.root, "b")
	other := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	pic := c.png(10)
	ana := c.mustCreate("author", obj{"title": "secret"}, nil).GetId()
	card := c.types["card"].GetId()
	cardBlock := c.block("card", obj{"title": "x"})

	b := &cms{
		t: t, app: a, root: c.root, writer: other, editor: other, admin: other,
		types: map[string]*cmsyv1.ContentType{},
	}
	b.makeType("author", textField("title"))
	own := b.makeBlockType("card", textField("title"), mediaField("pic", false), richField("body"),
		relationField("by", b.types["author"].GetId(), false))
	b.makeType("page", textField("title"), blocksField("body", []*cmsyv1.ContentType{own}))

	_, err := b.create(other, "page", obj{"body": []any{cardBlock}}, nil)
	equal(t, "block type of another tenant", len(detail(err).GetFieldErrors()), 1)
	equal(t, "kind", detail(err).GetFieldErrors()[0].GetKind(), cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_BLOCK_TYPE)
	for name, data := range map[string]obj{"pic": {"pic": pic}, "body": {"body": picture(pic)}, "by": {"by": ana}} {
		_, err := b.create(other, "page", obj{"body": []any{b.block("card", data)}}, nil)
		errs := detail(err).GetFieldErrors()
		if len(errs) != 1 || errs[0].GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET {
			t.Errorf("%s of another tenant: %v", name, err)
		}
	}
	_, err = change(t, c.admin.browser, &cmsyv1.TypeChange{Type: &cmsyv1.ContentType{
		Name: "x", Label: "x", Kind: cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION,
		Fields: []*cmsyv1.Field{blocksField("body", []*cmsyv1.ContentType{own})},
	}})
	wantCode(t, "a field with a block type of another tenant", err, connect.CodeInvalidArgument)
	_, err = other.schema.PlanTypeDeletion(ctx, &cmsyv1.PlanTypeDeletionRequest{TypeId: card})
	wantCode(t, "block type of another tenant", err, connect.CodeNotFound)
	c.consistent("end")
}

// The links of blocks count for the limit of the links of a draft.
func TestBlocksDraftLinks(t *testing.T) {
	c := newCMS(t)
	author := c.makeType("author", textField("title")).GetId()
	card := c.makeBlockType("card", relationField("by", author, true))
	c.makeType("page", textField("title"), blocksField("body", []*cmsyv1.ContentType{card}))
	var ids []any
	for range 100 {
		ids = append(ids, c.mustCreate("author", obj{"title": "x"}, nil).GetId())
	}
	var body []any
	for range 50 {
		body = append(body, c.block("card", obj{"by": ids}))
	}
	// 5,000 links.
	page := c.mustCreate("page", obj{"body": body}, nil)
	_, err := c.save(c.writer, page, obj{"body": append(body, c.block("card", obj{"by": ids[:1]}))}, nil)
	wantReason(t, "too many links", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE)
	c.mustSave(c.writer, page, obj{"body": body[1:]}, nil)
	c.consistent("end")
}
