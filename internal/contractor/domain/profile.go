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
	TradeGroup     string // empty while unknown
	Work           string
	LicenceNo      string
	UpdatedAt      time.Time
}

// The four groups of the contractor directory.
const (
	TradeStructuresHVAC      = "structures_hvac"
	TradeTextilesInteriors   = "textiles_interiors"
	TradeCateringDisposables = "catering_disposables"
	TradeSafetyHygiene       = "safety_hygiene"
)

// ProfileFields are the editable details of a profile, as received from a client.
type ProfileFields struct {
	LegalName      string
	RegistrationNo string
	TaxID          string
	ContactName    string
	ContactEmail   string
	ContactPhone   string
	Address        string
	Notes          string
	TradeGroup     string
	Work           string
	LicenceNo      string
}

// NewProfile validates and returns a contractor profile.
func NewProfile(tenantID, contractorID uuid.UUID, f ProfileFields, now time.Time) (Profile, error) {
	if tenantID == uuid.Nil || contractorID == uuid.Nil {
		return Profile{}, ErrProfileInvalid
	}
	fields := map[string]string{}
	p := Profile{
		TenantID:       tenantID,
		ContractorID:   contractorID,
		LegalName:      strings.TrimSpace(f.LegalName),
		RegistrationNo: strings.TrimSpace(f.RegistrationNo),
		TaxID:          strings.TrimSpace(f.TaxID),
		ContactName:    strings.TrimSpace(f.ContactName),
		ContactEmail:   strings.TrimSpace(f.ContactEmail),
		ContactPhone:   strings.TrimSpace(f.ContactPhone),
		Address:        strings.TrimSpace(f.Address),
		Notes:          strings.TrimSpace(f.Notes),
		TradeGroup:     strings.TrimSpace(f.TradeGroup),
		Work:           strings.TrimSpace(f.Work),
		LicenceNo:      strings.TrimSpace(f.LicenceNo),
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
	checkLen(fields, "work", p.Work, 200)
	checkLen(fields, "licence_no", p.LicenceNo, 100)
	switch p.TradeGroup {
	case "", TradeStructuresHVAC, TradeTextilesInteriors, TradeCateringDisposables, TradeSafetyHygiene:
	default:
		fields["trade_group"] = "must be structures_hvac, textiles_interiors, catering_disposables or safety_hygiene"
	}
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
