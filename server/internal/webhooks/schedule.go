// The waits between the attempts.

package webhooks

import (
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"
)

// delays are the waits after a failed attempt, so a delivery has one attempt
// more than them.
var delays = [...]time.Duration{
	5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour,
	5 * time.Hour, 10 * time.Hour, 14 * time.Hour, 20 * time.Hour,
}

const (
	maxAttempts = len(delays) + 1
	// maxRetryAfter is the longest wait that a receiver can ask for.
	maxRetryAfter = 24 * time.Hour
)

// nextDelay is the wait after the failed attempt with the number attempts, from
// 1 to maxAttempts-1. It has up to 10 % of random time. asked is the wait of
// the header Retry-After, which can only make it longer.
func nextDelay(attempts int, asked time.Duration) time.Duration {
	delay := delays[min(max(attempts, 1), len(delays))-1]
	delay += rand.N(delay/10 + 1) //nolint:gosec // The jitter is no secret.
	return max(delay, min(asked, maxRetryAfter))
}

// retryAfter reads the header Retry-After: seconds or a date.
func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil {
		return time.Duration(min(max(seconds, 0), int64(maxRetryAfter/time.Second))) * time.Second
	}
	at, err := http.ParseTime(header)
	if err != nil {
		return 0
	}
	return min(max(at.Sub(now), 0), maxRetryAfter)
}
