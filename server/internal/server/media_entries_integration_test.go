//go:build integration

// Media fields in entries, the uses of assets and the separation of tenants.
package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/testfiles"
)

func onlyKinds(kinds ...cmsyv1.AssetKind) fieldOption {
	return func(f *cmsyv1.Field) { f.GetMedia().Kinds = kinds }
}

func deleteAsset(b member, id string) error {
	_, err := b.assets.DeleteAsset(context.Background(), &cmsyv1.DeleteAssetRequest{Id: id})
	return err
}

func (c *cms) asset(id string) *cmsyv1.Asset {
	c.t.Helper()
	res, err := c.editor.assets.GetAsset(context.Background(), &cmsyv1.GetAssetRequest{Id: id})
	must(c.t, err)
	return res.GetAsset()
}

func relatedIDs(e *cmsyv1.Entry) []string {
	out := []string{}
	for _, a := range e.GetRelatedAssets() {
		out = append(out, a.GetId())
	}
	slices.Sort(out)
	return out
}

func sorted(in ...string) []string {
	slices.Sort(in)
	return in
}

func wantFieldError(t testing.TB, step string, err error, kind cmsyv1.FieldErrorKind, entry string) {
	t.Helper()
	fields := detail(err).GetFieldErrors()
	if reason(err) != cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID || len(fields) != 1 ||
		fields[0].GetKind() != kind || fields[0].GetEntryId() != entry {
		t.Errorf("%s: %v, %v", step, err, fields)
	}
}

func TestMediaFields(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	image := cmsyv1.AssetKind_ASSET_KIND_IMAGE
	c.makeType("page", textField("title"),
		mediaField("cover", false, onlyKinds(image)),
		mediaField("files", true),
		mediaField("poster", false, translated),
		mediaField("gallery", true, translated))
	one := c.writer.upload(t, "one.png", testfiles.PNG(t, testfiles.Noise(10, 10))).GetId()
	two := c.writer.upload(t, "two.png", testfiles.PNG(t, testfiles.Noise(11, 11))).GetId()
	three := c.writer.upload(t, "three.png", testfiles.PNG(t, testfiles.Noise(12, 12))).GetId()
	clip := c.writer.upload(t, "clip.webm", []byte(webm)).GetId()
	doc := c.writer.upload(t, "doc.pdf", []byte("%PDF-1.7\n")).GetId()
	unused := c.writer.upload(t, "unused.txt", []byte("text")).GetId()

	const nothing = "01920000-0000-7000-8000-000000000000"
	_, err := c.create(c.writer, "page", obj{"title": "A", "cover": nothing}, map[string]obj{"en": {}})
	wantFieldError(t, "unknown asset", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET, nothing)
	_, err = c.create(c.writer, "page", obj{"title": "A", "files": []any{one, nothing}}, map[string]obj{"en": {}})
	wantFieldError(t, "unknown asset in a list", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET, nothing)
	_, err = c.create(c.writer, "page", obj{"title": "A", "cover": "x"}, map[string]obj{"en": {}})
	wantReason(t, "not an ID", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)

	// A draft accepts a file of another kind, the publication does not.
	page := c.mustCreate("page", obj{"title": "A", "cover": clip, "files": []any{doc, clip}}, map[string]obj{
		"en": {"poster": two, "gallery": []any{two, three}},
		"sr": {"poster": three},
	})
	equal(t, "related", relatedIDs(page), sorted(two, three, clip, doc))
	check, err := c.writer.entries.CheckEntry(ctx, &cmsyv1.CheckEntryRequest{Id: page.GetId()})
	must(t, err)
	if e := check.GetErrors(); len(e) != 1 ||
		e[0].GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_ASSET_KIND || e[0].GetEntryId() != clip {
		t.Errorf("check: %v", e)
	}
	_, err = c.publish(c.editor, page, "en", "sr")
	wantFieldError(t, "kind", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_ASSET_KIND, clip)

	page = c.mustSave(c.writer, page, obj{"cover": one}, nil)
	page = c.mustPublish(page, "en", "sr")
	equal(t, "status", page.GetStatus(), statusPublished)
	equal(t, "cover", page.GetPublished().GetShared().AsMap()[c.fieldID("page", "cover")], any(one))
	equal(t, "files", page.GetPublished().GetShared().AsMap()[c.fieldID("page", "files")], any([]any{doc, clip}))
	equal(t, "related", relatedIDs(page), sorted(one, two, three, clip, doc))

	// Each change of a media value makes the entry changed.
	for name, change := range map[string]struct {
		shared    obj
		languages map[string]obj
		back      obj
		backTo    map[string]obj
	}{
		"single": {shared: obj{"cover": two}, back: obj{"cover": one}},
		"order":  {shared: obj{"files": []any{clip, doc}}, back: obj{"files": []any{doc, clip}}},
		"translated": {
			languages: map[string]obj{"sr": {"poster": two}},
			backTo:    map[string]obj{"sr": {"poster": three}},
		},
		"translated list": {
			languages: map[string]obj{"en": {"gallery": []any{two}}},
			backTo:    map[string]obj{"en": {"gallery": []any{two, three}}},
		},
	} {
		page = c.mustSave(c.writer, page, change.shared, change.languages)
		equal(t, name+" changed", page.GetStatus(), statusChanged)
		page = c.mustSave(c.writer, page, change.back, change.backTo)
		equal(t, name+" back", page.GetStatus(), statusPublished)
	}

	// The uses.
	for _, id := range []string{one, two, three, clip, doc} {
		if a := c.asset(id); !a.GetInUse() {
			t.Errorf("not in use: %v", a)
		}
		wantReason(t, "delete "+id, deleteAsset(c.editor, id), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	}
	list, err := c.writer.assets.ListAssets(ctx, &cmsyv1.ListAssetsRequest{Unused: true})
	must(t, err)
	if len(list.GetAssets()) != 1 || list.GetAssets()[0].GetId() != unused {
		t.Errorf("unused: %v", list.GetAssets())
	}
	uses, err := c.writer.assets.ListAssetUses(ctx, &cmsyv1.ListAssetUsesRequest{Id: two})
	must(t, err)
	if uses.GetTotal() != 2 || len(uses.GetUses()) != 2 || uses.GetUses()[0].GetEntry().GetId() != page.GetId() {
		t.Errorf("uses: %v", uses)
	}
	uses, err = c.writer.assets.ListAssetUses(ctx, &cmsyv1.ListAssetUsesRequest{Id: unused})
	must(t, err)
	equal(t, "uses of an unused asset", uses.GetTotal(), int64(0))
	_, err = c.writer.assets.ListAssetUses(ctx, &cmsyv1.ListAssetUsesRequest{Id: nothing})
	wantCode(t, "uses of nothing", err, connect.CodeNotFound)

	// An asset that only the published version has is in use.
	page = c.mustSave(c.writer, page, obj{"cover": nil, "files": []any{}}, nil)
	wantReason(t, "published only", deleteAsset(c.editor, one), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	wantReason(t, "published list only", deleteAsset(c.editor, doc), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)

	// A hidden field keeps its files.
	c.alter("page", func(typ *cmsyv1.ContentType) {
		for _, f := range typ.Fields {
			if f.GetName() == "cover" || f.GetName() == "files" {
				f.Hidden = true
			}
		}
	})
	wantReason(t, "hidden single", deleteAsset(c.editor, one), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	wantReason(t, "hidden list", deleteAsset(c.editor, doc), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	equal(t, "related without hidden fields", relatedIDs(c.get(page.GetId())), sorted(two, three))

	// A kind that the field does not accept any more.
	c.alter("page", func(typ *cmsyv1.ContentType) {
		for _, f := range typ.Fields {
			if f.GetName() == "poster" {
				f.GetMedia().Kinds = []cmsyv1.AssetKind{cmsyv1.AssetKind_ASSET_KIND_VIDEO}
			}
		}
	})
	page = c.get(page.GetId())
	_, err = c.publish(c.editor, page, "sr")
	wantFieldError(t, "removed kind", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_ASSET_KIND, three)

	// Multiple cannot change.
	next := c.clone("page")
	for _, f := range next.Fields {
		if f.GetName() == "poster" {
			f.GetMedia().Multiple = true
		}
	}
	_, err = change(t, c.admin.browser, &cmsyv1.TypeChange{Type: next})
	wantCode(t, "multiple", err, connect.CodeFailedPrecondition)

	// The files of a deleted entry are free.
	_, err = c.editor.entries.DeleteEntry(ctx, &cmsyv1.DeleteEntryRequest{
		Id: page.GetId(), Revision: page.GetRevision(),
	})
	if err != nil {
		// A published entry is taken from the website first.
		page = c.unpublish(page)
		_, err = c.editor.entries.DeleteEntry(ctx, &cmsyv1.DeleteEntryRequest{
			Id: page.GetId(), Revision: page.GetRevision(),
		})
		must(t, err)
	}
	for _, id := range []string{one, two, three, clip, doc} {
		must(t, deleteAsset(c.editor, id))
	}
	_, err = c.editor.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: one})
	wantCode(t, "deleted", err, connect.CodeNotFound)
	wantCode(t, "deleted again", deleteAsset(c.editor, one), connect.CodeNotFound)
}

// The entries of a deleted type stay for a time. They keep their assets until
// they are removed, and a deleted field frees them.
func TestMediaDeletedTypeAndField(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	c.makeType("page", textField("title"), mediaField("cover", false), mediaField("files", true))
	c.makeType("post", textField("title"), mediaField("cover", false), mediaField("files", true))
	cover := c.writer.upload(t, "a.txt", []byte("a")).GetId()
	file := c.writer.upload(t, "b.txt", []byte("b")).GetId()
	other := c.writer.upload(t, "c.txt", []byte("c")).GetId()
	c.mustCreate("page", obj{"title": "A", "cover": cover, "files": []any{file}}, nil)
	c.mustCreate("post", obj{"title": "B", "cover": other}, nil)

	// The deletion of a field removes its values.
	cover2 := c.fieldID("post", "cover")
	next := c.alter("post", func(typ *cmsyv1.ContentType) {
		for _, f := range typ.Fields {
			f.Hidden = f.GetName() == "cover"
		}
	})
	wantReason(t, "hidden field", deleteAsset(c.editor, other), cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE)
	next = c.clone(next.GetName())
	next.Fields = slices.DeleteFunc(next.Fields, func(f *cmsyv1.Field) bool { return f.GetName() == "cover" })
	_, err := change(t, c.admin.browser, &cmsyv1.TypeChange{Type: next, DeleteFieldIds: []string{cover2}})
	must(t, err)
	must(t, deleteAsset(c.editor, other))

	id := c.types["page"].GetId()
	c.alter("page", func(typ *cmsyv1.ContentType) { typ.Hidden = true })
	_, err = c.admin.schema.DeleteContentType(ctx, &cmsyv1.DeleteContentTypeRequest{TypeId: id, ConfirmName: "page"})
	must(t, err)
	c.app.runJob(t, "cmsy.daily")
	must(t, deleteAsset(c.editor, cover))
	must(t, deleteAsset(c.editor, file))
}

// The deletion of an asset and a new use of it can come at the same time. Only
// one of them works.
func TestMediaDeleteAgainstUse(t *testing.T) {
	c := newCMS(t)
	c.makeType("page", textField("title"), mediaField("cover", false), mediaField("files", true))
	var deleted, used int
	for i := range 24 {
		id := c.writer.upload(t, "a.txt", []byte("a")).GetId()
		values := obj{"title": fmt.Sprint(i), "cover": id}
		if i%2 == 1 {
			values = obj{"title": fmt.Sprint(i), "files": []any{id}}
		}
		data := c.version("page", values, nil)
		typeID := c.types["page"].GetId()
		var createErr, deleteErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, createErr = c.writer.entries.CreateEntry(context.Background(),
				&cmsyv1.CreateEntryRequest{TypeId: typeID, Values: data})
		})
		wg.Go(func() { deleteErr = deleteAsset(c.editor, id) })
		wg.Wait()
		switch {
		case createErr == nil && reason(deleteErr) == cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE:
			used++
		case deleteErr == nil && reason(createErr) == cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID:
			deleted++
		default:
			t.Fatalf("create: %v, delete: %v", createErr, deleteErr)
		}
	}
	t.Logf("the deletion won %d times, the use %d times", deleted, used)
}

func TestMediaIsolation(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	a := c.app
	a.tenant(t, c.root, "b")
	other := a.member(t, c.root, "b", cmsyv1.Role_ROLE_ADMIN)
	secret := c.writer.upload(t, "secret-name.png", testfiles.PNG(t, testfiles.Noise(10, 10)))
	id := secret.GetId()
	_, err := c.editor.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{
		Id: id, Revision: secret.GetRevision(), AltTexts: []*cmsyv1.AltText{{Locale: "en", Text: "secret-text"}},
	})
	must(t, err)

	calls := map[string]func() error{
		"get": func() error {
			_, err := other.assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: id})
			return err
		},
		"update": func() error {
			_, err := other.assets.UpdateAsset(ctx, &cmsyv1.UpdateAssetRequest{Id: id, Revision: 2})
			return err
		},
		"delete": func() error { return deleteAsset(other, id) },
		"uses": func() error {
			_, err := other.assets.ListAssetUses(ctx, &cmsyv1.ListAssetUsesRequest{Id: id})
			return err
		},
	}
	for name, call := range calls {
		wantCode(t, name, call(), connect.CodeNotFound)
	}
	for _, in := range []*cmsyv1.ListAssetsRequest{{}, {Search: "secret"}, {Unused: true}} {
		list, err := other.assets.ListAssets(ctx, in)
		must(t, err)
		equal(t, "list", len(list.GetAssets()), 0)
	}
	// The session of one tenant does not work on another.
	_, err = c.editor.on("b").assets.ListAssets(ctx, &cmsyv1.ListAssetsRequest{})
	wantCode(t, "other tenant", err, connect.CodeUnauthenticated)
	_, err = other.on("a").assets.GetAsset(ctx, &cmsyv1.GetAssetRequest{Id: id})
	wantCode(t, "other tenant", err, connect.CodeUnauthenticated)

	res := other.send(t, "b", id, "x.png", strings.NewReader("\x89PNG\r\n\x1a\n"))
	if res.status != 404 || res.answer.GetError() != cmsyv1.UploadError_UPLOAD_ERROR_NOT_FOUND {
		t.Errorf("replace: %d %v", res.status, res.answer)
	}
	res = other.send(t, "a", id, "x.png", strings.NewReader("\x89PNG\r\n\x1a\n"))
	equal(t, "replace in the other tenant", res.status, 401)

	// An entry of one tenant cannot use an asset of another.
	admin := &cms{
		t: t, app: a, root: c.root, writer: other, editor: other, admin: other,
		types: map[string]*cmsyv1.ContentType{},
	}
	admin.makeType("page", textField("title"), mediaField("cover", false), mediaField("files", true))
	_, err = admin.create(other, "page", obj{"title": "x", "cover": id}, nil)
	wantFieldError(t, "use", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET, id)
	_, err = admin.create(other, "page", obj{"title": "x", "files": []any{id}}, nil)
	wantFieldError(t, "use in a list", err, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TARGET, id)

	// The address of one tenant does not give the file of another.
	keys := a.strings(t, "SELECT key FROM platform.tenants ORDER BY slug")
	equal(t, "own", a.get(t, secret.GetUrl()).status, 200)
	swapped := strings.Replace(secret.GetUrl(), keys[0], keys[1], 1)
	for _, path := range []string{swapped, swapped + "?w=320"} {
		equal(t, path, a.get(t, path).status, 404)
	}
	// The file did not change.
	equal(t, "version", c.asset(id).GetVersion(), int32(1))
}
