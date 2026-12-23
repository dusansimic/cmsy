package schema

import (
	"fmt"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// The queries of this file read the tables before a change, and tell what the
// change would do. They work with the rights of the tenant role.

// langRows gives the rows that the language table has after the change.
func langRows(current, next ContentType) string {
	base, lang := quote(baseName(current.Name)), quote(langName(current.Name))
	if !current.Translated() {
		return fmt.Sprintf("SELECT doc_id, state, @locale::text AS locale FROM %s", base)
	}
	rows := fmt.Sprintf("SELECT doc_id, state, locale FROM %s", lang)
	if turnsTranslationOn(current, next) {
		rows += fmt.Sprintf(` UNION ALL SELECT c.doc_id, c.state, @locale::text FROM %s c
	WHERE NOT EXISTS (SELECT FROM %s l WHERE l.doc_id = c.doc_id AND l.state = c.state)`, base, lang)
	}
	return rows
}

// valueSource tells where the values of a field are after the change.
type valueSource struct {
	// from has the rows that get the value, as r, and the tables that it reads.
	from string
	// value is the value of the field in a row of from.
	value string
	args  pgx.NamedArgs
}

// statement gives doc_id, state, locale and value. The locale is NULL for a
// field that is not translated.
func (s valueSource) statement() statement {
	return statement{
		sql:  fmt.Sprintf("SELECT r.doc_id, r.state, r.locale, %s AS value FROM %s", s.value, s.from),
		args: s.args,
	}
}

// valuesAfter is the source of the values that a field of the next type has
// after the change. The value of a relation with many targets is true if there
// is a link.
func valuesAfter(current, next ContentType, f Field, locale string) valueSource {
	base, lang := quote(baseName(current.Name)), quote(langName(current.Name))
	args := pgx.NamedArgs{"locale": locale, "field": f.ID}
	before, existed := current.Field(f.ID)

	// The rows of the table that has the value after the change.
	rows := fmt.Sprintf("SELECT doc_id, state, NULL::text AS locale FROM %s", base)
	if f.Translated {
		rows = langRows(current, next)
	}
	source := func(value, join string) valueSource {
		return valueSource{from: fmt.Sprintf("(%s) r %s", rows, join), value: value, args: args}
	}
	// The language of the old value of a translated field.
	oldLocale := "r.locale"
	if !f.Translated {
		oldLocale = "@locale"
	}

	if f.ManyRelation() {
		if !existed {
			return source("NULL::boolean", "")
		}
		if !before.Translated {
			oldLocale = "NULL::text"
		}
		return source(fmt.Sprintf(`CASE WHEN EXISTS (SELECT FROM links k WHERE k.source_id = r.doc_id
	AND k.state = r.state AND k.field_id = @field AND k.locale IS NOT DISTINCT FROM %s) THEN true END`, oldLocale), "")
	}
	if !existed {
		return source("NULL::text", "")
	}
	table, on := base, "t.doc_id = r.doc_id AND t.state = r.state"
	if before.Translated {
		table, on = lang, on+" AND t.locale = "+oldLocale
	}
	return source("t."+quote(before.Name), fmt.Sprintf("LEFT JOIN %s t ON %s", table, on))
}

// missingRows selects the published rows without a value.
func missingRows(values statement) statement {
	values.sql = "SELECT doc_id, locale FROM (" + values.sql + ") v WHERE state = 'published' AND value IS NULL"
	return values
}

// duplicateRows selects the rows whose value another entry has too, in the same
// state and language.
func duplicateRows(values statement) statement {
	values.sql = `SELECT doc_id, locale FROM (
	SELECT doc_id, locale, count(*) OVER (PARTITION BY state, locale, value) AS n
	FROM (` + values.sql + `) v WHERE value IS NOT NULL) d WHERE n > 1`
	return values
}

func countEntries(rows statement) statement {
	rows.sql = "SELECT count(DISTINCT doc_id) FROM (" + rows.sql + ") e"
	return rows
}

// firstEntries gives the first 20 entries of the rows.
func firstEntries(rows statement) statement {
	rows.sql = "SELECT DISTINCT doc_id, coalesce(locale, '') FROM (" + rows.sql + ") e ORDER BY 1, 2 LIMIT 20"
	return rows
}

// affected is the query for the number of entries whose data a step changes,
// hides or deletes. It returns false if the number has no meaning.
func affected(current, next ContentType, s Step, locale string) (statement, bool) {
	switch s.Kind {
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_TYPE, cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_TYPE:
		return statement{
			sql: "SELECT count(*) FROM documents WHERE type_id = @type", args: pgx.NamedArgs{"type": current.ID},
		}, true
	}
	f, ok := current.Field(s.FieldID)
	if !ok {
		return statement{}, false
	}
	// otherLanguages selects the values that turning translation off deletes.
	otherLanguages := ""
	args := pgx.NamedArgs{"field": f.ID, "locale": locale}
	switch s.Kind {
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_FIELD,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_ON,
		cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_KIND:
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF:
		otherLanguages = " AND locale <> @locale"
	case cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_OPTIONS:
		after, _ := next.Field(f.ID)
		args["values"] = removedOptions(f, after)
	default:
		return statement{}, false
	}
	if f.ManyRelation() {
		return statement{
			sql: "SELECT count(DISTINCT source_id) FROM links WHERE field_id = @field" + otherLanguages, args: args,
		}, true
	}
	table := baseName(current.Name)
	if f.Translated {
		table = langName(current.Name)
	}
	condition := quote(f.Name) + " IS NOT NULL"
	if s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_OPTIONS {
		condition = quote(f.Name) + " = ANY(@values::text[])"
		if f.Settings.Multiple {
			condition = quote(f.Name) + " && @values::text[]"
		}
	}
	return statement{
		sql:  fmt.Sprintf("SELECT count(DISTINCT doc_id) FROM %s WHERE %s%s", quote(table), condition, otherLanguages),
		args: args,
	}, true
}

// titles is the query for the titles of entries, from the title field f: in the
// default language, else in any language.
func titles(t ContentType, f Field, locale string, ids any) statement {
	args := pgx.NamedArgs{"ids": ids, "locale": locale}
	table, order := baseName(t.Name), "(state = 'draft') DESC"
	if f.Translated {
		table, order = langName(t.Name), "(locale = @locale) DESC, (state = 'draft') DESC, locale"
	}
	return statement{sql: fmt.Sprintf(`SELECT DISTINCT ON (doc_id) doc_id, %[1]s FROM %[2]s
	WHERE doc_id = ANY(@ids) AND %[1]s IS NOT NULL ORDER BY doc_id, %[3]s`,
		quote(f.Name), quote(table), order), args: args}
}
