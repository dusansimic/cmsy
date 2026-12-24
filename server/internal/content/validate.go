// The rules that a draft must keep before it is published.

package content

import (
	"context"
	"fmt"
	"math/big"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

func fieldError(
	f schema.Field, locale string, kind cmsyv1.FieldErrorKind, limit string,
) *cmsyv1.FieldError {
	return &cmsyv1.FieldError{FieldId: f.ID.String(), Locale: locale, Kind: kind, Limit: limit}
}

// validate gives what stops the publishing of the version: the shared fields,
// and the translated fields of the locales, with all values inside blocks. v is
// the draft as it goes to the website. The unique fields need the database, see
// duplicates.
func (c *catalog) validate(t schema.ContentType, v *version, locales []string) []*cmsyv1.FieldError {
	var out []*cmsyv1.FieldError
	// root is the blocks field of the entry for a value inside a block, and
	// block is that block.
	var check func(f schema.Field, value any, ok bool, locale string, root, block uuid.UUID)
	report := func(f schema.Field, locale string, root, block uuid.UUID, p problem) {
		e := fieldError(f, locale, p.kind, p.limit)
		inBlock(e, root, block)
		out = append(out, e)
	}
	check = func(f schema.Field, value any, ok bool, locale string, root, block uuid.UUID) {
		switch {
		case !ok:
			if f.IsRequired() {
				report(f, locale, root, block, problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_REQUIRED})
			}
		case f.Kind != schema.Blocks:
			if p := checkValue(f, value); p != nil {
				report(f, locale, root, block, *p)
			}
		default:
			if root == uuid.Nil() {
				root = f.ID
			}
			for _, b := range blocksOf(value) {
				if !f.AcceptsBlock(b.typ) {
					report(f, locale, root, b.id, problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_BLOCK_TYPE})
				}
				bt, _ := c.blockType(b.typ)
				for _, inner := range bt.Fields {
					if !inner.Hidden {
						value, ok := b.data[inner.ID.String()]
						check(inner, value, ok, locale, root, b.id)
					}
				}
			}
		}
	}
	row := func(fields []schema.Field, locale string, row values) {
		for _, f := range fields {
			value, ok := row[f.ID]
			check(f, value, ok, locale, uuid.Nil(), uuid.Nil())
		}
	}
	row(visibleFields(t, false), "", v.shared)
	for _, locale := range locales {
		row(visibleFields(t, true), locale, v.locales[locale])
	}
	return out
}

// inBlock adds the place of a value inside a block to its error. A value outside
// blocks has the nil block.
func inBlock(e *cmsyv1.FieldError, root, block uuid.UUID) {
	if block != uuid.Nil() {
		e.BlockId, e.BlocksFieldId = block.String(), root.String()
	}
}

// wrongAssets finds the files of a kind that their field does not accept, in
// the shared fields and in the translated fields of the locales, with all
// values inside blocks. A picture of a rich text must be an image.
func (w *work) wrongAssets(
	ctx context.Context, t schema.ContentType, v *version, locales []string,
) ([]*cmsyv1.FieldError, error) {
	ids := w.assetIDs(t, v)
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := w.q.ListAssetKinds(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the kinds of the assets: %w", err)
	}
	kinds := map[uuid.UUID]schema.AssetKind{}
	for _, r := range rows {
		kinds[r.ID] = schema.AssetKind(r.Kind)
	}
	var out []*cmsyv1.FieldError
	// A picture can be two times in one text.
	type place struct {
		locale              string
		field, block, asset uuid.UUID
	}
	seen := map[place]bool{}
	check := func(fields []schema.Field, locale string, row values) {
		for _, f := range fields {
			for _, r := range w.references(f, row[f.ID]) {
				at := place{locale: locale, field: r.field.ID, block: r.block, asset: r.target}
				fits := r.field.Accepts(kinds[r.target])
				if r.field.Kind == schema.RichText {
					fits = kinds[r.target] == schema.AssetImage
				}
				if !r.asset || fits || seen[at] {
					continue
				}
				seen[at] = true
				e := fieldError(r.field, locale, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_ASSET_KIND, "")
				e.EntryId = r.target.String()
				inBlock(e, f.ID, r.block)
				out = append(out, e)
			}
		}
	}
	check(visibleFields(t, false), "", v.shared)
	for _, locale := range locales {
		check(visibleFields(t, true), locale, v.locales[locale])
	}
	return out, nil
}

// checkValue checks one JSON value against the rules of its field.
func checkValue(f schema.Field, value any) *problem {
	s := f.Settings
	switch f.Kind {
	case schema.Text:
		text, _ := value.(string)
		return checkText(s, text)
	case schema.LongText:
		text, _ := value.(string)
		if s.MaxLength > 0 && utf8.RuneCountInString(text) > int(s.MaxLength) {
			return tooLong(int(s.MaxLength))
		}
	case schema.Integer:
		text, _ := value.(string)
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return wrongForm()
		}
		if s.MinInt != nil && n < *s.MinInt {
			return tooSmall(strconv.FormatInt(*s.MinInt, 10))
		}
		if s.MaxInt != nil && n > *s.MaxInt {
			return tooLarge(strconv.FormatInt(*s.MaxInt, 10))
		}
	case schema.Decimal:
		text, _ := value.(string)
		return checkDecimal(s, text)
	case schema.Select:
		list, ok := value.([]any)
		if !ok {
			list = []any{value}
		}
		for _, item := range list {
			if !slices.ContainsFunc(s.Options, func(o schema.Option) bool { return o.Value == item }) {
				return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_OPTION}
			}
		}
	}
	return nil
}

func tooSmall(limit string) *problem {
	return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TOO_SMALL, limit: limit}
}

func tooLarge(limit string) *problem {
	return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_TOO_LARGE, limit: limit}
}

func checkText(s schema.Settings, text string) *problem {
	if s.MaxLength > 0 && utf8.RuneCountInString(text) > int(s.MaxLength) {
		return tooLong(int(s.MaxLength))
	}
	if s.Pattern != "" {
		// The pattern is for the full value. The schema engine checked it.
		pattern, err := regexp.Compile("^(?:" + s.Pattern + ")$")
		if err != nil || !pattern.MatchString(text) {
			return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_PATTERN}
		}
	}
	switch s.Format {
	case "email":
		address, err := mail.ParseAddress(text)
		if err != nil || address.Address != text {
			return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_EMAIL}
		}
	case "url":
		u, err := url.Parse(text)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
			strings.ContainsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return &problem{kind: cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_URL}
		}
	}
	return nil
}

func checkDecimal(s schema.Settings, text string) *problem {
	n, ok := schema.ParseDecimal(text)
	if !ok {
		return wrongForm()
	}
	limit := func(bound string, sign int) bool {
		var b *big.Rat
		if b, ok = schema.ParseDecimal(bound); !ok {
			return false
		}
		return n.Cmp(b) == sign
	}
	if limit(s.MinDecimal, -1) {
		return tooSmall(s.MinDecimal)
	}
	if limit(s.MaxDecimal, 1) {
		return tooLarge(s.MaxDecimal)
	}
	return nil
}

// duplicates finds unique values of the draft that another published entry has.
func (w *work) duplicates(
	ctx context.Context, t schema.ContentType, id uuid.UUID, locales []string,
) ([]*cmsyv1.FieldError, error) {
	var out []*cmsyv1.FieldError
	for _, f := range t.Fields {
		if f.Hidden || !f.IsUnique() || f.Translated && len(locales) == 0 {
			continue
		}
		table, locale := t.Table(), goqu.L("''::text")
		on := []goqu.Expression{
			goqu.T("other").Col("state").Eq(string(published)),
			goqu.T("other").Col(f.Name).Eq(goqu.T("mine").Col(f.Name)),
			goqu.T("other").Col("doc_id").Neq(goqu.T("mine").Col("doc_id")),
		}
		where := []goqu.Expression{
			goqu.T("mine").Col("doc_id").Eq(id),
			goqu.T("mine").Col("state").Eq(string(draft)),
		}
		if f.Translated {
			table, locale = t.LanguageTable(), goqu.L("?", goqu.T("mine").Col("locale"))
			on = append(on, goqu.T("other").Col("locale").Eq(goqu.T("mine").Col("locale")))
			where = append(where, goqu.T("mine").Col("locale").In(locales))
		}
		ds := postgres.From(goqu.T(table).As("mine")).
			Join(goqu.T(table).As("other"), goqu.On(on...)).
			Select(locale, goqu.T("other").Col("doc_id")).
			Where(where...)
		found, err := collect(ctx, w.tx, ds, func(row pgx.CollectableRow) (*cmsyv1.FieldError, error) {
			var (
				code  string
				other uuid.UUID
			)
			err := row.Scan(&code, &other)
			e := fieldError(f, code, cmsyv1.FieldErrorKind_FIELD_ERROR_KIND_NOT_UNIQUE, "")
			e.EntryId = other.String()
			return e, err
		})
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}
