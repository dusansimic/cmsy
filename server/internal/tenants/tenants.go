// Package tenants has the RPC services of the deployment admin for tenants, and
// the audit log.
package tenants

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// Register adds the services of this package to the server.
func Register(rpc *connect.Server, database *db.DB) {
	cmsyv1connect.RegisterTenantServiceHandler(rpc, tenantService{db: database})
	cmsyv1connect.RegisterAuditServiceHandler(rpc, auditService{db: database})
}

type tenantService struct{ db *db.DB }

type userCounts struct{ active, pending int64 }

func (s tenantService) counts(ctx context.Context) (map[uuid.UUID]userCounts, error) {
	counts := map[uuid.UUID]userCounts{}
	err := s.db.InDeployment(ctx, func(tx pgx.Tx) error {
		rows, err := platformdb.New(tx).ListTenantUserCounts(ctx)
		for _, row := range rows {
			counts[*row.TenantID] = userCounts{active: row.Active, pending: row.Pending}
		}
		return err
	})
	return counts, err
}

func tenantMessage(t db.Tenant, c userCounts) *cmsyv1.Tenant {
	return &cmsyv1.Tenant{
		Id:           t.ID.String(),
		Slug:         t.Slug,
		Name:         t.Name,
		Online:       t.Online,
		UserCount:    c.active,
		PendingCount: c.pending,
		CreatedAt:    timestamppb.New(t.CreatedAt),
		Limits: &cmsyv1.TenantLimits{
			MaxContentTypes: t.Limits.ContentTypes, MaxFields: t.Limits.Fields, MaxBlockTypes: t.Limits.BlockTypes,
		},
	}
}

func (s tenantService) ListTenants(ctx context.Context, _ *cmsyv1.ListTenantsRequest) (*cmsyv1.ListTenantsResponse, error) {
	all, err := s.db.ListTenants(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := s.counts(ctx)
	if err != nil {
		return nil, err
	}
	tables, err := s.db.CountTenantTables(ctx)
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.ListTenantsResponse{TableCount: tables}
	for _, t := range all {
		res.Tenants = append(res.Tenants, tenantMessage(t, counts[t.ID]))
	}
	return res, nil
}

func (s tenantService) CreateTenant(ctx context.Context, req *cmsyv1.CreateTenantRequest) (*cmsyv1.CreateTenantResponse, error) {
	tenant, err := s.db.CreateTenant(ctx, db.NewTenant{
		Slug: req.GetSlug(), Name: req.GetName(), DefaultLocale: req.GetDefaultLocale(),
		DefaultLocaleName: req.GetDefaultLocaleName(),
	})
	if err != nil {
		return nil, invalidTenant(err)
	}
	return &cmsyv1.CreateTenantResponse{Tenant: tenantMessage(tenant, userCounts{})}, nil
}

func (s tenantService) UpdateTenant(ctx context.Context, req *cmsyv1.UpdateTenantRequest) (*cmsyv1.UpdateTenantResponse, error) {
	id, err := uuid.Parse(req.GetTenantId())
	if err != nil {
		return nil, rpcerr.Invalid("the ID is wrong")
	}
	tenant, err := s.db.UpdateTenant(ctx, id, req.GetSlug(), req.GetName())
	if err != nil {
		return nil, invalidTenant(err)
	}
	counts, err := s.counts(ctx)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.UpdateTenantResponse{Tenant: tenantMessage(tenant, counts[tenant.ID])}, nil
}

func (s tenantService) SetTenantLimits(ctx context.Context, req *cmsyv1.SetTenantLimitsRequest) (*cmsyv1.SetTenantLimitsResponse, error) {
	id, err := uuid.Parse(req.GetTenantId())
	if err != nil {
		return nil, rpcerr.Invalid("the ID is wrong")
	}
	tenant, err := s.db.SetTenantLimits(ctx, id, db.Limits{
		ContentTypes: req.GetLimits().GetMaxContentTypes(),
		Fields:       req.GetLimits().GetMaxFields(),
		BlockTypes:   req.GetLimits().GetMaxBlockTypes(),
	})
	if err != nil {
		return nil, err
	}
	counts, err := s.counts(ctx)
	if err != nil {
		return nil, err
	}
	return &cmsyv1.SetTenantLimitsResponse{Tenant: tenantMessage(tenant, counts[tenant.ID])}, nil
}

func (s tenantService) DeleteTenant(ctx context.Context, req *cmsyv1.DeleteTenantRequest) (*cmsyv1.DeleteTenantResponse, error) {
	id, err := uuid.Parse(req.GetTenantId())
	if err != nil {
		return nil, rpcerr.Invalid("the ID is wrong")
	}
	tenant, err := s.db.TenantByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if tenant.Slug != req.GetConfirmSlug() {
		return nil, rpcerr.New(connect.CodeInvalidArgument, cmsyv1.ErrorReason_ERROR_REASON_SLUG_MISMATCH,
			"the slug does not match the tenant")
	}
	if err := s.db.DeleteTenant(ctx, id); err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteTenantResponse{}, nil
}

func (s tenantService) ListWaitingUsers(ctx context.Context, _ *cmsyv1.ListWaitingUsersRequest) (*cmsyv1.ListWaitingUsersResponse, error) {
	res := &cmsyv1.ListWaitingUsersResponse{}
	err := s.db.InDeployment(ctx, func(tx pgx.Tx) error {
		rows, err := platformdb.New(tx).ListPendingUsers(ctx)
		for _, row := range rows {
			user := &cmsyv1.User{
				Id:          row.ID.String(),
				Email:       row.Email,
				Name:        row.Name,
				Role:        auth.RoleOf(row.Role),
				Status:      auth.StatusOf(row.Status),
				HasPassword: row.PasswordHash != nil,
				CreatedAt:   timestamppb.New(row.CreatedAt),

				EmailUnverified: row.EmailUnverified,
			}
			if row.LastLoginAt != nil {
				user.LastLoginAt = timestamppb.New(*row.LastLoginAt)
			}
			res.Users = append(res.Users, &cmsyv1.WaitingUser{
				TenantSlug: row.TenantSlug, TenantName: row.TenantName, User: user,
			})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// invalidTenant gives the message of a wrong name, slug or locale to the client.
func invalidTenant(err error) error {
	if errors.Is(err, db.ErrInvalidTenant) {
		return rpcerr.Invalid(err.Error())
	}
	return err
}
