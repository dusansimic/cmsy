// The request of one attempt.

package webhooks

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// requestTime is for all of one request, also the lookup and the answer.
	requestTime = 15 * time.Second
	// maxAnswer is how much of the answer is read. Nothing of it is kept.
	maxAnswer = 64 << 10
	userAgent = "cmsy-webhooks"
)

// The values of the column "problem".
const (
	problemNone       = ""
	problemStatus     = "status"
	problemTimeout    = "timeout"
	problemName       = "name"
	problemAddress    = "address"
	problemTLS        = "tls"
	problemConnection = "connection"
	problemOff        = "webhook_off"
	problemSecret     = "secret"
)

// newTransport makes the connections of the requests. It uses no proxy of the
// environment, and a new connection for each request. resolver can be nil.
func newTransport(allowPrivate bool, resolver *net.Resolver) *http.Transport {
	dialer := &net.Dialer{Resolver: resolver}
	if !allowPrivate {
		dialer.ControlContext = checkDialed
	}
	return &http.Transport{
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:      true,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxAnswer,
	}
}

// noRedirects makes a redirect the answer, so it is not followed.
func noRedirects(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// sender posts the requests.
type sender struct{ client *http.Client }

// message is one request.
type message struct {
	url, id string
	body    []byte
	// keys are the signing secrets that are valid now.
	keys [][]byte
}

// result is what happened with one attempt.
type result struct {
	problem string
	// status is 0 without an answer.
	status     int
	retryAfter time.Duration
	duration   time.Duration
}

// post sends the message one time. It returns no error: an error of the client
// has the address.
func (s sender) post(ctx context.Context, m message) (out result) {
	start := time.Now()
	defer func() { out.duration = time.Since(start) }()
	ctx, cancel := context.WithTimeout(ctx, requestTime)
	defer cancel()

	var badTLS atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) { badTLS.Store(err != nil) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(m.body))
	if err != nil {
		return result{problem: problemConnection}
	}
	timestamp := start.Unix()
	signatures := make([]string, len(m.keys))
	for i, key := range m.keys {
		signatures[i] = sign(key, m.id, timestamp, m.body)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Webhook-Id", m.id)
	req.Header.Set("Webhook-Timestamp", strconv.FormatInt(timestamp, 10))
	req.Header.Set("Webhook-Signature", strings.Join(signatures, " "))

	res, err := s.client.Do(req)
	if err != nil {
		return result{problem: problemOf(ctx, err, badTLS.Load())}
	}
	// The status counts, also if the rest of the answer does not come.
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxAnswer))
	_ = res.Body.Close()

	out = result{status: res.StatusCode}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		out.problem = problemStatus
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		out.retryAfter = retryAfter(res.Header.Get("Retry-After"), time.Now())
	}
	return out
}

// problemOf sorts an error of a request. The admin sees only this value, never
// an address or a text of the error.
func problemOf(ctx context.Context, err error, badTLS bool) string {
	var (
		dns     *net.DNSError
		network net.Error
	)
	switch {
	case errors.Is(err, errRefused):
		return problemAddress
	case errors.As(err, &dns):
		return problemName
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return problemTimeout
	case badTLS:
		return problemTLS
	default:
		return problemConnection
	}
}
