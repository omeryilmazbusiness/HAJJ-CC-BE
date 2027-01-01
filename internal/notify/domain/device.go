// Package domain holds the rules for telling people on their phones what has
// happened.
package domain

import (
	"crypto/ecdh"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var (
	ErrDeviceInvalid = apperr.Invalid("push_device_invalid", "The data of the phone is invalid.")
	ErrPushOff       = apperr.Unavailable("push_unavailable", "Notifications are not set up on this server.")

	languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]{2,8}){0,3}$`)
)

// pushService matches the addresses at the makers of browsers that deliver
// messages. The server sends to the address that a phone names, so it takes
// no others.
var pushService = regexp.MustCompile(`^https://([a-z0-9-]+\.)*(fcm\.googleapis\.com|push\.services\.mozilla\.com|push\.apple\.com|notify\.windows\.com)/[!-~]+$`)

const (
	maxEndpointLength = 2048
	authLength        = 16
)

// Device is a browser or home screen app on a phone, used by one person.
type Device struct {
	ID        uuid.UUID // made by the app
	TenantID  uuid.UUID
	UserID    uuid.UUID
	SessionID uuid.UUID // it hears of news as long as this lasts
	// Endpoint is where the browser maker takes messages for it; P256dh and
	// Auth are the keys that only the phone can read them with.
	Endpoint string
	P256dh   []byte
	Auth     []byte
	// Language of the phone, such as "tr" or "ar-SA".
	Language  string
	UpdatedAt time.Time
}

func NewDevice(d Device, now time.Time) (Device, error) {
	d.Language = strings.TrimSpace(d.Language)
	fields := map[string]string{}
	if d.ID == uuid.Nil {
		fields["id"] = "must be a UUID"
	}
	if len(d.Endpoint) > maxEndpointLength || !pushService.MatchString(d.Endpoint) {
		fields["endpoint"] = "must be an https address of a known push service"
	}
	if _, err := ecdh.P256().NewPublicKey(d.P256dh); err != nil {
		fields["p256dh"] = "must be an uncompressed P-256 public key"
	}
	if len(d.Auth) != authLength {
		fields["auth"] = "must be 16 bytes"
	}
	if !languageTag.MatchString(d.Language) {
		fields["language"] = "must be a language tag such as tr or ar-SA"
	}
	if len(fields) > 0 {
		return Device{}, ErrDeviceInvalid.WithFields(fields)
	}
	d.UpdatedAt = now.UTC()
	return d, nil
}
