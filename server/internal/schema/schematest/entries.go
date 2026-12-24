//go:build integration

// Package schematest has helpers for integration tests of content types and
// entries: it writes and reads entries with the rights of the tenant role, and
// compares the database with the stored definitions.
package schematest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// Values are the values of one row by field name. A value is the text form of
// Postgres (string), the values of a select with many values ([]string), or the
// targets of a relation with many targets ([]uuid.UUID). A field without a value
// is not in the map.
type Values map[string]any

// State is the draft or the published form of an entry.
type State struct {
	// Shared has the fields that are not translated.
	Shared Values
	// Languages has the translated fields. A language with an empty map is a
	// language that the entry has.
	Languages map[string]Values
}

// Entry is one document. A nil state does not exist.
type Entry struct {
	Draft, Published *State
}

func (e Entry) states() map[string]*State {
	return map[string]*State{"draft": e.Draft, "published": e.Published}
}

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

// columnType is the Postgres type of a field, or "" for a field without a
// column. It does not use the code of the engine, so that a test of the engine
// can trust it.
func columnType(f schema.Field) string {
	switch f.Kind {
	case schema.Select:
		if f.Settings.Multiple {
			return "text[]"
		}
	case schema.RichText, schema.Blocks:
		return "jsonb"
	case schema.Integer:
		return "bigint"
	case schema.Decimal:
		return "numeric"
	case schema.Boolean:
		return "boolean"
	case schema.Date:
		return "date"
	case schema.DateTime:
		return "timestamp with time zone"
	case schema.Relation, schema.Media:
		if f.Settings.Multiple {
			return ""
		}
		return "uuid"
	}
	return "text"
}

// InsertEntry writes a new entry. Run it in InTenantSchema, with a type that
// was read in the same transaction.
func InsertEntry(ctx context.Context, tx pgx.Tx, t schema.ContentType, e Entry) (uuid.UUID, error) {
	id := uuid.NewV7()
	if _, err := tx.Exec(ctx, "INSERT INTO documents (id, type_id) VALUES ($1, $2)", id, t.ID); err != nil {
		return id, fmt.Errorf("insert the document: %w", err)
	}
	if e.Published != nil {
		_, err := tx.Exec(ctx, `UPDATE documents SET status = 'published', published_at = now(),
			first_published_at = now() WHERE id = $1`, id)
		if err != nil {
			return id, fmt.Errorf("publish the document: %w", err)
		}
	}
	types, err := schema.Load(ctx, tx)
	if err != nil {
		return id, err
	}
	for _, state := range []string{"draft", "published"} {
		s := e.states()[state]
		if s == nil {
			continue
		}
		err := insertRow(ctx, tx, t, "c_"+t.Name, false, []string{"doc_id", "state"}, []any{id, state}, s.Shared)
		if err != nil {
			return id, err
		}
		if err := insertLinks(ctx, tx, types, t, id, state, nil, s.Shared); err != nil {
			return id, err
		}
		for locale, values := range s.Languages {
			err := insertRow(ctx, tx, t, "l_"+t.Name, true,
				[]string{"doc_id", "state", "locale"}, []any{id, state, locale}, values)
			if err != nil {
				return id, err
			}
			if err := insertLinks(ctx, tx, types, t, id, state, &locale, values); err != nil {
				return id, err
			}
		}
	}
	return id, nil
}

func insertRow(
	ctx context.Context, tx pgx.Tx, t schema.ContentType, table string, translated bool,
	keys []string, args []any, values Values,
) error {
	columns, params := slices.Clone(keys), []string{}
	for i := range args {
		params = append(params, fmt.Sprintf("$%d", i+1))
	}
	for name, value := range values {
		i := slices.IndexFunc(t.Fields, func(f schema.Field) bool { return f.Name == name })
		if i < 0 || t.Fields[i].Translated != translated {
			return fmt.Errorf("the value %s is not a field of the table %s", name, table)
		}
		sqlType := columnType(t.Fields[i])
		if sqlType == "" {
			continue
		}
		args = append(args, value)
		columns = append(columns, quote(name))
		// The value is sent as text, so that Postgres reads it.
		from := "text"
		if sqlType == "text[]" {
			from = "text[]"
		}
		params = append(params, fmt.Sprintf("$%d::%s::%s", len(args), from, sqlType))
	}
	statement := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		quote(table), strings.Join(columns, ", "), strings.Join(params, ", "))
	if _, err := tx.Exec(ctx, statement, append([]any{pgx.QueryExecModeDescribeExec}, args...)...); err != nil {
		return fmt.Errorf("insert into %s: %w", table, err)
	}
	return nil
}

func insertLinks(
	ctx context.Context, tx pgx.Tx, types []schema.ContentType, t schema.ContentType, source uuid.UUID, state string,
	locale *string, values Values,
) error {
	for _, f := range t.Fields {
		if text, ok := values[f.Name].(string); ok && f.HasReferences() {
			if err := insertReferences(ctx, tx, types, f, source, state, locale, text); err != nil {
				return err
			}
		}
		targets, ok := values[f.Name].([]uuid.UUID)
		if !ok || !f.Linked() {
			continue
		}
		column := "target_id"
		if f.Kind == schema.Media {
			column = "target_asset"
		}
		for position, target := range targets {
			_, err := tx.Exec(ctx, `INSERT INTO links (source_id, state, field_id, locale, position, `+column+`)
				VALUES ($1, $2, $3, $4, $5, $6)`, source, state, f.ID, locale, position, target)
			if err != nil {
				return fmt.Errorf("insert a link: %w", err)
			}
		}
	}
	return nil
}

func insertReferences(
	ctx context.Context, tx pgx.Tx, types []schema.ContentType, f schema.Field, source uuid.UUID, state string,
	locale *string, text string,
) error {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return err
	}
	refs, err := References(types, f, value)
	if err != nil {
		return err
	}
	for _, r := range refs {
		var block, root *uuid.UUID
		if r.Block != uuid.Nil() {
			block, root = &r.Block, &f.ID
		}
		column := "target_id"
		if r.Asset {
			column = "target_asset"
		}
		_, err := tx.Exec(ctx, `INSERT INTO links
			(source_id, state, field_id, locale, position, `+column+`, block_id, blocks_field_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			source, state, r.Field, locale, r.Position, r.Target, block, root)
		if err != nil {
			return fmt.Errorf("insert a reference: %w", err)
		}
	}
	return nil
}

// ReadEntries reads all entries of a type, in the form of InsertEntry.
func ReadEntries(ctx context.Context, tx pgx.Tx, t schema.ContentType) (map[uuid.UUID]Entry, error) {
	entries := map[uuid.UUID]Entry{}
	ids, err := collectIDs(ctx, tx, "SELECT id FROM documents WHERE type_id = $1", t.ID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		entries[id] = Entry{}
	}
	get := func(id uuid.UUID, state string) *State {
		return entries[id].states()[state]
	}
	err = readRows(ctx, tx, t, "c_"+t.Name, false, func(id uuid.UUID, state, _ string, values Values) error {
		e, ok := entries[id]
		if !ok {
			return fmt.Errorf("a row of c_%s has an entry of another type", t.Name)
		}
		s := &State{Shared: values, Languages: map[string]Values{}}
		if state == "draft" {
			e.Draft = s
		} else {
			e.Published = s
		}
		entries[id] = e
		return nil
	})
	if err != nil {
		return nil, err
	}
	if t.Translated() {
		err = readRows(ctx, tx, t, "l_"+t.Name, true, func(id uuid.UUID, state, locale string, values Values) error {
			get(id, state).Languages[locale] = values
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// checkReferences compares the links of the rich texts.
	rich := []uuid.UUID{}
	for _, f := range t.Fields {
		if f.Kind == schema.RichText {
			rich = append(rich, f.ID)
		}
	}
	rows, err := tx.Query(ctx, `SELECT k.source_id, k.state, k.field_id, coalesce(k.locale, ''),
			coalesce(k.target_id, k.target_asset), k.target_asset IS NOT NULL
		FROM links k JOIN documents d ON d.id = k.source_id WHERE d.type_id = $1
		AND k.blocks_field_id IS NULL AND NOT k.field_id = ANY($2)
		ORDER BY k.source_id, k.state, k.field_id, k.locale, k.position`, t.ID, rich)
	if err != nil {
		return nil, err
	}
	var (
		source, field, target uuid.UUID
		state, locale         string
		asset                 bool
	)
	_, err = pgx.ForEachRow(rows, []any{&source, &state, &field, &locale, &target, &asset}, func() error {
		f, ok := t.Field(field)
		s := get(source, state)
		if !ok || !f.Linked() || f.Translated != (locale != "") || asset != (f.Kind == schema.Media) {
			return fmt.Errorf("a link of the field %s does not match the definition", field)
		}
		if s == nil {
			return fmt.Errorf("a link of %s has no %s row", source, state)
		}
		values := s.Shared
		if locale != "" {
			values = s.Languages[locale]
		}
		if values == nil {
			return fmt.Errorf("a link of %s has no row of the language %s", source, locale)
		}
		targets, _ := values[f.Name].([]uuid.UUID)
		values[f.Name] = append(targets, target)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func collectIDs(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func readRows(
	ctx context.Context, tx pgx.Tx, t schema.ContentType, table string, translated bool,
	fn func(id uuid.UUID, state, locale string, values Values) error,
) error {
	selected := []string{"doc_id", "state", "''"}
	if translated {
		selected[2] = "locale"
	}
	var fields []schema.Field
	for _, f := range t.Fields {
		sqlType := columnType(f)
		if f.Translated != translated || sqlType == "" {
			continue
		}
		fields = append(fields, f)
		column := quote(f.Name)
		if sqlType != "text[]" {
			column += "::text"
		}
		selected = append(selected, column)
	}
	rows, err := tx.Query(ctx, "SELECT "+strings.Join(selected, ", ")+" FROM "+quote(table),
		pgx.QueryExecModeDescribeExec)
	if err != nil {
		return fmt.Errorf("read %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id            uuid.UUID
			state, locale string
		)
		dest := []any{&id, &state, &locale}
		for _, f := range fields {
			if columnType(f) == "text[]" {
				dest = append(dest, new([]string))
			} else {
				dest = append(dest, new(*string))
			}
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("read %s: %w", table, err)
		}
		values := Values{}
		for i, f := range fields {
			switch v := dest[i+3].(type) {
			case *[]string:
				if *v != nil {
					values[f.Name] = *v
				}
			case **string:
				if *v != nil {
					values[f.Name] = **v
				}
			}
		}
		if err := fn(id, state, locale, values); err != nil {
			return err
		}
	}
	return rows.Err()
}
