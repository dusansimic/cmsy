//go:build integration

package server

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

func protoField(name string, settings func(*cmsyv1.Field)) *cmsyv1.Field {
	f := &cmsyv1.Field{Name: name, Label: "The " + name}
	settings(f)
	return f
}

// everyField has one field of each kind, with each setting.
func everyField(target string) []*cmsyv1.Field {
	low, high := int64(-5), int64(9007199254740993)
	fields := []*cmsyv1.Field{
		protoField("title", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{
				MaxLength: 80, Pattern: "[A-Z].*", Format: cmsyv1.TextFormat_TEXT_FORMAT_URL, Unique: true,
			}}
			f.Required, f.Translated, f.Help = true, true, "A help text"
		}),
		protoField("body", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_LongText{LongText: &cmsyv1.LongTextSettings{MaxLength: 1000}}
		}),
		protoField("slug", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Slug{Slug: &cmsyv1.SlugSettings{SourceField: "title"}}
		}),
		protoField("rich", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_RichText{RichText: &cmsyv1.RichTextSettings{}}
		}),
		protoField("count", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Integer{Integer: &cmsyv1.IntegerSettings{Min: &low, Max: &high}}
		}),
		protoField("price", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Decimal{Decimal: &cmsyv1.DecimalSettings{Min: "0.05", Max: "100.00"}}
		}),
		protoField("flag", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Boolean{Boolean: &cmsyv1.BooleanSettings{}}
		}),
		protoField("day", func(f *cmsyv1.Field) { f.Settings = &cmsyv1.Field_Date{Date: &cmsyv1.DateSettings{}} }),
		protoField("moment", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_DateTime{DateTime: &cmsyv1.DateTimeSettings{}}
		}),
		protoField("tags", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Select{Select: &cmsyv1.SelectSettings{
				Options: []*cmsyv1.SelectOption{{Value: "a", Label: "A"}, {Value: "b", Label: "B"}}, Multiple: true,
			}}
			f.Hidden = true
		}),
		protoField("owner", func(f *cmsyv1.Field) {
			f.Settings = &cmsyv1.Field_Relation{Relation: &cmsyv1.RelationSettings{TargetTypeId: target, Multiple: true}}
		}),
	}
	return fields
}

// change plans and applies a change.
func change(t *testing.T, b *browser, c *cmsyv1.TypeChange) (*cmsyv1.ContentType, error) {
	t.Helper()
	ctx := context.Background()
	plan, err := b.schema.PlanChange(ctx, &cmsyv1.PlanChangeRequest{Change: c})
	if err != nil {
		return nil, err
	}
	var confirm []string
	for _, step := range plan.GetPlan().GetSteps() {
		if step.GetDeletesData() {
			confirm = append(confirm, step.GetFieldName())
		}
	}
	res, err := b.schema.ApplyChange(ctx, &cmsyv1.ApplyChangeRequest{
		Change: c, PlanHash: plan.GetPlan().GetHash(), ConfirmNames: confirm,
	})
	return res.GetType(), err
}

func TestContentTypesOverRPC(t *testing.T) {
	ctx := context.Background()
	a := newApp(t)
	root := a.admin(t)
	a.tenant(t, root, "a")
	a.tenant(t, root, "b")
	writer := a.member(t, root, "a", cmsyv1.Role_ROLE_WRITER)
	editor := a.member(t, root, "a", cmsyv1.Role_ROLE_EDITOR)
	admin := a.member(t, root, "a", cmsyv1.Role_ROLE_ADMIN)
	other := a.member(t, root, "b", cmsyv1.Role_ROLE_ADMIN)

	person, err := change(t, editor.browser, &cmsyv1.TypeChange{Type: &cmsyv1.ContentType{
		Name: "person", Label: "Person", Kind: cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_SINGLE,
	}})
	must(t, err)
	want := &cmsyv1.ContentType{
		Name: "article", Label: "Article", Kind: cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION,
		TitleField: "title", PreviewUrl: "https://example.com/{locale}/{slug}",
		Fields: everyField(person.GetId()),
	}
	created, err := change(t, editor.browser, &cmsyv1.TypeChange{Type: want})
	must(t, err)
	list, err := writer.schema.ListContentTypes(ctx, &cmsyv1.ListContentTypesRequest{})
	must(t, err)
	if list.GetMaxTypes() != 30 || list.GetMaxFields() != 100 || len(list.GetTypes()) != 2 ||
		!proto.Equal(list.GetTypes()[0], created) {
		t.Errorf("list = %v", list)
	}
	// What comes back is what the client sent, with IDs and a revision.
	got := proto.CloneOf(created)
	got.Id, got.Revision = "", 0
	for _, f := range got.Fields {
		f.Id = ""
	}
	if !proto.Equal(got, want) {
		t.Errorf("type =\n%v\nwant\n%v", got, want)
	}
	// The same type again has no step.
	plan, err := editor.schema.PlanChange(ctx, &cmsyv1.PlanChangeRequest{Change: &cmsyv1.TypeChange{Type: created}})
	must(t, err)
	if len(plan.GetPlan().GetSteps()) != 0 {
		t.Errorf("steps of no change = %v", plan.GetPlan().GetSteps())
	}

	// An editor cannot delete data or make a type public, an admin can.
	hide := proto.CloneOf(created)
	hide.Fields[1].Hidden = true
	hidden, err := change(t, editor.browser, &cmsyv1.TypeChange{Type: hide})
	must(t, err)
	remove := &cmsyv1.TypeChange{Type: proto.CloneOf(hidden), DeleteFieldIds: []string{hidden.GetFields()[1].GetId()}}
	remove.Type.Fields = slices.Delete(remove.Type.Fields, 1, 2)
	public := &cmsyv1.TypeChange{Type: proto.CloneOf(hidden)}
	public.Type.Public = true
	for what, c := range map[string]*cmsyv1.TypeChange{"delete": remove, "public": public} {
		_, err := change(t, editor.browser, c)
		wantReason(t, what, err, cmsyv1.ErrorReason_ERROR_REASON_ADMIN_REQUIRED)
		wantCode(t, what, err, connect.CodePermissionDenied)
	}
	after, err := change(t, admin.browser, remove)
	must(t, err)
	if len(after.GetFields()) != len(want.GetFields())-1 || after.GetRevision() != 3 {
		t.Errorf("after the deletion = %v", after)
	}
	// The old revision is refused.
	_, err = change(t, admin.browser, public)
	wantReason(t, "old revision", err, cmsyv1.ErrorReason_ERROR_REASON_SCHEMA_CHANGED)

	// The other tenant sees and changes nothing of this one.
	foreign, err := other.schema.ListContentTypes(ctx, &cmsyv1.ListContentTypesRequest{})
	must(t, err)
	if len(foreign.GetTypes()) != 0 {
		t.Errorf("types of b = %v", foreign)
	}
	_, err = change(t, other.browser, &cmsyv1.TypeChange{Type: after})
	wantCode(t, "change of a type of a", err, connect.CodeNotFound)
	_, err = other.schema.DeleteContentType(ctx, &cmsyv1.DeleteContentTypeRequest{
		TypeId: after.GetId(), ConfirmName: "article",
	})
	wantCode(t, "deletion of a type of a", err, connect.CodeNotFound)

	// Languages.
	_, err = editor.locales.AddLocale(ctx, &cmsyv1.AddLocaleRequest{Code: "sr", Name: "Srpski"})
	must(t, err)
	_, err = editor.locales.SetDefaultLocale(ctx, &cmsyv1.SetDefaultLocaleRequest{Code: "sr"})
	must(t, err)
	_, err = editor.locales.UpdateLocale(ctx, &cmsyv1.UpdateLocaleRequest{Code: "en", Hidden: new(true)})
	must(t, err)
	locales, err := writer.locales.ListLocales(ctx, &cmsyv1.ListLocalesRequest{})
	must(t, err)
	if len(locales.GetLocales()) != 2 || locales.GetLocales()[0].GetCode() != "sr" ||
		!locales.GetLocales()[1].GetHidden() {
		t.Errorf("locales = %v", locales)
	}
	entries, err := admin.locales.PlanLocaleDeletion(ctx, &cmsyv1.PlanLocaleDeletionRequest{Code: "en"})
	must(t, err)
	if entries.GetEntryCount() != 0 {
		t.Errorf("entries = %v", entries)
	}
	_, err = admin.locales.DeleteLocale(ctx, &cmsyv1.DeleteLocaleRequest{Code: "en", ConfirmCode: "en"})
	must(t, err)

	// Delete a type: it is in use while another type links to it.
	gone := proto.CloneOf(person)
	gone.Hidden = true
	_, err = change(t, editor.browser, &cmsyv1.TypeChange{Type: gone})
	must(t, err)
	deletion, err := admin.schema.PlanTypeDeletion(ctx, &cmsyv1.PlanTypeDeletionRequest{TypeId: person.GetId()})
	must(t, err)
	if len(deletion.GetUsedBy()) != 1 || deletion.GetUsedBy()[0].GetFieldName() != "owner" {
		t.Errorf("used by = %v", deletion)
	}
	_, err = admin.schema.DeleteContentType(ctx, &cmsyv1.DeleteContentTypeRequest{
		TypeId: person.GetId(), ConfirmName: "person",
	})
	wantReason(t, "type in use", err, cmsyv1.ErrorReason_ERROR_REASON_TYPE_IN_USE)
	if subject := detail(err).GetSubject(); subject != "person" {
		t.Errorf("subject = %q", subject)
	}

	// The audit log of the tenant names the editor and the admin.
	events, err := admin.audit.ListAuditEvents(ctx, &cmsyv1.ListAuditEventsRequest{PageSize: 200})
	must(t, err)
	var actions []string
	for _, e := range events.GetEvents() {
		if name := e.GetAction(); name == "content_type.changed" || name == "locale.deleted" {
			actions = append(actions, name)
			if e.GetActorKind() != cmsyv1.ActorKind_ACTOR_KIND_USER || e.GetActorUserId() == "" {
				t.Errorf("actor of %v", e)
			}
		}
	}
	if len(actions) != 4 {
		t.Errorf("actions = %v", actions)
	}
}

func TestTenantLimits(t *testing.T) {
	ctx := context.Background()
	a := newApp(t)
	root := a.admin(t)
	tenant := a.tenant(t, root, "a")
	editor := a.member(t, root, "a", cmsyv1.Role_ROLE_EDITOR)
	if l := tenant.GetLimits(); l.GetMaxContentTypes() != 30 || l.GetMaxFields() != 100 || l.GetMaxBlockTypes() != 50 {
		t.Errorf("limits of a new tenant = %v", tenant.GetLimits())
	}
	list := func() *cmsyv1.ListTenantsResponse {
		res, err := root.tenants.ListTenants(ctx, &cmsyv1.ListTenantsRequest{})
		must(t, err)
		return res
	}
	// The fixed tables and the table of goose.
	before := list().GetTableCount()
	if before != 12 {
		t.Errorf("tables = %d", before)
	}
	create := func(name string) error {
		_, err := change(t, editor.browser, &cmsyv1.TypeChange{Type: &cmsyv1.ContentType{
			Name: name, Label: name, Kind: cmsyv1.ContentTypeKind_CONTENT_TYPE_KIND_COLLECTION,
			Fields: []*cmsyv1.Field{protoField("title", func(f *cmsyv1.Field) {
				f.Settings = &cmsyv1.Field_Text{Text: &cmsyv1.TextSettings{}}
				f.Translated = true
			})},
		}})
		return err
	}
	must(t, create("one"))

	set, err := root.tenants.SetTenantLimits(ctx, &cmsyv1.SetTenantLimitsRequest{
		TenantId: tenant.GetId(), Limits: &cmsyv1.TenantLimits{MaxContentTypes: 1, MaxFields: 300, MaxBlockTypes: 500},
	})
	must(t, err)
	if set.GetTenant().GetLimits().GetMaxContentTypes() != 1 || set.GetTenant().GetUserCount() != 1 {
		t.Errorf("tenant = %v", set.GetTenant())
	}
	wantReason(t, "over the limit", create("two"), cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED)
	res := list()
	if res.GetTableCount() != before+2 || res.GetTenants()[0].GetLimits().GetMaxFields() != 300 {
		t.Errorf("list = %v", res)
	}
	renamed, err := root.tenants.UpdateTenant(ctx, &cmsyv1.UpdateTenantRequest{
		TenantId: tenant.GetId(), Slug: "a", Name: "Renamed",
	})
	must(t, err)
	if renamed.GetTenant().GetLimits().GetMaxContentTypes() != 1 {
		t.Errorf("limits after a rename = %v", renamed.GetTenant().GetLimits())
	}
	// The schema version counts the change of the type, not the other changes.
	if version := a.strings(t, "SELECT schema_version::text FROM platform.tenants"); version[0] != "2" {
		t.Errorf("schema version = %v", version)
	}
	for _, bad := range []*cmsyv1.TenantLimits{
		{MaxContentTypes: 0, MaxFields: 1, MaxBlockTypes: 1},
		{MaxContentTypes: 1, MaxFields: 301, MaxBlockTypes: 1},
		{MaxContentTypes: 1, MaxFields: 1, MaxBlockTypes: 0},
		{MaxContentTypes: 1, MaxFields: 1, MaxBlockTypes: 501},
	} {
		_, err := root.tenants.SetTenantLimits(ctx, &cmsyv1.SetTenantLimitsRequest{TenantId: tenant.GetId(), Limits: bad})
		wantCode(t, "bad limits", err, connect.CodeInvalidArgument)
	}
}
