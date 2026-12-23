package content

import (
	"encoding/base64"
	"math"
	"testing"
	"time"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

func TestDecode(t *testing.T) {
	of := func(kind schema.FieldKind) schema.Field { return schema.Field{Kind: kind} }
	for _, x := range []struct {
		kind schema.FieldKind
		in   any
		want any
	}{
		{schema.Text, "a", "a"},
		{schema.Text, "", nil},
		{schema.Text, nil, nil},
		{schema.Integer, "-9223372036854775808", int64(math.MinInt64)},
		{schema.Integer, "007", int64(7)},
		{schema.Decimal, "-0.50", "-0.50"},
		{schema.Date, "1969-07-20", "1969-07-20"},
		{schema.DateTime, "1969-12-31T23:00:00.1234567-02:00", time.Date(1970, 1, 1, 1, 0, 0, 123456000, time.UTC)},
		{schema.Boolean, false, false},
		{schema.Slug, "a-1", "a-1"},
	} {
		got, problem := decode(of(x.kind), x.in)
		if problem != nil || got != x.want {
			t.Errorf("decode(%v, %q) = %v, %v; want %v", x.kind, x.in, got, problem, x.want)
		}
	}
	for kind, values := range map[schema.FieldKind][]any{
		schema.Text:     {1.0, true, []any{"a"}, "a\x00", "\xff"},
		schema.Integer:  {"9223372036854775808", "+1", " 1", "1.0", "1e3", "0x1", 1.0},
		schema.Decimal:  {"1e5", "1/3", "NaN", "Infinity", "1_000", ".5", "1.", "1234567890123456789012345678901"},
		schema.Date:     {"2026-02-30", "0000-01-01", "-001-01-01", "2026-1-1", "2026-01-01T00:00:00Z", "infinity"},
		schema.DateTime: {"2026-01-01", "0001-01-01T00:00:00+01:00", "9999-12-31T23:00:00-02:00", "now"},
		schema.Boolean:  {"true", 0.0},
		schema.Slug:     {"A", "a--b", "-a", "a-", "a b", "ä"},
		schema.Relation: {"1", 1.0},
		schema.RichText: {"<p>", map[string]any{"type": "paragraph"}},
	} {
		for _, value := range values {
			if got, problem := decode(of(kind), value); problem == nil {
				t.Errorf("decode(%v, %q) = %v, want a problem", kind, value, got)
			}
		}
	}
}

// An accepted decimal or date is in the form that Postgres reads, and reading
// it again gives the same value.
func FuzzDecodeDecimalAndDate(f *testing.F) {
	for _, seed := range []string{
		"0", "-1.5", "1e5", "0001-01-01", "2026-02-29", "1969-12-31T23:59:59.999999999+02:00", "9999-12-31T23:59:59Z",
		"123456789012345678901234567890.123456789012345678901234567890",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if got, problem := decode(schema.Field{Kind: schema.Decimal}, text); problem == nil && got != nil {
			digits := 0
			for i, r := range text {
				switch {
				case r >= '0' && r <= '9':
					digits++
				case r == '-' && i == 0, r == '.':
				default:
					t.Errorf("the decimal %q is accepted", text)
				}
			}
			if digits > 60 {
				t.Errorf("the decimal %q has too many digits", text)
			}
		}
		if got, problem := decode(schema.Field{Kind: schema.Date}, text); problem == nil && got != nil {
			day, err := time.Parse(time.DateOnly, got.(string))
			if err != nil || day.Format(time.DateOnly) != text || day.Year() < 1 {
				t.Errorf("the date %q is accepted", text)
			}
		}
		if got, problem := decode(schema.Field{Kind: schema.DateTime}, text); problem == nil && got != nil {
			moment := got.(time.Time)
			again, problem := decode(schema.Field{Kind: schema.DateTime}, moment.Format(time.RFC3339Nano))
			if problem != nil || !again.(time.Time).Equal(moment) || !validYear(moment) {
				t.Errorf("the time %q changes: %v, %v", text, again, problem)
			}
		}
	})
}

func TestCursor(t *testing.T) {
	at := time.Date(1969, 1, 2, 3, 4, 5, 6000, time.UTC)
	for _, c := range []cursor{
		{kind: cursorReady, id: uuid.NewV7(), at: at},
		{kind: cursorKind(cmsyv1.EntrySort_ENTRY_SORT_UNSPECIFIED), id: uuid.NewV7(), at: at},
		{kind: cursorKind(cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC), id: uuid.NewV7(), title: "Шума %"},
		{kind: cursorKind(cmsyv1.EntrySort_ENTRY_SORT_TITLE_DESC), id: uuid.NewV7()},
	} {
		got, err := decodeCursor(c.token(), c.kind)
		if err != nil || got != c {
			t.Errorf("decodeCursor = %v, %v; want %v", got, err, c)
		}
		if _, err := decodeCursor(c.token(), c.kind+1); err == nil {
			t.Error("a token of another list is accepted")
		}
	}
}

// Any token gives an error or a position that the database can read.
func FuzzCursor(f *testing.F) {
	for _, c := range []cursor{
		{kind: 0, at: time.Unix(0, 0)},
		{kind: cursorKind(cmsyv1.EntrySort_ENTRY_SORT_TITLE_ASC), title: "a"},
		{kind: cursorReady, at: time.Unix(1, 0)},
	} {
		f.Add(c.token(), byte(c.kind))
	}
	f.Add(base64.RawURLEncoding.EncodeToString([]byte{1, 0, 0xff}), byte(0))
	f.Fuzz(func(t *testing.T, token string, kind byte) {
		c, err := decodeCursor(token, cursorKind(kind))
		if err != nil {
			return
		}
		if !c.kind.byTitle() && !validYear(c.at) {
			t.Errorf("the time %v is accepted", c.at)
		}
		again, err := decodeCursor(c.token(), c.kind)
		if err != nil || again != c {
			t.Errorf("read again: %v, %v; first %v", again, err, c)
		}
	})
}

// The cache keeps the tenants that were used last, and only the newest version
// of each.
func TestCatalogCache(t *testing.T) {
	var cache catalogCache
	ids := make([]uuid.UUID, maxCachedTenants+1)
	for i := range ids {
		ids[i] = uuid.NewV7()
	}
	for _, id := range ids[:maxCachedTenants] {
		cache.store(id, &catalog{version: 1})
	}
	// The first tenant was used, so the second one is the oldest.
	if cache.find(ids[0], 1) == nil {
		t.Fatal("the first tenant is not there")
	}
	cache.store(ids[maxCachedTenants], &catalog{version: 1})
	if len(cache.entries) != maxCachedTenants || cache.find(ids[1], 1) != nil || cache.find(ids[0], 1) == nil {
		t.Errorf("the wrong tenant was removed, %d entries", len(cache.entries))
	}
	if cache.find(ids[0], 2) != nil {
		t.Error("an old version is used")
	}
	cache.store(ids[0], &catalog{version: 2})
	if len(cache.entries) != maxCachedTenants || cache.find(ids[0], 2) == nil {
		t.Error("the new version is not there")
	}
}
