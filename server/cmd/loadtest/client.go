// The clients of the server.

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
)

// transport keeps the connections open, so that a high rate needs no new ones.
var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns, t.MaxIdleConnsPerHost = 0, 4096
	return t
}()

var web = &http.Client{Transport: transport}

// user is one signed-in user of the admin pages.
type user struct {
	// base is the address of the server.
	base       string
	tenant     string
	deployment bool

	mu     sync.Mutex
	cookie string
}

func (u *user) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	u.mu.Lock()
	cookie := u.cookie
	u.mu.Unlock()
	if cookie != "" {
		r.Header.Set("Cookie", cookie)
	}
	if u.tenant != "" {
		r.Header.Set("Cmsy-Tenant", u.tenant)
	}
	if u.deployment {
		r.Header.Set("Cmsy-Actor", "deployment")
	}
	res, err := transport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	for _, c := range res.Cookies() {
		if c.Value != "" {
			u.mu.Lock()
			u.cookie = c.Name + "=" + c.Value
			u.mu.Unlock()
		}
	}
	return res, nil
}

func (u *user) rpc() *connect.Client {
	return connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: u}, u.base+"/rpc",
		connecthttp.WithReadMaxBytes(32<<20)))
}

func (u *user) entries() cmsyv1connect.EntryServiceClient {
	return cmsyv1connect.NewEntryServiceClient(u.rpc())
}

// get reads an address of the content API and throws the answer away. status is
// the wanted status, and also 304 is right with an ETag.
func get(ctx context.Context, address, etag string) (header http.Header, size int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := web.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = res.Body.Close() }()
	size, err = io.Copy(io.Discard, res.Body)
	if err == nil && res.StatusCode != http.StatusOK && (etag == "" || res.StatusCode != http.StatusNotModified) {
		err = fmt.Errorf("status %d", res.StatusCode)
	}
	return res.Header, size, err
}
