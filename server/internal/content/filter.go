// The filters of the content API. All values of a request are arguments of the
// statement.

package content

import (
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The limits of filters.
const (
	MaxFilters  = 20
	maxInValues = 100
)

// The operators of filters.
const (
	OpEq       = "eq"
	OpNe       = "ne"
	OpIn       = "in"
	OpLt       = "lt"
	OpLte      = "lte"
	OpGt       = "gt"
	OpGte      = "gte"
	OpNull     = "null"
	OpContains = "contains"
)

// Filter is filter[name][op]=value.
type Filter struct{ Name, Op, Value string }

func (f Filter) param() string { return "filter[" + f.Name + "][" + f.Op + "]" }

// FilterOps gives the operators of the filters on a field.
func FilterOps(f schema.Field) []string {
	ordered := []string{OpEq, OpNe, OpIn, OpLt, OpLte, OpGt, OpGte, OpNull}
	switch f.Kind {
	case schema.Text, schema.Slug:
		return []string{OpEq, OpNe, OpIn, OpContains, OpNull}
	case schema.LongText:
		return []string{OpEq, OpNe, OpContains, OpNull}
	case schema.Integer, schema.Decimal, schema.Date, schema.DateTime:
		return ordered
	case schema.Boolean:
		return []string{OpEq, OpNe, OpNull}
	case schema.Select, schema.Relation, schema.Media:
		if f.Settings.Multiple {
			return []string{OpContains, OpNull}
		}
		return []string{OpEq, OpNe, OpIn, OpNull}
	default:
		return []string{OpNull}
	}
}

// SystemFilterOps gives the operators of the filters on id, published_at and
// updated_at.
func SystemFilterOps(name string) []string {
	if name == nameID {
		return []string{OpEq, OpNe, OpIn}
	}
	return FilterOps(schema.Field{Kind: schema.DateTime})
}

// conditions checks the filters and gives their conditions.
func (r *Reader) conditions(t schema.ContentType, filters []Filter) ([]condition, error) {
	if len(filters) > MaxFilters {
		return nil, wrongParam("filter", "at most %d filters", MaxFilters)
	}
	out := make([]condition, 0, len(filters))
	for _, f := range filters {
		c, err := r.condition(t, f)
		if err != nil {
			return nil, err
		}
		out = append(out, c...)
	}
	return out, nil
}

func (r *Reader) condition(t schema.ContentType, f Filter) ([]condition, error) {
	var (
		c   column
		ops []string
		ok  bool
	)
	switch f.Name {
	case nameID:
		c, ops = column{alias: documentAlias, field: schema.Field{Name: "id", Kind: schema.Relation}}, SystemFilterOps(f.Name)
	default:
		if c, ok = r.system(f.Name); ok {
			ops = SystemFilterOps(f.Name)
		} else if c, ok = r.fieldColumn(t, f.Name); ok {
			ops = FilterOps(c.field)
		} else {
			return nil, wrongParam(f.param(), "there is no field with this name")
		}
	}
	known := false
	for _, op := range ops {
		known = known || op == f.Op
	}
	if !known {
		return nil, wrongParam(f.param(), "this field has only the operators %s", strings.Join(ops, ", "))
	}

	var (
		where exp.Expression
		err   error
	)
	switch {
	case c.field.Linked():
		where, err = r.linked(c, f)
	case c.field.Kind == schema.Select && c.field.Settings.Multiple:
		where, err = selected(c, f)
	case c.field.Kind == schema.Blocks:
		where, err = r.blockFilter(c, f)
	case f.Op == OpNull:
		where, err = r.nullFilter(c, f)
	case f.Op == OpContains:
		where, err = textContains(c, f)
	default:
		where, err = r.compare(c, f)
	}
	if err != nil {
		return nil, err
	}
	out := []condition{func(query) exp.Expression { return where }}

	// The language of an entry is the first of two. This condition on both lets
	// Postgres use the index of a slug or of a unique field.
	if c.alias == languageAlias && len(r.codes) > 1 && (f.Op == OpEq || f.Op == OpIn) {
		args, err := filterArguments(c.field, f)
		if err != nil {
			return nil, err
		}
		out = append(out, func(q query) exp.Expression {
			return goqu.T(documentAlias).Col("id").In(
				postgres.From(goqu.T(q.typ.LanguageTable()).As("f")).Select(goqu.T("f").Col("doc_id")).Where(
					goqu.T("f").Col("state").Eq(string(q.state)),
					goqu.T("f").Col("locale").In(r.codes),
					goqu.T("f").Col(c.field.Name).In(args...),
				))
		})
	}
	return out, nil
}

// flag reads the value of the operator null.
func flag(f Filter) (bool, error) {
	switch f.Value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, wrongParam(f.param(), "the value is true or false")
	}
}

// argument gives the argument of a statement for a value in the form of the
// API. It returns false for a value that does not have the form of the field.
func argument(f schema.Field, value any) (exp.Expression, bool) {
	f.Settings.Multiple = false
	arg, problem := decode(f, value)
	if problem != nil {
		return nil, false
	}
	switch v := arg.(type) {
	case string:
		switch f.Kind {
		case schema.Decimal:
			return goqu.L("?::numeric", v), true
		case schema.Date:
			return goqu.L("?::date", v), true
		}
		return goqu.L("?::text", v), true
	case int64:
		return goqu.L("?::bigint", v), true
	case bool:
		// goqu writes a Go bool as IS TRUE, which is not the same.
		return goqu.L("?::boolean", v), true
	case time.Time:
		return goqu.L("?::timestamptz", v), true
	case uuid.UUID:
		return goqu.L("?::uuid", v), true
	default:
		return nil, false
	}
}

// filterValue gives the argument for one value of a filter.
func filterValue(f schema.Field, filter Filter, value string) (exp.Expression, error) {
	var in any = value
	if f.Kind == schema.Boolean {
		b, err := flag(Filter{Name: filter.Name, Op: filter.Op, Value: value})
		if err != nil {
			return nil, err
		}
		in = b
	}
	arg, ok := argument(f, in)
	if !ok {
		return nil, wrongParam(filter.param(), "%.40q is not a value of the field", value)
	}
	return arg, nil
}

// filterArguments gives the arguments of the values of eq, in and the
// comparisons.
func filterArguments(f schema.Field, filter Filter) ([]any, error) {
	list := []string{filter.Value}
	if filter.Op == OpIn {
		var ok bool
		if list, ok = SplitList(filter.Value); !ok {
			return nil, wrongParam(filter.param(), `a \ is only before a comma or another \`)
		}
		if len(list) > maxInValues {
			return nil, wrongParam(filter.param(), "at most %d values", maxInValues)
		}
	}
	out := make([]any, len(list))
	for i, value := range list {
		arg, err := filterValue(f, filter, value)
		if err != nil {
			return nil, err
		}
		out[i] = arg
	}
	return out, nil
}

// SplitList splits a list at its commas. "\," is a comma inside a value, and
// "\\" is a backslash. It returns false for another use of the backslash.
func SplitList(text string) ([]string, bool) {
	var (
		out    []string
		value  strings.Builder
		escape bool
	)
	for _, c := range []byte(text) {
		switch {
		case escape:
			if c != ',' && c != '\\' {
				return nil, false
			}
			value.WriteByte(c)
			escape = false
		case c == '\\':
			escape = true
		case c == ',':
			out = append(out, value.String())
			value.Reset()
		default:
			value.WriteByte(c)
		}
	}
	return append(out, value.String()), !escape
}

// compare is eq, ne, in and the comparisons of a column.
func (r *Reader) compare(c column, f Filter) (exp.Expression, error) {
	args, err := filterArguments(c.field, f)
	if err != nil {
		return nil, err
	}
	value := c.value()
	var where exp.Expression
	switch f.Op {
	case OpEq, OpNe:
		where = value.Eq(args[0])
	case OpIn:
		where = value.In(args...)
	case OpLt:
		return value.Lt(args[0]), nil
	case OpLte:
		return value.Lte(args[0]), nil
	case OpGt:
		return value.Gt(args[0]), nil
	default:
		return value.Gte(args[0]), nil
	}
	// A relation shows only the entries that the reader shows.
	if c.field.Kind == schema.Relation && c.alias != documentAlias {
		where = goqu.And(where, r.shownTarget(c.field, value))
	}
	// ne also has the entries without a value.
	if f.Op == OpNe {
		return goqu.L("(?) IS NOT TRUE", where), nil
	}
	return where, nil
}

func (r *Reader) nullFilter(c column, f Filter) (exp.Expression, error) {
	null, err := flag(f)
	if err != nil {
		return nil, err
	}
	value := c.value()
	if c.field.Kind == schema.Relation {
		// No value has no target.
		shown := r.shownTarget(c.field, value)
		if null {
			return goqu.L("NOT ?", shown), nil
		}
		return shown, nil
	}
	if null {
		return value.IsNull(), nil
	}
	return value.IsNotNull(), nil
}

// shownTarget tells if the reader shows the entry of id, which is a target of
// the relation field.
func (r *Reader) shownTarget(f schema.Field, id exp.Expression) exp.LiteralExpression {
	t, ok := r.w.typ(f.Settings.Target)
	if !ok || !r.Shows(t) {
		return goqu.L("false")
	}
	found := postgres.From(goqu.T(t.Table()).As("tc")).Select(goqu.L("1")).Where(
		goqu.T("tc").Col("doc_id").Eq(id),
		goqu.T("tc").Col("state").Eq(string(r.state)),
	)
	if hasLanguages(t) {
		found = found.Where(goqu.L("EXISTS ?", postgres.From(goqu.T(t.LanguageTable()).As("tl")).Select(goqu.L("1")).Where(
			goqu.T("tl").Col("doc_id").Eq(goqu.T("tc").Col("doc_id")),
			goqu.T("tl").Col("state").Eq(string(r.state)),
			goqu.T("tl").Col("locale").In(r.codes),
		)))
	}
	return goqu.L("EXISTS ?", found)
}

// linked is a filter on a relation or media field with many targets.
func (r *Reader) linked(c column, f Filter) (exp.Expression, error) {
	links := postgres.From(goqu.T("links").As("k")).Select(goqu.L("1")).Where(
		goqu.T("k").Col("source_id").Eq(goqu.T(documentAlias).Col("id")),
		goqu.T("k").Col("state").Eq(string(r.state)),
		goqu.T("k").Col("field_id").Eq(c.field.ID),
		goqu.T("k").Col("blocks_field_id").IsNull(),
	)
	// The language is that of the entry. A field of a type without languages
	// has no translated fields.
	if c.field.Translated {
		links = links.Where(goqu.T("k").Col("locale").Eq(goqu.T(languageAlias).Col("locale")))
	}
	target := goqu.T("k").Col(c.field.LinkColumn())
	if c.field.Kind == schema.Relation {
		links = links.Where(r.shownTarget(c.field, target))
	}
	if f.Op == OpNull {
		null, err := flag(f)
		if err != nil {
			return nil, err
		}
		if null {
			return goqu.L("NOT EXISTS ?", links), nil
		}
		return goqu.L("EXISTS ?", links), nil
	}
	single := c.field
	single.Settings.Multiple = false
	arg, err := filterValue(single, f, f.Value)
	if err != nil {
		return nil, err
	}
	return goqu.L("EXISTS ?", links.Where(target.Eq(arg))), nil
}

// selected is a filter on a select field with many values.
func selected(c column, f Filter) (exp.Expression, error) {
	value := c.value()
	if f.Op == OpNull {
		null, err := flag(f)
		if err != nil {
			return nil, err
		}
		if null {
			return goqu.L("coalesce(cardinality(?), 0) = 0", value), nil
		}
		return goqu.L("coalesce(cardinality(?), 0) > 0", value), nil
	}
	single := c.field
	single.Settings.Multiple = false
	arg, err := filterValue(single, f, f.Value)
	if err != nil {
		return nil, err
	}
	return goqu.L("? = ANY(?)", arg, value), nil
}

// blockFilter is null on a blocks field. Blocks of hidden types are no value.
func (r *Reader) blockFilter(c column, f Filter) (exp.Expression, error) {
	null, err := flag(f)
	if err != nil {
		return nil, err
	}
	shown := []string{}
	for _, t := range r.w.types {
		if t.Kind == schema.Block && !t.Hidden {
			shown = append(shown, t.ID.String())
		}
	}
	found := goqu.L(
		"EXISTS (SELECT FROM jsonb_array_elements(coalesce(?, '[]')) b(item) WHERE b.item->>'type' = ANY(?::text[]))",
		c.value(), goqu.Array(shown))
	if null {
		return goqu.L("NOT ?", found), nil
	}
	return found, nil
}

// textContains keeps the values with the text. Upper and lower case are the
// same.
func textContains(c column, f Filter) (exp.Expression, error) {
	if f.Value == "" || utf8.RuneCountInString(f.Value) > maxText || !utf8.ValidString(f.Value) ||
		strings.ContainsRune(f.Value, 0) {
		return nil, wrongParam(f.param(), "the value has 1 to %d characters", maxText)
	}
	return goqu.T(c.alias).Col(c.field.Name).ILike("%" + likeEscape.Replace(f.Value) + "%"), nil
}
