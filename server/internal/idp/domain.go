package idp

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

var (
	// emailPattern is the rule of HTML for an email, as protovalidate uses it
	// for an invite. It allows only ASCII, so a change to lower case cannot
	// make another address from a special letter.
	emailPattern = regexp.MustCompile(`^[a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@` + domainRule + `$`)
	// domainPattern is a domain with at least one dot.
	domainPattern = regexp.MustCompile(`^` + label + `(\.` + label + `)+$`)
)

const (
	label      = `[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?`
	domainRule = label + `(\.` + label + `)*`
	maxEmail   = 254
	maxDomain  = 253
)

// Email returns the email in lower case. It is empty if it is not an email.
func Email(email string) string {
	if len(email) > maxEmail || !emailPattern.MatchString(email) {
		return ""
	}
	return strings.ToLower(email)
}

// Domains checks the domain list and returns it in lower case, without
// duplicates.
func Domains(list []string) ([]string, error) {
	domains := []string{}
	for _, entry := range list {
		domain := strings.TrimPrefix(strings.TrimSpace(entry), "@")
		if domain == "" {
			continue
		}
		if len(domain) > maxDomain || !domainPattern.MatchString(domain) {
			return nil, errors.New("a domain is wrong, enter a domain such as example.com")
		}
		if domain = strings.ToLower(domain); !slices.Contains(domains, domain) {
			domains = append(domains, domain)
		}
	}
	return domains, nil
}

// The errors of CheckDomain.
var (
	ErrEmailMissing     = errors.New("the provider sent no email")
	ErrEmailNotVerified = errors.New("the provider did not verify the email")
	ErrDomain           = errors.New("the domain is not allowed")
)

// DomainRule is the domain list of a provider.
type DomainRule struct {
	Preset  string
	Allowed []string
	// TrustEmails accepts an email that the provider did not verify.
	TrustEmails bool
}

// Check tells if the person of the claims can ask for access or connect an
// account. An empty list allows everyone. A domain must be the same as in the
// list: a subdomain is another domain.
//
// Google names the organization in the claim "hd". A personal account has no
// "hd", and only gmail.com tells then who owns the email.
func (r DomainRule) Check(c Claims) error {
	if len(r.Allowed) == 0 {
		return nil
	}
	_, domain, _ := strings.Cut(c.Email, "@")
	trusted := c.EmailVerified || r.TrustEmails
	if r.Preset == PresetGoogle {
		switch {
		case c.HostedDomain != "":
			domain = strings.ToLower(c.HostedDomain)
		case c.Email == "":
			return ErrEmailMissing
		case domain != gmailDomain:
			return ErrDomain
		case !trusted:
			return ErrEmailNotVerified
		}
	} else {
		switch {
		case c.Email == "":
			return ErrEmailMissing
		case !trusted:
			return ErrEmailNotVerified
		}
	}
	if !slices.Contains(r.Allowed, domain) {
		return ErrDomain
	}
	return nil
}
