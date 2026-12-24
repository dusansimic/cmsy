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

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/config"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/jobs"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/secret"
	"github.com/dusansimic/cmsy/server/internal/storage"
	"github.com/dusansimic/cmsy/server/internal/users"
	"github.com/dusansimic/cmsy/server/internal/webhooks"
	"github.com/dusansimic/cmsy/server/internal/webui"
)

// shutdownTimeout is shorter than the 10 seconds that Docker waits.
const shutdownTimeout = 8 * time.Second

// Server holds the connections and the HTTP handler.
type Server struct {
	db      *db.DB
	handler http.Handler
	// jobs are what the background jobs work with.
	jobs jobs.Deps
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
	hookSecrets, err := secret.New(cfg.SecretKey, webhooks.SecretPurpose)
	if err != nil {
		return nil, err
	}
	if err := media.CheckTools(ctx); err != nil {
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
	warnLostSecrets(ctx, database, secrets, hookSecrets)
	authz := auth.New(database, cfg.PublicURL, cfg.TrustedProxies)
	library := media.New(database, store, authz, cfg.MaxUpload)
	hooks := webhooks.New(database, hookSecrets, cfg.WebhookAllowPrivate)
	s.jobs = jobs.Deps{DB: database, Storage: store, Media: library, Webhooks: hooks}
	s.handler, err = newHandler(handlerConfig{
		version:   version,
		publicURL: cfg.PublicURL,
		web:       web,
		db:        database,
		secrets:   secrets,
		auth:      authz,
		media:     library,
		webhooks:  hooks,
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

// warnLostSecrets tells in the log if CMSY_SECRET_KEY does not decrypt the
// stored secrets. cmsy starts: only the login providers and webhooks with these
// secrets do not work. The log has only their number.
func warnLostSecrets(ctx context.Context, database *db.DB, providerSecrets, hookSecrets *secret.Box) {
	var providers, hooks int
	err := database.InDeployment(ctx, func(tx pgx.Tx) error {
		q := platformdb.New(tx)
		storedProviders, err := q.ListProviderSecrets(ctx)
		if err != nil {
			return err
		}
		for _, row := range storedProviders {
			if _, err := providerSecrets.Open(row.TenantID, row.ClientSecret); err != nil {
				providers++
			}
		}
		storedHooks, err := q.ListWebhookSecrets(ctx)
		if err != nil {
			return err
		}
		for _, row := range storedHooks {
			if _, err := hookSecrets.Open(row.TenantID, row.Secret); err != nil {
				hooks++
			}
		}
		return nil
	})
	switch {
	case err != nil:
		slog.WarnContext(ctx, "cannot check the stored secrets", "error", err)
	case providers+hooks > 0:
		slog.WarnContext(ctx, "CMSY_SECRET_KEY does not decrypt stored secrets. Check that it is the key of this "+
			"installation. Else enter the client secrets again and make new webhook secrets",
			"login_providers", providers, "webhooks", hooks)
	}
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
	runner, err := jobs.Start(ctx, s.jobs)
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	slog.InfoContext(ctx, "listening", "address", listener.Addr().String())

	select {
	case err := <-failed:
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		runner.Stop(stopCtx)
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	// The jobs stop while the requests finish.
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		runner.Stop(shutdownCtx)
	}()
	defer func() { <-stopped }()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return errors.Join(fmt.Errorf("shutdown: %w", err), srv.Close())
	}
	return nil
}
