package domain_test

import (
	"errors"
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
		"Broken AC", "not cooling", domain.SeverityHigh, "ac_unit", path, "ARF-IRQ-C01-T001", uuid.Nil,
		photo, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if issue.Status != domain.StatusOpen || issue.Item != "ac_unit" {
		t.Fatal(issue.Status)
	}
	if err := issue.Acknowledge(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := issue.Start(time.Now()); err != nil {
		t.Fatal(err)
	}
	gpm := domain.Actor{UserID: uuid.New(), Level: domain.LevelGPM}
	if err := issue.Submit(uuid.New(), gpm, "", photo, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := issue.Approve(uuid.New(), gpm, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !issue.Terminal() {
		t.Fatal("expected terminal")
	}
}

func TestPhotoRequired(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	_, err := domain.CreateIssue(uuid.New(), uuid.New(), uuid.New(),
		"x", "", domain.SeverityNormal, "", path, "", uuid.Nil, nil, nil, time.Now())
	if err == nil {
		t.Fatal("expected photo required")
	}
}

func TestStaffIssueNamesAKnownThing(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	_, err := domain.CreateIssue(uuid.New(), uuid.New(), uuid.New(),
		"x", "", domain.SeverityNormal, "spaceship", path, "", uuid.Nil, []domain.Attachment{{ObjectKey: "a.jpg"}}, nil, time.Now())
	if !errors.Is(err, domain.ErrIssueInvalid) {
		t.Fatalf("an unknown thing gave %v", err)
	}
}

func TestCreatePublicIssue(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}
	labelID := uuid.New()
	photos := []domain.Attachment{{ObjectKey: "tenants/x/media/photos/a.jpg", ContentType: "image/jpeg"}}
	issue, err := domain.CreatePublicIssue(uuid.New(), uuid.New(), labelID,
		domain.PublicReport{Description: "AC not cooling", Media: photos}, path, "ARF-IRQ-C01-T001", uuid.Nil, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if issue.Source != domain.SourceQRPublic || issue.ReportedBy != uuid.Nil || issue.QRLabelID != labelID {
		t.Fatalf("%+v", issue)
	}
	if issue.Status != domain.StatusPendingVerification {
		t.Fatalf("status %q", issue.Status)
	}
	if issue.Title != "Report · ARF-IRQ-C01-T001" {
		t.Fatalf("title %q", issue.Title)
	}
	if err := issue.PromoteVerified(time.Now()); err != nil {
		t.Fatal(err)
	}
	if issue.Status != domain.StatusOpen {
		t.Fatal(issue.Status)
	}
}

func TestCreatePublicIssueTooManyPhotos(t *testing.T) {
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	photos := make([]domain.Attachment, domain.MaxPublicPhotos+1)
	for i := range photos {
		photos[i] = domain.Attachment{ObjectKey: "k", ContentType: "image/jpeg"}
	}
	_, err := domain.CreatePublicIssue(uuid.New(), uuid.New(), uuid.New(),
		domain.PublicReport{Description: "desc", Media: photos}, path, "X", uuid.Nil, nil, time.Now())
	if err == nil {
		t.Fatal("expected too many photos")
	}
}
