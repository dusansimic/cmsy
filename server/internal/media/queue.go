// The turns of the pictures. vips needs much memory and processor time, so only
// a few pictures are processed at the same time, and together they have at most
// maxPixels pixels. The others wait here. A request that waits holds no
// connection and no temporary file.

package media

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"time"
	"uuid"
)

const (
	// maxRunning is also the limit on a large machine, because of the memory.
	maxRunning = 4
	// The places of public requests that wait, in total and for one tenant. A
	// page asks for some tens of pictures at the same time.
	maxWaiting       = 500
	maxTenantWaiting = 100
	// requestWait is the longest wait of a public request.
	requestWait = 30 * time.Second
	// uploadWait is the longest wait of an upload.
	uploadWait = time.Minute
)

var errBusy = errors.New("too many pictures are processed now")

// pictureQueue gives the turns in one order: the uploads first, then the
// requests with one tenant after the other. If the next one does not fit, no
// other one starts, so small pictures cannot keep a large one waiting.
type pictureQueue struct {
	mu            sync.Mutex
	size, running int
	// pixels is the sum of the pictures that run.
	pixels int64
	// uploads that wait. Their number is limited by the upload slots.
	uploads []*turn
	// requests has the waiting public requests of each tenant, and order has
	// these tenants with the next one first.
	requests map[uuid.UUID][]*turn
	order    []uuid.UUID
	waiting  int
}

type turn struct {
	pixels  int64
	granted chan struct{}
}

func newPictureQueue() *pictureQueue {
	return &pictureQueue{
		size:     min(maxRunning, max(1, runtime.GOMAXPROCS(0)/2)),
		requests: map[uuid.UUID][]*turn{},
	}
}

// upload waits for the turn of an upload of a picture with that many pixels. 0
// is for work that reads only the header. Call release at the end of the work.
func (q *pictureQueue) upload(ctx context.Context, pixels int64) (release func(), err error) {
	t := &turn{pixels: pixels, granted: make(chan struct{})}
	q.mu.Lock()
	q.uploads = append(q.uploads, t)
	q.startNext()
	q.mu.Unlock()
	return q.wait(ctx, t, uploadWait, func() {
		q.uploads = slices.DeleteFunc(q.uploads, func(other *turn) bool { return other == t })
	})
}

// request waits for the turn of a public request for a picture of the tenant.
// errBusy means that there is no place, or that the wait was too long.
func (q *pictureQueue) request(ctx context.Context, tenant uuid.UUID, pixels int64) (release func(), err error) {
	t := &turn{pixels: pixels, granted: make(chan struct{})}
	q.mu.Lock()
	if q.waiting >= maxWaiting || len(q.requests[tenant]) >= maxTenantWaiting {
		q.mu.Unlock()
		return nil, errBusy
	}
	if len(q.requests[tenant]) == 0 {
		q.order = append(q.order, tenant)
	}
	q.requests[tenant] = append(q.requests[tenant], t)
	q.waiting++
	q.startNext()
	q.mu.Unlock()
	return q.wait(ctx, t, requestWait, func() { q.remove(tenant, t) })
}

// wait waits until the turn starts. leave takes it out of its list.
func (q *pictureQueue) wait(ctx context.Context, t *turn, limit time.Duration, leave func()) (func(), error) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var err error
	select {
	case <-t.granted:
		return func() { q.end(t) }, nil
	case <-timer.C:
		err = errBusy
	case <-ctx.Done():
		err = ctx.Err()
	}
	q.mu.Lock()
	select {
	case <-t.granted:
		// The turn started at the same moment.
		q.mu.Unlock()
		q.end(t)
	default:
		leave()
		// This turn can be the one that held the others back.
		q.startNext()
		q.mu.Unlock()
	}
	return nil, err
}

func (q *pictureQueue) end(t *turn) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.running--
	q.pixels -= t.pixels
	q.startNext()
}

// The functions below need the lock.

// fits tells if the turn can start now. With nothing else in work, each picture
// can.
func (q *pictureQueue) fits(t *turn) bool {
	return q.running == 0 || q.running < q.size && q.pixels+t.pixels <= maxPixels
}

func (q *pictureQueue) start(t *turn) {
	q.running++
	q.pixels += t.pixels
	close(t.granted)
}

// startNext starts the waiting turns while the next one fits.
func (q *pictureQueue) startNext() {
	for {
		switch {
		case len(q.uploads) > 0:
			t := q.uploads[0]
			if !q.fits(t) {
				return
			}
			q.uploads = slices.Delete(q.uploads, 0, 1)
			q.start(t)
		case len(q.order) > 0:
			tenant := q.order[0]
			t := q.requests[tenant][0]
			if !q.fits(t) {
				return
			}
			q.remove(tenant, t)
			// The other tenants are next.
			if len(q.requests[tenant]) > 0 {
				q.order = append(slices.Delete(q.order, 0, 1), tenant)
			}
			q.start(t)
		default:
			return
		}
	}
}

// remove takes a waiting request out of its list.
func (q *pictureQueue) remove(tenant uuid.UUID, t *turn) {
	i := slices.Index(q.requests[tenant], t)
	if i < 0 {
		return
	}
	q.waiting--
	q.requests[tenant] = slices.Delete(q.requests[tenant], i, i+1)
	if len(q.requests[tenant]) == 0 {
		delete(q.requests, tenant)
		q.order = slices.DeleteFunc(q.order, func(id uuid.UUID) bool { return id == tenant })
	}
}

// flights does one run of work for all requests that want the same result. The
// run first waits for its turn. It leaves the queue if all requests leave.
type flights struct {
	mu   sync.Mutex
	runs map[string]*flight
}

type flight struct {
	done    chan struct{}
	err     error
	waiters int
	// started is true after the turn came. Then the run always ends.
	started bool
	cancel  context.CancelFunc
}

// do waits for the run of the key, and starts one if there is none. The end of
// ctx ends only the wait of this caller.
func (f *flights) do(
	ctx context.Context, key string,
	wait func(context.Context) (release func(), err error), work func(context.Context) error,
) error {
	f.mu.Lock()
	run := f.runs[key]
	if run == nil {
		shared := context.WithoutCancel(ctx)
		waiting, cancel := context.WithCancel(shared)
		run = &flight{done: make(chan struct{}), cancel: cancel}
		if f.runs == nil {
			f.runs = map[string]*flight{}
		}
		f.runs[key] = run
		go func() {
			defer cancel()
			release, err := wait(waiting)
			if err == nil {
				f.mu.Lock()
				run.started = true
				f.mu.Unlock()
				err = work(shared)
				release()
			}
			f.mu.Lock()
			if f.runs[key] == run {
				delete(f.runs, key)
			}
			run.err = err
			f.mu.Unlock()
			close(run.done)
		}()
	}
	run.waiters++
	f.mu.Unlock()

	select {
	case <-run.done:
		return run.err
	case <-ctx.Done():
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if run.waiters--; run.waiters == 0 && !run.started {
		run.cancel()
		if f.runs[key] == run {
			delete(f.runs, key)
		}
	}
	return ctx.Err()
}
