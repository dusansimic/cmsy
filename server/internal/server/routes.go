package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/dusansimic/cmsy/server/internal/api"
	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1/cmsyv1connect"
	"github.com/dusansimic/cmsy/server/internal/media"
	"github.com/dusansimic/cmsy/server/internal/schema"
	"github.com/dusansimic/cmsy/server/internal/secret"
	"github.com/dusansimic/cmsy/server/internal/tenants"
	"github.com/dusansimic/cmsy/server/internal/users"
	"github.com/dusansimic/cmsy/server/internal/webhooks"
	"github.com/dusansimic/cmsy/server/internal/webui"
)

const (
	checkTimeout = 2 * time.Second
	// maxMessageBytes is the largest RPC message that a client can send.
	maxMessageBytes = 1 << 20
	// maxEntryMessageBytes is for the entries, which can have long texts in many
	// languages. All these methods need a session, which the server checks
	// before it reads the message.
	maxEntryMessageBytes = 4 << 20
)

type check func(context.Context) error

type handlerConfig struct {
	version   string
	publicURL *url.URL
	web       fs.FS
	checks    map[string]check
	// db can be nil in tests that call no method which needs it.
	db             *db.DB
	trustedProxies []netip.Prefix
	// secrets can be nil in tests that use no login provider.
	secrets *secret.Box
	// auth and media can be nil in tests, which then use no database.
	auth  *auth.Auth
	media *media.Library
	// webhooks can be nil in tests that call no method of them.
	webhooks *webhooks.Webhooks
}

// newRPCServer registers all RPC services. It also returns the handler of the
// return from a login provider, which is not an RPC.
func newRPCServer(cfg handlerConfig) (*connect.Server, http.Handler) {
	authz := cfg.auth
	if authz == nil {
		authz = auth.New(cfg.db, cfg.publicURL, cfg.trustedProxies)
	}
	library := cfg.media
	if library == nil {
		library = media.New(cfg.db, nil, authz, 0)
	}
	hooks := cfg.webhooks
	if hooks == nil {
		hooks = webhooks.New(cfg.db, nil, false)
	}
	rpc := connect.NewServer(authz.Interceptor, validateRequests)
	cmsyv1connect.RegisterSystemServiceHandler(rpc, systemService{version: cfg.version})
	callback := users.Register(rpc, cfg.db, authz, cfg.publicURL, cfg.secrets, library.MaxUpload())
	tenants.Register(rpc, cfg.db)
	schema.Register(rpc, cfg.db)
	entries := content.Register(rpc, cfg.db)
	library.Register(rpc, entries)
	hooks.Register(rpc)
	api.Register(rpc, cfg.db, cfg.publicURL)
	return rpc, callback
}

func newHandler(cfg handlerConfig) (http.Handler, error) {
	rpcMux := http.NewServeMux()
	rpc, callback := newRPCServer(cfg)
	connecthttp.Mount(rpcMux, rpc, connecthttp.WithReadMaxBytes(maxMessageBytes),
		connecthttp.WithConditionalOptions(func(spec connect.Spec) []connecthttp.Option {
			if strings.HasPrefix(spec.Procedure, "/"+cmsyv1connect.EntryServiceName+"/") {
				return []connecthttp.Option{connecthttp.WithReadMaxBytes(maxEntryMessageBytes)}
			}
			return nil
		}))

	mux := http.NewServeMux()
	if cfg.media != nil {
		cfg.media.Routes(mux)
	}
	mux.Handle("/rpc/", noStore(http.StripPrefix("/rpc", rpcMux)))
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/api/v1/", api.NewHandler(cfg.db, cfg.publicURL))
	mux.Handle(users.CallbackRoute, noStore(callback))
	mux.HandleFunc("GET /healthz", handleHealth)
	mux.Handle("GET /readyz", readiness(cfg.checks))
	mux.Handle("/", webui.Handler(cfg.web))

	// Behind a reverse proxy the Host header can differ from the public address.
	protection := http.NewCrossOriginProtection()
	if err := protection.AddTrustedOrigin(cfg.publicURL.Scheme + "://" + cfg.publicURL.Host); err != nil {
		return nil, err
	}
	https := cfg.publicURL.Scheme == "https"
	return logRequests(securityHeaders(protection.Handler(mux), https)), nil
}

type systemService struct{ version string }

func (s systemService) GetInfo(context.Context, *cmsyv1.GetInfoRequest) (*cmsyv1.GetInfoResponse, error) {
	return &cmsyv1.GetInfoResponse{Version: s.version}, nil
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

type readyResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

// readiness runs all checks at the same time. The errors go only to the log,
// because they can show internal addresses.
func readiness(checks map[string]check) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), checkTimeout)
		defer cancel()

		res := readyResponse{Status: "ok", Checks: make(map[string]string, len(checks))}
		status := http.StatusOK
		var (
			wg sync.WaitGroup
			mu sync.Mutex
		)
		for name, run := range checks {
			wg.Go(func() {
				err := run(ctx)
				mu.Lock()
				defer mu.Unlock()
				res.Checks[name] = "ok"
				if err != nil {
					slog.WarnContext(ctx, "readiness check failed", "check", name, "error", err)
					res.Checks[name] = "failed"
					res.Status = "unavailable"
					status = http.StatusServiceUnavailable
				}
			})
		}
		wg.Wait()
		writeJSON(w, r, status, res)
	})
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.DebugContext(r.Context(), "write response", "error", err)
	}
}
