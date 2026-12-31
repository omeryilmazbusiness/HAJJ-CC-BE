// Package domain holds QMS issue rules. A QMS report is an Issue — one model.
package domain

import (
	"errors"
	"fmt"
	"slices"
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
	// StatusBlocked waits for the role in HeldBy.
	StatusBlocked = "blocked"
	// StatusResolved is work that waits for the review of the GPM.
	StatusResolved = "resolved"
	StatusClosed   = "closed"
	StatusRejected = "rejected"
	// StatusSuspicious is a public report above the hourly cap of its place. It
	// waits apart from the others until somebody has decided about it.
	StatusSuspicious = "suspicious"

	// PublicMaxPhotoBytes is the HeadObject size gate for anonymous uploads (8 MiB).
	PublicMaxPhotoBytes = 8 << 20
	// PublicMaxVideoBytes is the same gate for the short video of a report (60 MiB).
	PublicMaxVideoBytes = 60 << 20

	SeverityLow      = "low"
	SeverityNormal   = "normal"
	SeverityHigh     = "high"
	SeverityCritical = "critical"

	RecipientManager    = "manager"
	RecipientSupervisor = "region_supervisor"
	RecipientSectorGM   = "sector_gm"
	RecipientGPM        = "gpm"

	SourceStaff    = "staff"
	SourceQRPublic = "qr_public"

	MaxPublicPhotos = 3
	MaxPublicVideos = 1

	// WithdrawWithin is how long the person who scanned may take a report back.
	WithdrawWithin = 2 * time.Minute

	// Default role levels from identity DefaultRoles (names are tenant-local).
	LevelGPM              = 10
	LevelSectorGM         = 20
	LevelRegionSupervisor = 30
	LevelCampManager      = 40

	EventIssueOpened       = "qms.issue.opened"
	EventIssueAcknowledged = "qms.issue.acknowledged"
	EventIssueResolved     = "qms.issue.resolved"
	EventIssueReturned     = "qms.issue.returned"
	EventIssueBlocked      = "qms.issue.blocked"
	EventIssueClosed       = "qms.issue.closed"
	EventIssueRejected     = "qms.issue.rejected"
	EventIssueClassified   = "qms.issue.classified"
)

var (
	ErrIssueInvalid      = apperr.Invalid("qms_issue_invalid", "Issue data is invalid.")
	ErrIssueNotFound     = apperr.NotFound("qms_issue_not_found", "Issue not found.")
	ErrIssueExists       = apperr.Conflict("qms_issue_exists", "An issue with this id already exists.")
	ErrIssueClosed       = apperr.Conflict("qms_issue_closed", "Issue is already closed or rejected.")
	ErrTransition        = apperr.Conflict("qms_issue_transition_invalid", "This status change is not allowed.")
	ErrPhotoRequired     = apperr.Invalid("qms_issue_photo_required", "At least one photo attachment is required.")
	ErrQRRevoked         = apperr.Conflict("qms_qr_revoked", "This QR label has been revoked.")
	ErrQRNotReportable   = apperr.Invalid("qms_qr_not_reportable", "This QR cannot accept public reports.")
	ErrTooManyPhotos     = apperr.Invalid("qms_issue_too_many_photos", "Too many photo attachments.")
	ErrSessionRequired   = apperr.Unauthenticated("qms_session_required", "A QR report session is required.")
	ErrSessionInvalid    = apperr.Unauthenticated("qms_session_invalid", "QR report session is missing or already used.")
	ErrProofFailed       = apperr.Invalid("qms_proof_failed", "The proof of work is missing, wrong, too late or already used.")
	ErrStrictChallenge   = apperr.Invalid("qms_strict_challenge_failed", "STRICT QR requires a valid environment code.")
	ErrRateLimitedPublic = apperr.RateLimited("qms_public_rate_limited", "Too many public report attempts.")
	ErrPhotoTooLarge     = apperr.Invalid("qms_photo_too_large", "Photo exceeds the maximum allowed size.")
	ErrTooManyUploads    = apperr.RateLimited("qms_too_many_uploads", "This session has used all its uploads.")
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
	// Round is 0 for the pictures of the report, else the submission that they belong to.
	Round int
	// URL is a signed link to look at it, filled in when an issue is read.
	URL string
}

// IsVideo tells a short video from a photo.
func (a Attachment) IsVideo() bool { return strings.HasPrefix(a.ContentType, "video/") }

// Recipient is a manager or region supervisor notified about the issue.
type Recipient struct {
	UserID    uuid.UUID
	Kind      string
	CreatedAt time.Time
}

// Issue is a field-reported quality finding.
type Issue struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	// Number is short enough to say on the phone; storage counts it per company.
	Number int64
	Title  string
	// TitleAR is set when the title comes from a ready issue.
	TitleAR     string
	Description string
	// Item is the reported thing, one of ReadyItems, or empty.
	Item   string
	Status string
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

	// Reports is how many people reported the same problem. Storage counts them.
	Reports int

	// HeldBy is the level of the role that a blocked issue waits for, else 0.
	HeldBy int

	Attachments []Attachment
	Recipients  []Recipient
	// Log is every step after the report, the oldest first.
	Log []LogEntry

	// Names of the place, filled in when an issue is read.
	RegionName, CountryCode, CampName string
	TentNumber                        int
	// Contractor holds the part of the tent that the issue is about; nil when nobody does.
	Contractor *Contractor
}

// Contractor is whom to call about an issue.
type Contractor struct {
	ID          uuid.UUID
	Name, Phone string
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
	title, description, severity, item string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	now time.Time,
) (*Issue, error) {
	if reporter == uuid.Nil {
		return nil, ErrIssueInvalid
	}
	if len(photos) < 1 {
		return nil, ErrPhotoRequired
	}
	item = strings.TrimSpace(item)
	if err := checkItem(item); err != nil {
		return nil, err
	}
	issue, err := buildIssue(id, tenantID, reporter, uuid.Nil, SourceStaff,
		title, description, severity, path, placeCode, assetID, photos, recipients, now)
	if err != nil {
		return nil, err
	}
	issue.Item = item
	return issue, nil
}

func checkItem(item string) error {
	if item != "" && !slices.Contains(ReadyItems, item) {
		return ErrIssueInvalid.WithFields(map[string]string{"item": "is not a known thing"})
	}
	return nil
}

// PublicReport is what a person who scanned a sticker sends in.
type PublicReport struct {
	// Ready is the ready issue that was picked, or nil when the problem is a different one.
	Ready       *ReadyIssue
	Item        string
	Description string
	Severity    string
	Media       []Attachment
}

// CreatePublicIssue validates an anonymous QR-bound report. A ready issue says
// everything by itself and is open at once; any other problem needs a photo or a
// video, which are verified first.
func CreatePublicIssue(
	id, tenantID, labelID uuid.UUID, report PublicReport,
	path scope.Path, placeCode string, assetID uuid.UUID,
	recipients []Recipient, now time.Time,
) (*Issue, error) {
	if labelID == uuid.Nil {
		return nil, ErrIssueInvalid
	}
	item, titleAR, severity := strings.TrimSpace(report.Item), "", report.Severity
	code := strings.TrimSpace(placeCode)
	if code == "" {
		code = "site"
	}
	title := "Report · " + code
	if utf8.RuneCountInString(title) > 200 {
		title = string([]rune(title)[:200])
	}
	if r := report.Ready; r != nil {
		item, title, titleAR, severity = r.Item, r.Name, r.NameAR, r.Severity
	}
	if err := checkItem(item); err != nil {
		return nil, err
	}
	videos := 0
	for _, a := range report.Media {
		if a.IsVideo() {
			videos++
		}
	}
	if videos > MaxPublicVideos || len(report.Media)-videos > MaxPublicPhotos {
		return nil, ErrTooManyPhotos.WithFields(map[string]string{
			"photos": fmt.Sprintf("at most %d photos and %d video", MaxPublicPhotos, MaxPublicVideos),
		})
	}
	if report.Ready == nil && len(report.Media) == 0 {
		return nil, ErrPhotoRequired
	}
	issue, err := buildIssue(id, tenantID, uuid.Nil, labelID, SourceQRPublic,
		title, report.Description, severity, path, placeCode, assetID, report.Media, recipients, now)
	if err != nil {
		return nil, err
	}
	issue.Item, issue.TitleAR = item, titleAR
	if len(report.Media) > 0 {
		issue.Status = StatusPendingVerification
	} else {
		issue.MarkClassificationManual()
	}
	return issue, nil
}

// CheckWithdraw reports whether the person who scanned may still take the report back.
// Of a problem that others have reported too, only this one report goes, whatever has become of the issue.
func (i *Issue) CheckWithdraw(r Report, labelID uuid.UUID, now time.Time) error {
	if i.Source != SourceQRPublic || r.LabelID != labelID {
		return ErrIssueNotFound
	}
	untouched := i.Status == StatusOpen || i.Status == StatusPendingVerification || i.Status == StatusSuspicious
	if (i.Reports <= 1 && !untouched) || now.Sub(r.CreatedAt) > WithdrawWithin {
		return ErrTransition
	}
	return nil
}

// Report is one person's report. Several can stand behind one issue. Nothing about the person is kept.
type Report struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	IssueID   uuid.UUID
	LabelID   uuid.UUID
	CreatedAt time.Time
}

// Countable reports whether a second report with the same sticker and the same
// ready issue is the same problem: the sticker has to stand for one tent or thing.
func (i *Issue) Countable() bool {
	return i.TitleAR != "" && len(i.Attachments) == 0 && (i.Path.TentID != uuid.Nil || i.AssetID != uuid.Nil)
}

// Suspect sets a report apart that came above the cap of its place. A critical
// one, such as smoke, never waits.
func (i *Issue) Suspect() {
	if i.Status == StatusOpen && i.EffectiveSeverity() != SeverityCritical {
		i.Status = StatusSuspicious
	}
}

// Accept lets a suspicious report through to those who look after the place.
func (i *Issue) Accept(now time.Time) error {
	if i.Status != StatusSuspicious {
		return ErrTransition
	}
	i.Status = StatusOpen
	i.UpdatedAt = now.UTC()
	return nil
}

func buildIssue(
	id, tenantID, reporter, labelID uuid.UUID, source string,
	title, description, severity string,
	path scope.Path, placeCode string, assetID uuid.UUID,
	photos []Attachment, recipients []Recipient,
	now time.Time,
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
	return &Issue{
		ID: id, TenantID: tenantID, Title: title, Description: description,
		Status: StatusOpen, Severity: severity, Source: source, Path: path, AssetID: assetID,
		PlaceCode: strings.TrimSpace(placeCode), ReportedBy: reporter, QRLabelID: labelID,
		Classification: ClassNone, Reports: 1,
		CreatedAt: now, UpdatedAt: now,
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

func (i *Issue) Reject(now time.Time) error {
	switch i.Status {
	case StatusOpen, StatusAcknowledged, StatusSuspicious:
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
