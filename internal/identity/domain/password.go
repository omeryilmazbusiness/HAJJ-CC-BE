package domain

import (
	"strings"
	"unicode/utf8"
)

const (
	// MinPasswordLength follows NIST SP 800-63B: length is what matters, so
	// there are no composition rules to push people towards "Password1!".
	MinPasswordLength = 10
	// MaxPasswordLength bounds the work of hashing an attacker-chosen input.
	MaxPasswordLength = 128

	// minPersonalFragment is the shortest piece of personal data worth
	// refusing inside a password.
	minPersonalFragment = 4
)

// commonPasswords lists what guessing attacks try first among passwords long
// enough to pass the length rule.
var commonPasswords = map[string]struct{}{
	"1234567890": {}, "0123456789": {}, "12345678910": {}, "123456789012": {},
	"1q2w3e4r5t": {}, "qwertyuiop": {}, "qwerty12345": {}, "password12": {},
	"password123": {}, "password1234": {}, "iloveyou123": {}, "administrator": {},
	"welcome123": {}, "changeme123": {}, "letmein12345": {}, "1111111111": {},
	"0000000000": {}, "abcdefghij": {}, "abc1234567": {}, "hajj360hajj": {},
}

// CheckPassword validates a password a user chose for themselves. personal
// lists values tied to the account (e-mail address, phone number) that the
// password must not be built from.
func CheckPassword(password string, personal ...string) error {
	reject := func(reason string) error {
		return ErrPasswordInvalid.WithFields(map[string]string{"new_password": reason})
	}
	switch n := utf8.RuneCountInString(password); {
	case !utf8.ValidString(password):
		return reject("must be valid text")
	case n < MinPasswordLength:
		return reject("must be at least 10 characters")
	case n > MaxPasswordLength:
		return reject("must be at most 128 characters")
	}

	lowered := strings.ToLower(password)
	if _, common := commonPasswords[lowered]; common {
		return reject("is too common")
	}
	for _, value := range personal {
		// For an e-mail address the part before the @ is the guessable one.
		fragment, _, _ := strings.Cut(strings.ToLower(value), "@")
		fragment = strings.TrimPrefix(fragment, "+")
		if len(fragment) >= minPersonalFragment && strings.Contains(lowered, fragment) {
			return reject("must not contain your e-mail address or phone number")
		}
	}
	return nil
}
