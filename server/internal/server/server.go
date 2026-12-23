// Package server is the HTTP server of cmsy.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/dusansimic/cmsy/server/internal/config"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/secret"
	"github.com/dusansimic/cmsy/server/internal/storage"
	"github.com/dusansimic/cmsy/server/internal/users"
	"github.com/dusansimic/cmsy/server/internal/webui"
)

// shutdownTimeout is shorter than the 10 seconds that Docker waits.
const shutdownTimeout = 8 * time.Second

// Server holds the connections and the HTTP handler.
type Server struct {
	db      *db.DB
	handler http.Handler
}

// New connects to Postgres and S3, runs the migrations and builds the handler.
// Call Close when the server is not needed.
func New(ctx context.Context, cfg config.Config, version string) (*Server, error) {
	web, err := webui.Dist()
	if err != nil {
		return nil, err
	}
	secrets, err := secret.New(cfg.SecretKey, users.SecretPurpose)
	if err != nil {
		return nil, err
	}
	database, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	s := &Server{db: database}
	if err := database.Migrate(ctx); err != nil {
		s.Close()
		return nil, err
	}
	store, err := storage.Open(ctx, cfg.S3)
	if err != nil {
		s.Close()
		return nil, err
	}
	if err := logSetupLink(ctx, database, cfg.PublicURL); err != nil {
		s.Close()
		return nil, err
	}
	s.handler, err = newHandler(handlerConfig{
		version:   version,
		publicURL: cfg.PublicURL,
		web:       web,
		db:        database,
		secrets:   secrets,
		// The address of the client comes from these proxies.
		trustedProxies: cfg.TrustedProxies,
		checks: map[string]check{
			"postgres": database.Ping,
			"s3":       store.Check,
		},
	})
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// logSetupLink writes the setup link to the log while there is no deployment
// admin. It is the only secret that cmsy logs, and only the person who reads
// the log can make the first account.
func logSetupLink(ctx context.Context, database *db.DB, publicURL *url.URL) error {
	link, err := users.NewSetupLink(ctx, database, publicURL)
	if err != nil || link == "" {
		return err
	}
	slog.WarnContext(ctx, "setup is needed: open this link to make the deployment admin", "link", link)
	return nil
}

// Close releases the connections.
func (s *Server) Close() {
	s.db.Close()
}

// Serve handles requests on the listener until ctx is done. Then it lets the
// running requests finish.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	slog.InfoContext(ctx, "listening", "address", listener.Addr().String())

	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("shutdown: %w", err), srv.Close())
	}
	return nil
}
