//go:build integration

// Helpers for the tests of entries.
package server

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// obj are values of a request by field name, not by field ID.
type obj = map[string]any

// cms is one tenant with a writer, an editor and an admin. The languages are
// "en" (the default) and "sr".
type cms struct {
	t                     *testing.T
	app                   *app
	root                  *browser
	writer, editor, admin member
	types                 map[string]*cmsyv1.ContentType
}

func newCMS(t *testing.T, configure ...func(*config.Config)) *cms {
	t.Helper()
	a := newApp(t, configure...)
	root := a.admin(t)
	a.tenant(t, root, "a")
	c := &cms{
		t: t, app: a, root: root,
		writer: a.member(t, root, "a", cmsyv1.Role_ROLE_WRITER),
		editor: a.member(t, root, "a", cmsyv1.Role_ROLE_EDITOR),
		admin:  a.member(t, root, "a", cmsyv1.Role_ROLE_ADMIN),
		types:  map[string]*cmsyv1.ContentType{},
	}
	_, err := c.editor.locales.AddLocale(context.Background(), &cmsyv1.AddLocaleRequest{Code: "sr", Name: "Srpski"})
	must(t, err)
	return c
}

type fieldOption func(*cmsyv1.Field)

func translated(f *cmsyv1.Field) { f.Translated = true }
func required(f *cmsyv1.Field)   { f.Required = true }

func textField(name string, options ...fieldOption) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{}}}, options)
}

func newField(name string, f *cmsyv1.Field, options []fieldOption) *cmsyv1.Field {
	f.Name, f.Label = name, "The "+name
	for _, o := range options {
		o(f)
	}
	return f
}

func relationField(name, target string, many bool, options ...fieldOption) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Relation{
		Relation: &cmsyv1.RelationSettings{TargetTypeId: target, Multiple: many},
	}}, options)
}

func unique(f *cmsyv1.Field) { f.GetText().Unique = true }

// makeType makes a collection. The title field is the field "title".
func (c *cms) makeType(name string, fields ...*cmsyv1.Field) *cmsyv1.ContentType {
	c.t.Helper()
	return c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION, name, fields...)
}

func (c *cms) makeTypeOf(
	kind cmsyv1.ContentTypeKind, name string, fields ...*cmsyv1.Field,
) *cmsyv1.ContentType {
	c.t.Helper()
	in := &cmsyv1.ContentType{Name: name, Label: name, Kind: kind, Fields: fields}
	for _, f := range fields {
		if f.GetName() == "title" {
			in.TitleField = "title"
		}
	}
	out, err := change(c.t, c.admin.browser, &cmsyv1.TypeChange{Type: in})
	must(c.t, err)
	c.types[name] = out
	return out
}

// alter changes a type as the admin does it.
func (c *cms) alter(name string, fn func(t *cmsyv1.ContentType)) *cmsyv1.ContentType {
	c.t.Helper()
	next := c.clone(name)
	fn(next)
	out, err := change(c.t, c.admin.browser, &cmsyv1.TypeChange{Type: next})
	must(c.t, err)
	delete(c.types, name)
	c.types[out.GetName()] = out
	return out
}

func (c *cms) clone(name string) *cmsyv1.ContentType {
	c.t.Helper()
	res, err := c.admin.schema.ListContentTypes(context.Background(), &cmsyv1.ListContentTypesRequest{})
	must(c.t, err)
	for _, t := range res.GetTypes() {
		if t.GetName() == name {
			return t
		}
	}
	c.t.Fatalf("there is no type %s", name)
	return nil
}

func (c *cms) field(typ, name string) *cmsyv1.Field {
	c.t.Helper()
	for _, f := range c.types[typ].GetFields() {
		if f.GetName() == name {
			return f
		}
	}
	c.t.Fatalf("the type %s has no field %s", typ, name)
	return nil
}

func (c *cms) fieldID(typ, name string) string { return c.field(typ, name).GetId() }

// data changes the names of fields into IDs.
func (c *cms) data(typ string, in obj) *structpb.Struct {
	c.t.Helper()
	out := obj{}
	for name, value := range in {
		out[c.fieldID(typ, name)] = value
	}
	s, err := structpb.NewStruct(out)
	must(c.t, err)
	return s
}

// version makes the values of a request. languages has the values of each
// language.
func (c *cms) version(typ string, shared obj, languages map[string]obj) *cmsyv1.EntryVersion {
	c.t.Helper()
	out := &cmsyv1.EntryVersion{Shared: c.data(typ, shared)}
	for code, v := range languages {
		out.Locales = append(out.Locales, &cmsyv1.LocaleValues{Locale: code, Values: c.data(typ, v)})
	}
	return out
}

func (c *cms) create(b member, typ string, shared obj, languages map[string]obj) (*cmsyv1.Entry, error) {
	c.t.Helper()
	res, err := b.entries.CreateEntry(context.Background(), &cmsyv1.CreateEntryRequest{
		TypeId: c.types[typ].GetId(), Values: c.version(typ, shared, languages),
	})
	return res.GetEntry(), err
}

func (c *cms) mustCreate(typ string, shared obj, languages map[string]obj) *cmsyv1.Entry {
	c.t.Helper()
	e, err := c.create(c.writer, typ, shared, languages)
	must(c.t, err)
	return e
}

func (c *cms) typeName(id string) string {
	c.t.Helper()
	for name, t := range c.types {
		if t.GetId() == id {
			return name
		}
	}
	c.t.Fatalf("there is no type with the ID %s", id)
	return ""
}

func (c *cms) save(
	b member, e *cmsyv1.Entry, shared obj, languages map[string]obj, remove ...string,
) (*cmsyv1.Entry, error) {
	c.t.Helper()
	res, err := b.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(), RemoveLocales: remove,
		Changes: c.version(c.typeName(e.GetTypeId()), shared, languages),
	})
	return res.GetEntry(), err
}

func (c *cms) mustSave(
	b member, e *cmsyv1.Entry, shared obj, languages map[string]obj, remove ...string,
) *cmsyv1.Entry {
	c.t.Helper()
	out, err := c.save(b, e, shared, languages, remove...)
	must(c.t, err)
	return out
}

func (c *cms) get(id string) *cmsyv1.Entry {
	c.t.Helper()
	res, err := c.writer.entries.GetEntry(context.Background(), &cmsyv1.GetEntryRequest{
		Entry: &cmsyv1.GetEntryRequest_Id{Id: id},
	})
	must(c.t, err)
	return res.GetEntry()
}

func (c *cms) publish(b member, e *cmsyv1.Entry, locales ...string) (*cmsyv1.Entry, error) {
	res, err := b.entries.PublishEntry(context.Background(), &cmsyv1.PublishEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(), Locales: locales,
	})
	return res.GetEntry(), err
}

func (c *cms) mustPublish(e *cmsyv1.Entry, locales ...string) *cmsyv1.Entry {
	c.t.Helper()
	out, err := c.publish(c.editor, e, locales...)
	if err != nil {
		c.t.Fatal(err, detail(err).GetFieldErrors())
	}
	return out
}

// unpublish takes the languages from the website. Without languages it takes all
// that the version of e has, as the dialog of the web app does.
func (c *cms) unpublish(e *cmsyv1.Entry, locales ...string) *cmsyv1.Entry {
	c.t.Helper()
	if len(locales) == 0 {
		for _, l := range e.GetPublished().GetLocales() {
			locales = append(locales, l.GetLocale())
		}
	}
	res, err := c.editor.entries.UnpublishEntry(context.Background(), &cmsyv1.UnpublishEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(), Locales: locales,
	})
	must(c.t, err)
	return res.GetEntry()
}

func (c *cms) ready(b member, e *cmsyv1.Entry, mark bool) *cmsyv1.Entry {
	c.t.Helper()
	res, err := b.entries.SetReady(context.Background(), &cmsyv1.SetReadyRequest{
		Id: e.GetId(), Revision: e.GetRevision(), Ready: mark,
	})
	must(c.t, err)
	return res.GetEntry()
}

func (c *cms) sendBack(e *cmsyv1.Entry, note string) (*cmsyv1.Entry, error) {
	res, err := c.editor.entries.SendBack(context.Background(), &cmsyv1.SendBackRequest{
		Id: e.GetId(), Revision: e.GetRevision(), Note: note,
	})
	return res.GetEntry(), err
}

func (c *cms) remove(b member, e *cmsyv1.Entry) error {
	_, err := b.entries.DeleteEntry(context.Background(), &cmsyv1.DeleteEntryRequest{
		Id: e.GetId(), Revision: e.GetRevision(), Published: e.GetPublished() != nil,
	})
	return err
}

func (c *cms) list(req *cmsyv1.ListEntriesRequest) *cmsyv1.ListEntriesResponse {
	c.t.Helper()
	res, err := c.writer.entries.ListEntries(context.Background(), req)
	must(c.t, err)
	return res
}

// shared gives the shared values of a version by field name.
func (c *cms) named(typeID string, s *structpb.Struct) obj {
	c.t.Helper()
	out := obj{}
	t := c.types[c.typeName(typeID)]
	for id, value := range s.AsMap() {
		name := id
		for _, f := range t.GetFields() {
			if f.GetId() == id {
				name = f.GetName()
			}
		}
		out[name] = value
	}
	return out
}

// values gives all values of a version: the shared values under "", and each
// language under its code. nil is a version that does not exist.
func (c *cms) values(e *cmsyv1.Entry, v *cmsyv1.EntryVersion) map[string]obj {
	c.t.Helper()
	if v == nil {
		return nil
	}
	out := map[string]obj{"": c.named(e.GetTypeId(), v.GetShared())}
	for _, l := range v.GetLocales() {
		out[l.GetLocale()] = c.named(e.GetTypeId(), l.GetValues())
	}
	return out
}

// problems gives the field errors as "field locale KIND limit".
func (c *cms) problems(typ string, errs []*cmsyv1.FieldError) []string {
	c.t.Helper()
	var out []string
	for _, e := range errs {
		name := e.GetFieldId()
		for _, f := range c.types[typ].GetFields() {
			if f.GetId() == e.GetFieldId() {
				name = f.GetName()
			}
		}
		kind := strings.TrimPrefix(e.GetKind().String(), "FIELD_ERROR_KIND_")
		out = append(out, strings.Join(strings.Fields(name+" "+e.GetLocale()+" "+kind+" "+e.GetLimit()), " "))
	}
	return out
}
