package schema

import (
	"encoding/hex"
	"fmt"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// All identifiers in SQL go through quote. They come from validated names and
// from IDs.
func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

func baseName(typeName string) string { return "c_" + typeName }

func langName(typeName string) string { return "l_" + typeName }

// objectName names a constraint or an index after the ID of its field, so that a
// rename does not touch it.
func objectName(id uuid.UUID, suffix string) string {
	return "f_" + hex.EncodeToString(id[:]) + "_" + suffix
}

// tempName is the name of a column while it is renamed or moved. It can never be
// the name of a field.
func tempName(id uuid.UUID) string { return "~" + hex.EncodeToString(id[:]) }

// column is how a field is in the tables of its type.
type column struct {
	id   uuid.UUID
	name string
	// translated tells that the column is in the language table.
	translated bool
	sqlType    string
	required   bool
	unique     bool
	// empty is the value that the column does not accept, because "no value" is
	// always NULL.
	empty string
	// references is the table of a column with an ID, else empty.
	references string
}

// columnOf returns false for a field without a column.
func columnOf(f Field) (column, bool) {
	c := column{
		id: f.ID, name: f.Name, translated: f.Translated,
		required: f.IsRequired(), unique: f.IsUnique(), sqlType: "text",
	}
	switch f.Kind {
	case Text, LongText, Slug:
		c.empty = "''"
	case Select:
		c.empty = "''"
		if f.Settings.Multiple {
			c.sqlType, c.empty = "text[]", "'{}'"
		}
	case RichText, Blocks:
		c.sqlType = "jsonb"
	case Integer:
		c.sqlType = "bigint"
	case Decimal:
		c.sqlType = "numeric"
	case Boolean:
		c.sqlType = "boolean"
	case Date:
		c.sqlType = "date"
	case DateTime:
		c.sqlType = "timestamptz"
	case Relation:
		if f.Settings.Multiple {
			return column{}, false
		}
		c.sqlType, c.references = "uuid", "documents"
	case Media:
		if f.Settings.Multiple {
			return column{}, false
		}
		c.sqlType, c.references = "uuid", "assets"
	}
	return c, true
}

func columns(t ContentType) []column {
	var out []column
	for _, f := range t.Fields {
		if c, ok := columnOf(f); ok {
			out = append(out, c)
		}
	}
	return out
}

// convert changes an expression of the old type of a column into the new type.
func convert(expr string, before, after column) string {
	switch {
	case before.sqlType == "bigint" && after.sqlType == "numeric":
		return expr + "::numeric"
	case before.sqlType == "text" && after.sqlType == "text[]":
		return "CASE WHEN " + expr + " IS NOT NULL THEN ARRAY[" + expr + "] END"
	default:
		return expr
	}
}

// statement is one SQL statement with named arguments.
type statement struct {
	sql  string
	args pgx.NamedArgs
}

// ddl is the SQL of one change.
type ddl struct {
	statements []statement
	// addedBase and addedLang count the columns that the change adds to the
	// tables that exist.
	addedBase, addedLang int
}

func (d *ddl) add(format string, args ...any) {
	d.statements = append(d.statements, statement{sql: fmt.Sprintf(format, args...)})
}

func (d *ddl) with(args pgx.NamedArgs, format string, values ...any) {
	d.statements = append(d.statements, statement{sql: fmt.Sprintf(format, values...), args: args})
}

func (d *ddl) createBase(t ContentType) {
	d.add(`CREATE TABLE %s (
	doc_id uuid NOT NULL,
	state text NOT NULL,
	CONSTRAINT c_state CHECK (state IN ('draft', 'published')),
	CONSTRAINT %s PRIMARY KEY (doc_id, state),
	CONSTRAINT c_document FOREIGN KEY (doc_id) REFERENCES documents ON DELETE CASCADE)`,
		quote(baseName(t.Name)), quote(primaryKey(t.ID, "c")))
}

func (d *ddl) createLang(t ContentType) {
	d.add(`CREATE TABLE %s (
	doc_id uuid NOT NULL,
	state text NOT NULL,
	locale text NOT NULL,
	CONSTRAINT %s PRIMARY KEY (doc_id, state, locale),
	CONSTRAINT l_entry FOREIGN KEY (doc_id, state) REFERENCES %s ON DELETE CASCADE,
	CONSTRAINT l_locale FOREIGN KEY (locale) REFERENCES locales)`,
		quote(langName(t.Name)), quote(primaryKey(t.ID, "l")), quote(baseName(t.Name)))
}

// primaryKey is the name of the primary key and of its index. An index shares
// the names with the tables, so it must not start like a table of a type.
func primaryKey(typeID uuid.UUID, table string) string {
	return "pk_" + hex.EncodeToString(typeID[:]) + "_" + table
}

func (d *ddl) addColumn(table string, c column) {
	if c.references != "" {
		d.add("ALTER TABLE %s ADD COLUMN %s %s CONSTRAINT %s REFERENCES %s",
			table, quote(c.name), c.sqlType, quote(objectName(c.id, "fk")), c.references)
		return
	}
	d.add("ALTER TABLE %s ADD COLUMN %s %s", table, quote(c.name), c.sqlType)
}

func (d *ddl) addRequired(table string, c column) {
	d.add("ALTER TABLE %s ADD CONSTRAINT %s CHECK (state = 'draft' OR %s IS NOT NULL)",
		table, quote(objectName(c.id, "required")), quote(c.name))
}

func (d *ddl) addEmpty(table string, c column) {
	d.add("ALTER TABLE %s ADD CONSTRAINT %s CHECK (%s <> %s)",
		table, quote(objectName(c.id, "empty")), quote(c.name), c.empty)
}

func (d *ddl) addUnique(table string, c column) {
	keys := "state, "
	if c.translated {
		keys += "locale, "
	}
	d.add("CREATE UNIQUE INDEX %s ON %s (%s%s)", quote(objectName(c.id, "unique")), table, keys, quote(c.name))
}

// columnChange is the SQL from the columns of the current type to the columns of
// the next type. current is nil for a new type. locale is the default language.
func columnChange(current *ContentType, next ContentType, locale string) ddl {
	var d ddl
	base, lang := quote(baseName(next.Name)), quote(langName(next.Name))
	table := func(c column) string {
		if c.translated {
			return lang
		}
		return base
	}

	var before []column
	oldLang, newLang := false, next.Translated()
	if current == nil {
		d.createBase(next)
	} else {
		before, oldLang = columns(*current), current.Translated()
		if current.Name != next.Name {
			d.add("ALTER TABLE %s RENAME TO %s", quote(baseName(current.Name)), base)
			if oldLang {
				d.add("ALTER TABLE %s RENAME TO %s", quote(langName(current.Name)), lang)
			}
		}
	}
	after := columns(next)
	byID := map[uuid.UUID]column{}
	for _, c := range after {
		byID[c.id] = c
	}
	old := map[uuid.UUID]column{}
	for _, c := range before {
		old[c.id] = c
	}

	// 1. Remove the constraints and indexes that change. An index name is unique
	// in the schema, so a moved column needs the name to be free.
	for _, o := range before {
		n, kept := byID[o.id]
		moved := kept && o.translated != n.translated
		gone := !kept || moved
		retyped := kept && o.sqlType != n.sqlType
		t := table(o)
		if o.required && (gone || retyped || !n.required) {
			d.add("ALTER TABLE %s DROP CONSTRAINT %s", t, quote(objectName(o.id, "required")))
		}
		if o.empty != "" && (gone || retyped) {
			d.add("ALTER TABLE %s DROP CONSTRAINT %s", t, quote(objectName(o.id, "empty")))
		}
		if o.unique && (gone || !n.unique) {
			d.add("DROP INDEX %s", quote(objectName(o.id, "unique")))
		}
		if o.references != "" && moved {
			d.add("DROP INDEX %s", quote(objectName(o.id, "idx")))
		}
	}
	// 2. Delete the columns, then free the names of the columns that are renamed
	// or moved. So two fields can swap names, and a new field can have the name
	// of a field that goes away.
	for _, o := range before {
		if _, kept := byID[o.id]; !kept {
			d.add("ALTER TABLE %s DROP COLUMN %s", table(o), quote(o.name))
		}
	}
	for _, o := range before {
		if n, kept := byID[o.id]; kept && (n.name != o.name || n.translated != o.translated) {
			d.add("ALTER TABLE %s RENAME COLUMN %s TO %s", table(o), quote(o.name), quote(tempName(o.id)))
		}
	}

	// 3. The language table. An entry without a row there is in no language, so
	// each entry that has no row gets one in the default language.
	if newLang && !oldLang {
		d.createLang(next)
	}
	if current != nil && newLang && (!oldLang || turnsTranslationOn(*current, next)) {
		d.with(pgx.NamedArgs{"locale": locale}, `INSERT INTO %[1]s (doc_id, state, locale)
	SELECT c.doc_id, c.state, @locale FROM %[2]s c
	WHERE NOT EXISTS (SELECT FROM %[1]s l WHERE l.doc_id = c.doc_id AND l.state = c.state)`, lang, base)
	}

	// 4. Add the new and the moved columns, and copy the values of the moved.
	// Each UPDATE writes all rows again, so one statement copies all columns of
	// a direction.
	var toLang, toBase []string
	var copied []column
	for _, n := range after {
		o, existed := old[n.id]
		if existed && o.translated == n.translated {
			continue
		}
		d.addColumn(table(n), n)
		if n.translated {
			d.addedLang++
		} else {
			d.addedBase++
		}
		if !existed {
			continue
		}
		copied = append(copied, o)
		if n.translated {
			toLang = append(toLang, quote(n.name)+" = "+convert("c."+quote(tempName(n.id)), o, n))
		} else {
			toBase = append(toBase, quote(n.name)+" = "+convert("l."+quote(tempName(n.id)), o, n))
		}
	}
	if len(toLang) > 0 {
		// Each language of the entry gets the shared value.
		d.add("UPDATE %s AS l SET %s FROM %s AS c WHERE c.doc_id = l.doc_id AND c.state = l.state",
			lang, strings.Join(toLang, ", "), base)
	}
	if len(toBase) > 0 {
		d.with(pgx.NamedArgs{"locale": locale},
			`UPDATE %s AS c SET %s FROM %s AS l
	WHERE l.doc_id = c.doc_id AND l.state = c.state AND l.locale = @locale`,
			base, strings.Join(toBase, ", "), lang)
	}
	for _, o := range copied {
		d.add("ALTER TABLE %s DROP COLUMN %s", table(o), quote(tempName(o.id)))
	}
	if current != nil {
		d.moveLinks(*current, next, lang, locale)
	}
	if oldLang && !newLang {
		d.add("DROP TABLE %s", lang)
	}

	// 5. Change types and finish the renames of the columns that stay.
	for _, n := range after {
		o, existed := old[n.id]
		if !existed || o.translated != n.translated {
			continue
		}
		name := o.name
		if o.name != n.name {
			name = tempName(n.id)
		}
		if o.sqlType != n.sqlType {
			d.add("ALTER TABLE %s ALTER COLUMN %s TYPE %s USING %s",
				table(n), quote(name), n.sqlType, convert(quote(name), o, n))
		}
		if o.name != n.name {
			d.add("ALTER TABLE %s RENAME COLUMN %s TO %s", table(n), quote(name), quote(n.name))
		}
	}

	// 6. Add the constraints and indexes.
	for _, n := range after {
		o, existed := old[n.id]
		fresh := !existed || o.translated != n.translated
		retyped := existed && o.sqlType != n.sqlType
		t := table(n)
		if n.required && (fresh || retyped || !o.required) {
			d.addRequired(t, n)
		}
		if n.empty != "" && (fresh || retyped) {
			d.addEmpty(t, n)
		}
		if n.unique && (fresh || !o.unique) {
			d.addUnique(t, n)
		}
		// For the search of entries that use an entry or an asset.
		if n.references != "" && fresh {
			d.add("CREATE INDEX %s ON %s (%s)", quote(objectName(n.id, "idx")), t, quote(n.name))
		}
	}
	return d
}

// turnsTranslationOn tells if a field of the current type becomes translated.
func turnsTranslationOn(current, next ContentType) bool {
	for _, f := range next.Fields {
		if before, ok := current.Field(f.ID); ok && f.Translated && !before.Translated {
			return true
		}
	}
	return false
}

// ofField is the condition on links for the rows of the value of the field
// @field of an entry. For a blocks field, these are the rows of its blocks.
const ofField = "(field_id = @field AND blocks_field_id IS NULL OR blocks_field_id = @field)"

// moveLinks changes the links of the fields whose translation changes.
func (d *ddl) moveLinks(current, next ContentType, lang, locale string) {
	for _, f := range next.Fields {
		before, ok := current.Field(f.ID)
		if !ok || !f.Linked() && !f.HasReferences() || before.Translated == f.Translated {
			continue
		}
		if f.Translated {
			args := pgx.NamedArgs{"field": f.ID}
			d.with(args, `INSERT INTO links
	(source_id, state, field_id, locale, position, target_id, target_asset, block_id, blocks_field_id)
	SELECT k.source_id, k.state, k.field_id, l.locale, k.position, k.target_id, k.target_asset,
		k.block_id, k.blocks_field_id
	FROM links k JOIN %s l ON l.doc_id = k.source_id AND l.state = k.state
	WHERE %s AND k.locale IS NULL`, lang, ofField)
			d.with(args, "DELETE FROM links WHERE %s AND locale IS NULL", ofField)
		} else {
			args := pgx.NamedArgs{"field": f.ID, "locale": locale}
			d.with(args, "DELETE FROM links WHERE %s AND locale IS DISTINCT FROM @locale", ofField)
			d.with(args, "UPDATE links SET locale = NULL WHERE %s", ofField)
		}
	}
}
