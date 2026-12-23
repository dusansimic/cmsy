// Command oidctest runs a fake OpenID Connect provider for tests by hand and in
// the browser. Everyone can log in as anyone. Do not use it for real accounts.
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/dusansimic/cmsy/server/internal/oidctest"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9999", "the address to listen on")
	clientID := flag.String("client-id", "cmsy-test", "the client ID")
	clientSecret := flag.String("client-secret", "cmsy-test-secret", "the client secret")
	flag.Parse()

	provider, err := oidctest.New(*clientID, *clientSecret)
	if err != nil {
		slog.Error("cannot start", "error", err)
		os.Exit(1)
	}
	server := &http.Server{Addr: *listen, Handler: provider, ReadHeaderTimeout: 10 * time.Second}
	slog.Info("fake login provider", "issuer", "http://"+*listen, "client_id", *clientID)
	if err := server.ListenAndServe(); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}
