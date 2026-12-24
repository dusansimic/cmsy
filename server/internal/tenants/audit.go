package tenants

import (
	"context"
	"encoding/json"
	"fmt"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

const defaultPageSize = 50

var actorKinds = map[string]cmsyv1.ActorKind{
	db.ActorSystem:          cmsyv1.ActorKind_ACTOR_KIND_SYSTEM,
	db.ActorUser:            cmsyv1.ActorKind_ACTOR_KIND_USER,
	db.ActorDeploymentAdmin: cmsyv1.ActorKind_ACTOR_KIND_DEPLOYMENT_ADMIN,
}

type auditService struct{ db *db.DB }

func (s auditService) ListAuditEvents(ctx context.Context, req *cmsyv1.ListAuditEventsRequest) (*cmsyv1.ListAuditEventsResponse, error) {
	call := auth.CallFrom(ctx)
	// The log of a tenant has names of files and entries, and the deployment
	// admin has no access to content.
	if call.Deployment && call.Tenant != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, "you cannot do this")
	}
	// Without a tenant it is the log of the deployment. Only the deployment
	// admin can leave out the tenant.
	var tenantID *uuid.UUID
	if call.Tenant != nil {
		tenantID = &call.Tenant.ID
	}
	var before *uuid.UUID
	if token := req.GetPageToken(); token != "" {
		id, err := uuid.Parse(token)
		if err != nil {
			return nil, rpcerr.Invalid("the page token is wrong")
		}
		before = &id
	}
	size := int(req.GetPageSize())
	if size == 0 {
		size = defaultPageSize
	}

	var rows []platformdb.PlatformAuditLog
	err := call.Tx(ctx, s.db, func(tx pgx.Tx) error {
		var err error
		// One more row shows if there is an older page.
		rows, err = platformdb.New(tx).ListAuditEvents(ctx, platformdb.ListAuditEventsParams{
			TenantID: tenantID, Before: before, PageSize: int32(size + 1), //nolint:gosec // At most 201.
		})
		return err
	})
	if err != nil {
		return nil, err
	}

	res := &cmsyv1.ListAuditEventsResponse{}
	if len(rows) > size {
		rows = rows[:size]
		res.NextPageToken = rows[size-1].ID.String()
	}
	for _, row := range rows {
		event := &cmsyv1.AuditEvent{
			Id:        row.ID.String(),
			Action:    row.Action,
			ActorKind: actorKinds[row.ActorKind],
			ActorName: row.ActorName,
			CreatedAt: timestamppb.New(row.CreatedAt),
		}
		if row.ActorUserID != nil {
			event.ActorUserId = row.ActorUserID.String()
		}
		if err := json.Unmarshal(row.Details, &event.Details); err != nil {
			return nil, fmt.Errorf("read the details of the audit event %s: %w", event.Id, err)
		}
		res.Events = append(res.Events, event)
	}
	return res, nil
}
