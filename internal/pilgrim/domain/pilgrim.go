package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	GuideSchedule   = "schedule"
	GuideEmergency  = "emergency"
	GuideAmenities  = "amenities"
	GuideDirections = "directions"
	GuideGeneral    = "general"

	ReqWater         = "water"
	ReqBlanket       = "blanket"
	ReqCleaning      = "cleaning"
	ReqMedical       = "medical"
	ReqAccessibility = "accessibility"
	ReqMaintenance   = "maintenance"
	ReqOther         = "other"

	StatusOpen       = "open"
	StatusInProgress = "in_progress"
	StatusFulfilled  = "fulfilled"
	StatusCancelled  = "cancelled"
)

// Session represents a pilgrim's QR-bound sofa/tent session.
type Session struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	QRLabelID uuid.UUID
	Path      scope.Path
	TentID    uuid.UUID
	PlaceCode string
	ExpiresAt time.Time
}

// Guide is an informational card shown to pilgrims (company-wide or camp-specific).
type Guide struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	CampID    *uuid.UUID
	Category  string
	Locale    string
	Title     string
	Body      string
	SortOrder int
	Active    bool
	CreatedBy uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Request is a service request submitted by a pilgrim from their tent/sofa.
type Request struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	SessionID      uuid.UUID
	Path           scope.Path
	TentID         uuid.UUID
	PlaceCode      string
	Category       string
	Note           string
	Status         string
	HandledBy      *uuid.UUID
	ResolutionNote string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ResolvedAt     *time.Time
}

func NewGuide(
	id, tenantID, createdBy uuid.UUID,
	campID *uuid.UUID,
	category, locale, title, body string,
	sortOrder int,
	now time.Time,
) (*Guide, error) {
	now = now.UTC()
	category = strings.ToLower(strings.TrimSpace(category))
	locale = strings.ToLower(strings.TrimSpace(locale))
	if locale == "" {
		locale = "ar"
	}
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)

	fields := validateGuide(category, locale, title, body)
	if len(fields) > 0 {
		return nil, ErrGuideInvalid.WithFields(fields)
	}
	return &Guide{
		ID:        id,
		TenantID:  tenantID,
		CampID:    campID,
		Category:  category,
		Locale:    locale,
		Title:     title,
		Body:      body,
		SortOrder: sortOrder,
		Active:    true,
		CreatedBy: createdBy,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func (g *Guide) Update(category, locale, title, body string, sortOrder int, active bool, now time.Time) error {
	category = strings.ToLower(strings.TrimSpace(category))
	locale = strings.ToLower(strings.TrimSpace(locale))
	if locale == "" {
		locale = g.Locale
	}
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)

	fields := validateGuide(category, locale, title, body)
	if len(fields) > 0 {
		return ErrGuideInvalid.WithFields(fields)
	}
	g.Category = category
	g.Locale = locale
	g.Title = title
	g.Body = body
	g.SortOrder = sortOrder
	g.Active = active
	g.UpdatedAt = now.UTC()
	return nil
}

func NewRequest(id uuid.UUID, s *Session, category, note string, now time.Time) (*Request, error) {
	now = now.UTC()
	category = strings.ToLower(strings.TrimSpace(category))
	note = strings.TrimSpace(note)

	fields := map[string]string{}
	if !ValidRequestCategory(category) {
		fields["category"] = "must be water, blanket, cleaning, medical, accessibility, maintenance or other"
	}
	if len(note) > 1000 {
		fields["note"] = "must be at most 1000 characters"
	}
	if len(fields) > 0 {
		return nil, ErrRequestInvalid.WithFields(fields)
	}

	return &Request{
		ID:        id,
		TenantID:  s.TenantID,
		SessionID: s.ID,
		Path:      s.Path,
		TentID:    s.TentID,
		PlaceCode: s.PlaceCode,
		Category:  category,
		Note:      note,
		Status:    StatusOpen,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func (r *Request) Start(actorID uuid.UUID, now time.Time) error {
	if r.Status != StatusOpen {
		return ErrRequestState
	}
	r.Status = StatusInProgress
	r.HandledBy = &actorID
	r.UpdatedAt = now.UTC()
	return nil
}

func (r *Request) Fulfill(actorID uuid.UUID, resolutionNote string, now time.Time) error {
	if r.Status != StatusOpen && r.Status != StatusInProgress {
		return ErrRequestState
	}
	t := now.UTC()
	r.Status = StatusFulfilled
	r.HandledBy = &actorID
	r.ResolutionNote = strings.TrimSpace(resolutionNote)
	r.UpdatedAt = t
	r.ResolvedAt = &t
	return nil
}

func (r *Request) Cancel(actorID uuid.UUID, resolutionNote string, now time.Time) error {
	if r.Status != StatusOpen && r.Status != StatusInProgress {
		return ErrRequestState
	}
	t := now.UTC()
	r.Status = StatusCancelled
	r.HandledBy = &actorID
	r.ResolutionNote = strings.TrimSpace(resolutionNote)
	r.UpdatedAt = t
	r.ResolvedAt = &t
	return nil
}

func ValidGuideCategory(c string) bool {
	switch c {
	case GuideSchedule, GuideEmergency, GuideAmenities, GuideDirections, GuideGeneral:
		return true
	default:
		return false
	}
}

func ValidRequestCategory(c string) bool {
	switch c {
	case ReqWater, ReqBlanket, ReqCleaning, ReqMedical, ReqAccessibility, ReqMaintenance, ReqOther:
		return true
	default:
		return false
	}
}

func ValidRequestStatus(s string) bool {
	switch s {
	case StatusOpen, StatusInProgress, StatusFulfilled, StatusCancelled:
		return true
	default:
		return false
	}
}

func validateGuide(category, locale, title, body string) map[string]string {
	fields := map[string]string{}
	if !ValidGuideCategory(category) {
		fields["category"] = "must be schedule, emergency, amenities, directions or general"
	}
	if len(locale) < 2 || len(locale) > 10 {
		fields["locale"] = "must be between 2 and 10 characters"
	}
	if len(title) < 1 || len(title) > 200 {
		fields["title"] = "must be between 1 and 200 characters"
	}
	if len(body) < 1 || len(body) > 4000 {
		fields["body"] = "must be between 1 and 4000 characters"
	}
	return fields
}
