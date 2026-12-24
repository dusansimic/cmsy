//go:build integration

// Lists with random filters and sort orders, over all pages, compared with a
// simple evaluation in Go.
package server

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"
)

// item is what the website sees of one entry: the values by language.
type item struct {
	id        string
	published time.Time
	updated   time.Time
	shared    obj
	locales   map[string]obj
}

// view gives the values that a request with the language sees, and false if the
// entry is not in its list.
func (e item) view(locale string, fallback bool) (obj, bool) {
	values, ok := e.locales[locale]
	if !ok && fallback {
		values, ok = e.locales["en"]
	}
	if !ok {
		return nil, false
	}
	out := obj{"id": e.id, "published_at": e.published, "updated_at": e.updated}
	for name, value := range e.shared {
		out[name] = value
	}
	for name, value := range values {
		out[name] = value
	}
	return out, true
}

// compare compares two values of one field. Both are not nil.
func compare(a, b any) int {
	switch x := a.(type) {
	case string:
		return strings.Compare(x, b.(string))
	case int:
		return cmp.Compare(x, b.(int))
	case time.Time:
		return x.Compare(b.(time.Time))
	case bool:
		y := b.(bool)
		switch {
		case x == y:
			return 0
		case y:
			return -1
		default:
			return 1
		}
	default:
		panic("unknown value")
	}
}

// modelFilter is filter[name][op] with its values in the form of the model.
type modelFilter struct {
	name, op string
	text     string
	values   []any
}

func (f modelFilter) matches(row obj) bool {
	value := row[f.name]
	switch f.op {
	case "null":
		return (value == nil) == f.values[0].(bool)
	case "ne":
		return value == nil || compare(value, f.values[0]) != 0
	case "contains":
		if list, ok := value.([]string); ok {
			return slices.Contains(list, f.values[0].(string))
		}
		text, ok := value.(string)
		return ok && strings.Contains(text, strings.ToLower(f.values[0].(string)))
	}
	if value == nil {
		return false
	}
	c := compare(value, f.values[0])
	switch f.op {
	case "eq":
		return c == 0
	case "in":
		return slices.ContainsFunc(f.values, func(v any) bool { return compare(value, v) == 0 })
	case "lt":
		return c < 0
	case "lte":
		return c <= 0
	case "gt":
		return c > 0
	default:
		return c >= 0
	}
}

func TestAPIListModel(t *testing.T) {
	c := newSite(t)
	a := c.app
	thing := c.makeType("thing", textField("title")).GetId()
	c.makeType("item", textField("name"), slugField(translated), textField("title", translated),
		integerField("n"), decimalField("d"), booleanField("b"), dateField("day"), dateTimeField("at"),
		selectField("color", false, "red", "green", "blue"), selectField("tags", true, "x", "y", "z"),
		relationField("ref", thing, false), relationField("refs", thing, true))
	c.alter("thing", publicType)
	c.alter("item", publicType)

	// Two targets are published, one is not, so it does not count.
	var targets []string
	for i := range 3 {
		e := c.mustCreate("thing", obj{"title": "t" + strconv.Itoa(i)}, nil)
		if i < 2 {
			c.mustPublish(e)
		}
		targets = append(targets, e.GetId())
	}

	// The same seed for each run, so that a failure can be done again.
	random := rand.New(rand.NewPCG(7, 11)) //nolint:gosec // test data
	words := []string{"ab", "abc", "b", "ba", "cab", "d"}
	word := func() string { return words[random.IntN(len(words))] }
	maybe := func(shared obj, name string, value any) {
		if random.IntN(4) > 0 {
			shared[name] = value
		}
	}
	instants := []string{"2025-01-01T00:00:00Z", "2025-06-01T12:30:00.000001Z", "2026-01-01T00:00:00Z"}
	days := []string{"2025-01-01", "2025-06-01", "2026-01-01"}
	var items []*item
	for i := range 45 {
		e := &item{shared: obj{}, locales: map[string]obj{}}
		request := obj{}
		set := func(name string, sent, model any) {
			request[name], e.shared[name] = sent, model
		}
		if random.IntN(4) > 0 {
			w := word()
			set("name", w, w)
		}
		if random.IntN(4) > 0 {
			n := random.IntN(5) - 2
			set("n", strconv.Itoa(n), n)
		}
		if random.IntN(4) > 0 {
			d := random.IntN(5)
			set("d", strconv.Itoa(d)+".50", d*100+50)
		}
		if random.IntN(4) > 0 {
			b := random.IntN(2) == 0
			set("b", b, b)
		}
		if random.IntN(4) > 0 {
			d := days[random.IntN(3)]
			set("day", d, d)
		}
		if random.IntN(4) > 0 {
			at := instants[random.IntN(3)]
			moment, err := time.Parse(time.RFC3339Nano, at)
			must(t, err)
			set("at", at, moment)
		}
		if random.IntN(4) > 0 {
			color := []string{"red", "green", "blue"}[random.IntN(3)]
			set("color", color, color)
		}
		if random.IntN(4) > 0 {
			tags := []string{"x", "y", "z"}[:1+random.IntN(3)]
			sent := []any{}
			for _, tag := range tags {
				sent = append(sent, tag)
			}
			set("tags", sent, slices.Clone(tags))
		}
		if random.IntN(4) > 0 {
			target := random.IntN(3)
			request["ref"] = targets[target]
			if target < 2 {
				e.shared["ref"] = targets[target]
			}
		}
		if random.IntN(3) > 0 {
			first := random.IntN(3)
			chosen := []any{targets[first]}
			if random.IntN(2) == 0 {
				chosen = append(chosen, targets[(first+1)%3])
			}
			request["refs"] = chosen
			var seen []string
			for _, id := range chosen {
				if id != targets[2] {
					seen = append(seen, id.(string))
				}
			}
			if seen != nil {
				e.shared["refs"] = seen
			}
		}
		languages := map[string]obj{}
		for _, code := range [][]string{{"en"}, {"sr"}, {"en", "sr"}, {"en", "sr"}}[random.IntN(4)] {
			values := obj{"slug": code + "-" + strconv.Itoa(i)}
			maybe(values, "title", word())
			languages[code] = values
			e.locales[code] = values
		}
		entry := c.put("item", request, languages)
		e.id = entry.GetId()
		items = append(items, e)
	}
	// The times come from the server.
	for _, e := range items {
		locale := "en"
		if e.locales[locale] == nil {
			locale = "sr"
		}
		got := a.read(t, "", "/content/item/"+e.id+"?locale="+locale)
		var err error
		e.published, err = time.Parse(time.RFC3339Nano, got["published_at"].(string))
		must(t, err)
		e.updated, err = time.Parse(time.RFC3339Nano, got["updated_at"].(string))
		must(t, err)
	}

	pick := func(list []string) string { return list[random.IntN(len(list))] }
	ordered := []string{"eq", "ne", "in", "lt", "lte", "gt", "gte", "null"}
	filter := func() (modelFilter, string) {
		name := pick([]string{
			"name", "title", "slug", "n", "d", "b", "day", "at", "color", "tags", "ref", "refs", "id",
			"published_at",
		})
		f := modelFilter{name: name}
		// gives a value as the request has it and as the model has it.
		var value func() (string, any)
		switch name {
		case "name", "title":
			f.op = pick([]string{"eq", "ne", "in", "contains", "null"})
			value = func() (string, any) { w := word(); return w, w }
		case "slug":
			f.op = pick([]string{"eq", "ne", "in"})
			value = func() (string, any) {
				s := pick([]string{"en", "sr"}) + "-" + strconv.Itoa(random.IntN(20))
				return s, s
			}
		case "n":
			f.op = pick(ordered)
			value = func() (string, any) { n := random.IntN(5) - 2; return strconv.Itoa(n), n }
		case "d":
			f.op = pick(ordered)
			value = func() (string, any) { d := random.IntN(5); return strconv.Itoa(d) + ".5", d*100 + 50 }
		case "b":
			f.op = pick([]string{"eq", "ne", "null"})
			value = func() (string, any) { b := random.IntN(2) == 0; return strconv.FormatBool(b), b }
		case "day":
			f.op = pick(ordered)
			value = func() (string, any) { d := days[random.IntN(3)]; return d, d }
		case "at":
			f.op = pick(ordered)
			value = func() (string, any) {
				at := instants[random.IntN(3)]
				moment, err := time.Parse(time.RFC3339Nano, at)
				must(t, err)
				return at, moment
			}
		case "color":
			f.op = pick([]string{"eq", "ne", "in", "null"})
			value = func() (string, any) { color := pick([]string{"red", "green", "blue"}); return color, color }
		case "tags":
			f.op = pick([]string{"contains", "null"})
			value = func() (string, any) { tag := pick([]string{"x", "y", "z"}); return tag, tag }
		case "ref":
			f.op = pick([]string{"eq", "ne", "in", "null"})
			value = func() (string, any) { id := pick(targets); return id, id }
		case "refs":
			f.op = pick([]string{"contains", "null"})
			value = func() (string, any) { id := pick(targets); return id, id }
		case "id":
			f.op = pick([]string{"eq", "ne", "in"})
			value = func() (string, any) { id := items[random.IntN(len(items))].id; return id, id }
		case "published_at":
			f.op = pick(ordered)
			value = func() (string, any) {
				p := items[random.IntN(len(items))].published
				return p.Format(time.RFC3339Nano), p
			}
		}
		switch f.op {
		case "null":
			null := random.IntN(2) == 0
			f.text, f.values = strconv.FormatBool(null), []any{null}
		case "in":
			var texts []string
			for range 1 + random.IntN(3) {
				text, v := value()
				texts, f.values = append(texts, text), append(f.values, v)
			}
			f.text = strings.Join(texts, ",")
		default:
			text, v := value()
			f.text, f.values = text, []any{v}
		}
		// A target that the website does not show is no value.
		if (name == "ref" || name == "refs") && f.op != "null" {
			for i, v := range f.values {
				if v == targets[2] {
					f.values[i] = uuid.NewV4().String()
				}
			}
		}
		return f, "filter[" + name + "][" + f.op + "]"
	}

	sortable := []string{"name", "title", "slug", "n", "d", "b", "day", "at", "color", "published_at", "updated_at", "id"}
	for round := range 150 {
		params := []string{}
		locale := pick([]string{"en", "sr"})
		fallback := random.IntN(2) == 0
		if locale != "en" || random.IntN(2) == 0 {
			params = append(params, "locale", locale)
		}
		if fallback {
			params = append(params, "fallback", "default")
		}
		var filters []modelFilter
		used := map[string]bool{}
		for range []int{0, 0, 1, 1, 1, 2, 3}[random.IntN(7)] {
			f, name := filter()
			if !used[name] {
				used[name] = true
				filters = append(filters, f)
				params = append(params, name, f.text)
			}
		}
		var sorts []string
		for _, i := range random.Perm(len(sortable))[:random.IntN(4)] {
			name := sortable[i]
			if random.IntN(2) == 0 {
				name = "-" + name
			}
			sorts = append(sorts, name)
		}
		if sorts != nil {
			params = append(params, "sort", strings.Join(sorts, ","))
		} else {
			sorts = []string{"-published_at"}
		}

		var rows []obj
		for _, e := range items {
			row, ok := e.view(locale, fallback)
			for _, f := range filters {
				ok = ok && f.matches(row)
			}
			if ok {
				rows = append(rows, row)
			}
		}
		slices.SortFunc(rows, func(x, y obj) int {
			descending := false
			for _, name := range sorts {
				name, descending = strings.CutPrefix(name, "-")
				if name == "id" {
					break
				}
				a, b := x[name], y[name]
				c := 0
				switch {
				case a == nil && b == nil:
				case a == nil:
					return 1
				case b == nil:
					return -1
				default:
					c = compare(a, b)
				}
				if descending {
					c = -c
				}
				if c != 0 {
					return c
				}
			}
			c := strings.Compare(x["id"].(string), y["id"].(string))
			if descending {
				c = -c
			}
			return c
		})
		want := []string{}
		for _, row := range rows {
			want = append(want, row["id"].(string))
		}

		got := []string{}
		params = append(params, "limit", strconv.Itoa([]int{1, 2, 7, 100}[random.IntN(4)]), "fields", "name")
		cursor := ""
		for page := 0; page == 0 || cursor != ""; page++ {
			next := params
			if cursor != "" {
				next = append(slices.Clone(params), "cursor", cursor)
			}
			body := a.read(t, "", "/content/item"+query(next...))
			for _, e := range data(body) {
				got = append(got, e["id"].(string))
			}
			cursor, _ = body["next_cursor"].(string)
			if page > len(items) {
				t.Fatalf("round %d: the pages do not end: %v", round, params)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("round %d with %v:\ngot  %v\nwant %v", round, params, got, want)
		}
	}
}
