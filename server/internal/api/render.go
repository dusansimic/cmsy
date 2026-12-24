// The JSON of entries. Relations, assets and rich texts are placeholders first.
// The renderer reads the entries in groups of a limited size, with one query for
// each level and type, and puts the values in their places. An included entry is
// encoded one time, and its parents share the bytes.

package api

import (
	"context"
	"encoding/json/jsontext"
	"slices"
	"time"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/richtext"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// batchBytes is the stored size of the entries that are read together.
const batchBytes = 2 << 20

// entryJSON is one entry of an answer.
type entryJSON struct {
	ID          uuid.UUID      `json:"id"`
	Type        string         `json:"type"`
	Status      string         `json:"status,omitempty"`
	Locale      *string        `json:"locale"`
	PublishedAt *string        `json:"published_at"`
	UpdatedAt   string         `json:"updated_at"`
	Fields      map[string]any `json:"fields"`

	// nested is how many included entries the JSON of this entry has.
	nested int
}

type relationJSON struct {
	ID   uuid.UUID `json:"id"`
	Type string    `json:"type"`
}

type blockJSON struct {
	ID   string         `json:"id"`
	Type string         `json:"type"`
	Data map[string]any `json:"data"`
}

type focusJSON struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type mediaJSON struct {
	ID          uuid.UUID `json:"id"`
	URL         string    `json:"url"`
	Kind        string    `json:"kind"`
	FileName    string    `json:"file_name"`
	MimeType    string    `json:"mime_type"`
	Size        int64     `json:"size"`
	Width       *int32    `json:"width"`
	Height      *int32    `json:"height"`
	Resizable   bool      `json:"resizable"`
	Placeholder string    `json:"placeholder"`
	Focus       focusJSON `json:"focus"`
	Alt         string    `json:"alt"`
}

type richBothJSON struct {
	JSON map[string]any `json:"json"`
	HTML string         `json:"html"`
}

// The placeholders.
type (
	// entryRef is a target of a relation.
	entryRef struct {
		typ schema.ContentType
		id  uuid.UUID
		// include is nil if the entry is not included.
		include include
		// holder is the entry that has the value.
		holder *entryJSON
		// found is the included entry, or nil if the request cannot see it.
		found *piece
	}
	relations []*entryRef
	assetRef  struct{ id uuid.UUID }
	assets    []assetRef
	richRef   struct{ doc map[string]any }
)

type includedKey struct {
	id   uuid.UUID
	tree string
}

// piece is an encoded included entry.
type piece struct {
	json   jsontext.Value
	nested int
}

type renderer struct {
	reader   *content.Reader
	types    typeSet
	richText string
	// baseURL is the address of the server, without a path.
	baseURL string
	meter   meter

	// shown are the targets that the request can see.
	shown map[uuid.UUID]bool
	// included has nil for an entry that the request cannot see.
	included map[includedKey]*piece
	// count is how many included entries the answer has.
	count int

	// pending are the targets of the entries that are read now, and wanted their
	// assets.
	pending []*entryRef
	wanted  []uuid.UUID
	assets  map[uuid.UUID]media.Public
}

// newRenderer makes a renderer for an answer of at most limit bytes.
func newRenderer(reader *content.Reader, types typeSet, richText, baseURL string, room *hold, limit int) *renderer {
	return &renderer{
		reader: reader, types: types, richText: richText, baseURL: baseURL, meter: meter{room: room, max: limit},
		shown: map[uuid.UUID]bool{}, included: map[includedKey]*piece{},
	}
}

func tooManyIncluded() *problem {
	return newProblem(400, codeTooManyIncluded, "The answer would include more than 1000 entries. "+
		"Use a smaller limit or less include.")
}

// encode gives the JSON of an entry with at most limit bytes and counts it.
func (r *renderer) encode(ctx context.Context, e *entryJSON, limit int) (jsontext.Value, error) {
	out, err := encode(e, limit)
	if err != nil {
		return nil, err
	}
	return out, r.meter.add(ctx, len(out))
}

// include counts the included entries of an entry of the answer.
func (r *renderer) include(e *entryJSON) error {
	if r.count += e.nested; r.count > maxIncluded {
		return tooManyIncluded()
	}
	return nil
}

// walk calls emit for each ID of one type, in the order of ids, with the entry
// and its fields. An entry that the request cannot see is nil. emit returns
// false to stop.
func (r *renderer) walk(
	ctx context.Context, t schema.ContentType, ids []uuid.UUID, fields []schema.Field, inc include,
	emit func(id uuid.UUID, e *entryJSON) (bool, error),
) error {
	batches, err := r.reader.Batches(ctx, t, fields, ids, batchBytes)
	if err != nil {
		return err
	}
	for _, batch := range batches {
		found, err := r.reader.Entries(ctx, t, batch, fields)
		if err != nil {
			return err
		}
		entries := make([]*entryJSON, len(batch))
		r.pending, r.wanted = nil, nil
		for i, id := range batch {
			if e := found[id]; e != nil {
				entries[i] = r.entry(t, e, fields, inc)
			}
		}
		// The included entries are read with the same fields of the renderer.
		pending, wanted := r.pending, r.wanted
		if err := r.load(ctx, pending); err != nil {
			return err
		}
		assets, err := r.reader.Assets(ctx, unique(wanted))
		if err != nil {
			return err
		}
		for i, e := range entries {
			// The values get their form one entry at a time, and the entry
			// before is free then.
			entries[i] = nil
			if e != nil {
				r.assets = assets
				r.resolveValues(e.Fields)
			}
			more, err := emit(batch[i], e)
			if err != nil || !more {
				return err
			}
		}
	}
	return nil
}

func unique(ids []uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, uuid.UUID.Compare)
	return slices.Compact(ids)
}

// load reads the targets: the full entries of the included ones, and for the
// others if the request can see them.
func (r *renderer) load(ctx context.Context, refs []*entryRef) error {
	type group struct {
		typ     schema.ContentType
		include include
		ids     []uuid.UUID
	}
	var (
		groups   []*group
		byKey    = map[includedKey]*group{}
		check    = map[uuid.UUID][]uuid.UUID{}
		types    = map[uuid.UUID]schema.ContentType{}
		includes int
	)
	for _, ref := range refs {
		if ref.include == nil {
			if !r.shown[ref.id] {
				types[ref.typ.ID] = ref.typ
				check[ref.typ.ID] = append(check[ref.typ.ID], ref.id)
			}
			continue
		}
		includes++
		tree := ref.include.key()
		if _, ok := r.included[includedKey{id: ref.id, tree: tree}]; ok {
			continue
		}
		key := includedKey{id: ref.typ.ID, tree: tree}
		g := byKey[key]
		if g == nil {
			g = &group{typ: ref.typ, include: ref.include}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.ids = append(g.ids, ref.id)
	}
	// Before the load, so that a large answer costs little.
	if r.count+includes > maxIncluded {
		return tooManyIncluded()
	}
	for typeID, ids := range check {
		found, err := r.reader.Visible(ctx, types[typeID], unique(ids))
		if err != nil {
			return err
		}
		for id := range found {
			r.shown[id] = true
		}
	}
	for _, g := range groups {
		tree := g.include.key()
		ids := unique(g.ids)
		for _, id := range ids {
			r.included[includedKey{id: id, tree: tree}] = nil
		}
		err := r.walk(ctx, g.typ, ids, visible(g.typ), g.include, func(id uuid.UUID, e *entryJSON) (bool, error) {
			if e == nil {
				return true, nil
			}
			out, err := r.encode(ctx, e, r.meter.max)
			if err != nil {
				return false, err
			}
			r.included[includedKey{id: id, tree: tree}] = &piece{json: out, nested: e.nested}
			return true, nil
		})
		if err != nil {
			return err
		}
	}
	for _, ref := range refs {
		if ref.include == nil {
			continue
		}
		ref.found = r.included[includedKey{id: ref.id, tree: ref.include.key()}]
		ref.holder.nested++
		if ref.found != nil {
			ref.holder.nested += ref.found.nested
		}
		if ref.holder.nested > maxIncluded {
			return tooManyIncluded()
		}
	}
	return nil
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (r *renderer) entry(
	t schema.ContentType, e *content.Entry, fields []schema.Field, inc include,
) *entryJSON {
	out := &entryJSON{ID: e.ID, Type: t.Name, Status: e.Status, UpdatedAt: rfc3339(e.UpdatedAt)}
	if e.Locale != "" {
		out.Locale = &e.Locale
	}
	if e.PublishedAt != nil {
		at := rfc3339(*e.PublishedAt)
		out.PublishedAt = &at
	}
	out.Fields = make(map[string]any, len(fields))
	for _, f := range fields {
		out.Fields[f.Name] = r.value(out, f, e.Values[f.ID], inc, false)
	}
	return out
}

// strings of a value that is a string or a list of strings.
func texts(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func ids(value any) []uuid.UUID {
	var out []uuid.UUID
	for _, text := range texts(value) {
		if id, err := uuid.Parse(text); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// value gives the JSON of one value. A value that does not fit the field, which
// only blocks can have, is no value. inc has the include paths of the fields
// around the field, and inBlocks tells if it is a field of a block.
func (r *renderer) value(holder *entryJSON, f schema.Field, value any, inc include, inBlocks bool) any {
	switch f.Kind {
	case schema.Boolean:
		if v, ok := value.(bool); ok {
			return v
		}
	case schema.Select:
		if !f.Settings.Multiple {
			if v, ok := value.(string); ok {
				return v
			}
			return nil
		}
		return append([]string{}, texts(value)...)
	case schema.Relation:
		return r.relation(holder, f, value, inc)
	case schema.Media:
		list := assets{}
		for _, id := range ids(value) {
			list = append(list, assetRef{id: id})
			r.wanted = append(r.wanted, id)
		}
		if f.Settings.Multiple {
			return list
		}
		if len(list) > 0 {
			return list[0]
		}
	case schema.RichText:
		if doc, ok := value.(map[string]any); ok {
			r.wanted = append(r.wanted, richtext.Assets(doc)...)
			return richRef{doc: doc}
		}
	case schema.Blocks:
		inner := inc[f.Name]
		if inBlocks {
			inner = inc.merged(inner)
		}
		return r.blocks(holder, value, inner)
	default:
		if v, ok := value.(string); ok {
			return v
		}
	}
	return nil
}

func (r *renderer) relation(holder *entryJSON, f schema.Field, value any, inc include) any {
	list := relations{}
	if t, ok := r.types.content(f.Settings.Target); ok {
		for _, id := range ids(value) {
			ref := &entryRef{typ: t, id: id, include: inc[f.Name], holder: holder}
			list = append(list, ref)
			r.pending = append(r.pending, ref)
		}
	}
	if f.Settings.Multiple {
		return list
	}
	if len(list) > 0 {
		return list[0]
	}
	return nil
}

// blocks gives the blocks of a stored value. The reader removed blocks of hidden
// types.
func (r *renderer) blocks(holder *entryJSON, value any, inc include) []*blockJSON {
	out := []*blockJSON{}
	list, _ := value.([]any)
	for _, item := range list {
		object, _ := item.(map[string]any)
		id, _ := object["id"].(string)
		typeText, _ := object["type"].(string)
		typeID, err := uuid.Parse(typeText)
		if err != nil {
			continue
		}
		t, ok := r.types.block(typeID)
		if !ok {
			continue
		}
		data, _ := object["data"].(map[string]any)
		b := &blockJSON{ID: id, Type: t.Name, Data: map[string]any{}}
		for _, f := range t.Fields {
			if !f.Hidden {
				b.Data[f.Name] = r.value(holder, f, data[f.ID.String()], inc, true)
			}
		}
		out = append(out, b)
	}
	return out
}

func (r *renderer) resolveValues(values map[string]any) {
	for name, v := range values {
		values[name] = r.resolve(v)
	}
}

// resolve gives the value in the place of a placeholder.
func (r *renderer) resolve(value any) any {
	switch v := value.(type) {
	case *entryRef:
		return r.target(v)
	case relations:
		out := []any{}
		for _, ref := range v {
			if target := r.target(ref); target != nil {
				out = append(out, target)
			}
		}
		return out
	case assetRef:
		if m := r.media(v.id); m != nil {
			return m
		}
		return nil
	case assets:
		out := []*mediaJSON{}
		for _, ref := range v {
			if m := r.media(ref.id); m != nil {
				out = append(out, m)
			}
		}
		return out
	case richRef:
		return r.rich(v.doc)
	case []*blockJSON:
		for _, b := range v {
			r.resolveValues(b.Data)
		}
		return v
	default:
		return v
	}
}

// target gives the value of a relation, or nil for a target that the request
// cannot see.
func (r *renderer) target(ref *entryRef) any {
	if ref.include != nil {
		if ref.found == nil {
			return nil
		}
		return ref.found.json
	}
	if !r.shown[ref.id] {
		return nil
	}
	return relationJSON{ID: ref.id, Type: ref.typ.Name}
}

// alt is the alternative text in the language of the request, else in the
// default language.
func (r *renderer) alt(a media.Public) string {
	if text := a.Alt[r.reader.Locale()]; text != "" {
		return text
	}
	return a.Alt[r.reader.DefaultLocale()]
}

func size(n int32) *int32 {
	if n <= 0 {
		return nil
	}
	return &n
}

// media gives the object of an asset, or nil if it does not exist.
func (r *renderer) media(id uuid.UUID) *mediaJSON {
	a, ok := r.assets[id]
	if !ok {
		return nil
	}
	return &mediaJSON{
		ID: a.ID, URL: r.baseURL + a.Path, Kind: a.Kind, FileName: a.FileName, MimeType: a.MimeType,
		Size: a.Size, Width: size(a.Width), Height: size(a.Height), Resizable: a.Resizable,
		Placeholder: a.Placeholder, Focus: focusJSON{X: a.FocusX, Y: a.FocusY}, Alt: r.alt(a),
	}
}

func (r *renderer) picture(id uuid.UUID) (richtext.Picture, bool) {
	m := r.media(id)
	if m == nil {
		return richtext.Picture{}, false
	}
	out := richtext.Picture{Src: m.URL, Alt: m.Alt}
	if m.Width != nil && m.Height != nil {
		out.Width, out.Height = *m.Width, *m.Height
	}
	return out, true
}

func (r *renderer) rich(doc map[string]any) any {
	switch r.richText {
	case richHTML:
		return richtext.HTML(doc, r.picture)
	case richBoth:
		return richBothJSON{JSON: richtext.WithPictures(doc, r.picture), HTML: richtext.HTML(doc, r.picture)}
	default:
		return richtext.WithPictures(doc, r.picture)
	}
}
