//go:build integration

// The rich texts and blocks of the random model of TestModel.
package schema_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

func blockType(name string, fields ...schema.Field) schema.ContentType {
	t := newType(name, fields...)
	t.Kind = schema.Block
	return t
}

func accepts(types ...uuid.UUID) func(*schema.Field) {
	return func(f *schema.Field) { f.Settings.BlockTypes = types }
}

func jsonText(value any) string {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(body)
}

// createBlockTypes makes a card and a hero with cards inside.
func (m *model) createBlockTypes() {
	m.e.t.Helper()
	card := m.e.apply(schema.Change{Type: blockType("card",
		field("title", schema.Text),
		field("pic", schema.Media),
		field("body", schema.RichText),
		field("friends", schema.Relation, target(m.person), multiple),
	)})
	hero := m.e.apply(schema.Change{Type: blockType("hero",
		field("headline", schema.Text),
		field("cards", schema.Blocks, accepts(card.ID)),
		field("gallery", schema.Media, multiple),
	)})
	m.card, m.hero = card.ID, hero.ID
}

func (m *model) richText() map[string]any {
	nodes := []any{map[string]any{"type": "paragraph"}}
	for range m.r.IntN(3) {
		nodes = append(nodes, map[string]any{
			"type": "image", "attrs": map[string]any{"asset": pick(m, m.assets).String()},
		})
	}
	return map[string]any{"type": "doc", "content": nodes}
}

// blocks makes a list of blocks of the types.
func (m *model) blocks(types []schema.ContentType, accepted []uuid.UUID) []any {
	var out []any
	for range 1 + m.r.IntN(3) {
		id := pick(m, accepted)
		t := types[slices.IndexFunc(types, func(t schema.ContentType) bool { return t.ID == id })]
		data := map[string]any{}
		for _, f := range t.Fields {
			if m.chance(80) {
				data[f.ID.String()] = m.blockValue(types, f)
			}
		}
		out = append(out, map[string]any{"id": uuid.NewV7().String(), "type": id.String(), "data": data})
	}
	return out
}

func (m *model) blockValue(types []schema.ContentType, f schema.Field) any {
	switch f.Kind {
	case schema.RichText:
		return m.richText()
	case schema.Blocks:
		return m.blocks(types, f.Settings.BlockTypes)
	default:
		return m.value(f)
	}
}

// changeBlocks changes a block type. The values of the entries stay, and
// e.check compares their references with the rows of links.
func (m *model) changeBlocks(step string) {
	before := m.e.typ(pick(m, []string{"card", "hero"}))
	change := schema.Change{Type: before.Named()}
	change.Type.Fields = slices.Clone(change.Type.Fields)
	fields := change.Type.Fields
	i := m.r.IntN(len(fields))
	switch m.r.IntN(6) {
	case 0:
		if len(fields) < 6 {
			added := field(fmt.Sprintf("b%d", m.next()), pick(m, []schema.FieldKind{
				schema.Text, schema.Media, schema.RichText,
			}))
			// The hero gets its blocks field back after a deletion.
			if before.Name == "hero" && !slices.ContainsFunc(fields, isBlocks) && m.chance(50) {
				added.Kind, added.Settings.BlockTypes = schema.Blocks, []uuid.UUID{m.card}
			}
			change.Type.Fields = append(change.Type.Fields, added)
		}
	case 1, 2:
		fields[i].Hidden = !fields[i].Hidden
	case 3, 4:
		if len(fields) > 1 && fields[i].Hidden {
			change.DeleteFields = []uuid.UUID{fields[i].ID}
			change.Type.Fields = slices.Delete(fields, i, i+1)
		} else {
			fields[i].Hidden = true
		}
	case 5:
		j := m.r.IntN(len(fields))
		fields[i], fields[j] = fields[j], fields[i]
		fields[i].Name = fmt.Sprintf("b%d", m.next())
		fields[i].Required = !fields[i].Required
	}
	plan, err := m.e.engine.Plan(context.Background(), m.e.tenant, change)
	if err != nil {
		m.e.t.Fatalf("%s: plan of a block type: %v\n%+v", step, err, change)
	}
	if len(plan.Steps) == 0 {
		return
	}
	if len(plan.Problems) > 0 {
		m.e.t.Fatalf("%s: problems of a block type: %+v", step, plan.Problems)
	}
	if _, err := m.e.engine.Apply(context.Background(), m.e.tenant, change, plan.Hash, confirmed(plan), true); err != nil {
		m.e.t.Fatalf("%s: apply %v to a block type: %v", step, stepNames(plan), err)
	}
}

func isBlocks(f schema.Field) bool { return f.Kind == schema.Blocks }

// normalized writes the JSON values of an entry in one form. No text value of
// the model starts like JSON.
func normalized(en entry) entry {
	row := func(in values) values {
		out := values{}
		for name, v := range in {
			if text, ok := v.(string); ok && (strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[")) {
				var value any
				if err := json.Unmarshal([]byte(text), &value); err != nil {
					panic(err)
				}
				v = jsonText(value)
			}
			out[name] = v
		}
		return out
	}
	part := func(in *state) *state {
		if in == nil {
			return nil
		}
		out := &state{Shared: row(in.Shared), Languages: languages{}}
		for locale, v := range in.Languages {
			out.Languages[locale] = row(v)
		}
		return out
	}
	return entry{Draft: part(en.Draft), Published: part(en.Published)}
}
