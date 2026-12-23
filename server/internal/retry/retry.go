// Package retry repeats an action while a service starts.
package retry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	limit          = 60 * time.Second
	attemptTimeout = 5 * time.Second
	pause          = time.Second
)

type permanent struct{ err error }

func (p permanent) Error() string { return p.err.Error() }
func (p permanent) Unwrap() error { return p.err }

// Permanent marks an error that a new attempt cannot repair.
func Permanent(err error) error { return permanent{err} }

// Do calls fn until it succeeds, returns a permanent error, or one minute
// passes. The name of the service is used in log messages.
func Do(ctx context.Context, name string, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	for {
		attempt, stop := context.WithTimeout(ctx, attemptTimeout)
		err := fn(attempt)
		stop()
		if err == nil {
			return nil
		}
		if _, ok := errors.AsType[permanent](err); ok {
			return err
		}
		slog.WarnContext(ctx, "waiting for service", "service", name, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("%s is not available: %w", name, errors.Join(ctx.Err(), err))
		case <-time.After(pause):
		}
	}
}
