// The values of blocks fields and the references inside values.
//
// A value of a blocks field has the same form in the request, in the column and
// in the answer: a list of objects with "id", "type" (the ID of the block type)
// and "data". data has the values of the fields of the block type by field ID,
// in the form of the API. A value of a blocks field in data is such a list
// again. All code here is recursive, for more levels later.

package content

import (
	"bytes"
	"encoding/json"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/richtext"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The limits of one value of a blocks field.
const (
	maxBlocks      = 500
	maxBlocksBytes = 1_000_000
)

// block is one item of a value of a blocks field.
type block struct {
	id, typ uuid.UUID
	data    map[string]any
}

// readBlock reads an item that has the form of a block.
func readBlock(item any) (block, bool) {
	object, ok := item.(map[string]any)
	if !ok || len(object) != 3 {
		return block{}, false
	}
	id, _ := object["id"].(string)
	typ, _ := object["type"].(string)
	var (
		b   block
		err error
	)
	if b.id, err = uuid.Parse(id); err != nil || b.id == uuid.Nil() {
		return block{}, false
	}
	if b.typ, err = uuid.Parse(typ); err != nil {
		return block{}, false
	}
	b.data, ok = object["data"].(map[string]any)
	return b, ok
}

// blocksOf gives the blocks of a value.
func blocksOf(value any) []block {
	list, _ := value.([]any)
	out := make([]block, 0, len(list))
	for _, item := range list {
		if b, ok := readBlock(item); ok {
			out = append(out, b)
		}
	}
	return out
}

func (b block) json() map[string]any {
	return map[string]any{"id": b.id.String(), "type": b.typ.String(), "data": b.data}
}

// blockMode tells which parts of a stored value prune keeps. All modes drop the
// values of deleted fields.
type blockMode int

const (
	// existing keeps also the hidden parts.
	existing blockMode = iota
	// shown is for answers: no hidden fields, and a block of a hidden type has
	// no data.
	shown
	// live is what goes to the website: no hidden fields and no blocks of
	// hidden types.
	live
)

// prune gives the parts of a value of a blocks field that the mode keeps. nil
// means no value.
func (c *catalog) prune(value any, mode blockMode) any {
	var out []any
	for _, b := range blocksOf(value) {
		t, ok := c.blockType(b.typ)
		if mode != existing && (!ok || t.Hidden) {
			if mode == shown {
				b.data = map[string]any{}
				out = append(out, b.json())
			}
			continue
		}
		b.data = c.pruneData(t, b.data, mode)
		out = append(out, b.json())
	}
	if out == nil {
		return nil
	}
	return out
}

// pruneData is prune for the values of one block.
func (c *catalog) pruneData(t schema.ContentType, data map[string]any, mode blockMode) map[string]any {
	out := map[string]any{}
	for _, f := range t.Fields {
		if f.Hidden && mode != existing {
			continue
		}
		value, ok := data[f.ID.String()]
		if ok && f.Kind == schema.Blocks {
			value = c.prune(value, mode)
			ok = value != nil
		}
		if ok {
			out[f.ID.String()] = value
		}
	}
	return out
}

// pruneVersion applies prune to the blocks fields of a version, and gives a
// copy.
func (c *catalog) pruneVersion(t schema.ContentType, v *version, mode blockMode) *version {
	row := func(in values) values {
		out := make(values, len(in))
		for id, value := range in {
			if f, ok := t.Field(id); ok && f.Kind == schema.Blocks {
				if value = c.prune(value, mode); value == nil {
					continue
				}
			}
			out[id] = value
		}
		return out
	}
	out := &version{shared: row(v.shared), locales: map[string]values{}}
	for locale, values := range v.locales {
		out.locales[locale] = row(values)
	}
	return out
}

// reference is one link of a value to an entry or to an asset.
type reference struct {
	// field has the link. It is a field of the block type inside a block.
	field schema.Field
	// block is the innermost block, or the nil UUID outside blocks.
	block  uuid.UUID
	target uuid.UUID
	asset  bool
	// position is the order among the links of the field in the block.
	position int32
}

// references gives the links of a value of a field, also of the values inside
// its blocks, on all levels.
func (c *catalog) references(f schema.Field, value any) []reference {
	var out []reference
	var walk func(f schema.Field, inside uuid.UUID, value any)
	walk = func(f schema.Field, inside uuid.UUID, value any) {
		add := func(ids []uuid.UUID, asset bool) {
			for i, id := range ids {
				out = append(out, reference{
					field: f, block: inside, target: id, asset: asset,
					position: int32(i),
				})
			}
		}
		switch f.Kind {
		case schema.Relation:
			add(idsOf(value), false)
		case schema.Media:
			add(idsOf(value), true)
		case schema.RichText:
			doc, _ := value.(map[string]any)
			add(richtext.Assets(doc), true)
		case schema.Blocks:
			for _, b := range blocksOf(value) {
				t, _ := c.blockType(b.typ)
				for _, inner := range t.Fields {
					if v, ok := b.data[inner.ID.String()]; ok {
						walk(inner, b.id, v)
					}
				}
			}
		}
	}
	walk(f, uuid.Nil(), value)
	return out
}

// valueProblem is a problem of a value inside a blocks field.
type valueProblem struct {
	field schema.Field
	// block is the block of the value, or the block that is wrong.
	block uuid.UUID
	problem
}

// storedBlock is a block of the draft, and the blocks field whose list has it.
type storedBlock struct {
	block
	list uuid.UUID
}

// blockDecoder reads the value of one blocks field of a request.
type blockDecoder struct {
	c *catalog
	// root is the blocks field of the entry.
	root schema.Field
	// stored are the blocks of the draft by ID, on all levels.
	stored   map[uuid.UUID]storedBlock
	problems []valueProblem
	// outdated means that the client has a field that the type does not have or
	// that is hidden, or that it does not know a stored value.
	outdated bool
	count    int
}

// decodeBlocks reads a value of a blocks field. stored is the value of the
// draft, whose hidden parts stay: the hidden fields of each block with the same
// ID and type, and the data of blocks of hidden types. Such a block needs a key
// for each visible field with a stored value, because a client with old types
// does not have the key of a field that is shown again. nil means no value.
func (c *catalog) decodeBlocks(f schema.Field, value, stored any) (any, *blockDecoder) {
	d := &blockDecoder{c: c, root: f, stored: map[uuid.UUID]storedBlock{}}
	// Without the values of deleted fields, whose links can be gone.
	d.index(f, c.prune(stored, existing))
	out := d.list(f, value, uuid.Nil(), 0)
	if len(d.problems) == 0 && !d.outdated && out != nil {
		d.check(f, out)
	}
	return out, d
}

func (d *blockDecoder) index(f schema.Field, value any) {
	for _, b := range blocksOf(value) {
		d.stored[b.id] = storedBlock{block: b, list: f.ID}
		t, _ := d.c.blockType(b.typ)
		for _, inner := range t.Fields {
			if inner.Kind == schema.Blocks {
				d.index(inner, b.data[inner.ID.String()])
			}
		}
	}
}

func (d *blockDecoder) report(f schema.Field, inside uuid.UUID, p problem) {
	d.problems = append(d.problems, valueProblem{field: f, block: inside, problem: p})
}

// list reads a list of blocks. holder is the block that has the list, and level
// is the number of blocks around the items.
func (d *blockDecoder) list(f schema.Field, value any, holder uuid.UUID, level int) any {
	if value == nil {
		return nil
	}
	items, ok := value.([]any)
	if !ok || len(items) > 0 && level > schema.MaxBlockDepth {
		d.report(f, holder, *wrongForm())
		return nil
	}
	var out []any
	for _, item := range items {
		if d.count++; d.count > maxBlocks {
			// One problem is enough.
			if d.count == maxBlocks+1 {
				// Without a block: the client cannot leave out one block and go on.
				d.report(d.root, uuid.Nil(), *tooLong(maxBlocks))
			}
			break
		}
		b, ok := readBlock(item)
		if !ok {
			d.report(f, holder, *wrongForm())
			continue
		}
		if next, ok := d.block(f, b, level); ok {
			out = append(out, next.json())
		}
	}
	if out == nil {
		return nil
	}
	return out
}

// block reads one block of the field. It returns false after a problem.
func (d *blockDecoder) block(f schema.Field, b block, level int) (block, bool) {
	before, had := d.stored[b.id]
	had = had && before.typ == b.typ
	t, ok := d.c.blockType(b.typ)
	// A stored block of a type that its field does not accept any more stays in
	// the draft. It stops the publishing. It cannot move to another such field.
	if !ok || !had && t.Hidden || !f.AcceptsBlock(b.typ) && (!had || before.list != f.ID) {
		d.report(f, b.id, problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_BLOCK_TYPE})
		return b, false
	}
	if t.Hidden {
		if len(b.data) > 0 {
			d.outdated = true
		}
		b.data = d.c.pruneData(t, before.data, existing)
		return b, true
	}
	data := map[string]any{}
	used := 0
	for _, inner := range t.Fields {
		key := inner.ID.String()
		if inner.Hidden {
			if !had {
				continue
			}
			value, ok := before.data[key]
			if ok && inner.Kind == schema.Blocks {
				value = d.c.prune(value, existing)
				ok = value != nil
			}
			if ok {
				data[key] = value
			}
			continue
		}
		value, ok := b.data[key]
		if !ok {
			// Without a key, the client did not remove the value: it sends null
			// for that.
			if had {
				_, unknown := before.data[key]
				d.outdated = d.outdated || unknown
			}
			continue
		}
		used++
		if inner.Kind == schema.Blocks {
			value = d.list(inner, value, b.id, level+1)
		} else {
			decoded, p := decode(inner, value)
			if p != nil {
				d.report(inner, b.id, *p)
				continue
			}
			value = jsonForm(decoded)
		}
		if value != nil {
			data[key] = value
		}
	}
	if used != len(b.data) {
		d.outdated = true
	}
	b.data = data
	return b, true
}

// check checks the value with its hidden parts, which can have the ID of a new
// block, and which can be too deep after a move.
func (d *blockDecoder) check(f schema.Field, value any) {
	seen := map[uuid.UUID]bool{}
	wrong := false
	var walk func(value any, level int)
	walk = func(value any, level int) {
		for _, b := range blocksOf(value) {
			wrong = wrong || seen[b.id] || level > schema.MaxBlockDepth
			seen[b.id] = true
			t, _ := d.c.blockType(b.typ)
			for _, inner := range t.Fields {
				if inner.Kind == schema.Blocks {
					walk(b.data[inner.ID.String()], level+1)
				}
			}
		}
	}
	walk(value, 0)
	switch body, err := encodeJSON(value); {
	case wrong || err != nil:
		d.report(f, uuid.Nil(), *wrongForm())
	case len(seen) > maxBlocks:
		d.report(f, uuid.Nil(), *tooLong(maxBlocks))
	case len(body) > maxBlocksBytes:
		d.report(f, uuid.Nil(), *tooLong(maxBlocksBytes))
	}
}

// encodeJSON writes compact JSON without escapes for HTML.
func encodeJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	// Encode adds a new line.
	return buf.Bytes()[:buf.Len()-1], nil
}
