package domain

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Document kinds for contractor compliance files.
const (
	DocCommercialReg = "commercial_registration"
	DocInsurance     = "insurance"
	DocLicense       = "license"
	DocContractPDF   = "contract_pdf"
	DocSafetyCert    = "safety_cert"
	DocOther         = "other"
)

var DocumentKinds = []string{
	DocCommercialReg, DocInsurance, DocLicense, DocContractPDF, DocSafetyCert, DocOther,
}

// Document is one compliance or commercial file belonging to a contractor.
type Document struct {
	ID           uuid.UUID
	TenantID     uuid.UUID
	ContractorID uuid.UUID
	Kind         string
	Title        string
	ObjectKey    string
	// URL is a signed link, filled in when papers are listed.
	URL         string
	ContentType string
	ExpiresOn   *time.Time
	UploadedBy  uuid.UUID
	CreatedAt   time.Time
}

// NewDocument validates and builds a contractor document record.
func NewDocument(
	id, tenantID, contractorID, uploadedBy uuid.UUID,
	kind, title, objectKey, contentType string,
	expiresOn *time.Time, now time.Time,
) (*Document, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || contractorID == uuid.Nil || uploadedBy == uuid.Nil {
		return nil, ErrDocumentInvalid
	}
	fields := map[string]string{}
	kind = strings.TrimSpace(kind)
	title = strings.TrimSpace(title)
	objectKey = strings.TrimSpace(objectKey)
	contentType = strings.TrimSpace(contentType)

	if !slices.Contains(DocumentKinds, kind) {
		fields["kind"] = "must be commercial_registration, insurance, license, contract_pdf, safety_cert or other"
	}
	if n := utf8.RuneCountInString(title); n < 1 || n > 200 {
		fields["title"] = "must be between 1 and 200 characters"
	}
	if n := utf8.RuneCountInString(objectKey); n < 1 || n > 512 {
		fields["object_key"] = "must be between 1 and 512 characters"
	}
	if len(fields) > 0 {
		return nil, ErrDocumentInvalid.WithFields(fields)
	}
	var exp *time.Time
	if expiresOn != nil && !expiresOn.IsZero() {
		d := dayUTC(*expiresOn)
		exp = &d
	}
	return &Document{
		ID: id, TenantID: tenantID, ContractorID: contractorID,
		Kind: kind, Title: title, ObjectKey: objectKey, ContentType: contentType,
		ExpiresOn: exp, UploadedBy: uploadedBy, CreatedAt: now.UTC(),
	}, nil
}

// Expired reports whether the document has an expiry date strictly before today (UTC).
func (d *Document) Expired(now time.Time) bool {
	if d.ExpiresOn == nil {
		return false
	}
	return d.ExpiresOn.Before(dayUTC(now))
}
