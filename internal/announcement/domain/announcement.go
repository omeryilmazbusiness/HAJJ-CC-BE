package domain

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	PriorityNormal = "normal"
	PriorityUrgent = "urgent"

	StatusDraft     = "draft"
	StatusPublished = "published"
	StatusArchived  = "archived"

	TargetCompany = "company"
	TargetSector  = "sector"
	TargetRegion  = "region"
	TargetCamp    = "camp"
	TargetDirect  = "direct"
)

// Announcement is an operational broadcast targeted to a scope or direct recipients.
type Announcement struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	Title       string
	Body        string
	Priority    string
	Status      string
	ScopeKind   string
	Path        scope.Path
	CreatedBy   uuid.UUID
	PublishedAt *time.Time
	ArchivedAt  *time.Time
	ExpiresAt   *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Recipient is a user targeted by a published announcement and their acknowledgement status.
type Recipient struct {
	UserID         uuid.UUID
	FullName       string
	Email          string
	AcknowledgedAt *time.Time
}

// ReceiptSummary aggregates acknowledgement progress for an announcement.
type ReceiptSummary struct {
	Total        int
	Acknowledged int
	Pending      int
}

// FeedItem is a published announcement as seen in a recipient's inbox.
type FeedItem struct {
	Announcement   Announcement
	AcknowledgedAt *time.Time
}

// New constructs a validated draft Announcement.
func New(
	id, tenantID, createdBy uuid.UUID,
	title, body, priority, scopeKind string,
	path scope.Path,
	expiresAt *time.Time,
	now time.Time,
) (*Announcement, error) {
	now = now.UTC()
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	priority = strings.ToLower(strings.TrimSpace(priority))
	if priority == "" {
		priority = PriorityNormal
	}
	scopeKind = strings.ToLower(strings.TrimSpace(scopeKind))

	fields := validateContent(title, body, priority, expiresAt, now)
	validateTarget(fields, scopeKind, path)
	if len(fields) > 0 {
		return nil, ErrAnnouncementInvalid.WithFields(fields)
	}

	var exp *time.Time
	if expiresAt != nil {
		t := expiresAt.UTC()
		exp = &t
	}

	return &Announcement{
		ID:        id,
		TenantID:  tenantID,
		Title:     title,
		Body:      body,
		Priority:  priority,
		Status:    StatusDraft,
		ScopeKind: scopeKind,
		Path:      path,
		CreatedBy: createdBy,
		ExpiresAt: exp,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// Update edits a draft announcement's content. Published or archived announcements are immutable.
func (a *Announcement) Update(title, body, priority string, expiresAt *time.Time, now time.Time) error {
	if a.Status != StatusDraft {
		return ErrAnnouncementState
	}
	now = now.UTC()
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	priority = strings.ToLower(strings.TrimSpace(priority))
	if priority == "" {
		priority = a.Priority
	}

	fields := validateContent(title, body, priority, expiresAt, now)
	if len(fields) > 0 {
		return ErrAnnouncementInvalid.WithFields(fields)
	}

	a.Title = title
	a.Body = body
	a.Priority = priority
	if expiresAt != nil {
		t := expiresAt.UTC()
		a.ExpiresAt = &t
	} else {
		a.ExpiresAt = nil
	}
	a.UpdatedAt = now
	return nil
}

// Publish transitions a draft announcement to published.
func (a *Announcement) Publish(now time.Time) error {
	if a.Status != StatusDraft {
		return ErrAnnouncementState
	}
	t := now.UTC()
	a.Status = StatusPublished
	a.PublishedAt = &t
	a.UpdatedAt = t
	return nil
}

// Archive transitions a draft or published announcement to archived.
func (a *Announcement) Archive(now time.Time) error {
	if a.Status == StatusArchived {
		return ErrAnnouncementState
	}
	t := now.UTC()
	a.Status = StatusArchived
	a.ArchivedAt = &t
	a.UpdatedAt = t
	return nil
}

// ValidPriority reports whether p is a known announcement priority.
func ValidPriority(p string) bool {
	return p == PriorityNormal || p == PriorityUrgent
}

// ValidStatus reports whether s is a known announcement status.
func ValidStatus(s string) bool {
	return s == StatusDraft || s == StatusPublished || s == StatusArchived
}

// ValidTarget reports whether k is a known targeting kind.
func ValidTarget(k string) bool {
	switch k {
	case TargetCompany, TargetSector, TargetRegion, TargetCamp, TargetDirect:
		return true
	default:
		return false
	}
}

func validateContent(title, body, priority string, expiresAt *time.Time, now time.Time) map[string]string {
	fields := map[string]string{}
	if n := utf8.RuneCountInString(title); n < 1 || n > 200 {
		fields["title"] = "must be between 1 and 200 characters"
	}
	if n := utf8.RuneCountInString(body); n < 1 || n > 8000 {
		fields["body"] = "must be between 1 and 8000 characters"
	}
	if !ValidPriority(priority) {
		fields["priority"] = "must be normal or urgent"
	}
	if expiresAt != nil && !expiresAt.UTC().After(now) {
		fields["expires_at"] = "must be in the future"
	}
	return fields
}

func validateTarget(fields map[string]string, scopeKind string, path scope.Path) {
	if !ValidTarget(scopeKind) {
		fields["scope_kind"] = "must be company, sector, region, camp or direct"
		return
	}
	switch scopeKind {
	case TargetCompany, TargetDirect:
		if path.SectorID != uuid.Nil || path.RegionID != uuid.Nil || path.CampID != uuid.Nil {
			fields["scope"] = "must be empty for company or direct announcements"
		}
	case TargetSector:
		if path.SectorID == uuid.Nil || path.RegionID != uuid.Nil || path.CampID != uuid.Nil {
			fields["sector_id"] = "sector_id is required and deeper scope ids must be empty"
		}
	case TargetRegion:
		if path.SectorID == uuid.Nil || path.RegionID == uuid.Nil || path.CampID != uuid.Nil {
			fields["region_id"] = "sector_id and region_id are required"
		}
	case TargetCamp:
		if path.SectorID == uuid.Nil || path.RegionID == uuid.Nil || path.CampID == uuid.Nil {
			fields["camp_id"] = "sector_id, region_id and camp_id are required"
		}
	}
}
