//go:build integration

// Random saves, moves, publications and schema changes of entries with blocks.
// After each step the JSON, the rows of links and the status must agree.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/structpb"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

type blockModel struct {
	c       *cms
	r       *rand.Rand
	assets  []string
	authors []string
	// entries are the IDs of the pages.
	entries []string
	// hiddenLocale tells that "sr" is hidden. noLocale that it is deleted.
	hiddenLocale, noLocale bool
	counts                 map[string]int
	// old are the pages of clients that did not load again.
	old map[string]oldClient
}

// oldClient is a page and the types as a client loaded them.
type oldClient struct {
	entry *cmsyv1.Entry
	types map[string]*cmsyv1.ContentType
}

func (m *blockModel) chance(percent int) bool { return m.r.IntN(100) < percent }

func one[T any](m *blockModel, in []T) T { return in[m.r.IntN(len(in))] }

func (m *blockModel) types() map[string]*cmsyv1.ContentType {
	res, err := m.c.admin.schema.ListContentTypes(context.Background(), &cmsyv1.ListContentTypesRequest{})
	must(m.c.t, err)
	out := map[string]*cmsyv1.ContentType{}
	for _, t := range res.GetTypes() {
		out[t.GetId()] = t
	}
	maps.Copy(m.c.types, m.byName(out))
	return out
}

func (m *blockModel) byName(in map[string]*cmsyv1.ContentType) map[string]*cmsyv1.ContentType {
	out := map[string]*cmsyv1.ContentType{}
	for _, t := range in {
		out[t.GetName()] = t
	}
	return out
}

func (m *blockModel) field(typ, name string) *cmsyv1.Field {
	for _, f := range m.types()[m.c.types[typ].GetId()].GetFields() {
		if f.GetName() == name {
			return f
		}
	}
	return nil
}

// walkBlocks calls fn for each block of a value, on all levels.
func walkBlocks(value any, fn func(block map[string]any)) {
	items, _ := value.([]any)
	for _, item := range items {
		b, ok := item.(map[string]any)
		if !ok {
			continue
		}
		data, ok := b["data"].(map[string]any)
		if !ok {
			continue
		}
		fn(b)
		for _, v := range data {
			walkBlocks(v, fn)
		}
	}
}

// make makes a new value of a field. pool has stored blocks, each of which can
// be used one time.
func (m *blockModel) value(types map[string]*cmsyv1.ContentType, f *cmsyv1.Field, pool map[string]map[string]any) any {
	switch s := f.GetSettings().(type) {
	case *cmsyv1.Field_Text, *cmsyv1.Field_LongText:
		return one(m, []string{"a", "b", "c"})
	case *cmsyv1.Field_Integer:
		return one(m, []string{"1", "007", "-2"})
	case *cmsyv1.Field_Media:
		if s.Media.GetMultiple() {
			return []any{m.assets[0], m.assets[1]}
		}
		return one(m, m.assets)
	case *cmsyv1.Field_Relation:
		return one(m, m.authors)
	case *cmsyv1.Field_RichText:
		var ids []string
		for range 1 + m.r.IntN(2) {
			ids = append(ids, one(m, m.assets))
		}
		return picture(ids...)
	case *cmsyv1.Field_Blocks:
		out := []any{}
		for range m.r.IntN(3) + 1 {
			var accepted []string
			for _, id := range s.Blocks.GetBlockTypeIds() {
				if t, ok := types[id]; ok && !t.GetHidden() {
					accepted = append(accepted, id)
				}
			}
			// A stored block of an accepted type, as it is or with new values.
			ids := slices.Sorted(maps.Keys(pool))
			ids = slices.DeleteFunc(ids, func(id string) bool {
				return !slices.Contains(s.Blocks.GetBlockTypeIds(), pool[id]["type"].(string))
			})
			if len(ids) > 0 && m.chance(50) {
				id := one(m, ids)
				b := pool[id]
				delete(pool, id)
				data := maps.Clone(b["data"].(map[string]any))
				typ := types[b["type"].(string)]
				for _, inner := range typ.GetFields() {
					if !inner.GetHidden() && !typ.GetHidden() && m.chance(30) {
						data[inner.GetId()] = m.value(types, inner, pool)
					}
				}
				// An inner list of a block that stays can have a block that
				// the request has already.
				for key, v := range data {
					if list, ok := v.([]any); ok {
						data[key] = slices.DeleteFunc(slices.Clone(list), func(item any) bool {
							inner, ok := item.(map[string]any)
							if !ok {
								return false
							}
							_, free := pool[inner["id"].(string)]
							delete(pool, inner["id"].(string))
							return !free
						})
					}
				}
				out = append(out, map[string]any{"id": id, "type": b["type"], "data": data})
				continue
			}
			if len(accepted) == 0 {
				continue
			}
			t := types[one(m, accepted)]
			b := m.c.block(t.GetName(), nil)
			data := b["data"].(obj)
			for _, inner := range t.GetFields() {
				if !inner.GetHidden() && m.chance(75) {
					data[inner.GetId()] = m.value(types, inner, pool)
				}
			}
			out = append(out, map[string]any{"id": b["id"], "type": b["type"], "data": data})
		}
		return out
	default:
		return nil
	}
}

func (m *blockModel) get(id string) *cmsyv1.Entry { return m.c.get(id) }

// save writes new values of the blocks fields, with some of the stored blocks.
func (m *blockModel) save(step, id string) {
	types := m.types()
	e := m.get(id)
	page := m.c.types["page"]
	changes := &cmsyv1.EntryVersion{}
	shared := map[string]any{}
	locales := map[string]map[string]any{}
	for _, f := range page.GetFields() {
		if f.GetHidden() || f.GetName() == "title" || m.chance(30) {
			continue
		}
		codes := []string{""}
		if f.GetTranslated() {
			codes = []string{"en"}
			if !m.hiddenLocale && !m.noLocale {
				codes = append(codes, "sr")
			}
		}
		for _, code := range codes {
			current := e.GetDraft().GetShared().AsMap()
			for _, l := range e.GetDraft().GetLocales() {
				if l.GetLocale() == code {
					current = l.GetValues().AsMap()
				}
			}
			pool := map[string]map[string]any{}
			walkBlocks(current[f.GetId()], func(b map[string]any) { pool[b["id"].(string)] = b })
			value := m.value(types, f, pool)
			if m.chance(10) {
				value = nil
			}
			if code == "" {
				shared[f.GetId()] = value
				continue
			}
			if locales[code] == nil {
				locales[code] = map[string]any{}
			}
			locales[code][f.GetId()] = value
		}
	}
	var err error
	changes.Shared, err = structpb.NewStruct(shared)
	must(m.c.t, err)
	for _, code := range slices.Sorted(maps.Keys(locales)) {
		values, err := structpb.NewStruct(locales[code])
		must(m.c.t, err)
		changes.Locales = append(changes.Locales, &cmsyv1.LocaleValues{Locale: code, Values: values})
	}
	_, err = m.c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
		Id: id, Revision: e.GetRevision(), Changes: changes,
	})
	switch err {
	case nil:
		m.counts["saved"]++
	default:
		// A kept block can be too deep or double after the random moves.
		for _, p := range detail(err).GetFieldErrors() {
			if p.GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_INVALID &&
				p.GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_BLOCK_TYPE {
				m.c.t.Fatalf("%s: save: %v %v", step, err, p)
			}
		}
		if len(detail(err).GetFieldErrors()) == 0 {
			m.c.t.Fatalf("%s: save: %v", step, err)
		}
		m.counts["save refused"]++
	}
}

// visible removes the blocks of hidden types from a value in an answer, which
// has no hidden fields.
func visible(types map[string]*cmsyv1.ContentType, value any) any {
	items, ok := value.([]any)
	if !ok {
		return value
	}
	var out []any
	for _, item := range items {
		b, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		typ, isBlock := b["type"].(string)
		if !isBlock {
			out = append(out, item)
			continue
		}
		if types[typ].GetHidden() {
			continue
		}
		data := map[string]any{}
		for key, v := range b["data"].(map[string]any) {
			if v = visible(types, v); v != nil {
				data[key] = v
			}
		}
		out = append(out, map[string]any{"id": b["id"], "type": typ, "data": data})
	}
	if out == nil {
		return nil
	}
	return out
}

// shown is the text of a version without the blocks of hidden types.
func shown(types map[string]*cmsyv1.ContentType, v *cmsyv1.EntryVersion) string {
	row := func(s *structpb.Struct) map[string]any {
		out := map[string]any{}
		for key, value := range s.AsMap() {
			if value = visible(types, value); value != nil {
				out[key] = value
			}
		}
		return out
	}
	all := map[string]any{"": row(v.GetShared())}
	for _, l := range v.GetLocales() {
		all[l.GetLocale()] = row(l.GetValues())
	}
	body, err := json.Marshal(all)
	if err != nil {
		panic(err)
	}
	return string(body)
}

// pictures are the assets that the values name.
func (m *blockModel) pictures(value any, found map[string]bool) {
	switch v := value.(type) {
	case string:
		if slices.Contains(m.assets, v) {
			found[v] = true
		}
	case []any:
		for _, item := range v {
			m.pictures(item, found)
		}
	case map[string]any:
		for _, item := range v {
			m.pictures(item, found)
		}
	}
}

// forget gives a value as a client with these types reads it from an answer:
// without the hidden fields, and without the data of blocks of hidden types.
func forget(types map[string]*cmsyv1.ContentType, value any) any {
	items, ok := value.([]any)
	if !ok {
		return value
	}
	out := make([]any, len(items))
	for i, item := range items {
		b, ok := item.(map[string]any)
		id, isBlock := b["type"].(string)
		if !ok || !isBlock {
			out[i] = item
			continue
		}
		t := types[id]
		data := map[string]any{}
		if !t.GetHidden() {
			for key, v := range b["data"].(map[string]any) {
				if !slices.ContainsFunc(t.GetFields(), func(f *cmsyv1.Field) bool { return f.GetId() == key && f.GetHidden() }) {
					data[key] = forget(types, v)
				}
			}
		}
		out[i] = map[string]any{"id": b["id"], "type": id, "data": data}
	}
	return out
}

// storedBlocks gives the data of the blocks of the draft as the database has
// them, by language and block ID.
func (m *blockModel) storedBlocks(id string) map[string]map[string]any {
	t := m.c.t
	key := m.c.app.strings(t, "SELECT key FROM platform.tenants WHERE slug = 'a'")[0]
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, m.c.app.databaseURL)
	must(t, err)
	defer func() { must(t, conn.Close(ctx)) }()
	out := map[string]map[string]any{}
	for _, table := range []string{"t_" + key + ".c_page", "t_" + key + ".l_page"} {
		var exists bool
		must(t, conn.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists))
		if !exists {
			continue
		}
		rows, err := conn.Query(ctx, "SELECT to_jsonb(r)::text FROM "+table+" r WHERE doc_id = $1 AND state = 'draft'", id)
		must(t, err)
		texts, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(t, err)
		for _, text := range texts {
			var row map[string]any
			must(t, json.Unmarshal([]byte(text), &row))
			locale, _ := row["locale"].(string)
			for column, value := range row {
				walkBlocks(value, func(b map[string]any) {
					out[column+"/"+locale+"/"+b["id"].(string)] = b["data"].(map[string]any)
				})
			}
		}
	}
	return out
}

// load keeps a page as a client loads it. Mostly, a part is hidden at that
// time, and shown again before the client saves.
func (m *blockModel) load(id string) {
	m.types()
	show := func() {}
	typ := one(m, []string{"card", "hero"})
	f := one(m, m.c.types[typ].GetFields()[1:])
	switch n := m.r.IntN(10); {
	case n < 6 && !f.GetHidden():
		m.c.setFieldHidden(typ, f.GetName(), true)
		show = func() { m.c.setFieldHidden(typ, f.GetName(), false) }
	case n < 8 && !m.c.types["card"].GetHidden():
		hide := func(hidden bool) {
			m.c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = hidden })
		}
		hide(true)
		show = func() { hide(false) }
	}
	m.old[id] = oldClient{entry: m.get(id), types: m.types()}
	show()
}

// oldSave saves a page that was loaded before, with the types of that time. It
// changes at most one text. No other stored value can be lost.
func (m *blockModel) oldSave(step, id string) {
	old, ok := m.old[id]
	if !ok {
		m.load(id)
		return
	}
	delete(m.old, id)
	current := m.get(id)
	page := old.types[m.c.types["page"].GetId()]
	answer, read := old.entry, func(v any) any { return v }
	if current.GetRevision() != old.entry.GetRevision() {
		// ENTRY_CHANGED: the client takes the new answer, and reads it with
		// its old types.
		answer, read = current, func(v any) any { return forget(old.types, v) }
	}
	var (
		changes cmsyv1.EntryVersion
		edited  string
		edit    = m.chance(50)
	)
	row := func(translated bool, in *structpb.Struct) *structpb.Struct {
		out := map[string]any{}
		for _, f := range page.GetFields() {
			value, ok := in.AsMap()[f.GetId()]
			if !ok || f.GetBlocks() == nil || f.GetHidden() || f.GetTranslated() != translated {
				continue
			}
			value = read(value)
			walkBlocks(value, func(b map[string]any) {
				data := b["data"].(map[string]any)
				for _, key := range slices.Sorted(maps.Keys(data)) {
					if text, ok := data[key].(string); ok && edit && edited == "" && len(text) == 1 {
						data[key], edited = "z", b["id"].(string)+"/"+key
					}
				}
			})
			out[f.GetId()] = value
		}
		s, err := structpb.NewStruct(out)
		must(m.c.t, err)
		return s
	}
	changes.Shared = row(false, answer.GetDraft().GetShared())
	for _, l := range answer.GetDraft().GetLocales() {
		changes.Locales = append(changes.Locales, &cmsyv1.LocaleValues{
			Locale: l.GetLocale(), Values: row(true, l.GetValues()),
		})
	}
	before := m.storedBlocks(id)
	_, err := m.c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
		Id: id, Revision: current.GetRevision(), Changes: &changes,
	})
	after := m.storedBlocks(id)
	if err != nil {
		if r := reason(err); r != cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED &&
			r != cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID {
			m.c.t.Fatalf("%s: save: %v", step, err)
		}
		if !reflect.DeepEqual(before, after) {
			m.c.t.Fatalf("%s: a refused save changed the draft", step)
		}
		m.counts["old refused"]++
		return
	}
	m.counts["old saved"]++
	// The values of deleted fields go away with a save.
	exists := map[string]bool{}
	for _, t := range m.types() {
		for _, f := range t.GetFields() {
			exists[f.GetId()] = true
		}
	}
	// The blocks in them too.
	dropped := map[string]bool{}
	for _, data := range before {
		for key, value := range data {
			if !exists[key] {
				walkBlocks(value, func(b map[string]any) { dropped[b["id"].(string)] = true })
			}
		}
	}
	for place, data := range before {
		_, block, _ := strings.Cut(place, "/")
		_, block, _ = strings.Cut(block, "/")
		now, ok := after[place]
		if !ok && dropped[block] {
			continue
		}
		if !ok {
			m.c.t.Fatalf("%s: the block %s is gone", step, place)
		}
		for key, value := range data {
			if !exists[key] || block+"/"+key == edited {
				continue
			}
			// An inner list can have other data now, which has its own place.
			if _, list := value.([]any); list && now[key] != nil {
				continue
			}
			if !reflect.DeepEqual(now[key], value) {
				m.c.t.Fatalf("%s: a value of %s is lost: %s was %v and is %v", step, place, key, value, now[key])
			}
		}
	}
}

// check reads all entries, and checks the tables, the links and the answers.
func (m *blockModel) check(step string) {
	m.c.consistent(step)
	for _, id := range m.entries {
		e := m.get(id)
		found := map[string]bool{}
		for _, v := range []*cmsyv1.EntryVersion{e.GetDraft(), e.GetPublished()} {
			m.pictures(v.GetShared().AsMap(), found)
			for _, l := range v.GetLocales() {
				m.pictures(l.GetValues().AsMap(), found)
			}
		}
		if got, want := relatedIDs(e), slices.Sorted(maps.Keys(found)); !slices.Equal(got, want) {
			m.c.t.Fatalf("%s: related assets %q, want %q", step, got, want)
		}
		// Also after a change of the schema or of the languages, which saves no
		// entry: the status "published" means that both versions show the same.
		types := m.types()
		if e.GetStatus() == statusPublished && shown(types, e.GetDraft()) != shown(types, e.GetPublished()) {
			m.c.t.Fatalf("%s: the status is published\ndraft     %s\npublished %s",
				step, shown(types, e.GetDraft()), shown(types, e.GetPublished()))
		}
	}
}

// status writes a new title and the old one again, so that the server compares
// the versions with the current types. Then the status must tell what the
// answers show.
func (m *blockModel) status(step, id string) {
	e := m.get(id)
	title := m.c.fieldID("page", "title")
	old := e.GetDraft().GetShared().AsMap()[title]
	save := func(value any) {
		data, err := structpb.NewStruct(map[string]any{title: value})
		must(m.c.t, err)
		res, err := m.c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
			Id: id, Revision: e.GetRevision(), Changes: &cmsyv1.EntryVersion{Shared: data},
		})
		must(m.c.t, err)
		e = res.GetEntry()
	}
	save(fmt.Sprintf("%v.", old))
	save(old)
	types := m.types()
	want := cmsyv1.EntryStatus_ENTRY_STATUS_DRAFT
	if e.GetPublished() != nil {
		want = statusChanged
		if shown(types, e.GetDraft()) == shown(types, e.GetPublished()) {
			want = statusPublished
		}
	}
	if e.GetStatus() != want {
		m.c.t.Fatalf("%s: status %v, want %v\ndraft     %s\npublished %s",
			step, e.GetStatus(), want, shown(types, e.GetDraft()), shown(types, e.GetPublished()))
	}

	// The answer sent back changes nothing.
	again, err := m.c.writer.entries.SaveEntry(context.Background(), &cmsyv1.SaveEntryRequest{
		Id: id, Revision: e.GetRevision(), Changes: e.GetDraft(),
	})
	if err != nil {
		m.c.t.Fatalf("%s: the answer sent back: %v %v", step, err, detail(err).GetFieldErrors())
	}
	if !reflect.DeepEqual(shown(types, again.GetEntry().GetDraft()), shown(types, e.GetDraft())) ||
		again.GetEntry().GetStatus() != e.GetStatus() {
		m.c.t.Fatalf("%s: the answer sent back changed the entry", step)
	}
}

func (m *blockModel) publish(step, id string) {
	e := m.get(id)
	var codes []string
	if m.translated() {
		for _, l := range e.GetDraft().GetLocales() {
			codes = append(codes, l.GetLocale())
		}
	}
	out, err := m.c.publish(m.c.editor, e, codes...)
	if err != nil {
		for _, p := range detail(err).GetFieldErrors() {
			if p.GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_BLOCK_TYPE &&
				p.GetKind() != cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_REQUIRED {
				m.c.t.Fatalf("%s: publish: %v %v", step, err, p)
			}
		}
		if len(detail(err).GetFieldErrors()) == 0 {
			m.c.t.Fatalf("%s: publish: %v", step, err)
		}
		m.counts["publish refused"]++
		return
	}
	types := m.types()
	if out.GetStatus() != statusPublished || shown(types, out.GetDraft()) != shown(types, out.GetPublished()) {
		m.c.t.Fatalf("%s: after publishing: %v\ndraft     %s\npublished %s",
			step, out.GetStatus(), shown(types, out.GetDraft()), shown(types, out.GetPublished()))
	}
	m.counts["published"]++
}

func (m *blockModel) translated() bool {
	m.types()
	return slices.ContainsFunc(m.c.types["page"].GetFields(), func(f *cmsyv1.Field) bool {
		return f.GetTranslated() && !f.GetHidden()
	})
}

// change changes the types in a random way.
func (m *blockModel) change() {
	m.types()
	typ := one(m, []string{"card", "hero"})
	fields := m.c.types[typ].GetFields()
	// The title field of a type cannot be hidden.
	f := one(m, fields[1:])
	switch m.r.IntN(7) {
	case 0, 1:
		m.c.setFieldHidden(typ, f.GetName(), !f.GetHidden())
		m.counts["hide field"]++
	case 2:
		if len(fields) < 2 {
			return
		}
		m.c.deleteField(typ, f.GetName())
		m.counts["delete field"]++
		// A new one, so that the types do not become empty.
		added := one(m, []*cmsyv1.Field{mediaField("x", false), richField("x"), textField("x")})
		added.Name = fmt.Sprintf("n%d", m.r.IntN(1_000_000))
		if typ == "hero" && f.GetBlocks() != nil {
			added = blocksField(added.Name, []*cmsyv1.ContentType{m.c.types["card"]})
		}
		m.c.alter(typ, func(t *cmsyv1.ContentType) { t.Fields = append(t.Fields, added) })
	case 3:
		m.c.alter("card", func(t *cmsyv1.ContentType) { t.Hidden = !t.Hidden })
		m.counts["hide type"]++
	case 4:
		body := []string{m.c.types["hero"].GetId(), m.c.types["card"].GetId()}
		accepted := one(m, [][]string{body, body[:1], body[1:]})
		if slices.Equal(accepted, m.field("page", "body").GetBlocks().GetBlockTypeIds()) {
			return
		}
		m.c.alter("page", func(t *cmsyv1.ContentType) {
			for _, f := range t.Fields {
				if f.GetName() == "body" {
					f.GetBlocks().BlockTypeIds = accepted
				}
			}
		})
		m.counts["accepted types"]++
	default:
		name := one(m, []string{"body", "local", "text"})
		m.c.alter("page", func(t *cmsyv1.ContentType) {
			for _, f := range t.Fields {
				if f.GetName() == name {
					f.Translated = !f.Translated
				}
			}
		})
		m.counts["translation"]++
	}
}

// language hides, shows, deletes or adds "sr".
func (m *blockModel) language() {
	ctx := context.Background()
	switch {
	case m.noLocale:
		_, err := m.c.editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "sr", Name: "Srpski"})
		must(m.c.t, err)
		m.noLocale = false
	case m.hiddenLocale && m.chance(50):
		_, err := m.c.admin.locales.DeleteLocale(ctx,
			&cmsyv1.DeleteLocaleRequest{Code: "sr", ConfirmCode: "sr"})
		must(m.c.t, err)
		m.hiddenLocale, m.noLocale = false, true
		m.counts["delete language"]++
	default:
		_, err := m.c.editor.locales.UpdateLocale(ctx,
			&cmsyv1.UpdateLocaleRequest{Code: "sr", Hidden: new(!m.hiddenLocale)})
		must(m.c.t, err)
		m.hiddenLocale = !m.hiddenLocale
	}
}

// asset deletes an asset if nothing uses it, and uploads a new one.
func (m *blockModel) asset(step string) {
	i := m.r.IntN(len(m.assets))
	switch err := deleteAsset(m.c.editor, m.assets[i]); {
	case err == nil:
		m.assets[i] = m.c.png(10 + m.r.IntN(20))
		m.counts["asset deleted"]++
	case reason(err) != cmsyv1.ErrorReason_ERROR_REASON_ASSET_IN_USE:
		m.c.t.Fatalf("%s: delete an asset: %v", step, err)
	}
}

func TestBlocksModel(t *testing.T) {
	for _, seed := range modelSeeds(t, 2) {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			c := newCMS(t)
			pages(c)
			m := &blockModel{
				c: c, r: rand.New(rand.NewPCG(seed, 0)), //nolint:gosec // A fixed seed for a test.
				counts: map[string]int{}, old: map[string]oldClient{},
			}
			for i := range 3 {
				m.assets = append(m.assets, c.png(10+i))
			}
			for range 2 {
				m.authors = append(m.authors, c.mustCreate("author", obj{"title": "a"}, nil).GetId())
			}
			for range 3 {
				page := c.mustCreate("page", obj{"title": "t"}, map[string]obj{"en": {}})
				m.entries = append(m.entries, page.GetId())
			}
			for i := range 100 {
				step := fmt.Sprintf("seed %d step %d", seed, i)
				id := one(m, m.entries)
				switch n := m.r.IntN(115); {
				case n >= 100:
					m.oldSave(step+" old save", id)
				case n < 40:
					m.save(step+" save", id)
				case n < 55:
					m.publish(step+" publish", id)
				case n < 60:
					if e := m.get(id); e.GetPublished() != nil {
						c.unpublish(e)
						m.counts["unpublished"]++
					}
				case n < 80:
					m.change()
				case n < 87:
					m.language()
				case n < 93:
					m.asset(step + " asset")
				default:
					m.status(step+" status", id)
					m.counts["status"]++
				}
				m.check(step)
			}
			for _, id := range m.entries {
				m.status(fmt.Sprintf("seed %d end", seed), id)
			}
			t.Log(m.counts)
		})
	}
}

// modelSeeds are the seeds of a test with random steps: the first MODEL_SEEDS
// numbers, or count without the variable.
func modelSeeds(t *testing.T, count int) []uint64 {
	t.Helper()
	if text := os.Getenv("MODEL_SEEDS"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 {
			t.Fatalf("MODEL_SEEDS is %q, not a positive number", text)
		}
		count = n
	}
	seeds := make([]uint64, count)
	for i := range seeds {
		seeds[i] = uint64(i + 1)
	}
	return seeds
}
