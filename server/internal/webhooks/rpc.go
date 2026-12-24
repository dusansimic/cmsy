// The WebhookService. Only the admins of a tenant use it.

package webhooks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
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
	"github.com/dusansimic/cmsy/server/internal/webhooks/outbox"
)

const (
	// maxWebhooks is the limit of one tenant.
	maxWebhooks = 20
	pageSize    = 25
	// secretOverlap is how long the old secret also signs.
	secretOverlap = 24 * time.Hour
)

var eventNames = map[cmsyv1.WebhookEvent]string{
	cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_PUBLISHED:   outbox.EntryPublished,
	cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_UNPUBLISHED: outbox.EntryUnpublished,
	cmsyv1.WebhookEvent_WEBHOOK_EVENT_ENTRY_DELETED:     outbox.EntryDeleted,
	cmsyv1.WebhookEvent_WEBHOOK_EVENT_ASSET_CHANGED:     outbox.AssetChanged,
	cmsyv1.WebhookEvent_WEBHOOK_EVENT_SCHEMA_CHANGED:    outbox.SchemaChanged,
}

var statuses = map[string]cmsyv1.DeliveryStatus{
	statusCollecting: cmsyv1.DeliveryStatus_DELIVERY_STATUS_COLLECTING,
	statusWaiting:    cmsyv1.DeliveryStatus_DELIVERY_STATUS_WAITING,
	statusSent:       cmsyv1.DeliveryStatus_DELIVERY_STATUS_SENT,
	statusFailed:     cmsyv1.DeliveryStatus_DELIVERY_STATUS_FAILED,
}

var problems = map[string]cmsyv1.DeliveryProblem{
	problemStatus:     cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_STATUS,
	problemTimeout:    cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_TIMEOUT,
	problemName:       cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_NAME,
	problemAddress:    cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_ADDRESS_NOT_ALLOWED,
	problemTLS:        cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_TLS,
	problemConnection: cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_CONNECTION,
	problemOff:        cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_WEBHOOK_OFF,
	problemSecret:     cmsyv1.DeliveryProblem_DELIVERY_PROBLEM_SECRET,
}

type service struct{ *Webhooks }

// Register adds the WebhookService to the server.
func (w *Webhooks) Register(rpc *connect.Server) {
	cmsyv1connect.RegisterWebhookServiceHandler(rpc, service{w})
}

// run does the work of a call in one transaction of the tenant.
func (s service) run(
	ctx context.Context, fn func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error,
) error {
	call := auth.CallFrom(ctx)
	tenant, err := call.TargetTenant()
	if err != nil {
		return err
	}
	return s.db.InTenant(ctx, tenant, func(tx pgx.Tx) error { return fn(tx, platformdb.New(tx), tenant) })
}

func parseID(text string) (uuid.UUID, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.Nil(), rpcerr.Invalid("the ID is wrong")
	}
	return id, nil
}

// settings are the checked settings of a request.
type settings struct {
	name, url string
	events    []string
	collect   int32
	enabled   bool
	// refused is set for an address of a private network. An update keeps an
	// address that is not new.
	refused error
}

func (s service) settings(ctx context.Context, in *cmsyv1.WebhookSettings) (settings, error) {
	out := settings{
		name: strings.TrimSpace(in.GetName()), url: in.GetUrl(),
		collect: in.GetCollectSeconds(), enabled: in.GetEnabled(),
	}
	if out.name == "" {
		return out, rpcerr.Invalid("enter a name")
	}
	events := slices.Clone(in.GetEvents())
	slices.Sort(events)
	for _, e := range slices.Compact(events) {
		name, ok := eventNames[e]
		if !ok {
			return out, rpcerr.Invalid("there is no such event")
		}
		out.events = append(out.events, name)
	}
	u, err := parseAddress(out.url)
	if err != nil {
		return out, rpcerr.Invalid(err.Error())
	}
	out.refused = s.checkNew(ctx, u)
	return out, nil
}

// checkNew checks the address before it is saved. It runs before the
// transaction, because it can wait for DNS.
func (s service) checkNew(ctx context.Context, u *url.URL) error {
	if s.allowPrivate || checkPublic(ctx, net.DefaultResolver, u) == nil {
		return nil
	}
	return rpcerr.New(connect.CodeInvalidArgument, cmsyv1.ErrorReason_ERROR_REASON_ADDRESS_NOT_ALLOWED,
		"the address is in a private or local network, and this server does not allow it")
}

// webhookMessage is the webhook with the result of its newest finished delivery.
func webhookMessage(row platformdb.PlatformWebhook, last *platformdb.ListWebhookResultsRow) *cmsyv1.Webhook {
	out := &cmsyv1.Webhook{
		Id: row.ID.String(),
		Settings: &cmsyv1.WebhookSettings{
			Name: row.Name, Url: row.Url, CollectSeconds: row.CollectSeconds, Enabled: row.Enabled,
			Events: eventsOf(row.Events),
		},
		CreatedAt: timestamppb.New(row.CreatedAt),
		Gone:      row.Gone,
	}
	if last != nil {
		out.LastStatus, out.LastAt = statuses[last.Status], timestamppb.New(last.At)
	}
	return out
}

// eventsOf gives the kinds of the events, each one time, in the order of the
// enum.
func eventsOf(names []string) []cmsyv1.WebhookEvent {
	var out []cmsyv1.WebhookEvent
	for value, name := range eventNames {
		if slices.Contains(names, name) {
			out = append(out, value)
		}
	}
	slices.Sort(out)
	return out
}

// results gives the newest finished delivery of each webhook.
func results(
	ctx context.Context, q *platformdb.Queries, tenantID uuid.UUID,
) (map[uuid.UUID]*platformdb.ListWebhookResultsRow, error) {
	rows, err := q.ListWebhookResults(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("read the results: %w", err)
	}
	out := make(map[uuid.UUID]*platformdb.ListWebhookResultsRow, len(rows))
	for _, row := range rows {
		out[row.WebhookID] = &row
	}
	return out, nil
}

// lock reads a webhook for a change.
func lock(ctx context.Context, q *platformdb.Queries, tenantID, id uuid.UUID) (platformdb.PlatformWebhook, error) {
	row, err := q.LockWebhook(ctx, platformdb.LockWebhookParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, rpcerr.NotFound("webhook")
	}
	return row, err
}

// audit records a change. The address can have a secret part, so the name is
// enough.
func audit(ctx context.Context, tx pgx.Tx, tenant db.Tenant, action, name string) error {
	return db.AddAuditEvent(ctx, tx, &tenant.ID, action, map[string]string{"name": name})
}

func (s service) ListWebhooks(
	ctx context.Context, _ *cmsyv1.ListWebhooksRequest,
) (*cmsyv1.ListWebhooksResponse, error) {
	res := &cmsyv1.ListWebhooksResponse{}
	err := s.run(ctx, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		rows, err := q.ListWebhooks(ctx, tenant.ID)
		if err != nil {
			return fmt.Errorf("list the webhooks: %w", err)
		}
		last, err := results(ctx, q, tenant.ID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			res.Webhooks = append(res.Webhooks, webhookMessage(row, last[row.ID]))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s service) CreateWebhook(
	ctx context.Context, req *cmsyv1.CreateWebhookRequest,
) (*cmsyv1.CreateWebhookResponse, error) {
	in, err := s.settings(ctx, req.GetSettings())
	if err != nil {
		return nil, err
	}
	if in.refused != nil {
		return nil, in.refused
	}
	key := newSecret()
	res := &cmsyv1.CreateWebhookResponse{Secret: secretText(key)}
	err = s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		if err := q.LockWebhookCount(ctx, tenant.ID); err != nil {
			return fmt.Errorf("lock the webhooks: %w", err)
		}
		count, err := q.CountWebhooks(ctx, tenant.ID)
		if err != nil {
			return fmt.Errorf("count the webhooks: %w", err)
		}
		if count >= maxWebhooks {
			return rpcerr.New(connect.CodeFailedPrecondition, cmsyv1.ErrorReason_ERROR_REASON_LIMIT_REACHED,
				"the tenant has the maximum number of webhooks")
		}
		row, err := q.InsertWebhook(ctx, platformdb.InsertWebhookParams{
			TenantID: tenant.ID, Name: in.name, Url: in.url, Events: in.events, CollectSeconds: in.collect,
			Enabled: in.enabled, Secret: s.secrets.Seal(tenant.ID, key), CreatedAt: time.Now(),
		})
		if err != nil {
			return fmt.Errorf("add the webhook: %w", err)
		}
		res.Webhook = webhookMessage(row, nil)
		return audit(ctx, tx, tenant, "webhook.created", row.Name)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s service) UpdateWebhook(
	ctx context.Context, req *cmsyv1.UpdateWebhookRequest,
) (*cmsyv1.UpdateWebhookResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	in, err := s.settings(ctx, req.GetSettings())
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.UpdateWebhookResponse{}
	err = s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		old, err := lock(ctx, q, tenant.ID, id)
		if err != nil {
			return err
		}
		// An address that is not new can be saved, so that the admin can turn
		// the webhook off or change its name.
		if in.refused != nil && old.Url != in.url {
			return in.refused
		}
		row, err := q.UpdateWebhook(ctx, platformdb.UpdateWebhookParams{
			TenantID: tenant.ID, ID: id, Name: in.name, Url: in.url, Events: in.events,
			CollectSeconds: in.collect, Enabled: in.enabled, Gone: old.Gone && !in.enabled,
		})
		if err != nil {
			return fmt.Errorf("save the webhook: %w", err)
		}
		if old.Enabled && !row.Enabled {
			if err := turnOff(ctx, q, tenant, row); err != nil {
				return err
			}
		}
		last, err := results(ctx, q, tenant.ID)
		if err != nil {
			return err
		}
		res.Webhook = webhookMessage(row, last[id])
		return audit(ctx, tx, tenant, "webhook.updated", row.Name)
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s service) ReplaceWebhookSecret(
	ctx context.Context, req *cmsyv1.ReplaceWebhookSecretRequest,
) (*cmsyv1.ReplaceWebhookSecretResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	key := newSecret()
	err = s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		row, err := lock(ctx, q, tenant.ID, id)
		if err != nil {
			return err
		}
		_, err = q.ReplaceWebhookSecret(ctx, platformdb.ReplaceWebhookSecretParams{
			TenantID: tenant.ID, ID: id, Secret: s.secrets.Seal(tenant.ID, key),
			OldSecretUntil: time.Now().Add(secretOverlap),
		})
		if err != nil {
			return fmt.Errorf("save the secret: %w", err)
		}
		return audit(ctx, tx, tenant, "webhook.secret_replaced", row.Name)
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.ReplaceWebhookSecretResponse{Secret: secretText(key)}, nil
}

func (s service) DeleteWebhook(
	ctx context.Context, req *cmsyv1.DeleteWebhookRequest,
) (*cmsyv1.DeleteWebhookResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, func(tx pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		name, err := q.DeleteWebhook(ctx, platformdb.DeleteWebhookParams{TenantID: tenant.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("webhook")
		}
		if err != nil {
			return fmt.Errorf("delete the webhook: %w", err)
		}
		return audit(ctx, tx, tenant, "webhook.deleted", name)
	})
	if err != nil {
		return nil, err
	}
	return &cmsyv1.DeleteWebhookResponse{}, nil
}

func (s service) SendTestWebhook(
	ctx context.Context, req *cmsyv1.SendTestWebhookRequest,
) (*cmsyv1.SendTestWebhookResponse, error) {
	id, err := parseID(req.GetId())
	if err != nil {
		return nil, err
	}
	res := &cmsyv1.SendTestWebhookResponse{}
	err = s.run(ctx, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		if _, err := lock(ctx, q, tenant.ID, id); err != nil {
			return err
		}
		now := time.Now()
		body, listed, err := outbox.Body(outbox.Test, tenant.Slug, now, nil)
		if err != nil {
			return err
		}
		delivery, err := q.InsertDelivery(ctx, platformdb.InsertDeliveryParams{
			TenantID: tenant.ID, WebhookID: id, Test: true, Events: listed, Body: string(body), CreatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("add the delivery: %w", err)
		}
		res.DeliveryId = delivery.String()
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.db.WakeWebhooks()
	return res, nil
}

// deliveryMessage gives the delivery. events are the events of the body, or of
// the collection so far.
func deliveryMessage(d platformdb.PlatformWebhookDelivery, events []outbox.Event) *cmsyv1.Delivery {
	names := make([]string, len(events))
	for i, e := range events {
		names[i] = e.Type
	}
	out := &cmsyv1.Delivery{
		Id: d.ID.String(), Status: statuses[d.Status], Body: d.Body, Attempts: d.Attempts,
		Events: eventsOf(names), EventCount: int32(len(events)), //nolint:gosec // At most outbox.MaxEvents.
		CreatedAt: timestamppb.New(d.CreatedAt), Problem: problems[d.Problem],
		ResponseStatus: d.ResponseStatus, DurationMs: d.DurationMs,
	}
	if d.LastAttemptAt != nil {
		out.LastAttemptAt = timestamppb.New(*d.LastAttemptAt)
	}
	if d.NextAttemptAt != nil {
		out.NextAttemptAt = timestamppb.New(*d.NextAttemptAt)
	}
	return out
}

func (s service) ListDeliveries(
	ctx context.Context, req *cmsyv1.ListDeliveriesRequest,
) (*cmsyv1.ListDeliveriesResponse, error) {
	id, err := parseID(req.GetWebhookId())
	if err != nil {
		return nil, err
	}
	var before *uuid.UUID
	if token := req.GetPageToken(); token != "" {
		last, err := uuid.Parse(token)
		if err != nil {
			return nil, rpcerr.Invalid("the page token is wrong")
		}
		before = &last
	}
	size := int(req.GetPageSize())
	if size == 0 {
		size = pageSize
	}
	res := &cmsyv1.ListDeliveriesResponse{}
	err = s.run(ctx, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		_, err := q.GetWebhook(ctx, platformdb.GetWebhookParams{TenantID: tenant.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("webhook")
		}
		if err != nil {
			return fmt.Errorf("find the webhook: %w", err)
		}
		// One more row shows if there is an older page.
		rows, err := q.ListDeliveries(ctx, platformdb.ListDeliveriesParams{
			TenantID: tenant.ID, WebhookID: id, Before: before, PageSize: int32(size + 1), //nolint:gosec // At most 101.
		})
		if err != nil {
			return fmt.Errorf("list the deliveries: %w", err)
		}
		if len(rows) > size {
			rows = rows[:size]
			res.NextPageToken = rows[size-1].ID.String()
		}
		for _, row := range rows {
			events, err := eventsIn(ctx, q, row)
			if err != nil {
				return err
			}
			res.Deliveries = append(res.Deliveries, deliveryMessage(row, events))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// eventsIn gives the events of a delivery.
func eventsIn(
	ctx context.Context, q *platformdb.Queries, d platformdb.PlatformWebhookDelivery,
) ([]outbox.Event, error) {
	if d.Status != statusCollecting {
		return readList(d.Events)
	}
	rows, err := q.ListWebhookEvents(ctx, platformdb.ListWebhookEventsParams{
		TenantID: d.TenantID, WebhookID: d.WebhookID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the events: %w", err)
	}
	events, err := readEvents(rows)
	merged, _ := outbox.Merge(events)
	return merged, err
}

func (s service) SendAgain(
	ctx context.Context, req *cmsyv1.SendAgainRequest,
) (*cmsyv1.SendAgainResponse, error) {
	id, err := parseID(req.GetDeliveryId())
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, func(_ pgx.Tx, q *platformdb.Queries, tenant db.Tenant) error {
		d, err := q.GetDelivery(ctx, platformdb.GetDeliveryParams{TenantID: tenant.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.NotFound("delivery")
		}
		if err != nil {
			return fmt.Errorf("find the delivery: %w", err)
		}
		// The lock of the webhook comes before the locks of its deliveries.
		hook, err := lock(ctx, q, tenant.ID, d.WebhookID)
		if err != nil {
			return err
		}
		if !hook.Enabled {
			return connect.NewError(connect.CodeFailedPrecondition, "turn the webhook on first")
		}
		sent, err := q.ResendDelivery(ctx, platformdb.ResendDeliveryParams{
			TenantID: tenant.ID, ID: id, Now: time.Now(),
		})
		if err != nil {
			return fmt.Errorf("send the delivery again: %w", err)
		}
		if sent == 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "the delivery is not sent or failed yet")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.db.WakeWebhooks()
	return &cmsyv1.SendAgainResponse{}, nil
}
