package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Profile holds the extended company details of a contractor.
type Profile struct {
	TenantID       uuid.UUID
	ContractorID   uuid.UUID
	LegalName      string
	RegistrationNo string
	TaxID          string
	ContactName    string
	ContactEmail   string
	ContactPhone   string
	Address        string
	Notes          string
	UpdatedAt      time.Time
}

// NewProfile validates and returns a contractor profile.
func NewProfile(
	tenantID, contractorID uuid.UUID,
	legalName, registrationNo, taxID, contactName, contactEmail, contactPhone, address, notes string,
	now time.Time,
) (Profile, error) {
	if tenantID == uuid.Nil || contractorID == uuid.Nil {
		return Profile{}, ErrProfileInvalid
	}
	fields := map[string]string{}
	p := Profile{
		TenantID:       tenantID,
		ContractorID:   contractorID,
		LegalName:      strings.TrimSpace(legalName),
		RegistrationNo: strings.TrimSpace(registrationNo),
		TaxID:          strings.TrimSpace(taxID),
		ContactName:    strings.TrimSpace(contactName),
		ContactEmail:   strings.TrimSpace(contactEmail),
		ContactPhone:   strings.TrimSpace(contactPhone),
		Address:        strings.TrimSpace(address),
		Notes:          strings.TrimSpace(notes),
		UpdatedAt:      now.UTC(),
	}
	checkLen(fields, "legal_name", p.LegalName, 200)
	checkLen(fields, "registration_no", p.RegistrationNo, 100)
	checkLen(fields, "tax_id", p.TaxID, 100)
	checkLen(fields, "contact_name", p.ContactName, 160)
	checkLen(fields, "contact_email", p.ContactEmail, 160)
	checkLen(fields, "contact_phone", p.ContactPhone, 60)
	checkLen(fields, "address", p.Address, 500)
	checkLen(fields, "notes", p.Notes, 2000)
	if p.ContactEmail != "" && !strings.Contains(p.ContactEmail, "@") {
		fields["contact_email"] = "must be a valid e-mail address"
	}
	if len(fields) > 0 {
		return Profile{}, ErrProfileInvalid.WithFields(fields)
	}
	return p, nil
}

func checkLen(fields map[string]string, name, v string, max int) {
	if utf8.RuneCountInString(v) > max {
		fields[name] = "exceeds maximum length"
	}
}
