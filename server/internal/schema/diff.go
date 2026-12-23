package schema

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

// Step is one part of a change.
type Step struct {
	Kind cmsyv1.ChangeStepKind `json:"kind"`
	// Field is the current name of the field, or the name of a new field. It is
	// empty for a step of the type.
	Field string `json:"field,omitempty"`
	// NewName is only for the two rename steps.
	NewName string `json:"new_name,omitempty"`
	// FieldID is zero for a step of the type.
	FieldID uuid.UUID `json:"-"`
	// Affected is the number of entries whose data the step changes, hides or
	// deletes.
	Affected int64 `json:"-"`
}

// NeedsAdmin tells if only an admin can do the step.
func (s Step) NeedsAdmin() bool {
	return s.DeletesData() || s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PUBLIC
}

// DeletesData tells if the user must confirm the step with the field name.
func (s Step) DeletesData() bool {
	return s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD ||
		s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF
}

// String is the step in the audit log. It has no content values.
func (s Step) String() string {
	text := strings.ToLower(strings.TrimPrefix(s.Kind.String(), "CHANGE_STEP_KIND_"))
	if s.Field != "" {
		text += " " + s.Field
	}
	if s.NewName != "" {
		text += " to " + s.NewName
	}
	return text
}

// diff gives the steps from the current type to the next type. current is nil
// for a new type.
func diff(current *ContentType, next ContentType) []Step {
	var steps []Step
	add := func(kind cmsyv1.ChangeStepKind) { steps = append(steps, Step{Kind: kind}) }
	if current == nil {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CREATE_TYPE)
		if next.Public {
			add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PUBLIC)
		}
		return steps
	}

	if current.Name != next.Name {
		steps = append(steps, Step{Kind: cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_RENAME_TYPE, NewName: next.Name})
	}
	switch {
	case !current.Hidden && next.Hidden:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_TYPE)
	case current.Hidden && !next.Hidden:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_TYPE)
	}
	switch {
	case !current.Public && next.Public:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PUBLIC)
	case current.Public && !next.Public:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_PRIVATE)
	}
	if current.Label != next.Label || current.TitleField != next.TitleField || current.PreviewURL != next.PreviewURL {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_TYPE_SETTINGS)
	}

	for _, f := range current.Fields {
		if _, ok := next.Field(f.ID); !ok {
			steps = append(steps, Step{
				Kind: cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_DELETE_FIELD, Field: f.Name, FieldID: f.ID,
			})
		}
	}
	var keptOrder []uuid.UUID
	for _, f := range next.Fields {
		before, ok := current.Field(f.ID)
		if !ok {
			steps = append(steps, Step{
				Kind: cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_ADD_FIELD, Field: f.Name, FieldID: f.ID,
			})
			continue
		}
		keptOrder = append(keptOrder, f.ID)
		steps = append(steps, diffField(before, f)...)
	}
	var oldOrder []uuid.UUID
	for _, f := range current.Fields {
		if _, ok := next.Field(f.ID); ok {
			oldOrder = append(oldOrder, f.ID)
		}
	}
	if !slices.Equal(oldOrder, keptOrder) {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REORDER_FIELDS)
	}
	return steps
}

func diffField(before, after Field) []Step {
	var steps []Step
	add := func(kind cmsyv1.ChangeStepKind) {
		steps = append(steps, Step{Kind: kind, Field: before.Name, FieldID: before.ID})
	}
	if before.Name != after.Name {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_RENAME_FIELD)
		steps[len(steps)-1].NewName = after.Name
	}
	switch {
	case !before.Hidden && after.Hidden:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_HIDE_FIELD)
	case before.Hidden && !after.Hidden:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_SHOW_FIELD)
	}
	switch {
	case !before.Required && after.Required:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_REQUIRED)
	case before.Required && !after.Required:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_MAKE_OPTIONAL)
	}
	switch {
	case !before.Translated && after.Translated:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_ON)
	case before.Translated && !after.Translated:
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF)
	}
	kindChanged := before.Kind != after.Kind ||
		before.Kind == Select && before.Settings.Multiple != after.Settings.Multiple
	if kindChanged {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_KIND)
	}
	switch {
	case !before.IsUnique() && after.IsUnique():
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_ADD_UNIQUE)
	case before.IsUnique() && !after.IsUnique():
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_UNIQUE)
	}

	// A change of the kind can also remove options or change a limit.
	if len(removedOptions(before, after)) > 0 {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_REMOVE_OPTIONS)
	}
	if before.Label != after.Label || before.Help != after.Help || settingsChanged(before, after) {
		add(cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_CHANGE_FIELD_SETTINGS)
	}
	return steps
}

// settingsChanged compares the settings without the parts that have own steps.
func settingsChanged(before, after Field) bool {
	a, b := before.Settings, after.Settings
	// Only the limits that both kinds have. The others come and go with the kind.
	switch {
	case before.Kind == Integer && after.Kind == Decimal:
		return !sameLimit(a.MinInt, b.MinDecimal) || !sameLimit(a.MaxInt, b.MaxDecimal)
	case before.Kind == Text && after.Kind == LongText:
		return a.MaxLength != b.MaxLength
	}
	a.Unique, b.Unique = false, false
	a.Multiple = b.Multiple
	a.Options = slices.DeleteFunc(slices.Clone(a.Options), func(o Option) bool {
		return !slices.ContainsFunc(b.Options, func(n Option) bool { return n.Value == o.Value })
	})
	if len(a.Options) == 0 {
		a.Options = nil
	}
	if len(b.Options) == 0 {
		b.Options = nil
	}
	return !reflect.DeepEqual(a, b)
}

// sameLimit compares the limit of an integer field with the limit of a decimal
// field.
func sameLimit(before *int64, after string) bool {
	limit, ok := decimal(after)
	if before == nil || limit == nil {
		return before == nil && after == ""
	}
	return ok && limit.Cmp(new(big.Rat).SetInt64(*before)) == 0
}

// removedOptions gives the values that a select field does not offer any more.
func removedOptions(before, after Field) []string {
	var removed []string
	for _, o := range before.Settings.Options {
		if !slices.ContainsFunc(after.Settings.Options, func(n Option) bool { return n.Value == o.Value }) {
			removed = append(removed, o.Value)
		}
	}
	return removed
}

// planHash names a plan. It does not have the numbers of entries, so work on
// entries does not make a plan old. A change of the translation also depends on
// the default language, so that language is in the hash of such a plan.
func planHash(change Change, steps []Step, defaultLocale string) (string, error) {
	change.DeleteFields = slices.SortedFunc(slices.Values(change.DeleteFields), uuid.UUID.Compare)
	translation := slices.ContainsFunc(steps, func(s Step) bool {
		return s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_ON ||
			s.Kind == cmsyv1.ChangeStepKind_CHANGE_STEP_KIND_TURN_TRANSLATION_OFF
	})
	if !translation {
		defaultLocale = ""
	}
	body, err := json.Marshal(struct {
		Change Change `json:"change"`
		Steps  []Step `json:"steps"`
		Locale string `json:"locale,omitempty"`
	}{change, steps, defaultLocale})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}
