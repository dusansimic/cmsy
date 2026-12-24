// Package outbox writes the events of the webhooks in the transaction that
// makes a change, so an event exists exactly if the change commits. The package
// webhooks sends them later.
//
// A change of content only adds rows. It never waits for another transaction,
// except for the deletion of a webhook.
package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

// The kinds of events. The migration of the webhooks has the same names.
const (
	EntryPublished   = "entry.published"
	EntryUnpublished = "entry.unpublished"
	EntryDeleted     = "entry.deleted"
	AssetChanged     = "asset.changed"
	SchemaChanged    = "schema.changed"
)

// The values of "type" in a body.
const (
	ContentChanged = "content.changed"
	Test           = "webhook.test"
)

// MaxEvents is the largest number of events in one body.
const MaxEvents = 100

// Event is one change in the body of a request. It has no content and no names
// of users.
type Event struct {
	Type  string    `json:"type"`
	At    time.Time `json:"at"`
	Entry *Entry    `json:"entry,omitempty"`
	Asset *Asset    `json:"asset,omitempty"`
	// Locales are the languages of an entry event. It is empty, not nil, for a
	// type without languages.
	Locales []string `json:"locales,omitzero"`
}

// Entry is the entry of an event.
type Entry struct {
	ID uuid.UUID `json:"id"`
	// Type is the API name of the content type.
	Type string `json:"type"`
}

// Asset is the asset of an event.
type Asset struct {
	ID uuid.UUID `json:"id"`
}

// subject names what the event is about.
func (e Event) subject() string {
	switch {
	case e.Entry != nil:
		return "entry " + e.Entry.ID.String()
	case e.Asset != nil:
		return "asset " + e.Asset.ID.String()
	default:
		return e.Type
	}
}

// Merge keeps the last event of each entry and asset, sorted by time, and at
// most MaxEvents. truncated tells that there were more. events is in the order
// in which the database got them. For one entry or asset this is the order of
// the changes, because the transactions lock its row.
func Merge(events []Event) (merged []Event, truncated bool) {
	last := make(map[string]int, len(events))
	for i, e := range events {
		last[e.subject()] = i
	}
	merged = []Event{}
	for i, e := range events {
		if last[e.subject()] == i {
			merged = append(merged, e)
		}
	}
	// Parallel changes can add their events in another order.
	slices.SortStableFunc(merged, func(a, b Event) int { return a.At.Compare(b.At) })
	if len(merged) > MaxEvents {
		return merged[:MaxEvents], true
	}
	return merged, false
}

type body struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Data      data      `json:"data"`
}

type data struct {
	Tenant    string  `json:"tenant"`
	Events    []Event `json:"events"`
	Truncated bool    `json:"truncated"`
}

// Body makes the body of a request. kind is ContentChanged or Test. It also
// returns the events in the body, as JSON.
func Body(kind, tenant string, at time.Time, events []Event) (request, listed []byte, err error) {
	merged, truncated := Merge(events)
	request, err = json.Marshal(body{
		Type: kind, Timestamp: stamp(at), Data: data{Tenant: tenant, Events: merged, Truncated: truncated},
	})
	if err == nil {
		listed, err = json.Marshal(merged)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("make the body of a webhook: %w", err)
	}
	return request, listed, nil
}

func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// Waker tells the sender of the webhooks that there is work. *db.DB implements
// it.
type Waker interface {
	WakeWebhooks()
}

// Tenant is the tenant of the change.
type Tenant struct {
	ID   uuid.UUID
	Slug string
}

// Emit adds the event for all webhooks of the tenant that want it. tx is a
// transaction of the tenant or of the deployment. A tenant without such
// webhooks costs one query.
func Emit(ctx context.Context, tx pgx.Tx, waker Waker, tenant Tenant, event Event) error {
	return EmitIf(ctx, tx, waker, tenant, event, nil)
}

// EmitIf is like Emit, but adds nothing if visible returns false. It calls
// visible only if a webhook wants the event. visible can be nil.
func EmitIf(
	ctx context.Context, tx pgx.Tx, waker Waker, tenant Tenant, event Event, visible func() (bool, error),
) error {
	q := platformdb.New(tx)
	hooks, err := q.MatchingWebhooks(ctx, platformdb.MatchingWebhooksParams{TenantID: tenant.ID, Event: event.Type})
	if err != nil {
		return fmt.Errorf("find the webhooks: %w", err)
	}
	if len(hooks) == 0 {
		return nil
	}
	if visible != nil {
		if ok, err := visible(); err != nil || !ok {
			return err
		}
	}
	now := time.Now()
	event.At = stamp(now)
	stored, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("write the event: %w", err)
	}
	var request, listed []byte
	for _, hook := range hooks {
		if hook.CollectSeconds > 0 {
			err = q.InsertWebhookEvent(ctx, platformdb.InsertWebhookEventParams{
				TenantID: tenant.ID, WebhookID: hook.ID, Event: stored, CreatedAt: now,
			})
		} else {
			if request == nil {
				request, listed, err = Body(ContentChanged, tenant.Slug, now, []Event{event})
				if err != nil {
					return err
				}
			}
			_, err = q.InsertDelivery(ctx, platformdb.InsertDeliveryParams{
				TenantID: tenant.ID, WebhookID: hook.ID, Events: listed, Body: string(request), CreatedAt: now,
			})
		}
		if err != nil {
			return fmt.Errorf("add the event: %w", err)
		}
	}
	waker.WakeWebhooks()
	return nil
}
