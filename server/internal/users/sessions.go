package users

import (
	"context"
	"time"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

// listSessions returns the sessions of a user that did not end.
func listSessions(
	ctx context.Context, q *platformdb.Queries, userID uuid.UUID, tenantID *uuid.UUID,
) ([]platformdb.PlatformSession, error) {
	now := time.Now()
	return q.ListSessions(ctx, platformdb.ListSessionsParams{
		UserID: userID, TenantID: tenantID, Now: now, IdleSince: auth.IdleSince(now),
	})
}

func deleteSession(ctx context.Context, q *platformdb.Queries, userID uuid.UUID, tenantID *uuid.UUID, id uuid.UUID) error {
	n, err := q.DeleteSession(ctx, platformdb.DeleteSessionParams{ID: id, UserID: userID, TenantID: tenantID})
	if err == nil && n == 0 {
		return rpcerr.NotFound("session")
	}
	return err
}
