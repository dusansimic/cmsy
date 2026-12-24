package schema

import (
	"context"
	"uuid"

	"connectrpc.com/connect/v2"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// Register adds the services of this package to the server. The access rules of
// the methods are in the proto files.
func Register(rpc *connect.Server, database *db.DB) {
	engine := NewEngine(database)
	cmsyv1connect.RegisterSchemaServiceHandler(rpc, schemaService{engine: engine})
	cmsyv1connect.RegisterLocaleServiceHandler(rpc, localeService{engine: engine})
}

type schemaService struct{ engine Engine }

func tenantOf(ctx context.Context) (db.Tenant, error) { return auth.CallFrom(ctx).TargetTenant() }

func (s schemaService) ListContentTypes(
	ctx context.Context, _ *cmsyv1.ListContentTypesRequest,
) (*cmsyv1.ListContentTypesResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	types, limits, err := s.engine.Types(ctx, tenant)
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListContentTypesResponse{
		MaxTypes: limits.ContentTypes, MaxFields: limits.Fields, MaxBlockTypes: limits.BlockTypes,
	}
	for _, t := range types {
		res.Types = append(res.Types, typeToProto(t))
	}
	return res, nil
}

func (s schemaService) PlanChange(
	ctx context.Context, req *cmsyv1.PlanChangeRequest,
) (*cmsyv1.PlanChangeResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	change, err := changeFromProto(req.GetChange())
	if err != nil {
		return nil, err
	}
	plan, err := s.engine.Plan(ctx, tenant, change)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.PlanChangeResponse{Plan: planToProto(plan)}, nil
}

func (s schemaService) ApplyChange(
	ctx context.Context, req *cmsyv1.ApplyChangeRequest,
) (*cmsyv1.ApplyChangeResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	change, err := changeFromProto(req.GetChange())
	if err != nil {
		return nil, err
	}
	user := auth.CallFrom(ctx).User
	admin := user != nil && user.Role == cmsyv1.Role_ROLE_ADMIN
	t, err := s.engine.Apply(ctx, tenant, change, req.GetPlanHash(), req.GetConfirmNames(), admin)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ApplyChangeResponse{Type: typeToProto(t)}, nil
}

func typeID(text string) (uuid.UUID, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil(), rpcerr.Invalid("the ID is wrong")
	}
	return id, nil
}

func (s schemaService) PlanTypeDeletion(
	ctx context.Context, req *cmsyv1.PlanTypeDeletionRequest,
) (*cmsyv1.PlanTypeDeletionResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := typeID(req.GetTypeId())
	if err != nil {
		return nil, err
	}
	entries, uses, err := s.engine.PlanTypeDeletion(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.PlanTypeDeletionResponse{EntryCount: entries}
	for _, u := range uses {
		res.UsedBy = append(res.UsedBy, &cmsyv1.FieldUse{
			TypeName: u.TypeName, TypeLabel: u.TypeLabel, FieldName: u.FieldName, FieldLabel: u.FieldLabel,
		})
	}
	return res, nil
}

func (s schemaService) DeleteContentType(
	ctx context.Context, req *cmsyv1.DeleteContentTypeRequest,
) (*cmsyv1.DeleteContentTypeResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := typeID(req.GetTypeId())
	if err != nil {
		return nil, err
	}
	if err := s.engine.DeleteType(ctx, tenant, id, req.GetConfirmName()); err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteContentTypeResponse{}, nil
}

type localeService struct{ engine Engine }

func (s localeService) ListLocales(
	ctx context.Context, _ *cmsyv1.ListLocalesRequest,
) (*cmsyv1.ListLocalesResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	locales, err := s.engine.Locales(ctx, tenant)
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListLocalesResponse{}
	for _, l := range locales {
		res.Locales = append(res.Locales, localeToProto(l))
	}
	return res, nil
}

func (s localeService) AddLocale(
	ctx context.Context, req *cmsyv1.AddLocaleRequest,
) (*cmsyv1.AddLocaleResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.engine.AddLocale(ctx, tenant, req.GetCode(), req.GetName())
	if err != nil {
		return nil, err
	}
	return &cmsyv1.AddLocaleResponse{Locale: localeToProto(l)}, nil
}

func (s localeService) UpdateLocale(
	ctx context.Context, req *cmsyv1.UpdateLocaleRequest,
) (*cmsyv1.UpdateLocaleResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	l, err := s.engine.UpdateLocale(ctx, tenant, req.GetCode(), req.Name, req.Hidden)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.UpdateLocaleResponse{Locale: localeToProto(l)}, nil
}

func (s localeService) SetDefaultLocale(
	ctx context.Context, req *cmsyv1.SetDefaultLocaleRequest,
) (*cmsyv1.SetDefaultLocaleResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.engine.SetDefaultLocale(ctx, tenant, req.GetCode()); err != nil {
		return nil, err
	}
	return &cmsyv1.SetDefaultLocaleResponse{}, nil
}

func (s localeService) PlanLocaleDeletion(
	ctx context.Context, req *cmsyv1.PlanLocaleDeletionRequest,
) (*cmsyv1.PlanLocaleDeletionResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := s.engine.PlanLocaleDeletion(ctx, tenant, req.GetCode())
	if err != nil {
		return nil, err
	}
	return &cmsyv1.PlanLocaleDeletionResponse{EntryCount: entries}, nil
}

func (s localeService) DeleteLocale(
	ctx context.Context, req *cmsyv1.DeleteLocaleRequest,
) (*cmsyv1.DeleteLocaleResponse, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.engine.DeleteLocale(ctx, tenant, req.GetCode(), req.GetConfirmCode()); err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteLocaleResponse{}, nil
}
