package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/changefeed"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/webhooks"
)

// uploadAge is the age of an upload that will not end. An upload takes much less
// time.
const uploadAge = 24 * time.Hour

// changeAge is how long the change feed remembers an entry that is not
// published any more.
const changeAge = 90 * 24 * time.Hour

// cleanUp does all steps of the daily job. A step that fails does not stop the
// others.
func cleanUp(ctx context.Context, deps Deps, engine schema.Engine, now time.Time) error {
	var errs []error

	aborted, err := deps.Storage.AbortUploads(ctx, now.Add(-uploadAge), media.OwnKey)
	if err != nil {
		errs = append(errs, err)
	}

	var rows int64
	err = deps.DB.InDeployment(ctx, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		sessions, err := q.DeleteFinishedSessions(ctx, platformdb.DeleteFinishedSessionsParams{
			Now: now, IdleSince: auth.IdleSince(now),
		})
		if err != nil {
			return err
		}
		invites, err := q.DeleteFinishedInvites(ctx, now)
		if err != nil {
			return err
		}
		attempts, err := q.DeleteFinishedAttempts(ctx, now)
		if err != nil {
			return err
		}
		deliveries, err := webhooks.Cleanup(ctx, tx, now)
		rows = sessions + invites + attempts + deliveries
		return err
	})
	if err != nil {
		errs = append(errs, fmt.Errorf("remove finished rows: %w", err))
	}

	tenants, err := deps.DB.ListTenants(ctx)
	if err != nil {
		errs = append(errs, err)
	}
	files := 0
	for _, tenant := range tenants {
		if !tenant.Online || ctx.Err() != nil {
			continue
		}
		engine.RemoveDeletedEntries(ctx, tenant)
		err := deps.DB.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			return changefeed.Prune(ctx, tx, now.Add(-changeAge))
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("remove old changes of the tenant %s: %w", tenant.Key, err))
		}
		n, err := deps.Media.RemoveAbandonedUploads(ctx, tenant, now.Add(-uploadAge))
		files += n
		if err != nil {
			errs = append(errs, fmt.Errorf("remove the unfinished uploads of the tenant %s: %w", tenant.Key, err))
		}
	}
	slog.InfoContext(ctx, "daily cleanup", "uploads", aborted, "rows", rows, "files", files)
	return errors.Join(append(errs, ctx.Err())...)
}
