// Package domain holds QMS issue rules. A QMS report is an Issue — one model.
package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	StatusOpen         = "open"
	StatusAcknowledged = "acknowledged"
	StatusInProgress   = "in_progress"
	StatusResolved     = "resolved"
	StatusClosed       = "closed"
	StatusRejected     = "rejected"

	SeverityLow      = "low"
	SeverityNormal   = "normal"
	SeverityHigh     = "high"
	SeverityCritical = "critical"

	RecipientManager    = "manager"
	RecipientSupervisor = "region_supervisor"

	// Default role levels from identity DefaultRoles (names are tenant-local).
	LevelRegionSupervisor = 30
	LevelCampManager      = 40

	EventIssueOpened       = "qms.issue.opened"
	EventIssueAcknowledged = "qms.issue.acknowledged"
	EventIssueResolved     = "qms.issue.resolved"
	EventIssueClosed       = "qms.issue.closed"
	EventIssueRejected     = "qms.issue.rejected"
)

var (
	ErrIssueInvalid   = apperr.Invalid("qms_issue_invalid", "Issue data is invalid.")
	ErrIssueNotFound  = apperr.NotFound("qms_issue_not_found", "Issue not found.")
	ErrIssueClosed    = apperr.Conflict("qms_issue_closed", "Issue is already closed or rejected.")
	ErrTransition     = apperr.Conflict("qms_issue_transition_invalid", "This status change is not allowed.")
	ErrPhotoRequired  = apperr.Invalid("qms_issue_photo_required", "At least one photo attachment is required.")
)

// Attachment is a media object already uploaded via M6.
type Attachment struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	IssueID     uuid.UUID
	ObjectKey   string
	ContentType string
	UploadedBy  uuid.UUID
	CreatedAt   time.Time
}

// Recipient is a manager or region supervisor notified about the issue.
type Recipient struct {
	UserID    uuid.UUID
	Kind      string
	CreatedAt time.Time
}

// Issue is a field-reported quality finding.
type Issue struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	Title       string
	Description string
	Status      string
	Severity    string
	Path        scope.Path
	AssetID     uuid.UUID
	PlaceCode   string
	ReportedBy  uuid.UUID
	TaskID      uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
	AcknowledgedAt *time.Time
	ResolvedAt     *time.Time
	ClosedAt       *time.Time

	Attachments []Attachment
	Recipients  []Recipient
}

// CreateIssue validates a new open issue.
func CreateIssue(
	id, tenantID, reporter uuid.UUID,
	title, description, severity string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	now time.Time,
) (*Issue, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || reporter == uuid.Nil {
		return nil, ErrIssueInvalid
	}
	fields := map[string]string{}
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n < 1 || n > 200 {
		fields["title"] = "must be between 1 and 200 characters"
	}
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > 4000 {
		fields["description"] = "must be at most 4000 characters"
	}
	severity = strings.TrimSpace(severity)
	if severity == "" {
		severity = SeverityNormal
	}
	switch severity {
	case SeverityLow, SeverityNormal, SeverityHigh, SeverityCritical:
	default:
		fields["severity"] = "must be low, normal, high or critical"
	}
	if path.CampID == uuid.Nil && path.RegionID == uuid.Nil {
		fields["scope"] = "must be at least a region or camp"
	}
	if path.TentID != uuid.Nil && path.CampID == uuid.Nil {
		fields["tent_id"] = "requires camp"
	}
	if len(photos) < 1 {
		return nil, ErrPhotoRequired
	}
	if len(fields) > 0 {
		return nil, ErrIssueInvalid.WithFields(fields)
	}
	now = now.UTC()
	for i := range photos {
		photos[i].ID = photos[i].ID
		photos[i].TenantID = tenantID
		photos[i].IssueID = id
		photos[i].UploadedBy = reporter
		photos[i].CreatedAt = now
		photos[i].ObjectKey = strings.TrimSpace(photos[i].ObjectKey)
		photos[i].ContentType = strings.TrimSpace(photos[i].ContentType)
	}
	return &Issue{
		ID: id, TenantID: tenantID, Title: title, Description: description,
		Status: StatusOpen, Severity: severity, Path: path, AssetID: assetID,
		PlaceCode: strings.TrimSpace(placeCode), ReportedBy: reporter,
		CreatedAt: now, UpdatedAt: now,
		Attachments: photos, Recipients: recipients,
	}, nil
}

func (i *Issue) Acknowledge(now time.Time) error {
	if i.Status != StatusOpen {
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusAcknowledged
	i.AcknowledgedAt = &t
	i.UpdatedAt = t
	return nil
}

func (i *Issue) Start(now time.Time) error {
	switch i.Status {
	case StatusOpen, StatusAcknowledged:
	default:
		return ErrTransition
	}
	t := now.UTC()
	if i.AcknowledgedAt == nil {
		i.AcknowledgedAt = &t
	}
	i.Status = StatusInProgress
	i.UpdatedAt = t
	return nil
}

func (i *Issue) Resolve(now time.Time) error {
	if i.Status != StatusInProgress && i.Status != StatusAcknowledged {
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusResolved
	i.ResolvedAt = &t
	i.UpdatedAt = t
	return nil
}

func (i *Issue) Close(now time.Time) error {
	if i.Status != StatusResolved {
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusClosed
	i.ClosedAt = &t
	i.UpdatedAt = t
	return nil
}

func (i *Issue) Reject(now time.Time) error {
	switch i.Status {
	case StatusOpen, StatusAcknowledged:
	default:
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusRejected
	i.ClosedAt = &t
	i.UpdatedAt = t
	return nil
}

func (i *Issue) Terminal() bool {
	return i.Status == StatusClosed || i.Status == StatusRejected
}
