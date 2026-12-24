// Package schema manages the content types and the languages of a tenant. It is
// the only package that changes the tables of a tenant.
//
// The values of the entries of a type are in the table c_{name}, one row for
// each document and state. A type with a translated field also has the table
// l_{name}, with one row for each language that the entry has in that state.
// Relation and media fields with more than one target are rows of the table
// links. A block type has no tables: its blocks are JSON in the columns of the
// blocks fields. links has a row for each reference in a rich text and in
// blocks.
package schema

import (
	"slices"
	"uuid"
)

// TypeKind tells if a type has many entries, exactly one, or if it is a part of
// entries.
type TypeKind string

// The kinds of content types.
const (
	Collection TypeKind = "collection"
	Single     TypeKind = "single"
	// Block is a block type. It has no entries: the values of blocks fields have
	// the blocks.
	Block TypeKind = "block"
)

// FieldKind is the kind of value of a field.
type FieldKind string

// The kinds of fields.
const (
	Text     FieldKind = "text"
	LongText FieldKind = "long_text"
	Slug     FieldKind = "slug"
	RichText FieldKind = "rich_text"
	Integer  FieldKind = "integer"
	Decimal  FieldKind = "decimal"
	Boolean  FieldKind = "boolean"
	Date     FieldKind = "date"
	DateTime FieldKind = "date_time"
	Select   FieldKind = "select"
	Relation FieldKind = "relation"
	Media    FieldKind = "media"
	Blocks   FieldKind = "blocks"
)

// MaxBlockDepth is how many levels of blocks can be inside a block of an entry.
// The web app has the same constant.
const MaxBlockDepth = 1

// AssetKind is the kind of a file of the media library.
type AssetKind string

// The kinds of assets. The table assets and the settings of media fields have
// them.
const (
	AssetImage AssetKind = "image"
	AssetVideo AssetKind = "video"
	AssetAudio AssetKind = "audio"
	AssetFile  AssetKind = "file"
)

// ContentType is a type as it is stored, and also the type that a client
// requests.
type ContentType struct {
	// ID is zero for a new type.
	ID    uuid.UUID `json:"id,omitzero"`
	Kind  TypeKind  `json:"kind"`
	Name  string    `json:"name"`
	Label string    `json:"label"`
	// TitleField is the ID of the field that names an entry in lists.
	TitleField uuid.UUID `json:"title_field,omitzero"`
	// TitleName names the title field in a request. It is empty in a stored type.
	TitleName  string `json:"title_name,omitempty"`
	PreviewURL string `json:"preview_url,omitempty"`
	Public     bool   `json:"public,omitempty"`
	Hidden     bool   `json:"hidden,omitempty"`
	// Revision goes up with each change. It is 0 for a new type.
	Revision int64   `json:"revision"`
	Fields   []Field `json:"fields"`
}

// Field is one field of a content type.
type Field struct {
	// ID is zero for a new field. It never changes.
	ID         uuid.UUID `json:"id,omitzero"`
	Name       string    `json:"name"`
	Label      string    `json:"label"`
	Help       string    `json:"help,omitempty"`
	Kind       FieldKind `json:"kind"`
	Required   bool      `json:"required,omitempty"`
	Translated bool      `json:"translated,omitempty"`
	Hidden     bool      `json:"hidden,omitempty"`
	Settings   Settings  `json:"settings"`
}

// Settings has the options of all field kinds. A field has only the options of
// its kind. The database stores it as JSON.
type Settings struct {
	// MaxLength is for text and long text. 0 is the maximum of the kind.
	MaxLength int32  `json:"max_length,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
	// Format is "", "email" or "url".
	Format string `json:"format,omitempty"`
	// Unique is for text. A slug is always unique.
	Unique bool `json:"unique,omitempty"`
	// SourceField is the ID of the field from which a slug is made.
	SourceField uuid.UUID `json:"source_field,omitzero"`
	// SourceName names the source field in a request. It is not stored.
	SourceName string `json:"source_name,omitempty"`
	MinInt     *int64 `json:"min_int,omitempty"`
	MaxInt     *int64 `json:"max_int,omitempty"`
	MinDecimal string `json:"min_decimal,omitempty"`
	MaxDecimal string `json:"max_decimal,omitempty"`
	// Options is for select.
	Options []Option `json:"options,omitempty"`
	// Multiple is for select, relation and media.
	Multiple bool `json:"multiple,omitempty"`
	// Target is the ID of the target type of a relation.
	Target uuid.UUID `json:"target,omitzero"`
	// Kinds are the kinds of assets that a media field accepts, in a fixed
	// order. Empty accepts all.
	Kinds []AssetKind `json:"kinds,omitempty"`
	// BlockTypes are the IDs of the block types that a blocks field accepts, in
	// the order of the request.
	BlockTypes []uuid.UUID `json:"block_types,omitempty"`
}

// Option is one choice of a select field.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Change is a request to make or change one content type.
type Change struct {
	Type ContentType `json:"type"`
	// DeleteFields are the IDs of hidden fields to delete permanently.
	DeleteFields []uuid.UUID `json:"delete_fields,omitempty"`
}

// Named gives the type in the form of a request: the title field and the source
// fields are names, not IDs.
func (t ContentType) Named() ContentType {
	name := func(id uuid.UUID) string {
		f, _ := t.Field(id)
		return f.Name
	}
	out := t
	out.TitleName, out.TitleField = name(t.TitleField), uuid.Nil()
	out.Fields = slices.Clone(t.Fields)
	for i, f := range out.Fields {
		out.Fields[i].Settings.SourceName, out.Fields[i].Settings.SourceField = name(f.Settings.SourceField), uuid.Nil()
	}
	return out
}

// Field returns the field with the ID.
func (t ContentType) Field(id uuid.UUID) (Field, bool) {
	i := slices.IndexFunc(t.Fields, func(f Field) bool { return f.ID == id })
	if i < 0 {
		return Field{}, false
	}
	return t.Fields[i], true
}

// Translated tells if the type has a language table.
func (t ContentType) Translated() bool {
	return slices.ContainsFunc(t.Fields, func(f Field) bool { return f.Translated })
}

// Table is the name of the table with the fields that are not translated.
func (t ContentType) Table() string { return baseName(t.Name) }

// LanguageTable is the name of the table with the translated fields. It exists
// only for a translated type.
func (t ContentType) LanguageTable() string { return langName(t.Name) }

// UniqueIndex is the name of the index of a unique field.
func (f Field) UniqueIndex() string { return objectName(f.ID, "unique") }

// IsRequired tells if an entry needs a value to be published. A hidden field is
// not required.
func (f Field) IsRequired() bool { return f.Required && !f.Hidden }

// IsUnique tells if two entries cannot have the same value.
func (f Field) IsUnique() bool { return f.Kind == Slug || f.Kind == Text && f.Settings.Unique }

// Linked tells if the values of the field are rows of the table links.
func (f Field) Linked() bool { return (f.Kind == Relation || f.Kind == Media) && f.Settings.Multiple }

// LinkColumn is the column of the table links that has the targets of the field.
func (f Field) LinkColumn() string {
	if f.Kind == Media {
		return "target_asset"
	}
	return "target_id"
}

// AcceptsBlock tells if a blocks field takes a block of the type.
func (f Field) AcceptsBlock(typeID uuid.UUID) bool {
	return slices.Contains(f.Settings.BlockTypes, typeID)
}

// HasReferences tells if the value of the field is JSON with references: their
// rows in the table links are next to the column.
func (f Field) HasReferences() bool { return f.Kind == RichText || f.Kind == Blocks }

// Accepts tells if a media field takes an asset of the kind.
func (f Field) Accepts(kind AssetKind) bool {
	return len(f.Settings.Kinds) == 0 || slices.Contains(f.Settings.Kinds, kind)
}
