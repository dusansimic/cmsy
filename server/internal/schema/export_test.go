package schema

import (
	"context"
	"time"

	"github.com/dusansimic/cmsy/server/internal/db"
)

// These functions are only for the tests.

// SetCleanupTimeout sets the time for the removal of the entries of a deleted
// type.
func SetCleanupTimeout(e *Engine, limit time.Duration) { e.cleanupTimeout = limit }

// SetTimeouts sets the time limits of Plan and of a change.
func SetTimeouts(e *Engine, plan, change time.Duration) {
	e.planTimeout, e.changeTimeout = plan, change
}

// RemoveDeletedEntries removes the entries of deleted types.
func RemoveDeletedEntries(ctx context.Context, e Engine, tenant db.Tenant) {
	e.removeDeletedEntries(ctx, tenant)
}
