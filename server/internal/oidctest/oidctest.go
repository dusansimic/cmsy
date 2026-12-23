// Package oidctest is a fake OpenID Connect provider for the tests. It is not
// safe for any other use: everyone can log in as anyone. It is not in the cmsy
// binary.
//
// Each path is a provider: the issuer of the discovery document
// "/x/.well-known/openid-configuration" is "http://host/x". An authentik path,
// "/application/o/{app}", gets a slash at the end.
//
// The authorization page is a form. A request that already has "sub" or
// "refuse" answers at once, so a test needs no form. The parameters are:
//
//	sub             the subject
//	email           empty sends no email
//	email_verified  "true" or nothing
//	name, hd        empty leaves the claim out
//	case            one of the Case constants
//	refuse          answers with error=access_denied
//
// The request selects each case, so parallel tests do not disturb each other.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// The cases of the parameter "case".
const (
	CaseWrongIssuer = "wrong-issuer" // another "iss" in the ID token
	CaseWrongNonce  = "wrong-nonce"
	CaseExpired     = "expired"
	CaseHS256       = "hs256"    // signed with HMAC
	CaseUserinfo    = "userinfo" // the email is only at userinfo
	CaseWrongSub    = "userinfo-wrong-sub"
)

// The names of a provider path whose discovery document is wrong.
const (
	PathWrongIssuer = "discovery-wrong-issuer"
	PathHS256       = "discovery-hs256"
)

const (
	discoveryPath = "/.well-known/openid-configuration"
	keyID         = "test"
	lifetime      = 5 * time.Minute
)

// Provider is the fake provider. It is an http.Handler.
type Provider struct {
	clientID, clientSecret string
	key                    *rsa.PrivateKey

	mu     sync.Mutex
	codes  map[string]grant
	tokens map[string]map[string]any // the claims of userinfo
}

// grant is what a code stands for.
type grant struct {
	prefix, redirectURI, challenge, nonce string
	params                                url.Values
}

// New makes a Provider with one client.
func New(clientID, clientSecret string) (*Provider, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Provider{
		clientID: clientID, clientSecret: clientSecret, key: key,
		codes: map[string]grant{}, tokens: map[string]map[string]any{},
	}, nil
}

func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if prefix, ok := strings.CutSuffix(r.URL.Path, discoveryPath); ok {
		p.discovery(w, r, prefix)
		return
	}
	prefix, endpoint := path.Split(r.URL.Path)
	prefix = strings.TrimSuffix(prefix, "/")
	switch endpoint {
	case "jwks":
		writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &p.key.PublicKey, KeyID: keyID, Algorithm: string(jose.RS256), Use: "sig"},
		}})
	case "authorize":
		p.authorize(w, r, prefix)
	case "token":
		p.token(w, r, prefix)
	case "userinfo":
		p.userinfo(w, r)
	default:
		http.NotFound(w, r)
	}
}

// issuer is the issuer of the provider path.
func issuer(r *http.Request, prefix string) string {
	iss := "http://" + r.Host + prefix
	if strings.Contains(prefix, "/application/o/") {
		iss += "/"
	}
	return iss
}

func (p *Provider) discovery(w http.ResponseWriter, r *http.Request, prefix string) {
	base := "http://" + r.Host + prefix
	iss, algorithm := issuer(r, prefix), jose.RS256
	switch path.Base(prefix) {
	case PathWrongIssuer:
		iss += "/other"
	case PathHS256:
		algorithm = jose.HS256
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                iss,
		"authorization_endpoint":                base + "/authorize",
		"token_endpoint":                        base + "/token",
		"userinfo_endpoint":                     base + "/userinfo",
		"jwks_uri":                              base + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{string(algorithm)},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

var form = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Test login provider</title></head>
<body>
<main>
<h1>Test login provider</h1>
<form method="get">
{{range $name, $values := .}}<input type="hidden" name="{{$name}}" value="{{index $values 0}}">
{{end}}<p><label for="sub">Subject</label> <input id="sub" name="sub" required></p>
<p><label for="email">Email</label> <input id="email" name="email" type="text"></p>
<p><input id="email_verified" name="email_verified" type="checkbox" value="true" checked>
<label for="email_verified">Email verified</label></p>
<p><label for="name">Name</label> <input id="name" name="name"></p>
<p><label for="hd">Hosted domain (hd)</label> <input id="hd" name="hd"></p>
<p><button type="submit">Log in</button>
<button type="submit" name="refuse" value="true" formnovalidate>Refuse</button></p>
</form>
</main>
</body>
</html>
`))

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request, prefix string) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || (redirect.Scheme != "http" && redirect.Scheme != "https") ||
		q.Get("response_type") != "code" || q.Get("client_id") != p.clientID ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		!strings.Contains(" "+q.Get("scope")+" ", " openid ") {
		http.Error(w, "wrong authorization request", http.StatusBadRequest)
		return
	}
	if !q.Has("sub") && !q.Has("refuse") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = form.Execute(w, q)
		return
	}
	answer := redirect.Query()
	answer.Set("state", q.Get("state"))
	if q.Has("refuse") {
		answer.Set("error", "access_denied")
		answer.Set("error_description", "the person refused the login")
	} else {
		code := rand.Text()
		p.mu.Lock()
		p.codes[code] = grant{
			prefix: prefix, redirectURI: q.Get("redirect_uri"), challenge: q.Get("code_challenge"),
			nonce: q.Get("nonce"), params: q,
		}
		p.mu.Unlock()
		answer.Set("code", code)
	}
	redirect.RawQuery = answer.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound) //nolint:gosec // A fake provider for tests.
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request, prefix string) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if r.Method != http.MethodPost || r.ParseForm() != nil {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if user, password, ok := r.BasicAuth(); ok {
		id, _ = url.QueryUnescape(user)
		secret, _ = url.QueryUnescape(password)
	}
	if id != p.clientID || subtle.ConstantTimeCompare([]byte(secret), []byte(p.clientSecret)) != 1 {
		writeError(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	code := r.PostForm.Get("code")
	p.mu.Lock()
	g, ok := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !ok || r.PostForm.Get("grant_type") != "authorization_code" || g.prefix != prefix ||
		r.PostForm.Get("redirect_uri") != g.redirectURI ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		writeError(w, http.StatusBadRequest, "invalid_grant")
		return
	}
	idToken, userinfo, err := p.idToken(issuer(r, prefix), g)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error")
		return
	}
	access := rand.Text()
	p.mu.Lock()
	p.tokens[access] = userinfo
	p.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": int(lifetime.Seconds()), "id_token": idToken,
	})
}

// idToken signs the ID token of the grant and makes the userinfo claims.
func (p *Provider) idToken(iss string, g grant) (token string, userinfo map[string]any, err error) {
	person := map[string]any{"sub": g.params.Get("sub")}
	for _, claim := range []string{"email", "name", "hd"} {
		if value := g.params.Get(claim); value != "" {
			person[claim] = value
		}
	}
	if person["email"] != nil {
		person["email_verified"] = g.params.Get("email_verified") == "true"
	}

	now := time.Now()
	claims := maps.Clone(person)
	claims["iss"], claims["aud"], claims["nonce"] = iss, p.clientID, g.nonce
	claims["iat"], claims["exp"] = now.Unix(), now.Add(lifetime).Unix()
	signing := jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: p.key, KeyID: keyID}}
	switch g.params.Get("case") {
	case CaseWrongIssuer:
		claims["iss"] = iss + "/other"
	case CaseWrongNonce:
		claims["nonce"] = "another nonce"
	case CaseExpired:
		claims["iat"], claims["exp"] = now.Add(-2*lifetime).Unix(), now.Add(-lifetime).Unix()
	case CaseHS256:
		key := sha256.Sum256([]byte(p.clientSecret))
		signing = jose.SigningKey{Algorithm: jose.HS256, Key: key[:]}
	case CaseUserinfo:
		delete(claims, "email")
		delete(claims, "email_verified")
	case CaseWrongSub:
		delete(claims, "email")
		delete(claims, "email_verified")
		person["sub"] = "somebody else"
	}
	signer, err := jose.NewSigner(signing, nil)
	if err != nil {
		return "", nil, fmt.Errorf("make the signer: %w", err)
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", nil, err
	}
	signed, err := signer.Sign(body)
	if err != nil {
		return "", nil, fmt.Errorf("sign the token: %w", err)
	}
	token, err = signed.CompactSerialize()
	return token, person, err
}

func (p *Provider) userinfo(w http.ResponseWriter, r *http.Request) {
	access, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	claims, ok := p.tokens[access]
	p.mu.Unlock()
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_token")
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // The client is gone if it fails.
}
