//go:build integration

package schematest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/schema"
)

// The JSON of rich texts and blocks and the rows of links must agree. This code
// does not use the code of package content, so that a test can trust it.

// Ref is one reference of a rich text or of a blocks value.
type Ref struct {
	// Field is the innermost field.
	Field uuid.UUID
	// Block is the innermost block, or the nil UUID outside blocks.
	Block    uuid.UUID
	Target   uuid.UUID
	Asset    bool
	Position int
}

type blockTypes map[uuid.UUID]schema.ContentType

func blockTypesOf(types []schema.ContentType) blockTypes {
	out := blockTypes{}
	for _, t := range types {
		if t.Kind == schema.Block {
			out[t.ID] = t
		}
	}
	return out
}

// References gives the references of the JSON value of a rich text or blocks
// field. It checks the form of the blocks. Only the values of fields that exist
// count, also of hidden ones.
func References(types []schema.ContentType, f schema.Field, value any) ([]Ref, error) {
	blocks := blockTypesOf(types)
	var (
		out      []Ref
		problems []error
		seen     = map[uuid.UUID]bool{}
		walk     func(f schema.Field, value any, block uuid.UUID, level int)
	)
	wrong := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}
	add := func(f schema.Field, block uuid.UUID, position int, value any, asset bool) {
		text, _ := value.(string)
		id, err := uuid.Parse(text)
		if err != nil {
			wrong("the field %s has a wrong ID %v", f.Name, value)
			return
		}
		out = append(out, Ref{Field: f.ID, Block: block, Target: id, Asset: asset, Position: position})
	}
	walk = func(f schema.Field, value any, block uuid.UUID, level int) {
		switch f.Kind {
		case schema.Relation, schema.Media:
			list, ok := value.([]any)
			if !ok {
				list = []any{value}
			}
			for i, item := range list {
				add(f, block, i, item, f.Kind == schema.Media)
			}
		case schema.RichText:
			position := 0
			var visit func(node any)
			visit = func(node any) {
				n, _ := node.(map[string]any)
				if n["type"] == "image" {
					attrs, _ := n["attrs"].(map[string]any)
					add(f, block, position, attrs["asset"], true)
					position++
				}
				children, _ := n["content"].([]any)
				for _, child := range children {
					visit(child)
				}
			}
			visit(value)
		case schema.Blocks:
			list, ok := value.([]any)
			if !ok || len(list) == 0 || level > schema.MaxBlockDepth {
				wrong("the field %s has a wrong value at level %d: %v", f.Name, level, value)
				return
			}
			for _, item := range list {
				object, _ := item.(map[string]any)
				idText, _ := object["id"].(string)
				typeText, _ := object["type"].(string)
				data, hasData := object["data"].(map[string]any)
				id, idErr := uuid.Parse(idText)
				typeID, typeErr := uuid.Parse(typeText)
				if len(object) != 3 || !hasData || idErr != nil || typeErr != nil || seen[id] {
					wrong("the field %s has a wrong block %v", f.Name, item)
					continue
				}
				seen[id] = true
				t, ok := blocks[typeID]
				if !ok {
					wrong("the field %s has a block of a type that does not exist: %v", f.Name, typeID)
					continue
				}
				for _, inner := range t.Fields {
					if v, ok := data[inner.ID.String()]; ok {
						walk(inner, v, id, level+1)
					}
				}
			}
		}
	}
	walk(f, value, uuid.Nil(), 0)
	return out, errors.Join(problems...)
}

// checkBlockTypes checks the rules of block types and of blocks fields.
func checkBlockTypes(types []schema.ContentType) error {
	blocks := blockTypesOf(types)
	var problems []error
	wrong := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}
	var height func(id uuid.UUID, seen int) int
	height = func(id uuid.UUID, seen int) int {
		out := 0
		for _, f := range blocks[id].Fields {
			if f.Kind != schema.Blocks || seen > schema.MaxBlockDepth {
				continue
			}
			for _, inner := range f.Settings.BlockTypes {
				out = max(out, 1+height(inner, seen+1))
			}
		}
		return out
	}
	for _, t := range types {
		if t.Kind == schema.Block && (t.Public || t.PreviewURL != "") {
			wrong("%s: a block type is public or has a preview address", t.Name)
		}
		if height(t.ID, 0) > schema.MaxBlockDepth {
			wrong("%s: the blocks are too deep", t.Name)
		}
		for _, f := range t.Fields {
			if t.Kind == schema.Block && (f.Translated || f.IsUnique()) {
				wrong("%s.%s: a field of a block type is translated or unique", t.Name, f.Name)
			}
			switch f.Kind {
			case schema.Blocks:
				if len(f.Settings.BlockTypes) == 0 {
					wrong("%s.%s: no block types", t.Name, f.Name)
				}
				for _, id := range f.Settings.BlockTypes {
					if _, ok := blocks[id]; !ok {
						wrong("%s.%s: the block type %v does not exist", t.Name, f.Name, id)
					}
				}
			case schema.Relation:
				if _, ok := blocks[f.Settings.Target]; ok {
					wrong("%s.%s: the target is a block type", t.Name, f.Name)
				}
			}
		}
	}
	return errors.Join(problems...)
}

// referenceLine is the text of one row of links.
func referenceLine(source uuid.UUID, state, locale string, root uuid.UUID, r Ref) string {
	return fmt.Sprintf("%s %s %q root %s field %s block %s %d asset %v %s",
		source, state, locale, root, r.Field, r.Block, r.Position, r.Asset, r.Target)
}

// checkReferences compares the rows of links of the rich texts and blocks of a
// type with the values of its columns.
func checkReferences(ctx context.Context, tx pgx.Tx, types []schema.ContentType, t schema.ContentType) error {
	var (
		want, got []string
		rich      = []uuid.UUID{}
		problems  []error
	)
	for _, f := range t.Fields {
		if !f.HasReferences() {
			continue
		}
		if f.Kind == schema.RichText {
			rich = append(rich, f.ID)
		}
		table, locale := "c_"+t.Name, "''"
		if f.Translated {
			table, locale = "l_"+t.Name, "locale"
		}
		rows, err := tx.Query(ctx, fmt.Sprintf("SELECT doc_id, state, %s, %s::text FROM %s WHERE %s IS NOT NULL",
			locale, quote(f.Name), quote(table), quote(f.Name)), pgx.QueryExecModeDescribeExec)
		if err != nil {
			return err
		}
		var (
			source             uuid.UUID
			state, code, value string
		)
		_, err = pgx.ForEachRow(rows, []any{&source, &state, &code, &value}, func() error {
			var doc any
			if err := json.Unmarshal([]byte(value), &doc); err != nil {
				return err
			}
			refs, err := References(types, f, doc)
			if err != nil {
				problems = append(problems, fmt.Errorf("%s %s: %w", source, state, err))
			}
			for _, r := range refs {
				want = append(want, referenceLine(source, state, code, f.ID, r))
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT k.source_id, k.state, coalesce(k.locale, ''),
			coalesce(k.blocks_field_id, k.field_id), k.field_id, k.block_id, k.position,
			coalesce(k.target_id, k.target_asset), k.target_asset IS NOT NULL
		FROM links k JOIN documents d ON d.id = k.source_id
		WHERE d.type_id = $1 AND (k.blocks_field_id IS NOT NULL OR k.field_id = ANY($2))`, t.ID, rich)
	if err != nil {
		return err
	}
	var (
		source, root uuid.UUID
		block        *uuid.UUID
		state, code  string
		r            Ref
	)
	_, err = pgx.ForEachRow(rows,
		[]any{&source, &state, &code, &root, &r.Field, &block, &r.Position, &r.Target, &r.Asset},
		func() error {
			r.Block = uuid.Nil()
			if block != nil {
				r.Block = *block
			}
			got = append(got, referenceLine(source, state, code, root, r))
			return nil
		})
	if err != nil {
		return err
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		problems = append(problems, fmt.Errorf("links = %q, the values have %q", got, want))
	}
	return errors.Join(problems...)
}
