package schema

import (
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

var typeKinds = map[cmsyv1.ContentTypeKind]TypeKind{
	cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION: Collection,
	cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE:     Single,
	cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_BLOCK:      Block,
}

var textFormats = map[cmsyv1.TextFormat]string{
	cmsyv1.TextFormat_TEXT_FORMAT_UNSPECIFIED: "",
	cmsyv1.TextFormat_TEXT_FORMAT_EMAIL:       "email",
	cmsyv1.TextFormat_TEXT_FORMAT_URL:         "url",
}

// optionalID reads an ID that can be empty.
func optionalID(text string) (uuid.UUID, error) {
	if text == "" {
		return uuid.Nil(), nil
	}
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil(), rpcerr.Invalid("an ID is wrong")
	}
	return id, nil
}

// changeFromProto reads a requested change. validate checks the values.
func changeFromProto(in *cmsyv1.TypeChange) (Change, error) {
	t := in.GetType()
	id, err := optionalID(t.GetId())
	if err != nil {
		return Change{}, err
	}
	change := Change{Type: ContentType{
		ID: id, Kind: typeKinds[t.GetKind()], Name: t.GetName(), Label: t.GetLabel(),
		TitleName: t.GetTitleField(), PreviewURL: t.GetPreviewUrl(),
		Public: t.GetPublic(), Hidden: t.GetHidden(), Revision: t.GetRevision(),
	}}
	for _, f := range t.GetFields() {
		field, err := fieldFromProto(f)
		if err != nil {
			return Change{}, err
		}
		change.Type.Fields = append(change.Type.Fields, field)
	}
	for _, text := range in.GetDeleteFieldIds() {
		id, err := uuid.Parse(text)
		if err != nil {
			return Change{}, rpcerr.Invalid("an ID is wrong")
		}
		change.DeleteFields = append(change.DeleteFields, id)
	}
	return change, nil
}

func fieldFromProto(in *cmsyv1.Field) (Field, error) {
	id, err := optionalID(in.GetId())
	if err != nil {
		return Field{}, err
	}
	f := Field{
		ID: id, Name: in.GetName(), Label: in.GetLabel(), Help: in.GetHelp(),
		Required: in.GetRequired(), Translated: in.GetTranslated(), Hidden: in.GetHidden(),
	}
	s := &f.Settings
	switch v := in.GetSettings().(type) {
	case *cmsyv1.Field_Text:
		f.Kind = Text
		format, ok := textFormats[v.Text.GetFormat()]
		if !ok {
			return f, rpcerr.Invalid("the format is wrong")
		}
		s.MaxLength, s.Pattern, s.Format, s.Unique = v.Text.GetMaxLength(), v.Text.GetPattern(), format, v.Text.GetUnique()
	case *cmsyv1.Field_LongText:
		f.Kind = LongText
		s.MaxLength = v.LongText.GetMaxLength()
	case *cmsyv1.Field_Slug:
		f.Kind = Slug
		s.SourceName = v.Slug.GetSourceField()
	case *cmsyv1.Field_RichText:
		f.Kind = RichText
	case *cmsyv1.Field_Integer:
		f.Kind = Integer
		if v.Integer != nil {
			s.MinInt, s.MaxInt = v.Integer.Min, v.Integer.Max
		}
	case *cmsyv1.Field_Decimal:
		f.Kind = Decimal
		s.MinDecimal, s.MaxDecimal = v.Decimal.GetMin(), v.Decimal.GetMax()
	case *cmsyv1.Field_Boolean:
		f.Kind = Boolean
	case *cmsyv1.Field_Date:
		f.Kind = Date
	case *cmsyv1.Field_DateTime:
		f.Kind = DateTime
	case *cmsyv1.Field_Select:
		f.Kind = Select
		s.Multiple = v.Select.GetMultiple()
		for _, o := range v.Select.GetOptions() {
			s.Options = append(s.Options, Option{Value: o.GetValue(), Label: o.GetLabel()})
		}
	case *cmsyv1.Field_Media:
		f.Kind = Media
		s.Multiple = v.Media.GetMultiple()
		for _, kind := range v.Media.GetKinds() {
			// An unknown value gives an empty kind, which the check refuses.
			s.Kinds = append(s.Kinds, AssetKinds[kind])
		}
	case *cmsyv1.Field_Blocks:
		f.Kind = Blocks
		for _, text := range v.Blocks.GetBlockTypeIds() {
			id, err := uuid.Parse(text)
			if err != nil {
				return f, rpcerr.Invalid("an ID is wrong")
			}
			s.BlockTypes = append(s.BlockTypes, id)
		}
	case *cmsyv1.Field_Relation:
		f.Kind = Relation
		s.Multiple = v.Relation.GetMultiple()
		s.Target, err = optionalID(v.Relation.GetTargetTypeId())
		if err != nil {
			return f, err
		}
	default:
		return f, rpcerr.Invalid("a field has no kind")
	}
	return f, nil
}

func typeToProto(t ContentType) *cmsyv1.ContentType {
	named := t.Named()
	out := &cmsyv1.ContentType{
		Id: t.ID.String(), Name: t.Name, Label: t.Label, TitleField: named.TitleName,
		PreviewUrl: t.PreviewURL, Public: t.Public, Hidden: t.Hidden, Revision: t.Revision,
	}
	for kind, name := range typeKinds {
		if name == t.Kind {
			out.Kind = kind
		}
	}
	for i, f := range named.Fields {
		out.Fields = append(out.Fields, fieldToProto(t.Fields[i].ID, f))
	}
	return out
}

func fieldToProto(id uuid.UUID, f Field) *cmsyv1.Field {
	out := &cmsyv1.Field{
		Id: id.String(), Name: f.Name, Label: f.Label, Help: f.Help,
		Required: f.Required, Translated: f.Translated, Hidden: f.Hidden,
	}
	s := f.Settings
	switch f.Kind {
	case Text:
		text := &cmsyv1.TextSettings{MaxLength: s.MaxLength, Pattern: s.Pattern, Unique: s.Unique}
		for format, name := range textFormats {
			if name == s.Format {
				text.Format = format
			}
		}
		out.Settings = &cmsyv1.Field_Text{Text: text}
	case LongText:
		out.Settings = &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{MaxLength: s.MaxLength}}
	case Slug:
		out.Settings = &cmsyv1.Field_Slug{Slug: &cmsyv1.SlugSettings{SourceField: s.SourceName}}
	case RichText:
		out.Settings = &cmsyv1.Field_RichText{RichText: &cmsyv1.RichTextSettings{}}
	case Integer:
		out.Settings = &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{Min: s.MinInt, Max: s.MaxInt}}
	case Decimal:
		out.Settings = &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{Min: s.MinDecimal, Max: s.MaxDecimal}}
	case Boolean:
		out.Settings = &cmsyv1.Field_Boolean{Boolean: &cmsyv1.BooleanSettings{}}
	case Date:
		out.Settings = &cmsyv1.Field_Date{Date: &cmsyv1.DateSettings{}}
	case DateTime:
		out.Settings = &cmsyv1.Field_DateTime{DateTime: &cmsyv1.DateTimeSettings{}}
	case Select:
		options := make([]*cmsyv1.SelectOption, len(s.Options))
		for i, o := range s.Options {
			options[i] = &cmsyv1.SelectOption{Value: o.Value, Label: o.Label}
		}
		out.Settings = &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{Options: options, Multiple: s.Multiple}}
	case Media:
		media := &cmsyv1.MediaSettings{Multiple: s.Multiple}
		for _, kind := range s.Kinds {
			media.Kinds = append(media.Kinds, AssetKindToProto(kind))
		}
		out.Settings = &cmsyv1.Field_Media{Media: media}
	case Blocks:
		ids := make([]string, len(s.BlockTypes))
		for i, id := range s.BlockTypes {
			ids[i] = id.String()
		}
		out.Settings = &cmsyv1.Field_Blocks{Blocks: &cmsyv1.BlocksSettings{BlockTypeIds: ids}}
	case Relation:
		out.Settings = &cmsyv1.Field_Relation{Relation: &cmsyv1.RelationSettings{
			TargetTypeId: s.Target.String(), Multiple: s.Multiple,
		}}
	}
	return out
}

// AssetKinds maps the kinds of assets of the API.
var AssetKinds = map[cmsyv1.AssetKind]AssetKind{
	cmsyv1.AssetKind_ASSET_KIND_IMAGE: AssetImage,
	cmsyv1.AssetKind_ASSET_KIND_VIDEO: AssetVideo,
	cmsyv1.AssetKind_ASSET_KIND_AUDIO: AssetAudio,
	cmsyv1.AssetKind_ASSET_KIND_FILE:  AssetFile,
}

// AssetKindToProto gives the kind of the API.
func AssetKindToProto(kind AssetKind) cmsyv1.AssetKind {
	for out, k := range AssetKinds {
		if k == kind {
			return out
		}
	}
	return cmsyv1.AssetKind_ASSET_KIND_UNSPECIFIED
}

func planToProto(p Plan) *cmsyv1.ChangePlan {
	out := &cmsyv1.ChangePlan{Hash: p.Hash}
	for _, s := range p.Steps {
		out.Steps = append(out.Steps, &cmsyv1.ChangeStep{
			Kind: s.Kind, FieldName: s.Field, NewName: s.NewName, AffectedEntries: s.Affected,
			NeedsAdmin: s.NeedsAdmin(), DeletesData: s.DeletesData(),
		})
	}
	for _, problem := range p.Problems {
		item := &cmsyv1.ChangeProblem{Kind: problem.Kind, FieldName: problem.Field, EntryCount: problem.EntryCount}
		for _, e := range problem.Entries {
			item.Entries = append(item.Entries, &cmsyv1.ProblemEntry{
				Id: e.ID.String(), Title: e.Title, Locale: e.Locale,
			})
		}
		out.Problems = append(out.Problems, item)
	}
	return out
}

func localeToProto(l Locale) *cmsyv1.Locale {
	return &cmsyv1.Locale{Code: l.Code, Name: l.Name, IsDefault: l.IsDefault, Hidden: l.Hidden}
}
