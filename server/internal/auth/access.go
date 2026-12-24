// Package auth has passwords, one-time tokens, sessions, the rate limit and the
// access check of the RPC API.
package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"unicode/utf8"
	"uuid"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/dusansimic/cmsy/server/internal/db"
	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
	"github.com/dusansimic/cmsy/server/internal/rpcerr"
)

const (
	tenantHeader    = "Cmsy-Tenant"
	actorHeader     = "Cmsy-Actor"
	actorDeployment = "deployment"
	maxSlugLength   = 63
)

// Auth checks each call and manages the sessions.
type Auth struct {
	db      *db.DB
	secure  bool
	trusted []netip.Prefix

	proxyWarning sync.Once
}

// New makes an Auth. With an https public URL, the cookies work only over
// https.
func New(database *db.DB, publicURL *url.URL, trustedProxies []netip.Prefix) *Auth {
	return &Auth{db: database, secure: publicURL.Scheme == "https", trusted: trustedProxies}
}

// Call is who calls and for which tenant.
type Call struct {
	// Tenant is the tenant of the header Cmsy-Tenant, or nil.
	Tenant *db.Tenant
	// Deployment is true with the header "Cmsy-Actor: deployment".
	Deployment bool
	// User is the signed-in user. It is nil for public methods.
	User      *User
	IP        netip.Addr
	UserAgent string
	// cookies has the values of the header Cookie.
	cookies []string
}

// User is the signed-in user of a call.
type User struct {
	ID        uuid.UUID
	Email     string
	Name      string
	Role      cmsyv1.Role
	SessionID uuid.UUID
}

// Actor is the user in the audit log.
func Actor(role cmsyv1.Role, id uuid.UUID, name, email string) db.Actor {
	kind := db.ActorUser
	if role == cmsyv1.Role_ROLE_DEPLOYMENT_ADMIN {
		kind = db.ActorDeploymentAdmin
	}
	if name == "" {
		name = email
	}
	return db.Actor{Kind: kind, UserID: id, Name: name}
}

type callKey struct{}

// CallFrom returns the call of the context. The interceptor puts it there.
func CallFrom(ctx context.Context) *Call {
	call, ok := ctx.Value(callKey{}).(*Call)
	if !ok {
		// Without the access check nothing has a right.
		return &Call{}
	}
	return call
}

// Scope refuses a call that names no tenant and not the deployment.
func (c *Call) Scope() error {
	if !c.Deployment && c.Tenant == nil {
		return rpcerr.Invalid("the header " + tenantHeader + " is missing")
	}
	return nil
}

// TargetTenant is the tenant of a call that needs one.
func (c *Call) TargetTenant() (db.Tenant, error) {
	if c.Tenant == nil {
		return db.Tenant{}, rpcerr.Invalid("the header " + tenantHeader + " is missing")
	}
	return *c.Tenant, nil
}

// header is the header of a request, of an RPC or of plain HTTP.
type header interface {
	Get(name string) string
	Values(name string) []string
}

// HTTPCall is the Call of a plain HTTP request for a tenant, outside the RPC
// API. It has no user.
func (a *Auth) HTTPCall(r *http.Request, tenant db.Tenant) *Call {
	call := a.newCall(r.Context(), r.RemoteAddr, r.Header)
	call.Tenant = &tenant
	return call
}

// AuthorizeHTTP checks a plain HTTP request like an RPC of the tenant with the
// slug that needs the role. The errors are those of an RPC.
func (a *Auth) AuthorizeHTTP(r *http.Request, slug string, role cmsyv1.Role) (*Call, error) {
	// The address of the request names the tenant, not the headers.
	h := r.Header.Clone()
	h.Set(tenantHeader, slug)
	h.Del(actorHeader)
	return a.authorize(r.Context(), r.RemoteAddr, h, &cmsyv1.Access{TenantRole: role})
}

// AuthorizeHTTPIn checks a request of AuthorizeHTTP once more, in a
// transaction of the tenant. It sees each change of the user and of the
// sessions that was committed before the check.
func (a *Auth) AuthorizeHTTPIn(
	ctx context.Context, tx pgx.Tx, r *http.Request, tenant db.Tenant, role cmsyv1.Role,
) (*Call, error) {
	call := a.HTTPCall(r, tenant)
	user, err := a.SessionUser(ctx, tx, call)
	if err != nil {
		return nil, fmt.Errorf("read the session: %w", err)
	}
	if user == nil {
		return nil, signInError()
	}
	if !tenantRoleAllows(user.Role, role) {
		return nil, deniedError()
	}
	call.User = user
	return call, nil
}

func signInError() error { return connect.NewError(connect.CodeUnauthenticated, "sign in first") }

func deniedError() error { return connect.NewError(connect.CodePermissionDenied, "you cannot do this") }

// newCall reads what the request says about the client.
func (a *Auth) newCall(ctx context.Context, peer string, h header) *Call {
	call := &Call{
		IP:        ClientIP(peer, h.Values("X-Forwarded-For"), a.trusted),
		UserAgent: h.Get("User-Agent"),
		cookies:   h.Values("Cookie"),
	}
	if len(a.trusted) == 0 && h.Get("X-Forwarded-For") != "" && (call.IP.IsPrivate() || call.IP.IsLoopback()) {
		a.proxyWarning.Do(func() {
			slog.WarnContext(ctx, "requests come through a reverse proxy, but CMSY_TRUSTED_PROXIES is not set: "+
				"all users have the same address, so they share one login limit", "proxy", call.IP)
		})
	}
	return call
}

// SessionTenant is the tenant of the account of the caller. It is nil for the
// deployment admin, also when the call is about a tenant.
func (c *Call) SessionTenant() *uuid.UUID {
	if c.Deployment || c.Tenant == nil {
		return nil
	}
	return &c.Tenant.ID
}

// Tx runs fn with the rights of the caller: InDeployment for the deployment
// admin, else InTenant.
func (c *Call) Tx(ctx context.Context, database *db.DB, fn func(pgx.Tx) error) error {
	if c.Deployment {
		return database.InDeployment(ctx, fn)
	}
	if c.Tenant == nil {
		return c.Scope()
	}
	return database.InTenant(ctx, *c.Tenant, fn)
}

// AccessOf returns the access rule of a method.
func AccessOf(spec connect.Spec) (*cmsyv1.Access, bool) {
	method, ok := spec.Schema.(protoreflect.MethodDescriptor)
	if !ok || !proto.HasExtension(method.Options(), cmsyv1.E_Access) {
		return nil, false
	}
	access, ok := proto.GetExtension(method.Options(), cmsyv1.E_Access).(*cmsyv1.Access)
	return access, ok
}

// Interceptor checks the access rule of each method and puts the Call into the
// context. A method without a rule is refused. It also hides unexpected errors
// from the client and logs them.
func (a *Auth) Interceptor(next connect.ServerFunc) connect.ServerFunc {
	return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
		access, ok := AccessOf(spec)
		if !ok {
			return connect.NewError(connect.CodePermissionDenied, "the method has no access rule")
		}
		info, ok := connect.CallInfoForServerContext(ctx)
		if !ok {
			return publicError(ctx, spec, errors.New("there is no call information"))
		}
		call, err := a.authorize(ctx, info.PeerAddr, info.RequestHeader(), access)
		if err == nil {
			ctx = context.WithValue(ctx, callKey{}, call)
			if u := call.User; u != nil {
				ctx = db.WithActor(ctx, Actor(u.Role, u.ID, u.Name, u.Email))
			}
			err = next(ctx, spec, stream)
		}
		return publicError(ctx, spec, err)
	}
}

func (a *Auth) authorize(ctx context.Context, peer string, header header, access *cmsyv1.Access) (*Call, error) {
	call := a.newCall(ctx, peer, header)
	switch header.Get(actorHeader) {
	case "":
	case actorDeployment:
		call.Deployment = true
	default:
		return nil, rpcerr.Invalid("the header " + actorHeader + " is wrong")
	}
	if slug := header.Get(tenantHeader); slug != "" {
		if len(slug) > maxSlugLength || !utf8.ValidString(slug) {
			return nil, db.ErrTenantNotFound
		}
		tenant, err := a.db.TenantBySlug(ctx, slug)
		if err != nil {
			return nil, err
		}
		call.Tenant = &tenant
	}
	if access.GetPublic() {
		return call, nil
	}

	if call.Scope() != nil {
		return nil, signInError()
	}
	user, err := a.signedInUser(ctx, call)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, signInError()
	}
	allowed := tenantRoleAllows(user.Role, access.GetTenantRole())
	if call.Deployment {
		allowed = access.GetDeploymentAdmin() && user.Role == cmsyv1.Role_ROLE_DEPLOYMENT_ADMIN
	}
	if !allowed {
		return nil, deniedError()
	}
	call.User = user
	return call, nil
}

// publicError logs an unexpected error and gives the client no details.
func publicError(ctx context.Context, spec connect.Spec, err error) error {
	if err == nil {
		return nil
	}
	err = rpcerr.Translate(err)
	if _, ok := errors.AsType[*connect.Error](err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	slog.ErrorContext(ctx, "request failed", "procedure", spec.Procedure, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
