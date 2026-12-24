// The HTML of a document. Only this file writes HTML. It knows a fixed list of
// elements and attributes, escapes all text and checks the values again, so a
// stored document that is wrong cannot make other HTML.

package richtext

import (
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"uuid"
)

// Picture is what a website needs to show the picture of a document.
type Picture struct {
	Src, Alt string
	// Width and Height are 0 if they are not known.
	Width, Height int32
}

// Pictures finds the picture of an asset. It returns false for an asset that
// does not exist.
type Pictures func(asset uuid.UUID) (Picture, bool)

// WithPictures gives a copy of the document whose pictures also have the
// attributes src, alt, width and height.
func WithPictures(doc map[string]any, pictures Pictures) map[string]any {
	var walk func(node map[string]any, depth int) map[string]any
	walk = func(node map[string]any, depth int) map[string]any {
		out := maps.Clone(node)
		if node["type"] == "image" {
			attrs, _ := node["attrs"].(map[string]any)
			p, ok := picture(attrs, pictures)
			if !ok {
				return out
			}
			filled := maps.Clone(attrs)
			filled["src"], filled["alt"] = p.Src, p.Alt
			if p.Width > 0 && p.Height > 0 {
				filled["width"], filled["height"] = p.Width, p.Height
			}
			out["attrs"] = filled
			return out
		}
		if children, ok := node["content"].([]any); ok && depth < MaxDepth {
			list := slices.Clone(children)
			for i, child := range list {
				if m, ok := child.(map[string]any); ok {
					list[i] = walk(m, depth+1)
				}
			}
			out["content"] = list
		}
		return out
	}
	return walk(doc, 1)
}

func picture(attrs map[string]any, pictures Pictures) (Picture, bool) {
	text, _ := attrs["asset"].(string)
	id, err := uuid.Parse(text)
	if err != nil {
		return Picture{}, false
	}
	return pictures(id)
}

// HTML writes a stored document as HTML.
func HTML(doc map[string]any, pictures Pictures) string {
	w := writer{pictures: pictures}
	w.children(doc, 1)
	return w.out.String()
}

type writer struct {
	out      strings.Builder
	pictures Pictures
}

// escape also keeps a carriage return, which an HTML parser would change.
func escape(text string) string { return strings.ReplaceAll(html.EscapeString(text), "\r", "&#13;") }

func (w *writer) open(name string, attributes ...string) {
	w.out.WriteString("<" + name)
	for i := 0; i+1 < len(attributes); i += 2 {
		w.out.WriteString(" " + attributes[i] + `="` + escape(attributes[i+1]) + `"`)
	}
	w.out.WriteString(">")
}

func (w *writer) close(name string) { w.out.WriteString("</" + name + ">") }

func (w *writer) element(name string, node map[string]any, depth int, attributes ...string) {
	w.open(name, attributes...)
	w.children(node, depth)
	w.close(name)
}

// link is the link mark of a text node, with an address that is safe.
type link struct{ href, title string }

func linkOf(node map[string]any) link {
	marks, _ := node["marks"].([]any)
	for _, m := range marks {
		mark, _ := m.(map[string]any)
		if mark["type"] != "link" {
			continue
		}
		attrs, _ := mark["attrs"].(map[string]any)
		href, _ := attrs["href"].(string)
		if !SafeLink(href) {
			return link{}
		}
		title, _ := attrs["title"].(string)
		return link{href: href, title: title}
	}
	return link{}
}

// The elements of the marks, from the outer one to the inner one.
var markElements = []struct{ mark, element string }{
	{"bold", "strong"}, {"italic", "em"}, {"strike", "s"}, {"underline", "u"}, {"code", "code"},
}

// children writes the content of a node. Text nodes next to each other with the
// same link are one link.
func (w *writer) children(node map[string]any, depth int) {
	if depth >= MaxDepth {
		return
	}
	children, _ := node["content"].([]any)
	var open link
	end := func() {
		if open.href != "" {
			w.close("a")
			open = link{}
		}
	}
	for _, c := range children {
		child, _ := c.(map[string]any)
		if kind := child["type"]; kind != "text" && kind != "hardBreak" {
			end()
			w.node(child, depth+1)
			continue
		}
		if next := linkOf(child); next != open {
			end()
			if next.href != "" {
				attributes := []string{"href", next.href}
				if next.title != "" {
					attributes = append(attributes, "title", next.title)
				}
				w.open("a", attributes...)
				open = next
			}
		}
		w.inline(child)
	}
	end()
}

// inline writes a text or a hard break with its marks, without the link.
func (w *writer) inline(node map[string]any) {
	has := map[any]bool{}
	marks, _ := node["marks"].([]any)
	for _, m := range marks {
		mark, _ := m.(map[string]any)
		if name, ok := mark["type"].(string); ok {
			has[name] = true
		}
	}
	for _, m := range markElements {
		if has[m.mark] {
			w.open(m.element)
		}
	}
	if node["type"] == "hardBreak" {
		w.open("br")
	} else {
		text, _ := node["text"].(string)
		w.out.WriteString(escape(text))
	}
	for _, m := range slices.Backward(markElements) {
		if has[m.mark] {
			w.close(m.element)
		}
	}
}

// node writes a node that is not inline.
func (w *writer) node(node map[string]any, depth int) {
	attrs, _ := node["attrs"].(map[string]any)
	switch node["type"] {
	case "paragraph":
		w.element("p", node, depth)
	case "heading":
		level, ok := integer(attrs["level"], 2, 4)
		if !ok {
			level = 2
		}
		w.element("h"+strconv.Itoa(int(level)), node, depth)
	case "bulletList":
		w.element("ul", node, depth)
	case "orderedList":
		var list []string
		if start, ok := integer(attrs["start"], 0, maxStart); ok {
			list = append(list, "start", strconv.Itoa(int(start)))
		}
		switch style, _ := attrs["type"].(string); style {
		case "1", "a", "A", "i", "I":
			list = append(list, "type", style)
		}
		w.element("ol", node, depth, list...)
	case "listItem":
		w.element("li", node, depth)
	case "blockquote":
		w.element("blockquote", node, depth)
	case "codeBlock":
		var class []string
		if language, ok := attrs["language"].(string); ok && len(language) <= maxLanguage &&
			languagePattern.MatchString(language) {
			class = []string{"class", "language-" + language}
		}
		w.open("pre")
		w.element("code", node, depth, class...)
		w.close("pre")
	case "horizontalRule":
		w.open("hr")
	case "image":
		p, ok := picture(attrs, w.pictures)
		if !ok {
			return
		}
		attributes := []string{"src", p.Src, "alt", p.Alt}
		if p.Width > 0 && p.Height > 0 {
			attributes = append(attributes, "width", strconv.Itoa(int(p.Width)), "height", strconv.Itoa(int(p.Height)))
		}
		w.open("img", append(attributes, "loading", "lazy")...)
	}
}
