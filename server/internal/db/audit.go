package db

import (
	"context"
	"encoding/json"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

// The kinds of actors in the audit log.
const (
	ActorSystem          = "system"
	ActorUser            = "user"
	ActorDeploymentAdmin = "deployment_admin"
)

// Actor is who did the thing that the audit log records. The zero value is the
// server itself.
type Actor struct {
	Kind   string
	UserID uuid.UUID
	// Name is a copy of the name or the email at this time.
	Name string
}

type actorKey struct{}

// WithActor sets the actor of all audit events that use the context.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// AddAuditEvent writes to the audit log in the transaction of InTenant or
// InDeployment. A nil tenantID is an event of the deployment. The details must
// never have a secret.
func AddAuditEvent(ctx context.Context, tx pgx.Tx, tenantID *uuid.UUID, action string, details map[string]string) error {
	if details == nil {
		details = map[string]string{}
	}
	body, err := json.Marshal(details)
	if err != nil {
		return err
	}
	event := platformdb.InsertAuditEventParams{
		TenantID:  tenantID,
		Action:    action,
		Details:   body,
		ActorKind: ActorSystem,
	}
	if actor, ok := ctx.Value(actorKey{}).(Actor); ok {
		event.ActorKind, event.ActorUserID, event.ActorName = actor.Kind, &actor.UserID, actor.Name
	}
	if err := platformdb.New(tx).InsertAuditEvent(ctx, event); err != nil {
		return fmt.Errorf("write the audit log: %w", err)
	}
	return nil
}
