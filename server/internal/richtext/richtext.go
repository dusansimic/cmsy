// Package richtext checks the JSON document of a rich text field. It accepts a
// fixed list of the nodes, marks and attributes of the Tiptap StarterKit, so
// that the document is safe to show on a website. A picture is the node "image"
// with the ID of an asset of the media library, not with an address.
package richtext

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"
)

const (
	// MaxBytes is the largest size of a document as compact JSON.
	MaxBytes = 500_000
	// MaxDepth is the largest number of nodes inside each other, with the
	// document and the text.
	MaxDepth = 20

	// maxInput is the largest size of a document as it comes in. It can have
	// attributes that Clean removes.
	maxInput = 2 * MaxBytes
	// maxDecodings is how many times HTML entities in a link are decoded.
	maxDecodings = 3

	maxHref     = 2048
	maxTitle    = 500
	maxLanguage = 40
	maxStart    = 1_000_000
)

var (
	// ErrInvalid means that the document has a node, a mark, an attribute or a
	// link that is not allowed.
	ErrInvalid = errors.New("the rich text is not valid")
	// ErrTooLarge means that the document has more than MaxBytes.
	ErrTooLarge = errors.New("the rich text is too large")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// content tells which nodes a node can have.
type content int

const (
	noContent content = iota
	blocks            // one or more blocks
	inlines           // text and hard breaks
	items             // one or more list items
	itemBody          // a paragraph, then blocks
	codeText          // text without marks
)

var nodes = map[string]content{
	"paragraph":      inlines,
	"heading":        inlines,
	"bulletList":     items,
	"orderedList":    items,
	"listItem":       itemBody,
	"blockquote":     blocks,
	"codeBlock":      codeText,
	"horizontalRule": noContent,
	"image":          noContent,
	"hardBreak":      noContent,
	"text":           noContent,
}

var languagePattern = regexp.MustCompile(`^[A-Za-z0-9_+#.-]+$`)

// Clean checks a document that was read from JSON. It returns the document with
// only the known attributes, in the form that cmsy stores. A document without
// content, which has at most empty paragraphs, gives nil.
func Clean(doc any) (map[string]any, error) {
	if doc == nil {
		return nil, nil
	}
	root, ok := doc.(map[string]any)
	if !ok || root["type"] != "doc" {
		return nil, invalid("it is not a document")
	}
	// Before all other checks, so that a large document costs little.
	switch size, err := Size(root); {
	case err != nil:
		return nil, err
	case size > maxInput:
		return nil, ErrTooLarge
	}
	children, err := list(root["content"])
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(children))
	empty := true
	for _, child := range children {
		n, kind, err := node(child, 2)
		if err != nil {
			return nil, err
		}
		if !isBlock(kind) {
			return nil, invalid("a %s cannot be in the document", kind)
		}
		if kind != "paragraph" || n["content"] != nil {
			empty = false
		}
		out = append(out, n)
	}
	if empty {
		return nil, nil
	}
	clean := map[string]any{"type": "doc", "content": out}
	size, err := Size(clean)
	if err != nil {
		return nil, err
	}
	if size > MaxBytes {
		return nil, ErrTooLarge
	}
	return clean, nil
}

// Size is the number of bytes of the document as compact JSON.
func Size(doc map[string]any) (int, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return 0, invalid("it is not JSON")
	}
	// Encode adds a new line.
	return buf.Len() - 1, nil
}

func isBlock(kind string) bool {
	switch kind {
	case "text", "hardBreak", "listItem":
		return false
	default:
		return true
	}
}

func list(value any) ([]any, error) {
	if value == nil {
		return nil, nil
	}
	out, ok := value.([]any)
	if !ok {
		return nil, invalid("the content is not a list")
	}
	return out, nil
}

// node checks one node. depth is its level, where the document is 1. A text
// node without text gives nil.
func node(value any, depth int) (map[string]any, string, error) {
	in, ok := value.(map[string]any)
	if !ok {
		return nil, "", invalid("a node is not an object")
	}
	kind, _ := in["type"].(string)
	allowed, ok := nodes[kind]
	if !ok {
		return nil, "", invalid("the node %.40q is not allowed", kind)
	}
	if depth > MaxDepth {
		return nil, "", invalid("the nodes are more than %d levels deep", MaxDepth)
	}
	out := map[string]any{"type": kind}

	attrs, _ := in["attrs"].(map[string]any)
	clean, err := attributes(kind, attrs)
	if err != nil {
		return nil, "", err
	}
	if len(clean) > 0 {
		out["attrs"] = clean
	}

	if kind == "text" {
		text, ok := in["text"].(string)
		if !ok || !validString(text) {
			return nil, "", invalid("a text is not valid")
		}
		// The editor does not accept an empty text node.
		if text == "" {
			return nil, kind, nil
		}
		out["text"] = text
	}
	if kind == "text" || kind == "hardBreak" {
		found, err := marks(in["marks"])
		if err != nil {
			return nil, "", err
		}
		if len(found) > 0 {
			out["marks"] = found
		}
	}

	children, err := list(in["content"])
	if err != nil {
		return nil, "", err
	}
	if allowed == noContent {
		if len(children) > 0 {
			return nil, "", invalid("a %s has no content", kind)
		}
		return out, kind, nil
	}
	kept := make([]any, 0, len(children))
	for _, value := range children {
		child, childKind, err := node(value, depth+1)
		if err != nil {
			return nil, "", err
		}
		if child == nil {
			continue
		}
		if !fits(allowed, childKind, len(kept)) {
			return nil, "", invalid("a %s cannot be in a %s", childKind, kind)
		}
		if allowed == codeText && child["marks"] != nil {
			return nil, "", invalid("a code block has no marks")
		}
		kept = append(kept, child)
	}
	if len(kept) == 0 && (allowed == blocks || allowed == items || allowed == itemBody) {
		return nil, "", invalid("a %s needs content", kind)
	}
	if len(kept) > 0 {
		out["content"] = kept
	}
	return out, kind, nil
}

// fits tells if a node can be the child at the position.
func fits(parent content, child string, position int) bool {
	switch parent {
	case blocks:
		return isBlock(child)
	case inlines:
		return child == "text" || child == "hardBreak"
	case items:
		return child == "listItem"
	case itemBody:
		if position == 0 {
			return child == "paragraph"
		}
		return isBlock(child)
	case codeText:
		return child == "text"
	default:
		return false
	}
}

// integer reads a whole number. Numbers of JSON are float64.
func integer(value any, least, most int) (float64, bool) {
	n, ok := value.(float64)
	if !ok || n != math.Trunc(n) || n < float64(least) || n > float64(most) {
		return 0, false
	}
	return n, true
}

// attributes keeps the attributes that have a meaning.
func attributes(kind string, in map[string]any) (map[string]any, error) {
	out := map[string]any{}
	switch kind {
	case "image":
		// An address would let the document show a file from anywhere.
		for _, name := range []string{"src", "srcset", "href"} {
			if in[name] != nil {
				return nil, invalid("a picture has an asset, not an address")
			}
		}
		text, _ := in["asset"].(string)
		id, err := uuid.Parse(text)
		if err != nil {
			return nil, invalid("a picture needs the ID of an asset")
		}
		out["asset"] = id.String()
	case "heading":
		level, ok := integer(in["level"], 2, 4)
		if !ok {
			return nil, invalid("a heading has the level 2, 3 or 4")
		}
		out["level"] = level
	case "orderedList":
		if start, ok := integer(in["start"], 0, maxStart); ok && start != 1 {
			out["start"] = start
		}
		switch style, _ := in["type"].(string); style {
		case "1", "a", "A", "i", "I":
			out["type"] = style
		}
	case "codeBlock":
		if language, ok := in["language"].(string); ok && len(language) <= maxLanguage &&
			languagePattern.MatchString(language) {
			out["language"] = language
		}
	}
	return out, nil
}

func marks(value any) ([]any, error) {
	in, err := list(value)
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(in))
	seen := map[string]bool{}
	for _, value := range in {
		mark, ok := value.(map[string]any)
		if !ok {
			return nil, invalid("a mark is not an object")
		}
		kind, _ := mark["type"].(string)
		clean := map[string]any{"type": kind}
		switch kind {
		case "bold", "italic", "strike", "underline", "code":
		case "link":
			attrs, _ := mark["attrs"].(map[string]any)
			href, _ := attrs["href"].(string)
			if !SafeLink(href) {
				return nil, invalid("a link has an address that is not allowed")
			}
			link := map[string]any{"href": href}
			if title, ok := attrs["title"].(string); ok && title != "" {
				if !validString(title) || utf8.RuneCountInString(title) > maxTitle {
					return nil, invalid("the title of a link is not valid")
				}
				link["title"] = title
			}
			clean["attrs"] = link
		default:
			return nil, invalid("the mark %.40q is not allowed", kind)
		}
		if seen[kind] {
			return nil, invalid("a text has the mark %s two times", kind)
		}
		seen[kind] = true
		out = append(out, clean)
	}
	return out, nil
}

// validString tells if Postgres can store the text.
func validString(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// SafeLink tells if a link address is http, https, mailto, tel or relative. An
// address that starts with "//" goes to another website, so it is not relative.
// Browsers skip some characters, read "\" as "/", and HTML decodes entities, so
// the check also reads the address in those forms. An address that still
// changes after some decodings is not allowed. The web app has the same rules
// (rich-text.ts). The tests of both use testdata/links.json.
func SafeLink(href string) bool {
	if href == "" || len(href) > maxHref || !utf8.ValidString(href) {
		return false
	}
	for range maxDecodings + 1 {
		if !safeAddress(href) {
			return false
		}
		decoded := html.UnescapeString(href)
		if decoded == href {
			return true
		}
		href = decoded
	}
	return false
}

func safeAddress(address string) bool {
	unsafe := func(r rune) bool { return r == '\\' || unicode.IsControl(r) || unicode.IsSpace(r) }
	if strings.ContainsFunc(address, unsafe) || strings.HasPrefix(address, "//") {
		return false
	}
	// A colon before the path, the query and the fragment ends a scheme.
	head := address
	if end := strings.IndexAny(address, "/?#"); end >= 0 {
		head = address[:end]
	}
	scheme, _, found := strings.Cut(head, ":")
	if !found {
		return true
	}
	for _, allowed := range []string{"http", "https", "mailto", "tel"} {
		// The length check stops letters that only fold to these letters.
		if len(scheme) == len(allowed) && strings.EqualFold(scheme, allowed) {
			return true
		}
	}
	return false
}

// Assets gives the IDs of the pictures of a document that Clean made, in the
// order of the document. An ID can be there more than one time.
func Assets(doc map[string]any) []uuid.UUID {
	var out []uuid.UUID
	var visit func(n map[string]any)
	visit = func(n map[string]any) {
		if n["type"] == "image" {
			attrs, _ := n["attrs"].(map[string]any)
			text, _ := attrs["asset"].(string)
			if id, err := uuid.Parse(text); err == nil {
				out = append(out, id)
			}
		}
		children, _ := n["content"].([]any)
		for _, child := range children {
			if c, ok := child.(map[string]any); ok {
				visit(c)
			}
		}
	}
	visit(doc)
	return out
}
