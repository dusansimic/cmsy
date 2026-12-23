package auth

import (
	"net/netip"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

var testAddress = netip.MustParseAddr("192.0.2.1")

func fail(t *testing.T, l *Limiter, account string, ip netip.Addr, times int) {
	t.Helper()
	for i := range times {
		if wait := l.Try(LoginKeys(account, ip)...); wait != 0 {
			t.Fatalf("attempt %d of %s from %s: wait %v", i+1, account, ip, wait)
		}
	}
}

func TestLoginLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		keys := LoginKeys("a@example.com", testAddress)
		fail(t, l, "a@example.com", testAddress, 1)
		time.Sleep(time.Minute)
		fail(t, l, "a@example.com", testAddress, 4)
		if wait := l.Try(keys...); wait != 14*time.Minute {
			t.Errorf("sixth attempt: wait %v", wait)
		}
		// A blocked attempt does not make the wait longer.
		time.Sleep(14*time.Minute - time.Second)
		if wait := l.Try(keys...); wait != time.Second {
			t.Errorf("one second early: wait %v", wait)
		}
		time.Sleep(time.Second)
		fail(t, l, "a@example.com", testAddress, 1)
		if wait := l.Try(keys...); wait != time.Minute {
			t.Errorf("only the first attempt is gone: wait %v", wait)
		}
		// Other accounts and other addresses are free.
		fail(t, l, "b@example.com", testAddress, 1)
		fail(t, l, "a@example.com", netip.MustParseAddr("192.0.2.2"), 1)
	})
}

func TestLoginLimitForAnAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		for i := range 50 {
			fail(t, l, "a@example.com", netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}), 1)
		}
		if wait := l.Try(LoginKeys("a@example.com", testAddress)...); wait != 15*time.Minute {
			t.Errorf("wait %v", wait)
		}
	})
}

func TestLoginLimitForAnAddress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		for i := range 50 {
			fail(t, l, strconv.Itoa(i), testAddress, 1)
		}
		if wait := l.Try(LoginKeys("new", testAddress)...); wait != 15*time.Minute {
			t.Errorf("wait %v", wait)
		}
	})
}

func TestSuccessTakesTheAttemptBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		keys := LoginKeys("a@example.com", testAddress)
		// Successes do not add up, also for the account and the address.
		for range 200 {
			fail(t, l, "a@example.com", testAddress, 1)
			l.Succeeded(keys...)
		}
		// A success forgets the failures of the account from this address.
		fail(t, l, "a@example.com", testAddress, 4)
		fail(t, l, "a@example.com", testAddress, 1)
		l.Succeeded(keys...)
		fail(t, l, "a@example.com", testAddress, 5)

		one := NewLimiter(2)
		one.Try("x")
		one.Try("x")
		one.Succeeded("x")
		if wait := one.Try("x"); wait != 0 {
			t.Errorf("one counter: wait %v", wait)
		}
		if wait := one.Try("x"); wait == 0 {
			t.Error("one counter: the older failure is gone")
		}
	})
}

// ipv6 is an address of the network "2001:db8:<site>:<net>::/64".
func ipv6(site, net int) netip.Addr {
	return netip.MustParseAddr("2001:db8:" + strconv.FormatInt(int64(site), 16) + ":" +
		strconv.FormatInt(int64(net), 16) + "::1")
}

// One customer gets many /64 networks, often a /56. Together they must not
// reach the limit of an account.
func TestOneSiteCannotLockAnAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		allowed := 0
		for net := range 10 {
			for range 5 {
				if l.Try(LoginKeys("a@example.com", ipv6(1, net))...) == 0 {
					allowed++
				}
			}
		}
		if allowed != 5 {
			t.Errorf("allowed attempts of one /56 = %d, want 5", allowed)
		}
		if wait := l.Try(LoginKeys("a@example.com", testAddress)...); wait != 0 {
			t.Errorf("another address: wait %v", wait)
		}
	})
}

func TestKnownAddressIsNotLockedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		known := LoginKeys("a@example.com", testAddress)
		fail(t, l, "a@example.com", testAddress, 1)
		l.Succeeded(known...)
		lock := func() {
			t.Helper()
			for site := range 10 {
				fail(t, l, "a@example.com", ipv6(site*0x100, 0), 5)
			}
		}
		time.Sleep(6 * 24 * time.Hour)
		lock()
		if l.Try(LoginKeys("a@example.com", netip.MustParseAddr("192.0.2.2"))...) == 0 {
			t.Error("a new address passes the account limit")
		}
		// The other limits stay.
		fail(t, l, "a@example.com", testAddress, 5)
		if l.Try(known...) == 0 {
			t.Error("the known address passes the limit of the pair")
		}
		// After some weeks the address is not known any more.
		time.Sleep(31 * 24 * time.Hour)
		lock()
		if l.Try(known...) == 0 {
			t.Error("an old success still counts")
		}
	})
}

func TestKnownAddressesAreBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		for i := range 2 * maxKeys {
			keys := LoginKeys(strconv.Itoa(i)+"@example.com", testAddress)
			l.Try(keys...)
			l.Succeeded(keys...)
		}
		if n := len(l.known); n > maxKeys {
			t.Errorf("known = %d", n)
		}
	})
}

// A canceled attempt is no failure and no success.
func TestCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLoginLimiter()
		keys := LoginKeys("a@example.com", testAddress)
		fail(t, l, "a@example.com", testAddress, 4)
		for range 100 {
			fail(t, l, "a@example.com", testAddress, 1)
			l.Cancel(keys...)
		}
		fail(t, l, "a@example.com", testAddress, 1)
		if l.Try(keys...) == 0 {
			t.Error("cancel forgot the older failures")
		}
		if len(l.known) != 0 {
			t.Error("cancel made a known address")
		}
	})
}

func TestLimiterMemoryIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter(5)
		for range 5 {
			l.Try("victim")
		}
		for i := range 3 * maxKeys {
			l.Try(strconv.Itoa(i))
		}
		if n := len(l.counters[0].events); n > maxKeys {
			t.Errorf("keys = %d", n)
		}
		if l.Try("victim") == 0 {
			t.Error("new keys removed a blocked key")
		}
	})
}

func TestAddressKey(t *testing.T) {
	for address, want := range map[string]string{
		"192.0.2.1":                 "192.0.2.1",
		"2001:db8:1:2:3:4:5:6":      "2001:db8:1::/56",
		"2001:db8:1:ff:ffff::ffff":  "2001:db8:1::/56",
		"2001:db8:1:1234:ffff::fff": "2001:db8:1:1200::/56",
	} {
		if got := AddressKey(netip.MustParseAddr(address)); got != want {
			t.Errorf("%s: %q", address, got)
		}
	}
}
