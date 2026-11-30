package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

var now = time.Date(2026, 5, 20, 9, 30, 0, 123456789, time.FixedZone("AST", 3*60*60))

func validParams() domain.NewTenantParams {
	return domain.NewTenantParams{
		ID:       uuid.Must(uuid.NewV7()),
		Slug:     "peken-fonten",
		Name:     "  Peken & Fonten  ",
		Locale:   "tr",
		Timezone: "Asia/Riyadh",
		Now:      now,
	}
}

func TestParseSlug(t *testing.T) {
	valid := []string{"abc", "peken-fonten", "a1b", "hajj360", strings.Repeat("a", 63)}
	for _, raw := range valid {
		if _, err := domain.ParseSlug(raw); err != nil {
			t.Errorf("ParseSlug(%q) = %v, want valid", raw, err)
		}
	}
	invalid := []string{
		"", "ab", strings.Repeat("a", 64), // length
		"Acme", "acme corp", "acme_corp", "açme", "acme.io", // characters
		"-acme", "acme-", "ac--me", // hyphen placement
		"www", "api", "admin", "platform", // reserved
	}
	for _, raw := range invalid {
		if _, err := domain.ParseSlug(raw); err == nil {
			t.Errorf("ParseSlug(%q) accepted, want rejected", raw)
		}
	}
}

func TestNewTenant(t *testing.T) {
	tenant, err := domain.NewTenant(validParams())
	if err != nil {
		t.Fatalf("NewTenant: %v", err)
	}
	s := tenant.Snapshot()
	if s.Status != domain.StatusActive {
		t.Errorf("status = %q, want active", s.Status)
	}
	if s.Name != "Peken & Fonten" {
		t.Errorf("name = %q, want it trimmed", s.Name)
	}
	// Timestamps are stored in UTC at microsecond precision.
	want := time.Date(2026, 5, 20, 6, 30, 0, 123456000, time.UTC)
	if !s.CreatedAt.Equal(want) || s.CreatedAt.Location() != time.UTC || s.CreatedAt.Nanosecond() != 123456000 {
		t.Errorf("created_at = %v, want %v", s.CreatedAt, want)
	}
	if !s.UpdatedAt.Equal(s.CreatedAt) {
		t.Errorf("updated_at = %v, want created_at", s.UpdatedAt)
	}
}

func TestNewTenantReportsEveryInvalidField(t *testing.T) {
	p := validParams()
	p.Slug, p.Name, p.Locale, p.Timezone = "WWW", "x", "de", "Mars/Olympus"

	_, err := domain.NewTenant(p)
	if !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("got %v, want ErrInvalid", err)
	}
	e, _ := apperr.As(err)
	for _, field := range []string{"slug", "name", "default_locale", "timezone"} {
		if e.Fields[field] == "" {
			t.Errorf("no message for invalid field %q (got %v)", field, e.Fields)
		}
	}
	if len(domain.ErrInvalid.Fields) != 0 {
		t.Error("the shared ErrInvalid value was mutated")
	}
}

func TestNewTenantRejectsAmbiguousTimezones(t *testing.T) {
	for _, tz := range []string{"", "Local"} {
		p := validParams()
		p.Timezone = tz
		if _, err := domain.NewTenant(p); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("timezone %q: got %v, want ErrInvalid", tz, err)
		}
	}
}

func TestStatusTransitions(t *testing.T) {
	type step func(*domain.Tenant, time.Time) error
	suspend, activate, archive := (*domain.Tenant).Suspend, (*domain.Tenant).Activate, (*domain.Tenant).Archive

	tests := []struct {
		name    string
		prepare []step
		action  step
		want    domain.Status // "" means the transition must be refused
	}{
		{"active -> suspended", nil, suspend, domain.StatusSuspended},
		{"active -> archived", nil, archive, domain.StatusArchived},
		{"active -> active is refused", nil, activate, ""},
		{"suspended -> active", []step{suspend}, activate, domain.StatusActive},
		{"suspended -> archived", []step{suspend}, archive, domain.StatusArchived},
		{"suspended -> suspended is refused", []step{suspend}, suspend, ""},
		{"archived is terminal: activate", []step{archive}, activate, ""},
		{"archived is terminal: suspend", []step{archive}, suspend, ""},
		{"archived is terminal: archive", []step{archive}, archive, ""},
	}
	later := now.Add(time.Hour)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tenant, err := domain.NewTenant(validParams())
			if err != nil {
				t.Fatal(err)
			}
			for _, prepare := range tt.prepare {
				if err := prepare(tenant, now); err != nil {
					t.Fatalf("prepare: %v", err)
				}
			}
			before := tenant.Snapshot()

			err = tt.action(tenant, later)

			if tt.want == "" {
				if !errors.Is(err, domain.ErrInvalidTransition) {
					t.Fatalf("got %v, want ErrInvalidTransition", err)
				}
				if tenant.Snapshot() != before {
					t.Error("a refused transition changed the tenant")
				}
				return
			}
			if err != nil {
				t.Fatalf("transition refused: %v", err)
			}
			if got := tenant.Status(); got != tt.want {
				t.Errorf("status = %q, want %q", got, tt.want)
			}
			if want := later.Truncate(time.Microsecond); !tenant.Snapshot().UpdatedAt.Equal(want) {
				t.Errorf("updated_at = %v, want %v", tenant.Snapshot().UpdatedAt, want)
			}
		})
	}
}

func TestEnsureServable(t *testing.T) {
	tenant, _ := domain.NewTenant(validParams())
	if err := tenant.EnsureServable(); err != nil {
		t.Errorf("active tenant: %v", err)
	}
	_ = tenant.Suspend(now)
	if err := tenant.EnsureServable(); !errors.Is(err, domain.ErrSuspended) {
		t.Errorf("suspended tenant: got %v, want ErrSuspended", err)
	}
	_ = tenant.Archive(now)
	if err := tenant.EnsureServable(); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("archived tenant: got %v, want ErrNotFound", err)
	}
}
