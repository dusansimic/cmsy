//go:build integration

package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/dusansimic/cmsy/server/internal/config"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func testConfig(databaseURL string, s3 config.S3) config.Config {
	return config.Config{
		DatabaseURL: databaseURL,
		PublicURL:   &url.URL{Scheme: "http", Host: "cms.example.com"},
		SecretKey:   []byte("0123456789abcdef0123456789abcdef"),
		S3:          s3,
		MaxUpload:   20_000_000,
	}
}

// serve runs the server on a random port and returns its address.
func serve(t *testing.T, s *Server) string {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
		s.Close()
	})
	return "http://" + listener.Addr().String()
}

func ready(t *testing.T, address string) (int, readyResponse) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out readyResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return res.StatusCode, out
}

func TestTwoServersStartAtOnce(t *testing.T) {
	cfg := testConfig(testenv.EmptyDatabase(t), testenv.VersityGW(t))

	var (
		wg      sync.WaitGroup
		servers [2]*Server
		errs    [2]error
	)
	for i := range servers {
		wg.Go(func() { servers[i], errs[i] = New(t.Context(), cfg, "test") })
	}
	wg.Wait()

	for i, s := range servers {
		if errs[i] != nil {
			t.Fatalf("server %d: %v", i, errs[i])
		}
		if status, body := ready(t, serve(t, s)); status != http.StatusOK {
			t.Errorf("server %d: readyz = %d %+v", i, status, body)
		}
	}
}

func TestGetInfoOverHTTP(t *testing.T) {
	s, err := New(t.Context(), testConfig(testenv.Database(t), testenv.VersityGW(t)), "9.8.7")
	if err != nil {
		t.Fatal(err)
	}
	address := serve(t, s)

	client := cmsyv1connect.NewSystemServiceClient(
		connect.NewClient(connecthttp.NewTransport(http.DefaultClient, address+"/rpc")))
	res, err := client.GetInfo(t.Context(), &cmsyv1.GetInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetVersion() != "9.8.7" {
		t.Errorf("version = %q", res.GetVersion())
	}
}

func TestReadyz(t *testing.T) {
	cfg := testConfig(testenv.Database(t), testenv.VersityGW(t))
	s, err := New(t.Context(), cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	address := serve(t, s)

	check := func(step string, wantStatus int, wantPostgres, wantS3 string) {
		t.Helper()
		status, body := ready(t, address)
		if status != wantStatus || body.Checks["postgres"] != wantPostgres || body.Checks["s3"] != wantS3 {
			t.Errorf("%s: readyz = %d %+v", step, status, body)
		}
	}
	check("start", http.StatusOK, "ok", "ok")

	client, err := minio.New(cfg.S3.Endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(cfg.S3.AccessKey, cfg.S3.SecretKey, ""),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveBucket(t.Context(), cfg.S3.Bucket); err != nil {
		t.Fatal(err)
	}
	check("without the bucket", http.StatusServiceUnavailable, "ok", "failed")

	testenv.DropDatabase(t, cfg.DatabaseURL)
	check("without the database", http.StatusServiceUnavailable, "failed", "failed")
}
