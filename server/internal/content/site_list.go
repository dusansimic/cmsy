// The lists of the content API: sort orders and cursors.

package content

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"uuid"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The limits of one list request.
const (
	maxSortKeys = 3
	// MaxCursor is longer than a cursor with the longest values.
	MaxCursor = 50_000
)

// The names that sorts and filters have besides the fields.
const (
	nameID        = "id"
	namePublished = "published_at"
	nameUpdated   = "updated_at"
)

// ListRequest is which entries of a type a request wants.
type ListRequest struct {
	Filters []Filter
	// Sort are names of fields, with "-" before the name for the descending
	// order. Empty is "-published_at".
	Sort []string
	// Cursor is the next value of the page before.
	Cursor string
	Limit  int
}

// Page is one page of a list.
type Page struct {
	IDs []uuid.UUID
	// Next is the cursor of the next page. It is empty after the last page.
	Next string
}

// column is a column of a query that has the value of a name.
type column struct {
	alias string
	// field has the name of the column and the kind of its value.
	field    schema.Field
	nullable bool
}

func (c column) value() exp.LiteralExpression { return goqu.L("?", goqu.T(c.alias).Col(c.field.Name)) }

// system gives the column of id, published_at or updated_at.
func (r *Reader) system(name string) (column, bool) {
	out := column{alias: documentAlias, field: schema.Field{Kind: schema.DateTime}}
	switch name {
	case namePublished:
		// A draft that was never published has no time.
		out.field.Name, out.nullable = "first_published_at", r.view.Draft
	case nameUpdated:
		out.field.Name = "published_at"
		if r.view.Draft {
			out.field.Name = "updated_at"
		}
	default:
		return out, false
	}
	return out, true
}

// fieldColumn gives the column of a visible field of the type.
func (r *Reader) fieldColumn(t schema.ContentType, name string) (column, bool) {
	i := slices.IndexFunc(t.Fields, func(f schema.Field) bool { return f.Name == name && !f.Hidden })
	if i < 0 {
		return column{}, false
	}
	out := column{alias: sharedAlias, field: t.Fields[i], nullable: true}
	if out.field.Translated {
		out.alias = languageAlias
	}
	return out, true
}

// Sortable tells if a list can have the order of the field.
func Sortable(f schema.Field) bool {
	switch f.Kind {
	case schema.Text, schema.Slug, schema.Integer, schema.Decimal, schema.Boolean, schema.Date, schema.DateTime:
		return true
	case schema.Select:
		return !f.Settings.Multiple
	default:
		return false
	}
}

// sortOrder is one name of the sort.
type sortOrder struct {
	column     column
	descending bool
}

// sortOrders reads the sort. The ID is always the last key, so it is not in the
// result: idDescending is its direction.
func (r *Reader) sortOrders(t schema.ContentType, sort []string) (keys []sortOrder, idDescending bool, err error) {
	if len(sort) == 0 {
		sort = []string{"-" + namePublished}
	}
	if len(sort) > maxSortKeys {
		return nil, false, wrongParam("sort", "at most %d names", maxSortKeys)
	}
	seen := map[string]bool{}
	byID := false
	for _, item := range sort {
		name, descending := strings.CutPrefix(item, "-")
		if seen[name] {
			return nil, false, wrongParam("sort", "a name is there two times")
		}
		seen[name] = true
		var (
			c  column
			ok bool
		)
		if name != nameID {
			if c, ok = r.system(name); !ok {
				if c, ok = r.fieldColumn(t, name); !ok || !Sortable(c.field) {
					return nil, false, wrongParam("sort", "there is no field %.40q to sort by", name)
				}
			}
		}
		// Nothing after the ID changes the order.
		if byID {
			continue
		}
		idDescending = descending
		if name == nameID {
			byID = true
			continue
		}
		keys = append(keys, sortOrder{column: c, descending: descending})
	}
	return keys, idDescending, nil
}

// cursorBody is the content of a cursor: the values of the sort keys of the last
// entry and its ID.
type cursorBody struct {
	// Hash is of the request without the position. A cursor works only with the
	// same request.
	Hash   string    `json:"h"`
	Values []any     `json:"k"`
	ID     uuid.UUID `json:"i"`
}

// requestHash names the list that a cursor is a position of.
func (r *Reader) requestHash(t schema.ContentType, req ListRequest) string {
	filters := slices.Clone(req.Filters)
	slices.SortFunc(filters, func(a, b Filter) int {
		return strings.Compare(a.Name+"\x00"+a.Op+"\x00"+a.Value, b.Name+"\x00"+b.Op+"\x00"+b.Value)
	})
	// Strings, numbers and booleans always have a JSON form.
	body, _ := json.Marshal([]any{t.ID, filters, req.Sort, r.locale, r.view.Fallback, r.view.Draft})
	sum := sha256.Sum256(body)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

func encodeCursor(c cursorBody) (string, error) {
	body, err := encodeJSON(c)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(body), nil
}

// readCursor checks every part of a cursor, because a client can change it. Its
// values only go into statements as arguments.
func readCursor(token, hash string, keys []sortOrder) (cursorBody, []exp.Expression, error) {
	wrong := wrongParam("cursor", "the cursor is wrong")
	var out cursorBody
	if len(token) > MaxCursor {
		return out, nil, wrong
	}
	body, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || json.Unmarshal(body, &out) != nil {
		return out, nil, wrong
	}
	if out.Hash != hash {
		return out, nil, wrongParam("cursor", "the cursor is of a request with other parameters")
	}
	if len(out.Values) != len(keys) {
		return out, nil, wrong
	}
	last := make([]exp.Expression, len(keys))
	for i, k := range keys {
		if out.Values[i] == nil {
			if !k.column.nullable {
				return out, nil, wrong
			}
			continue
		}
		arg, ok := argument(k.column.field, out.Values[i])
		if !ok {
			return out, nil, wrong
		}
		last[i] = arg
	}
	return out, last, nil
}

// List gives the IDs of one page of the entries of the type that the reader
// shows.
func (r *Reader) List(ctx context.Context, t schema.ContentType, req ListRequest) (Page, error) {
	var page Page
	if !r.Shows(t) {
		return page, nil
	}
	keys, idDescending, err := r.sortOrders(t, req.Sort)
	if err != nil {
		return page, err
	}
	q := r.query(t)
	if q.where, err = r.conditions(t, req.Filters); err != nil {
		return page, err
	}
	order := make([]orderKey, len(keys))
	columns := []any{goqu.T(documentAlias).Col("id")}
	for i, k := range keys {
		order[i] = orderKey{value: k.column.value(), descending: k.descending, nullable: k.column.nullable}
		columns = append(columns, selectColumn(k.column.field, k.column.alias))
	}
	hash := r.requestHash(t, req)
	var after *uuid.UUID
	if req.Cursor != "" {
		c, last, err := readCursor(req.Cursor, hash, keys)
		if err != nil {
			return page, err
		}
		for i := range order {
			order[i].last = last[i]
		}
		after = &c.ID
	}
	limit := uint(max(req.Limit, 1))
	// One more than the page, to know if there is a next page.
	ds := paged(q.from().Select(columns...), order, idDescending, after, limit+1)

	type row struct {
		id     uuid.UUID
		values []any
	}
	rows, err := collect(ctx, r.w.tx, ds, func(scanned pgx.CollectableRow) (out row, err error) {
		targets := make([]any, len(keys))
		for i, k := range keys {
			targets[i] = scanTarget(k.column.field)
		}
		if err := scanned.Scan(append([]any{&out.id}, targets...)...); err != nil {
			return out, err
		}
		out.values = make([]any, len(keys))
		for i := range keys {
			value, _, err := jsonValue(targets[i])
			if err != nil {
				return out, err
			}
			out.values[i] = value
		}
		return out, nil
	})
	if err != nil {
		return page, err
	}
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[limit-1]
		if page.Next, err = encodeCursor(cursorBody{Hash: hash, Values: last.values, ID: last.id}); err != nil {
			return page, err
		}
	}
	page.IDs = make([]uuid.UUID, len(rows))
	for i, row := range rows {
		page.IDs[i] = row.id
	}
	return page, nil
}
