package webhooks

import (
	"net"
	"net/netip"
	"testing"
)

func TestPublic(t *testing.T) {
	refused := []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.100.100.200", "100.127.255.254",
		"127.0.0.1", "127.1.2.3", "169.254.0.1", "169.254.169.254", "172.16.0.1", "172.31.255.255",
		"192.0.0.1", "192.0.0.192", "192.0.2.1", "192.88.99.1", "192.168.1.1", "198.18.0.1", "198.19.255.255",
		"198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.250", "240.0.0.1", "255.255.255.255",
		"168.63.129.16",
		"::", "::1", "::ffff:127.0.0.1", "::ffff:8.8.8.8", "::127.0.0.1", "64:ff9b::7f00:1", "64:ff9b::808:808",
		"64:ff9b:1::1", "100::1", "2001::1", "2001:0:4136:e378::1", "2001:2::1", "2001:10::1", "2001:20::1",
		"2001:db8::1", "2002:7f00:1::1", "2002:808:808::1", "3fff::1", "5f00::1", "fc00::1", "fd12:3456::1",
		"fe80::1", "fec0::1", "ff02::1", "fe80::1%eth0", "2606:4700::1%eth0",
	}
	for _, text := range refused {
		if public(netip.MustParseAddr(text)) {
			t.Errorf("%s is public", text)
		}
	}
	allowed := []string{
		"1.1.1.1", "8.8.8.8", "93.184.215.14", "100.63.255.255", "100.128.0.1", "172.15.255.255", "172.32.0.1",
		"192.0.1.1", "192.167.255.255", "198.17.255.255", "198.20.0.1", "223.255.255.254",
		"2606:4700:4700::1111", "2a00:1450:4001:80b::200e", "2001:200::1", "2620:4f:8000::1",
	}
	for _, text := range allowed {
		if !public(netip.MustParseAddr(text)) {
			t.Errorf("%s is not public", text)
		}
	}
	if public(netip.Addr{}) {
		t.Error("no address is public")
	}
}

func TestCheckDialed(t *testing.T) {
	for address, ok := range map[string]bool{
		"8.8.8.8:443": true, "[2606:4700::1]:80": true, "127.0.0.1:80": false, "[::1]:80": false,
		"[::ffff:10.0.0.1]:80": false, "[fe80::1%lo]:80": false, "not an address": false,
	} {
		if err := checkDialed(t.Context(), "tcp", address, nil); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestParseAddress(t *testing.T) {
	good := []string{
		"https://example.com", "http://example.com:8080/hook?key=secret", "https://192.0.2.1/",
		"https://[2606:4700::1]:443/x", "https://1.example.com/", "https://example.com./",
		"https://bücher.example/", "http://beef/",
	}
	for _, text := range good {
		if _, err := parseAddress(text); err != nil {
			t.Errorf("%s: %v", text, err)
		}
	}
	bad := []string{
		"", "example.com", "ftp://example.com", "https://", "https:example.com", "https://:80/",
		"https://user@example.com/", "https://user:password@example.com/", "https://@example.com/",
		"https://example.com:0/", "https://example.com:65536/", "https://example.com:x/",
		"https://[fe80::1%25eth0]/", "https://[zz::1]/",
		// Strange forms of 127.0.0.1 and of other addresses.
		"http://2130706433/", "http://0x7f000001/", "http://0X7F000001/", "http://017700000001/",
		"http://0177.0.0.1/", "http://0x7f.0.0.1/", "http://127.1/", "http://127.0.1/", "http://127.0.0.1./",
		"http://127.000.000.001/", "http://0/", "http://0x/", "http://example.123/",
	}
	for _, text := range bad {
		if _, err := parseAddress(text); err == nil {
			t.Errorf("%s was accepted", text)
		}
	}
}

func TestCheckPublic(t *testing.T) {
	resolver := fakeDNS(t, map[string]string{
		"private.example.": "10.1.2.3", "public.example.": "93.184.215.14", "metadata.example.": "169.254.169.254",
	})
	for address, ok := range map[string]bool{
		"https://public.example/":    true,
		"https://93.184.215.14/":     true,
		"https://unknown.example/":   true,
		"https://private.example/":   false,
		"https://metadata.example/":  false,
		"https://127.0.0.1/":         false,
		"https://[::1]/":             false,
		"https://[::ffff:8.8.8.8]/":  false,
		"https://localhost/":         false,
		"https://LocalHost./":        false,
		"https://hook.localhost:80/": false,
	} {
		u, err := parseAddress(address)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkPublic(t.Context(), resolver, u); (err == nil) != ok {
			t.Errorf("%s: %v", address, err)
		}
	}
	// The resolver of the system reads the names of /etc/hosts.
	u, err := parseAddress("http://[::]/")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPublic(t.Context(), net.DefaultResolver, u); err == nil {
		t.Error(":: was accepted")
	}
}
