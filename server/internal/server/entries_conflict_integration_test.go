//go:build integration

package server

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"uuid"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/structpb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// together runs the calls at the same time and gives their errors.
func together(calls ...func() error) []error {
	errs := make([]error, len(calls))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			<-start
			errs[i] = call()
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// rounds is how many times each conflict runs.
const rounds = 20

func TestEntryConflicts(t *testing.T) {
	c := newCMS(t)
	author := c.makeType("author", textField("title")).GetId()
	c.makeType("page", textField("title", translated), textField("key", unique), relationField("one", author, false),
		relationField("many", author, true))
	c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE, "home", textField("title"))

	for i := range rounds {
		n := strconv.Itoa(i)
		// Two saves of one revision: one of them wins.
		e := c.mustCreate("page", nil, map[string]obj{"en": {"title": "start"}})
		save := func(b member, title string) func() error {
			return func() error {
				_, err := c.save(b, e, nil, map[string]obj{"en": {"title": title}})
				return err
			}
		}
		errs := together(save(c.writer, "writer"), save(c.editor, "editor"))
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatal("two saves:", errs)
		}
		for _, err := range errs {
			if err != nil {
				wantReason(t, "two saves", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
			}
		}

		// Publishing against a save: never publish what the editor did not see.
		e = c.get(e.GetId())
		seen := c.values(e, e.GetDraft())["en"]
		errs = together(save(c.writer, "new"+n), func() error {
			_, err := c.publish(c.editor, e, "en")
			return err
		})
		must(t, errs[0])
		after := c.get(e.GetId())
		if errs[1] != nil {
			wantReason(t, "publish against save", errs[1], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
		} else {
			equal(t, "published", c.values(after, after.GetPublished())["en"], seen)
			equal(t, "status", after.GetStatus(), statusChanged)
		}

		// A deletion against a new link.
		for _, field := range []string{"one", "many"} {
			target := c.mustCreate("author", nil, nil)
			source := c.mustCreate("page", nil, map[string]obj{"en": {}})
			var value any = target.GetId()
			if field == "many" {
				value = []any{value}
			}
			link := func() error {
				_, err := c.save(c.writer, source, obj{field: value}, nil)
				return err
			}
			if i%2 == 1 {
				link = func() error {
					_, err := c.create(c.writer, "page", obj{field: value}, map[string]obj{"en": {}})
					return err
				}
			}
			errs = together(func() error { return c.remove(c.writer, target) }, link)
			switch {
			case errs[0] == nil && errs[1] != nil:
				wantReason(t, "link after delete", errs[1], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
				equal(t, "kind", detail(errs[1]).GetFieldErrors()[0].GetKind(),
					cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET)
			case errs[0] != nil && errs[1] == nil:
				wantReason(t, "delete after link", errs[0], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
			default:
				t.Fatal("delete against link:", errs)
			}
		}

		// Entries that link to each other, saved at the same time.
		a := c.mustCreate("author", nil, nil)
		one := c.mustCreate("page", nil, map[string]obj{"en": {}})
		two := c.mustCreate("page", nil, map[string]obj{"en": {}})
		if i == 0 {
			c.alter("page", func(typ *cmsyv1.ContentType) {
				typ.Fields = append(typ.Fields, relationField("next", typ.GetId(), false),
					relationField("list", typ.GetId(), true))
			})
		}
		mutual := func(from, to *cmsyv1.Entry) func() error {
			return func() error {
				_, err := c.save(c.writer, from, obj{"next": to.GetId(), "list": []any{to.GetId()}, "one": a.GetId()}, nil)
				return err
			}
		}
		for _, err := range together(mutual(one, two), mutual(two, one)) {
			must(t, err)
		}
		one, two = c.get(one.GetId()), c.get(two.GetId())
		// Both are in use, and publishing them together works. The deletion
		// accepts a published entry, because a publishing can be first.
		remove := func(e *cmsyv1.Entry) func() error {
			return func() error {
				_, err := c.editor.entries.DeleteEntry(context.Background(), &cmsyv1.DeleteEntryRequest{
					Id: e.GetId(), Revision: e.GetRevision(), Published: true,
				})
				return err
			}
		}
		errs = together(
			remove(one),
			remove(two),
			func() error { _, err := c.publish(c.editor, one, "en"); return err },
			func() error { _, err := c.publish(c.editor, two, "en"); return err },
		)
		wantReason(t, "delete one", errs[0], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
		wantReason(t, "delete two", errs[1], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_IN_USE)
		must(t, errs[2])
		must(t, errs[3])

		// Two entries with one unique value: in the drafts, then when published.
		key := func(b member) func() error {
			return func() error {
				_, err := c.create(b, "page", obj{"key": "k" + n}, map[string]obj{"en": {}})
				return err
			}
		}
		errs = together(key(c.writer), key(c.editor))
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatal("two unique values:", errs)
		}
		for _, err := range errs {
			if err != nil {
				wantReason(t, "unique draft", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
				equal(t, "kind", detail(err).GetFieldErrors()[0].GetKind(),
					cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_NOT_UNIQUE)
			}
		}
		// The first entry gets the value free in its draft after publishing.
		first := c.mustPublish(c.mustCreate("page", obj{"key": "p" + n}, map[string]obj{"en": {}}), "en")
		first = c.mustSave(c.writer, first, obj{"key": nil}, nil)
		second := c.mustCreate("page", obj{"key": "p" + n}, map[string]obj{"en": {}})
		errs = together(
			func() error { _, err := c.publish(c.editor, second, "en"); return err },
			func() error { _, err := c.publish(c.editor, first, "en"); return err },
		)
		must(t, errs[1])
		if errs[0] != nil {
			wantReason(t, "unique publish", errs[0], cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
		}

		// Two creates of a type of the kind single.
		create := func(b member) func() error {
			return func() error { _, err := c.create(b, "home", nil, nil); return err }
		}
		errs = together(create(c.writer), create(c.editor), create(c.admin))
		made := 0
		for _, err := range errs {
			if err == nil {
				made++
				continue
			}
			wantReason(t, "single", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_EXISTS)
		}
		equal(t, "entries of a single type", made, 1)
		res, err := c.writer.entries.GetEntry(context.Background(), &cmsyv1.GetEntryRequest{
			Entry: &cmsyv1.GetEntryRequest_SingleTypeId{SingleTypeId: c.types["home"].GetId()},
		})
		must(t, err)
		must(t, c.remove(c.writer, res.GetEntry()))
	}
}

// A client that sends its own ID can send the request again after a lost
// answer. Nothing changes, and no second entry comes.
func TestEntryCreateAgain(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	author := c.makeType("author", textField("title")).GetId()
	c.makeType("page", textField("title", translated), textField("key", unique), relationField("one", author, false))
	c.makeType("note", textField("title"))
	c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE, "home", textField("title"))
	send := func(b member, typ, id string, shared obj, languages map[string]obj) (*cmsyv1.Entry, error) {
		res, err := b.entries.CreateEntry(ctx, &cmsyv1.CreateEntryRequest{
			TypeId: c.types[typ].GetId(), Values: c.version(typ, shared, languages), Id: id,
		})
		return res.GetEntry(), err
	}
	count := func(typ string) int {
		return len(c.list(&cmsyv1.ListEntriesRequest{TypeId: c.types[typ].GetId(), PageSize: 100}).GetEntries())
	}
	first := func(title string) map[string]obj { return map[string]obj{"en": {"title": title}} }

	id := uuid.NewV7().String()
	e, err := send(c.writer, "page", id, obj{"key": "k"}, first("one"))
	must(t, err)
	equal(t, "id", e.GetId(), id)
	// The same request, one with other values, and one that would fail the
	// checks now: the answer is the entry as it is.
	for _, values := range []obj{{"key": "k"}, {"key": "other"}, {"one": uuid.NewV7().String()}} {
		again, err := send(c.writer, "page", id, values, first("two"))
		must(t, err)
		equal(t, "revision", again.GetRevision(), int64(1))
		equal(t, "values", c.values(again, again.GetDraft()), c.values(e, e.GetDraft()))
	}
	c.mustSave(c.editor, e, nil, map[string]obj{"sr": {"title": "tri"}})
	again, err := send(c.writer, "page", id, obj{"key": "k"}, first("one"))
	must(t, err)
	equal(t, "revision", again.GetRevision(), int64(2))
	equal(t, "languages", len(again.GetDraft().GetLocales()), 2)
	equal(t, "entries", count("page"), 1)

	// Any other use of the ID gives nothing about the entry.
	for name, call := range map[string]func() (*cmsyv1.Entry, error){
		"another user": func() (*cmsyv1.Entry, error) { return send(c.editor, "page", id, nil, first("x")) },
		"another type": func() (*cmsyv1.Entry, error) { return send(c.writer, "note", id, nil, nil) },
	} {
		got, err := call()
		wantCode(t, name, err, connect.CodeAlreadyExists)
		if got != nil || detail(err) != nil || strings.Contains(err.Error(), "one") {
			t.Fatal(name, got, detail(err), err)
		}
	}

	// A single type: the same ID gives the entry, another one does not.
	home := uuid.NewV7().String()
	for range 2 {
		got, err := send(c.writer, "home", home, obj{"title": "Home"}, nil)
		must(t, err)
		equal(t, "id", got.GetId(), home)
	}
	_, err = send(c.writer, "home", uuid.NewV7().String(), nil, nil)
	wantReason(t, "second entry", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_EXISTS)

	// The second request can come while the first one runs.
	for i := range rounds {
		id := uuid.NewV7().String()
		call := func() error {
			got, err := send(c.writer, "page", id, obj{"key": "key-" + strconv.Itoa(i)}, first("t"))
			if err == nil && got.GetId() != id {
				return errors.New("another entry")
			}
			return err
		}
		for _, err := range together(call, call, call) {
			must(t, err)
		}
		one := c.get(c.list(&cmsyv1.ListEntriesRequest{TypeId: c.types["home"].GetId()}).GetEntries()[0].GetId())
		must(t, c.remove(c.writer, one))
		single := uuid.NewV7().String()
		call = func() error {
			_, err := send(c.writer, "home", single, nil, nil)
			return err
		}
		for _, err := range together(call, call) {
			must(t, err)
		}
	}
	equal(t, "entries", count("page"), 1+rounds)
}

// Saves, publishing and deletion run while an admin changes the types and the
// languages. Each call works, or fails with an error that the client can handle.
func TestEntriesDuringSchemaChanges(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	author := c.makeType("author", textField("title", translated)).GetId()
	c.makeType("page", textField("title", translated), textField("body"), relationField("many", author, true))
	var wg sync.WaitGroup
	var saved, stale, busy atomic.Int64
	stop := make(chan struct{})

	expected := func(what string, err error) {
		switch detail(err).GetReason() {
		case cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED:
			stale.Add(1)
		case cmsyv1.ErrorReason_ERROR_REASON_TENANT_BUSY, cmsyv1.ErrorReason_ERROR_REASON_SERVER_BUSY:
			busy.Add(1)
		default:
			t.Errorf("%s: %v", what, err)
		}
	}
	// The workers use only calls and messages, not the helpers that stop the
	// test.
	types := c.types["page"]
	titleID, bodyID := c.fieldID("page", "title"), c.fieldID("page", "body")
	for worker := range 4 {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(2, uint64(worker))) //nolint:gosec // A fixed seed for a test.
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				text := strconv.Itoa(worker) + "-" + strconv.Itoa(i)
				values := &cmsyv1.EntryVersion{
					Shared:  structOf(obj{bodyID: text}),
					Locales: []*cmsyv1.LocaleValues{{Locale: "en", Values: structOf(obj{titleID: text})}},
				}
				res, err := c.writer.entries.CreateEntry(ctx, &cmsyv1.CreateEntryRequest{TypeId: types.GetId(), Values: values})
				if err != nil {
					expected("create", err)
					continue
				}
				e := res.GetEntry()
				got, err := c.editor.entries.PublishEntry(ctx, &cmsyv1.PublishEntryRequest{
					Id: e.GetId(), Revision: e.GetRevision(), Locales: []string{"en"},
				})
				// The body can be translated now.
				if err != nil {
					expected("publish", err)
					continue
				}
				e = got.GetEntry()
				if _, err := c.writer.entries.SaveEntry(ctx, &cmsyv1.SaveEntryRequest{
					Id: e.GetId(), Revision: e.GetRevision(), Changes: values,
				}); err != nil {
					expected("save", err)
					continue
				}
				if _, err := c.writer.entries.ListEntries(ctx, &cmsyv1.ListEntriesRequest{
					TypeId: types.GetId(), Sort: cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC, Search: "-",
				}); err != nil {
					expected("list", err)
					continue
				}
				saved.Add(1)
				if r.IntN(2) == 0 {
					if _, err := c.editor.entries.DeleteEntry(ctx, &cmsyv1.DeleteEntryRequest{
						Id: e.GetId(), Revision: e.GetRevision(), Published: true,
					}); err != nil {
						expected("delete", err)
					}
				}
			}
		})
	}
	changes := []func(typ *cmsyv1.ContentType){
		func(typ *cmsyv1.ContentType) { typ.Name = "post" },
		func(typ *cmsyv1.ContentType) { typ.Fields[1].Translated = true },
		func(typ *cmsyv1.ContentType) { typ.Fields[1].Name = "text_body" },
		func(typ *cmsyv1.ContentType) { typ.Fields[2].Hidden = true },
		func(typ *cmsyv1.ContentType) { typ.Fields[1].Translated = false },
		func(typ *cmsyv1.ContentType) { typ.Fields[2].Hidden = false },
		func(typ *cmsyv1.ContentType) { typ.Fields[2].Translated = true },
		func(typ *cmsyv1.ContentType) { typ.Name = "page" },
		func(typ *cmsyv1.ContentType) { typ.Fields[2].Translated = false },
	}
	applied := 0
	for range 3 {
		for _, next := range changes {
			list, err := c.admin.schema.ListContentTypes(ctx, &cmsyv1.ListContentTypesRequest{})
			if err != nil {
				expected("types", err)
				continue
			}
			for _, typ := range list.GetTypes() {
				if typ.GetId() != types.GetId() {
					continue
				}
				next(typ)
				request := &cmsyv1.TypeChange{Type: typ}
				plan, err := c.admin.schema.PlanChange(ctx, &cmsyv1.PlanChangeRequest{Change: request})
				if err != nil {
					expected("plan", err)
					continue
				}
				// Entries can block a change, for example a translation that
				// goes away.
				if len(plan.GetPlan().GetProblems()) > 0 || len(plan.GetPlan().GetSteps()) == 0 {
					continue
				}
				var confirm []string
				for _, step := range plan.GetPlan().GetSteps() {
					if step.GetDeletesData() {
						confirm = append(confirm, step.GetFieldName())
					}
				}
				_, err = c.admin.schema.ApplyChange(ctx, &cmsyv1.ApplyChangeRequest{
					Change: request, PlanHash: plan.GetPlan().GetHash(), ConfirmNames: confirm,
				})
				switch detail(err).GetReason() {
				case cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED:
				default:
					if err != nil {
						expected("apply", err)
						continue
					}
					applied++
				}
			}
		}
	}
	close(stop)
	wg.Wait()
	t.Logf("applied %d, saved %d, stale %d, busy %d", applied, saved.Load(), stale.Load(), busy.Load())
	if applied == 0 || saved.Load() == 0 {
		t.Error("no work was done")
	}
	// The statuses agree with the rows.
	for _, e := range c.all(&cmsyv1.ListEntriesRequest{TypeId: types.GetId(), PageSize: 100}) {
		got := c.get(e.GetId())
		if (got.GetStatus() == statusDraft) != (got.GetPublished() == nil) {
			t.Fatal("wrong status", got.GetStatus())
		}
	}
}

// structOf is for values that cannot fail.
func structOf(values obj) *structpb.Struct {
	out, err := structpb.NewStruct(values)
	if err != nil {
		panic(err)
	}
	return out
}

// Publishing does not change the revision, so the view of a user can be old
// although the revision is right. Such a request never removes what the user did
// not see.
func TestEntryOldView(t *testing.T) {
	c := newCMS(t)
	ctx := context.Background()
	c.makeType("page", textField("title", translated))
	e := c.mustCreate("page", nil, map[string]obj{"en": {"title": "a"}, "sr": {"title": "b"}})
	seen := c.mustPublish(e, "en")
	c.mustPublish(e, "sr")

	_, err := c.editor.entries.UnpublishEntry(ctx, &cmsyv1.UnpublishEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(),
	})
	wantReason(t, "unpublish without languages", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
	got := c.unpublish(seen)
	equal(t, "published", c.values(got, got.GetPublished()), map[string]obj{"": {}, "sr": {"title": "b"}})

	// The editor saw a draft, and somebody published it since then.
	d := c.mustCreate("page", nil, map[string]obj{"en": {"title": "a"}})
	c.mustPublish(d, "en")
	wantReason(t, "delete with the old view", c.remove(c.editor, d), cmsyv1.ErrorReason_ERROR_REASON_ENTRY_CHANGED)
	must(t, c.remove(c.editor, c.get(d.GetId())))
	// The request can know more than the server.
	_, err = c.editor.entries.DeleteEntry(ctx, &cmsyv1.DeleteEntryRequest{
		Id: got.GetId(), Revision: c.unpublish(got).GetRevision(), Published: true,
	})
	must(t, err)
}
