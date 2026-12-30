package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestAnnouncementLifecycleAndValidation(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	future := now.Add(24 * time.Hour)
	past := now.Add(-1 * time.Hour)

	a, err := domain.New(uuid.New(), uuid.New(), uuid.New(), "  Water Check  ", "Inspect stations by 14:00", "urgent", domain.TargetCompany, scope.Path{}, &future, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.Status != domain.StatusDraft || a.Title != "Water Check" || a.Priority != domain.PriorityUrgent {
		t.Fatalf("unexpected draft state: %+v", a)
	}

	if err := a.Update("Water Check v2", "Updated body", "normal", nil, now.Add(time.Minute)); err != nil {
		t.Fatalf("update draft: %v", err)
	}
	if a.Title != "Water Check v2" || a.Priority != domain.PriorityNormal || a.ExpiresAt != nil {
		t.Fatalf("update did not apply: %+v", a)
	}

	if err := a.Publish(now.Add(2 * time.Minute)); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if a.Status != domain.StatusPublished || a.PublishedAt == nil {
		t.Fatalf("expected published: %+v", a)
	}

	// Published announcements cannot be edited or re-published.
	if err := a.Update("x", "y", "normal", nil, now); !errors.Is(err, domain.ErrAnnouncementState) {
		t.Fatalf("expected state conflict on update, got %v", err)
	}
	if err := a.Publish(now); !errors.Is(err, domain.ErrAnnouncementState) {
		t.Fatalf("expected state conflict on republish, got %v", err)
	}

	if err := a.Archive(now.Add(3 * time.Minute)); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if a.Status != domain.StatusArchived || a.ArchivedAt == nil {
		t.Fatalf("expected archived: %+v", a)
	}
	if err := a.Archive(now); !errors.Is(err, domain.ErrAnnouncementState) {
		t.Fatalf("expected state conflict on re-archive, got %v", err)
	}

	// Letters count, not bytes: Arabic takes two for each.
	if _, err := domain.New(uuid.New(), uuid.New(), uuid.New(), strings.Repeat("م", 200), "b", "normal", domain.TargetCompany, scope.Path{}, nil, now); err != nil {
		t.Fatalf("200 Arabic letters: %v", err)
	}

	// Past expiry and invalid scope combinations are rejected.
	if _, err := domain.New(uuid.New(), uuid.New(), uuid.New(), "t", "b", "normal", domain.TargetCompany, scope.Path{}, &past, now); !errors.Is(err, domain.ErrAnnouncementInvalid) {
		t.Fatalf("expected invalid for past expires_at, got %v", err)
	}
	sec := uuid.New()
	if _, err := domain.New(uuid.New(), uuid.New(), uuid.New(), "t", "b", "normal", domain.TargetRegion, scope.Path{SectorID: sec}, nil, now); !errors.Is(err, domain.ErrAnnouncementInvalid) {
		t.Fatalf("expected invalid for region without region_id, got %v", err)
	}
	if _, err := domain.New(uuid.New(), uuid.New(), uuid.New(), "", "b", "bogus", "unknown", scope.Path{}, nil, now); !errors.Is(err, domain.ErrAnnouncementInvalid) {
		t.Fatalf("expected invalid for empty title/priority/scope, got %v", err)
	}
}
