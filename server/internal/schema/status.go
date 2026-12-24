package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// A publication does not copy the values of hidden parts. When a part is shown
// again, the draft and the published version of an entry can differ in it. The
// queries of this file set the status "changed" for such entries. They change
// nothing else: the content of the entry is the same.
//
// A content type that is shown again needs nothing: its entries cannot change
// while it is hidden, and these queries also read the entries of hidden types.

// visibleLocales selects the codes of the languages that are not hidden.
const visibleLocales = "(SELECT code FROM locales WHERE NOT hidden)"

// markShown sets the status after a change of the type t that shows fields, or
// that shows a block type. types are the types after the change.
func markShown(ctx context.Context, tx pgx.Tx, types []ContentType, t ContentType, steps []Step) error {
	var (
		shown []uuid.UUID
		typ   bool
	)
	for _, s := range steps {
		switch s.Kind {
		case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_FIELD:
			shown = append(shown, s.FieldID)
		case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_TYPE:
			typ = t.Kind == Block
		}
	}
	// The blocks of a hidden type are not on the website.
	if len(shown) == 0 && !typ || t.Kind == Block && t.Hidden {
		return nil
	}
	if t.Kind == Block {
		return markShownBlocks(ctx, tx, types, t, shown, typ)
	}

	var columns, translated []string
	var linked []uuid.UUID
	for _, f := range t.Fields {
		switch {
		case !slices.Contains(shown, f.ID):
		case f.Linked():
			linked = append(linked, f.ID)
		case f.Translated:
			translated = append(translated, differs(f))
		default:
			columns = append(columns, differs(f))
		}
	}
	var parts []string
	if len(columns) > 0 {
		parts = append(parts, differingRows(t.Table(), false, strings.Join(columns, " OR ")))
	}
	if len(translated) > 0 {
		parts = append(parts, differingRows(t.LanguageTable(), true, strings.Join(translated, " OR ")))
	}
	args := pgx.NamedArgs{}
	if len(linked) > 0 {
		parts = append(parts, differingLinks("field_id = ANY(@fields) AND (locale IS NULL OR locale IN "+
			visibleLocales+")"))
		args["fields"] = linked
	}
	return markChanged(ctx, tx, parts, args)
}

// markShownBlocks reads all visible blocks fields. Only an entry with a block of
// the shown part gets the status. It can also get it for another hidden part of
// the field, which the published version does not have.
func markShownBlocks(
	ctx context.Context, tx pgx.Tx, types []ContentType, t ContentType, shown []uuid.UUID, typ bool,
) error {
	predicate := typePredicate
	if !typ {
		keys := make([]string, len(shown))
		for i, id := range shown {
			keys[i] = fmt.Sprintf(`exists(@.data."%s")`, id)
		}
		predicate += " && (" + strings.Join(keys, " || ") + ")"
	}
	var parts []string
	for _, c := range types {
		if c.Kind == Block {
			continue
		}
		for _, f := range c.Fields {
			if f.Kind != Blocks || f.Hidden {
				continue
			}
			table := c.Table()
			if f.Translated {
				table = c.LanguageTable()
			}
			has := "jsonb_path_exists(%s." + quote(f.Name) + ", @path::jsonpath, @vars::jsonb)"
			where := differs(f) + " AND (" + fmt.Sprintf(has, "d") + " OR " + fmt.Sprintf(has, "p") + ")"
			parts = append(parts, differingRows(table, f.Translated, where))
		}
	}
	return markChanged(ctx, tx, parts, pgx.NamedArgs{
		"path": blockPath(types, predicate), "vars": map[string]any{"type": t.ID},
	})
}

// markShownLocale sets the status after a language is shown again. There, the
// published version can also not have the language.
func markShownLocale(ctx context.Context, tx pgx.Tx, code string) error {
	types, err := Load(ctx, tx)
	if err != nil {
		return err
	}
	for _, t := range types {
		if !t.Translated() {
			continue
		}
		where := []string{"d.state IS NULL", "p.state IS NULL"}
		var linked []uuid.UUID
		for _, f := range t.Fields {
			switch {
			case f.Hidden || !f.Translated:
			case f.Linked():
				linked = append(linked, f.ID)
			default:
				where = append(where, differs(f))
			}
		}
		rows := func(state string) string {
			return "(SELECT * FROM " + quote(t.LanguageTable()) +
				" WHERE state = '" + state + "' AND locale = @locale)"
		}
		parts := []string{"SELECT doc_id FROM " + rows("draft") + " d FULL JOIN " + rows("published") +
			" p USING (doc_id) WHERE " + strings.Join(where, " OR ")}
		args := pgx.NamedArgs{"locale": code}
		if len(linked) > 0 {
			parts = append(parts, differingLinks("field_id = ANY(@fields) AND locale = @locale"))
			args["fields"] = linked
		}
		if err := markChanged(ctx, tx, parts, args); err != nil {
			return err
		}
	}
	return nil
}

// differs is true if the column of the field differs between the rows d and p.
func differs(f Field) string {
	column := quote(f.Name)
	// 1.0 and 1.00 are not the same value, see the status of a save.
	if f.Kind == Decimal {
		column += "::text"
	}
	return "d." + column + " IS DISTINCT FROM p." + column
}

// differingRows selects doc_id of the entries whose draft row d and published
// row p of a table differ. A language table has the rows of each language.
func differingRows(table string, translated bool, where string) string {
	on := "p.doc_id = d.doc_id AND p.state = 'published'"
	if translated {
		on += " AND p.locale = d.locale"
		where = "d.locale IN " + visibleLocales + " AND (" + where + ")"
	}
	return "SELECT d.doc_id FROM " + quote(table) + " d JOIN " + quote(table) + " p ON " + on +
		" WHERE d.state = 'draft' AND (" + where + ")"
}

// differingLinks selects doc_id of the entries with a link that only one of the
// two versions has.
func differingLinks(where string) string {
	return "SELECT source_id FROM links WHERE blocks_field_id IS NULL AND " + where +
		" GROUP BY source_id, field_id, locale, position, target_id, target_asset HAVING count(*) = 1"
}

// markChanged sets the status of the published entries that one of the queries
// selects. The array makes Postgres run each query one time, also with
// statistics that are not current.
func markChanged(ctx context.Context, tx pgx.Tx, parts []string, args pgx.NamedArgs) error {
	if len(parts) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE documents SET status = 'changed' WHERE status = 'published' AND id = ANY(ARRAY("+
		strings.Join(parts, " UNION ALL ")+"))", noCache, args)
	if err != nil {
		return fmt.Errorf("change the status of the entries: %w", err)
	}
	return nil
}
