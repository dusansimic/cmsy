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
	// knownFor is the time for which a successful login keeps an address free
	// of the limit of the account.
	knownFor = 30 * 24 * time.Hour
	// accountCounter is the counter of the account in a login limiter.
	accountCounter = 1
)

// Limiter counts attempts in a moving window of 15 minutes. It has one limit
// for each key of an attempt. It is only in the memory of this process.
type Limiter struct {
	mu       sync.Mutex
	counters []counter
	// known has the time of the last success of each first key. Only a login
	// limiter has it.
	known map[string]time.Time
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
//
// The limit of the account does not stop an address from which this account
// had a successful login before. So others cannot lock the user out. The other
// two limits stay.
func NewLoginLimiter() *Limiter {
	l := NewLimiter(5, 50, 50)
	l.known = map[string]time.Time{}
	return l
}

// LoginKeys are the keys of a login limiter.
func LoginKeys(account string, ip netip.Addr) []string {
	address := AddressKey(ip)
	return []string{account + " " + address, account, address}
}

// AddressKey groups IPv6 addresses by /56, because one client has many of them.
func AddressKey(ip netip.Addr) string {
	if ip.Is6() {
		prefix, err := ip.Prefix(56)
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
	known := l.known != nil && now.Sub(l.known[keys[0]]) < knownFor
	for i, key := range keys {
		if i != accountCounter || !known {
			wait = max(wait, l.counters[i].wait(key, now))
		}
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
		if i == 0 && len(l.counters) > 1 {
			delete(c.events, key)
			continue
		}
		c.takeBack(key)
	}
	if l.known != nil {
		l.remember(keys[0], time.Now())
	}
}

// Cancel takes back the attempt of Try, if nothing was checked.
func (l *Limiter) Cancel(keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, key := range keys {
		l.counters[i].takeBack(key)
	}
}

// remember adds a known key. A full map loses the oldest key of a random
// sample.
func (l *Limiter) remember(key string, now time.Time) {
	if _, ok := l.known[key]; !ok && len(l.known) >= maxKeys {
		var victim string
		var oldest time.Time
		seen := 0
		for other, at := range l.known {
			if seen == 0 || at.Before(oldest) {
				victim, oldest = other, at
			}
			if seen++; seen == evictionSample {
				break
			}
		}
		delete(l.known, victim)
	}
	l.known[key] = now
}

type counter struct {
	limit int
	// events has the times of the attempts of each key, the oldest first.
	events map[string][]time.Time
}

// takeBack removes the newest attempt of the key.
func (c *counter) takeBack(key string) {
	events := c.events[key]
	if len(events) <= 1 {
		delete(c.events, key)
		return
	}
	c.events[key] = events[:len(events)-1]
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
