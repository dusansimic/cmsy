// /schema: the types and the languages of a tenant. It is the input of the
// createSchema function of the client package. The OpenAPI document describes
// its form.

package api

import (
	"context"
	"slices"
	"strconv"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

type schemaBody struct {
	Languages    []languageJSON `json:"languages"`
	ContentTypes []typeJSON     `json:"content_types"`
	BlockTypes   []typeJSON     `json:"block_types"`
}

type languageJSON struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type typeJSON struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Public and TitleField are not in block types.
	Public     *bool       `json:"public,omitempty"`
	TitleField *string     `json:"title_field,omitempty"`
	Fields     []fieldJSON `json:"fields"`
}

type fieldJSON struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Help  string `json:"help"`
	Kind  string `json:"kind"`
	// Required is the rule of the editor. An answer can have null also then,
	// for example for a relation whose target is not published. So a client
	// reads Nullable.
	Required   bool         `json:"required"`
	Nullable   bool         `json:"nullable"`
	Translated bool         `json:"translated"`
	Many       bool         `json:"many"`
	Options    []optionJSON `json:"options"`
	Limits     limitsJSON   `json:"limits"`
	// Target is the type of a relation. It is null if the request cannot see it.
	Target     *string  `json:"target"`
	BlockTypes []string `json:"block_types"`
}

type optionJSON struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type limitsJSON struct {
	MaxLength  int32    `json:"max_length,omitzero"`
	Pattern    string   `json:"pattern,omitempty"`
	Format     string   `json:"format,omitempty"`
	Unique     bool     `json:"unique,omitzero"`
	Min        string   `json:"min,omitempty"`
	Max        string   `json:"max,omitempty"`
	AssetKinds []string `json:"asset_kinds,omitempty"`
}

func integerText(n int64) string { return strconv.FormatInt(n, 10) }

// model is the types that a request can see, for /schema and /openapi.json.
type model struct {
	languages []content.Language
	content   []schema.ContentType
	blocks    []schema.ContentType
}

// model gives the types of the access. Without a token these are the public
// types and the block types that they use.
func (c *call) model(ctx context.Context) (model, error) {
	if _, err := parseParams(c.request.URL.RawQuery, nil, 0); err != nil {
		return model{}, err
	}
	var out model
	used := map[uuid.UUID]bool{}
	for _, t := range c.types.types {
		if !c.types.shows(t) {
			continue
		}
		out.content = append(out.content, t)
		for _, b := range c.types.blockTypes(t.Fields) {
			used[b.ID] = true
		}
	}
	if c.anonymous() && len(out.content) == 0 {
		return out, tokenRequired()
	}
	for _, t := range c.types.types {
		if _, ok := c.types.block(t.ID); ok && (!c.anonymous() || used[t.ID]) {
			out.blocks = append(out.blocks, t)
		}
	}
	var err error
	out.languages, err = c.site.Languages(ctx)
	return out, err
}

func (c *call) fieldJSON(f schema.Field) fieldJSON {
	out := fieldJSON{
		Name: f.Name, Label: f.Label, Help: f.Help, Kind: string(f.Kind), Required: f.Required,
		Translated: f.Translated, Many: f.Settings.Multiple, Options: []optionJSON{}, BlockTypes: []string{},
		// Lists are empty, and not null, without a value.
		Nullable: !f.Settings.Multiple && f.Kind != schema.Blocks,
	}
	s := f.Settings
	for _, o := range s.Options {
		out.Options = append(out.Options, optionJSON{Value: o.Value, Label: o.Label})
	}
	out.Limits = limitsJSON{
		MaxLength: s.MaxLength, Pattern: s.Pattern, Format: s.Format, Unique: f.IsUnique(),
		Min: s.MinDecimal, Max: s.MaxDecimal,
	}
	if s.MinInt != nil {
		out.Limits.Min = integerText(*s.MinInt)
	}
	if s.MaxInt != nil {
		out.Limits.Max = integerText(*s.MaxInt)
	}
	for _, k := range s.Kinds {
		out.Limits.AssetKinds = append(out.Limits.AssetKinds, string(k))
	}
	if f.Kind == schema.Relation {
		if t, ok := c.types.content(s.Target); ok {
			out.Target = &t.Name
		}
	}
	for _, id := range s.BlockTypes {
		if t, ok := c.types.block(id); ok {
			out.BlockTypes = append(out.BlockTypes, t.Name)
		}
	}
	return out
}

func (c *call) typeJSON(t schema.ContentType) typeJSON {
	out := typeJSON{Name: t.Name, Label: t.Label, Kind: string(t.Kind), Fields: []fieldJSON{}}
	for _, f := range visible(t) {
		out.Fields = append(out.Fields, c.fieldJSON(f))
	}
	if t.Kind == schema.Block {
		return out
	}
	out.Public = &t.Public
	title := ""
	if i := slices.IndexFunc(t.Fields, func(f schema.Field) bool { return f.ID == t.TitleField && !f.Hidden }); i >= 0 {
		title = t.Fields[i].Name
	}
	out.TitleField = &title
	return out
}

func (h *Handler) schema(ctx context.Context, c *call) (reply, error) {
	if err := c.noParameters(); err != nil {
		return reply{}, err
	}
	m, err := c.model(ctx)
	if err != nil {
		return reply{}, err
	}
	if err := c.room.resize(ctx, m.size(600)); err != nil {
		return reply{}, err
	}
	out := schemaBody{Languages: []languageJSON{}, ContentTypes: []typeJSON{}, BlockTypes: []typeJSON{}}
	for _, l := range m.languages {
		out.Languages = append(out.Languages, languageJSON{Code: l.Code, Name: l.Name, Default: l.Default})
	}
	for _, t := range m.content {
		out.ContentTypes = append(out.ContentTypes, c.typeJSON(t))
	}
	for _, t := range m.blocks {
		out.BlockTypes = append(out.BlockTypes, c.typeJSON(t))
	}
	return c.answer(ctx, out, maxEntryAnswer)
}

// size is about how many bytes a document of the types needs, with perField
// bytes for each field.
func (m model) size(perField int64) int64 {
	n := 0
	for _, t := range slices.Concat(m.content, m.blocks) {
		n += len(t.Fields)
	}
	return holdStep + int64(n)*perField
}
