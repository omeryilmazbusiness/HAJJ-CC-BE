package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

func TestBlockedPlace(t *testing.T) {
	now := time.Now().UTC()
	task, err := domain.NewTask(uuid.New(), uuid.New(), uuid.New(), scope.Path{}, domain.TaskAttributes{Title: "Replace AC unit", Program: domain.ProgramCahiziye}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	units := make([]*domain.TaskUnit, 2)
	for i := range units {
		if units[i], err = domain.NewTaskUnit(uuid.New(), task.TenantID, task.ID, scope.Path{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := units[0].Block("No spare unit", now); err != nil {
		t.Fatal(err)
	}
	if err := units[0].Block("Again", now); !errors.Is(err, domain.ErrTaskTransition) {
		t.Fatalf("blocked twice: %v", err)
	}
	task.SyncFromUnits(domain.AggregateUnits(units), now)
	if task.UnitsBlocked != 1 || task.Status != domain.StatusInProgress {
		t.Fatalf("blocked %d, status %s", task.UnitsBlocked, task.Status)
	}
	if err := units[0].Start(now); err != nil || units[0].BlockReason != "" || units[0].Status != domain.StatusInProgress {
		t.Fatalf("go on: %v %+v", err, units[0])
	}
	if err := units[1].Block("Locked", now); err != nil {
		t.Fatal(err)
	}
	// The work may be finished without saying first that it goes on.
	if err := units[1].SubmitForTest(1, now); err != nil || units[1].BlockReason != "" {
		t.Fatalf("submit: %v %+v", err, units[1])
	}
	if err := units[1].Block("Too late", now); !errors.Is(err, domain.ErrTaskTransition) {
		t.Fatalf("blocked after it was sent in: %v", err)
	}
}

func TestCleanNote(t *testing.T) {
	for _, bad := range []string{"", "  ", strings.Repeat("x", 1001)} {
		if _, err := domain.CleanNote(bad); !errors.Is(err, domain.ErrNoteInvalid) {
			t.Errorf("%d characters: %v", len(bad), err)
		}
	}
	if note, err := domain.CleanNote("  fine "); err != nil || note != "fine" {
		t.Errorf("%q %v", note, err)
	}
}

func TestReturnedWork(t *testing.T) {
	now := time.Now().UTC()
	unit, err := domain.NewTaskUnit(uuid.New(), uuid.New(), uuid.New(), scope.Path{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := unit.Return("Too early", now); !errors.Is(err, domain.ErrTaskTransition) {
		t.Fatalf("returned before it was sent in: %v", err)
	}
	if err := unit.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := unit.SubmitForTest(1, now); err != nil {
		t.Fatal(err)
	}
	if err := unit.Return("Photo is dark", now); err != nil || unit.Status != domain.StatusInProgress || unit.ReturnNote != "Photo is dark" {
		t.Fatalf("%v %+v", err, unit)
	}
	task := &domain.Task{}
	task.SyncFromUnits(domain.UnitProgress{Total: 3, Ready: 2, Done: 1}, now)
	if task.UnitsReady != 2 || task.Status != domain.StatusReadyToTest {
		t.Errorf("ready %d, status %s", task.UnitsReady, task.Status)
	}
	// The proof from before does not count.
	if err := unit.SubmitForTest(0, now); !errors.Is(err, domain.ErrEvidenceRequired) {
		t.Fatalf("sent in without new proof: %v", err)
	}
	if err := unit.SubmitForTest(1, now); err != nil || unit.ReturnNote != "" {
		t.Fatalf("%v %+v", err, unit)
	}
}
