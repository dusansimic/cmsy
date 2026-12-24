package richtext

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"uuid"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// allowed are the elements of the HTML and their attributes.
var allowed = map[string][]string{
	"p": nil, "h2": nil, "h3": nil, "h4": nil, "ul": nil, "ol": {"start", "type"}, "li": nil, "blockquote": nil,
	"pre": nil, "code": {"class"}, "hr": nil, "br": nil, "img": {"src", "alt", "width", "height", "loading"},
	"strong": nil, "em": nil, "s": nil, "u": nil, "a": {"href", "title"},
}

const pictureSrc = "https://example.com/p.png"

func testPictures(uuid.UUID) (Picture, bool) {
	return Picture{Src: pictureSrc, Alt: `"><script>`, Width: 4, Height: 3}, true
}

// parsed reads the HTML as a browser does, checks its elements and attributes,
// and gives its text.
func parsed(t *testing.T, markup string) string {
	t.Helper()
	nodes, err := html.ParseFragment(strings.NewReader(markup),
		&html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			text.WriteString(n.Data)
		case html.ElementNode:
			names, ok := allowed[n.Data]
			if !ok {
				t.Fatalf("the element %q in %q", n.Data, markup)
			}
			for _, a := range n.Attr {
				if a.Namespace != "" || !slices.Contains(names, a.Key) {
					t.Fatalf("the attribute %q of %q in %q", a.Key, n.Data, markup)
				}
				if a.Key == "href" && dangerous(a.Val) {
					t.Fatalf("the link %q in %q", a.Val, markup)
				}
				if a.Key == "src" && a.Val != pictureSrc {
					t.Fatalf("the source %q in %q", a.Val, markup)
				}
			}
		default:
			t.Fatalf("a node of the type %v in %q", n.Type, markup)
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return text.String()
}

// textOf is the text of a document.
func textOf(node any) string {
	m, _ := node.(map[string]any)
	out, _ := m["text"].(string)
	children, _ := m["content"].([]any)
	for _, child := range children {
		out += textOf(child)
	}
	return out
}

func TestHTML(t *testing.T) {
	doc := read(t, `{"type":"doc","content":[
		{"type":"heading","attrs":{"level":3},"content":[{"type":"text","text":"<T> & \"q\""}]},
		{"type":"paragraph","content":[
			{"type":"text","text":"a","marks":[{"type":"link","attrs":{"href":"/a","title":"\"x\""}},{"type":"bold"}]},
			{"type":"text","text":"b","marks":[{"type":"link","attrs":{"href":"/a","title":"\"x\""}}]},
			{"type":"hardBreak"},
			{"type":"text","text":"c","marks":[{"type":"link","attrs":{"href":"javascript:alert(1)"}}]}]},
		{"type":"orderedList","attrs":{"start":3,"type":"a"},"content":[{"type":"listItem","content":[{"type":"paragraph"}]}]},
		{"type":"codeBlock","attrs":{"language":"go"},"content":[{"type":"text","text":"\nx < 1\r\n"}]},
		{"type":"horizontalRule"},
		{"type":"image","attrs":{"asset":"01890000-0000-7000-8000-000000000001"}}]}`).(map[string]any)
	got := HTML(doc, testPictures)
	// A hard break without the link ends the link.
	want := `<h3>&lt;T&gt; &amp; &#34;q&#34;</h3>` +
		`<p><a href="/a" title="&#34;x&#34;"><strong>a</strong>b</a><br>c</p>` +
		`<ol start="3" type="a"><li><p></p></li></ol>` +
		"<pre><code class=\"language-go\">\nx &lt; 1&#13;\n</code></pre>" +
		`<hr><img src="` + pictureSrc + `" alt="&#34;&gt;&lt;script&gt;" width="4" height="3" loading="lazy">`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if text := parsed(t, got); text != textOf(doc) {
		t.Errorf("the text is %q", text)
	}
	// A picture that does not exist is left out.
	if got := HTML(doc, func(uuid.UUID) (Picture, bool) { return Picture{}, false }); strings.Contains(got, "<img") {
		t.Errorf("got %s", got)
	}
}

// The HTML of any stored document has only the allowed elements and attributes.
// For a document that Clean accepts, its text is the text of the document.
func FuzzHTML(f *testing.F) {
	f.Add(full)
	f.Add(`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"</p><script>\u0001\r",
		"marks":[{"type":"link","attrs":{"href":"/\"><img src=x onerror=a>","title":"\" onclick=\"x"}}]}]},
		{"type":"codeBlock","attrs":{"language":"x\" onclick=\"a"},"content":[{"type":"text","text":"\n</code></pre>"}]}]}`)
	f.Add(`{"type":"doc","content":[{"type":"script","content":[{"type":"text","text":"a","marks":[{"type":"<i>"}]}]},
		{"type":"heading","attrs":{"level":"1><script>"}},{"type":"orderedList","attrs":{"start":"1","type":"x"}}]}`)
	f.Fuzz(func(t *testing.T, text string) {
		var in any
		if json.Unmarshal([]byte(text), &in) != nil {
			return
		}
		if doc, ok := in.(map[string]any); ok {
			parsed(t, HTML(doc, testPictures))
		}
		clean, err := Clean(in)
		if err != nil || clean == nil {
			return
		}
		if got, want := parsed(t, HTML(clean, testPictures)), textOf(clean); got != want {
			t.Fatalf("the text is %q, want %q", got, want)
		}
	})
}
