//go:build integration

// Random changes of a type with data, compared with a simple model in memory.
package schema_test

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/schema/schematest"
)

// cells are the values of one row of the model, by field ID.
type cells map[uuid.UUID]any

// mstate is one state of an entry in the model.
type mstate struct {
	shared cells
	langs  map[string]cells
}

type mentry struct{ states [2]*mstate }

// model is what the database of one type must have.
type model struct {
	r      *rand.Rand
	e      *env
	people []uuid.UUID
	assets []uuid.UUID
	person schema.ContentType
	// The block types of createBlockTypes.
	card, hero uuid.UUID
	locales    []string
	hidden     map[string]bool
	def        string
	entries    map[uuid.UUID]*mentry
	name       string
	counter    int
}

func (m *model) next() int {
	m.counter++
	return m.counter
}

func (m *model) chance(percent int) bool { return m.r.IntN(100) < percent }

func pick[T any](m *model, list []T) T { return list[m.r.IntN(len(list))] }

// value makes a value of a field. A unique field gets a new value most times.
func (m *model) value(f schema.Field) any {
	switch f.Kind {
	case schema.Text, schema.LongText:
		if f.IsUnique() {
			return fmt.Sprintf("u%d", m.next())
		}
		return pick(m, []string{"x", "y", "z", fmt.Sprintf("v%d", m.next())})
	case schema.Integer:
		return pick(m, []string{"0", "9007199254740993", "-5"})
	case schema.Decimal:
		return pick(m, []string{"0.50", "-12.000001", "3"})
	case schema.Boolean:
		return pick(m, []string{"true", "false"})
	case schema.Select:
		if f.Settings.Multiple {
			return slices.Clone(pick(m, [][]string{{"a"}, {"b", "a"}}))
		}
		return pick(m, []string{"a", "b"})
	case schema.Media:
		if f.Settings.Multiple {
			return slices.Clone(pick(m, [][]uuid.UUID{{m.assets[0]}, {m.assets[1], m.assets[0]}}))
		}
		return pick(m, m.assets).String()
	case schema.RichText:
		return jsonText(m.richText())
	case schema.Blocks:
		return jsonText(m.blocks(m.e.types(), f.Settings.BlockTypes))
	default:
		return slices.Clone(pick(m, [][]uuid.UUID{{m.people[0]}, {m.people[1], m.people[0]}}))
	}
}

func (m *model) newField() schema.Field {
	n := m.next()
	kind := pick(m, []schema.FieldKind{
		schema.Text, schema.Text, schema.Integer, schema.Decimal, schema.Boolean, schema.Select, schema.Relation,
		schema.Media, schema.Media, schema.RichText, schema.Blocks, schema.Blocks,
	})
	f := field(fmt.Sprintf("f%d", n), kind)
	f.Translated = m.chance(40)
	f.Required = m.chance(15)
	f.Hidden = m.chance(10)
	switch kind {
	case schema.Text:
		f.Settings.Unique = m.chance(25)
	case schema.Select:
		options("a", "b")(&f)
		f.Settings.Multiple = m.chance(30)
	case schema.Relation:
		f.Settings.Target, f.Settings.Multiple = m.person.ID, true
	case schema.Media:
		f.Settings.Multiple = m.chance(50)
	case schema.Blocks:
		f.Settings.BlockTypes = m.acceptedTypes()
	}
	return f
}

func (m *model) acceptedTypes() []uuid.UUID {
	return slices.Clone(pick(m, [][]uuid.UUID{{m.card}, {m.hero}, {m.hero, m.card}}))
}

// mutate changes the requested type in one random way.
func (m *model) mutate(before schema.ContentType, change *schema.Change) {
	t := &change.Type
	if len(t.Fields) == 0 || len(t.Fields) < 8 && m.chance(20) {
		at := m.r.IntN(len(t.Fields) + 1)
		t.Fields = slices.Insert(t.Fields, at, m.newField())
		return
	}
	i := m.r.IntN(len(t.Fields))
	f := &t.Fields[i]
	switch m.r.IntN(12) {
	case 0:
		f.Name = fmt.Sprintf("r%d", m.next())
	case 1:
		// Two fields swap their names, or one takes a new name.
		other := &t.Fields[m.r.IntN(len(t.Fields))]
		f.Name, other.Name = other.Name, f.Name
	case 2:
		f.Translated = !f.Translated
	case 3:
		f.Hidden = !f.Hidden
	case 4:
		f.Required = !f.Required
	case 5:
		if f.Kind == schema.Text {
			f.Settings.Unique = !f.Settings.Unique
		}
	case 6:
		switch f.Kind {
		case schema.Integer:
			f.Kind = schema.Decimal
		case schema.Text:
			f.Kind, f.Settings.Unique = schema.LongText, false
		case schema.Select:
			f.Settings.Multiple = true
		}
	case 7:
		// Only a field that is hidden already can be deleted.
		if stored, ok := before.Field(f.ID); ok && stored.Hidden {
			change.DeleteFields = append(change.DeleteFields, f.ID)
			t.Fields = slices.Delete(t.Fields, i, i+1)
		} else {
			f.Hidden = true
		}
	case 8:
		j := m.r.IntN(len(t.Fields))
		t.Fields[i], t.Fields[j] = t.Fields[j], t.Fields[i]
	case 11:
		// The stored blocks of a type that the field does not accept stay.
		if f.Kind == schema.Blocks {
			f.Settings.BlockTypes = m.acceptedTypes()
		}
		if f.Kind == schema.Media {
			f.Settings.Kinds = pick(m, [][]schema.AssetKind{nil, {schema.AssetImage}, {schema.AssetImage, schema.AssetFile}})
		}
	case 9:
		t.Name = pick(m, []string{"product", "item", "thing"})
	case 10:
		// The new field takes the name of a field that changes its name.
		name := f.Name
		f.Name = fmt.Sprintf("r%d", m.next())
		added := m.newField()
		added.Name = name
		t.Fields = append(t.Fields, added)
	}
}

func copyValue(v any) any {
	switch v := v.(type) {
	case []string:
		return slices.Clone(v)
	case []uuid.UUID:
		return slices.Clone(v)
	default:
		return v
	}
}

func (s *mstate) clone() *mstate {
	if s == nil {
		return nil
	}
	out := &mstate{shared: maps.Clone(s.shared), langs: map[string]cells{}}
	for locale, c := range s.langs {
		out.langs[locale] = maps.Clone(c)
	}
	return out
}

// migrate gives the entry after the change of the type, by the rules of the
// spec.
func (m *model) migrate(before, after schema.ContentType, en *mentry) *mentry {
	out := &mentry{}
	movesToLanguages := false
	for _, f := range after.Fields {
		if old, ok := before.Field(f.ID); ok && f.Translated && !old.Translated {
			movesToLanguages = true
		}
	}
	for i, s := range en.states {
		n := s.clone()
		out.states[i] = n
		if n == nil {
			continue
		}
		if after.Translated() && (!before.Translated() || movesToLanguages) && len(n.langs) == 0 {
			n.langs[m.def] = cells{}
		}
		for _, old := range before.Fields {
			f, kept := after.Field(old.ID)
			if !kept {
				delete(n.shared, old.ID)
				for _, c := range n.langs {
					delete(c, old.ID)
				}
				continue
			}
			convert := func(v any) any {
				if f.Kind == schema.Select && f.Settings.Multiple && !old.Settings.Multiple {
					return []string{v.(string)}
				}
				return copyValue(v)
			}
			switch {
			case old.Translated && !f.Translated:
				if v, ok := n.langs[m.def][f.ID]; ok {
					n.shared[f.ID] = convert(v)
				}
				for _, c := range n.langs {
					delete(c, f.ID)
				}
			case !old.Translated && f.Translated:
				if v, ok := n.shared[f.ID]; ok {
					for _, c := range n.langs {
						c[f.ID] = convert(v)
					}
					delete(n.shared, f.ID)
				}
			case f.Translated:
				for _, c := range n.langs {
					if v, ok := c[f.ID]; ok {
						c[f.ID] = convert(v)
					}
				}
			default:
				if v, ok := n.shared[f.ID]; ok {
					n.shared[f.ID] = convert(v)
				}
			}
		}
		if !after.Translated() {
			n.langs = map[string]cells{}
		}
	}
	return out
}

// rows calls fn for each row that has the field in a state: the shared row, or
// one row for each language.
func rows(f schema.Field, s *mstate, fn func(locale string, c cells)) {
	if !f.Translated {
		fn("", s.shared)
		return
	}
	for locale, c := range s.langs {
		fn(locale, c)
	}
}

// problems tells which checks stop the change, as "kind field".
func problems(before, after schema.ContentType, entries []*mentry) []string {
	var out []string
	for _, f := range after.Fields {
		old, existed := before.Field(f.ID)
		moved := !existed || old.Translated != f.Translated
		if f.IsRequired() && (moved || !old.IsRequired()) {
			missing := false
			for _, en := range entries {
				if s := en.states[1]; s != nil {
					rows(f, s, func(_ string, c cells) { missing = missing || c[f.ID] == nil })
				}
			}
			if missing {
				out = append(out, fmt.Sprintf("%v %s",
					cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_MISSING_VALUES, f.Name))
			}
		}
		if f.IsUnique() && existed && (moved || !old.IsUnique()) {
			seen, twice := map[string]bool{}, false
			for _, en := range entries {
				for i, s := range en.states {
					if s == nil {
						continue
					}
					rows(f, s, func(locale string, c cells) {
						if v := c[f.ID]; v != nil {
							key := fmt.Sprintf("%d %s %v", i, locale, v)
							twice = twice || seen[key]
							seen[key] = true
						}
					})
				}
			}
			if twice {
				out = append(out, fmt.Sprintf("%v %s",
					cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_DUPLICATE_VALUES, f.Name))
			}
		}
	}
	slices.Sort(out)
	return out
}

// named gives the model entry in the form of the database.
func named(t schema.ContentType, en *mentry) entry {
	row := func(c cells) values {
		out := values{}
		for id, v := range c {
			f, ok := t.Field(id)
			if !ok {
				out["unknown "+id.String()] = v
				continue
			}
			out[f.Name] = v
		}
		return out
	}
	var out entry
	for i, s := range en.states {
		if s == nil {
			continue
		}
		n := &state{Shared: row(s.shared), Languages: languages{}}
		for locale, c := range s.langs {
			n.Languages[locale] = row(c)
		}
		if i == 0 {
			out.Draft = n
		} else {
			out.Published = n
		}
	}
	return out
}

func (m *model) compare(step string) {
	m.e.t.Helper()
	got := m.e.entries(m.name)
	if len(got) != len(m.entries) {
		m.e.t.Fatalf("%s: %d entries, want %d", step, len(got), len(m.entries))
	}
	t := m.e.typ(m.name)
	for id, en := range m.entries {
		if g, w := format(normalized(got[id])), format(normalized(named(t, en))); g != w {
			m.e.t.Fatalf("%s: entry %s\ngot  %s\nwant %s", step, id, g, w)
		}
	}
}

// insert adds a random entry that keeps the constraints.
func (m *model) insert() {
	t := m.e.typ(m.name)
	en := &mentry{}
	visible := []string{m.def}
	for _, l := range m.locales {
		if l != m.def && m.chance(50) {
			visible = append(visible, l)
		}
	}
	for i := range en.states {
		if m.chance(25) && (i == 0 || en.states[0] != nil) {
			continue
		}
		published := i == 1
		s := &mstate{shared: cells{}, langs: map[string]cells{}}
		if t.Translated() {
			for _, locale := range visible {
				// A published entry has a language.
				if locale == visible[0] && published || m.chance(75) {
					s.langs[locale] = cells{}
				}
			}
		}
		for _, f := range t.Fields {
			rows(f, s, func(_ string, c cells) {
				if published && f.IsRequired() || m.chance(75) {
					c[f.ID] = m.value(f)
				}
			})
		}
		en.states[i] = s
	}
	want := named(t, en)
	var id uuid.UUID
	m.e.tx(func(ctx context.Context, tx pgx.Tx) error {
		var err error
		id, err = schematest.InsertEntry(ctx, tx, t, want)
		return err
	})
	m.entries[id] = en
}

func (m *model) change(step string) (applied bool) {
	before := m.e.typ(m.name)
	change := schema.Change{Type: before.Named()}
	change.Type.Fields = slices.Clone(change.Type.Fields)
	for range 1 + m.r.IntN(3) {
		m.mutate(before, &change)
	}
	plan, err := m.e.engine.Plan(context.Background(), m.e.tenant, change)
	if err != nil {
		m.e.t.Fatalf("%s: plan: %v\n%+v", step, err, change)
	}
	if len(plan.Steps) == 0 {
		return false
	}

	// The names of the request give the IDs of the next type.
	next := change.Type
	next.Fields = slices.Clone(next.Fields)
	newIDs := map[string]uuid.UUID{}
	for i, f := range next.Fields {
		if f.ID == uuid.Nil() {
			newIDs[f.Name] = uuid.NewV7()
			next.Fields[i].ID = newIDs[f.Name]
		}
	}
	list := slices.Collect(maps.Values(m.entries))
	migrated := map[uuid.UUID]*mentry{}
	var moved []*mentry
	for id, en := range m.entries {
		migrated[id] = m.migrate(before, next, en)
		moved = append(moved, migrated[id])
	}
	want := problems(before, next, moved)
	var got []string
	for _, p := range plan.Problems {
		got = append(got, fmt.Sprintf("%v %s", p.Kind, p.Field))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		m.e.t.Fatalf("%s: %v (%d entries)\nproblems = %v\nwant       %v", step, stepNames(plan), len(list), got, want)
	}

	result, err := m.e.engine.Apply(context.Background(), m.e.tenant, change, plan.Hash, confirmed(plan), true)
	if len(want) > 0 {
		wantReason(m.e.t, step, err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED)
		return false
	}
	if err != nil {
		m.e.t.Fatalf("%s: apply %v: %v", step, stepNames(plan), err)
	}
	// The database gave its own IDs to the new fields.
	for name, id := range newIDs {
		stored := result.Fields[index(&result, name)].ID
		for _, en := range migrated {
			for _, s := range en.states {
				if s == nil {
					continue
				}
				for _, c := range append(slices.Collect(maps.Values(s.langs)), s.shared) {
					if v, ok := c[id]; ok {
						delete(c, id)
						c[stored] = v
					}
				}
			}
		}
	}
	m.entries, m.name = migrated, result.Name
	return true
}

func (m *model) languages(step string) {
	ctx := context.Background()
	t := m.e.t
	code := pick(m, []string{"sr", "de", "fr"})
	switch {
	case !slices.Contains(m.locales, code):
		_, err := m.e.engine.AddLocale(ctx, m.e.tenant, code, code)
		must(t, err)
		m.locales = append(m.locales, code)
	case code != m.def && m.hidden[code]:
		must(t, m.e.engine.DeleteLocale(ctx, m.e.tenant, code, code))
		m.locales = slices.DeleteFunc(m.locales, func(l string) bool { return l == code })
		delete(m.hidden, code)
		translatedType := m.e.typ(m.name).Translated()
		for _, en := range m.entries {
			for i, s := range en.states {
				if s == nil {
					continue
				}
				_, had := s.langs[code]
				delete(s.langs, code)
				if i == 1 && had && translatedType && len(s.langs) == 0 {
					en.states[i] = nil
				}
			}
		}
	case code != m.def && m.chance(50):
		_, err := m.e.engine.UpdateLocale(ctx, m.e.tenant, code, nil, new(true))
		must(t, err)
		m.hidden[code] = true
	case !m.hidden[code]:
		must(t, m.e.engine.SetDefaultLocale(ctx, m.e.tenant, code))
		m.def = code
	}
	m.e.check()
	m.compare(step + " languages")
}

func TestModel(t *testing.T) {
	steps := 90
	for _, seed := range []uint64{1, 2, 3, 4} {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			e := newEnv(t)
			m := &model{
				r: rand.New(rand.NewPCG(seed, 0)), e: e, //nolint:gosec // A fixed seed for a test.
				locales: []string{"en"}, def: "en", hidden: map[string]bool{},
				entries: map[uuid.UUID]*mentry{}, name: "product",
			}
			m.person = e.create("person", field("name", schema.Text))
			m.people = e.people("person")
			for range 2 {
				id := uuid.NewV7()
				e.tx(func(ctx context.Context, tx pgx.Tx) error {
					_, err := tx.Exec(ctx, "INSERT INTO assets (id, kind) VALUES ($1, 'image')", id)
					return err
				})
				m.assets = append(m.assets, id)
			}
			m.createBlockTypes()
			e.create("product", field("title", schema.Text), field("body", schema.Blocks, accepts(m.hero, m.card)))

			counts := map[string]int{}
			for i := range steps {
				step := fmt.Sprintf("seed %d step %d", seed, i)
				switch {
				case len(m.entries) < 3 || len(m.entries) < 8 && m.chance(20):
					m.insert()
					counts["entries"]++
					m.compare(step + " insert")
				case m.chance(5):
					id := pick(m, slices.SortedFunc(maps.Keys(m.entries), uuid.UUID.Compare))
					e.tx(func(ctx context.Context, tx pgx.Tx) error {
						_, err := tx.Exec(ctx, "DELETE FROM documents WHERE id = $1", id)
						return err
					})
					delete(m.entries, id)
				case m.chance(12):
					m.changeBlocks(step)
					counts["blocks"]++
					e.check()
					m.compare(step + " block type")
				case m.chance(15):
					m.languages(step)
					counts["languages"]++
				default:
					if m.change(step) {
						counts["applied"]++
					} else {
						counts["refused"]++
					}
					e.check()
					m.compare(step)
				}
			}
			t.Log(strings.ReplaceAll(fmt.Sprint(counts), "map", ""))
			if counts["applied"] < steps/4 {
				t.Errorf("too few changes: %v", counts)
			}
		})
	}
}
