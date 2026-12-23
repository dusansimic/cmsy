package retry

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

var errDown = errors.New("down")

func TestDo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		err := Do(t.Context(), "test", func(context.Context) error {
			calls++
			if calls < 3 {
				return errDown
			}
			return nil
		})
		if err != nil || calls != 3 {
			t.Fatalf("calls = %d, err = %v", calls, err)
		}
	})
}

func TestDoStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if err := Do(t.Context(), "test", func(context.Context) error { return errDown }); !errors.Is(err, errDown) {
			t.Errorf("after the time limit: %v", err)
		}

		calls := 0
		err := Do(t.Context(), "test", func(context.Context) error {
			calls++
			return Permanent(errDown)
		})
		if !errors.Is(err, errDown) || calls != 1 {
			t.Errorf("permanent error: calls = %d, err = %v", calls, err)
		}
	})
}
