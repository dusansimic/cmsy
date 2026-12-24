package schema

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

const (
	maxLabel       = 100
	maxHelp        = 500
	maxPreviewURL  = 500
	maxTextLength  = 500
	maxLongLength  = 100_000
	maxPattern     = 200
	maxOptions     = 200
	maxOptionValue = 100
	// maxFieldsPerRequest and maxBlockTypeIDs are also in the proto file.
	maxFieldsPerRequest = 1000
	maxBlockTypeIDs     = 500
)

var (
	// The migrations have the same check. A name becomes a column name, or with
	// the prefix c_ or l_ a table name, which Postgres does not cut.
	namePattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	previewPattern = regexp.MustCompile(`^(https?://[^\x00\s]+)?$`)
	decimalPattern = regexp.MustCompile(`^-?[0-9]{1,30}(\.[0-9]{1,30})?$`)
)

// reservedFields are the columns of cmsy, the keys of an entry in the content
// API, the key "constructor" of each JavaScript object, and the system columns
// of each Postgres table.
var reservedFields = []string{
	"doc_id", "state", "locale", "id", "type", "status", "revision", "fields",
	"created_at", "updated_at", "published_at", "first_published_at", "constructor",
	"ctid", "xmin", "xmax", "cmin", "cmax", "tableoid",
}

// reservedTypes are keys of each JavaScript object, because the types of a
// tenant are keys of objects in the Astro package, and "new", which is the
// address of the create page of the web app. Type names cannot collide with the
// fixed tables, because their tables have a prefix.
var reservedTypes = []string{"constructor", "new"}

func invalid(format string, args ...any) error {
	return rpcerr.Invalid(fmt.Sprintf(format, args...))
}

func failed(reason cmsyv1.ErrorReason, subject, message string) error {
	return rpcerr.About(connect.CodeFailedPrecondition, reason, subject, message)
}

func nameTaken(name string) error {
	return rpcerr.About(connect.CodeAlreadyExists, cmsyv1.ErrorReason_ERROR_REASON_NAME_TAKEN, name,
		"the name is in use already")
}

func limitReached(subject, message string) error {
	return failed(cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED, subject, message)
}

func notPossible(subject, message string) error {
	return failed(cmsyv1.ErrorReason_ERROR_REASON_CHANGE_NOT_POSSIBLE, subject, message)
}

func schemaChanged(subject string) error {
	return rpcerr.About(connect.CodeAborted, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED, subject,
		"the content type changed, load it again")
}

// checkName checks the name of a type or a field.
func checkName(name string, reserved []string) error {
	if !namePattern.MatchString(name) {
		return invalid("a name starts with a letter and has at most 40 lower-case letters, digits and underscores")
	}
	if slices.Contains(reserved, name) {
		return rpcerr.About(connect.CodeInvalidArgument, cmsyv1.ErrorReason_ERROR_REASON_NAME_RESERVED, name,
			"cmsy uses this name itself")
	}
	return nil
}

// validText tells if a text has a permitted length and no NUL byte.
func validText(text string, least, most int) bool {
	length := utf8.RuneCountInString(text)
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) && length >= least && length <= most
}

// validate checks a change against the stored types of the tenant. It gives the
// current type, which is nil for a new type, and the type after the change, with
// IDs for all things and with field IDs in place of names.
func validate(change Change, types []ContentType, limits db.Limits) (current *ContentType, next ContentType, err error) {
	req := change.Type
	if len(req.Fields) > maxFieldsPerRequest || len(change.DeleteFields) > maxFieldsPerRequest {
		return nil, next, invalid("too many fields")
	}
	switch req.Kind {
	case Collection, Single, Block:
	default:
		return nil, next, invalid("the kind of the content type is wrong")
	}

	if req.ID != uuid.Nil() {
		i := slices.IndexFunc(types, func(t ContentType) bool { return t.ID == req.ID })
		if i < 0 {
			return nil, next, rpcerr.NotFound("content type")
		}
		current = &types[i]
		if req.Revision != current.Revision {
			return nil, next, schemaChanged(current.Name)
		}
		if req.Kind != current.Kind {
			return nil, next, notPossible(current.Name, "the kind of a content type cannot change")
		}
	} else {
		if req.Revision != 0 {
			return nil, next, invalid("a new content type has the revision 0")
		}
		if len(change.DeleteFields) > 0 {
			return nil, next, invalid("a new content type has no field to delete")
		}
		if err := typeFits(req, types, limits); err != nil {
			return nil, next, err
		}
	}

	if err := checkName(req.Name, reservedTypes); err != nil {
		return nil, next, err
	}
	if slices.ContainsFunc(types, func(t ContentType) bool { return t.Name == req.Name && t.ID != req.ID }) {
		return nil, next, nameTaken(req.Name)
	}
	if !validText(req.Label, 1, maxLabel) {
		return nil, next, invalid("the label of the content type is wrong")
	}
	if !validText(req.PreviewURL, 0, maxPreviewURL) || !previewPattern.MatchString(req.PreviewURL) {
		return nil, next, invalid("the preview address is not an http or https address")
	}
	if req.Kind == Block && (req.PreviewURL != "" || req.Public) {
		return nil, next, invalid("a block type has no preview address and cannot be public")
	}

	next = req
	next.TitleField, next.TitleName = uuid.Nil(), ""
	next.Revision = 1
	if current == nil {
		next.ID = uuid.NewV7()
	} else {
		next.Revision = current.Revision + 1
	}
	next.Fields, err = validateFields(change, current, next, types)
	if err != nil {
		return nil, next, err
	}

	added := current == nil ||
		slices.ContainsFunc(req.Fields, func(f Field) bool { return f.ID == uuid.Nil() })
	// A tenant over a lowered limit can still change and delete fields.
	if added && len(next.Fields) > int(limits.Fields) {
		return nil, next, limitReached(req.Name, "the content type has the maximum number of fields")
	}
	if err := resolveNames(req, &next); err != nil {
		return nil, next, err
	}
	if err := checkBlockFields(next, types); err != nil {
		return nil, next, err
	}
	return current, next, nil
}

func validateFields(change Change, current *ContentType, next ContentType, types []ContentType) ([]Field, error) {
	old := map[uuid.UUID]Field{}
	if current != nil {
		for _, f := range current.Fields {
			old[f.ID] = f
		}
	}
	deleted := map[uuid.UUID]bool{}
	for _, id := range change.DeleteFields {
		f, ok := old[id]
		if !ok || deleted[id] {
			return nil, invalid("a field to delete is not a field of this content type")
		}
		if !f.Hidden {
			return nil, failed(cmsyv1.ErrorReason_ERROR_REASON_NOT_HIDDEN, f.Name, "hide the field before you delete it")
		}
		deleted[id] = true
	}

	fields := make([]Field, 0, len(change.Type.Fields))
	names, kept := map[string]bool{}, map[uuid.UUID]bool{}
	for _, f := range change.Type.Fields {
		if err := checkName(f.Name, reservedFields); err != nil {
			return nil, err
		}
		if names[f.Name] {
			return nil, nameTaken(f.Name)
		}
		names[f.Name] = true
		if !validText(f.Label, 1, maxLabel) || !validText(f.Help, 0, maxHelp) {
			return nil, invalid("the label or the help text of the field %q is wrong", f.Name)
		}
		settings, err := checkSettings(f)
		if err != nil {
			return nil, err
		}
		f.Settings = settings
		if next.Kind == Block && (f.Translated || f.IsUnique()) {
			return nil, invalid("the field %q: a field of a block type cannot be translated, unique or a slug", f.Name)
		}

		if f.ID == uuid.Nil() {
			if err := checkNewField(f, next, types); err != nil {
				return nil, err
			}
			f.ID = uuid.NewV7()
		} else {
			before, ok := old[f.ID]
			if !ok || deleted[f.ID] || kept[f.ID] {
				return nil, invalid("the ID of the field %q is wrong", f.Name)
			}
			kept[f.ID] = true
			if err := checkKindChange(before, f, next.Kind == Block); err != nil {
				return nil, err
			}
		}
		fields = append(fields, f)
	}
	for id, f := range old {
		if !kept[id] && !deleted[id] {
			return nil, invalid("the field %q is missing", f.Name)
		}
	}
	return fields, nil
}

// checkSettings returns only the settings that the kind of the field has.
func checkSettings(f Field) (Settings, error) {
	in, out := f.Settings, Settings{}
	switch f.Kind {
	case Text:
		out.MaxLength, out.Pattern, out.Format, out.Unique = in.MaxLength, in.Pattern, in.Format, in.Unique
		if in.MaxLength < 0 || in.MaxLength > maxTextLength {
			return out, invalid("the field %q: the maximum length is wrong", f.Name)
		}
		if !checkPattern(in.Pattern) {
			return out, rpcerr.About(connect.CodeInvalidArgument, cmsyv1.ErrorReason_ERROR_REASON_INVALID_PATTERN,
				f.Name, "the pattern of the field is not a regular expression")
		}
		if in.Format != "" && in.Format != "email" && in.Format != "url" {
			return out, invalid("the field %q: the format is wrong", f.Name)
		}
	case LongText:
		out.MaxLength = in.MaxLength
		if in.MaxLength < 0 || in.MaxLength > maxLongLength {
			return out, invalid("the field %q: the maximum length is wrong", f.Name)
		}
	case Slug:
		out.SourceName = in.SourceName
	case RichText, Boolean, Date, DateTime:
	case Integer:
		out.MinInt, out.MaxInt = in.MinInt, in.MaxInt
		if in.MinInt != nil && in.MaxInt != nil && *in.MinInt > *in.MaxInt {
			return out, invalid("the field %q: the minimum is above the maximum", f.Name)
		}
	case Decimal:
		out.MinDecimal, out.MaxDecimal = in.MinDecimal, in.MaxDecimal
		lowest, lowestOK := decimal(in.MinDecimal)
		highest, highestOK := decimal(in.MaxDecimal)
		if !lowestOK || !highestOK {
			return out, invalid("the field %q: a limit is not a decimal number", f.Name)
		}
		if lowest != nil && highest != nil && lowest.Cmp(highest) > 0 {
			return out, invalid("the field %q: the minimum is above the maximum", f.Name)
		}
	case Select:
		out.Options, out.Multiple = in.Options, in.Multiple
		return out, checkOptions(f.Name, in.Options)
	case Media:
		out.Multiple = in.Multiple
		for _, kind := range in.Kinds {
			if !slices.Contains(assetKinds, kind) {
				return out, invalid("the field %q has a wrong kind of file", f.Name)
			}
		}
		// In a fixed order, so that the order alone is not a change.
		for _, kind := range assetKinds {
			if slices.Contains(in.Kinds, kind) {
				out.Kinds = append(out.Kinds, kind)
			}
		}
	case Blocks:
		out.BlockTypes = in.BlockTypes
		seen := map[uuid.UUID]bool{}
		for _, id := range in.BlockTypes {
			if seen[id] {
				return out, invalid("the field %q has a block type two times", f.Name)
			}
			seen[id] = true
		}
		if len(in.BlockTypes) == 0 || len(in.BlockTypes) > maxBlockTypeIDs {
			return out, invalid("the field %q needs from 1 to %d block types", f.Name, maxBlockTypeIDs)
		}
	case Relation:
		out.Target, out.Multiple = in.Target, in.Multiple
		if in.Target == uuid.Nil() {
			return out, invalid("the field %q has no target", f.Name)
		}
	default:
		return out, invalid("the field %q has a wrong kind", f.Name)
	}
	return out, nil
}

var assetKinds = []AssetKind{AssetImage, AssetVideo, AssetAudio, AssetFile}

// checkPattern tells if a text pattern is a regular expression for a full
// value.
func checkPattern(pattern string) bool {
	if !validText(pattern, 0, maxPattern) {
		return false
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return false
	}
	_, err := regexp.Compile("^(?:" + pattern + ")$")
	return err == nil
}

// ParseDecimal reads an exact decimal number with at most 30 digits before and
// after the point.
func ParseDecimal(text string) (*big.Rat, bool) {
	if !decimalPattern.MatchString(text) {
		return nil, false
	}
	return new(big.Rat).SetString(text)
}

// decimal reads a limit of a field. An empty text gives nil.
func decimal(text string) (*big.Rat, bool) {
	if text == "" {
		return nil, true
	}
	return ParseDecimal(text)
}

func checkOptions(field string, options []Option) error {
	if len(options) == 0 || len(options) > maxOptions {
		return invalid("the field %q needs from 1 to %d options", field, maxOptions)
	}
	values := map[string]bool{}
	for _, o := range options {
		if !validText(o.Value, 1, maxOptionValue) || strings.ContainsFunc(o.Value, unicode.IsControl) ||
			!validText(o.Label, 1, maxLabel) {
			return invalid("the field %q has a wrong option", field)
		}
		if values[o.Value] {
			return invalid("the field %q has an option two times", field)
		}
		values[o.Value] = true
	}
	return nil
}

func checkNewField(f Field, next ContentType, types []ContentType) error {
	if f.Kind != Relation {
		return nil
	}
	// A new type is not in the list, so it cannot link to itself.
	i := slices.IndexFunc(types, func(t ContentType) bool { return t.ID == f.Settings.Target })
	if i < 0 {
		return invalid("the field %q: the target type does not exist", f.Name)
	}
	if types[i].Kind == Block {
		return invalid("the field %q cannot link to a block type", f.Name)
	}
	hidden := types[i].Hidden
	if types[i].ID == next.ID {
		hidden = next.Hidden
	}
	if hidden {
		return invalid("the field %q cannot link to a hidden content type", f.Name)
	}
	return nil
}

// checkKindChange permits only the changes that keep all values. inBlock tells
// that the field is of a block type. Its values are JSON, which the change does
// not touch.
func checkKindChange(before, after Field, inBlock bool) error {
	switch {
	case before.Kind == after.Kind:
	case before.Kind == Integer && after.Kind == Decimal:
	case before.Kind == Text && after.Kind == LongText:
	default:
		return notPossible(before.Name, "the kind of the field cannot change like this, make a new field")
	}
	if inBlock && before.Kind == Select && before.Settings.Multiple != after.Settings.Multiple {
		return notPossible(before.Name, "a field of a block type cannot change between one value and many")
	}
	if before.Kind == Select && before.Settings.Multiple && !after.Settings.Multiple {
		return notPossible(before.Name, "a field with many values cannot change back to one value")
	}
	if before.Kind == Relation &&
		(before.Settings.Multiple != after.Settings.Multiple || before.Settings.Target != after.Settings.Target) {
		return notPossible(before.Name, "the target of a relation cannot change, make a new field")
	}
	if before.Kind == Media && before.Settings.Multiple != after.Settings.Multiple {
		return notPossible(before.Name, "a field cannot change between one file and many, make a new field")
	}
	return nil
}

// resolveNames changes the names of fields in the request into field IDs.
func resolveNames(req ContentType, next *ContentType) error {
	byName := map[string]Field{}
	for _, f := range next.Fields {
		byName[f.Name] = f
	}
	if req.TitleName != "" {
		f, ok := byName[req.TitleName]
		if !ok || f.Kind != Text || f.Hidden {
			return invalid("the title field must be a visible field of the kind text")
		}
		next.TitleField = f.ID
	}
	for i, f := range next.Fields {
		name := f.Settings.SourceName
		if name == "" {
			continue
		}
		source, ok := byName[name]
		if !ok || source.Kind != Text {
			return invalid("the field %q: the source field must be a field of the kind text", f.Name)
		}
		next.Fields[i].Settings.SourceField, next.Fields[i].Settings.SourceName = source.ID, ""
	}
	return nil
}

// typeFits checks the limit of types for a new type. Block types have their own
// limit.
func typeFits(req ContentType, types []ContentType, limits db.Limits) error {
	count := 0
	for _, t := range types {
		if (t.Kind == Block) == (req.Kind == Block) {
			count++
		}
	}
	switch {
	case req.Kind == Block && count >= int(limits.BlockTypes):
		return limitReached(req.Name, "the tenant has the maximum number of block types")
	case req.Kind != Block && count >= int(limits.ContentTypes):
		return limitReached(req.Name, "the tenant has the maximum number of content types")
	}
	return nil
}

// checkBlockFields checks the blocks fields of the next type: they accept block
// types, and no chain of blocks is longer than MaxBlockDepth. Hidden fields and
// types count, because they can be shown again. The other types are valid, so
// each new problem goes through a field of the next type.
func checkBlockFields(next ContentType, types []ContentType) error {
	blockTypes := map[uuid.UUID]ContentType{}
	for _, t := range types {
		if t.Kind == Block {
			blockTypes[t.ID] = t
		}
	}
	if next.Kind == Block {
		blockTypes[next.ID] = next
	}
	// A loop makes a chain too long: a type that the walk is in counts as too
	// deep. The maps also keep the walks short for many types.
	const tooDeep = MaxBlockDepth + 1
	// walk gives the longest chain from a type to the types that next lists.
	walk := func(next func(id uuid.UUID) []uuid.UUID) func(uuid.UUID) int {
		found := map[uuid.UUID]int{}
		var from func(id uuid.UUID) int
		from = func(id uuid.UUID) int {
			if levels, ok := found[id]; ok {
				return levels
			}
			found[id] = tooDeep
			levels := 0
			for _, other := range next(id) {
				levels = max(levels, min(tooDeep, 1+from(other)))
			}
			found[id] = levels
			return levels
		}
		return from
	}
	// accepted are the block types that a block of the type can have inside.
	accepted := func(id uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, f := range blockTypes[id].Fields {
			if f.Kind == Blocks {
				out = append(out, f.Settings.BlockTypes...)
			}
		}
		return out
	}
	// around are the block types that accept a block of the type.
	around := func(id uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, t := range blockTypes {
			if slices.ContainsFunc(t.Fields, func(f Field) bool { return f.Kind == Blocks && f.AcceptsBlock(id) }) {
				out = append(out, t.ID)
			}
		}
		return out
	}
	// below is the number of levels of blocks inside a block, above the number
	// of blocks around it.
	below, above := walk(accepted), walk(around)

	outer := 0
	if next.Kind == Block {
		outer = above(next.ID)
	}
	for _, f := range next.Fields {
		if f.Kind != Blocks {
			continue
		}
		for _, id := range f.Settings.BlockTypes {
			if _, ok := blockTypes[id]; !ok {
				return invalid("the field %q: a block type does not exist", f.Name)
			}
			// A block type as the field's type adds its own level.
			if next.Kind == Block && outer+1+below(id) > MaxBlockDepth {
				return notPossible(f.Name, "blocks can have only one level of blocks inside them")
			}
		}
	}
	return nil
}
