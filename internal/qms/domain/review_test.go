package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	manager    = domain.Actor{UserID: uuid.New(), Level: domain.LevelCampManager}
	supervisor = domain.Actor{UserID: uuid.New(), Level: domain.LevelRegionSupervisor}
	gpm        = domain.Actor{UserID: uuid.New(), Level: domain.LevelGPM}
	photo      = domain.Attachment{ObjectKey: "a.jpg", ContentType: "image/jpeg"}
	video      = domain.Attachment{ObjectKey: "a.mp4", ContentType: "video/mp4"}
)

func openIssue(t *testing.T) *domain.Issue {
	t.Helper()
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New()}
	issue, err := domain.CreateIssue(uuid.New(), uuid.New(), uuid.New(), "Broken AC", "", domain.SeverityHigh, "",
		path, "ARF-IRQ-C1-T001", uuid.Nil, []domain.Attachment{photo}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return issue
}

func want(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) && !(err == nil && target == nil) {
		t.Fatalf("got %v, want %v", err, target)
	}
}

func TestReviewNeedsProofAndTheGPM(t *testing.T) {
	now, id := time.Now(), uuid.New
	issue := openIssue(t)
	want(t, issue.Approve(id(), gpm, "", now), domain.ErrTransition)
	want(t, issue.Submit(id(), manager, "Done", nil, now), domain.ErrPhotoRequired)
	want(t, issue.Submit(id(), manager, "Done", []domain.Attachment{video}, now), domain.ErrPhotoRequired)
	want(t, issue.Submit(id(), manager, "Done", []domain.Attachment{photo, video, video}, now), domain.ErrTooManyPhotos)
	want(t, issue.Submit(id(), manager, "Done", []domain.Attachment{photo, video}, now), nil)
	want(t, issue.Submit(id(), manager, "Again", []domain.Attachment{photo}, now), domain.ErrTransition)
	want(t, issue.Approve(id(), supervisor, "", now), domain.ErrNotYours)
	want(t, issue.Return(id(), supervisor, "No", now), domain.ErrNotYours)
	want(t, issue.Return(id(), gpm, "  ", now), domain.ErrReviewInvalid)
	want(t, issue.Return(id(), gpm, "Still drips", now), nil)
	if issue.Status != domain.StatusInProgress || issue.ResolvedAt != nil {
		t.Fatalf("after return: %+v", issue)
	}
	want(t, issue.Submit(id(), manager, "Now", []domain.Attachment{photo}, now), nil)
	want(t, issue.Approve(id(), gpm, "", now), nil)
	var steps []string
	var rounds []int
	for _, e := range issue.Log {
		steps, rounds = append(steps, e.Action), append(rounds, e.Round)
	}
	if got := len(steps); got != 4 || steps[1] != domain.ActionReturned || rounds[1] != 1 || rounds[3] != 2 {
		t.Fatalf("log %v %v", steps, rounds)
	}
	var of []int
	for _, a := range issue.Attachments {
		of = append(of, a.Round)
	}
	if len(of) != 4 || of[0] != 0 || of[1] != 1 || of[2] != 1 || of[3] != 2 {
		t.Fatalf("pictures by round %v", of)
	}
}

func TestBlockedGoesUpAndComesBackWithASolution(t *testing.T) {
	now, id := time.Now(), uuid.New
	issue := openIssue(t)
	want(t, issue.Block(id(), gpm, "No", domain.LevelGPM, nil, now), domain.ErrTransition)
	want(t, issue.Block(id(), manager, "", domain.LevelRegionSupervisor, nil, now), domain.ErrReviewInvalid)
	up := []domain.Recipient{{UserID: supervisor.UserID, Kind: domain.RecipientSupervisor}}
	want(t, issue.Block(id(), manager, "No spare part", domain.LevelRegionSupervisor, up, now), nil)
	if issue.Status != domain.StatusBlocked || issue.HeldBy != domain.LevelRegionSupervisor || len(issue.Recipients) != 1 {
		t.Fatalf("after block: %+v", issue)
	}
	want(t, issue.Block(id(), manager, "Really", domain.LevelRegionSupervisor, nil, now), domain.ErrNotYours)
	want(t, issue.Return(id(), manager, "Mine", now), domain.ErrNotYours)
	want(t, issue.Block(id(), supervisor, "None in the region", domain.LevelGPM, nil, now), nil)
	want(t, issue.Return(id(), supervisor, "Too late", now), domain.ErrNotYours)
	want(t, issue.Return(id(), gpm, "Take it from camp 3", now), nil)
	if issue.Status != domain.StatusInProgress || issue.HeldBy != 0 || issue.Log[2].Round != 0 {
		t.Fatalf("after return: %+v", issue)
	}
}
