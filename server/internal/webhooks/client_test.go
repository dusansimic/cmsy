package webhooks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The test values of the official libraries of Standard Webhooks.
func TestSignPublishedValues(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString("MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw")
	if err != nil {
		t.Fatal(err)
	}
	got := sign(key, "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; got != want {
		t.Errorf("signature %s, want %s", got, want)
	}
	if text := secretText(key); text != "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw" {
		t.Errorf("secret %s", text)
	}
	if a, b := newSecret(), newSecret(); len(a) != secretSize || string(a) == string(b) {
		t.Error("the secrets are not random keys of the right size")
	}
}

func testSender(allowPrivate bool, resolver *net.Resolver) sender {
	return sender{client: &http.Client{
		Transport: newTransport(allowPrivate, resolver), CheckRedirect: noRedirects,
	}}
}

func TestPost(t *testing.T) {
	var (
		got         *http.Request
		body        string
		connections atomic.Int64
		redirected  atomic.Bool
	)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Store(true)
	}))
	defer target.Close()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got, body = r, string(read)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, target.URL, http.StatusFound)
		case "/busy":
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/error":
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(http.StatusInternalServerError)
		case "/large":
			w.WriteHeader(http.StatusOK)
			chunk := []byte(strings.Repeat("x", 32<<10))
			for {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	// A proxy of the environment would get the request.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	s := testSender(true, nil)
	keys := [][]byte{newSecret(), newSecret()}
	m := message{url: srv.URL + "/hook?key=secret", id: "the-id", body: []byte(`{"a":1}`), keys: keys}
	before := time.Now().Unix()
	res := s.post(t.Context(), m)
	if res.problem != problemNone || res.status != http.StatusNoContent {
		t.Fatalf("result %+v", res)
	}
	timestamp, err := strconv.ParseInt(got.Header.Get("Webhook-Timestamp"), 10, 64)
	if err != nil || timestamp < before || timestamp > time.Now().Unix() {
		t.Errorf("timestamp %d, %v", timestamp, err)
	}
	want := sign(keys[0], m.id, timestamp, m.body) + " " + sign(keys[1], m.id, timestamp, m.body)
	for name, value := range map[string]string{
		"Webhook-Id": "the-id", "Webhook-Signature": want, "Content-Type": "application/json",
		"User-Agent": "cmsy-webhooks", "Accept-Encoding": "",
	} {
		if got.Header.Get(name) != value {
			t.Errorf("header %s = %q, want %q", name, got.Header.Get(name), value)
		}
	}
	if got.Method != http.MethodPost || body != `{"a":1}` || got.URL.RawQuery != "key=secret" {
		t.Errorf("%s %s %q", got.Method, got.URL, body)
	}

	for path, want := range map[string]result{
		"/redirect": {problem: problemStatus, status: http.StatusFound},
		"/busy":     {problem: problemStatus, status: http.StatusTooManyRequests, retryAfter: 2 * time.Hour},
		"/error":    {problem: problemStatus, status: http.StatusInternalServerError},
		"/large":    {status: http.StatusOK},
	} {
		m.url = srv.URL + path
		res := s.post(t.Context(), m)
		res.duration = 0
		if res != want {
			t.Errorf("%s: %+v, want %+v", path, res, want)
		}
	}
	if redirected.Load() {
		t.Error("the redirect was followed")
	}
	if n := connections.Load(); n != 5 {
		t.Errorf("%d connections for 5 requests", n)
	}

	m.url = "http://127.0.0.1:1/"
	if res := s.post(t.Context(), m); res.problem != problemConnection || res.status != 0 {
		t.Errorf("no server: %+v", res)
	}
}

func TestPostTLS(t *testing.T) {
	var version atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		version.Store(int64(r.ProtoMajor))
	}))
	srv.EnableHTTP2 = true
	srv.Config.ErrorLog = nil
	srv.StartTLS()
	defer srv.Close()
	m := message{url: srv.URL, id: "id", body: []byte("{}"), keys: [][]byte{newSecret()}}

	if res := testSender(true, nil).post(t.Context(), m); res.problem != problemTLS {
		t.Errorf("unknown certificate: %+v", res)
	}
	s := testSender(true, nil)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	transport, ok := s.client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("no transport")
	}
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	if res := s.post(t.Context(), m); res.problem != problemNone || version.Load() != 2 {
		t.Errorf("result %+v, HTTP/%d", res, version.Load())
	}
}

// A private address is refused after the lookup, so no request arrives.
func TestPostRefusesPrivateAddresses(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	resolver := fakeDNS(t, map[string]string{"private.example.": "127.0.0.1", "lan.example.": "192.168.1.1"})
	s := testSender(false, resolver)
	m := message{id: "id", body: []byte("{}"), keys: [][]byte{newSecret()}}
	for _, host := range []string{
		"127.0.0.1", "[::1]", "[::ffff:127.0.0.1]", "private.example", "lan.example", "localhost", "0.0.0.0", "[::]",
	} {
		m.url = "http://" + host + ":" + port
		if res := s.post(t.Context(), m); res.problem != problemAddress || res.status != 0 {
			t.Errorf("%s: %+v", host, res)
		}
	}
	// These forms pass no check of a new address, and they must not work here
	// either: the resolver refuses them, or the dialer does.
	system := testSender(false, nil)
	for _, host := range []string{"2130706433", "0x7f000001", "0177.0.0.1", "127.1", "１２７.0.0.1"} {
		m.url = "http://" + host + ":" + port
		if res := system.post(t.Context(), m); res.problem == problemNone || res.status != 0 {
			t.Errorf("%s: %+v", host, res)
		}
	}
	m.url = "http://missing.example:" + port
	if res := s.post(t.Context(), m); res.problem != problemName {
		t.Errorf("unknown name: %+v", res)
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests arrived", n)
	}
	// With the setting, the same name works.
	m.url = "http://private.example:" + port
	if res := testSender(true, resolver).post(t.Context(), m); res.problem != problemNone || requests.Load() != 1 {
		t.Errorf("private addresses allowed: %+v", res)
	}
}

// A receiver that does not answer costs 15 seconds, not more.
func TestPostTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			// It reads the request and never answers.
			_, _ = io.Copy(io.Discard, server)
		}()
		s := sender{client: &http.Client{Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext:       func(context.Context, string, string) (net.Conn, error) { return client, nil },
		}}}
		res := s.post(t.Context(), message{url: "http://receiver.example/", id: "id", body: []byte("{}")})
		if res.problem != problemTimeout || res.duration != requestTime {
			t.Errorf("result %+v", res)
		}
		<-done
	})
}

func TestProblemOf(t *testing.T) {
	ctx := t.Context()
	for want, err := range map[string]error{
		problemAddress:    &net.OpError{Op: "dial", Err: errRefused},
		problemName:       &net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}},
		problemConnection: errors.New("connection reset"),
	} {
		if got := problemOf(ctx, err, false); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}

func TestNextDelay(t *testing.T) {
	want := []time.Duration{
		5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour,
		5 * time.Hour, 10 * time.Hour, 14 * time.Hour, 20 * time.Hour,
	}
	if maxAttempts != 9 {
		t.Errorf("%d attempts", maxAttempts)
	}
	for i, base := range want {
		for range 200 {
			if got := nextDelay(i+1, 0); got < base || got > base+base/10 {
				t.Fatalf("after attempt %d: %v, want %v", i+1, got, base)
			}
		}
	}
	if got := nextDelay(1, time.Hour); got != time.Hour {
		t.Errorf("Retry-After of an hour: %v", got)
	}
	if got := nextDelay(1, 100*time.Hour); got != 24*time.Hour {
		t.Errorf("a very long Retry-After: %v", got)
	}
	// A shorter wish does not make the wait shorter.
	if got := nextDelay(4, time.Second); got < 2*time.Hour {
		t.Errorf("a short Retry-After: %v", got)
	}
}

func TestRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		date := now.Add(time.Hour).UTC().Format(http.TimeFormat)
		for header, want := range map[string]time.Duration{
			"":                      0,
			"120":                   2 * time.Minute,
			"-5":                    0,
			"99999999999999999":     24 * time.Hour,
			"999999999999999999999": 0,
			"soon":                  0,
			date:                    time.Hour,
		} {
			if got := retryAfter(header, now); got != want {
				t.Errorf("%q: %v, want %v", header, got, want)
			}
		}
		time.Sleep(2 * time.Hour)
		if got := retryAfter(date, time.Now()); got != 0 {
			t.Errorf("a date in the past: %v", got)
		}
	})
}
