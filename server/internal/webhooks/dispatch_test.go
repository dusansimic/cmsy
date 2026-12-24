package webhooks

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

func TestShare(t *testing.T) {
	a, b, c := uuid.UUID{1}, uuid.UUID{2}, uuid.UUID{3}
	all := []uuid.UUID{a, b, c}
	for _, test := range []struct {
		name    string
		running map[uuid.UUID]int
		free    int
		last    uuid.UUID
		want    []places
		next    uuid.UUID
	}{
		{"all free", nil, 20, uuid.Nil(), []places{{a, 3}, {b, 3}, {c, 3}}, c},
		{"one place", nil, 1, uuid.Nil(), []places{{a, 1}}, a},
		{"the next tenant", nil, 1, a, []places{{b, 1}}, b},
		{"after the last one", nil, 2, c, []places{{a, 1}, {b, 1}}, b},
		{"turns", nil, 4, a, []places{{b, 2}, {c, 1}, {a, 1}}, b},
		{"a busy tenant", map[uuid.UUID]int{a: 3, b: 2}, 5, c, []places{{b, 1}, {c, 3}}, c},
		{"no place", nil, 0, a, nil, a},
	} {
		got, next := share(all, test.running, test.free, test.last)
		if !slices.Equal(got, test.want) || next != test.next {
			t.Errorf("%s: %v, last %v, want %v, last %v", test.name, got, next, test.want, test.next)
		}
	}
	if got, _ := share(nil, nil, 3, a); got != nil {
		t.Errorf("no tenant: %v", got)
	}
}

// fakeStore has deliveries of tenants whose receivers answer after release.
type fakeStore struct {
	mu      sync.Mutex
	finds   int
	waiting map[uuid.UUID]int
	running map[uuid.UUID]int
	release chan struct{}
}

func (s *fakeStore) find(context.Context, time.Time) ([]platformdb.FindWebhookWorkRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finds++
	var out []platformdb.FindWebhookWorkRow
	for tenant, n := range s.waiting {
		if n > 0 {
			out = append(out, platformdb.FindWebhookWorkRow{Work: workSend, TenantID: tenant})
		}
	}
	return out, nil
}

func (s *fakeStore) collect(context.Context, uuid.UUID, uuid.UUID) error        { return nil }
func (s *fakeStore) end(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error { return nil }

func (s *fakeStore) claim(_ context.Context, tenant uuid.UUID, n int) ([]func(context.Context), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n = min(n, s.waiting[tenant])
	s.waiting[tenant] -= n
	sends := make([]func(context.Context), n)
	for i := range sends {
		sends[i] = func(ctx context.Context) {
			s.mu.Lock()
			s.running[tenant]++
			s.mu.Unlock()
			select {
			case <-s.release:
			case <-ctx.Done():
			}
			s.mu.Lock()
			s.running[tenant]--
			s.mu.Unlock()
		}
	}
	return sends, nil
}

func TestDispatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &fakeStore{
			waiting: map[uuid.UUID]int{}, running: map[uuid.UUID]int{}, release: make(chan struct{}),
		}
		d := newDispatcher(t.Context(), s)
		stop, wake := make(chan struct{}), make(chan struct{}, 1)
		go d.run(stop, wake)
		counts := func() (finds, running int) {
			synctest.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, n := range s.running {
				running += n
			}
			return s.finds, running
		}

		// Without work there is one query each second.
		time.Sleep(10*time.Second + time.Millisecond)
		if finds, _ := counts(); finds != 10 {
			t.Errorf("%d queries in 10 s of nothing", finds)
		}

		// One tenant with much work has only 3 places, and another one gets one
		// immediately.
		one, other := uuid.UUID{1}, uuid.UUID{2}
		s.mu.Lock()
		s.waiting[one] = 1000
		s.mu.Unlock()
		wake <- struct{}{}
		time.Sleep(afterWake)
		if _, running := counts(); running != maxTenantSends {
			t.Errorf("%d requests of one tenant", running)
		}
		s.mu.Lock()
		s.waiting[other] = 1
		s.mu.Unlock()
		wake <- struct{}{}
		time.Sleep(afterWake)
		if _, running := counts(); running != maxTenantSends+1 {
			t.Errorf("%d requests with a second tenant", running)
		}

		// All places of the process.
		s.mu.Lock()
		for i := range 10 {
			s.waiting[uuid.UUID{3, byte(i)}] = 10
		}
		s.mu.Unlock()
		time.Sleep(tick)
		if _, running := counts(); running != maxSends {
			t.Errorf("%d requests in the process", running)
		}
		// An end of a request gives its place to the next one without a wait.
		for range 30 {
			s.release <- struct{}{}
		}
		if _, running := counts(); running != maxSends {
			t.Errorf("%d requests after ends", running)
		}
		close(stop)
		close(s.release)
		d.senders.Wait()
	})
}
