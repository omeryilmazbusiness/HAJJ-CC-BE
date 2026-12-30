package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Evidence kinds until Media owns typed uploads.
const (
	EvidencePhoto    = "photo"
	EvidenceDocument = "document"
)

var errEvidenceIDs = errors.New("work: evidence id, tenant id, task id and unit id are required")

// TaskEvidence is a proof artifact attached to one task unit (photo before RTT).
// object_key is an opaque storage reference; M6 replaces client-supplied keys
// with server-issued presigned uploads.
type TaskEvidence struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	TaskID      uuid.UUID
	UnitID      uuid.UUID
	Kind        string
	ObjectKey   string
	ContentType string
	UploadedBy  uuid.UUID
	CreatedAt   time.Time
	// URL is a signed link to look at it, filled in when evidence is listed.
	URL string
}

// NewTaskEvidence validates and builds an evidence row for a unit.
func NewTaskEvidence(id, tenantID, taskID, unitID, uploadedBy uuid.UUID, kind, objectKey, contentType string, now time.Time) (*TaskEvidence, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || taskID == uuid.Nil || unitID == uuid.Nil || uploadedBy == uuid.Nil {
		return nil, errEvidenceIDs
	}
	fields := map[string]string{}
	switch kind {
	case EvidencePhoto, EvidenceDocument:
	default:
		fields["kind"] = "must be photo or document"
	}
	objectKey = strings.TrimSpace(objectKey)
	if n := utf8.RuneCountInString(objectKey); n < 1 || n > 512 {
		fields["object_key"] = "must be between 1 and 512 characters"
	}
	contentType = strings.TrimSpace(contentType)
	if utf8.RuneCountInString(contentType) > 120 {
		fields["content_type"] = "must be at most 120 characters"
	}
	if len(fields) > 0 {
		return nil, ErrEvidenceInvalid.WithFields(fields)
	}
	return &TaskEvidence{
		ID: id, TenantID: tenantID, TaskID: taskID, UnitID: unitID, Kind: kind,
		ObjectKey: objectKey, ContentType: contentType, UploadedBy: uploadedBy,
		CreatedAt: storable(now),
	}, nil
}

// EnsureMayCheck refuses to let somebody check work that they did themselves
// or that somebody above them did.
func EnsureMayCheck(actor uuid.UUID, above, did []uuid.UUID) error {
	for _, who := range did {
		if who == actor || slices.Contains(above, who) {
			return ErrCheckForbidden
		}
	}
	return nil
}
