// The codec changes the value of a field between three forms: the JSON value of
// the API, the argument of a statement and the column that a query reads.

package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/richtext"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The hard limits. A draft cannot go over them.
const (
	maxText        = 500
	maxLongText    = 100_000
	maxSlug        = 200
	maxOptionValue = 100
	maxSelected    = 200
	maxTargets     = 100
)

var (
	slugPattern    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	integerPattern = regexp.MustCompile(`^-?[0-9]+$`)
)

// problem is why a value does not have the form of its field.
type problem struct {
	kind  cmsyv1.FieldErrorKind
	limit string
}

func wrongForm() *problem { return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_INVALID} }

func tooLong(limit int) *problem {
	return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TOO_LONG, limit: strconv.Itoa(limit)}
}

// decode reads a JSON value and gives the argument for the column. nil means no
// value. It checks only the form and the hard limits, because a draft can break
// the other rules of the field.
//
// The arguments are: string, []string (select with many values), []byte (rich
// text), int64, bool, time.Time, uuid.UUID and []uuid.UUID (relations and media).
// Blocks fields need the types, see decodeBlocks.
func decode(f schema.Field, value any) (any, *problem) {
	if value == nil {
		return nil, nil
	}
	switch f.Kind {
	case schema.Boolean:
		if v, ok := value.(bool); ok {
			return v, nil
		}
		return nil, wrongForm()
	case schema.RichText:
		return decodeRichText(value)
	case schema.Select:
		if f.Settings.Multiple {
			return decodeSelected(value)
		}
	case schema.Relation, schema.Media:
		if f.Settings.Multiple {
			return decodeTargets(value)
		}
	}

	text, ok := value.(string)
	if !ok || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, wrongForm()
	}
	if text == "" {
		return nil, nil
	}
	switch f.Kind {
	case schema.Text:
		return limited(text, maxText)
	case schema.LongText:
		return limited(text, maxLongText)
	case schema.Select:
		return limited(text, maxOptionValue)
	case schema.Slug:
		if len(text) > maxSlug {
			return nil, tooLong(maxSlug)
		}
		if !slugPattern.MatchString(text) {
			return nil, wrongForm()
		}
		return text, nil
	case schema.Integer:
		if !integerPattern.MatchString(text) {
			return nil, wrongForm()
		}
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, wrongForm()
		}
		return n, nil
	case schema.Decimal:
		if _, ok := schema.ParseDecimal(text); !ok {
			return nil, wrongForm()
		}
		return canonicalDecimal(text), nil
	case schema.Date:
		day, err := time.Parse(time.DateOnly, text)
		// Postgres has no year 0.
		if err != nil || day.Year() < 1 {
			return nil, wrongForm()
		}
		return text, nil
	case schema.DateTime:
		moment, err := time.Parse(time.RFC3339, text)
		if err != nil {
			return nil, wrongForm()
		}
		// Postgres keeps microseconds.
		moment = moment.UTC().Truncate(time.Microsecond)
		if !validYear(moment) {
			return nil, wrongForm()
		}
		return moment, nil
	case schema.Relation, schema.Media:
		id, err := uuid.Parse(text)
		if err != nil {
			return nil, wrongForm()
		}
		return id, nil
	default:
		return nil, wrongForm()
	}
}

// canonicalDecimal writes a decimal number as Postgres writes a numeric: no
// zeros before the first digit and no negative zero. The digits after the point
// stay.
func canonicalDecimal(text string) string {
	digits, negative := strings.CutPrefix(text, "-")
	whole, fraction, point := strings.Cut(digits, ".")
	if whole = strings.TrimLeft(whole, "0"); whole == "" {
		whole = "0"
	}
	out := whole
	if point {
		out += "." + fraction
	}
	if negative && strings.Trim(out, "0.") != "" {
		return "-" + out
	}
	return out
}

// jsonForm gives the JSON value of an argument of decode, in the form of the
// API. So two forms of one value are the same inside blocks.
func jsonForm(arg any) any {
	switch v := arg.(type) {
	case int64:
		return strconv.FormatInt(v, 10)
	case time.Time:
		return v.UTC().Format(time.RFC3339Nano)
	case uuid.UUID:
		return v.String()
	case []string:
		return anyList(v)
	case []uuid.UUID:
		out := make([]any, len(v))
		for i, id := range v {
			out[i] = id.String()
		}
		return out
	case []byte:
		// Written by decodeRichText.
		var doc map[string]any
		if err := json.Unmarshal(v, &doc); err != nil {
			return nil
		}
		return doc
	default:
		return v
	}
}

// validYear tells if the year has four digits, as RFC 3339 needs.
func validYear(t time.Time) bool { return t.Year() >= 1 && t.Year() <= 9999 }

func limited(text string, limit int) (any, *problem) {
	if utf8.RuneCountInString(text) > limit {
		return nil, tooLong(limit)
	}
	return text, nil
}

func decodeRichText(value any) (any, *problem) {
	doc, err := richtext.Clean(value)
	if errors.Is(err, richtext.ErrTooLarge) {
		return nil, tooLong(richtext.MaxBytes)
	}
	if err != nil {
		return nil, wrongForm()
	}
	if doc == nil {
		return nil, nil
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, wrongForm()
	}
	return body, nil
}

func decodeSelected(value any) (any, *problem) {
	list, ok := value.([]any)
	if !ok {
		return nil, wrongForm()
	}
	if len(list) > maxSelected {
		return nil, tooLong(maxSelected)
	}
	var out []string
	for _, item := range list {
		text, ok := item.(string)
		if !ok || text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || slices.Contains(out, text) {
			return nil, wrongForm()
		}
		if utf8.RuneCountInString(text) > maxOptionValue {
			return nil, tooLong(maxOptionValue)
		}
		out = append(out, text)
	}
	if out == nil {
		return nil, nil
	}
	return out, nil
}

func decodeTargets(value any) (any, *problem) {
	list, ok := value.([]any)
	if !ok {
		return nil, wrongForm()
	}
	if len(list) > maxTargets {
		return nil, tooLong(maxTargets)
	}
	var out []uuid.UUID
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			return nil, wrongForm()
		}
		id, err := uuid.Parse(text)
		if err != nil || slices.Contains(out, id) {
			return nil, wrongForm()
		}
		out = append(out, id)
	}
	if out == nil {
		return nil, nil
	}
	return out, nil
}

// selectColumn is how a query reads the column of a field in the table with the
// alias.
func selectColumn(f schema.Field, alias string) any {
	column := goqu.T(alias).Col(f.Name)
	switch f.Kind {
	case schema.Integer, schema.Decimal, schema.Relation, schema.Media:
		// As text, to keep the full precision.
		return goqu.L("?::text", column)
	case schema.Date:
		return goqu.L("to_char(?, 'YYYY-MM-DD')", column)
	default:
		return exp.Expression(column)
	}
}

// scanTarget is what Scan needs for the column of selectColumn.
func scanTarget(f schema.Field) any {
	switch {
	case f.Kind == schema.Boolean:
		return new(*bool)
	case f.Kind == schema.DateTime:
		return new(*time.Time)
	case f.HasReferences():
		return new([]byte)
	case f.Kind == schema.Select && f.Settings.Multiple:
		return new([]string)
	default:
		return new(*string)
	}
}

// jsonValue gives the JSON value of a scanned column. It returns false if there
// is no value.
func jsonValue(target any) (any, bool, error) {
	switch v := target.(type) {
	case **bool:
		if *v != nil {
			return **v, true, nil
		}
	case **time.Time:
		if *v != nil {
			return (*v).UTC().Format(time.RFC3339Nano), true, nil
		}
	case *[]byte:
		// A rich text or blocks.
		if *v != nil {
			var doc any
			if err := json.Unmarshal(*v, &doc); err != nil {
				return nil, false, fmt.Errorf("read a JSON value: %w", err)
			}
			return doc, true, nil
		}
	case *[]string:
		if *v != nil {
			return anyList(*v), true, nil
		}
	case **string:
		if *v != nil {
			return **v, true, nil
		}
	}
	return nil, false, nil
}

// anyList is a list in the form of JSON.
func anyList(list []string) []any {
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}
