package auth

import (
	"net/netip"
	"sync"
	"time"
)

const (
	rateWindow = 15 * time.Minute
	// maxKeys bounds the memory of each counter.
	maxKeys = 10_000
	// evictionSample is the number of keys that are compared to remove one.
	evictionSample = 20
)

// Limiter counts attempts in a moving window of 15 minutes. It has one limit
// for each key of an attempt. It is only in the memory of this process.
type Limiter struct {
	mu       sync.Mutex
	counters []counter
}

// NewLimiter makes a limiter with one counter for each limit.
func NewLimiter(limits ...int) *Limiter {
	l := &Limiter{}
	for _, limit := range limits {
		l.counters = append(l.counters, counter{limit: limit, events: map[string][]time.Time{}})
	}
	return l
}

// NewLoginLimiter limits failed logins for (account, address), for the account
// and for the address. See LoginKeys.
func NewLoginLimiter() *Limiter {
	return NewLimiter(5, 50, 50)
}

// LoginKeys are the keys of a login limiter.
func LoginKeys(account string, ip netip.Addr) []string {
	address := AddressKey(ip)
	return []string{account + " " + address, account, address}
}

// AddressKey groups IPv6 addresses by /64, because one client has many of them.
func AddressKey(ip netip.Addr) string {
	if ip.Is6() {
		prefix, err := ip.Prefix(64)
		if err == nil {
			return prefix.String()
		}
	}
	return ip.String()
}

// Try counts one attempt, if all keys are below their limits. Else it counts
// nothing and returns the time to wait. It takes one key for each limit, in the
// order of NewLimiter.
//
// The attempt counts as a failure until Succeeded. So parallel requests cannot
// pass the limit before the first of them fails.
func (l *Limiter) Try(keys ...string) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for i, key := range keys {
		wait = max(wait, l.counters[i].wait(key, now))
	}
	if wait > 0 {
		return wait
	}
	for i, key := range keys {
		l.counters[i].add(key, now)
	}
	return 0
}

// Succeeded takes back the attempt of Try. It also forgets the older failures
// of the first key.
func (l *Limiter) Succeeded(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, key := range keys {
		c := &l.counters[i]
		events := c.events[key]
		if len(events) <= 1 || (i == 0 && len(l.counters) > 1) {
			delete(c.events, key)
			continue
		}
		c.events[key] = events[:len(events)-1]
	}
}

type counter struct {
	limit int
	// events has the times of the attempts of each key, the oldest first.
	events map[string][]time.Time
}

func (c *counter) wait(key string, now time.Time) time.Duration {
	events := c.events[key]
	old := 0
	for old < len(events) && !events[old].After(now.Add(-rateWindow)) {
		old++
	}
	if old > 0 {
		events = events[old:]
		c.events[key] = events
	}
	if len(events) < c.limit {
		return 0
	}
	return events[len(events)-c.limit].Add(rateWindow).Sub(now)
}

func (c *counter) add(key string, now time.Time) {
	if _, ok := c.events[key]; !ok && len(c.events) >= maxKeys {
		c.evict(now)
	}
	c.events[key] = append(c.events[key], now)
}

// evict removes one key: an old one, or else the one with the fewest attempts
// of a random sample. So many new keys do not remove a blocked key.
func (c *counter) evict(now time.Time) {
	var victim string
	fewest, seen := 0, 0
	// The order of a map is random.
	for key, events := range c.events {
		if len(events) == 0 || !events[len(events)-1].After(now.Add(-rateWindow)) {
			victim = key
			break
		}
		if seen == 0 || len(events) < fewest {
			victim, fewest = key, len(events)
		}
		if seen++; seen == evictionSample {
			break
		}
	}
	delete(c.events, victim)
}
