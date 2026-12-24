package schema

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/gen/tenantdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// maxColumns is below the limit of 1600 columns of Postgres. Deleted columns
// count too, until the table is made again.
const maxColumns = 1500

// Engine reads and changes the content types and the languages of tenants.
type Engine struct {
	db *db.DB
	// The time limits of Plan, of a change, and of the removal of the entries of
	// a deleted type.
	planTimeout, changeTimeout, cleanupTimeout time.Duration
}

// NewEngine makes an Engine.
func NewEngine(database *db.DB) Engine {
	return Engine{
		db:          database,
		planTimeout: 10 * time.Second,
		// Below the write timeout of the server, so that the client gets the
		// answer.
		changeTimeout:  45 * time.Second,
		cleanupTimeout: 20 * time.Second,
	}
}

// Plan is what a change does. A plan with problems cannot be applied.
type Plan struct {
	// Steps is empty if the requested type is equal to the current type.
	Steps    []Step
	Problems []Problem
	// Hash names the plan in Apply.
	Hash string
}

// Problem stops a change until somebody corrects the entries.
type Problem struct {
	Kind cmsyv1.ChangeProblemKind
	// Field is the name in the requested type.
	Field      string
	EntryCount int64
	// Entries are the first 20.
	Entries []ProblemEntry
}

// ProblemEntry is one entry with a problem.
type ProblemEntry struct {
	ID    uuid.UUID
	Title string
	// Locale is empty for a field that is not translated.
	Locale string
}

// FieldUse is a relation field that links to a type, or a blocks field that
// accepts a block type.
type FieldUse struct {
	TypeName, TypeLabel, FieldName, FieldLabel string
}

// Types returns all content types with the limits of the tenant.
func (e Engine) Types(ctx context.Context, tenant db.Tenant) ([]ContentType, db.Limits, error) {
	var (
		types  []ContentType
		limits db.Limits
	)
	err := e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		var err error
		if limits, err = readLimits(ctx, tx, tenant.ID); err != nil {
			return err
		}
		types, err = Load(ctx, tx)
		return err
	})
	return types, limits, err
}

func readLimits(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (db.Limits, error) {
	row, err := platformdb.New(tx).GetTenantLimits(ctx, tenantID)
	if err != nil {
		return db.Limits{}, fmt.Errorf("read the limits: %w", err)
	}
	return db.Limits{ContentTypes: row.MaxContentTypes, Fields: row.MaxFields, BlockTypes: row.MaxBlockTypes}, nil
}

// prepared is a change that is checked against the stored types.
type prepared struct {
	// types are the types before the change.
	types   []ContentType
	current *ContentType
	next    ContentType
	steps   []Step
	ddl     ddl
	// locale is the default language.
	locale string
	hash   string
}

func prepare(ctx context.Context, tx pgx.Tx, limits db.Limits, change Change) (p prepared, err error) {
	types, err := Load(ctx, tx)
	if err != nil {
		return p, err
	}
	p.types = types
	p.current, p.next, err = validate(change, types, limits)
	if err != nil {
		return p, err
	}
	p.locale, err = tenantdb.New(tx).GetDefaultLocale(ctx)
	if err != nil {
		return p, fmt.Errorf("find the default language: %w", err)
	}
	p.steps = diff(p.current, p.next)
	if len(p.steps) == 0 {
		return p, nil
	}
	p.hash, err = planHash(change, p.steps, p.locale)
	if err != nil {
		return p, err
	}
	// A block type has no tables. Only the deletion of a field changes data.
	if p.next.Kind == Block {
		if p.current != nil {
			p.ddl = unlinkInside(types, *p.current, change.DeleteFields)
		}
		return p, nil
	}
	p.ddl = columnChange(p.current, p.next, p.locale)
	return p, columnsFit(ctx, tx, p)
}

// columnsFit refuses a change that adds too many columns to a table. Postgres
// counts deleted columns too.
func columnsFit(ctx context.Context, tx pgx.Tx, p prepared) error {
	if p.current == nil {
		return nil
	}
	for table, added := range map[string]int{
		baseName(p.current.Name): p.ddl.addedBase,
		langName(p.current.Name): p.ddl.addedLang,
	} {
		if added == 0 {
			continue
		}
		var count int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM pg_attribute WHERE attrelid = to_regclass($1) AND attnum > 0",
			quote(table)).Scan(&count)
		if err != nil {
			return fmt.Errorf("count the columns: %w", err)
		}
		if count+added > maxColumns {
			return limitReached(p.current.Name,
				"the fields of this content type changed too many times, its table cannot take more columns")
		}
	}
	return nil
}

// Dynamic queries are described each time. The same text can have other column
// types in another tenant or after a change, so pgx must not cache them.
const noCache = pgx.QueryExecModeDescribeExec

func count(ctx context.Context, tx pgx.Tx, s statement) (n int64, err error) {
	err = tx.QueryRow(ctx, s.sql, noCache, s.args).Scan(&n)
	return n, err
}

// fieldCheck is one check of the values of a field after the change.
type fieldCheck struct {
	kind   cmsyv1.ChangeProblemKind
	field  Field
	values valueSource
}

// rows gives the rows that stop the change.
func (c fieldCheck) rows() statement {
	if c.kind == cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_MISSING_VALUES {
		return missingRows(c.values.statement())
	}
	return duplicateRows(c.values.statement())
}

// problems finds the entries that stop the change.
func problems(ctx context.Context, tx pgx.Tx, p prepared) ([]Problem, error) {
	// A required field of a block type is checked at the next publishing.
	if p.current == nil || p.next.Kind == Block {
		return nil, nil
	}
	var checks []fieldCheck
	for _, f := range p.next.Fields {
		before, existed := p.current.Field(f.ID)
		// A column that is new or moves gets its constraints again.
		moved := !existed || before.Translated != f.Translated
		add := func(kind cmsyv1.ChangeProblemKind) {
			checks = append(checks, fieldCheck{kind, f, valuesAfter(*p.current, p.next, f, p.locale)})
		}
		if f.IsRequired() && (moved || !before.IsRequired()) {
			add(cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_MISSING_VALUES)
		}
		if f.IsUnique() && existed && (moved || !before.IsUnique()) {
			add(cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_DUPLICATE_VALUES)
		}
	}
	found, err := failing(ctx, tx, checks)
	if err != nil {
		return nil, fmt.Errorf("check the entries: %w", err)
	}

	var out []Problem
	for i, c := range checks {
		if !found[i] {
			continue
		}
		rows := c.rows()
		problem := Problem{Kind: c.kind, Field: c.field.Name}
		if problem.EntryCount, err = count(ctx, tx, countEntries(rows)); err != nil {
			return nil, fmt.Errorf("check the field %s: %w", c.field.Name, err)
		}
		if problem.EntryCount == 0 {
			continue
		}
		if problem.Entries, err = problemEntries(ctx, tx, p, firstEntries(rows)); err != nil {
			return nil, fmt.Errorf("check the field %s: %w", c.field.Name, err)
		}
		out = append(out, problem)
	}
	return out, nil
}

// failing tells which checks can find a row. It reads the rows one time for all
// checks of the same tables, because one query for each field is slow. A
// field with many targets is not in such a group, so it is true.
func failing(ctx context.Context, tx pgx.Tx, checks []fieldCheck) ([]bool, error) {
	found := make([]bool, len(checks))
	groups := map[string][]int{}
	for i, c := range checks {
		if c.field.Linked() {
			found[i] = true
			continue
		}
		groups[c.values.from] = append(groups[c.values.from], i)
	}
	if len(groups) == 0 {
		return found, nil
	}
	// With many subqueries the compiler takes more time than the query.
	if _, err := tx.Exec(ctx, "SET LOCAL jit = off"); err != nil {
		return nil, err
	}
	for _, from := range slices.Sorted(maps.Keys(groups)) {
		var columns, tests []string
		var results []any
		// Two checks of one field read the same column.
		names := map[string]string{}
		for _, i := range groups[from] {
			value := checks[i].values.value
			column, ok := names[value]
			if !ok {
				column = "v" + strconv.Itoa(len(names))
				names[value] = column
				columns = append(columns, value+" AS "+column)
			}
			test := "state = 'published' AND " + column + " IS NULL"
			if checks[i].kind == cmsyv1.ChangeProblemKind_CHANGE_PROBLEM_KIND_DUPLICATE_VALUES {
				test = column + " IS NOT NULL GROUP BY state, locale, " + column + " HAVING count(*) > 1"
			}
			tests = append(tests, "EXISTS (SELECT FROM v WHERE "+test+")")
			results = append(results, &found[i])
		}
		query := "WITH v AS MATERIALIZED (SELECT r.state, r.locale, " + strings.Join(columns, ", ") +
			" FROM " + from + ") SELECT " + strings.Join(tests, ", ")
		args := checks[groups[from][0]].values.args
		if err := tx.QueryRow(ctx, query, noCache, args).Scan(results...); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func problemEntries(ctx context.Context, tx pgx.Tx, p prepared, s statement) ([]ProblemEntry, error) {
	rows, err := tx.Query(ctx, s.sql, noCache, s.args)
	if err != nil {
		return nil, err
	}
	entries, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ProblemEntry, error) {
		var e ProblemEntry
		return e, row.Scan(&e.ID, &e.Locale)
	})
	if err != nil {
		return nil, err
	}
	// The title comes from the tables before the change.
	title, ok := p.current.Field(p.next.TitleField)
	if !ok || title.Kind != Text {
		title, ok = p.current.Field(p.current.TitleField)
	}
	if !ok {
		return entries, nil
	}
	ids := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	query := titles(*p.current, title, p.locale, ids)
	rows, err = tx.Query(ctx, query.sql, noCache, query.args)
	if err != nil {
		return nil, err
	}
	names := map[uuid.UUID]string{}
	var (
		id   uuid.UUID
		name string
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &name}, func() error {
		names[id] = name
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].Title = names[entries[i].ID]
	}
	return entries, nil
}

// errTooSlow is the cause of the end of a time limit of the engine.
var errTooSlow = errors.New("the time limit of the schema engine")

// within gives the work its own time limit. done ends it, and changes the error
// of that limit into an error for the client.
func within(ctx context.Context, limit time.Duration) (limited context.Context, done func(*error)) {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, errTooSlow)
	return ctx, func(err *error) {
		// A request that the client stops has another cause.
		if *err != nil && errors.Is(context.Cause(ctx), errTooSlow) {
			slog.WarnContext(ctx, "a change of the schema needed too much time", "error", *err)
			*err = failed(cmsyv1.ErrorReason_ERROR_REASON_CHANGE_TOO_LARGE, "",
				"this change needs too much time, split it into smaller changes")
		}
		cancel()
	}
}

// Plan tells what Apply would do with the change. It changes nothing.
func (e Engine) Plan(ctx context.Context, tenant db.Tenant, change Change) (plan Plan, err error) {
	ctx, done := within(ctx, e.planTimeout)
	defer done(&err)
	err = e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		limits, err := readLimits(ctx, tx, tenant.ID)
		if err != nil {
			return err
		}
		p, err := prepare(ctx, tx, limits, change)
		if err != nil || len(p.steps) == 0 {
			return err
		}
		if err := countAffected(ctx, tx, p); err != nil {
			return err
		}
		found, err := problems(ctx, tx, p)
		if err != nil {
			return err
		}
		plan = Plan{Steps: p.steps, Problems: found, Hash: p.hash}
		return nil
	})
	return plan, err
}

// Apply does a planned change. hash is from Plan. confirm has the current names
// of the fields whose data the change deletes. admin tells that the caller is a
// tenant admin. It returns the type after the change.
func (e Engine) Apply(
	ctx context.Context, tenant db.Tenant, change Change, hash string, confirm []string, admin bool,
) (result ContentType, err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	err = e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, locked db.Tenant) (db.SchemaEvent, error) {
		var event db.SchemaEvent
		p, err := prepare(ctx, tx, locked.Limits, change)
		if err != nil {
			return event, err
		}
		if len(p.steps) == 0 {
			return event, rpcerr.Invalid("there is nothing to change")
		}
		if p.hash != hash {
			return event, schemaChanged(p.next.Name)
		}
		// The rights and the confirmation come from the steps of the server, not
		// from the request.
		var deletedNames []string
		for _, step := range p.steps {
			if step.NeedsAdmin() && !admin {
				return event, rpcerr.About(connect.CodePermissionDenied,
					cmsyv1.ErrorReason_ERROR_REASON_ADMIN_REQUIRED, step.Field, "only an admin can do this")
			}
			if step.DeletesData() && !slices.Contains(confirm, step.Field) {
				return event, failed(cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED, step.Field,
					"confirm the deletion with the name of the field")
			}
			if step.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD {
				deletedNames = append(deletedNames, step.Field)
			}
		}
		if err := lockTables(ctx, tx, p.current); err != nil {
			return event, err
		}
		found, err := problems(ctx, tx, p)
		if err != nil {
			return event, err
		}
		if len(found) > 0 {
			return event, failed(cmsyv1.ErrorReason_ERROR_REASON_CHANGE_BLOCKED, found[0].Field,
				"entries stop this change, make a new plan to see them")
		}
		for _, s := range p.ddl.statements {
			var args []any
			if s.args != nil {
				args = []any{noCache, s.args}
			}
			// An error of a constraint here is a bug, not an error of the user.
			if _, err := tx.Exec(ctx, s.sql, args...); err != nil {
				return event, fmt.Errorf("change the tables: %s: %w", s.sql, err)
			}
		}
		if err := save(ctx, tx, p.current, p.next, change.DeleteFields); err != nil {
			return event, err
		}
		types, err := Load(ctx, tx)
		if err != nil {
			return event, err
		}
		i := slices.IndexFunc(types, func(t ContentType) bool { return t.ID == p.next.ID })
		if i < 0 {
			return event, errors.New("the content type is not saved")
		}
		result = types[i]
		if err := markShown(ctx, tx, types, result, p.steps); err != nil {
			return event, err
		}

		steps := make([]string, len(p.steps))
		for i, step := range p.steps {
			steps[i] = step.String()
		}
		event = db.SchemaEvent{Action: "content_type.changed", Details: map[string]string{
			"type": p.next.Name, "steps": strings.Join(steps, ", "),
		}}
		if p.current == nil {
			event.Action = "content_type.created"
		}
		if len(deletedNames) > 0 {
			event.Details["deleted_fields"] = strings.Join(deletedNames, ", ")
		}
		return event, nil
	})
	if err != nil {
		return ContentType{}, err
	}
	return result, nil
}

// countAffected sets the number of affected entries of the steps of a change
// of a stored type.
func countAffected(ctx context.Context, tx pgx.Tx, p prepared) (err error) {
	switch {
	case p.current == nil:
		return nil
	case p.next.Kind == Block:
		return countAffectedBlocks(ctx, tx, p)
	}
	for i, step := range p.steps {
		if query, ok := affected(*p.current, p.next, step, p.locale); ok {
			if p.steps[i].Affected, err = count(ctx, tx, query); err != nil {
				return fmt.Errorf("count the entries of the step %s: %w", step, err)
			}
		}
	}
	return nil
}

// countAffectedBlocks sets the numbers of the steps of a block type, with one
// read of all blocks.
func countAffectedBlocks(ctx context.Context, tx pgx.Tx, p prepared) error {
	query, steps, ok := blockAffected(p.types, *p.current, p.next, p.steps)
	if !ok {
		return nil
	}
	counts, targets := make([]int64, len(steps)), make([]any, len(steps))
	for i := range counts {
		targets[i] = &counts[i]
	}
	if err := tx.QueryRow(ctx, query.sql, noCache, query.args).Scan(targets...); err != nil {
		return fmt.Errorf("count the entries with blocks: %w", err)
	}
	for i, step := range steps {
		p.steps[step].Affected = counts[i]
	}
	return nil
}

// lockTables stops all work with the entries of the type until the end of the
// transaction, also work that does not use InTenantSchema. So the checks of the
// entries stay true.
func lockTables(ctx context.Context, tx pgx.Tx, t *ContentType) error {
	if t == nil || t.Kind == Block {
		return nil
	}
	tables := quote(baseName(t.Name))
	if t.Translated() {
		tables += ", " + quote(langName(t.Name))
	}
	if _, err := tx.Exec(ctx, "LOCK TABLE "+tables+" IN ACCESS EXCLUSIVE MODE"); err != nil {
		return fmt.Errorf("lock the tables: %w", err)
	}
	return nil
}

func findType(types []ContentType, id uuid.UUID) (ContentType, []FieldUse, error) {
	i := slices.IndexFunc(types, func(t ContentType) bool { return t.ID == id })
	if i < 0 {
		return ContentType{}, nil, rpcerr.NotFound("content type")
	}
	var uses []FieldUse
	for _, t := range types {
		for _, f := range t.Fields {
			if t.ID != id && (f.Kind == Relation && f.Settings.Target == id || f.Kind == Blocks && f.AcceptsBlock(id)) {
				uses = append(uses, FieldUse{TypeName: t.Name, TypeLabel: t.Label, FieldName: f.Name, FieldLabel: f.Label})
			}
		}
	}
	return types[i], uses, nil
}

// PlanTypeDeletion tells how many entries DeleteType would delete, and which
// fields stop it. For a block type it tells how many entries have such a block,
// which also stops it.
func (e Engine) PlanTypeDeletion(
	ctx context.Context, tenant db.Tenant, id uuid.UUID,
) (entries int64, uses []FieldUse, err error) {
	ctx, done := within(ctx, e.planTimeout)
	defer done(&err)
	err = e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
		types, err := Load(ctx, tx)
		if err != nil {
			return err
		}
		var t ContentType
		if t, uses, err = findType(types, id); err != nil {
			return err
		}
		if t.Kind == Block {
			entries, err = countBlockUses(ctx, tx, types, id)
			return err
		}
		entries, err = tenantdb.New(tx).CountDocuments(ctx, id)
		return err
	})
	return entries, uses, err
}

// DeleteType removes a hidden type and all its entries permanently. A block
// type has no entries, and it stays while an entry has a block of it. confirm is
// the name of the type. Only an admin can call it.
func (e Engine) DeleteType(ctx context.Context, tenant db.Tenant, id uuid.UUID, confirm string) (err error) {
	ctx, done := within(ctx, e.changeTimeout)
	defer done(&err)
	err = e.db.ChangeSchema(ctx, tenant, func(tx pgx.Tx, _ db.Tenant) (db.SchemaEvent, error) {
		var event db.SchemaEvent
		types, err := Load(ctx, tx)
		if err != nil {
			return event, err
		}
		t, uses, err := findType(types, id)
		if err != nil {
			return event, err
		}
		if !t.Hidden {
			return event, failed(cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN, t.Name,
				"hide the content type before you delete it")
		}
		if confirm != t.Name {
			return event, rpcerr.About(connect.CodeInvalidArgument,
				cmsyv1.ErrorReason_ERROR_REASON_NAME_MISMATCH, t.Name, "the name does not match the content type")
		}
		if len(uses) > 0 {
			return event, failed(cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE, t.Name,
				"fields of other content types link to this type")
		}
		deleted := db.SchemaEvent{Action: "content_type.deleted", Details: map[string]string{"type": t.Name}}
		q := tenantdb.New(tx)
		if t.Kind == Block {
			used, err := hasBlockUses(ctx, tx, types, id)
			if err != nil {
				return event, fmt.Errorf("find the blocks: %w", err)
			}
			if used {
				return event, failed(cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE, t.Name,
					"entries have blocks of this type")
			}
			if err := q.DeleteContentType(ctx, id); err != nil {
				return event, fmt.Errorf("delete the block type: %w", err)
			}
			return deleted, nil
		}
		tables := quote(baseName(t.Name))
		if t.Translated() {
			tables = quote(langName(t.Name)) + ", " + tables
		}
		if _, err := tx.Exec(ctx, "DROP TABLE "+tables); err != nil {
			return event, fmt.Errorf("delete the tables: %w", err)
		}
		// Only entries of this type can link to each other here. The entries stay
		// for now, without a type.
		if err := q.DeleteTypeLinks(ctx, id); err != nil {
			return event, fmt.Errorf("delete the links: %w", err)
		}
		if err := q.DeleteContentType(ctx, id); err != nil {
			return event, fmt.Errorf("delete the content type: %w", err)
		}
		return deleted, nil
	})
	if err != nil {
		return err
	}
	// The limit of the change also holds here, so the client gets the answer.
	e.RemoveDeletedEntries(ctx, tenant)
	return nil
}

// cleanupBatch is the number of entries that one transaction of
const cleanupBatch = 500

// RemoveDeletedEntries removes the rows of entries of deleted types. Postgres
// checks each relation field of the tenant for each row, so this runs after the
// change of the schema, in short transactions that do not stop other work. It
// skips rows that other work has, and stops at its time limit. An error is only
// logged, because the type is gone already, and the next deletion takes what is
// left. A daily job also calls this.
func (e Engine) RemoveDeletedEntries(ctx context.Context, tenant db.Tenant) {
	ctx, cancel := context.WithTimeout(ctx, e.cleanupTimeout)
	defer cancel()
	for removed := int64(cleanupBatch); removed == cleanupBatch; {
		err := e.db.InTenantSchema(ctx, tenant, func(tx pgx.Tx, _ int64) error {
			var err error
			removed, err = tenantdb.New(tx).DeleteOrphanDocuments(ctx, cleanupBatch)
			return err
		})
		if err != nil {
			slog.WarnContext(ctx, "entries of a deleted content type stay for later", "tenant", tenant.Key, "error", err)
			return
		}
	}
}
