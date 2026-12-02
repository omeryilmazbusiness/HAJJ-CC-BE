package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestGuideAndRequestLifecycle(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	g, err := domain.NewGuide(uuid.New(), uuid.New(), uuid.New(), nil, "schedule", "ar", "أوقات الوجبات", "الإفطار 07:00", 1, now)
	if err != nil {
		t.Fatalf("new guide: %v", err)
	}
	if err := g.Update("emergency", "en", "Emergency", "Call 911", 0, true, now.Add(time.Minute)); err != nil {
		t.Fatalf("update guide: %v", err)
	}
	if _, err := domain.NewGuide(uuid.New(), uuid.New(), uuid.New(), nil, "bogus", "x", "", "", 0, now); !errors.Is(err, domain.ErrGuideInvalid) {
		t.Fatalf("expected invalid guide, got %v", err)
	}

	sess := &domain.Session{
		ID: uuid.New(), TenantID: uuid.New(), QRLabelID: uuid.New(),
		Path: scope.Path{}, TentID: uuid.New(), PlaceCode: "MINA-C01-T001",
		ExpiresAt: now.Add(24 * time.Hour),
	}
	req, err := domain.NewRequest(uuid.New(), sess, "water", "Need 2 bottles", now)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	staff := uuid.New()
	if err := req.Start(staff, now.Add(time.Minute)); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := req.Fulfill(staff, "Delivered", now.Add(5*time.Minute)); err != nil {
		t.Fatalf("fulfill: %v", err)
	}
	if req.Status != domain.StatusFulfilled || req.ResolvedAt == nil {
		t.Fatalf("expected fulfilled: %+v", req)
	}
	if err := req.Cancel(staff, "late", now); !errors.Is(err, domain.ErrRequestState) {
		t.Fatalf("expected state conflict on cancel after fulfill, got %v", err)
	}
}
