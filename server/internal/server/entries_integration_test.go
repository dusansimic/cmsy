//go:build integration

package server

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

const (
	statusDraft     = cmsyv1.EntryStatus_ENTRY_STATUS_DRAFT
	statusPublished = cmsyv1.EntryStatus_ENTRY_STATUS_PUBLISHED
	statusChanged   = cmsyv1.EntryStatus_ENTRY_STATUS_CHANGED
)

// article has a title in each language and a shared code.
func article(c *cms) {
	c.makeType("article", textField("title", translated, required), textField("code"))
}

func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s is %#v, want %#v", what, got, want)
	}
}

func TestEntryFlow(t *testing.T) {
	c := newCMS(t)
	article(c)
	ctx := context.Background()

	// A writer writes two languages.
	e := c.mustCreate("article", obj{"code": "a1"}, map[string]obj{"en": {"title": "Hello"}})
	equal(t, "status", e.GetStatus(), statusDraft)
	equal(t, "revision", e.GetRevision(), int64(1))
	e = c.mustSave(c.writer, e, nil, map[string]obj{"sr": {"title": "Zdravo"}})
	equal(t, "revision", e.GetRevision(), int64(2))
	equal(t, "draft", c.values(e, e.GetDraft()), map[string]obj{
		"": {"code": "a1"}, "en": {"title": "Hello"}, "sr": {"title": "Zdravo"},
	})
	if e.GetPublished() != nil || e.GetFirstPublishedAt() != nil {
		t.Fatal("a new entry has a published version")
	}

	// A writer cannot publish or unpublish.
	_, err := c.publish(c.writer, e, "en")
	wantCode(t, "code", err, connect.CodePermissionDenied)
	_, err = c.writer.entries.UnpublishEntry(ctx, &cmsyv1.UnpublishEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(),
	})
	wantCode(t, "code", err, connect.CodePermissionDenied)

	// An editor publishes one language.
	old := e
	e = c.mustPublish(e, "en")
	equal(t, "status", e.GetStatus(), statusChanged)
	equal(t, "revision after publishing", e.GetRevision(), old.GetRevision())
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{
		"": {"code": "a1"}, "en": {"title": "Hello"},
	})
	if e.GetFirstPublishedAt() == nil {
		t.Fatal("no time of the first publishing")
	}
	first := e.GetFirstPublishedAt().AsTime()

	e = c.mustPublish(e, "sr")
	equal(t, "status", e.GetStatus(), statusPublished)
	equal(t, "first publishing", e.GetFirstPublishedAt().AsTime(), first)

	// A draft change does not change the published version.
	old = e
	e = c.mustSave(c.writer, e, obj{"code": "a2"}, map[string]obj{"en": {"title": "Hello again"}})
	equal(t, "status", e.GetStatus(), statusChanged)
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{
		"": {"code": "a1"}, "en": {"title": "Hello"}, "sr": {"title": "Zdravo"},
	})

	// The editor cannot publish the old revision, and nothing changes.
	_, err = c.publish(c.editor, old, "en")
	wantCode(t, "code", err, connect.CodeAborted)
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
	equal(t, "code", c.values(e, c.get(e.GetId()).GetPublished())[""], obj{"code": "a1"})

	// Publishing one language makes the shared fields live for all.
	e = c.mustPublish(e, "en")
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{
		"": {"code": "a2"}, "en": {"title": "Hello again"}, "sr": {"title": "Zdravo"},
	})
	equal(t, "status", e.GetStatus(), statusPublished)

	// The draft goes back to the published value: the status follows.
	e = c.mustSave(c.writer, e, obj{"code": "other"}, nil)
	equal(t, "status", e.GetStatus(), statusChanged)
	e = c.mustSave(c.writer, e, obj{"code": "a2"}, nil)
	equal(t, "status", e.GetStatus(), statusPublished)

	// Unpublish one language, then the other.
	e = c.unpublish(e, "sr")
	equal(t, "status", e.GetStatus(), statusChanged)
	equal(t, "published", c.values(e, e.GetPublished()), map[string]obj{
		"": {"code": "a2"}, "en": {"title": "Hello again"},
	})
	equal(t, "draft of sr", c.values(e, e.GetDraft())["sr"], obj{"title": "Zdravo"})
	e = c.unpublish(e, "en")
	equal(t, "status", e.GetStatus(), statusDraft)
	if e.GetPublished() != nil {
		t.Fatalf("a published version stays: %v", e.GetPublished())
	}
	equal(t, "first publishing", e.GetFirstPublishedAt().AsTime(), first)
	// Unpublishing again changes nothing.
	c.unpublish(e)
	e = c.mustPublish(e, "en", "sr")
	equal(t, "status", e.GetStatus(), statusPublished)
	e = c.unpublish(e)
	equal(t, "status", e.GetStatus(), statusDraft)

	// The audit log has one event for each publishing, unpublishing and
	// deletion, and none for the changes of the draft.
	must(t, c.remove(c.editor, e))
	res, err := c.admin.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{})
	must(t, err)
	count := map[string]int{}
	for _, ev := range res.GetEvents() {
		if strings.HasPrefix(ev.GetAction(), "entry.") {
			count[ev.GetAction()]++
			details := ev.GetDetails()
			equal(t, "type in the event", details["type"], "article")
			equal(t, "entry in the event", details["entry"], e.GetId())
			if strings.Contains(fmt.Sprint(details), "Hello") {
				t.Fatal("an audit event has a value")
			}
		}
	}
	equal(t, "audit events", count, map[string]int{
		"entry.published": 4, "entry.unpublished": 3, "entry.deleted": 1,
	})
}

func TestEntryReview(t *testing.T) {
	c := newCMS(t)
	article(c)
	ctx := context.Background()
	counts := func(b member) [2]int64 {
		t.Helper()
		res, err := b.entries.GetReviewCounts(ctx, &cmsyv1.GetReviewCountsRequest{})
		must(t, err)
		return [2]int64{res.GetReady(), res.GetSentBack()}
	}
	listReady := func() []*cmsyv1.ReviewItem {
		t.Helper()
		res, err := c.editor.entries.ListReady(ctx, &cmsyv1.ListReadyRequest{})
		must(t, err)
		return res.GetItems()
	}
	sentBack := func(b member) []*cmsyv1.ReviewItem {
		t.Helper()
		res, err := b.entries.ListSentBack(ctx, &cmsyv1.ListSentBackRequest{})
		must(t, err)
		return res.GetItems()
	}

	e := c.mustCreate("article", nil, map[string]obj{"en": {"title": "Hello"}})

	// Only a marked draft can be sent back.
	_, err := c.sendBack(e, "no")
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_NOT_READY)

	e = c.ready(c.writer, e, true)
	equal(t, "ready", e.GetReady(), true)
	equal(t, "revision", e.GetRevision(), int64(1))
	if e.GetReadyByName() == "" || e.GetReadyAt() == nil {
		t.Fatal("no name or time of the mark")
	}
	equal(t, "counts of the editor", counts(c.editor), [2]int64{1, 0})
	equal(t, "counts of the writer", counts(c.writer), [2]int64{0, 0})
	items := listReady()
	equal(t, "ready", len(items), 1)
	equal(t, "title", items[0].GetEntry().GetTitle(), "Hello")
	equal(t, "name", items[0].GetReadyByName(), e.GetReadyByName())

	// A save of the writer removes the mark.
	e = c.mustSave(c.writer, e, obj{"code": "1"}, nil)
	equal(t, "ready", e.GetReady(), false)
	equal(t, "ready", len(listReady()), 0)

	// A save without a change keeps the mark and the revision.
	e = c.ready(c.writer, e, true)
	same := c.mustSave(c.writer, e, obj{"code": "1"}, map[string]obj{"en": {"title": "Hello"}})
	equal(t, "revision", same.GetRevision(), e.GetRevision())
	equal(t, "ready", same.GetReady(), true)

	// The editor and the admin edit a marked draft: it stays marked.
	e = c.mustSave(c.editor, e, obj{"code": "2"}, nil)
	equal(t, "ready", e.GetReady(), true)
	e = c.mustSave(c.admin, e, obj{"code": "3"}, nil)
	equal(t, "ready", e.GetReady(), true)

	// Sending back removes the mark and leaves the note.
	e, err = c.sendBack(e, "Fix the title.")
	must(t, err)
	equal(t, "ready", e.GetReady(), false)
	equal(t, "note", e.GetReviewNote(), "Fix the title.")
	if e.GetReviewNoteByName() == "" || e.GetReviewNoteAt() == nil || e.GetReadyAt() != nil {
		t.Fatalf("the note is wrong: %v", e)
	}
	equal(t, "counts of the writer", counts(c.writer), [2]int64{0, 1})
	// The note is for the person who marked the draft.
	equal(t, "sent back of the editor", len(sentBack(c.editor)), 0)
	mine := sentBack(c.writer)
	equal(t, "sent back", len(mine), 1)
	equal(t, "note", mine[0].GetNote(), "Fix the title.")

	// A save keeps the note. A new mark removes it.
	e = c.mustSave(c.writer, e, obj{"code": "4"}, nil)
	equal(t, "note", e.GetReviewNote(), "Fix the title.")
	e = c.ready(c.writer, e, true)
	equal(t, "note", e.GetReviewNote(), "")
	equal(t, "counts of the writer", counts(c.writer), [2]int64{0, 0})

	// The writer removes the mark.
	e = c.ready(c.writer, e, false)
	equal(t, "ready", e.GetReady(), false)

	// Publishing removes the mark and the note.
	e = c.ready(c.writer, e, true)
	e = c.mustPublish(e, "en")
	equal(t, "ready", e.GetReady(), false)
	equal(t, "ready", len(listReady()), 0)
	e = c.ready(c.writer, c.mustSave(c.writer, e, obj{"code": "5"}, nil), true)
	e, err = c.sendBack(e, "Again.")
	must(t, err)
	e = c.mustPublish(e, "en")
	equal(t, "note", e.GetReviewNote(), "")
	equal(t, "sent back", len(sentBack(c.writer)), 0)

	// An old revision cannot get or lose the mark.
	old := e
	c.mustSave(c.writer, e, obj{"code": "6"}, nil)
	_, err = c.writer.entries.SetReady(ctx, &cmsyv1.SetReadyRequest{
		Id: old.GetId(), Revision: old.GetRevision(), Ready: true,
	})
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
	_, err = c.sendBack(old, "x")
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
}

func TestEntryRules(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	c.makeType("author", textField("title", required))
	author := c.types["author"].GetId()
	c.makeType("page",
		textField("title", translated, required),
		textField("key", unique),
		textField("local", translated, unique),
		relationField("author", author, false),
		relationField("others", author, true, required),
		newField("count", &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{}}}, nil),
	)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil)
	ana = c.mustPublish(ana)
	bob := c.mustCreate("author", obj{"title": "Bob"}, nil)

	invalid := func(err error, want ...string) {
		t.Helper()
		wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
		got := c.problems("page", detail(err).GetFieldErrors())
		slices.Sort(got)
		slices.Sort(want)
		equal(t, "field errors", got, want)
	}

	// A draft can miss required values.
	e := c.mustCreate("page", nil, map[string]obj{"en": {}, "sr": {}})
	equal(t, "languages", len(e.GetDraft().GetLocales()), 2)
	res, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: e.GetId()})
	must(t, err)
	equal(t, "revision", res.GetRevision(), e.GetRevision())
	got := c.problems("page", res.GetErrors())
	slices.Sort(got)
	equal(t, "check", got, []string{"others REQUIRED", "title en REQUIRED", "title sr REQUIRED"})

	// Publishing gives all errors, and only for the selected languages.
	_, err = c.publish(c.editor, e, "en")
	wantCode(t, "code", err, connect.CodeFailedPrecondition)
	invalid(err, "others REQUIRED", "title en REQUIRED")
	_, err = c.publish(c.editor, e)
	wantCode(t, "code", err, connect.CodeInvalidArgument)

	e = c.mustSave(c.writer, e, obj{"others": []any{bob.GetId()}, "key": "k1"},
		map[string]obj{"en": {"title": "One", "local": "x"}, "sr": {"local": "x"}})
	// Unpublished targets do not stop the publishing.
	res, err = c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: e.GetId()})
	must(t, err)
	equal(t, "check", c.problems("page", res.GetErrors()), []string{"title sr REQUIRED"})
	equal(t, "unpublished targets", len(res.GetUnpublishedTargets()), 1)
	equal(t, "unpublished target", res.GetUnpublishedTargets()[0].GetId(), bob.GetId())
	e = c.mustPublish(e, "en")
	equal(t, "status", e.GetStatus(), statusChanged)

	// Unique values: two drafts can have the same value of a published entry.
	// Publishing the second one fails.
	other := c.mustCreate("page", obj{"key": "k2", "others": []any{ana.GetId()}},
		map[string]obj{"en": {"title": "Two", "local": "y"}})
	// The draft values are unique.
	_, err = c.save(c.writer, other, obj{"key": "k1"}, map[string]obj{"en": {"local": "x"}})
	wantCode(t, "code", err, connect.CodeInvalidArgument)
	invalid(err, "key NOT_UNIQUE", "local en NOT_UNIQUE")
	equal(t, "entry", detail(err).GetFieldErrors()[0].GetEntryId(), e.GetId())
	equal(t, "revision", c.get(other.GetId()).GetRevision(), other.GetRevision())
	_, err = c.create(c.writer, "page", obj{"key": "k1"}, map[string]obj{"en": {}})
	invalid(err, "key NOT_UNIQUE")
	// The same value in another language is free.
	_, err = c.create(c.writer, "page", nil, map[string]obj{"sr": {"local": "y"}})
	must(t, err)

	// The published value stays taken after the draft changed.
	e = c.mustSave(c.writer, e, obj{"key": "new"}, nil)
	other = c.mustSave(c.writer, other, obj{"key": "k1"}, nil)
	res, err = c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: other.GetId()})
	must(t, err)
	equal(t, "check", c.problems("page", res.GetErrors()), []string{"key NOT_UNIQUE"})
	equal(t, "entry", res.GetErrors()[0].GetEntryId(), e.GetId())
	_, err = c.publish(c.editor, other, "en")
	invalid(err, "key NOT_UNIQUE")
	if c.get(other.GetId()).GetPublished() != nil {
		t.Fatal("a failed publishing left a published version")
	}

	// Relations: the target must exist and have the type of the field.
	for _, target := range []string{e.GetId(), "018f0000-0000-7000-8000-000000000000"} {
		_, err = c.save(c.writer, other, obj{"author": target}, nil)
		invalid(err, "author TARGET")
		equal(t, "entry", detail(err).GetFieldErrors()[0].GetEntryId(), target)
		_, err = c.save(c.writer, other, obj{"others": []any{ana.GetId(), target}}, nil)
		invalid(err, "others TARGET")
	}
	_, err = c.save(c.writer, other, obj{"others": []any{ana.GetId(), ana.GetId()}}, nil)
	invalid(err, "others INVALID")
	_, err = c.save(c.writer, other, obj{"author": "no", "count": 5.0}, nil)
	invalid(err, "author INVALID", "count INVALID")

	// The order of the targets stays.
	other = c.mustSave(c.writer, other, obj{"others": []any{bob.GetId(), ana.GetId()}}, nil)
	equal(t, "others", c.values(other, other.GetDraft())[""]["others"], any([]any{bob.GetId(), ana.GetId()}))
	equal(t, "related", len(other.GetRelated()), 2)

	// An entry that others use cannot be deleted.
	err = c.remove(c.editor, ana)
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
	uses, err := c.writer.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: ana.GetId()})
	must(t, err)
	equal(t, "total", uses.GetTotal(), int64(1))
	equal(t, "field", uses.GetUses()[0].GetFieldLabel(), "The others")
	equal(t, "user", uses.GetUses()[0].GetEntry().GetId(), other.GetId())
	equal(t, "in draft", uses.GetUses()[0].GetInDraft(), true)
	equal(t, "in published", uses.GetUses()[0].GetInPublished(), false)
	// A link of the published version also counts.
	uses, err = c.writer.entries.ListEntryUses(ctx, &cmsyv1.ListEntryUsesRequest{Id: bob.GetId()})
	must(t, err)
	equal(t, "total", uses.GetTotal(), int64(2))

	// A writer deletes only an entry that was never published.
	err = c.remove(c.writer, e)
	wantCode(t, "code", err, connect.CodePermissionDenied)
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_WAS_PUBLISHED)
	err = c.remove(c.writer, c.unpublish(e))
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_WAS_PUBLISHED)
	must(t, c.remove(c.writer, other))
	must(t, c.remove(c.editor, c.get(e.GetId())))
	_, err = c.writer.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{
		Entry: &cmsyv1.GetEntryRequest_Id{Id: e.GetId()},
	})
	wantCode(t, "code", err, connect.CodeNotFound)
	must(t, c.remove(c.editor, c.get(ana.GetId())))
}

// An entry can link to itself. That does not stop the deletion.
func TestEntrySelfLink(t *testing.T) {
	c := newCMS(t)
	node := c.makeType("node", textField("title"))
	c.alter("node", func(t *cmsyv1.ContentType) {
		t.Fields = append(t.Fields,
			relationField("one", node.GetId(), false),
			relationField("many", node.GetId(), true),
			relationField("local_one", node.GetId(), false, translated),
			relationField("local_many", node.GetId(), true, translated),
			textField("name", translated))
	})
	e := c.mustCreate("node", obj{"title": "x"}, map[string]obj{"en": {}, "sr": {}})
	id := e.GetId()
	e = c.mustSave(c.writer, e, obj{"one": id, "many": []any{id}}, map[string]obj{
		"en": {"local_one": id, "local_many": []any{id}},
		"sr": {"local_one": id},
	})
	e = c.mustPublish(e, "en", "sr")
	equal(t, "status", e.GetStatus(), statusPublished)
	equal(t, "related", len(e.GetRelated()), 1)
	uses, err := c.writer.entries.ListEntryUses(context.Background(), &cmsyv1.ListEntryUsesRequest{Id: id})
	must(t, err)
	equal(t, "uses", uses.GetTotal(), int64(0))
	must(t, c.remove(c.editor, e))
}

// A type of the kind single has at most one entry.
func TestEntrySingle(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	home := c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE, "home", textField("title"))
	get := func() (*cmsyv1.GetEntryResponse, error) {
		return c.writer.entries.GetEntry(ctx, &cmsyv1.GetEntryRequest{
			Entry: &cmsyv1.GetEntryRequest_SingleTypeId{SingleTypeId: home.GetId()},
		})
	}
	_, err := get()
	wantCode(t, "code", err, connect.CodeNotFound)
	e := c.mustCreate("home", obj{"title": "Home"}, nil)
	res, err := get()
	must(t, err)
	equal(t, "entry", res.GetEntry().GetId(), e.GetId())
	_, err = c.create(c.writer, "home", nil, nil)
	wantCode(t, "code", err, connect.CodeAlreadyExists)
	wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_EXISTS)
	must(t, c.remove(c.writer, e))
	c.mustCreate("home", nil, nil)
}
