// Package domain holds QMS issue rules. A QMS report is an Issue — one model.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	StatusPendingVerification = "pending_verification"
	StatusOpen                = "open"
	StatusAcknowledged        = "acknowledged"
	StatusInProgress          = "in_progress"
	StatusResolved            = "resolved"
	StatusClosed              = "closed"
	StatusRejected            = "rejected"

	// PublicMaxPhotoBytes is the HeadObject size gate for anonymous uploads (8 MiB).
	PublicMaxPhotoBytes = 8 << 20

	SeverityLow      = "low"
	SeverityNormal   = "normal"
	SeverityHigh     = "high"
	SeverityCritical = "critical"

	RecipientManager    = "manager"
	RecipientSupervisor = "region_supervisor"

	SourceStaff    = "staff"
	SourceQRPublic = "qr_public"

	MaxPublicPhotos = 3

	// Default role levels from identity DefaultRoles (names are tenant-local).
	LevelRegionSupervisor = 30
	LevelCampManager      = 40

	EventIssueOpened       = "qms.issue.opened"
	EventIssueAcknowledged = "qms.issue.acknowledged"
	EventIssueResolved     = "qms.issue.resolved"
	EventIssueClosed       = "qms.issue.closed"
	EventIssueRejected     = "qms.issue.rejected"
	EventIssueClassified   = "qms.issue.classified"
)

var (
	ErrIssueInvalid      = apperr.Invalid("qms_issue_invalid", "Issue data is invalid.")
	ErrIssueNotFound     = apperr.NotFound("qms_issue_not_found", "Issue not found.")
	ErrIssueClosed       = apperr.Conflict("qms_issue_closed", "Issue is already closed or rejected.")
	ErrTransition        = apperr.Conflict("qms_issue_transition_invalid", "This status change is not allowed.")
	ErrPhotoRequired     = apperr.Invalid("qms_issue_photo_required", "At least one photo attachment is required.")
	ErrQRRevoked         = apperr.Conflict("qms_qr_revoked", "This QR label has been revoked.")
	ErrQRNotReportable   = apperr.Invalid("qms_qr_not_reportable", "This QR cannot accept public reports.")
	ErrTooManyPhotos     = apperr.Invalid("qms_issue_too_many_photos", "Too many photo attachments.")
	ErrSessionRequired   = apperr.Unauthenticated("qms_session_required", "A QR report session is required.")
	ErrSessionInvalid    = apperr.Unauthenticated("qms_session_invalid", "QR report session is missing or already used.")
	ErrTurnstileFailed   = apperr.Invalid("qms_turnstile_failed", "Bot protection challenge failed.")
	ErrStrictChallenge   = apperr.Invalid("qms_strict_challenge_failed", "STRICT QR requires a valid environment code.")
	ErrRateLimitedPublic = apperr.RateLimited("qms_public_rate_limited", "Too many public report attempts.")
	ErrPhotoTooLarge     = apperr.Invalid("qms_photo_too_large", "Photo exceeds the maximum allowed size.")
	ErrPhotoNotImage     = apperr.Invalid("qms_photo_not_image", "Uploaded object is not a valid image.")
)

// ErrMediaRejected marks quarantine media that can never become a valid
// photo. Transient storage failures are deliberately not this error.
var ErrMediaRejected = errors.New("qms: quarantine media rejected")

// MaxVerifyAttempts bounds how long a public report waits for storage to
// recover before it is rejected.
const MaxVerifyAttempts = 10

// Attachment is a media object already uploaded via M6.
type Attachment struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	IssueID     uuid.UUID
	ObjectKey   string
	ContentType string
	UploadedBy  uuid.UUID // Nil for anonymous QR uploads.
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
	// Severity is what the reporter chose. TriageSeverity is the severity a
	// person set during classification; EffectiveSeverity prefers it when present.
	Severity       string
	TriageSeverity string
	Source         string
	Path           scope.Path
	AssetID        uuid.UUID
	PlaceCode      string
	ReportedBy     uuid.UUID // Nil when SourceQRPublic.
	QRLabelID      uuid.UUID // Set for SourceQRPublic.
	TaskID         uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time

	AcknowledgedAt *time.Time
	ResolvedAt     *time.Time
	ClosedAt       *time.Time

	// Category is "" until a person classifies the issue.
	Category       string
	Classification string

	// Quarantine retry bookkeeping for anonymous reports.
	VerifyAttempts int
	VerifyNextAt   *time.Time

	Attachments []Attachment
	Recipients  []Recipient
}

// EffectiveSeverity is the severity used for routing and SLA: the triaged one when a
// classification applied, otherwise the reporter's.
func (i *Issue) EffectiveSeverity() string {
	if i.TriageSeverity != "" {
		return i.TriageSeverity
	}
	return i.Severity
}

// CreateIssue validates a new staff-opened issue.
func CreateIssue(
	id, tenantID, reporter uuid.UUID,
	title, description, severity string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	now time.Time,
) (*Issue, error) {
	if reporter == uuid.Nil {
		return nil, ErrIssueInvalid
	}
	return buildIssue(id, tenantID, reporter, uuid.Nil, SourceStaff,
		title, description, severity, path, placeCode, assetID, photos, recipients, 0, now)
}

// CreatePublicIssue validates an anonymous QR-bound report (photo + description).
func CreatePublicIssue(
	id, tenantID, labelID uuid.UUID,
	title, description, severity string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	now time.Time,
) (*Issue, error) {
	if labelID == uuid.Nil {
		return nil, ErrIssueInvalid
	}
	description = strings.TrimSpace(description)
	if description == "" {
		return nil, ErrIssueInvalid.WithFields(map[string]string{
			"description": "required",
		})
	}
	title = strings.TrimSpace(title)
	if title == "" {
		code := strings.TrimSpace(placeCode)
		if code == "" {
			code = "site"
		}
		title = "Report · " + code
		if utf8.RuneCountInString(title) > 200 {
			title = string([]rune(title)[:200])
		}
	}
	return buildIssue(id, tenantID, uuid.Nil, labelID, SourceQRPublic,
		title, description, severity, path, placeCode, assetID, photos, recipients, MaxPublicPhotos, now)
}

func buildIssue(
	id, tenantID, reporter, labelID uuid.UUID, source string,
	title, description, severity string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	maxPhotos int, now time.Time,
) (*Issue, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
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
	if !validSeverity(severity) {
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
	if maxPhotos > 0 && len(photos) > maxPhotos {
		return nil, ErrTooManyPhotos.WithFields(map[string]string{
			"photos": fmt.Sprintf("at most %d", maxPhotos),
		})
	}
	if len(fields) > 0 {
		return nil, ErrIssueInvalid.WithFields(fields)
	}
	now = now.UTC()
	for i := range photos {
		photos[i].TenantID = tenantID
		photos[i].IssueID = id
		photos[i].UploadedBy = reporter
		photos[i].CreatedAt = now
		photos[i].ObjectKey = strings.TrimSpace(photos[i].ObjectKey)
		photos[i].ContentType = strings.TrimSpace(photos[i].ContentType)
	}
	status := StatusOpen
	if source == SourceQRPublic {
		status = StatusPendingVerification
	}
	return &Issue{
		ID: id, TenantID: tenantID, Title: title, Description: description,
		Status: status, Severity: severity, Source: source, Path: path, AssetID: assetID,
		PlaceCode: strings.TrimSpace(placeCode), ReportedBy: reporter, QRLabelID: labelID,
		Classification: ClassNone,
		CreatedAt:      now, UpdatedAt: now,
		Attachments: photos, Recipients: recipients,
	}, nil
}

func validSeverity(s string) bool {
	switch s {
	case SeverityLow, SeverityNormal, SeverityHigh, SeverityCritical:
		return true
	}
	return false
}

// PromoteVerified moves a quarantine-passed public issue into the staff inbox.
func (i *Issue) PromoteVerified(now time.Time) error {
	if i.Status != StatusPendingVerification {
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusOpen
	i.VerifyNextAt = nil
	i.UpdatedAt = t
	return nil
}

// FailVerification rejects a public issue whose media can never be verified.
func (i *Issue) FailVerification(now time.Time) error {
	if i.Status != StatusPendingVerification {
		return ErrTransition
	}
	t := now.UTC()
	i.Status = StatusRejected
	i.ClosedAt = &t
	i.VerifyNextAt = nil
	i.UpdatedAt = t
	return nil
}

// RecordVerifyRetry notes a transient verification failure and schedules the next try.
func (i *Issue) RecordVerifyRetry(now time.Time) {
	i.VerifyAttempts++
	t := now.UTC()
	next := t.Add(VerifyRetryDelay(i.VerifyAttempts))
	i.VerifyNextAt = &next
	i.UpdatedAt = t
}

// VerifyDue reports whether a pending report may be verified now.
func (i *Issue) VerifyDue(now time.Time) bool {
	return i.VerifyNextAt == nil || !now.Before(*i.VerifyNextAt)
}

// VerifyRetryDelay is the wait before the next attempt: 30s, doubling, capped at 10m.
func VerifyRetryDelay(attempts int) time.Duration {
	return backoff(30*time.Second, 10*time.Minute, attempts)
}

// backoff returns base * 2^(attempts-1), capped at limit.
func backoff(base, limit time.Duration, attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := base
	for i := 1; i < attempts && d < limit; i++ {
		d *= 2
	}
	if d > limit {
		return limit
	}
	return d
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
