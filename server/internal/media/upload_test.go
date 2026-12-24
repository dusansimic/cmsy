package media

import (
	"errors"
	"net/http"
	"os"
	"testing"
	"testing/synctest"
	"time"
	"uuid"
)

// client sends the bytes of burst at once, and then chunk bytes each wait. It is
// also the response writer, which has the time limit of the reads.
type client struct {
	http.ResponseWriter

	burst    int
	chunk    int
	wait     time.Duration
	deadline time.Time
}

func (c *client) SetReadDeadline(t time.Time) error {
	c.deadline = t
	return nil
}

func (c *client) Read(p []byte) (int, error) {
	if c.burst > 0 {
		n := min(c.burst, len(p))
		c.burst -= n
		return n, nil
	}
	if time.Now().Add(c.wait).After(c.deadline) {
		time.Sleep(time.Until(c.deadline))
		return 0, os.ErrDeadlineExceeded
	}
	time.Sleep(c.wait)
	return min(c.chunk, len(p)), nil
}

// An upload has a minimum speed while data arrives, not only at its end.
func TestUploadSpeed(t *testing.T) {
	const size = 100_000_000
	for name, tc := range map[string]struct {
		burst    int
		chunk    int
		wait     time.Duration
		ok       bool
		min, max time.Duration
	}{
		"a few bytes":     {chunk: 8, wait: 20 * time.Second, min: time.Minute, max: 61 * time.Second},
		"just too slow":   {chunk: 16 << 10, wait: time.Second, min: time.Minute, max: 3 * time.Minute},
		"slow at the end": {burst: 99_000_000, chunk: 8, wait: 20 * time.Second, min: 40 * time.Second, max: 61 * time.Second},
		"fast enough":     {chunk: 64 << 10, wait: time.Second, ok: true},
		"slow with pause": {chunk: 1 << 20, wait: 29 * time.Second, ok: true},
		"silent":          {chunk: 1, wait: time.Hour, min: idleLimit, max: idleLimit},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := &client{burst: tc.burst, chunk: tc.chunk, wait: tc.wait}
				body := newIdleReader(c, http.NewResponseController(c), size)
				start := time.Now()
				var err error
				// The last chunk can be larger than the rest of the size.
				for read, buf := 0, make([]byte, 1<<20); read < size && err == nil; {
					var n int
					n, err = body.Read(buf)
					read += n
				}
				took := time.Since(start)
				if tc.ok {
					if err != nil {
						t.Errorf("stopped after %s: %v", took, err)
					}
					return
				}
				if !errors.Is(err, os.ErrDeadlineExceeded) || took < tc.min || took > tc.max {
					t.Errorf("after %s: %v", took, err)
				}
			})
		})
	}
}

// The time in which the server does not read is not the fault of the client.
func TestUploadSpeedOfBusyServer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &client{chunk: 1 << 20, wait: time.Second}
		body := newIdleReader(c, http.NewResponseController(c), 100_000_000)
		buf := make([]byte, 1<<20)
		for range 5 {
			if _, err := body.Read(buf); err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Minute)
		}
	})
}

func TestUploadSlots(t *testing.T) {
	s := newUploadSlots()
	tenant, other := uuid.NewV4(), uuid.NewV4()
	ana, bo, cy := uuid.NewV4(), uuid.NewV4(), uuid.NewV4()
	take := func(step string, tenant, user uuid.UUID, want bool) func() {
		t.Helper()
		release, ok := s.acquire(tenant, user)
		if ok != want {
			t.Errorf("%s: %v", step, ok)
		}
		return release
	}

	first := take("first", tenant, ana, true)
	take("second", tenant, ana, true)
	take("third of one user", tenant, ana, false)
	take("another user", tenant, bo, true)
	take("a fourth of the tenant", tenant, bo, true)
	take("a fifth of the tenant", tenant, cy, false)
	first()
	take("after a release", tenant, ana, true)
	for range 2 {
		take("another tenant", other, uuid.NewV4(), true)
		take("another tenant", other, uuid.NewV4(), true)
	}
	take("a ninth", uuid.NewV4(), cy, false)
}
