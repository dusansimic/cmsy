package idp

import (
	"errors"
	"slices"
	"testing"
)

func TestIssuerOfThePresets(t *testing.T) {
	tests := []struct {
		in     Settings
		issuer string
	}{
		{Settings{Preset: PresetAuthentik, Address: "https://auth.example.com", Application: "cms"}, "https://auth.example.com/application/o/cms/"},
		{Settings{Preset: PresetAuthentik, Address: " https://example.com/auth/ ", Application: "cms"}, "https://example.com/auth/application/o/cms/"},
		{Settings{Preset: PresetKeycloak, Address: "https://id.example.com/", Application: "shop", Issuer: "https://evil.example"}, "https://id.example.com/realms/shop"},
		{Settings{Preset: PresetKeycloak, Address: "http://keycloak:8080", Application: "my realm"}, "http://keycloak:8080/realms/my%20realm"},
		{Settings{Preset: PresetGoogle, Address: "https://evil.example", Issuer: "https://evil.example"}, "https://accounts.google.com"},
		{Settings{Preset: PresetOIDC, Issuer: "https://id.example.com/"}, "https://id.example.com/"},
		{Settings{Preset: PresetOIDC, Issuer: "https://id.example.com"}, "https://id.example.com"},
		{Settings{Preset: PresetOIDC, Issuer: "http://127.0.0.1:9000/x"}, "http://127.0.0.1:9000/x"},
		{Settings{Preset: PresetOIDC, Issuer: "http://10.1.2.3"}, "http://10.1.2.3"},
		{Settings{Preset: PresetOIDC, Issuer: "http://[::1]:9000"}, "http://[::1]:9000"},
		{Settings{Preset: PresetOIDC, Issuer: "http://[fd00::1]"}, "http://[fd00::1]"},
		{Settings{Preset: PresetOIDC, Issuer: "http://localhost:9000"}, "http://localhost:9000"},
		{Settings{Preset: PresetOIDC, Issuer: "http://id.home.arpa"}, "http://id.home.arpa"},
		{Settings{Preset: PresetOIDC, Issuer: "http://id.internal"}, "http://id.internal"},
	}
	for _, tt := range tests {
		got, err := Normalize(tt.in)
		if err != nil || got.Issuer != tt.issuer {
			t.Errorf("%+v: %q, %v, want %q", tt.in, got.Issuer, err, tt.issuer)
		}
	}
}

func TestWrongSettings(t *testing.T) {
	for name, in := range map[string]Settings{
		"no preset":            {Issuer: "https://id.example.com"},
		"no address":           {Preset: PresetAuthentik, Application: "cms"},
		"no application":       {Preset: PresetKeycloak, Address: "https://id.example.com"},
		"slash in the slug":    {Preset: PresetAuthentik, Address: "https://id.example.com", Application: "a/b"},
		"dots as the realm":    {Preset: PresetKeycloak, Address: "https://id.example.com", Application: ".."},
		"no scheme":            {Preset: PresetOIDC, Issuer: "id.example.com"},
		"javascript":           {Preset: PresetOIDC, Issuer: "javascript://id.example.com/%0aalert(1)"},
		"query":                {Preset: PresetOIDC, Issuer: "https://id.example.com/?a=1"},
		"fragment":             {Preset: PresetOIDC, Issuer: "https://id.example.com/#a"},
		"user in the address":  {Preset: PresetOIDC, Issuer: "https://a:b@id.example.com"},
		"http on the internet": {Preset: PresetOIDC, Issuer: "http://id.example.com"},
		"http public address":  {Preset: PresetOIDC, Issuer: "http://8.8.8.8"},
		"http fake suffix":     {Preset: PresetOIDC, Issuer: "http://local.example.com"},
	} {
		if got, err := Normalize(in); err == nil {
			t.Errorf("%s: %q is accepted", name, got.Issuer)
		}
	}
}

func TestDomainList(t *testing.T) {
	const (
		authentik = "https://auth.example.com/application/o/cms/"
		keycloak  = "https://id.example.com/realms/shop"
		other     = "https://id.example.com"
	)
	allowed := []string{"example.com", "gmail.com"}
	mail := func(email string, verified bool) Claims { return Claims{Email: email, EmailVerified: verified} }
	hd := func(domain string) Claims {
		return Claims{Email: "a@gmail.com", EmailVerified: true, HostedDomain: domain}
	}
	tests := map[string]struct {
		issuer string
		trust  bool
		claims Claims
		want   error
	}{
		"verified":                  {authentik, false, mail("a@example.com", true), nil},
		"not verified":              {authentik, false, mail("a@example.com", false), ErrEmailNotVerified},
		"trusted":                   {authentik, true, mail("a@example.com", false), nil},
		"keycloak":                  {keycloak, false, mail("a@example.com", true), nil},
		"keycloak subdomain":        {keycloak, false, mail("a@sub.example.com", true), ErrDomain},
		"other suffix":              {other, false, mail("a@notexample.com", true), ErrDomain},
		"longer name":               {other, false, mail("a@example.com.evil.org", true), ErrDomain},
		"no email":                  {other, true, Claims{}, ErrEmailMissing},
		"hd ignored":                {other, false, Claims{Email: "a@other.org", EmailVerified: true, HostedDomain: "example.com"}, ErrDomain},
		"google organization":       {googleIssuer, false, hd("Example.com"), nil},
		"google other organization": {googleIssuer, false, hd("other.org"), ErrDomain},
		"google gmail":              {googleIssuer, false, mail("a@gmail.com", true), nil},
		"google gmail unverified":   {googleIssuer, false, mail("a@gmail.com", false), ErrEmailNotVerified},
		"google without hd":         {googleIssuer, true, mail("a@example.com", true), ErrDomain},
		"google no email":           {googleIssuer, false, Claims{}, ErrEmailMissing},
	}
	for name, tt := range tests {
		rule := DomainRule{Issuer: tt.issuer, Allowed: allowed, TrustEmails: tt.trust}
		if err := rule.Check(tt.claims); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
		if err := (DomainRule{Issuer: tt.issuer}).Check(tt.claims); err != nil {
			t.Errorf("%s without a list: %v", name, err)
		}
	}
}

func TestDomainsAndEmails(t *testing.T) {
	got, err := Domains([]string{" Example.COM ", "@example.com", "", "sub.example.org"})
	if err != nil || !slices.Equal(got, []string{"example.com", "sub.example.org"}) {
		t.Errorf("domains = %v, %v", got, err)
	}
	for _, wrong := range []string{"localhost", "a@example.com", "exa mple.com", "*.example.com", "пример.рф"} {
		if _, err := Domains([]string{wrong}); err == nil {
			t.Errorf("%q is accepted", wrong)
		}
	}
	if got := Email("Ana.Ban+x@Example.COM"); got != "ana.ban+x@example.com" {
		t.Errorf("email = %q", got)
	}
	// The second one has the Kelvin sign, which is "k" in lower case.
	for _, wrong := range []string{"", "a", "@example.com", "\u212a@example.com", "a@exa\x00mple.com", "a b@example.com", "a@b@c.com"} {
		if got := Email(wrong); got != "" {
			t.Errorf("Email(%q) = %q", wrong, got)
		}
	}
}
