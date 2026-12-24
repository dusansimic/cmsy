// The dispatcher: the tables of the webhooks are the queue. Each process has one
// loop, which looks for work each second and after a change in its own process.

package webhooks

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

const (
	// maxSends is the number of requests at the same time in one process, and
	// maxTenantSends for one tenant.
	maxSends       = 20
	maxTenantSends = 3
	// tick is how often the dispatcher looks for work.
	tick = time.Second
	// afterWake is the wait after a change, so that its transaction is done and
	// many changes are one round.
	afterWake = 50 * time.Millisecond
	// roundTime is the longest time of one round, without the requests.
	roundTime = 30 * time.Second
	// softStop is the time for running requests at a stop. Then they are
	// cancelled and sent again later.
	softStop = 5 * time.Second
)

// The values of the column "work" of FindWebhookWork.
const (
	workCollect = "collect"
	workEnd     = "end"
	workSend    = "send"
)

// store is what a round does.
type store interface {
	find(ctx context.Context, now time.Time) ([]platformdb.FindWebhookWorkRow, error)
	// collect makes the collecting delivery of a webhook.
	collect(ctx context.Context, tenantID, webhookID uuid.UUID) error
	// end makes a collecting delivery wait.
	end(ctx context.Context, tenantID, webhookID, deliveryID uuid.UUID) error
	// claim takes at most n due deliveries of the tenant. Each call of send of
	// the result sends one.
	claim(ctx context.Context, tenantID uuid.UUID, n int) (send []func(context.Context), err error)
}

// dispatcher shares the places for requests between the tenants. Only its loop
// uses its fields.
type dispatcher struct {
	store store
	// running counts the requests of each tenant, and total all of them.
	running map[uuid.UUID]int
	total   int
	// last is the tenant that got a place last, so that tenants take turns.
	last uuid.UUID
	// done gets the tenant of each request that ended.
	done    chan uuid.UUID
	senders sync.WaitGroup
	// sending is the context of the requests.
	sending context.Context //nolint:containedctx // It lives as long as the dispatcher.
}

func newDispatcher(sending context.Context, s store) *dispatcher {
	return &dispatcher{
		store: s, running: map[uuid.UUID]int{}, done: make(chan uuid.UUID, maxSends), sending: sending,
	}
}

// run works until stop is closed.
func (d *dispatcher) run(stop, wake <-chan struct{}) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		case tenant := <-d.done:
			d.ended(tenant)
			// The ends that are there already make one round together.
			for len(d.done) > 0 {
				d.ended(<-d.done)
			}
		case <-wake:
			select {
			case <-stop:
				return
			case <-time.After(afterWake):
			}
		}
		d.round(stop)
	}
}

func (d *dispatcher) ended(tenant uuid.UUID) {
	d.total--
	if d.running[tenant]--; d.running[tenant] == 0 {
		delete(d.running, tenant)
	}
}

// round does the work that is there now.
func (d *dispatcher) round(stop <-chan struct{}) {
	// A stop does not cancel a round: a delivery that it claimed is sent or
	// given back.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(d.sending), roundTime)
	defer cancel()
	work, err := d.store.find(ctx, time.Now())
	if err != nil {
		slog.ErrorContext(ctx, "find the work of the webhooks", "error", err)
		return
	}
	var tenants []uuid.UUID
	for _, w := range work {
		if closed(stop) {
			return
		}
		switch w.Work {
		case workCollect:
			err = d.store.collect(ctx, w.TenantID, w.WebhookID)
		case workEnd:
			err = d.store.end(ctx, w.TenantID, w.WebhookID, w.DeliveryID)
			// It can be sent in this round.
			tenants = append(tenants, w.TenantID)
		case workSend:
			tenants = append(tenants, w.TenantID)
		}
		logError(ctx, "work on a webhook", w.TenantID, err)
	}
	slices.SortFunc(tenants, uuid.UUID.Compare)
	tenants = slices.Compact(tenants)
	places, last := share(tenants, d.running, maxSends-d.total, d.last)
	d.last = last
	for _, p := range places {
		if closed(stop) {
			return
		}
		sends, err := d.store.claim(ctx, p.tenant, p.n)
		logError(ctx, "take the deliveries of a tenant", p.tenant, err)
		for _, send := range sends {
			d.running[p.tenant]++
			d.total++
			d.senders.Add(1)
			go d.send(p.tenant, send)
		}
	}
}

func (d *dispatcher) send(tenant uuid.UUID, send func(context.Context)) {
	defer d.senders.Done()
	// done has room for all places, also after the end of the loop.
	defer func() { d.done <- tenant }()
	defer func() {
		if value := recover(); value != nil {
			slog.Error("a delivery panicked", "panic", value, "stack", string(debug.Stack()))
		}
	}()
	send(d.sending)
}

// places are the new requests of one tenant.
type places struct {
	tenant uuid.UUID
	n      int
}

// share gives the free places to the tenants, one at a time, starting after the
// tenant that got one last. tenants are sorted. running has the requests that
// run. It returns the places in the order of the turns, and the new last tenant.
func share(
	tenants []uuid.UUID, running map[uuid.UUID]int, free int, last uuid.UUID,
) ([]places, uuid.UUID) {
	start, found := slices.BinarySearchFunc(tenants, last, uuid.UUID.Compare)
	if found {
		start++
	}
	var (
		out   []places
		index = map[uuid.UUID]int{}
	)
	for given := true; given && free > 0; {
		given = false
		for i := range tenants {
			t := tenants[(start+i)%len(tenants)]
			j, has := index[t]
			n := running[t]
			if has {
				n += out[j].n
			}
			if free == 0 || n >= maxTenantSends {
				continue
			}
			if !has {
				j, index[t] = len(out), len(out)
				out = append(out, places{tenant: t})
			}
			out[j].n++
			free--
			last, given = t, true
		}
	}
	return out, last
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// logError reports an error of the work of one tenant. A tenant that is offline
// waits, and the work of a deleted one is gone.
func logError(ctx context.Context, what string, tenantID uuid.UUID, err error) {
	switch {
	case err == nil, errors.Is(err, db.ErrTenantNotFound):
	case errors.Is(err, db.ErrTenantOffline):
		slog.DebugContext(ctx, what, "tenant_id", tenantID, "error", err)
	default:
		slog.ErrorContext(ctx, what, "tenant_id", tenantID, "error", err)
	}
}

// Dispatch starts to send the webhooks in this process. Call stop at the end: no
// new request starts then, and it returns when the running ones ended or ctx is
// done.
func (w *Webhooks) Dispatch(ctx context.Context) (stop func(context.Context), err error) {
	find, closePool, err := w.db.OpenWebhookWork(ctx)
	if err != nil {
		return nil, err
	}
	// The end of ctx must not cancel running requests. stop ends them.
	sending, cancel := context.WithCancel(context.WithoutCancel(ctx))
	d := newDispatcher(sending, dbStore{Webhooks: w, work: find})
	stopping, looped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(looped)
		d.run(stopping, w.db.WebhookWakes())
	}()
	return func(ctx context.Context) {
		close(stopping)
		defer cancel()
		sent := make(chan struct{})
		go func() {
			defer close(sent)
			<-looped
			d.senders.Wait()
		}()
		select {
		case <-sent:
		case <-time.After(softStop):
			cancel()
			select {
			case <-sent:
			case <-ctx.Done():
				slog.WarnContext(ctx, "the webhooks did not stop in time")
				return
			}
		}
		closePool()
	}, nil
}

// dbStore is the store of the database.
type dbStore struct {
	*Webhooks
	work db.WebhookWork
}

func (s dbStore) find(ctx context.Context, now time.Time) ([]platformdb.FindWebhookWorkRow, error) {
	return s.work(ctx, now)
}
