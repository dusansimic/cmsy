package media

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"
)

// small is the number of pixels of a small picture.
const small = 1_000_000

// waiting asks for turns in the order of the calls, and writes down the names in
// the order in which the turns start.
type waiting struct {
	q *pictureQueue
	// mu guards the fields below, because several waits can end at once.
	mu      sync.Mutex
	started []string
	release map[string]func()
	failed  map[string]error
}

func newWaiting(size int) *waiting {
	q := newPictureQueue()
	q.size = size
	return &waiting{q: q, release: map[string]func(){}, failed: map[string]error{}}
}

// order gives the names of the turns that started.
func (w *waiting) order() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.started)
}

// errs gives the waits that failed.
func (w *waiting) errs() map[string]error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return maps.Clone(w.failed)
}

func (w *waiting) ask(name string, turn func() (func(), error)) {
	go func() {
		release, err := turn()
		w.mu.Lock()
		defer w.mu.Unlock()
		if err != nil {
			w.failed[name] = err
			return
		}
		w.started = append(w.started, name)
		w.release[name] = release
	}()
	synctest.Wait()
}

func (w *waiting) upload(name string, pixels int64) {
	w.ask(name, func() (func(), error) { return w.q.upload(context.Background(), pixels) })
}

func (w *waiting) request(name string, tenant uuid.UUID, pixels int64) {
	w.ask(name, func() (func(), error) { return w.q.request(context.Background(), tenant, pixels) })
}

// want fails the test if not exactly these turns started, in this order.
func (w *waiting) want(t *testing.T, names ...string) {
	t.Helper()
	if !slices.Equal(w.order(), names) {
		t.Fatalf("started %v, want %v", w.order(), names)
	}
}

func (w *waiting) end(name string) {
	w.mu.Lock()
	release := w.release[name]
	w.mu.Unlock()
	release()
	synctest.Wait()
}

func TestQueueOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := uuid.New(), uuid.New()
		w := newWaiting(1)
		w.request("first", a, small)
		for _, name := range []string{"a1", "a2", "a3"} {
			w.request(name, a, small)
		}
		w.request("b1", b, small)
		w.request("b2", b, small)
		w.upload("upload", small)
		for i := 0; i < len(w.order()); i++ {
			w.end(w.order()[i])
		}
		// The upload is next. Then the tenants get one turn each.
		want := []string{"first", "upload", "a1", "b1", "a2", "b2", "a3"}
		if !slices.Equal(w.order(), want) {
			t.Errorf("%v, want %v", w.order(), want)
		}
	})
}

// The pictures in work together have at most maxPixels pixels.
func TestQueuePixels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := uuid.New()
		w := newWaiting(4)
		w.upload("60", 60_000_000)
		w.request("40", a, 40_000_000)
		w.upload("header", 0)
		w.request("1", a, small)
		// The sum is full. Only work without pixels fits.
		w.want(t, "60", "40", "header")
		w.end("40")
		w.want(t, "60", "40", "header", "1")
		if w.q.pixels != 60_000_000+small {
			t.Errorf("%d pixels in work", w.q.pixels)
		}
	})
}

// A picture that does not fit and is next holds the smaller ones back, so it
// cannot wait for ever.
func TestQueueLargePictureIsNotPassed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := uuid.New(), uuid.New()
		w := newWaiting(4)
		w.request("running", a, small)
		w.request("large", a, maxPixels)
		// Of another tenant, and it would fit.
		w.request("small", b, small)
		w.want(t, "running")
		w.end("running")
		// Alone, a picture of the largest size starts.
		w.want(t, "running", "large")
		w.end("large")
		w.want(t, "running", "large", "small")
	})
}

// Uploads stay before requests, also for the pixels.
func TestQueueUploadsFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := uuid.New()
		w := newWaiting(4)
		w.upload("running", 50_000_000)
		w.request("large request", a, 80_000_000)
		w.upload("small upload", small)
		w.want(t, "running", "small upload")
		w.upload("large upload", 90_000_000)
		// The large upload is next now, so no request and no upload passes it.
		w.upload("late upload", 30_000_000)
		w.request("late request", a, 30_000_000)
		w.end("small upload")
		w.want(t, "running", "small upload")
		w.end("running")
		w.want(t, "running", "small upload", "large upload")
		w.end("large upload")
		w.want(t, "running", "small upload", "large upload", "late upload")
		w.end("late upload")
		w.want(t, "running", "small upload", "large upload", "late upload", "large request")
		w.end("large request")
		w.want(t, "running", "small upload", "large upload", "late upload", "large request", "late request")
	})
}

// The turns behind a large one start when it stops to wait.
func TestQueueLargePictureLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := uuid.New()
		w := newWaiting(4)
		w.upload("running", small)
		ctx, cancel := context.WithCancel(context.Background())
		w.ask("large", func() (func(), error) { return w.q.request(ctx, a, maxPixels) })
		w.request("small", a, small)
		w.want(t, "running")
		cancel()
		synctest.Wait()
		w.want(t, "running", "small")

		w.upload("large upload", maxPixels)
		w.request("small 2", a, small)
		time.Sleep(uploadWait)
		synctest.Wait()
		if !errors.Is(w.errs()["large upload"], errBusy) {
			t.Errorf("failed: %v", w.errs())
		}
		w.request("small 3", a, small)
		w.want(t, "running", "small", "small 3")
	})
}

func TestQueueLimits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := uuid.New(), uuid.New()
		w := newWaiting(1)
		w.upload("first", small)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		for range maxTenantWaiting {
			go func() { _, _ = w.q.request(ctx, a, small) }()
		}
		synctest.Wait()
		// The tenant has no more places, another tenant and an upload have.
		w.request("full", a, small)
		w.request("other", b, small)
		w.upload("upload", small)
		if !errors.Is(w.errs()["full"], errBusy) || len(w.errs()) != 1 {
			t.Errorf("failed: %v", w.errs())
		}
		// Those that wait too long get errBusy and leave.
		time.Sleep(requestWait)
		synctest.Wait()
		if !errors.Is(w.errs()["other"], errBusy) || w.errs()["upload"] != nil {
			t.Errorf("failed: %v", w.errs())
		}
		time.Sleep(uploadWait)
		synctest.Wait()
		if !errors.Is(w.errs()["upload"], errBusy) || w.q.waiting != 0 || len(w.q.uploads) != 0 ||
			len(w.q.order) != 0 || len(w.q.requests) != 0 {
			t.Errorf("failed: %v, %d requests and %d uploads wait", w.errs(), w.q.waiting, len(w.q.uploads))
		}
		w.end("first")
		if w.q.running != 0 {
			t.Errorf("%d run", w.q.running)
		}
	})
}

func TestQueueSize(t *testing.T) {
	if size := newPictureQueue().size; size < 1 || size > maxRunning {
		t.Errorf("size %d", size)
	}
}

// One run works for all requests of one picture. It leaves the queue if all of
// them leave, but it ends if it has its turn.
func TestFlights(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newPictureQueue()
		q.size = 1
		tenant := uuid.New()
		var f flights
		release := make(chan struct{})
		var worked []string
		var mu sync.Mutex
		errs := map[string]error{}
		settle := func() {
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
		}
		do := func(name, key string) context.CancelFunc {
			ctx, cancel := context.WithCancel(context.Background())
			go func() {
				err := f.do(ctx, key,
					func(ctx context.Context) (func(), error) { return q.request(ctx, tenant, small) },
					func(ctx context.Context) error {
						<-release
						worked = append(worked, key)
						return ctx.Err()
					})
				mu.Lock()
				defer mu.Unlock()
				errs[name] = err
			}()
			settle()
			return cancel
		}

		running := do("running", "one")
		first := do("first", "two")
		second := do("second", "two")
		alone := do("alone", "three")
		if q.waiting != 2 {
			t.Fatalf("%d wait, want one place for each picture", q.waiting)
		}
		// Another request still waits for "two".
		first()
		alone()
		settle()
		if q.waiting != 1 {
			t.Errorf("%d wait after the only request of a picture left", q.waiting)
		}
		// The run with a turn ends, also without requests.
		running()
		settle()
		close(release)
		settle()
		second()
		settle()
		if want := []string{"one", "two"}; !slices.Equal(worked, want) {
			t.Errorf("worked %v, want %v", worked, want)
		}
		if errs["second"] != nil || !errors.Is(errs["first"], context.Canceled) ||
			!errors.Is(errs["alone"], context.Canceled) || !errors.Is(errs["running"], context.Canceled) {
			t.Errorf("errors: %v", errs)
		}
		if q.running != 0 || q.waiting != 0 || len(f.runs) != 0 {
			t.Errorf("%d run, %d wait, %d runs", q.running, q.waiting, len(f.runs))
		}
	})
}
