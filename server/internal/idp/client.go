package idp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

const (
	timeout      = 10 * time.Second
	maxBody      = 1 << 20
	maxRedirects = 3
	maxCached    = 500
	// maxSubject is the longest "sub" that OpenID Connect allows.
	maxSubject = 255
)

// algorithms are the accepted signatures of an ID token. All use a public key:
// "none" and the HS algorithms are not in the list.
var algorithms = []string{
	oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512,
	oidc.PS256, oidc.PS384, oidc.PS512, oidc.EdDSA, oidc.MLDSA44, oidc.MLDSA65, oidc.MLDSA87,
}

// Error is a failed step with a provider. The message has no secret, but it can
// have text of the provider: log it with a length limit and show it to nobody.
type Error struct {
	Problem cmsyv1.ProviderProblem
	message string
}

func (e *Error) Error() string { return e.message }

func failed(problem cmsyv1.ProviderProblem, format string, args ...any) *Error {
	return &Error{Problem: problem, message: fmt.Sprintf(format, args...)}
}

// Client talks to the providers and keeps their discovery documents.
type Client struct {
	http *http.Client

	mu    sync.Mutex
	cache map[uuid.UUID]cached
}

type cached struct {
	updatedAt time.Time
	provider  *Provider
}

// NewClient makes a Client. The answers have a time and a size limit. Private
// addresses are allowed, because only the deployment admin enters them.
func NewClient() *Client {
	return &Client{
		http: &http.Client{
			Timeout:       timeout,
			Transport:     limitBody{http.DefaultTransport},
			CheckRedirect: sameHost,
		},
		cache: map[uuid.UUID]cached{},
	}
}

type limitBody struct{ next http.RoundTripper }

func (t limitBody) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.next.RoundTrip(r)
	if err == nil {
		res.Body = http.MaxBytesReader(nil, res.Body, maxBody)
	}
	return res, err
}

// sameHost refuses a redirect to another host or from https to http. A redirect
// of the token request sends the client secret again.
func sameHost(r *http.Request, via []*http.Request) error {
	first := via[0].URL
	if len(via) > maxRedirects || r.URL.Host != first.Host || (first.Scheme == "https" && r.URL.Scheme != "https") {
		return errors.New("the redirect is not allowed")
	}
	return nil
}

// Provider is a provider after the discovery.
type Provider struct {
	issuer    string
	oidc      *oidc.Provider
	authStyle oauth2.AuthStyle
	http      *http.Client
}

// Cached is Discover with a cache for the provider with this ID. A change of
// the settings changes updatedAt.
func (c *Client) Cached(ctx context.Context, id uuid.UUID, updatedAt time.Time, issuer string) (*Provider, error) {
	c.mu.Lock()
	entry, ok := c.cache[id]
	c.mu.Unlock()
	if ok && entry.updatedAt.Equal(updatedAt) && entry.provider.issuer == issuer {
		return entry.provider, nil
	}
	return c.Discover(ctx, id, updatedAt, issuer)
}

// Discover reads the discovery document and puts the result into the cache. A
// failure is not kept.
func (c *Client) Discover(ctx context.Context, id uuid.UUID, updatedAt time.Time, issuer string) (*Provider, error) {
	provider, err := c.discover(ctx, issuer)

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		delete(c.cache, id)
		return nil, err
	}
	if _, ok := c.cache[id]; !ok && len(c.cache) >= maxCached {
		// The order of a map is random.
		for other := range c.cache {
			delete(c.cache, other)
			break
		}
	}
	c.cache[id] = cached{updatedAt: updatedAt, provider: provider}
	return provider, nil
}

func (c *Client) discover(ctx context.Context, issuer string) (*Provider, error) {
	// The package keeps the values of this context for later key requests.
	found, err := oidc.NewProvider(oidc.ClientContext(ctx, c.http), issuer)
	if _, ok := errors.AsType[*oidc.IssuerMismatchError](err); ok {
		return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_ISSUER_MISMATCH, "discovery: %v", err)
	}
	if err != nil {
		return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED, "discovery: %v", err)
	}
	var document struct {
		AuthorizationEndpoint string   `json:"authorization_endpoint"`
		TokenEndpoint         string   `json:"token_endpoint"`
		JWKSURI               string   `json:"jwks_uri"`
		UserinfoEndpoint      string   `json:"userinfo_endpoint"`
		Algorithms            []string `json:"id_token_signing_alg_values_supported"`
		AuthMethods           []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err := found.Claims(&document); err != nil {
		return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED, "discovery: %v", err)
	}
	endpoints := []string{document.AuthorizationEndpoint, document.TokenEndpoint, document.JWKSURI}
	if document.UserinfoEndpoint != "" {
		endpoints = append(endpoints, document.UserinfoEndpoint)
	}
	base, err := url.Parse(issuer)
	if err != nil {
		return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED, "discovery: %v", err)
	}
	for _, endpoint := range endpoints {
		u, err := checkURL(endpoint)
		if err == nil {
			err = checkEndpoint(base, u)
		}
		if err != nil {
			return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED,
				"discovery: the endpoint %q %v", endpoint, err)
		}
	}
	accepted := func(a string) bool { return slices.Contains(algorithms, a) }
	if len(document.Algorithms) > 0 && !slices.ContainsFunc(document.Algorithms, accepted) {
		return nil, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_SIGNING_ALGORITHM,
			"discovery: the provider signs only with %q", document.Algorithms)
	}
	// client_secret_basic is the default of the specification.
	style := oauth2.AuthStyleInHeader
	if !slices.Contains(document.AuthMethods, "client_secret_basic") &&
		slices.Contains(document.AuthMethods, "client_secret_post") {
		style = oauth2.AuthStyleInParams
	}
	return &Provider{issuer: issuer, oidc: found, authStyle: style, http: c.http}, nil
}

// checkEndpoint stops a provider on the internet from making the server send
// the client secret into the private network or without encryption.
func checkEndpoint(issuer, endpoint *url.URL) error {
	if issuer.Scheme != "https" {
		return nil
	}
	if endpoint.Scheme != "https" {
		return errors.New("must use https, as the issuer does")
	}
	if !privateHost(issuer.Hostname()) && internalHost(endpoint.Hostname()) {
		return errors.New("must not be in a private network, because the issuer is not")
	}
	return nil
}

// internalHost is privateHost, and also true for each address that is not on
// the internet, for example a link-local one.
func internalHost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsPrivate() || !ip.IsGlobalUnicast()
	}
	return privateHost(host)
}

// Flow is one login.
type Flow struct {
	ClientID, ClientSecret, RedirectURL string
	Nonce, Verifier                     string
}

func (p *Provider) config(f Flow) oauth2.Config {
	endpoint := p.oidc.Endpoint()
	endpoint.AuthStyle = p.authStyle
	return oauth2.Config{
		ClientID:     f.ClientID,
		ClientSecret: f.ClientSecret,
		Endpoint:     endpoint,
		RedirectURL:  f.RedirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

// AuthURL is the address that starts the login in the browser.
func (p *Provider) AuthURL(f Flow, state string) string {
	config := p.config(f)
	return config.AuthCodeURL(state, oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier))
}

// Refused is the error of a callback without a code.
func Refused(code, description string) error {
	return failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_LOGIN_FAILED,
		"the provider refused the login: %q, %q", code, description)
}

// Claims is what the provider says about the person.
type Claims struct {
	Subject string
	// Email is in lower case. It is empty if the provider sent no usable email.
	Email         string
	EmailVerified bool
	Name          string
	// PreferredUsername is the user name at the provider.
	PreferredUsername string
	HostedDomain      string
	// All has each claim, for the test of the settings.
	All map[string]any
}

type claimSet struct {
	Email             string  `json:"email"`
	EmailVerified     boolean `json:"email_verified"`
	Name              string  `json:"name"`
	PreferredUsername string  `json:"preferred_username"`
	HostedDomain      string  `json:"hd"`
	AuthorizedParty   string  `json:"azp"`
}

// boolean also reads "true" as a string, which some providers send.
type boolean bool

func (b *boolean) UnmarshalJSON(data []byte) error {
	*b = string(data) == "true" || string(data) == `"true"`
	return nil
}

// Exchange changes the code of the callback into the claims of the person. It
// checks the signature, issuer, audience, expiry and nonce of the ID token.
func (p *Provider) Exchange(ctx context.Context, f Flow, code string) (Claims, error) {
	const loginFailed = cmsyv1.ProviderProblem_PROVIDER_PROBLEM_LOGIN_FAILED
	ctx = oidc.ClientContext(ctx, p.http)
	config := p.config(f)
	hidden := []string{f.ClientSecret, code, f.Verifier}
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		// The body of the answer can have anything, so it is not in the message.
		if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
			err = fmt.Errorf("status %d, error %q, %q",
				refused.Response.StatusCode, refused.ErrorCode, refused.ErrorDescription)
		}
		return Claims{}, failed(loginFailed, "token request: %s", redact(err, hidden...))
	}
	hidden = append(hidden, token.AccessToken, token.RefreshToken)
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return Claims{}, failed(loginFailed, "the answer has no ID token")
	}
	hidden = append(hidden, raw)
	// The verifier also refuses such a token, but with no clear reason.
	// authentik makes it if the provider has no signing key.
	if algorithm := segment(raw, 0).Algorithm; !slices.Contains(algorithms, algorithm) {
		return Claims{}, failed(cmsyv1.ProviderProblem_PROVIDER_PROBLEM_SIGNING_ALGORITHM,
			"the ID token has the algorithm %q", algorithm)
	}
	verifier := p.oidc.VerifierContext(ctx, &oidc.Config{ClientID: f.ClientID, SupportedSigningAlgs: algorithms})
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		problem := loginFailed
		if issuer := segment(raw, 1).Issuer; issuer != "" && issuer != p.issuer && p.issuer != googleIssuer {
			problem = cmsyv1.ProviderProblem_PROVIDER_PROBLEM_ISSUER_MISMATCH
		}
		return Claims{}, failed(problem, "ID token: %s", redact(err, hidden...))
	}
	if idToken.Nonce != f.Nonce {
		return Claims{}, failed(loginFailed, "the ID token has a wrong nonce")
	}
	if idToken.Subject == "" || len(idToken.Subject) > maxSubject || strings.ContainsRune(idToken.Subject, 0) {
		return Claims{}, failed(loginFailed, "the ID token has a wrong sub")
	}

	var set claimSet
	all := map[string]any{}
	if err := errors.Join(idToken.Claims(&set), idToken.Claims(&all)); err != nil {
		return Claims{}, failed(loginFailed, "ID token: %s", redact(err, hidden...))
	}
	if set.AuthorizedParty != "" && set.AuthorizedParty != f.ClientID {
		return Claims{}, failed(loginFailed, "the ID token is for another client")
	}
	if set.Email == "" && p.oidc.UserInfoEndpoint() != "" {
		info, err := p.oidc.UserInfo(ctx, oauth2.StaticTokenSource(token))
		if err != nil {
			return Claims{}, failed(loginFailed, "userinfo: %s", redact(err, hidden...))
		}
		// Else the answer can be about another person.
		if info.Subject != idToken.Subject {
			return Claims{}, failed(loginFailed, "userinfo has another sub than the ID token")
		}
		var more claimSet
		if err := errors.Join(info.Claims(&more), info.Claims(&all)); err != nil {
			return Claims{}, failed(loginFailed, "userinfo: %s", redact(err, hidden...))
		}
		set.Email, set.EmailVerified = more.Email, more.EmailVerified
		if set.Name == "" {
			set.Name = more.Name
		}
		if set.PreferredUsername == "" {
			set.PreferredUsername = more.PreferredUsername
		}
		if set.HostedDomain == "" {
			set.HostedDomain = more.HostedDomain
		}
	}
	email := Email(set.Email)
	return Claims{
		Subject:           idToken.Subject,
		Email:             email,
		EmailVerified:     email != "" && bool(set.EmailVerified),
		Name:              set.Name,
		PreferredUsername: set.PreferredUsername,
		HostedDomain:      set.HostedDomain,
		All:               all,
	}, nil
}

type tokenPart struct {
	Algorithm string `json:"alg"`
	Issuer    string `json:"iss"`
}

// segment reads a part of a token without a check. Use it only to explain why a
// token is refused.
func segment(token string, index int) (part tokenPart) {
	parts := strings.Split(token, ".")
	if len(parts) <= index {
		return part
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[index])
	if err == nil {
		_ = json.Unmarshal(data, &part) // A wrong part stays empty.
	}
	return part
}

// redact removes secrets from an error, in case a provider sends them back.
func redact(err error, secrets ...string) string {
	message := err.Error()
	for _, secret := range secrets {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[removed]")
		}
	}
	return message
}
