package api

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"
)

func TestBudget(t *testing.T) {
	ctx := t.Context()
	b := newBudget(8 * holdStep)
	b.wait = 10 * time.Millisecond
	full := func(h *hold, n int64) bool {
		err := h.resize(ctx, n)
		var p *problem
		if err != nil && (!errors.As(err, &p) || p.Status != http.StatusServiceUnavailable) {
			t.Fatalf("resize: %v", err)
		}
		return err != nil
	}
	one := uuid.New()
	first, second := b.hold(one), b.hold(one)
	// One tenant has at most half, also for an answer that wants more.
	if full(first, 100*holdStep) || first.size != 4*holdStep {
		t.Fatalf("the first answer has %d", first.size)
	}
	if !full(second, 1) {
		t.Error("a tenant got more than half")
	}
	other, last := b.hold(uuid.New()), b.hold(uuid.New())
	if full(other, 4*holdStep) {
		t.Error("another tenant got no room")
	}
	if !full(last, 1) {
		t.Error("all answers together got more than the whole")
	}
	// A smaller answer gives room back.
	if full(first, holdStep) || full(second, 3*holdStep) || full(last, 0) {
		t.Error("the room did not come back")
	}
	for _, h := range []*hold{first, second, other, last, first, nil} {
		h.release()
	}
	if full(b.hold(one), 4*holdStep) {
		t.Error("the room is not free after all releases")
	}
}

func TestSendTimeLimit(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 32<<20)
	sent := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent <- send(w, body, 200*time.Millisecond, 20*time.Millisecond)
	}))
	defer srv.Close()

	// A client that reads gets all of the body.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if err != nil || n != int64(len(body)) {
		t.Fatalf("read %d bytes: %v", n, err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}

	// A client that does not read is cut off.
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-sent:
		if err == nil {
			t.Error("the whole body went to a client that does not read")
		}
	case <-time.After(20 * time.Second):
		t.Error("the server waits for a client that does not read")
	}
}
