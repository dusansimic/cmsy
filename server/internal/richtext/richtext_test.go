package richtext

import (
	"encoding/json"
	"errors"
	"html"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

func read(t testing.TB, text string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// full has each node and mark of the list.
const full = `{"type":"doc","content":[
	{"type":"heading","attrs":{"level":2},"content":[{"type":"text","text":"T"}]},
	{"type":"paragraph","content":[
		{"type":"text","text":"a","marks":[{"type":"bold"},{"type":"italic"},{"type":"strike"},{"type":"underline"}]},
		{"type":"hardBreak"},
		{"type":"text","text":"b","marks":[{"type":"code"}]},
		{"type":"text","text":"c","marks":[{"type":"link","attrs":{"href":"https://example.com","title":"x"}}]}]},
	{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph"}]}]},
	{"type":"orderedList","attrs":{"start":3,"type":"a"},"content":[{"type":"listItem","content":[
		{"type":"paragraph"},{"type":"blockquote","content":[{"type":"paragraph"}]}]}]},
	{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"x := 1"}]},
	{"type":"horizontalRule"},
	{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001"}},
	{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph"},
		{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000002"}}]}]},
	{"type":"blockquote","content":[
		{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001"}}]}]}`

func TestClean(t *testing.T) {
	in := read(t, full)
	out, err := Clean(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(any(out), in) {
		t.Errorf("the full document changed: %v", out)
	}

	for _, empty := range []string{
		`null`, `{"type":"doc"}`, `{"type":"doc","content":[]}`,
		`{"type":"doc","content":[{"type":"paragraph"},{"type":"paragraph","content":[{"type":"text","text":""}]}]}`,
	} {
		if out, err := Clean(read(t, empty)); err != nil || out != nil {
			t.Errorf("Clean(%s) = %v, %v; want nil", empty, out, err)
		}
	}

	// Attributes without a meaning go away.
	out, err = Clean(read(t, `{"type":"doc","extra":1,"content":[{"type":"paragraph","attrs":{"onclick":"x"},
		"content":[{"type":"text","text":"a","style":"x","marks":[{"type":"link","attrs":
		{"href":"/a","target":"_blank","rel":"x","class":"y","onmouseover":"z"}}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	want := `{"content":[{"content":[{"marks":[{"attrs":{"href":"/a"},"type":"link"}],"text":"a","type":"text"}],` +
		`"type":"paragraph"}],"type":"doc"}`
	if string(body) != want {
		t.Errorf("got %s", body)
	}

	inDoc := func(node string) string { return `{"type":"doc","content":[` + node + `]}` }
	inText := func(mark string) string {
		return inDoc(`{"type":"paragraph","content":[{"type":"text","text":"a","marks":[` + mark + `]}]}`)
	}
	for _, wrong := range []string{
		`"text"`, `[]`, `{"type":"paragraph"}`, `{"type":"doc","content":{}}`,
		inDoc(`{"type":"image","attrs":{"src":"x"}}`), inDoc(`{"type":"html"}`), inDoc(`{"type":"doc"}`),
		inDoc(`{"type":"text","text":"a"}`), inDoc(`{"type":"listItem","content":[{"type":"paragraph"}]}`),
		inDoc(`{"type":"heading","attrs":{"level":1}}`), inDoc(`{"type":"heading"}`),
		inDoc(`{"type":"heading","attrs":{"level":2.5}}`), inDoc(`{"type":"bulletList"}`), inDoc(`{"type":"blockquote"}`),
		inDoc(`{"type":"paragraph","content":[{"type":"paragraph"}]}`),
		inDoc(`{"type":"paragraph","content":[{"type":"text","text":1}]}`),
		inDoc(`{"type":"paragraph","content":[{"type":"text","text":"a\u0000"}]}`),
		inDoc(`{"type":"horizontalRule","content":[{"type":"paragraph"}]}`),
		inDoc(`{"type":"codeBlock","content":[{"type":"text","text":"a","marks":[{"type":"bold"}]}]}`),
		inDoc(`{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"horizontalRule"}]}]}`),
		inDoc(`{"type":"image"}`), inDoc(`{"type":"image","attrs":{"asset":"x"}}`),
		inDoc(`{"type":"image","attrs":{"asset":1}}`),
		inDoc(`{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001","src":""}}`),
		inDoc(`{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001","srcset":"x"}}`),
		inDoc(`{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001","href":"/a"}}`),
		inDoc(`{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001"},
			"content":[{"type":"paragraph"}]}`),
		inDoc(`{"type":"paragraph","content":[{"type":"image",
			"attrs":{"asset":"01890000-0000-7000-8000-000000000001"}}]}`),
		inDoc(`{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"image",
			"attrs":{"asset":"01890000-0000-7000-8000-000000000001"}}]}]}`),
		inText(`{"type":"textStyle"}`), inText(`{"type":"bold"},{"type":"bold"}`), inText(`"bold"`),
		inText(`{"type":"link"}`), inText(`{"type":"link","attrs":{"href":"javascript:alert(1)"}}`),
		inText(`{"type":"link","attrs":{"href":"/a","title":"a\u0000"}}`),
	} {
		if out, err := Clean(read(t, wrong)); !errors.Is(err, ErrInvalid) {
			t.Errorf("Clean(%s) = %v, %v; want ErrInvalid", wrong, out, err)
		}
	}
}

func TestPictures(t *testing.T) {
	// A picture alone is content. Other attributes go away, and the ID has one
	// form.
	out, err := Clean(read(t, `{"type":"doc","content":[{"type":"image","attrs":
		{"asset":"01890000-0000-7000-8000-00000000000A","alt":"x","src":null,"width":3}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(out)
	want := `{"content":[{"attrs":{"asset":"01890000-0000-7000-8000-00000000000a"},"type":"image"}],"type":"doc"}`
	if string(body) != want {
		t.Errorf("got %s", body)
	}

	out, err = Clean(read(t, full))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, id := range Assets(out) {
		got = append(got, id.String()[35:])
	}
	if strings.Join(got, "") != "121" {
		t.Errorf("Assets = %v", got)
	}
}

// nested is a document with a text inside count blockquotes.
func nested(count int) any {
	node := any(map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "a"}}})
	for range count {
		node = map[string]any{"type": "blockquote", "content": []any{node}}
	}
	return map[string]any{"type": "doc", "content": []any{node}}
}

func TestLimits(t *testing.T) {
	// The document, the blockquotes, the paragraph and the text.
	if _, err := Clean(nested(MaxDepth - 3)); err != nil {
		t.Error(err)
	}
	for _, count := range []int{MaxDepth - 2, 100_000} {
		if _, err := Clean(nested(count)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d blockquotes: %v", count, err)
		}
	}
	paragraph := func(length int) any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{
			"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": strings.Repeat("<", length)}},
		}}}
	}
	frame, err := Size(paragraph(0).(map[string]any))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Clean(paragraph(MaxBytes - frame)); err != nil {
		t.Error(err)
	}
	if _, err := Clean(paragraph(MaxBytes - frame + 1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	// The size is checked first, so nothing else of a large document is read.
	link := map[string]any{"type": "link", "attrs": map[string]any{"href": "javascript:x"}}
	huge := map[string]any{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{
			map[string]any{"type": "text", "text": "x", "marks": []any{link}},
		}},
		paragraph(2 * MaxBytes).(map[string]any)["content"].([]any)[0],
	}}
	if _, err := Clean(huge); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a huge document with a wrong link: %v", err)
	}
}

func TestSafeLink(t *testing.T) {
	// The web app tests its rules with the same file.
	file, err := os.ReadFile("testdata/links.json")
	if err != nil {
		t.Fatal(err)
	}
	var links struct{ Allowed, Refused []string }
	if err := json.Unmarshal(file, &links); err != nil {
		t.Fatal(err)
	}
	if len(links.Allowed) == 0 || len(links.Refused) == 0 {
		t.Fatal("the list of examples is empty")
	}
	for _, href := range links.Allowed {
		if !SafeLink(href) {
			t.Errorf("SafeLink(%q) = false", href)
		}
	}
	// JSON cannot have a text that is not UTF-8.
	for _, href := range append(links.Refused, "/"+strings.Repeat("a", maxHref), "\xff") {
		if SafeLink(href) {
			t.Errorf("SafeLink(%q) = true", href)
		}
	}
}

// dangerous reads an address as a careless website can do it, and tells if it
// runs code. It does not use the code of the check.
func dangerous(href string) bool {
	for {
		decoded := html.UnescapeString(href)
		if decoded == href {
			break
		}
		href = decoded
	}
	clean := strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, href))
	for _, scheme := range []string{"javascript:", "data:", "vbscript:"} {
		if strings.HasPrefix(clean, scheme) {
			return true
		}
	}
	return false
}

func links(node any, fn func(href string)) {
	switch v := node.(type) {
	case []any:
		for _, item := range v {
			links(item, fn)
		}
	case map[string]any:
		if href, ok := v["href"].(string); ok {
			fn(href)
		}
		for _, item := range v {
			links(item, fn)
		}
	}
}

func FuzzSafeLink(f *testing.F) {
	for _, seed := range []string{
		"https://example.com", "javascript:alert(1)", "&#106;avascript:x", "data&colon;x", "java\tscript:x", "/a",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, href string) {
		if SafeLink(href) && dangerous(href) {
			t.Errorf("%q is accepted", href)
		}
	})
}

// An accepted document is the same when it is checked again, and has no
// address that runs code.
func FuzzClean(f *testing.F) {
	f.Add(full)
	f.Add(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"a",
		"marks":[{"type":"link","attrs":{"href":"&#106;avascript:x"}}]}]}]}`)
	f.Fuzz(func(t *testing.T, text string) {
		var in any
		if json.Unmarshal([]byte(text), &in) != nil {
			return
		}
		out, err := Clean(in)
		if err != nil || out == nil {
			return
		}
		body, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Clean(read(t, string(body)))
		if err != nil || !reflect.DeepEqual(again, out) {
			t.Fatalf("checked again: %v, %v; first %s", again, err, body)
		}
		links(out, func(href string) {
			if dangerous(href) {
				t.Errorf("%q is in the document", href)
			}
		})
	})
}
