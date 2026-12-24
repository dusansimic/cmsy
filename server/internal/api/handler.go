// Package api has the content API, which websites read, and the service for its
// tokens. The read path of the content is in package content: this package has
// the parameters, the output and HTTP.
//
// The base path is /api/v1/{tenant-slug}. The API only reads. A request without
// a token sees the published entries of public types. Cookies have no effect.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dusansimic/cmsy/server/internal/auth"
	"github.com/dusansimic/cmsy/server/internal/content"
	"github.com/dusansimic/cmsy/server/internal/db"
	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
)

const (
	basePath = "/api/v1/"

	cachePublic  = "public, s-maxage=60, stale-while-revalidate=300"
	cachePrivate = "private, no-cache"
	cacheSync    = "public, no-cache"
	cacheNone    = "no-store"

	// The time of the last use of a token is written at most this often.
	touchInterval = 5 * time.Minute
	touchTimeout  = 2 * time.Second

	allowedMethods = "GET, HEAD, OPTIONS"
)

// Handler serves the content API.
type Handler struct {
	db        *db.DB
	content   *content.Service
	publicURL *url.URL
	mux       *http.ServeMux
	budget    *budget

	mu sync.Mutex
	// touched is when the time of the last use of a token was written.
	touched map[uuid.UUID]time.Time
}

// NewHandler makes the handler of the paths under /api/v1/. database can be nil
// in tests that call no route.
func NewHandler(database *db.DB, publicURL *url.URL) *Handler {
	h := &Handler{
		db: database, content: content.NewService(database), publicURL: publicURL,
		mux: http.NewServeMux(), touched: map[uuid.UUID]time.Time{}, budget: newBudget(maxAnswers),
	}
	h.mux.Handle(basePath+"{tenant}/content/{type}", h.route(h.list))
	h.mux.Handle(basePath+"{tenant}/content/{type}/{id}", h.route(h.single))
	h.mux.Handle(basePath+"{tenant}/sync/{type}", h.route(h.sync))
	h.mux.Handle(basePath+"{tenant}/schema", h.route(h.schema))
	h.mux.Handle(basePath+"{tenant}/openapi.json", h.route(h.openAPI))
	h.mux.HandleFunc(basePath, func(w http.ResponseWriter, _ *http.Request) {
		cors(w.Header())
		writeProblem(w, notFound("There is no such address."))
	})
	return h
}

// ServeHTTP answers a request of the content API.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// cors lets every website read the API. Credentials are never allowed, so a
// browser sends no cookies.
func cors(h http.Header) {
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, Retry-After")
	h.Set("Vary", "Authorization")
}

// call is one request after the check of the token.
type call struct {
	request *http.Request
	tenant  db.Tenant
	site    *content.Site
	// kind is the kind of the token. It is empty without a token.
	kind  string
	types typeSet
	// baseURL is the address of the server, without a path.
	baseURL string
	// room is the room of the answer in the memory.
	room *hold
}

func (c *call) anonymous() bool { return c.kind == "" }

// reply is a successful answer.
type reply struct {
	body  []byte
	cache string
	// room is given back after the answer is sent.
	room *hold
}

// answer makes the reply of a value with at most limit bytes.
func (c *call) answer(ctx context.Context, value any, limit int) (reply, error) {
	body, err := encode(value, limit)
	if err != nil {
		return reply{}, err
	}
	return c.reply(ctx, body)
}

// reply makes the reply of an encoded body. The cache rules depend on the
// access.
func (c *call) reply(ctx context.Context, body []byte) (reply, error) {
	// The parts of the body are not needed any more.
	if err := c.room.resize(ctx, int64(len(body))); err != nil {
		return reply{}, err
	}
	cache := cachePublic
	if !c.anonymous() {
		cache = cachePrivate
	}
	return reply{body: append(body, '\n'), cache: cache}, nil
}

func (h *Handler) route(fn func(ctx context.Context, c *call) (reply, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		cors(header)
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		case http.MethodOptions:
			header.Set("Access-Control-Allow-Methods", allowedMethods)
			header.Set("Access-Control-Allow-Headers", "Authorization, If-None-Match")
			header.Set("Access-Control-Max-Age", "86400")
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			header.Set("Allow", allowedMethods)
			writeProblem(w, newProblem(http.StatusMethodNotAllowed, codeMethod, "The API only reads: use GET."))
			return
		}
		out, err := h.serve(r, fn)
		defer out.room.release()
		if err != nil {
			if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
				return
			}
			writeProblem(w, problemOf(r.Context(), err))
			return
		}
		writeReply(w, r, out)
	})
}

func writeProblem(w http.ResponseWriter, p *problem) {
	header := w.Header()
	header.Set("Content-Type", "application/problem+json")
	header.Set("Cache-Control", cacheNone)
	switch p.Code {
	case codeTokenRequired:
		header.Set("WWW-Authenticate", "Bearer")
	case codeInvalidToken:
		header.Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	case codePreviewRequired:
		header.Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
	case codeBusy:
		header.Set("Retry-After", "1")
	}
	// A problem always has a JSON form.
	body, _ := json.Marshal(p)
	header.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(p.Status)
	_, _ = w.Write(body) // The client went away.
}

// matches tells if a value of If-None-Match has the tag. The comparison is the
// weak one of RFC 9110.
func matches(header []string, tag string) bool {
	for _, value := range header {
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimPrefix(strings.TrimSpace(part), "W/")
			if part == tag || part == "*" {
				return true
			}
		}
	}
	return false
}

func writeReply(w http.ResponseWriter, r *http.Request, out reply) {
	sum := sha256.Sum256(out.body)
	tag := `"` + base64.RawURLEncoding.EncodeToString(sum[:18]) + `"`
	header := w.Header()
	header.Set("ETag", tag)
	header.Set("Cache-Control", out.cache)
	if matches(r.Header.Values("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	header.Set("Content-Type", "application/json")
	header.Set("Content-Length", strconv.Itoa(len(out.body)))
	if r.Method == http.MethodHead {
		return
	}
	if err := send(w, out.body, sendBase, sendPerMB); err != nil {
		slog.DebugContext(r.Context(), "write response", "error", err)
	}
}

// bearer reads the token of the request. It is empty without the header. Any
// other use of the header is an error.
func bearer(header http.Header) (string, error) {
	values := header.Values("Authorization")
	if len(values) == 0 {
		return "", nil
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if len(values) > 1 || !ok || !strings.EqualFold(scheme, "Bearer") || !hasTokenForm(token) {
		return "", invalidToken()
	}
	return token, nil
}

// pathValue gives a part of the path that Postgres can compare.
func pathValue(r *http.Request, name string) string {
	value := r.PathValue(name)
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return ""
	}
	return value
}

// serve runs fn in one transaction, after the check of the token. It writes
// nothing, so a slow client does not hold the transaction. The caller releases
// the room of the reply.
func (h *Handler) serve(r *http.Request, fn func(context.Context, *call) (reply, error)) (reply, error) {
	ctx := r.Context()
	token, err := bearer(r.Header)
	if err != nil {
		return reply{}, err
	}
	tenant, err := h.db.TenantBySlug(ctx, pathValue(r, "tenant"))
	if err != nil {
		return reply{}, err
	}
	if !tenant.Online {
		return reply{}, db.ErrTenantOffline
	}
	var (
		out  reply
		used *platformdb.FindAPITokenRow
		room = h.budget.hold(tenant.ID)
	)
	err = h.content.Read(ctx, tenant, func(site *content.Site) error {
		c := &call{
			request: r, tenant: tenant, site: site,
			baseURL: h.publicURL.Scheme + "://" + h.publicURL.Host, room: room,
		}
		if token != "" {
			row, err := platformdb.New(site.Tx()).FindAPIToken(ctx, platformdb.FindAPITokenParams{
				TenantID: tenant.ID, TokenHash: auth.HashToken(token),
			})
			if errors.Is(err, pgx.ErrNoRows) || err == nil && row.ExpiresAt != nil && !row.ExpiresAt.After(time.Now()) {
				return invalidToken()
			}
			if err != nil {
				return err
			}
			c.kind, used = row.Kind, &row
		}
		c.types = typeSet{types: site.Types(), anonymous: c.anonymous()}
		if err := room.resize(ctx, holdStep); err != nil {
			return err
		}
		out, err = fn(ctx, c)
		return err
	})
	if err != nil {
		room.release()
		out = reply{}
	} else {
		out.room = room
	}
	if used != nil {
		h.touch(ctx, tenant, *used)
	}
	return out, err
}

// touch writes the time of the last use of a token, at most one time in the
// interval. The request does not wait for it, and an error does not stop it.
func (h *Handler) touch(ctx context.Context, tenant db.Tenant, token platformdb.FindAPITokenRow) {
	now := time.Now()
	before := now.Add(-touchInterval)
	if token.LastUsedAt != nil && token.LastUsedAt.After(before) {
		return
	}
	h.mu.Lock()
	last, ok := h.touched[token.ID]
	if ok && last.After(before) {
		h.mu.Unlock()
		return
	}
	h.touched[token.ID] = now
	h.mu.Unlock()

	// The end of the request must not stop the write.
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, touchTimeout)
		defer cancel()
		err := h.db.InTenant(ctx, tenant, func(tx pgx.Tx) error {
			return platformdb.New(tx).TouchAPIToken(ctx, platformdb.TouchAPITokenParams{
				Now: now, TenantID: tenant.ID, ID: token.ID, Before: before,
			})
		})
		if err != nil {
			slog.DebugContext(ctx, "write the time of the last use of a token", "error", err)
		}
	}()
}
