//go:build integration

// The status of entries after a hidden part is shown again.
package server

import (
	"context"
	"testing"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// A publication while a part is hidden does not copy its draft value. When the
// part is shown again, the status says that the website has another value. The
// entry itself does not change.
func TestStatusAfterShow(t *testing.T) {
	ctx := context.Background()
	c := newCMS(t)
	c.makeType("author", textField("title"))
	author := c.types["author"].GetId()
	card := c.makeBlockType("card", textField("title"), textField("sub"))
	section := c.makeBlockType("section", textField("title"),
		blocksField("cards", []*cmsyv1.ContentType{card}))
	c.makeType("page", textField("title"), textField("note"), richField("body"),
		relationField("one", author, false), relationField("many", author, true),
		mediaField("files", true), textField("local", translated),
		mediaField("localfiles", true, translated),
		blocksField("blocks", []*cmsyv1.ContentType{section, card}),
		blocksField("localblocks", []*cmsyv1.ContentType{card}, translated))
	var authors, pics []string
	for i := range 2 {
		authors = append(authors, c.mustCreate("author", obj{"title": "a"}, nil).GetId())
		pics = append(pics, c.png(10+i))
	}

	// The values of one version of the page, all with the variant i.
	values := func(i int, blocks []any) (obj, map[string]obj) {
		text := []string{"a", "b"}[i]
		return obj{
			"title": "t", "note": text, "body": picture(pics[i]), "one": authors[i],
			"many": []any{authors[i]}, "files": []any{pics[i]}, "blocks": blocks,
		}, map[string]obj{
			"en": {"local": "en"},
			"sr": {"local": text, "localfiles": []any{pics[i]}},
		}
	}
	nested := c.block("card", obj{"title": "nested", "sub": "a"})
	blocks := []any{
		c.block("section", obj{"title": "s", "cards": []any{nested}}),
		c.block("card", obj{"title": "top", "sub": "a"}),
	}
	localBlocks := []any{c.block("card", obj{"title": "sr", "sub": "a"})}

	hideField := func(typ, name string) func(bool) {
		return func(hidden bool) { c.setFieldHidden(typ, name, hidden) }
	}
	hideType := func(name string) func(bool) {
		return func(hidden bool) {
			c.alter(name, func(t *cmsyv1.ContentType) { t.Hidden = hidden })
		}
	}
	hideLocale := func(hidden bool) {
		_, err := c.editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{Code: "sr", Hidden: new(hidden)})
		must(t, err)
	}

	type change = func(e *cmsyv1.Entry) *cmsyv1.Entry
	save := func(shared obj, languages map[string]obj) change {
		return func(e *cmsyv1.Entry) *cmsyv1.Entry { return c.mustSave(c.writer, e, shared, languages) }
	}
	// sub changes the value of one card.
	sub := func(field, locale string, pick func(list []any) any) change {
		return func(e *cmsyv1.Entry) *cmsyv1.Entry {
			value := list(c.value(e, e.GetDraft(), locale, field))
			pick(value).(map[string]any)["data"].(map[string]any)[c.fieldID("card", "sub")] = "b"
			if locale == "" {
				return c.mustSave(c.writer, e, obj{field: value}, nil)
			}
			return c.mustSave(c.writer, e, nil, map[string]obj{locale: {field: value}})
		}
	}
	top := sub("blocks", "", func(v []any) any { return v[1] })
	inner := sub("blocks", "", func(v []any) any { return list(c.cards(v[0], "section"))[0] })
	inSR := sub("localblocks", "sr", func(v []any) any { return v[0] })

	shared2, local2 := values(1, nil)
	delete(shared2, "blocks")
	one := func(name string) change { return save(obj{name: shared2[name]}, nil) }
	sr := func(name string) change { return save(nil, map[string]obj{"sr": {name: local2["sr"][name]}}) }

	parts := []struct {
		name string
		hide func(bool)
		edit change
		// pruned means that the published version does not keep the values of
		// the hidden part, so the status changes also without an edit.
		pruned bool
	}{
		{name: "a text field", hide: hideField("page", "note"), edit: one("note")},
		{name: "a rich text", hide: hideField("page", "body"), edit: one("body")},
		{name: "a relation", hide: hideField("page", "one"), edit: one("one")},
		{name: "a relation with many targets", hide: hideField("page", "many"), edit: one("many")},
		{name: "a media field with many files", hide: hideField("page", "files"), edit: one("files")},
		{name: "a translated field", hide: hideField("page", "local"), edit: sr("local")},
		{name: "a translated media field", hide: hideField("page", "localfiles"), edit: sr("localfiles")},
		{name: "a blocks field", hide: hideField("page", "blocks"), edit: top},
		{name: "a translated blocks field", hide: hideField("page", "localblocks"), edit: inSR},
		{name: "a field of a block", hide: hideField("card", "sub"), edit: top, pruned: true},
		{name: "a field of an inner block", hide: hideField("card", "sub"), edit: inner, pruned: true},
		{name: "a field of a translated block", hide: hideField("card", "sub"), edit: inSR, pruned: true},
		{name: "a blocks field of a block", hide: hideField("section", "cards"), edit: inner, pruned: true},
		{name: "a block type", hide: hideType("card"), edit: top, pruned: true},
		{name: "a language", hide: hideLocale, edit: sr("local")},
		{name: "a language with a media field", hide: hideLocale, edit: sr("localfiles")},
		{name: "a language with blocks", hide: hideLocale, edit: inSR},
	}
	for _, part := range parts {
		for _, edit := range []bool{true, false} {
			shared, languages := values(0, blocks)
			languages["sr"]["localblocks"] = localBlocks
			e := c.mustCreate("page", shared, languages)
			e = c.mustPublish(e, "en", "sr")
			publish := func() {
				codes := []string{"en", "sr"}
				if c.localeHidden("sr") {
					codes = codes[:1]
				}
				e = c.mustPublish(c.get(e.GetId()), codes...)
				equal(t, part.name+": published", e.GetStatus(), statusPublished)
			}
			step := part.name
			want := statusPublished
			if edit {
				step += ", changed"
				e = part.edit(e)
				equal(t, step, e.GetStatus(), statusChanged)
				want = statusChanged
			}
			if part.pruned {
				want = statusChanged
			}
			// Hidden and shown without a publication: nothing to publish but
			// the edit.
			before := e.GetStatus()
			part.hide(true)
			part.hide(false)
			equal(t, step+": shown without a publication", c.get(e.GetId()).GetStatus(), before)
			part.hide(true)
			publish()
			part.hide(false)
			got := c.get(e.GetId())
			equal(t, step+": shown", got.GetStatus(), want)
			equal(t, step+": revision", got.GetRevision(), e.GetRevision())
			equal(t, step+": updated", got.GetUpdatedAt().AsTime(), e.GetUpdatedAt().AsTime())
			equal(t, step+": user", got.GetUpdatedByName(), e.GetUpdatedByName())
			c.consistent(step)
		}
	}

	// A block type is shown while the content type is hidden: the status is
	// right when the content type is back.
	shared, languages := values(0, blocks)
	e := c.mustCreate("page", shared, languages)
	e = c.mustPublish(e, "en", "sr")
	hideType("card")(true)
	e = c.mustPublish(c.get(e.GetId()), "en", "sr")
	hideType("page")(true)
	hideType("card")(false)
	hideType("page")(false)
	equal(t, "in a hidden content type", c.get(e.GetId()).GetStatus(), statusChanged)
}

func (c *cms) localeHidden(code string) bool {
	c.t.Helper()
	res, err := c.editor.locales.ListLocales(context.Background(), &cmsyv1.ListLocalesRequest{})
	must(c.t, err)
	for _, l := range res.GetLocales() {
		if l.GetCode() == code {
			return l.GetHidden()
		}
	}
	return false
}
