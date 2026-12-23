package idp

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	cmsyv1 "github.com/dusansimic/cmsy/server/internal/gen/cmsy/v1"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// discovery reads the document of a provider that has all endpoints at base,
// and the token endpoint at token.
func discovery(t *testing.T, issuer, base, token string) error {
	t.Helper()
	c := NewClient()
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		document := `{"issuer":"` + issuer + `","authorization_endpoint":"` + base + `/authorize",` +
			`"token_endpoint":"` + token + `","jwks_uri":"` + base + `/jwks"}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(document)),
		}, nil
	})
	_, err := c.Discover(t.Context(), uuid.NewV7(), time.Now(), issuer)
	return err
}

// A provider on the internet must not send the client secret into the network
// of the server, or without encryption.
func TestEndpointsOfTheDiscovery(t *testing.T) {
	const public = "https://id.example.com"
	for name, tt := range map[string]struct {
		issuer, base, token string
		ok                  bool
	}{
		"same host":    {public, public, public + "/token", true},
		"another host": {public, public, "https://token.example.org/token", true},

		"http to a private address": {public, public, "http://10.0.0.5:2375/token", false},
		"http to a container":       {public, public, "http://docker:2375/token", false},
		"private address":           {public, public, "https://10.0.0.5/token", false},
		"loopback":                  {public, public, "https://[::1]/token", false},
		"link local":                {public, public, "https://169.254.169.254/token", false},
		"unspecified address":       {public, public, "https://0.0.0.0/token", false},
		"private name":              {public, public, "https://vault.internal/token", false},
		"name without a dot":        {public, public, "https://localhost/token", false},
		"private authorization":     {public, "https://10.0.0.5", public + "/token", false},

		"private issuer":            {"https://id.lan", "https://id.lan", "https://10.0.0.5/token", true},
		"private issuer with http":  {"https://id.lan", "https://id.lan", "http://id.lan/token", false},
		"http issuer":               {"http://keycloak:8080", "http://keycloak:8080", "http://10.0.0.5/token", true},
		"http issuer, public token": {"http://keycloak:8080", "http://keycloak:8080", public + "/token", true},
	} {
		err := discovery(t, tt.issuer, tt.base, tt.token)
		if tt.ok {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		known, ok := errors.AsType[*Error](err)
		if !ok || known.Problem != cmsyv1.ProviderProblem_PROVIDER_PROBLEM_DISCOVERY_FAILED {
			t.Errorf("%s: %v, want a refused discovery", name, err)
		}
	}
}
