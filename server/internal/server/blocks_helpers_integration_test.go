//go:build integration

// Helpers for the tests of blocks.
package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/schema/schematest"
)

func blocksField(name string, types []*cmsyv1.ContentType, options ...fieldOption) *cmsyv1.Field {
	var ids []string
	for _, t := range types {
		ids = append(ids, t.GetId())
	}
	return newField(name, &cmsyv1.Field{Settings: &cmsyv1.Field_Blocks{
		Blocks: &cmsyv1.BlocksSettings{BlockTypeIds: ids},
	}}, options)
}

func richField(name string) *cmsyv1.Field {
	return newField(name, &cmsyv1.Field{
		Settings: &cmsyv1.Field_RichText{RichText: &cmsyv1.RichTextSettings{}},
	}, nil)
}

func (c *cms) makeBlockType(name string, fields ...*cmsyv1.Field) *cmsyv1.ContentType {
	c.t.Helper()
	return c.makeTypeOf(cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_BLOCK, name, fields...)
}

// block is a new block with values by field name.
func (c *cms) block(typ string, data obj) obj {
	c.t.Helper()
	out := obj{}
	for name, value := range data {
		out[c.fieldID(typ, name)] = value
	}
	return obj{"id": uuid.NewV7().String(), "type": c.types[typ].GetId(), "data": out}
}

// cards returns the value of the field "cards" of a block.
func (c *cms) cards(block any, typ string) any {
	c.t.Helper()
	return block.(obj)["data"].(obj)[c.fieldID(typ, "cards")]
}

func picture(ids ...string) obj {
	content := []any{}
	for _, id := range ids {
		content = append(content, obj{"type": "image", "attrs": obj{"asset": id}})
	}
	return obj{"type": "doc", "content": content}
}

// value gives the value of a field of a version by its name. locale is empty
// for a field that is not translated.
func (c *cms) value(e *cmsyv1.Entry, v *cmsyv1.EntryVersion, locale, field string) any {
	c.t.Helper()
	return c.values(e, v)[locale][field]
}

// list gives the value of a blocks field as a list.
func list(value any) []any {
	out, _ := value.([]any)
	return out
}

// consistent compares the tables of the tenant "a" with the definitions, and
// the rows of links with the values.
func (c *cms) consistent(step string) {
	c.t.Helper()
	key := c.app.strings(c.t, "SELECT key FROM platform.tenants WHERE slug = 'a'")[0]
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, c.app.databaseURL)
	must(c.t, err)
	defer func() { must(c.t, conn.Close(ctx)) }()
	// One snapshot for all queries, also while entries are saved.
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	must(c.t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SET LOCAL search_path = t_"+key)
	must(c.t, err)
	if err := schematest.Check(ctx, tx); err != nil {
		c.t.Fatalf("%s: %v", step, err)
	}
}

// deleteType hides a type and deletes it.
func (c *cms) deleteType(name string) error {
	c.t.Helper()
	if !c.types[name].GetHidden() {
		c.alter(name, func(t *cmsyv1.ContentType) { t.Hidden = true })
	}
	id := c.types[name].GetId()
	_, err := c.admin.schema.DeleteContentType(context.Background(),
		&cmsyv1.DeleteContentTypeRequest{TypeId: id, ConfirmName: name})
	return err
}

// deleteField hides a field and deletes it.
func (c *cms) deleteField(typ, name string) {
	c.t.Helper()
	id := c.fieldID(typ, name)
	c.setFieldHidden(typ, name, true)
	next := c.clone(typ)
	next.Fields = slices.DeleteFunc(next.Fields, func(f *cmsyv1.Field) bool { return f.GetId() == id })
	out, err := change(c.t, c.admin.browser, &cmsyv1.TypeChange{Type: next, DeleteFieldIds: []string{id}})
	must(c.t, err)
	c.types[typ] = out
}

func (c *cms) setFieldHidden(typ, name string, hidden bool) {
	c.t.Helper()
	id := c.fieldID(typ, name)
	if c.field(typ, name).GetHidden() == hidden {
		return
	}
	c.alter(typ, func(t *cmsyv1.ContentType) {
		for _, f := range t.Fields {
			if f.GetId() == id {
				f.Hidden = hidden
			}
		}
	})
}

// blockProblems gives the field errors as "field locale KIND limit", and for a
// value inside a block also the block and the blocks field of the entry.
func (c *cms) blockProblems(errs []*cmsyv1.FieldError) []string {
	c.t.Helper()
	name := func(id string) string {
		for _, t := range c.types {
			for _, f := range t.GetFields() {
				if f.GetId() == id {
					return f.GetName()
				}
			}
		}
		return id
	}
	var out []string
	for _, e := range errs {
		kind := strings.TrimPrefix(e.GetKind().String(), "FIELD_ERROR_KIND_")
		text := strings.Join(strings.Fields(name(e.GetFieldId())+" "+e.GetLocale()+" "+kind+" "+e.GetLimit()), " ")
		if e.GetBlockId() != "" || e.GetBlocksFieldId() != "" {
			text += fmt.Sprintf(" in %s of %s", e.GetBlockId(), name(e.GetBlocksFieldId()))
		}
		out = append(out, text)
	}
	return out
}

func (c *cms) wantProblems(step string, err error, want ...string) {
	c.t.Helper()
	got := c.blockProblems(detail(err).GetFieldErrors())
	if reason(err) != cmsyv1.ErrorReason_ERROR_REASON_ENTRY_INVALID || !slices.Equal(got, want) {
		c.t.Errorf("%s: %v\n%q\nwant %q", step, err, got, want)
	}
}
