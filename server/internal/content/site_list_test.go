package content

import (
	"encoding/base64"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// A cursor comes from the client. Any text is refused, or gives only values that
// Postgres accepts, as arguments of the statement.
func FuzzReadCursor(f *testing.F) {
	var keys []sortOrder
	for _, kind := range []schema.FieldKind{
		schema.Text, schema.Slug, schema.Integer, schema.Decimal, schema.Boolean, schema.Date, schema.DateTime, schema.Select,
	} {
		keys = append(keys, sortOrder{column: column{
			alias: sharedAlias, field: schema.Field{Name: "f" + strconv.Itoa(len(keys)), Kind: kind}, nullable: true,
		}})
	}
	const hash = "h"
	id := uuid.NewV4().String()
	for _, values := range []string{
		`["a","a-b","1","1.5",true,"2025-01-01","2025-01-01T00:00:00Z","x"]`,
		`[null,null,null,null,null,null,null,null]`,
		`["\u0000","../","9223372036854775808","1e999999",1,"0000-01-01","10000-01-01T00:00:00Z",[]]`,
		`[{},"'","-0","0000000000000000000000000000000",false,"2025-02-30","0000-12-31T23:59:59+23:59",""]`,
	} {
		f.Add(`{"h":"h","k":`+values+`,"i":"`+id+`"}`, false)
	}
	f.Add("not a cursor", true)
	f.Fuzz(func(t *testing.T, text string, raw bool) {
		// Most changes of a text are not base64, so the body is also a case.
		if !raw {
			text = base64.RawURLEncoding.EncodeToString([]byte(text))
		}
		for n := range keys {
			// One key of each kind, and all together.
			for _, list := range [][]sortOrder{keys[n : n+1], keys} {
				cursor, last, err := readCursor(text, hash, list)
				if err != nil {
					p, ok := errors.AsType[*ParamError](err)
					if !ok || p.Param != "cursor" {
						t.Fatalf("%q: %v", text, err)
					}
					continue
				}
				if len(last) != len(list) {
					t.Fatalf("%q: %d values for %d keys", text, len(last), len(list))
				}
				order := make([]orderKey, len(list))
				for i, k := range list {
					order[i] = orderKey{value: k.column.value(), nullable: true, last: last[i]}
				}
				_, args, err := paged(postgres.From("d").Select("id"), order, false, &cursor.ID, 2).Prepared(true).ToSQL()
				if err != nil {
					t.Fatalf("%q: %v", text, err)
				}
				for _, arg := range args {
					switch v := arg.(type) {
					case string:
						if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
							t.Fatalf("%q: the argument %q", text, v)
						}
					case time.Time:
						if !validYear(v) {
							t.Fatalf("%q: the year %d", text, v.Year())
						}
					}
				}
			}
		}
	})
}

// A list that is written with "\" before commas and backslashes reads back.
func FuzzSplitList(f *testing.F) {
	f.Add("a", "b,c")
	f.Add(`\`, "")
	f.Fuzz(func(t *testing.T, first, second string) {
		escape := strings.NewReplacer(`\`, `\\`, `,`, `\,`)
		got, ok := SplitList(escape.Replace(first) + "," + escape.Replace(second))
		if want := []string{first, second}; !ok || !slices.Equal(got, want) {
			t.Fatalf("got %q, %v; want %q", got, ok, want)
		}
		// Any text is a list or is refused.
		SplitList(first + second)
	})
}
