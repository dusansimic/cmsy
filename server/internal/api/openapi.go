// /openapi.json: the OpenAPI 3.1 document of one tenant for one kind of access.
// It has the real types of the tenant.

package api

import (
	"context"
	"strconv"
	"strings"

	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/schema"
)

type object = map[string]any

func ref(name string) object { return object{"$ref": "#/components/schemas/" + name} }

func typed(kind string) object { return object{"type": kind} }

func nullable(kind string) object { return object{"type": []string{kind, "null"}} }

func list(items object) object { return object{"type": "array", "items": items} }

func anyOf(schemas ...object) object { return object{"anyOf": schemas} }

// closed is an object with only the properties.
func closed(properties object, required ...string) object {
	out := object{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

// The names of the schemas of the types. A dot is not in the name of a type, so
// they cannot collide with the other schemas.
func entrySchema(t schema.ContentType) string { return "entry." + t.Name }
func refSchema(t schema.ContentType) string   { return "ref." + t.Name }
func blockSchema(t schema.ContentType) string { return "block." + t.Name }

// valueSchema describes the value of a field in an answer.
func (c *call) valueSchema(f schema.Field) object {
	switch f.Kind {
	case schema.Boolean:
		return nullable("boolean")
	case schema.Select:
		values := make([]string, len(f.Settings.Options))
		for i, o := range f.Settings.Options {
			values[i] = o.Value
		}
		// A value in a block can have an option that was removed.
		text := "The options: " + strings.Join(values, ", ")
		if f.Settings.Multiple {
			out := list(typed("string"))
			out["description"] = text
			return out
		}
		out := nullable("string")
		out["description"] = text
		return out
	case schema.Integer:
		out := nullable("string")
		out["pattern"] = "^-?[0-9]+$"
		return out
	case schema.Decimal:
		out := nullable("string")
		out["pattern"] = `^-?[0-9]+(\.[0-9]+)?$`
		return out
	case schema.Date:
		out := nullable("string")
		out["format"] = "date"
		return out
	case schema.DateTime:
		out := nullable("string")
		out["format"] = "date-time"
		return out
	case schema.RichText:
		return anyOf(ref("RichTextDocument"), typed("string"), ref("RichTextBoth"), typed("null"))
	case schema.Media:
		if f.Settings.Multiple {
			return list(ref("Media"))
		}
		return anyOf(ref("Media"), typed("null"))
	case schema.Relation:
		t, ok := c.types.content(f.Settings.Target)
		// The request cannot see the targets.
		if !ok {
			if f.Settings.Multiple {
				return object{"type": "array", "maxItems": 0}
			}
			return typed("null")
		}
		// With include, the full entry is in the place of the reference.
		target := []object{ref(refSchema(t)), ref(entrySchema(t))}
		if f.Settings.Multiple {
			return list(anyOf(target...))
		}
		return anyOf(append(target, typed("null"))...)
	case schema.Blocks:
		var (
			choices []object
			mapping = object{}
		)
		for _, id := range f.Settings.BlockTypes {
			if t, ok := c.types.block(id); ok {
				choices = append(choices, ref(blockSchema(t)))
				mapping[t.Name] = "#/components/schemas/" + blockSchema(t)
			}
		}
		// A stored block can have a type that the field does not accept any more.
		for _, t := range c.types.blockTypes([]schema.Field{f}) {
			if _, ok := mapping[t.Name]; !ok {
				choices = append(choices, ref(blockSchema(t)))
				mapping[t.Name] = "#/components/schemas/" + blockSchema(t)
			}
		}
		if len(choices) == 0 {
			return object{"type": "array", "maxItems": 0}
		}
		return list(object{"oneOf": choices, "discriminator": object{"propertyName": "type", "mapping": mapping}})
	default:
		return nullable("string")
	}
}

func (c *call) fieldSchemas(t schema.ContentType) object {
	out := object{}
	for _, f := range visible(t) {
		value := c.valueSchema(f)
		if f.Label != "" {
			value["title"] = f.Label
		}
		out[f.Name] = value
	}
	return out
}

// commonSchemas are the schemas that do not depend on the types.
func commonSchemas() object {
	text := typed("string")
	uuidText := object{"type": "string", "format": "uuid"}
	field := closed(object{
		"name": text, "label": text, "help": text,
		"kind": object{"type": "string", "enum": []string{
			"text", "long_text", "slug", "rich_text", "integer", "decimal", "boolean", "date", "date_time",
			"select", "relation", "media", "blocks",
		}},
		"required": typed("boolean"), "nullable": typed("boolean"), "translated": typed("boolean"),
		"many":    typed("boolean"),
		"options": list(closed(object{"value": text, "label": text}, "value", "label")),
		"limits": closed(object{
			"max_length": typed("integer"), "pattern": text, "format": text, "unique": typed("boolean"),
			"min": text, "max": text, "asset_kinds": list(text),
		}),
		"target": nullable("string"), "block_types": list(text),
	}, "name", "label", "help", "kind", "required", "nullable", "translated", "many", "options", "limits",
		"target", "block_types")
	named := func(kinds []string, more object, required ...string) object {
		properties := object{
			"name": text, "label": text, "kind": object{"type": "string", "enum": kinds},
			"fields": list(ref("SchemaField")),
		}
		for name, value := range more {
			properties[name] = value
		}
		return closed(properties, append([]string{"name", "label", "kind", "fields"}, required...)...)
	}
	return object{
		"Problem": closed(object{
			"type": text, "code": text, "title": text, "status": typed("integer"), "detail": text,
			"parameter": text,
		}, "type", "code", "title", "status", "detail"),
		"Media": closed(object{
			"id": uuidText, "url": object{"type": "string", "format": "uri"},
			"kind":      object{"type": "string", "enum": []string{"image", "video", "audio", "file"}},
			"file_name": text, "mime_type": text, "size": typed("integer"),
			"width": nullable("integer"), "height": nullable("integer"),
			"resizable": typed("boolean"), "placeholder": text,
			"focus": closed(object{"x": typed("number"), "y": typed("number")}, "x", "y"),
			"alt":   text,
		}, "id", "url", "kind", "file_name", "mime_type", "size", "width", "height", "resizable", "placeholder",
			"focus", "alt"),
		// The nodes and marks of Tiptap StarterKit, and "image".
		"RichTextDocument": object{
			"type":       "object",
			"properties": object{"type": object{"const": "doc"}, "content": list(typed("object"))},
			"required":   []string{"type"},
		},
		"RichTextBoth": closed(object{"json": ref("RichTextDocument"), "html": text}, "json", "html"),
		"SchemaField":  field,
		"SchemaContentType": named([]string{"collection", "single"},
			object{"public": typed("boolean"), "title_field": text}, "public", "title_field"),
		"SchemaBlockType": named([]string{"block"}, nil),
		"Schema": closed(object{
			"languages": list(closed(object{"code": text, "name": text, "default": typed("boolean")},
				"code", "name", "default")),
			"content_types": list(ref("SchemaContentType")),
			"block_types":   list(ref("SchemaBlockType")),
		}, "languages", "content_types", "block_types"),
	}
}

func query(name, description string, value object) object {
	return object{"name": name, "in": "query", "description": description, "schema": value}
}

// commaList is a parameter that is a list with commas.
func commaList(name, description string, items object) object {
	out := query(name, description, list(items))
	out["style"], out["explode"] = "form", false
	return out
}

func enum(values ...string) object { return object{"type": "string", "enum": values} }

// entryQuery are the parameters of all requests of entries.
func (c *call) entryQuery(t schema.ContentType, codes []string, include bool) []object {
	fields := []string{}
	for _, f := range visible(t) {
		fields = append(fields, f.Name)
	}
	richText := enum(richJSON, richHTML, richBoth)
	richText["default"] = richJSON
	out := []object{
		query(paramLocale, "The language. The default language without it.", enum(codes...)),
		query(paramFallback, "Gives the version in the default language of an entry without the language.",
			enum("default")),
		query(paramRichText, "The form of rich texts.", richText),
		commaList(paramFields, "Only these fields.", enum(fields...)),
	}
	if include {
		out = append(out, commaList(paramInclude,
			"Paths of relation fields whose entries are in the answer in full, for example author.photo.",
			typed("string")))
		if !c.anonymous() {
			out = append(out, query(paramStatus, "draft needs a preview token.", enum(statusPublished, statusDraft)))
		}
	}
	return out
}

func limitQuery(most, standard int) object {
	return query(paramLimit, "The number of entries, at most "+strconv.Itoa(most)+".",
		object{"type": "integer", "minimum": 1, "maximum": most, "default": standard})
}

// filterQuery is one parameter filter[name][op].
func filterQuery(name, op string, value object) object {
	param := "filter[" + name + "][" + op + "]"
	switch op {
	case content.OpNull:
		return query(param, "true: without a value. false: with a value.", typed("boolean"))
	case content.OpIn:
		return commaList(param, `One of the values. "\," is a comma inside a value, "\\" a backslash.`, value)
	case content.OpNe:
		return query(param, "Another value, also no value.", value)
	case content.OpContains:
		return query(param, "A part of the text, or one of many values.", typed("string"))
	default:
		return query(param, "Compares the value: "+op+".", value)
	}
}

func filterValueSchema(f schema.Field) object {
	switch f.Kind {
	case schema.Boolean:
		return typed("boolean")
	case schema.Date:
		return object{"type": "string", "format": "date"}
	case schema.DateTime:
		return object{"type": "string", "format": "date-time"}
	case schema.Relation, schema.Media:
		return object{"type": "string", "format": "uuid"}
	default:
		return typed("string")
	}
}

// listQuery are the parameters of the lists of a type.
func (c *call) listQuery(t schema.ContentType, codes []string) []object {
	out := c.entryQuery(t, codes, true)
	var sorts []string
	addSort := func(name string) { sorts = append(sorts, name, "-"+name) }
	for _, name := range []string{"id", "published_at", "updated_at"} {
		addSort(name)
		value := filterValueSchema(schema.Field{Kind: schema.DateTime})
		if name == "id" {
			value = filterValueSchema(schema.Field{Kind: schema.Relation})
		}
		for _, op := range content.SystemFilterOps(name) {
			out = append(out, filterQuery(name, op, value))
		}
	}
	for _, f := range visible(t) {
		if content.Sortable(f) {
			addSort(f.Name)
		}
		for _, op := range content.FilterOps(f) {
			out = append(out, filterQuery(f.Name, op, filterValueSchema(f)))
		}
	}
	return append(out,
		commaList(paramSort, `At most 3 names, "-" for the descending order. The default is -published_at.`,
			enum(sorts...)),
		limitQuery(maxLimit, defaultLimit),
		query(paramCursor, "next_cursor of the page before, with the same other parameters.", typed("string")),
	)
}

// operation is one GET request. errors are its status codes besides 200, 304 and
// 503.
func (c *call) operation(
	id, summary string, parameters []object, result object, public bool, errors ...int,
) object {
	responses := object{
		"200": object{"description": "OK", "content": object{"application/json": object{"schema": result}}},
		"304": object{"description": "Not Modified"},
	}
	problems := object{"application/problem+json": object{"schema": ref("Problem")}}
	for _, status := range append(errors, 401, 503) {
		responses[strconv.Itoa(status)] = object{"description": "Error", "content": problems}
	}
	security := []object{{"token": []string{}}}
	if public {
		security = append(security, object{})
	}
	out := object{"operationId": id, "summary": summary, "responses": responses, "security": security}
	if len(parameters) > 0 {
		out["parameters"] = parameters
	}
	return object{"get": out}
}

func (c *call) openAPIDocument(m model) object {
	codes := make([]string, len(m.languages))
	for i, l := range m.languages {
		codes[i] = l.Code
	}
	schemas, paths := commonSchemas(), object{}
	for _, t := range m.blocks {
		schemas[blockSchema(t)] = closed(object{
			"id": object{"type": "string", "format": "uuid"}, "type": object{"const": t.Name},
			"data": closed(c.fieldSchemas(t)),
		}, "id", "type", "data")
	}
	public := false
	for _, t := range m.content {
		public = public || t.Public
		schemas[entrySchema(t)] = closed(object{
			"id":   object{"type": "string", "format": "uuid"},
			"type": object{"const": t.Name},
			// Only drafts have a status.
			"status":       enum("draft", "published", "changed"),
			"locale":       nullable("string"),
			"published_at": object{"type": []string{"string", "null"}, "format": "date-time"},
			"updated_at":   object{"type": "string", "format": "date-time"},
			"fields":       closed(c.fieldSchemas(t)),
		}, "id", "type", "locale", "published_at", "updated_at", "fields")
		schemas[refSchema(t)] = closed(object{
			"id": object{"type": "string", "format": "uuid"}, "type": object{"const": t.Name},
		}, "id", "type")

		base := "/content/" + t.Name
		label := t.Label
		if t.Kind == schema.Single {
			paths[base] = c.operation("get_"+t.Name, label, c.entryQuery(t, codes, true), ref(entrySchema(t)),
				t.Public, 400, 403, 404)
		} else {
			page := closed(object{"data": list(ref(entrySchema(t))), "next_cursor": nullable("string")},
				"data", "next_cursor")
			paths[base] = c.operation("list_"+t.Name, label+": list", c.listQuery(t, codes), page, t.Public, 400, 403)
			one := append(c.entryQuery(t, codes, true), object{
				"name": "id", "in": "path", "required": true, "schema": object{"type": "string", "format": "uuid"},
			})
			paths[base+"/{id}"] = c.operation("get_"+t.Name, label+": one entry", one, ref(entrySchema(t)),
				t.Public, 400, 403, 404)
		}
		changes := closed(object{
			"data": list(ref(entrySchema(t))), "deleted": list(object{"type": "string", "format": "uuid"}),
			"next": typed("string"), "more": typed("boolean"),
		}, "data", "deleted", "next", "more")
		paths["/sync/"+t.Name] = c.operation("sync_"+t.Name, label+": changes",
			append(c.entryQuery(t, codes, false), limitQuery(maxSyncLimit, defaultSyncLimit),
				query(paramSince, "next of the answer before, with the same other parameters.", typed("string"))),
			changes, t.Public, 400, 410)
	}
	paths["/schema"] = c.operation("schema", "The types and the languages", nil, ref("Schema"), public)
	paths["/openapi.json"] = c.operation("openapi", "This document", nil, typed("object"), public)

	return object{
		"openapi": "3.1.0",
		"info": object{
			"title": c.tenant.Name + " content API", "version": "1",
		},
		"servers": []object{{"url": c.baseURL + basePath + c.tenant.Slug}},
		"paths":   paths,
		"components": object{
			"schemas": schemas,
			"securitySchemes": object{"token": object{
				"type": "http", "scheme": "bearer",
				"description": "A published token reads published entries. A preview token also reads drafts.",
			}},
		},
	}
}

func (h *Handler) openAPI(ctx context.Context, c *call) (reply, error) {
	if err := c.noParameters(); err != nil {
		return reply{}, err
	}
	m, err := c.model(ctx)
	if err != nil {
		return reply{}, err
	}
	if err := c.room.resize(ctx, m.size(4<<10)); err != nil {
		return reply{}, err
	}
	return c.answer(ctx, c.openAPIDocument(m), maxEntryAnswer)
}
