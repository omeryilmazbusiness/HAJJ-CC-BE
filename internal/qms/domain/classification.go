package domain

import (
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// Categories are the triage buckets. The first six match the tent component
// types, so a classified issue can route to the contractor that owns the component.
const (
	CategoryStructure   = "structure"
	CategoryHVAC        = "hvac"
	CategoryElectrical  = "electrical"
	CategoryPlumbing    = "plumbing"
	CategoryLighting    = "lighting"
	CategoryFurnishing  = "furnishing"
	CategoryCleanliness = "cleanliness"
	CategorySafety      = "safety"
	CategoryOther       = "other"
)

// Classification states. Only "reviewed" means a person decided.
const (
	ClassNone     = "none"     // Not yet opened, so nothing to classify.
	ClassManual   = "manual"   // Opened and waiting for a person to classify it.
	ClassReviewed = "reviewed" // A person set the category and severity.
)

// ClassSourceHuman marks a classification record made by a person.
const ClassSourceHuman = "human"

var (
	// Categories is the fixed triage vocabulary.
	Categories = []string{
		CategoryStructure, CategoryHVAC, CategoryElectrical, CategoryPlumbing,
		CategoryLighting, CategoryFurnishing, CategoryCleanliness, CategorySafety, CategoryOther,
	}
	// Severities is the reporter's scale, reused for triage.
	Severities = []string{SeverityLow, SeverityNormal, SeverityHigh, SeverityCritical}

	ErrClassificationInvalid = apperr.Invalid("qms_classification_invalid", "Category or severity is not allowed.")
	ErrNotClassifiable       = apperr.Conflict("qms_issue_not_classifiable", "Issue is not ready for classification.")
	ErrClassificationNote    = apperr.Invalid("qms_classification_note_required", "A note is required to lower a critical severity.")
)

// MarkClassificationManual opens an issue for a person to classify. A decision
// a person already made is never overwritten.
func (i *Issue) MarkClassificationManual() {
	if i.Classification != ClassReviewed {
		i.Classification = ClassManual
	}
}

// ApplyHumanClassification records a person's category and severity. Lowering a
// critical issue needs a note, so the reason is on record.
func (i *Issue) ApplyHumanClassification(category, severity, note string, now time.Time) error {
	if i.Status == StatusPendingVerification || i.Status == StatusRejected {
		return ErrNotClassifiable
	}
	fields := map[string]string{}
	if !slices.Contains(Categories, category) {
		fields["category"] = "must be one of the triage categories"
	}
	if !slices.Contains(Severities, severity) {
		fields["severity"] = "must be low, normal, high or critical"
	}
	if len(fields) > 0 {
		return ErrClassificationInvalid.WithFields(fields)
	}
	if i.EffectiveSeverity() == SeverityCritical && severity != SeverityCritical && strings.TrimSpace(note) == "" {
		return ErrClassificationNote
	}
	i.Category = category
	i.TriageSeverity = severity
	i.Classification = ClassReviewed
	i.UpdatedAt = now.UTC()
	return nil
}

// ClassificationRecord is one row of the append-only classification history.
type ClassificationRecord struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	IssueID   uuid.UUID
	Source    string
	Category  string
	Severity  string
	Note      string
	ActorID   uuid.UUID
	CreatedAt time.Time
}
