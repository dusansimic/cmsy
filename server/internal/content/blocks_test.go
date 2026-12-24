package content

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// Fixed IDs, so that the seeds of the fuzz test name real types and fields.
func testID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("01890000-0000-7000-8000-%012d", n))
}

// testBlocks is a catalog with a card, a hero with cards inside, a hidden type
// and a type that the field does not accept.
func testBlocks() (*catalog, schema.Field) {
	field := func(n int, kind schema.FieldKind, change ...func(*schema.Field)) schema.Field {
		f := schema.Field{ID: testID(n), Name: fmt.Sprintf("f%d", n), Kind: kind}
		for _, c := range change {
			c(&f)
		}
		return f
	}
	multiple := func(f *schema.Field) { f.Settings.Multiple = true }
	hidden := func(f *schema.Field) { f.Hidden = true }
	accepts := func(types ...int) func(*schema.Field) {
		return func(f *schema.Field) {
			for _, n := range types {
				f.Settings.BlockTypes = append(f.Settings.BlockTypes, testID(n))
			}
		}
	}
	block := func(n int, fields ...schema.Field) schema.ContentType {
		return schema.ContentType{ID: testID(n), Kind: schema.Block, Fields: fields}
	}
	card := block(1,
		field(10, schema.Text), field(11, schema.Integer), field(12, schema.Decimal), field(13, schema.Date),
		field(14, schema.DateTime), field(15, schema.Boolean), field(16, schema.Select, multiple),
		field(17, schema.Media), field(18, schema.Relation, multiple), field(19, schema.RichText),
		field(20, schema.Text, hidden),
	)
	hero := block(2, field(21, schema.Text), field(22, schema.Blocks, accepts(1)),
		field(23, schema.Media, multiple), field(24, schema.Blocks, accepts(1), hidden))
	gone := block(3, field(30, schema.Text))
	gone.Hidden = true
	other := block(4, field(40, schema.Text))
	return &catalog{types: []schema.ContentType{card, hero, gone, other}},
		field(50, schema.Blocks, accepts(1, 2, 3))
}

// found collects the references of a decoded value without the code of the
// server. The IDs of the test fields are unique, so the kind of a value comes
// from its key.
func found(c *catalog, value any) []string {
	kinds := map[string]schema.FieldKind{}
	for _, t := range c.types {
		for _, f := range t.Fields {
			kinds[f.ID.String()] = f.Kind
		}
	}
	var out []string
	var blocks func(value any)
	blocks = func(value any) {
		list, _ := value.([]any)
		for _, item := range list {
			b, _ := item.(map[string]any)
			data, _ := b["data"].(map[string]any)
			for key, v := range data {
				n := 0
				add := func(id any) {
					out = append(out, fmt.Sprintf("%s %s %d %v", b["id"], key, n, id))
					n++
				}
				switch kinds[key] {
				case schema.Relation, schema.Media:
					if ids, ok := v.([]any); ok {
						for _, id := range ids {
							add(id)
						}
					} else {
						add(v)
					}
				case schema.RichText:
					var walk func(node any)
					walk = func(node any) {
						switch node := node.(type) {
						case []any:
							for _, child := range node {
								walk(child)
							}
						case map[string]any:
							if id, ok := node["asset"]; ok {
								add(id)
							}
							walk(node["attrs"])
							walk(node["content"])
						}
					}
					walk(v)
				case schema.Blocks:
					blocks(v)
				}
			}
		}
	}
	blocks(value)
	slices.Sort(out)
	return out
}

func asJSON(t testing.TB, value any) string {
	t.Helper()
	body, err := encodeJSON(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func fromJSON(text string) (any, bool) {
	var out any
	err := json.Unmarshal([]byte(text), &out)
	return out, err == nil
}

// The decoder never panics. An accepted value is the same when it is decoded
// again, also against itself, and its references are complete.
func FuzzDecodeBlocks(f *testing.F) {
	id := func(n int) string { return testID(n).String() }
	block := func(n, typ int, data string) string {
		return fmt.Sprintf(`{"id":%q,"type":%q,"data":{%s}}`, id(n), id(typ), data)
	}
	value := func(n int, text string) string { return fmt.Sprintf(`%q:%s`, id(n), text) }
	rich := `{"type":"doc","content":[{"type":"image","attrs":{"asset":"` + id(60) + `"}},` +
		`{"type":"blockquote","content":[{"type":"image","attrs":{"asset":"` + id(60) + `"}}]}]}`
	card := block(100, 1, strings.Join([]string{
		value(10, `"a<b"`), value(11, `"007"`), value(12, `"-0.50"`), value(13, `"2026-01-02"`),
		value(14, `"2026-01-02T03:04:05.1234567+02:00"`), value(15, `false`), value(16, `["a","b"]`),
		value(17, `"`+id(60)+`"`), value(18, `["`+id(61)+`","`+id(62)+`"]`), value(19, rich),
	}, ","))
	hero := block(101, 2, value(22, "["+card+"]")+","+value(23, `["`+id(60)+`"]`))
	hiddenParts := block(101, 2, value(24, "["+block(103, 1, value(20, `"kept"`))+"]")+","+value(22, "[]"))
	for _, seed := range []string{
		"[]", "null", "{}", "[" + hero + "]", "[" + card + "," + hero + "]", "[" + hiddenParts + "]",
		"[" + block(102, 3, value(30, `"x"`)) + "]", "[" + block(104, 4, "") + "]", "[" + card + "," + card + "]",
		"[" + block(105, 2, value(22, "["+block(106, 2, value(22, "["+card+"]"))+"]")) + "]",
		`[{"id":1,"type":null,"data":[]}]`,
	} {
		f.Add("["+hero+"]", seed)
		f.Add(seed, seed)
	}
	c, blocksField := testBlocks()
	f.Fuzz(func(t *testing.T, storedText, text string) {
		stored, ok := fromJSON(storedText)
		if !ok {
			return
		}
		in, ok := fromJSON(text)
		if !ok {
			return
		}
		out, d := c.decodeBlocks(blocksField, in, stored)
		if len(d.problems) > 0 || d.outdated || out == nil {
			return
		}
		body := asJSON(t, out)
		if len(body) > maxBlocksBytes {
			t.Fatalf("%d bytes are accepted", len(body))
		}
		refs := c.references(blocksField, out)
		got := make([]string, 0, len(refs))
		for _, r := range refs {
			got = append(got, fmt.Sprintf("%s %s %d %v", r.block, r.field.ID, r.position, r.target))
			if r.asset != (r.field.Kind != schema.Relation) {
				t.Errorf("a wrong kind of reference: %+v", r)
			}
		}
		slices.Sort(got)
		if want := found(c, out); !slices.Equal(got, want) {
			t.Fatalf("references = %q\nwant %q\nof %s", got, want, body)
		}
		// The client sends back the answer, which has no hidden parts.
		read, _ := fromJSON(body)
		for _, sent := range []any{read, c.prune(read, shown)} {
			again, d := c.decodeBlocks(blocksField, sent, read)
			if len(d.problems) > 0 || d.outdated || asJSON(t, again) != body {
				t.Fatalf("decoded again: %s, %+v, %v\nfirst %s", asJSON(t, again), d.problems, d.outdated, body)
			}
		}
	})
}

// A block of a type that the field does not accept stays in its list, and does
// not go to another list.
func TestDecodeBlocksNotAccepted(t *testing.T) {
	c, f := testBlocks()
	other := block{id: testID(100), typ: testID(4), data: map[string]any{}}
	hero := block{id: testID(101), typ: testID(2), data: map[string]any{}}
	stored := []any{other.json(), hero.json()}
	if _, d := c.decodeBlocks(f, []any{hero.json(), other.json()}, stored); len(d.problems) > 0 {
		t.Errorf("a stored block: %+v", d.problems)
	}
	hero.data = map[string]any{testID(22).String(): []any{other.json()}}
	if _, d := c.decodeBlocks(f, []any{hero.json()}, stored); len(d.problems) != 1 || d.problems[0].block != other.id {
		t.Errorf("a moved block: %+v", d.problems)
	}
	if _, d := c.decodeBlocks(f, []any{other.json()}, nil); len(d.problems) != 1 {
		t.Errorf("a new block: %+v", d.problems)
	}
}

// The values of hidden fields and of blocks of hidden types stay with their
// block, also after a move to another level.
func TestDecodeBlocksKeepsHiddenParts(t *testing.T) {
	c, f := testBlocks()
	card := block{id: testID(100), typ: testID(1), data: map[string]any{
		testID(10).String(): "a", testID(20).String(): "secret", testID(99).String(): "of a deleted field",
	}}
	hidden := block{id: testID(102), typ: testID(3), data: map[string]any{testID(30).String(): "x"}}
	hero := block{id: testID(101), typ: testID(2), data: map[string]any{
		testID(22).String(): []any{card.json()},
	}}
	stored := []any{hero.json(), hidden.json()}

	sent := c.prune(stored, shown)
	list := blocksOf(sent)
	inner := blocksOf(list[0].data[testID(22).String()])[0]
	if len(inner.data) != 1 || len(list[1].data) != 0 {
		t.Fatalf("the answer has hidden parts: %s", asJSON(t, sent))
	}
	// Without a key, the client does not know the value: it does not remove it.
	cards := list[0].data
	list[0].data = map[string]any{}
	if _, d := c.decodeBlocks(f, []any{list[0].json()}, stored); !d.outdated {
		t.Error("a missing key of a stored value")
	}
	// The card moves out of the hero, whose list is now empty.
	cards[testID(22).String()] = nil
	list[0].data = cards
	out, d := c.decodeBlocks(f, []any{list[1].json(), inner.json(), list[0].json()}, stored)
	if len(d.problems) > 0 || d.outdated {
		t.Fatalf("problems: %+v, %v", d.problems, d.outdated)
	}
	delete(card.data, testID(99).String())
	hero.data = map[string]any{}
	want := []any{hidden.json(), card.json(), hero.json()}
	if !reflect.DeepEqual(out, any(want)) {
		t.Errorf("got  %s\nwant %s", asJSON(t, out), asJSON(t, want))
	}
}
