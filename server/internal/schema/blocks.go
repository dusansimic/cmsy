package schema

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// The queries of this file search the blocks in the columns of the blocks
// fields. The blocks are JSON without an index, so they read all values. A path
// expression of Postgres does this without changing a value into text.

// blockColumn is a column with blocks.
type blockColumn struct {
	table, column string
	field         uuid.UUID
	translated    bool
}

// blockColumns are the columns of all blocks fields, also of hidden fields and
// types.
func blockColumns(types []ContentType) []blockColumn {
	var out []blockColumn
	for _, t := range types {
		if t.Kind == Block {
			continue
		}
		for _, f := range t.Fields {
			if f.Kind != Blocks {
				continue
			}
			table := t.Table()
			if f.Translated {
				table = t.LanguageTable()
			}
			out = append(out, blockColumn{table: table, column: f.Name, field: f.ID, translated: f.Translated})
		}
	}
	return out
}

// blockPath is a path expression that finds the blocks of a value, on all
// levels, for which the predicate is true, or that have such a block inside.
// Only blocks fields that exist count: the values of deleted fields stay until
// the next save. The IDs in the path come from the database.
func blockPath(types []ContentType, predicate string) string {
	filter := predicate
	for range MaxBlockDepth {
		var inside strings.Builder
		for _, t := range types {
			if t.Kind != Block {
				continue
			}
			for _, f := range t.Fields {
				if f.Kind == Blocks {
					fmt.Fprintf(&inside, ` || exists(@.data."%s"[*] ? (%s))`, f.ID, filter)
				}
			}
		}
		filter = predicate + inside.String()
	}
	return "$[*] ? (" + filter + ")"
}

// entriesWithBlocks selects doc_id of the entries that have a block, in the
// draft or in the published version, for which the predicate is true. vars are
// the variables of the predicate. It returns false if no type has a blocks
// field.
func entriesWithBlocks(types []ContentType, predicate string, vars map[string]any) (statement, bool) {
	var parts []string
	for _, c := range blockColumns(types) {
		parts = append(parts, fmt.Sprintf(
			"SELECT doc_id FROM %s WHERE jsonb_path_exists(%s, @path::jsonpath, @vars::jsonb)",
			quote(c.table), quote(c.column)))
	}
	return statement{
		sql:  strings.Join(parts, " UNION ALL "),
		args: pgx.NamedArgs{"path": blockPath(types, predicate), "vars": vars},
	}, len(parts) > 0
}

// typePredicate is true for a block of the type in the variable "type".
const typePredicate = "@.type == $type"

// blockAffected is one query for the numbers of entries that have a block whose
// data a step changes, hides or deletes, with one column for each step that has
// a number. steps tells which steps these are. It returns false if there is
// none.
func blockAffected(types []ContentType, current, next ContentType, all []Step) (query statement, steps []int, ok bool) {
	args := pgx.NamedArgs{}
	var matches, counts []string
	for i, s := range all {
		predicate, vars, ok := stepPredicate(current, next, s)
		if !ok {
			continue
		}
		path, variables := fmt.Sprintf("path%d", i), fmt.Sprintf("vars%d", i)
		args[path], args[variables] = blockPath(types, predicate), vars
		matches = append(matches, fmt.Sprintf("jsonb_path_exists(value, @%s::jsonpath, @%s::jsonb) AS m%d", path, variables, i))
		counts = append(counts, fmt.Sprintf("count(DISTINCT doc_id) FILTER (WHERE m%d)", i))
		steps = append(steps, i)
	}
	// The result of "#>" is in memory, so that Postgres reads a large value one
	// time for all steps. OFFSET 0 keeps the planner from joining the two
	// levels.
	var values []string
	for _, c := range blockColumns(types) {
		values = append(values, fmt.Sprintf("(SELECT doc_id, %s #> '{}' AS value FROM %s OFFSET 0)",
			quote(c.column), quote(c.table)))
	}
	if len(counts) == 0 || len(values) == 0 {
		return statement{}, nil, false
	}
	return statement{
		// The counts sort their input, so it must not have the large values.
		sql: "SELECT " + strings.Join(counts, ", ") + " FROM (SELECT doc_id, " + strings.Join(matches, ", ") +
			" FROM (" + strings.Join(values, " UNION ALL ") + ") v OFFSET 0) e",
		args: args,
	}, steps, true
}

// stepPredicate tells which blocks a step of a block type affects. It returns
// false if the number of entries has no meaning.
func stepPredicate(current, next ContentType, s Step) (predicate string, vars map[string]any, ok bool) {
	predicate, vars = typePredicate, map[string]any{"type": current.ID}
	switch s.Kind {
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_TYPE, cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_TYPE:
		return predicate, vars, true
	}
	f, found := current.Field(s.FieldID)
	if !found {
		return "", nil, false
	}
	switch s.Kind {
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_KIND:
		predicate += fmt.Sprintf(` && exists(@.data."%s")`, f.ID)
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_OPTIONS:
		after, _ := next.Field(f.ID)
		// True if one of the values is one of the removed options.
		predicate += fmt.Sprintf(` && @.data."%s"[*] == $values[*]`, f.ID)
		vars["values"] = removedOptions(f, after)
	default:
		return "", nil, false
	}
	return predicate, vars, true
}

// countBlockUses counts the entries that have a block of the type.
func countBlockUses(ctx context.Context, tx pgx.Tx, types []ContentType, id uuid.UUID) (int64, error) {
	query, ok := entriesWithBlocks(types, typePredicate, map[string]any{"type": id})
	if !ok {
		return 0, nil
	}
	return count(ctx, tx, countEntries(query))
}

// hasBlockUses is like countBlockUses, but it stops at the first entry.
func hasBlockUses(ctx context.Context, tx pgx.Tx, types []ContentType, id uuid.UUID) (found bool, err error) {
	query, ok := entriesWithBlocks(types, typePredicate, map[string]any{"type": id})
	if !ok {
		return false, nil
	}
	err = tx.QueryRow(ctx, "SELECT EXISTS ("+query.sql+")", noCache, query.args).Scan(&found)
	return found, err
}

// unlinkInside removes the links of the blocks inside the deleted blocks fields
// of a block type. Their rows name other fields, so the deletion of the field
// does not remove them. The values stay in the JSON until the next save.
//
// The statement has no join: the rows of links and the blocks of the JSON are
// grouped together, and a group with both gives the rows to delete. With a
// join, statistics that are not current can make Postgres read all values again
// for each row.
func unlinkInside(types []ContentType, current ContentType, deleted []uuid.UUID) ddl {
	var d ddl
	for _, id := range deleted {
		if f, ok := current.Field(id); !ok || f.Kind != Blocks {
			continue
		}
		for _, c := range blockColumns(types) {
			locale := "NULL::text"
			if c.translated {
				locale = "t.locale"
			}
			d.with(pgx.NamedArgs{"root": c.field, "path": fmt.Sprintf(`$.**."%s".**.id`, id)},
				`DELETE FROM links WHERE ctid = ANY(ARRAY(
	SELECT unnest(array_agg(row) FILTER (WHERE row IS NOT NULL)) FROM (
		SELECT source_id, state, locale, block_id, ctid AS row FROM links WHERE blocks_field_id = @root
		UNION ALL
		SELECT t.doc_id, t.state, %s, (found #>> '{}')::uuid, NULL::tid
		FROM %s t, jsonb_path_query(t.%s, @path::jsonpath) found) x
	GROUP BY source_id, state, locale, block_id HAVING bool_or(row IS NULL)))`,
				locale, quote(c.table), quote(c.column))
		}
	}
	return d
}
