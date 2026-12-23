//go:build integration

package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// everyKind makes the type "every" with one field of each kind, and the type
// "author" for its relations.
func everyKind(c *cms) {
	author := c.makeType("author", textField("title")).GetId()
	options := &cmsyv1.SelectSettings{Options: []*cmsyv1.SelectOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}}
	many := &cmsyv1.SelectSettings{Options: options.Options, Multiple: true}
	low := int64(-9223372036854775808)
	kind := func(name string, f *cmsyv1.Field, o ...fieldOption) *cmsyv1.Field { return newField(name, f, o) }
	c.makeType("every",
		textField("title"),
		kind("long", &cmsyv1.Field{Settings: &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}}}, translated),
		kind("slug", &cmsyv1.Field{Settings: &cmsyv1.Field_Slug{Slug: &cmsyv1.SlugSettings{SourceField: "title"}}}),
		kind("rich", &cmsyv1.Field{Settings: &cmsyv1.Field_RichText{RichText: &cmsyv1.RichTextSettings{}}}, translated),
		kind("count", &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{Min: &low}}}),
		kind("price", &cmsyv1.Field{Settings: &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{}}}),
		kind("flag", &cmsyv1.Field{Settings: &cmsyv1.Field_Boolean{Boolean: &cmsyv1.BooleanSettings{}}}),
		kind("day", &cmsyv1.Field{Settings: &cmsyv1.Field_Date{Date: &cmsyv1.DateSettings{}}}),
		kind("moment", &cmsyv1.Field{Settings: &cmsyv1.Field_DateTime{DateTime: &cmsyv1.DateTimeSettings{}}}),
		kind("choice", &cmsyv1.Field{Settings: &cmsyv1.Field_Select{Select: options}}),
		kind("choices", &cmsyv1.Field{Settings: &cmsyv1.Field_Select{Select: many}}),
		relationField("owner", author, false),
		relationField("others", author, true, translated),
	)
}

// rich is a document with one paragraph.
func rich(text string, marks ...any) obj {
	node := obj{"type": "text", "text": text}
	if len(marks) > 0 {
		node["marks"] = marks
	}
	return obj{"type": "doc", "content": []any{obj{"type": "paragraph", "content": []any{node}}}}
}

// Each kind of value comes back as it was written, also after publishing.
func TestEntryValuesRoundTrip(t *testing.T) {
	c := newCMS(t)
	everyKind(c)
	ana := c.mustCreate("author", obj{"title": "Ana"}, nil).GetId()

	long := strings.Repeat("ш", 100_000)
	cases := []struct{ shared, en, want, wantEN obj }{{
		shared: obj{
			"title": "Emoji \U0001F469\u200d\U0001F4BB \" ' ; -- \\ %_ $1 @p0", "slug": "a-1",
			"count": "9223372036854775807", "price": "123456789012345678901234567890.123456789012345678901234567890",
			"flag": false, "day": "0001-01-01", "moment": "1969-12-31T23:59:59.123456789+02:00",
			"choice": "a", "choices": []any{"b", "a"}, "owner": strings.ToUpper(ana),
		},
		en: obj{"long": long, "rich": rich("<script>&amp;", obj{"type": "bold"}), "others": []any{ana}},
		want: obj{
			"title": "Emoji \U0001F469\u200d\U0001F4BB \" ' ; -- \\ %_ $1 @p0", "slug": "a-1",
			"count": "9223372036854775807", "price": "123456789012345678901234567890.123456789012345678901234567890",
			"flag": false, "day": "0001-01-01", "moment": "1969-12-31T21:59:59.123456Z",
			"choice": "a", "choices": []any{"b", "a"}, "owner": ana,
		},
		wantEN: obj{"long": long, "rich": rich("<script>&amp;", obj{"type": "bold"}), "others": []any{ana}},
	}, {
		shared: obj{
			"count": "-9223372036854775808", "price": "-0.000", "flag": true, "day": "1969-07-20",
			"moment": "9999-12-31T23:59:59Z", "title": strings.Repeat("\U0001F600", 500),
		},
		en: obj{"rich": obj{"type": "doc", "content": []any{obj{"type": "paragraph"}}}, "long": "a\nb\t "},
		want: obj{
			"count": "-9223372036854775808", "price": "0.000", "flag": true, "day": "1969-07-20",
			"moment": "9999-12-31T23:59:59Z", "title": strings.Repeat("\U0001F600", 500),
		},
		wantEN: obj{"long": "a\nb\t "},
	}, {
		// Empty text and empty lists are no value.
		shared: obj{"title": "", "choices": []any{}, "price": "1.50", "count": "007", "owner": ""},
		en:     obj{"long": "", "others": []any{}, "rich": nil},
		want:   obj{"price": "1.50", "count": "7"},
		wantEN: obj{},
	}}
	for _, x := range cases {
		e := c.mustCreate("every", x.shared, map[string]obj{"en": x.en})
		want := map[string]obj{"": x.want, "en": x.wantEN}
		equal(t, "draft", c.values(e, e.GetDraft()), want)
		e = c.mustPublish(e, "en")
		equal(t, "published", c.values(e, e.GetPublished()), want)
		equal(t, "status", e.GetStatus(), statusPublished)
		// Writing the same values again changes nothing.
		again := c.mustSave(c.writer, e, x.want, map[string]obj{"en": x.wantEN})
		equal(t, "revision", again.GetRevision(), e.GetRevision())
		// null removes each value.
		empty := func(in obj) obj {
			out := obj{}
			for name := range in {
				out[name] = nil
			}
			return out
		}
		e = c.mustSave(c.writer, e, empty(x.want), map[string]obj{"en": empty(x.wantEN)})
		equal(t, "draft", c.values(e, e.GetDraft()), map[string]obj{"": {}, "en": {}})
		if len(x.want) > 0 {
			equal(t, "status", e.GetStatus(), statusChanged)
		}
		must(t, c.remove(c.editor, e))
	}

	// A draft keeps an option that the field does not have. Publishing refuses it.
	e := c.mustCreate("every", obj{"choice": "removed"}, map[string]obj{"en": {}})
	_, err := c.publish(c.editor, e, "en")
	equal(t, "field errors", c.problems("every", detail(err).GetFieldErrors()), []string{"choice OPTION"})

	// Values without the form of their fields.
	e = c.mustCreate("every", nil, map[string]obj{"en": {}})
	for name, value := range map[string]any{
		"title": "a\x00b", "slug": "No Slug", "count": "9223372036854775808", "price": "1e5",
		"flag": "true", "day": "2026-02-30", "moment": "2026-01-01 10:00:00", "choice": []any{"a"},
		"choices": []any{"a", "a"}, "owner": 5.0,
	} {
		_, err := c.save(c.writer, e, obj{name: value}, nil)
		wantReason(t, name, err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
		equal(t, "field errors", c.problems("every", detail(err).GetFieldErrors()), []string{name + " INVALID"})
	}
	for name, value := range map[string]any{
		"title": strings.Repeat("a", 501), "slug": strings.Repeat("a", 201),
	} {
		_, err := c.save(c.writer, e, obj{name: value}, nil)
		wantReason(t, name, err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
		equal(t, "kind", detail(err).GetFieldErrors()[0].GetKind(), cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TOO_LONG)
	}
	for name, value := range map[string]any{
		"day": "0000-01-01", "moment": "0001-01-01T00:00:00+01:00", "count": "1.0",
		"rich": rich("x", obj{"type": "link", "attrs": obj{"href": "javascript:alert(1)"}}),
		"long": long + "a",
	} {
		shared, en := obj{}, obj{}
		if name == "rich" || name == "long" {
			en[name] = value
		} else {
			shared[name] = value
		}
		_, err := c.save(c.writer, e, shared, map[string]obj{"en": en})
		wantReason(t, name, err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
	}
	equal(t, "revision", c.get(e.GetId()).GetRevision(), int64(1))

	// A field that the type does not have, or in the wrong place.
	data := c.data("every", obj{"title": "x"})
	for _, changes := range []*cmsyv1.EntryVersion{
		{Locales: []*cmsyv1.LocaleValues{{Locale: "en", Values: data}}},
		{Shared: c.data("every", obj{"long": "x"})},
		{Shared: c.data("author", obj{"title": "x"})},
		{Locales: []*cmsyv1.LocaleValues{{Locale: "de"}}},
	} {
		_, err := c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
			Id: e.GetId(), Revision: 1, Changes: changes,
		})
		wantCode(t, "code", err, connect.CodeAborted)
		wantReason(t, "reason", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)
	}
}

// The rules of the fields are checked when the entry is published.
func TestEntryPublishRules(t *testing.T) {
	c := newCMS(t)
	low, high := int64(-5), int64(5)
	options := []*cmsyv1.SelectOption{{Value: "a", Label: "A"}}
	c.makeType("rules",
		newField("name", &cmsyv1.Field{Settings: &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{
			MaxLength: 3, Pattern: "a+|b",
		}}}, nil),
		newField("mail", &cmsyv1.Field{Settings: &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{
			Format: cmsyv1.TextFormat_TEXT_FORMAT_EMAIL,
		}}}, nil),
		newField("site", &cmsyv1.Field{Settings: &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{
			Format: cmsyv1.TextFormat_TEXT_FORMAT_URL,
		}}}, nil),
		newField("long", &cmsyv1.Field{Settings: &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{
			MaxLength: 2,
		}}}, nil),
		newField("count", &cmsyv1.Field{Settings: &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{
			Min: &low, Max: &high,
		}}}, nil),
		newField("price", &cmsyv1.Field{Settings: &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{
			Min: "0.05", Max: "100.00",
		}}}, nil),
		newField("tags", &cmsyv1.Field{Settings: &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{
			Options: options, Multiple: true,
		}}}, nil),
	)
	for _, x := range []struct {
		values obj
		want   []string
	}{
		{obj{"name": "abab"}, []string{"name TOO_LONG 3"}},
		// The pattern is for the full value.
		{obj{"name": "ab"}, []string{"name PATTERN"}},
		{obj{"mail": "Ana <ana@example.com>"}, []string{"mail EMAIL"}},
		{obj{"site": "javascript:alert(1)"}, []string{"site URL"}},
		{obj{"site": "https://exa mple.com"}, []string{"site URL"}},
		{obj{"long": "abc", "count": "-6"}, []string{"long TOO_LONG 2", "count TOO_SMALL -5"}},
		{obj{"count": "6", "price": "0.049"}, []string{"count TOO_LARGE 5", "price TOO_SMALL 0.05"}},
		{obj{"price": "100.001", "tags": []any{"a", "gone"}}, []string{"price TOO_LARGE 100.00", "tags OPTION"}},
		{obj{
			"name": "aaa", "mail": "ana@example.com", "site": "https://example.com/a?b=c", "long": "ab",
			"count": "5", "price": "100", "tags": []any{"a"},
		}, nil},
	} {
		e := c.mustCreate("rules", x.values, nil)
		res, err := c.writer.entries.CheckEntry(context.Background(), &cmsyv1.CheckEntryRequest{Id: e.GetId()})
		must(t, err)
		got := c.problems("rules", res.GetErrors())
		slices.Sort(got)
		slices.Sort(x.want)
		equal(t, "check", got, slices.Clip(x.want))
		_, err = c.publish(c.editor, e)
		if x.want == nil {
			must(t, err)
			continue
		}
		wantReason(t, "publish", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID)
		equal(t, "errors", len(detail(err).GetFieldErrors()), len(x.want))
	}
}

// Requests for one call of the entry service can be larger than other requests.
func TestEntryMessageSize(t *testing.T) {
	c := newCMS(t)
	c.makeType("big",
		newField("a", &cmsyv1.Field{Settings: &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}}},
			[]fieldOption{translated}))
	long := strings.Repeat("\U0001F600", 100_000)
	values := map[string]obj{"en": {"a": long}, "sr": {"a": long}}
	// 800 kB fits, and also more than 1 MB.
	e := c.mustCreate("big", nil, values)
	for _, code := range []string{"de", "fr", "it"} {
		_, err := c.editor.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: code, Name: code})
		must(t, err)
		values[code] = obj{"a": long}
	}
	e = c.mustSave(c.writer, e, nil, values)
	equal(t, "languages", len(e.GetDraft().GetLocales()), 5)
	for _, code := range []string{"es", "pt", "nl", "pl", "cs", "sk"} {
		_, err := c.editor.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: code, Name: code})
		must(t, err)
		values[code] = obj{"a": long}
	}
	_, err := c.save(c.writer, e, nil, values)
	wantCode(t, "over the limit", err, connect.CodeResourceExhausted)
}

// longFields are translated long texts. A full one has 400 kB.
func longFields(names ...string) []*cmsyv1.Field {
	var out []*cmsyv1.Field
	for _, name := range names {
		out = append(out, newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_LongText{
			LongText: &cmsyv1.LongTextSettings{},
		}}, []fieldOption{translated}))
	}
	return out
}

// A draft with all languages has at most 5 MB. A larger one can only become
// smaller.
func TestEntryDraftSize(t *testing.T) {
	c := newCMS(t)
	names := []string{"a", "b", "c", "d", "e", "f", "g"}
	// The field "note" is not translated at the start.
	c.makeType("big", append(longFields(names...), textField("title"), newField("note", &cmsyv1.Field{
		Settings: &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{}},
	}, nil))...)
	long := strings.Repeat("\U0001F600", 100_000)
	full := obj{}
	for _, name := range names {
		full[name] = long
	}
	// 2.8 MB and 400 kB.
	e := c.mustCreate("big", obj{"note": long}, map[string]obj{"en": full})
	_, err := c.save(c.writer, e, nil, map[string]obj{"sr": full})
	wantReason(t, "save over the limit", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE)
	equal(t, "revision", c.get(e.GetId()).GetRevision(), e.GetRevision())

	// 4.8 MB.
	e = c.mustSave(c.writer, e, nil, map[string]obj{"sr": {"a": long, "b": long, "c": long, "d": long}})
	// The change of the schema copies the note into each language: 5.2 MB.
	c.alter("big", func(t *cmsyv1.ContentType) {
		for _, f := range t.GetFields() {
			if f.GetName() == "note" {
				f.Translated = true
			}
		}
	})
	e = c.get(e.GetId())
	_, err = c.save(c.writer, e, obj{"title": "more"}, nil)
	wantReason(t, "make a large entry larger", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE)
	// Smaller, but still too large.
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"a": "short"}})
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"note": nil}})
	_, err = c.save(c.writer, e, nil, map[string]obj{"en": {"a": long}})
	equal(t, "under the limit again", err, nil)
}

// A draft has at most 5,000 links.
func TestEntryDraftLinks(t *testing.T) {
	c := newCMS(t)
	author := c.makeType("author", textField("title")).GetId()
	var fields []*cmsyv1.Field
	for i := range 26 {
		fields = append(fields, relationField(fmt.Sprintf("r%d", i), author, true, translated))
	}
	c.makeType("page", fields...)
	var ids []any
	for range 100 {
		ids = append(ids, c.mustCreate("author", obj{"title": "x"}, nil).GetId())
	}
	links := obj{}
	for i := range 25 {
		links[fmt.Sprintf("r%d", i)] = ids
	}
	// 5,000 links.
	e := c.mustCreate("page", nil, map[string]obj{"en": links, "sr": links})
	_, err := c.save(c.writer, e, nil, map[string]obj{"en": {"r25": ids[:1]}})
	wantReason(t, "too many links", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE)
	// One link less in one field, so that another field can have one.
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"r0": ids[1:], "r25": ids[:1]}})
	all := obj{"r25": ids}
	for name, value := range links {
		all[name] = value
	}
	_, err = c.create(c.writer, "page", nil, map[string]obj{"en": all, "sr": links})
	wantReason(t, "create with too many links", err, cmsyv1.ErrorReason_ERROR_REASON_ENTRY_TOO_LARGE)
	// Only a change of the order counts as a change.
	reversed := slices.Clone(ids)
	slices.Reverse(reversed)
	same := c.mustSave(c.writer, e, nil, map[string]obj{"en": {"r1": ids}})
	equal(t, "revision without a change", same.GetRevision(), e.GetRevision())
	e = c.mustSave(c.writer, e, nil, map[string]obj{"en": {"r1": reversed}})
	equal(t, "revision", e.GetRevision(), same.GetRevision()+1)
}
