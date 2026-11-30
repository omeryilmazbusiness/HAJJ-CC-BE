// Package domain models a tenant: one customer company running its own,
// fully isolated Hajj operation on the platform.
package domain

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

// Status is the lifecycle state of a tenant.
type Status string

const (
	// StatusActive tenants are served normally.
	StatusActive Status = "active"
	// StatusSuspended tenants keep their data but every request is refused.
	StatusSuspended Status = "suspended"
	// StatusArchived is terminal: the tenant looks as if it never existed,
	// while its data and slug are retained.
	StatusArchived Status = "archived"
)

var (
	ErrNotFound          = apperr.NotFound("tenant_not_found", "Tenant not found.")
	ErrSuspended         = apperr.Forbidden("tenant_suspended", "This tenant is suspended.")
	ErrSlugTaken         = apperr.Conflict("tenant_slug_taken", "A tenant with this slug already exists.")
	ErrInvalid           = apperr.Invalid("tenant_invalid", "Tenant data is invalid.")
	ErrInvalidTransition = apperr.Conflict("tenant_invalid_status_transition", "The tenant cannot change to the requested status.")
)

const (
	minNameLength = 2
	maxNameLength = 120
)

// Tenant is the aggregate root of the tenancy module. Fields are unexported so
// that every change goes through a method that keeps the invariants.
type Tenant struct {
	id        uuid.UUID
	slug      Slug
	name      string
	status    Status
	locale    Locale
	timezone  string
	createdAt time.Time
	updatedAt time.Time
}

// NewTenantParams is the raw input for NewTenant.
type NewTenantParams struct {
	ID       uuid.UUID
	Slug     string
	Name     string
	Locale   string
	Timezone string
	Now      time.Time
}

// NewTenant validates p and returns an active tenant. All invalid fields are
// reported together, keyed by their API name.
func NewTenant(p NewTenantParams) (*Tenant, error) {
	if p.ID == uuid.Nil {
		return nil, errors.New("tenant: id is required")
	}
	fields := map[string]string{}

	slug, err := ParseSlug(p.Slug)
	if err != nil {
		fields["slug"] = err.Error()
	}
	name := strings.TrimSpace(p.Name)
	if n := utf8.RuneCountInString(name); n < minNameLength || n > maxNameLength {
		fields["name"] = "must be between 2 and 120 characters"
	}
	locale, err := ParseLocale(p.Locale)
	if err != nil {
		fields["default_locale"] = err.Error()
	}
	if err := validateTimezone(p.Timezone); err != nil {
		fields["timezone"] = err.Error()
	}
	if len(fields) > 0 {
		return nil, ErrInvalid.WithFields(fields)
	}

	now := storable(p.Now)
	return &Tenant{
		id:        p.ID,
		slug:      slug,
		name:      name,
		status:    StatusActive,
		locale:    locale,
		timezone:  p.Timezone,
		createdAt: now,
		updatedAt: now,
	}, nil
}

func (t *Tenant) ID() uuid.UUID  { return t.id }
func (t *Tenant) Slug() Slug     { return t.slug }
func (t *Tenant) Status() Status { return t.status }

// EnsureServable reports why requests for this tenant must be refused, or nil.
// An archived tenant is indistinguishable from one that never existed.
func (t *Tenant) EnsureServable() error {
	switch t.status {
	case StatusActive:
		return nil
	case StatusSuspended:
		return ErrSuspended
	default:
		return ErrNotFound
	}
}

// Suspend stops serving an active tenant without touching its data.
func (t *Tenant) Suspend(now time.Time) error {
	return t.transition(StatusSuspended, now, StatusActive)
}

// Activate resumes a suspended tenant.
func (t *Tenant) Activate(now time.Time) error {
	return t.transition(StatusActive, now, StatusSuspended)
}

// Archive retires a tenant for good. There is no way back.
func (t *Tenant) Archive(now time.Time) error {
	return t.transition(StatusArchived, now, StatusActive, StatusSuspended)
}

func (t *Tenant) transition(to Status, now time.Time, from ...Status) error {
	for _, allowed := range from {
		if t.status == allowed {
			t.status = to
			t.updatedAt = storable(now)
			return nil
		}
	}
	return ErrInvalidTransition.WithMessage(
		"A tenant that is " + string(t.status) + " cannot become " + string(to) + ".")
}

// Snapshot is the plain-data form of a Tenant, for persistence and DTOs.
type Snapshot struct {
	ID        uuid.UUID
	Slug      Slug
	Name      string
	Status    Status
	Locale    Locale
	Timezone  string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (t *Tenant) Snapshot() Snapshot {
	return Snapshot{
		ID:        t.id,
		Slug:      t.slug,
		Name:      t.name,
		Status:    t.status,
		Locale:    t.locale,
		Timezone:  t.timezone,
		CreatedAt: t.createdAt,
		UpdatedAt: t.updatedAt,
	}
}

// Rehydrate rebuilds a Tenant from stored state. It does not validate: it is
// for repositories loading what NewTenant and the methods above produced.
func Rehydrate(s Snapshot) *Tenant {
	return &Tenant{
		id:        s.ID,
		slug:      s.Slug,
		name:      s.Name,
		status:    s.Status,
		locale:    s.Locale,
		timezone:  s.Timezone,
		createdAt: s.CreatedAt.UTC(),
		updatedAt: s.UpdatedAt.UTC(),
	}
}

// storable normalises a timestamp to what PostgreSQL stores (UTC, microsecond
// precision) so that a tenant equals itself after a round trip.
func storable(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}

func validateTimezone(name string) error {
	// LoadLocation accepts "" (UTC) and "Local" (the server's zone); neither
	// is a deliberate choice of where the operation runs.
	if name == "" || name == "Local" {
		return errors.New("must be an IANA time zone such as Asia/Riyadh")
	}
	if _, err := time.LoadLocation(name); err != nil {
		return errors.New("must be an IANA time zone such as Asia/Riyadh")
	}
	return nil
}
