package auth

import (
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	tests := map[string]struct {
		peer      string
		forwarded []string
		want      string
	}{
		"direct":                  {"192.0.2.1:5000", nil, "192.0.2.1"},
		"not a trusted peer":      {"192.0.2.1:5000", []string{"198.51.100.1"}, "192.0.2.1"},
		"behind one proxy":        {"10.0.0.1:5000", []string{"198.51.100.1"}, "198.51.100.1"},
		"behind two proxies":      {"10.0.0.1:5000", []string{"198.51.100.1, 10.0.0.2"}, "198.51.100.1"},
		"a forged left part":      {"10.0.0.1:5000", []string{"203.0.113.9, 198.51.100.1"}, "198.51.100.1"},
		"two header lines":        {"10.0.0.1:5000", []string{"203.0.113.9", "198.51.100.1"}, "198.51.100.1"},
		"only proxies":            {"10.0.0.1:5000", []string{"10.0.0.3, 10.0.0.2"}, "10.0.0.3"},
		"no header":               {"10.0.0.1:5000", nil, "10.0.0.1"},
		"a wrong entry":           {"10.0.0.1:5000", []string{"198.51.100.1, junk, 10.0.0.2"}, "10.0.0.2"},
		"IPv6 proxy":              {"[::1]:5000", []string{"2001:db8::1"}, "2001:db8::1"},
		"IPv4 in IPv6":            {"[::ffff:10.0.0.1]:5000", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
		"peer that is no address": {"pipe", []string{"198.51.100.1"}, "invalid IP"},
	}
	for name, tt := range tests {
		if got := ClientIP(tt.peer, tt.forwarded, trusted).String(); got != tt.want {
			t.Errorf("%s: %s, want %s", name, got, tt.want)
		}
	}
}
