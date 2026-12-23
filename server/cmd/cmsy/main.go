// Command cmsy is the server of the cmsy CMS.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/dusansimic/cmsy/server/internal/config"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/server"
	"github.com/dusansimic/cmsy/server/internal/users"
)

// version is set at build time with -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `Usage: cmsy [command]

Commands:
  serve                 run the server (default)
  migrate               apply the database migrations and stop
  admin reset-password  print a password reset link for the deployment admin
  version               print the version
  healthcheck           ask the running server for /healthz
`

func main() {
	flag.Usage = func() { _, _ = io.WriteString(flag.CommandLine.Output(), usage) }
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, flag.Args(), os.Getenv, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cmsy:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	if command == "admin" && len(args) > 0 {
		command, args = command+" "+args[0], args[1:]
	}
	if len(args) > 0 {
		return fmt.Errorf("unexpected argument %q\n%s", args[0], usage)
	}

	switch command {
	case "serve":
		return serve(ctx, getenv)
	case "migrate":
		return migrate(ctx, getenv)
	case "admin reset-password":
		return resetPassword(ctx, getenv, stdout)
	case "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	case "healthcheck":
		return healthcheck(ctx, getenv)
	default:
		return fmt.Errorf("unknown command %q\n%s", command, usage)
	}
}

func serve(ctx context.Context, getenv func(string) string) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "starting cmsy", "version", version)
	srv, err := server.New(ctx, cfg, version)
	if err != nil {
		return err
	}
	defer srv.Close()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Listen)
	if err != nil {
		return err
	}
	return srv.Serve(ctx, listener)
}

func migrate(ctx context.Context, getenv func(string) string) error {
	databaseURL, err := config.LoadDatabaseURL(getenv)
	if err != nil {
		return err
	}
	database, err := db.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := database.Migrate(ctx); err != nil {
		return err
	}
	// The server also starts with an offline tenant, but a deploy script must
	// see the problem.
	return database.CheckTenants(ctx)
}

// resetPassword is the recovery for a deployment admin who lost the password.
func resetPassword(ctx context.Context, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.LoadAdmin(getenv)
	if err != nil {
		return err
	}
	database, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer database.Close()
	link, err := users.NewAdminResetLink(ctx, database, cfg.PublicURL)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "Open this link in 24 hours to set a new password:\n%s\n", link)
	return err
}

// healthURL builds the local address of /healthz from CMSY_LISTEN.
func healthURL(listen string) (string, error) {
	if listen == "" {
		listen = config.DefaultListen
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", errors.New("CMSY_LISTEN must be host:port or :port")
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func healthcheck(ctx context.Context, getenv func(string) string) (err error) {
	url, err := healthURL(getenv("CMSY_LISTEN"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: status %d", res.StatusCode)
	}
	return nil
}
