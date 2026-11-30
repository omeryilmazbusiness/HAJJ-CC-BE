package domain

import (
	"errors"
	"regexp"
	"strings"
)

// Slug identifies a tenant in URLs and is its subdomain, so it must be a
// valid DNS label.
type Slug string

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

// reservedSlugs can never name a tenant: as subdomains they would shadow
// platform hosts or invite phishing.
var reservedSlugs = map[string]struct{}{
	"admin": {}, "api": {}, "app": {}, "auth": {}, "cdn": {}, "docs": {},
	"help": {}, "login": {}, "mail": {}, "platform": {}, "root": {},
	"static": {}, "status": {}, "support": {}, "system": {}, "www": {},
}

// ParseSlug validates raw as a tenant slug. It does not normalise: callers
// that accept user-typed or host-derived input lower-case it first.
func ParseSlug(raw string) (Slug, error) {
	if !slugPattern.MatchString(raw) || strings.Contains(raw, "--") {
		return "", errors.New("must be 3-63 characters of a-z, 0-9 and single hyphens, starting and ending with a letter or digit")
	}
	if _, reserved := reservedSlugs[raw]; reserved {
		return "", errors.New("is reserved")
	}
	return Slug(raw), nil
}

// Locale is a language the product is offered in.
type Locale string

const (
	LocaleTurkish Locale = "tr"
	LocaleArabic  Locale = "ar"
	LocaleEnglish Locale = "en"
)

// ParseLocale validates raw as a supported locale.
func ParseLocale(raw string) (Locale, error) {
	switch l := Locale(raw); l {
	case LocaleTurkish, LocaleArabic, LocaleEnglish:
		return l, nil
	}
	return "", errors.New("must be one of tr, ar, en")
}
