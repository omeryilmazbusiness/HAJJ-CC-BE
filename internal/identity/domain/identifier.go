package domain

import (
	"errors"
	"regexp"
	"strings"
)

const maxEmailLength = 254

var (
	// Deliberately stricter than the RFC: what staff accounts actually use,
	// and nothing that needs quoting or escaping anywhere.
	emailPattern = regexp.MustCompile(`^[a-z0-9._%+-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$`)
	// E.164: a plus sign, a country code and up to 15 digits in total.
	phonePattern   = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	phoneSeparator = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "")
)

// NormalizeEmail returns the canonical form of an e-mail address: trimmed and
// lower-cased, so that an address is unique whatever its typed casing.
func NormalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) > maxEmailLength || !emailPattern.MatchString(email) {
		return "", errors.New("must be a valid e-mail address")
	}
	return email, nil
}

// NormalizePhone returns a phone number in E.164 form. Separators are
// dropped and a leading 00 becomes +; a number without a country code is
// rejected, because it would not be unique.
func NormalizePhone(raw string) (string, error) {
	phone := phoneSeparator.Replace(strings.TrimSpace(raw))
	if rest, ok := strings.CutPrefix(phone, "00"); ok {
		phone = "+" + rest
	}
	if !phonePattern.MatchString(phone) {
		return "", errors.New("must be a phone number with its country code, such as +966501234567")
	}
	return phone, nil
}

// Identifier is what a user signs in with: an e-mail address or a phone
// number. Exactly one of the fields is set.
type Identifier struct {
	Email string
	Phone string
}

// ParseIdentifier recognises what the user typed into the sign-in form.
func ParseIdentifier(raw string) (Identifier, error) {
	if strings.Contains(raw, "@") {
		email, err := NormalizeEmail(raw)
		return Identifier{Email: email}, err
	}
	phone, err := NormalizePhone(raw)
	return Identifier{Phone: phone}, err
}
