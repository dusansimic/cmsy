package users

import (
	"errors"
	"testing"

	"github.com/dusansimic/cmsy/server/internal/gen/platformdb"
	"github.com/dusansimic/cmsy/server/internal/idp"
)

// The rule of Google depends on the issuer, not on the preset that the
// deployment admin selected.
func TestDomainRuleOfGoogle(t *testing.T) {
	for _, preset := range []string{idp.PresetGoogle, idp.PresetOIDC} {
		rule := domainRule(platformdb.PlatformIdp{
			Preset: preset, Issuer: "https://accounts.google.com", AllowedDomains: []string{"example.com"},
		})
		// A personal Google account with an email of the domain.
		personal := idp.Claims{Email: "a@example.com", EmailVerified: true}
		if err := rule.Check(personal); !errors.Is(err, idp.ErrDomain) {
			t.Errorf("%s: personal account: %v", preset, err)
		}
		organization := idp.Claims{Email: "a@other.org", EmailVerified: true, HostedDomain: "example.com"}
		if err := rule.Check(organization); err != nil {
			t.Errorf("%s: account of the organization: %v", preset, err)
		}
	}
}
