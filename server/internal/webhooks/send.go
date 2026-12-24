// The work of one round of the dispatcher, and of each request. All of it is
// safe to run again, and two processes can run it at the same time.

package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/webhooks/outbox"
)

const (
	// claimTime is longer than an attempt. After a crash, the delivery is sent
	// again when it ends.
	claimTime = time.Minute
	// recordTime is for the writing of a result, also during a stop.
	recordTime = 5 * time.Second
	// keep is how long a delivery stays.
	keep = 30 * 24 * time.Hour
)

// The values of the column "status".
const (
	statusCollecting = "collecting"
	statusWaiting    = "waiting"
	statusSent       = "sent"
	statusFailed     = "failed"
)

// inTenant is db.InTenant with the ID of the tenant.
func (w *Webhooks) inTenant(
	ctx context.Context, tenantID uuid.UUID, fn func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error,
) error {
	tenant, err := w.db.TenantByID(ctx, tenantID)
	if err != nil {
		return err
	}
	return w.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return fn(tx, platformdb.New(tx), tenant) })
}

// collect makes the collecting delivery of a webhook that has events and no
// such delivery.
func (w *Webhooks) collect(ctx context.Context, tenantID, webhookID uuid.UUID) error {
	return w.inTenant(ctx, tenantID, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		hook, err := q.ShareWebhook(ctx, platformdb.ShareWebhookParams{TenantID: tenant.ID, ID: webhookID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find the webhook: %w", err)
		}
		// A change that started before the webhook was turned off can add an
		// event after it.
		if !hook.Enabled {
			return q.DeleteWebhookEvents(ctx, platformdb.DeleteWebhookEventsParams{
				TenantID: tenant.ID, WebhookID: hook.ID,
			})
		}
		return addCollecting(ctx, q, tenant.ID, hook)
	})
}

// addCollecting makes a collecting delivery that ends collect_seconds after the
// oldest event, if there is none yet and there is an event.
func addCollecting(
	ctx context.Context, q *platformdb.Queries, tenantID uuid.UUID, hook platformdb.PlatformWebhook,
) error {
	id, err := q.InsertCollectingDelivery(ctx, platformdb.InsertCollectingDeliveryParams{
		TenantID: tenantID, WebhookID: hook.ID, CreatedAt: time.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// It takes the events when it ends.
		return nil
	}
	if err != nil {
		return fmt.Errorf("add the delivery: %w", err)
	}
	// After the insert, which can wait for the end of an older delivery.
	oldest, err := q.OldestWebhookEvent(ctx, platformdb.OldestWebhookEventParams{
		TenantID: tenantID, WebhookID: hook.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// The older delivery took all events.
		return q.DeleteDelivery(ctx, platformdb.DeleteDeliveryParams{TenantID: tenantID, ID: id})
	}
	if err != nil {
		return fmt.Errorf("find the events: %w", err)
	}
	err = q.ScheduleCollectingDelivery(ctx, platformdb.ScheduleCollectingDeliveryParams{
		TenantID: tenantID, ID: id, NextAttemptAt: oldest.Add(time.Duration(hook.CollectSeconds) * time.Second),
	})
	if err != nil {
		return fmt.Errorf("plan the delivery: %w", err)
	}
	return nil
}

// end ends a collection whose time is over.
func (w *Webhooks) end(ctx context.Context, tenantID, webhookID, deliveryID uuid.UUID) error {
	return w.inTenant(ctx, tenantID, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		return endCollection(ctx, q, tenant, webhookID, deliveryID)
	})
}

// endCollection fixes the body of a collecting delivery, which then waits. It
// removes a delivery without events.
func endCollection(
	ctx context.Context, q *platformdb.Queries, tenant db.Tenant, webhookID, id uuid.UUID,
) error {
	// First, so that another process which collects waits for this transaction.
	// Each event that it saw before is in the rows below.
	ended, err := q.EndCollection(ctx, platformdb.EndCollectionParams{TenantID: tenant.ID, ID: id})
	if err != nil || ended == 0 {
		return err
	}
	rows, err := q.TakeWebhookEvents(ctx, platformdb.TakeWebhookEventsParams{TenantID: tenant.ID, WebhookID: webhookID})
	if err != nil {
		return fmt.Errorf("take the events: %w", err)
	}
	if len(rows) == 0 {
		return q.DeleteDelivery(ctx, platformdb.DeleteDeliveryParams{TenantID: tenant.ID, ID: id})
	}
	events, err := readEvents(rows)
	if err != nil {
		return err
	}
	body, listed, err := outbox.Body(outbox.ContentChanged, tenant.Slug, time.Now(), events)
	if err != nil {
		return err
	}
	return q.SetDeliveryBody(ctx, platformdb.SetDeliveryBodyParams{
		TenantID: tenant.ID, ID: id, Events: listed, Body: string(body),
	})
}

// readList reads the events of a delivery.
func readList(list []byte) ([]outbox.Event, error) {
	var events []outbox.Event
	if err := json.Unmarshal(list, &events); err != nil {
		return nil, fmt.Errorf("read the events: %w", err)
	}
	return events, nil
}

// readEvents reads the collected events.
func readEvents(rows [][]byte) ([]outbox.Event, error) {
	events := make([]outbox.Event, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal(row, &events[i]); err != nil {
			return nil, fmt.Errorf("read an event: %w", err)
		}
	}
	return events, nil
}

// turnOff stops the waiting deliveries of a webhook. tx holds the row of the
// webhook. The events that are collected now stay in a failed delivery, which
// can be sent again.
func turnOff(
	ctx context.Context, q *platformdb.Queries, tenant db.Tenant, hook platformdb.PlatformWebhook,
) error {
	// The newest events can have no delivery yet. This waits for a process that
	// makes one now.
	if err := addCollecting(ctx, q, tenant.ID, hook); err != nil {
		return err
	}
	id, err := q.CollectingDelivery(ctx, platformdb.CollectingDeliveryParams{TenantID: tenant.ID, WebhookID: hook.ID})
	switch {
	case err == nil:
		if err := endCollection(ctx, q, tenant, hook.ID, id); err != nil {
			return err
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("find the delivery: %w", err)
	}
	err = q.FailWaitingDeliveries(ctx, platformdb.FailWaitingDeliveriesParams{
		TenantID: tenant.ID, WebhookID: hook.ID, Now: time.Now(),
	})
	if err != nil {
		return fmt.Errorf("stop the deliveries: %w", err)
	}
	return q.DeleteWebhookEvents(ctx, platformdb.DeleteWebhookEventsParams{TenantID: tenant.ID, WebhookID: hook.ID})
}

// claimed is a delivery that this process sends now.
type claimed struct {
	tenantID uuid.UUID
	delivery platformdb.PlatformWebhookDelivery
	until    time.Time
	message  message
}

// claim takes at most n due deliveries of the tenant, the oldest first. The
// secrets are read only here, for the request.
func (w *Webhooks) claim(ctx context.Context, tenantID uuid.UUID, n int) ([]func(context.Context), error) {
	var out []claimed
	err := w.inTenant(ctx, tenantID, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		out = nil
		now := time.Now()
		// Postgres keeps microseconds, and the time names the claim.
		until := now.Add(claimTime).Truncate(time.Microsecond)
		due, err := q.ClaimDueDeliveries(ctx, platformdb.ClaimDueDeliveriesParams{
			TenantID: tenant.ID, Now: now, ClaimedUntil: until, MaxCount: int32(n), //nolint:gosec // At most 3.
		})
		if err != nil {
			return fmt.Errorf("take the deliveries: %w", err)
		}
		slices.SortFunc(due, func(a, b platformdb.PlatformWebhookDelivery) int {
			return a.NextAttemptAt.Compare(*b.NextAttemptAt)
		})
		for _, d := range due {
			hook, err := q.GetWebhook(ctx, platformdb.GetWebhookParams{TenantID: tenant.ID, ID: d.WebhookID})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("find the webhook: %w", err)
			}
			keys, err := w.signingKeys(tenant.ID, hook, now)
			problem := problemNone
			switch {
			case !hook.Enabled && !d.Test:
				problem = problemOff
			case err != nil:
				// Only this webhook. The others of the tenant go on.
				problem = problemSecret
				slog.WarnContext(ctx, "cannot send a webhook, make a new secret for it", "webhook", hook.ID, "error", err)
			}
			if problem != problemNone {
				err = q.FailDelivery(ctx, platformdb.FailDeliveryParams{TenantID: tenant.ID, ID: d.ID, Problem: problem})
				if err != nil {
					return fmt.Errorf("stop the delivery: %w", err)
				}
				continue
			}
			m := message{url: hook.Url, id: d.ID.String(), body: []byte(d.Body), keys: keys}
			out = append(out, claimed{tenantID: tenant.ID, delivery: d, until: until, message: m})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sends := make([]func(context.Context), len(out))
	for i, c := range out {
		sends[i] = func(ctx context.Context) { w.attempt(ctx, c) }
	}
	return sends, nil
}

// signingKeys opens the secrets that are valid now. An old secret that does not
// open signs nothing: it is only for the change to the new one.
func (w *Webhooks) signingKeys(tenantID uuid.UUID, hook platformdb.PlatformWebhook, now time.Time) ([][]byte, error) {
	key, err := w.secrets.Open(tenantID, hook.Secret)
	if err != nil {
		return nil, err
	}
	keys := [][]byte{key}
	if hook.OldSecretUntil != nil && now.Before(*hook.OldSecretUntil) {
		if old, err := w.secrets.Open(tenantID, hook.OldSecret); err == nil {
			keys = append(keys, old)
		}
	}
	return keys, nil
}

// attempt sends the delivery one time and records the result. No connection to
// the database is held during the request. The end of ctx means that the server
// stops.
func (w *Webhooks) attempt(ctx context.Context, c claimed) {
	res := w.sender.post(ctx, c.message)
	stopped := ctx.Err() != nil
	// The result is written also during a stop.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTime)
	defer cancel()
	id := c.delivery.ID
	var err error
	// A stop ends the request, so a failure says nothing about the receiver.
	// It is no attempt.
	if stopped && res.problem != problemNone {
		err = w.inTenant(ctx, c.tenantID, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
			return q.ReleaseDelivery(ctx, platformdb.ReleaseDeliveryParams{
				TenantID: tenant.ID, ID: id, ClaimedUntil: c.until,
			})
		})
	} else {
		if res.problem != problemNone {
			slog.DebugContext(ctx, "an attempt of a webhook failed", "delivery", id, "host", hostOf(c.message.url),
				"problem", res.problem, "status", res.status)
		}
		err = w.record(ctx, c, res)
	}
	if err != nil {
		// The claim ends, and the delivery is sent again.
		slog.WarnContext(ctx, "a delivery is sent later", "delivery", id, "error", err)
	}
}

// record writes the result of an attempt.
func (w *Webhooks) record(ctx context.Context, c claimed, res result) error {
	d := c.delivery
	return w.inTenant(ctx, c.tenantID, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		now := time.Now()
		// The lock of the webhook comes before the locks of its deliveries.
		hook, err := q.LockWebhook(ctx, platformdb.LockWebhookParams{TenantID: tenant.ID, ID: d.WebhookID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find the webhook: %w", err)
		}
		params := platformdb.FinishAttemptParams{
			TenantID: tenant.ID, ID: d.ID, ClaimedUntil: c.until, Status: statusFailed, LastAttemptAt: &now,
			Problem: res.problem, ResponseStatus: int32(res.status), //nolint:gosec // Three digits.
			DurationMs: int32(res.duration.Milliseconds()), //nolint:gosec // At most requestTime.
		}
		// The address can have changed during the request.
		gone := res.status == http.StatusGone && hook.Url == c.message.url
		attempts := int(d.Attempts) + 1
		switch {
		case res.problem == problemNone:
			params.Status = statusSent
		case gone || d.Test || attempts >= maxAttempts || !hook.Enabled:
		default:
			next := now.Add(nextDelay(attempts, res.retryAfter))
			params.Status, params.NextAttemptAt = statusWaiting, &next
		}
		if err := q.FinishAttempt(ctx, params); err != nil {
			return fmt.Errorf("save the result: %w", err)
		}
		if !gone {
			return nil
		}
		err = q.SetWebhookGone(ctx, platformdb.SetWebhookGoneParams{TenantID: tenant.ID, ID: hook.ID})
		if err != nil {
			return fmt.Errorf("turn the webhook off: %w", err)
		}
		return turnOff(ctx, q, tenant, hook)
	})
}

// Cleanup removes old deliveries. tx is a transaction of the deployment.
func Cleanup(ctx context.Context, tx pgx.Tx, now time.Time) (int64, error) {
	q := platformdb.New(tx)
	deliveries, err := q.DeleteOldDeliveries(ctx, now.Add(-keep))
	if err != nil {
		return 0, fmt.Errorf("remove old deliveries: %w", err)
	}
	// Events stay only if their tenant is offline for a long time.
	events, err := q.DeleteOldWebhookEvents(ctx, now.Add(-keep))
	if err != nil {
		return 0, fmt.Errorf("remove old events: %w", err)
	}
	return deliveries + events, nil
}
