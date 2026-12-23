// Package idp has the rules of the login providers and the OpenID Connect
// protocol. It knows nothing about users or the database.
package idp

import (
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// The presets of a provider, as in the database.
const (
	PresetAuthentik = "authentik"
	PresetKeycloak  = "keycloak"
	PresetGoogle    = "google"
	PresetOIDC      = "oidc"
)

const (
	googleIssuer = "https://accounts.google.com"
	gmailDomain  = "gmail.com"
)

// privateSuffixes are names that nobody can register on the internet.
var privateSuffixes = []string{".localhost", ".local", ".internal", ".lan", ".home.arpa", ".test"}

// Settings are what the deployment admin enters for the issuer.
type Settings struct {
	Preset string
	// Address of authentik or Keycloak. It can have a path.
	Address string
	// Application is the slug of authentik or the realm of Keycloak.
	Application string
	// Issuer is only for "other OIDC".
	Issuer string
}

// Normalize checks the settings and makes the issuer of the preset. It removes
// what the preset does not use. The errors are for the deployment admin.
func Normalize(s Settings) (Settings, error) {
	s.Address = strings.TrimRight(strings.TrimSpace(s.Address), "/")
	s.Application = strings.TrimSpace(s.Application)
	s.Issuer = strings.TrimSpace(s.Issuer)
	switch s.Preset {
	case PresetAuthentik, PresetKeycloak:
		if err := checkBase(s.Address); err != nil {
			return s, errors.New("the address " + err.Error())
		}
		if s.Application == "" || s.Application == "." || s.Application == ".." ||
			strings.ContainsAny(s.Application, "/\\?#") {
			return s, errors.New("enter the application slug or the realm, without a slash")
		}
		if s.Preset == PresetAuthentik {
			s.Issuer = s.Address + "/application/o/" + url.PathEscape(s.Application) + "/"
		} else {
			s.Issuer = s.Address + "/realms/" + url.PathEscape(s.Application)
		}
	case PresetGoogle:
		s.Address, s.Application, s.Issuer = "", "", googleIssuer
	case PresetOIDC:
		s.Address, s.Application = "", ""
		// The issuer stays as entered, also a slash at the end.
		if err := checkBase(s.Issuer); err != nil {
			return s, errors.New("the issuer " + err.Error())
		}
	default:
		return s, errors.New("the preset is unknown")
	}
	return s, nil
}

// checkBase checks an address that the deployment admin entered.
func checkBase(address string) error {
	u, err := checkURL(address)
	if err == nil && (u.RawQuery != "" || u.ForceQuery) {
		err = errors.New("must not have a query")
	}
	return err
}

// checkURL allows https, and http only for a host that is not on the internet:
// there a client secret can travel without encryption. It also refuses schemes
// such as "javascript", because the browser opens the authorization address.
func checkURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.Fragment != "" {
		return nil, errors.New("must be an http or https address, for example https://login.example.com")
	}
	if u.Scheme == "http" && !privateHost(u.Hostname()) {
		return nil, errors.New("must use https: http is only for a private network")
	}
	return u, nil
}

// privateHost is true for a loopback or private address, a name without a dot
// (for example a container) and a name of a private suffix.
func privateHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsLoopback() || ip.IsPrivate()
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return !strings.Contains(host, ".") ||
		slices.ContainsFunc(privateSuffixes, func(suffix string) bool { return strings.HasSuffix(host, suffix) })
}
