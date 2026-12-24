// The addresses that a webhook can have. A tenant admin enters them, so without
// these checks a webhook could reach the network of the server.

package webhooks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// lookupTime is for the DNS lookup of the check of a new address.
const lookupTime = 3 * time.Second

var (
	// errRefused means that an address is not a public unicast address.
	errRefused = errors.New("the address is in a private or local network")
	errForm    = errors.New("write an http or https address, for example https://example.com/hook")
	errUser    = errors.New("the address cannot have a user name or a password")
	errNumber  = errors.New("write an IP address in the usual form, for example 192.0.2.1")
)

// refused4 are the IPv4 blocks that are not public, from the IANA
// special-purpose address registry, and multicast.
var refused4 = prefixes(
	"0.0.0.0/8",        // this network
	"10.0.0.0/8",       // private
	"100.64.0.0/10",    // shared address space of providers
	"127.0.0.0/8",      // loopback
	"169.254.0.0/16",   // link-local, also the metadata service of clouds
	"172.16.0.0/12",    // private
	"192.0.0.0/24",     // protocol assignments
	"192.0.2.0/24",     // documentation
	"192.88.99.0/24",   // 6to4 relays, deprecated
	"192.168.0.0/16",   // private
	"198.18.0.0/15",    // benchmarking
	"198.51.100.0/24",  // documentation
	"203.0.113.0/24",   // documentation
	"224.0.0.0/4",      // multicast
	"240.0.0.0/4",      // reserved, and the broadcast address
	"168.63.129.16/32", // a public address, but the host services of Azure
)

// global6 is the only IPv6 block with public unicast addresses. So loopback,
// unique local, link-local, multicast, IPv4-mapped and NAT64 (64:ff9b::/96 and
// 64:ff9b:1::/48) addresses are all refused.
var global6 = netip.MustParsePrefix("2000::/3")

// refused6 are the blocks in global6 that are not public.
var refused6 = prefixes(
	"2001::/23",     // protocol assignments: Teredo, benchmarking, ORCHID
	"2001:db8::/32", // documentation
	"2002::/16",     // 6to4, which has an IPv4 address inside
	"3fff::/20",     // documentation
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

// public tells if the address is a public unicast address.
func public(addr netip.Addr) bool {
	// An address with a zone is local. Contains is false for it.
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	contains := func(p netip.Prefix) bool { return p.Contains(addr) }
	if addr.Is4() {
		return !slices.ContainsFunc(refused4, contains)
	}
	return global6.Contains(addr) && !slices.ContainsFunc(refused6, contains)
}

// checkDialed runs for each address after the DNS lookup, before the
// connection. So the connection goes to exactly the checked address.
func checkDialed(_ context.Context, _, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil || !public(to.Addr()) {
		return errRefused
	}
	return nil
}

// parseAddress checks the form of the address of a webhook.
func parseAddress(text string) (*url.URL, error) {
	u, err := url.Parse(text)
	// The error of url.Parse has the address, so it goes nowhere.
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Opaque != "" || u.Hostname() == "" {
		return nil, errForm
	}
	if u.User != nil {
		return nil, errUser
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errForm
		}
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return nil, errForm
		}
		return u, nil
	}
	if strings.Contains(host, ":") {
		return nil, errForm
	}
	// A name whose last part is a number is an IPv4 address in a strange form,
	// such as 2130706433, 0x7f.0.0.1 or 127.1. Some resolvers read them.
	if endsInNumber(host) {
		return nil, errNumber
	}
	return u, nil
}

func endsInNumber(host string) bool {
	host = strings.TrimSuffix(host, ".")
	last := strings.ToLower(host[strings.LastIndexByte(host, '.')+1:])
	digits := "0123456789"
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		last, digits = "0"+hex, "0123456789abcdef"
	}
	return last != "" && strings.Trim(last, digits) == ""
}

// checkPublic refuses a host that is an address or a name of a private network.
// A name without an address passes: it is checked again before each request.
func checkPublic(ctx context.Context, resolver *net.Resolver, u *url.URL) error {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return errRefused
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !public(ip) {
			return errRefused
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	found, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}
	for _, ip := range found {
		// The resolver gives IPv4 addresses also in the IPv6 form.
		if !public(ip.Unmap()) {
			return errRefused
		}
	}
	return nil
}

// hostOf is the part of the address that a log can have.
func hostOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%.253s", u.Host)
}
