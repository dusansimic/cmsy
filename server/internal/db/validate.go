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
)

// The migrations have the same checks.
var (
	keyPattern    = regexp.MustCompile(`^[a-z0-9]{10}$`)
	slugPattern   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	localePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*$`)
)

// schemaName is the name of the schema and of the role of a tenant.
func schemaName(key string) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", fmt.Errorf("invalid tenant key %q", key)
	}
	return "t_" + key, nil
}

func (in NewTenant) validate() error {
	switch {
	case len(in.Slug) > maxSlugLength || !slugPattern.MatchString(in.Slug):
		return fmt.Errorf("%w: the slug can have lower-case letters, digits and single hyphens, at most %d characters",
			ErrInvalidTenant, maxSlugLength)
	case strings.TrimSpace(in.Name) == "":
		return fmt.Errorf("%w: the name is empty", ErrInvalidTenant)
	case !utf8.ValidString(in.Name) || strings.ContainsRune(in.Name, 0):
		return fmt.Errorf("%w: the name is not valid text", ErrInvalidTenant)
	case utf8.RuneCountInString(in.Name) > maxNameLength:
		return fmt.Errorf("%w: the name can have at most %d characters", ErrInvalidTenant, maxNameLength)
	case !localePattern.MatchString(in.DefaultLocale):
		return fmt.Errorf("%w: %q is not a language code such as en, sr-Latn or de-CH", ErrInvalidTenant, in.DefaultLocale)
	}
	return nil
}
