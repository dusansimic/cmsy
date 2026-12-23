package db

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	keyLength     = 10
	maxSlugLength = 63
	maxNameLength = 200
	// maxLocaleNameLength is the maximum of the languages page.
	maxLocaleNameLength = 100
)

// The migrations have the same checks.
var (
	keyPattern    = regexp.MustCompile(`^[a-z0-9]{10}$`)
	slugPattern   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*$`)
)

// ValidKey tells if the text has the form of a tenant key.
func ValidKey(key string) bool { return keyPattern.MatchString(key) }

// ValidLocale tells if the text is a language code that cmsy accepts.
func ValidLocale(code string) bool { return localePattern.MatchString(code) }

// schemaName is the name of the schema and of the role of a tenant.
func schemaName(key string) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", fmt.Errorf("invalid tenant key %q", key)
	}
	return "t_" + key, nil
}

func (in NewTenant) validate() error {
	if err := validateTenant(in.Slug, in.Name); err != nil {
		return err
	}
	if !ValidLocale(in.DefaultLocale) {
		return fmt.Errorf("%w: %q is not a language code such as en, sr-Latn or de-CH", ErrInvalidTenant, in.DefaultLocale)
	}
	// Empty is right: then the code is the name.
	name := in.DefaultLocaleName
	if name != "" && (strings.TrimSpace(name) == "" || !utf8.ValidString(name) || strings.ContainsRune(name, 0) ||
		utf8.RuneCountInString(name) > maxLocaleNameLength) {
		return fmt.Errorf("%w: the name of the language is wrong", ErrInvalidTenant)
	}
	return nil
}

func validateTenant(slug, name string) error {
	switch {
	case len(slug) > maxSlugLength || !slugPattern.MatchString(slug):
		return fmt.Errorf("%w: the slug can have lower-case letters, digits and single hyphens, at most %d characters",
			ErrInvalidTenant, maxSlugLength)
	case strings.TrimSpace(name) == "":
		return fmt.Errorf("%w: the name is empty", ErrInvalidTenant)
	case !utf8.ValidString(name) || strings.ContainsRune(name, 0):
		return fmt.Errorf("%w: the name is not valid text", ErrInvalidTenant)
	case utf8.RuneCountInString(name) > maxNameLength:
		return fmt.Errorf("%w: the name can have at most %d characters", ErrInvalidTenant, maxNameLength)
	}
	return nil
}
