package schema

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

var limits = db.Limits{ContentTypes: 30, Fields: 100, BlockTypes: 50}

// stored makes the type that a change of a new type gives.
func stored(t *testing.T, in ContentType) ContentType {
	t.Helper()
	_, next, err := validate(Change{Type: in}, nil, limits)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func product(t *testing.T) ContentType {
	return stored(t, ContentType{
		Kind: Collection, Name: "product", Label: "Product", TitleName: "name",
		Fields: []Field{
			{Name: "name", Label: "Name", Kind: Text},
			{Name: "slug", Label: "Slug", Kind: Slug, Settings: Settings{SourceName: "name"}},
			{Name: "price", Label: "Price", Kind: Integer, Required: true},
		},
	})
}

func TestValidateResolvesNames(t *testing.T) {
	got := product(t)
	name, source := got.Fields[0], got.Fields[1].Settings
	if got.TitleField != name.ID || source.SourceField != name.ID || got.TitleName != "" || source.SourceName != "" {
		t.Errorf("type = %+v", got)
	}
	if got.ID == uuid.Nil() || name.ID == uuid.Nil() || got.Revision != 1 {
		t.Errorf("IDs and revision = %+v", got)
	}
	named := got.Named()
	if named.TitleName != "name" || named.Fields[1].Settings.SourceName != "name" || named.TitleField != uuid.Nil() {
		t.Errorf("named = %+v", named)
	}
	// Named does not change the type itself.
	if got.Fields[1].Settings.SourceField != name.ID {
		t.Error("Named changed the fields of the type")
	}
}

func TestSettingsOfOtherKindsGoAway(t *testing.T) {
	minimum := int64(1)
	got := stored(t, ContentType{Kind: Single, Name: "s", Label: "S", Fields: []Field{{
		Name: "flag", Label: "Flag", Kind: Boolean,
		Settings: Settings{MaxLength: 3, Unique: true, MinInt: &minimum, Multiple: true, Target: uuid.NewV7()},
	}}})
	if s := got.Fields[0].Settings; s.Unique || s.MaxLength != 0 || s.MinInt != nil || s.Multiple || s.Target != uuid.Nil() {
		t.Errorf("settings = %+v", s)
	}
}

func TestMediaSettings(t *testing.T) {
	got := stored(t, ContentType{Kind: Single, Name: "s", Label: "S", Fields: []Field{{
		Name: "file", Label: "File", Kind: Media,
		Settings: Settings{Kinds: []AssetKind{AssetFile, AssetImage}, Target: uuid.NewV7(), MaxLength: 3},
	}}})
	// The order of the kinds is fixed.
	s := got.Fields[0].Settings
	if !slices.Equal(s.Kinds, []AssetKind{AssetImage, AssetFile}) || s.Target != uuid.Nil() || s.MaxLength != 0 {
		t.Errorf("settings = %+v", s)
	}
	for _, field := range []Field{
		{Kind: Media, Settings: Settings{Kinds: []AssetKind{"text"}}},
		{Kind: Media, Name: "title"},
	} {
		if field.Name == "" {
			field.Name = "file"
		}
		field.Label = "File"
		change := Change{Type: ContentType{Kind: Single, Name: "s", Label: "S", Fields: []Field{field}}}
		if field.Name == "title" {
			change.Type.TitleName = "title"
		}
		if _, _, err := validate(change, nil, limits); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%+v: %v", field, err)
		}
	}
}

// Each column follows from the kind, and "no value" is always NULL.
func TestColumns(t *testing.T) {
	for _, c := range []struct {
		field          Field
		sqlType, empty string
		column, index  bool
	}{
		{Field{Kind: Text}, "text", "''", true, false},
		{Field{Kind: Text, Settings: Settings{Unique: true}}, "text", "''", true, true},
		{Field{Kind: Slug}, "text", "''", true, true},
		{Field{Kind: RichText}, "jsonb", "", true, false},
		{Field{Kind: Integer}, "bigint", "", true, false},
		{Field{Kind: Decimal}, "numeric", "", true, false},
		{Field{Kind: DateTime}, "timestamptz", "", true, false},
		{Field{Kind: Select}, "text", "''", true, false},
		{Field{Kind: Select, Settings: Settings{Multiple: true}}, "text[]", "'{}'", true, false},
		{Field{Kind: Relation}, "uuid", "", true, false},
		{Field{Kind: Relation, Settings: Settings{Multiple: true}}, "", "", false, false},
		{Field{Kind: Media}, "uuid", "", true, false},
		{Field{Kind: Media, Settings: Settings{Multiple: true}}, "", "", false, false},
	} {
		got, ok := columnOf(c.field)
		if ok != c.column || got.sqlType != c.sqlType || got.empty != c.empty || got.unique != c.index {
			t.Errorf("%s: column = %+v, %v", c.field.Kind, got, ok)
		}
	}
}

func TestDiffAndRights(t *testing.T) {
	current := product(t)
	current.Fields[2].Hidden = true
	change := Change{Type: current.Named()}
	change.Type.Name = "item"
	change.Type.Public = true
	change.Type.Fields[0].Name, change.Type.Fields[0].Translated = "title", true
	change.Type.TitleName = "title"
	change.Type.Fields[1].Settings.SourceName = "title"
	change.Type.Fields = change.Type.Fields[:2]
	change.DeleteFields = []uuid.UUID{current.Fields[2].ID}
	_, next, err := validate(change, []ContentType{current}, limits)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var admin, data []string
	for _, s := range diff(&current, next) {
		got = append(got, s.String())
		if s.NeedsAdmin() {
			admin = append(admin, s.String())
		}
		if s.DeletesData() {
			data = append(data, s.String())
		}
	}
	want := []string{
		"rename_type to item", "make_public", "delete_field price",
		"rename_field name to title", "turn_translation_on name",
	}
	if !slices.Equal(got, want) {
		t.Errorf("steps = %q", got)
	}
	if !slices.Equal(admin, []string{"make_public", "delete_field price"}) ||
		!slices.Equal(data, []string{"delete_field price"}) {
		t.Errorf("admin = %q, data = %q", admin, data)
	}
	if steps := diff(&current, current); len(steps) != 0 {
		t.Errorf("steps of no change = %v", steps)
	}
}

// A change of the kind also shows removed options and changed limits.
func TestDiffOfAKindChange(t *testing.T) {
	low, high := int64(1), int64(5)
	current := stored(t, ContentType{
		Kind: Collection, Name: "p", Label: "P",
		Fields: []Field{
			{Name: "color", Label: "Color", Kind: Select, Settings: Settings{Options: []Option{
				{Value: "red", Label: "Red"}, {Value: "blue", Label: "Blue"},
			}}},
			{Name: "count", Label: "Count", Kind: Integer, Settings: Settings{MinInt: &low, MaxInt: &high}},
			{Name: "text", Label: "Text", Kind: Text, Settings: Settings{MaxLength: 100, Format: "url"}},
		},
	})
	many := func(f *Field) { f.Settings.Multiple = true }
	decimals := func(low, high string) func(*Field) {
		return func(f *Field) {
			f.Kind, f.Settings = Decimal, Settings{MinDecimal: low, MaxDecimal: high}
		}
	}
	long := func(length int32) func(*Field) {
		return func(f *Field) { f.Kind, f.Settings = LongText, Settings{MaxLength: length} }
	}
	const (
		kind     = "change_field_kind "
		settings = "change_field_settings "
	)
	tests := []struct {
		name  string
		field int
		edit  func(*Field)
		want  []string
	}{
		{"select many", 0, many, []string{kind + "color"}},
		{"select many without an option", 0, func(f *Field) {
			many(f)
			f.Settings.Options = f.Settings.Options[1:]
		}, []string{kind + "color", "remove_options color"}},
		{"select many with a new option", 0, func(f *Field) {
			many(f)
			f.Settings.Options = append(slices.Clone(f.Settings.Options), Option{Value: "green", Label: "Green"})
		}, []string{kind + "color", settings + "color"}},
		{"decimal", 1, decimals("1", "5.0"), []string{kind + "count"}},
		{"decimal with another limit", 1, decimals("1", "5.5"), []string{kind + "count", settings + "count"}},
		{"decimal without a limit", 1, decimals("", "5"), []string{kind + "count", settings + "count"}},
		{"long text", 2, long(100), []string{kind + "text"}},
		{"longer text", 2, long(200), []string{kind + "text", settings + "text"}},
		{"long text without a limit", 2, long(0), []string{kind + "text", settings + "text"}},
	}
	for _, test := range tests {
		change := Change{Type: current.Named()}
		test.edit(&change.Type.Fields[test.field])
		_, next, err := validate(change, []ContentType{current}, limits)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		var got []string
		for _, s := range diff(&current, next) {
			got = append(got, s.String())
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: steps = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestPlanHash(t *testing.T) {
	current := product(t)
	change := Change{Type: current.Named()}
	change.Type.Label = "New"
	hash := func(change Change, steps []Step, locale string) string {
		t.Helper()
		h, err := planHash(change, steps, locale)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	steps := []Step{{Kind: cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_TYPE_SETTINGS}}
	first := hash(change, steps, "en")
	counted := slices.Clone(steps)
	counted[0].Affected, counted[0].FieldID = 5, uuid.NewV7()
	if hash(change, counted, "sr") != first {
		t.Error("the number of entries changes the hash")
	}
	other := change
	other.Type.Label = "Other"
	if hash(other, steps, "en") == first {
		t.Error("the request does not change the hash")
	}
	other = change
	other.Type.Revision++
	if hash(other, steps, "en") == first {
		t.Error("the revision does not change the hash")
	}
	// Only a change of the translation depends on the default language.
	steps = []Step{{Kind: cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF, Field: "name"}}
	if hash(change, steps, "en") == hash(change, steps, "sr") {
		t.Error("the default language does not change the hash of a translation change")
	}
}

func TestLimitsAndReasons(t *testing.T) {
	current := product(t)
	low := db.Limits{ContentTypes: 1, Fields: 1, BlockTypes: 1}
	// A change that adds nothing works over a lowered limit.
	change := Change{Type: current.Named()}
	change.Type.Label = "New"
	if _, _, err := validate(change, []ContentType{current}, low); err != nil {
		t.Errorf("change over the limit: %v", err)
	}
	change.Type.Fields = append(change.Type.Fields, Field{Name: "more", Label: "More", Kind: Text})
	for what, c := range map[string]Change{
		"a new field": change,
		"a new type":  {Type: ContentType{Kind: Single, Name: "s", Label: "S"}},
	} {
		_, _, err := validate(c, []ContentType{current}, low)
		if err == nil || connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// The SQL has only quoted names. A name with a quote cannot pass validate, and
// quote also escapes it.
func TestStatementsQuoteNames(t *testing.T) {
	current := product(t)
	next := stored(t, ContentType{Kind: Collection, Name: "order", Label: "Order", Fields: []Field{
		{Name: "select", Label: "Select", Kind: Text, Translated: true, Required: true},
	}})
	for _, d := range []ddl{columnChange(nil, next, "en"), columnChange(&current, current, "en")} {
		for _, s := range d.statements {
			for _, bare := range []string{" c_order", " l_order", " select ", " order "} {
				if strings.Contains(s.sql, bare) {
					t.Errorf("unquoted name in %q", s.sql)
				}
			}
		}
	}
	if got := quote(`a"; DROP TABLE x; --`); got != `"a""; DROP TABLE x; --"` {
		t.Errorf("quote = %s", got)
	}
	if len(columnChange(&current, current, "en").statements) != 0 {
		t.Error("no change has statements")
	}
}

// reasonOf gives the reason and the subject of a refused new type.
func reasonOf(t *testing.T, in ContentType) (cmsyv1.ErrorReason, string) {
	t.Helper()
	_, _, err := validate(Change{Type: in}, nil, limits)
	if e, ok := errors.AsType[*connect.Error](err); ok {
		for _, d := range e.Details() {
			if message, err := connectproto.UnmarshalErrorDetail(d); err == nil {
				if detail, ok := message.(*cmsyv1.ErrorDetail); ok {
					return detail.Reason, detail.Subject
				}
			}
		}
	}
	t.Errorf("error without a reason: %v", err)
	return 0, ""
}

// "new" is the address of the create page of the web app.
func TestReservedTypeNames(t *testing.T) {
	for _, name := range []string{"constructor", "new"} {
		reason, subject := reasonOf(t, ContentType{Kind: Single, Name: name, Label: "L"})
		if reason != cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED || subject != name {
			t.Errorf("%s: %v, subject %q", name, reason, subject)
		}
	}
	// A field can have the name.
	stored(t, ContentType{Kind: Single, Name: "s", Label: "S", Fields: []Field{{Name: "new", Label: "New", Kind: Text}}})
}

// RE2 has no look-ahead and no back references.
func TestInvalidPatternNamesTheField(t *testing.T) {
	for _, pattern := range []string{"(", "(?=a)a", `(a)\1`, "a)|(b", strings.Repeat("a", maxPattern+1)} {
		reason, subject := reasonOf(t, ContentType{Kind: Single, Name: "s", Label: "S", Fields: []Field{
			{Name: "code", Label: "Code", Kind: Text, Settings: Settings{Pattern: pattern}},
		}})
		if reason != cmsyv1.ErrorReason_ERROR_REASON_INVALID_PATTERN || subject != "code" {
			t.Errorf("%q: %v, subject %q", pattern, reason, subject)
		}
	}
}

func TestErrorsAreForTheClient(t *testing.T) {
	_, _, err := validate(Change{Type: ContentType{Kind: Single, Name: "Bad", Label: "B"}}, nil, limits)
	if _, ok := errors.AsType[*connect.Error](err); !ok {
		t.Errorf("error = %v", err)
	}
}
