package schema

import (
	"encoding/json"
	"regexp"
	"slices"
	"testing"
	"unicode/utf8"
)

// maxIdentifier is the length after which Postgres cuts an identifier.
const maxIdentifier = 63

// An accepted name is a good Postgres identifier for a column, and with a
// prefix for a table: Postgres does not cut it, the quotes need no escape, it
// is not a system column, and it cannot be a name that the engine uses itself.
// TestKeywordsAsNames and TestValidation try such names with Postgres.
func FuzzFieldName(f *testing.F) {
	for _, seed := range []string{
		"", "a", "name", "Name", "a-b", `a"b`, "a;b", "a b", "a\x00", "ä", "_a", "1a", "xmin", "ctid", "constructor",
		"a_very_long_name_with_more_than_forty_letters", "pk_c", "~00", "select", "status",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		if checkName(name, reservedFields) != nil {
			return
		}
		if quote(name) != `"`+name+`"` {
			t.Errorf("%q needs an escape: %s", name, quote(name))
		}
		for _, identifier := range []string{name, baseName(name), langName(name)} {
			if len(identifier) > maxIdentifier || !utf8.ValidString(identifier) {
				t.Errorf("Postgres cuts or refuses %q", identifier)
			}
		}
		for i := range len(name) {
			if c := name[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' || i == 0 && (c < 'a' || c > 'z') {
				t.Errorf("%q has the byte %q", name, c)
			}
		}
		if slices.Contains([]string{"ctid", "xmin", "xmax", "cmin", "cmax", "tableoid", "doc_id", "state", "locale"}, name) {
			t.Errorf("%q is a column of each table", name)
		}
	})
}

// An accepted pattern compiles for a full value, stays the same in the
// database, and matches only the full value.
func FuzzTextPattern(f *testing.F) {
	for _, seed := range []string{
		"", "a", "[a-z]+", "(", ")", "a)|(b", `\`, "(?i)x", "(?m)^a$", "a{1000}", "a{1001}", `\Q`, `\Qa)|(?:`,
		"[[:alpha:]]", "\x00", "\xff", "(((a)*)*)*", "a|b",
	} {
		f.Add(seed, "b")
	}
	f.Fuzz(func(t *testing.T, pattern, value string) {
		field := Field{Name: "x", Label: "X", Kind: Text, Settings: Settings{Pattern: pattern}}
		settings, err := checkSettings(field)
		if err != nil {
			return
		}
		body, err := json.Marshal(settings)
		if err != nil {
			t.Fatal(err)
		}
		var back Settings
		if err := json.Unmarshal(body, &back); err != nil || back.Pattern != pattern {
			t.Fatalf("stored pattern = %q, %v, want %q", back.Pattern, err, pattern)
		}
		if len([]rune(pattern)) > maxPattern {
			t.Errorf("a pattern of %d characters", len([]rune(pattern)))
		}
		full, err := regexp.Compile("^(?:" + pattern + ")$")
		if err != nil {
			t.Fatalf("%q does not compile for a full value: %v", pattern, err)
		}
		full.MatchString(value)
	})
}
