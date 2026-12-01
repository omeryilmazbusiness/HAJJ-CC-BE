package domain_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestIssueLifecycle(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}
	photo := []domain.Attachment{{ObjectKey: "tenants/x/media/photos/a.jpg", ContentType: "image/jpeg"}}
	issue, err := domain.CreateIssue(uuid.New(), uuid.New(), uuid.New(),
		"Broken AC", "not cooling", domain.SeverityHigh, path, "ARF-IRQ-C01-T001", uuid.Nil,
		photo, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if issue.Status != domain.StatusOpen {
		t.Fatal(issue.Status)
	}
	if err := issue.Acknowledge(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := issue.Start(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := issue.Resolve(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := issue.Close(time.Now()); err != nil {
		t.Fatal(err)
	}
	if !issue.Terminal() {
		t.Fatal("expected terminal")
	}
}

func TestPhotoRequired(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	_, err := domain.CreateIssue(uuid.New(), uuid.New(), uuid.New(),
		"x", "", domain.SeverityNormal, path, "", uuid.Nil, nil, nil, time.Now())
	if err == nil {
		t.Fatal("expected photo required")
	}
}
