//go:build integration

package schematest

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// table is what the catalog must say about one table. Each entry is one line.
type table struct {
	columns, constraints, indexes []string
}

func hexID(id uuid.UUID) string { return hex.EncodeToString(id[:]) }

// expected gives the tables that the stored definition of a type must have.
func expected(t schema.ContentType) map[string]table {
	out := map[string]table{}
	for _, translated := range []bool{false, true} {
		if translated && !t.Translated() {
			continue
		}
		name, kind, keys := "c_"+t.Name, "c", "doc_id,state"
		tb := table{columns: []string{"doc_id uuid not null", "state text not null"}}
		if translated {
			name, kind, keys = "l_"+t.Name, "l", "doc_id,state,locale"
			tb.columns = append(tb.columns, "locale text not null")
			tb.constraints = []string{"l_entry f doc_id,state c_" + t.Name, "l_locale f locale locales"}
		} else {
			tb.constraints = []string{"c_state c state", "c_document f doc_id documents"}
		}
		pk := "pk_" + hexID(t.ID) + "_" + kind
		tb.constraints = append(tb.constraints, pk+" p "+sorted(keys))
		tb.indexes = []string{pk + " unique " + keys}

		for _, f := range t.Fields {
			sqlType := columnType(f)
			if f.Translated != translated || sqlType == "" {
				continue
			}
			object := "f_" + hexID(f.ID) + "_"
			tb.columns = append(tb.columns, f.Name+" "+sqlType)
			if f.Required && !f.Hidden {
				tb.constraints = append(tb.constraints, object+"required c "+sorted(f.Name+",state")+" required")
			}
			switch f.Kind {
			case schema.Text, schema.LongText, schema.Slug, schema.Select:
				tb.constraints = append(tb.constraints, object+"empty c "+f.Name+" empty "+sqlType)
			case schema.Relation:
				tb.constraints = append(tb.constraints, object+"fk f "+f.Name+" documents")
				tb.indexes = append(tb.indexes, object+"idx plain "+f.Name)
			case schema.Media:
				tb.constraints = append(tb.constraints, object+"fk f "+f.Name+" assets")
				tb.indexes = append(tb.indexes, object+"idx plain "+f.Name)
			}
			if f.Kind == schema.Slug || f.Kind == schema.Text && f.Settings.Unique {
				on := "state," + f.Name
				if translated {
					on = "state,locale," + f.Name
				}
				tb.indexes = append(tb.indexes, object+"unique unique "+on)
			}
		}
		out[name] = tb
	}
	return out
}

func sorted(list string) string {
	parts := strings.Split(list, ",")
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

func lines(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	slices.Sort(out)
	return out, err
}

func actual(ctx context.Context, tx pgx.Tx, name string) (tb table, err error) {
	relation := quote(name)
	tb.columns, err = lines(ctx, tx, `SELECT attname || ' ' || format_type(atttypid, atttypmod) ||
			CASE WHEN attnotnull THEN ' not null' ELSE '' END
		FROM pg_attribute WHERE attrelid = to_regclass($1) AND attnum > 0 AND NOT attisdropped`, relation)
	if err != nil {
		return tb, err
	}
	// Postgres 18 lists NOT NULL as constraints. The columns show it already.
	tb.constraints, err = lines(ctx, tx, `SELECT conname || ' ' || contype::text || ' ' ||
			(SELECT string_agg(attname, ',' ORDER BY attname COLLATE "C") FROM pg_attribute
				WHERE attrelid = conrelid AND attnum = ANY(conkey)) ||
			CASE
				WHEN contype = 'f' THEN ' ' || (SELECT relname FROM pg_class WHERE oid = confrelid)
				WHEN conname LIKE 'f\_%' AND pg_get_constraintdef(oid) LIKE '%''draft''%IS NOT NULL%' THEN ' required'
				WHEN pg_get_constraintdef(oid) LIKE '%<> ''''::text%' THEN ' empty text'
				WHEN pg_get_constraintdef(oid) LIKE '%<> ''{}''::text[]%' THEN ' empty text[]'
				ELSE ''
			END
		FROM pg_constraint WHERE conrelid = to_regclass($1) AND contype <> 'n' AND convalidated`, relation)
	if err != nil {
		return tb, err
	}
	tb.indexes, err = lines(ctx, tx, `SELECT c.relname || CASE WHEN i.indisunique THEN ' unique ' ELSE ' plain ' END ||
			(SELECT string_agg(a.attname, ',' ORDER BY k.n) FROM unnest(i.indkey) WITH ORDINALITY k(attnum, n)
				JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = k.attnum)
		FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE i.indrelid = to_regclass($1) AND i.indisvalid`, relation)
	return tb, err
}

// Check compares the tables of the tenant with the stored definitions, and the
// definitions with their own rules. Run it in InTenantSchema.
func Check(ctx context.Context, tx pgx.Tx) error {
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return err
	}
	var failures []error
	want := map[string]table{}
	for _, t := range types {
		if t.Kind != schema.Block {
			for name, tb := range expected(t) {
				want[name] = tb
			}
		}
		if t.TitleField != uuid.Nil() {
			if f, ok := t.Field(t.TitleField); !ok || f.Kind != schema.Text || f.Hidden {
				failures = append(failures, fmt.Errorf("%s: the title field is wrong", t.Name))
			}
		}
		for _, f := range t.Fields {
			if f.Settings.SourceField != uuid.Nil() {
				if source, ok := t.Field(f.Settings.SourceField); !ok || source.Kind != schema.Text {
					failures = append(failures, fmt.Errorf("%s.%s: the source field is wrong", t.Name, f.Name))
				}
			}
		}
	}

	names, err := lines(ctx, tx, `SELECT relname::text FROM pg_class WHERE relnamespace = current_schema()::regnamespace
		AND relkind = 'r' AND (relname LIKE 'c\_%' OR relname LIKE 'l\_%')`)
	if err != nil {
		return err
	}
	var wantNames []string
	for name := range want {
		wantNames = append(wantNames, name)
	}
	slices.Sort(wantNames)
	if !slices.Equal(names, wantNames) {
		failures = append(failures, fmt.Errorf("tables = %v, want %v", names, wantNames))
	}
	for _, name := range wantNames {
		have, err := actual(ctx, tx, name)
		if err != nil {
			return err
		}
		tb := want[name]
		for what, pair := range map[string][2][]string{
			"columns":     {have.columns, tb.columns},
			"constraints": {have.constraints, tb.constraints},
			"indexes":     {have.indexes, tb.indexes},
		} {
			slices.Sort(pair[1])
			if !slices.Equal(pair[0], pair[1]) {
				failures = append(failures, fmt.Errorf("%s: %s = %q, want %q", name, what, pair[0], pair[1]))
			}
		}
	}

	if err := checkBlockTypes(types); err != nil {
		failures = append(failures, err)
	}

	// Links belong to a field with many targets, to a rich text or to a blocks
	// field, and have a language only for a translated field. A published entry
	// has a language.
	for _, t := range types {
		if t.Kind == schema.Block {
			continue
		}
		if err := checkReferences(ctx, tx, types, t); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", t.Name, err))
		}
		if _, err := ReadEntries(ctx, tx, t); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", t.Name, err))
			continue
		}
		// An entry is a draft only if it has no published version.
		wrong, err := lines(ctx, tx, fmt.Sprintf(`SELECT d.id::text FROM documents d WHERE d.type_id = $1
			AND (d.status = 'draft') = EXISTS (SELECT FROM %s c WHERE c.doc_id = d.id AND c.state = 'published')`,
			quote("c_"+t.Name)), t.ID)
		if err != nil {
			return err
		}
		if len(wrong) > 0 {
			failures = append(failures, fmt.Errorf("%s: entries with a wrong status: %v", t.Name, wrong))
		}
		if !t.Translated() {
			continue
		}
		lonely, err := lines(ctx, tx, fmt.Sprintf(`SELECT c.doc_id::text FROM %s c WHERE c.state = 'published'
			AND NOT EXISTS (SELECT FROM %s l WHERE l.doc_id = c.doc_id AND l.state = c.state)`,
			quote("c_"+t.Name), quote("l_"+t.Name)))
		if err != nil {
			return err
		}
		if len(lonely) > 0 {
			failures = append(failures, fmt.Errorf("%s: published entries without a language: %v", t.Name, lonely))
		}
	}
	return errors.Join(failures...)
}
