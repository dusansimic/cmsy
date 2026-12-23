//go:build integration

package schema_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"uuid"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/schema/schematest"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestMain(m *testing.M) {
	// The migrations of each new tenant are not interesting.
	slog.SetLogLoggerLevel(slog.LevelWarn)
	testenv.Main(m)
}

type (
	values    = schematest.Values
	state     = schematest.State
	entry     = schematest.Entry
	languages = map[string]values
	stepKind  = cmsyv1.ChangeStepKind
)

const (
	createType    = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CREATE_TYPE
	renameType    = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_RENAME_TYPE
	hideType      = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_TYPE
	showType      = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_TYPE
	makePublic    = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PUBLIC
	makePrivate   = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PRIVATE
	typeSettings  = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_TYPE_SETTINGS
	addField      = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_ADD_FIELD
	renameField   = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_RENAME_FIELD
	hideField     = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_FIELD
	showField     = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_FIELD
	deleteField   = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD
	makeRequired  = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_REQUIRED
	makeOptional  = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_OPTIONAL
	translateOn   = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_ON
	translateOff  = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF
	changeKind    = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_KIND
	addUnique     = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_ADD_UNIQUE
	removeUnique  = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_UNIQUE
	removeOptions = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_OPTIONS
	fieldSettings = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_SETTINGS
	reorder       = cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REORDER_FIELDS

	missingValues   = cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_MISSING_VALUES
	duplicateValues = cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_DUPLICATE_VALUES
)

// env is one tenant of a new database. The default language is "en".
type env struct {
	t      testing.TB
	url    string
	d      *db.DB
	engine schema.Engine
	tenant db.Tenant
}

func open(t testing.TB, url string) *db.DB {
	t.Helper()
	d, err := db.Open(context.Background(), url)
	must(t, err)
	t.Cleanup(d.Close)
	return d
}

func newEnv(t testing.TB, locales ...string) *env {
	t.Helper()
	url := testenv.Database(t)
	d := open(t, url)
	return newTenant(t, url, d, "a", locales...)
}

func newTenant(t testing.TB, url string, d *db.DB, slug string, locales ...string) *env {
	t.Helper()
	tenant, err := d.CreateTenant(context.Background(), db.NewTenant{Slug: slug, Name: slug, DefaultLocale: "en"})
	must(t, err)
	e := &env{t: t, url: url, d: d, engine: schema.NewEngine(d), tenant: tenant}
	for _, code := range locales {
		_, err := e.engine.AddLocale(context.Background(), tenant, code, strings.ToUpper(code))
		must(t, err)
	}
	return e
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) tx(fn func(ctx context.Context, tx pgx.Tx) error) {
	e.t.Helper()
	ctx := context.Background()
	must(e.t, e.d.InTenantSchema(ctx, e.tenant, func(tx pgx.Tx, _ int64) error { return fn(ctx, tx) }))
}

// check compares the tables with the definitions.
func (e *env) check() {
	e.t.Helper()
	e.tx(schematest.Check)
}

func (e *env) types() []schema.ContentType {
	e.t.Helper()
	types, _, err := e.engine.Types(context.Background(), e.tenant)
	must(e.t, err)
	return types
}

func (e *env) typ(name string) schema.ContentType {
	e.t.Helper()
	for _, t := range e.types() {
		if t.Name == name {
			return t
		}
	}
	e.t.Fatalf("there is no type %s", name)
	return schema.ContentType{}
}

// edit makes a change of the type from its current form.
func (e *env) edit(name string, fn func(t *schema.ContentType)) schema.Change {
	e.t.Helper()
	t := e.typ(name).Named()
	fn(&t)
	return schema.Change{Type: t}
}

// remove makes the change that deletes hidden fields.
//
//nolint:unparam // A call reads better with the name of the type, as for edit.
func (e *env) remove(name string, fields ...string) schema.Change {
	e.t.Helper()
	current := e.typ(name)
	change := schema.Change{Type: current.Named()}
	for _, f := range fields {
		i := index(&change.Type, f)
		change.DeleteFields = append(change.DeleteFields, change.Type.Fields[i].ID)
		change.Type.Fields = slices.Delete(change.Type.Fields, i, i+1)
	}
	return change
}

func (e *env) plan(change schema.Change) schema.Plan {
	e.t.Helper()
	plan, err := e.engine.Plan(context.Background(), e.tenant, change)
	must(e.t, err)
	return plan
}

// confirmed has the names that confirm all steps of the plan.
func confirmed(plan schema.Plan) []string {
	var names []string
	for _, s := range plan.Steps {
		if s.DeletesData() {
			names = append(names, s.Field)
		}
	}
	return names
}

// apply plans and applies a change as an admin, and checks the tables.
func (e *env) apply(change schema.Change) schema.ContentType {
	e.t.Helper()
	plan := e.plan(change)
	if len(plan.Problems) > 0 {
		e.t.Fatalf("problems: %+v", plan.Problems)
	}
	result, err := e.engine.Apply(context.Background(), e.tenant, change, plan.Hash, confirmed(plan), true)
	if err != nil {
		e.t.Fatalf("apply %v: %v", stepNames(plan), err)
	}
	e.check()
	return result
}

func stepNames(plan schema.Plan) []string {
	out := make([]string, len(plan.Steps))
	for i, s := range plan.Steps {
		out[i] = s.String()
	}
	return out
}

func (e *env) wantSteps(plan schema.Plan, want ...stepKind) {
	e.t.Helper()
	got := make([]stepKind, len(plan.Steps))
	for i, s := range plan.Steps {
		got[i] = s.Kind
	}
	if !slices.Equal(got, want) {
		e.t.Errorf("steps = %v, want %v", stepNames(plan), want)
	}
}

// affectedOf returns the number of entries of the first step of the kind.
func affectedOf(t testing.TB, plan schema.Plan, kind stepKind) int64 {
	t.Helper()
	i := slices.IndexFunc(plan.Steps, func(s schema.Step) bool { return s.Kind == kind })
	if i < 0 {
		t.Fatalf("no step %v in %v", kind, stepNames(plan))
	}
	return plan.Steps[i].Affected
}

// blocked checks that the change has one problem and that Apply refuses it
// without a change.
func (e *env) blocked(change schema.Change, kind cmsyv1.ChangeProblemKind, entries int64) schema.Problem {
	e.t.Helper()
	before := e.snapshot()
	plan := e.plan(change)
	if len(plan.Problems) != 1 || plan.Problems[0].Kind != kind || plan.Problems[0].EntryCount != entries {
		e.t.Fatalf("problems = %+v, want one %v for %d entries", plan.Problems, kind, entries)
	}
	_, err := e.engine.Apply(context.Background(), e.tenant, change, plan.Hash, confirmed(plan), true)
	wantReason(e.t, "apply", err, cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED)
	e.unchanged(before)
	return plan.Problems[0]
}

func (e *env) create(name string, fields ...schema.Field) schema.ContentType {
	e.t.Helper()
	return e.apply(schema.Change{Type: newType(name, fields...)})
}

func newType(name string, fields ...schema.Field) schema.ContentType {
	return schema.ContentType{Kind: schema.Collection, Name: name, Label: name, Fields: fields}
}

func field(name string, kind schema.FieldKind, change ...func(*schema.Field)) schema.Field {
	f := schema.Field{Name: name, Label: name, Kind: kind}
	for _, c := range change {
		c(&f)
	}
	return f
}

func required(f *schema.Field)   { f.Required = true }
func translated(f *schema.Field) { f.Translated = true }
func hidden(f *schema.Field)     { f.Hidden = true }
func unique(f *schema.Field)     { f.Settings.Unique = true }
func multiple(f *schema.Field)   { f.Settings.Multiple = true }

func options(values ...string) func(*schema.Field) {
	return func(f *schema.Field) {
		for _, v := range values {
			f.Settings.Options = append(f.Settings.Options, schema.Option{Value: v, Label: v})
		}
	}
}

func target(t schema.ContentType) func(*schema.Field) {
	return func(f *schema.Field) { f.Settings.Target = t.ID }
}

func index(t *schema.ContentType, name string) int {
	return slices.IndexFunc(t.Fields, func(f schema.Field) bool { return f.Name == name })
}

// at returns the field of a type, to change it.
func at(t *schema.ContentType, name string) *schema.Field { return &t.Fields[index(t, name)] }

func (e *env) insert(name string, en entry) uuid.UUID {
	e.t.Helper()
	t := e.typ(name)
	var id uuid.UUID
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		var err error
		id, err = schematest.InsertEntry(ctx, tx, t, en)
		return err
	})
	return id
}

func (e *env) entries(name string) map[uuid.UUID]entry {
	e.t.Helper()
	t := e.typ(name)
	var out map[uuid.UUID]entry
	e.tx(func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = schematest.ReadEntries(ctx, tx, t)
		return err
	})
	return out
}

// published makes an entry whose draft and published form are equal.
func published(shared values, langs languages) entry {
	return entry{
		Draft:     &state{Shared: shared, Languages: langs},
		Published: &state{Shared: shared, Languages: langs},
	}
}

func draft(shared values, langs languages) entry {
	return entry{Draft: &state{Shared: shared, Languages: langs}}
}

// equal fills the empty maps that a read entry has, and compares.
func (e *env) wantEntry(what, name string, id uuid.UUID, want entry) {
	e.t.Helper()
	got, ok := e.entries(name)[id]
	if !ok {
		e.t.Errorf("%s: no entry", what)
		return
	}
	if g, w := format(got), format(want); g != w {
		e.t.Errorf("%s:\ngot  %s\nwant %s", what, g, w)
	}
}

// strings returns the first column of a query, run with the rights of the
// login role, which owns the tables.
func (e *env) strings(query string, args ...any) []string {
	e.t.Helper()
	ctx := context.Background()
	conn := e.connect()
	defer func() { must(e.t, conn.Close(ctx)) }()
	rows, err := conn.Query(ctx, query, args...)
	must(e.t, err)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	must(e.t, err)
	return out
}

// connect opens a connection of the login role with the schema of the tenant.
func (e *env) connect() *pgx.Conn {
	e.t.Helper()
	cfg, err := pgx.ParseConfig(e.url)
	must(e.t, err)
	cfg.RuntimeParams["search_path"] = "t_" + e.tenant.Key
	conn, err := pgx.ConnectConfig(context.Background(), cfg)
	must(e.t, err)
	return conn
}

func (e *env) exec(statement string) {
	e.t.Helper()
	ctx := context.Background()
	conn := e.connect()
	defer func() { must(e.t, conn.Close(ctx)) }()
	_, err := conn.Exec(ctx, statement)
	must(e.t, err)
}

// snapshot describes the schema of the tenant with its data, so that a test can
// see that nothing changed.
func (e *env) snapshot() string {
	e.t.Helper()
	parts := e.strings(`SELECT c.relname || '.' || a.attname || ' ' || format_type(a.atttypid, a.atttypmod)
		FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind = 'r' AND a.attnum > 0
			AND NOT a.attisdropped ORDER BY 1`)
	parts = append(parts, e.strings(`SELECT conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint
		WHERE connamespace = current_schema()::regnamespace ORDER BY 1`)...)
	parts = append(parts, e.strings(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() ORDER BY 1`)...)
	tables := e.strings(`SELECT relname::text FROM pg_class WHERE relnamespace = current_schema()::regnamespace
		AND relkind = 'r' AND relname <> 'goose_db_version' ORDER BY 1`)
	for _, table := range tables {
		parts = append(parts, e.strings("SELECT '"+table+" ' || t::text FROM "+
			pgx.Identifier{table}.Sanitize()+" t ORDER BY 1")...)
	}
	return strings.Join(parts, "\n")
}

func (e *env) unchanged(before string) {
	e.t.Helper()
	if after := e.snapshot(); after != before {
		e.t.Errorf("the tenant changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func detail(err error) *cmsyv1.ErrorDetail {
	connectErr, ok := errors.AsType[*connect.Error](err)
	if !ok {
		return nil
	}
	for _, d := range connectErr.Details() {
		message, err := connectproto.UnmarshalErrorDetail(d)
		if err != nil {
			continue
		}
		if found, ok := message.(*cmsyv1.ErrorDetail); ok {
			return found
		}
	}
	return nil
}

func wantReason(t testing.TB, step string, err error, want cmsyv1.ErrorReason) {
	t.Helper()
	if err == nil || detail(err).GetReason() != want {
		t.Errorf("%s: %v (%v), want %v", step, err, detail(err).GetReason(), want)
	}
}

// format is the text of an entry. A nil map and an empty map are equal.
func format(e entry) string {
	out := ""
	for _, s := range []struct {
		name  string
		state *state
	}{{"draft", e.Draft}, {"published", e.Published}} {
		if s.state == nil {
			continue
		}
		out += fmt.Sprintf(" %s%v{", s.name, s.state.Shared)
		for _, locale := range slices.Sorted(maps.Keys(s.state.Languages)) {
			out += fmt.Sprintf(" %s%v", locale, s.state.Languages[locale])
		}
		out += " }"
	}
	return out
}
