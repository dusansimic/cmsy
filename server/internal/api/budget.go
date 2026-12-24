// The limits of the memory of the answers. An answer is in the memory from the
// time that it is made until the client has it.

package api

import (
	"context"
	"sync"
	"time"
	"uuid"

	"golang.org/x/sync/semaphore"
)

const (
	// maxAnswer is the largest answer with more than one entry, or with included
	// entries.
	maxAnswer = 20 << 20
	// maxEntryAnswer is the largest answer of one entry without includes, and of
	// the documents of the types. One entry can always be read: a draft has at
	// most 5 MB, and rich text as JSON and HTML is about 6 times as large in the
	// worst case.
	maxEntryAnswer = 96 << 20
	// maxAnswers is the size of all answers of one process together. One tenant
	// can have half of it.
	maxAnswers = 256 << 20
	// budgetWait is how long a request waits for room.
	budgetWait = time.Second
	// holdStep is the smallest size that an answer takes.
	holdStep = 64 << 10
)

// budget counts the bytes of the answers of this process.
type budget struct {
	total *semaphore.Weighted
	// share is the part of one tenant.
	share int64
	wait  time.Duration

	mu      sync.Mutex
	tenants map[uuid.UUID]*semaphore.Weighted
}

func newBudget(size int64) *budget {
	return &budget{
		total: semaphore.NewWeighted(size), share: size / 2, wait: budgetWait,
		tenants: map[uuid.UUID]*semaphore.Weighted{},
	}
}

// hold is the room of one answer. Only one goroutine uses it.
type hold struct {
	budget *budget
	tenant *semaphore.Weighted
	size   int64
}

// hold gives the room of a new answer of the tenant, which is empty.
func (b *budget) hold(tenant uuid.UUID) *hold {
	b.mu.Lock()
	defer b.mu.Unlock()
	own := b.tenants[tenant]
	if own == nil {
		own = semaphore.NewWeighted(b.share)
		b.tenants[tenant] = own
	}
	return &hold{budget: b, tenant: own}
}

// resize makes room for n bytes, at most the part of one tenant. It gives a
// busy problem if there is no room after a short time.
func (h *hold) resize(ctx context.Context, n int64) error {
	n = min((n+holdStep-1)/holdStep*holdStep, h.budget.share)
	more := n - h.size
	if more <= 0 {
		h.tenant.Release(-more)
		h.budget.total.Release(-more)
		h.size = n
		return nil
	}
	waiting, cancel := context.WithTimeout(ctx, h.budget.wait)
	defer cancel()
	if err := h.tenant.Acquire(waiting, more); err != nil {
		return busy(ctx)
	}
	if err := h.budget.total.Acquire(waiting, more); err != nil {
		h.tenant.Release(more)
		return busy(ctx)
	}
	h.size = n
	return nil
}

// busy is the error of a request that did not get room.
func busy(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return newProblem(503, codeBusy, "The server is busy. Try again.")
}

// release gives the room back. It can run more than one time, and h can be nil.
func (h *hold) release() {
	if h == nil || h.size == 0 {
		return
	}
	h.tenant.Release(h.size)
	h.budget.total.Release(h.size)
	h.size = 0
}
