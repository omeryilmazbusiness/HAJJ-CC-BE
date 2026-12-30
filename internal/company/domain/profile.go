// Package domain holds what a company says about itself.
package domain

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

var ErrInvalid = apperr.Invalid("company_invalid", "The company data is invalid.")

const (
	maxText  = 120
	maxLogo  = 400_000
	maxHours = 720
)

// Limits are the hours in which an issue has to be solved, by its severity.
type Limits struct {
	Critical, High, Medium, Low int
}

// Profile is what a company says about itself. Everything but the name may be
// empty.
type Profile struct {
	Name           string
	NameAr         string
	RegistrationNo string
	VATNo          string
	City           string
	// PhoneCountry is the two-letter code of the country whose dialling code
	// stands before Phone.
	PhoneCountry string
	Phone        string
	// Logo is a small picture as a data URL.
	Logo   string
	Limits Limits
	// WarnPercent is the share of the time after which a warning is due.
	WarnPercent int

	UpdatedBy uuid.UUID
	// UpdatedAt is zero as long as nobody has saved anything.
	UpdatedAt time.Time
}

// Unsaved is the profile of a company that has not said anything yet.
func Unsaved(name string) *Profile {
	return &Profile{Name: name, PhoneCountry: "SA", Limits: Limits{Critical: 24, High: 48, Medium: 72, Low: 72}, WarnPercent: 75}
}

var (
	registrationNo = regexp.MustCompile(`^([0-9]{10})?$`)
	vatNo          = regexp.MustCompile(`^(3[0-9]{13}3)?$`)
	countryCode    = regexp.MustCompile(`^[A-Z]{2}$`)
	phoneNumber    = regexp.MustCompile(`^[0-9 ]{0,20}$`)
	picture        = regexp.MustCompile(`^data:image/(png|jpeg|webp|svg\+xml)[;,]`)
)

// Normalize trims the texts and reports everything that is wrong at once,
// keyed by the API name.
func (p *Profile) Normalize() error {
	for _, s := range []*string{&p.Name, &p.NameAr, &p.RegistrationNo, &p.VATNo, &p.City, &p.PhoneCountry, &p.Phone} {
		*s = strings.TrimSpace(*s)
	}
	fields := map[string]string{}
	if n := utf8.RuneCountInString(p.Name); n < 2 || n > maxText {
		fields["name"] = "must be between 2 and 120 characters"
	}
	if utf8.RuneCountInString(p.NameAr) > maxText {
		fields["name_ar"] = "must be at most 120 characters"
	}
	if !registrationNo.MatchString(p.RegistrationNo) {
		fields["registration_no"] = "must have 10 digits"
	}
	if !vatNo.MatchString(p.VATNo) {
		fields["vat_no"] = "must have 15 digits and start and end with 3"
	}
	if utf8.RuneCountInString(p.City) > maxText {
		fields["city"] = "must be at most 120 characters"
	}
	if !countryCode.MatchString(p.PhoneCountry) {
		fields["phone_country"] = "must be a two-letter country code"
	}
	if !phoneNumber.MatchString(p.Phone) {
		fields["phone"] = "must be digits, at most 20"
	}
	if p.Logo != "" && (len(p.Logo) > maxLogo || !picture.MatchString(p.Logo)) {
		fields["logo"] = "must be a PNG, JPEG, WebP or SVG as a data URL of at most 400 KB"
	}
	for name, hours := range map[string]int{"critical": p.Limits.Critical, "high": p.Limits.High, "medium": p.Limits.Medium, "low": p.Limits.Low} {
		if hours < 1 || hours > maxHours {
			fields["issue_hours."+name] = "must be between 1 and 720"
		}
	}
	if p.WarnPercent < 1 || p.WarnPercent > 99 {
		fields["warn_percent"] = "must be between 1 and 99"
	}
	if len(fields) > 0 {
		return ErrInvalid.WithFields(fields)
	}
	return nil
}
