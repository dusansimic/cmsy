package auth

import (
	"net/netip"
	"slices"
	"strings"
)

// ClientIP returns the address of the client. peer is the RemoteAddr of the
// request, and forwarded has the values of X-Forwarded-For.
//
// The header counts only if the peer is a trusted proxy. Then the address is
// the first one from the right that is not a trusted proxy.
func ClientIP(peer string, forwarded []string, trusted []netip.Prefix) netip.Addr {
	var ip netip.Addr
	if addrPort, err := netip.ParseAddrPort(peer); err == nil {
		ip = plain(addrPort.Addr())
	}
	isTrusted := func(a netip.Addr) bool {
		return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	if !isTrusted(ip) {
		return ip
	}
	entries := strings.Split(strings.Join(forwarded, ","), ",")
	for _, entry := range slices.Backward(entries) {
		next, err := netip.ParseAddr(strings.TrimSpace(entry))
		if err != nil {
			// The part left of a wrong entry cannot be trusted.
			break
		}
		ip = plain(next)
		if !isTrusted(ip) {
			break
		}
	}
	return ip
}

// plain removes the IPv4-in-IPv6 form and the zone.
func plain(a netip.Addr) netip.Addr {
	return a.Unmap().WithZone("")
}
