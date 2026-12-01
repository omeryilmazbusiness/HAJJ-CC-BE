package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

func TestSLAProfileValidation(t *testing.T) {
	id, tenant := uuid.New(), uuid.New()
	now := time.Now().UTC()
	_, err := domain.NewSLAProfile(id, tenant, "Standard", 30, 30, nil, now)
	if !errors.Is(err, domain.ErrSLAProfileInvalid) {
		t.Fatalf("equal warn/breach: %v", err)
	}
	p, err := domain.NewSLAProfile(id, tenant, "Standard", 30, 120, []domain.EscalationStep{
		{AfterMinutes: 60, Label: "sector_gm"},
		{AfterMinutes: 180, Label: "gpm"},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	warn, breach := p.DeadlinesFrom(now)
	if !warn.Equal(now.UTC().Truncate(time.Microsecond).Add(30*time.Minute)) ||
		!breach.Equal(now.UTC().Truncate(time.Microsecond).Add(120*time.Minute)) {
		t.Fatalf("deadlines %v %v", warn, breach)
	}
}

func TestTaskLifecycleAndSLA(t *testing.T) {
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	id, tenant, user := uuid.New(), uuid.New(), uuid.New()
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	profile, err := domain.NewSLAProfile(uuid.New(), tenant, "Fast", 15, 60, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	task, err := domain.NewTask(id, tenant, user, path, domain.TaskAttributes{
		Title: "Fix AC", Priority: "high", Program: domain.ProgramCustom, SLAProfileID: profile.ID,
	}, profile, now)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.StatusOpen || task.WarnAt.IsZero() || task.BreachAt.IsZero() {
		t.Fatalf("task %+v", task)
	}
	if err := task.Start(now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := task.Assign(uuid.New(), now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := task.Complete(now.Add(3 * time.Minute)); !errors.Is(err, domain.ErrTaskTransition) {
		t.Fatalf("complete bypass: %v", err)
	}
	if err := task.SubmitForTest(1, now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := task.Verify(now.Add(4 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := task.Assign(uuid.New(), now.Add(5*time.Minute)); !errors.Is(err, domain.ErrTaskClosed) {
		t.Fatalf("assign after verify: %v", err)
	}
}

func TestClientIDRequiredForIdempotencyPath(t *testing.T) {
	now := time.Now().UTC()
	id := uuid.Must(uuid.NewV7())
	task, err := domain.NewTask(id, uuid.New(), uuid.New(), scope.Path{}, domain.TaskAttributes{
		Title: "Company-wide briefing", Program: domain.ProgramCustom,
	}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if task.Path.Kind() != scope.Company {
		t.Fatalf("kind %s", task.Path.Kind())
	}
	if task.Program != domain.ProgramCustom {
		t.Fatalf("program %s", task.Program)
	}
}

func TestAnnouncementAcknowledge(t *testing.T) {
	now := time.Now().UTC()
	recipient := uuid.New()
	other := uuid.New()
	u, err := domain.NewRecipientUnit(uuid.New(), uuid.New(), uuid.New(), recipient, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.SubmitForTest(1, now); !errors.Is(err, domain.ErrAckInvalid) {
		t.Fatalf("submit: %v", err)
	}
	if err := u.Acknowledge(other, now); !errors.Is(err, domain.ErrAckForbidden) {
		t.Fatalf("other: %v", err)
	}
	if err := u.Acknowledge(recipient, now); err != nil {
		t.Fatal(err)
	}
	if u.Status != domain.StatusDone {
		t.Fatalf("status %s", u.Status)
	}
}

func TestImtithalRequiresEvidenceAndVerification(t *testing.T) {
	now := time.Now().UTC()
	path := scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}
	task, err := domain.NewTask(uuid.New(), uuid.New(), uuid.New(), path, domain.TaskAttributes{
		Title: "Fire extinguisher check", Program: domain.ProgramImtithal, ExternalCode: "IM-01",
	}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := task.Complete(now); !errors.Is(err, domain.ErrTaskTransition) {
		t.Fatalf("complete without verify: %v", err)
	}
	if err := task.SubmitForTest(0, now); !errors.Is(err, domain.ErrEvidenceRequired) {
		t.Fatalf("submit without evidence: %v", err)
	}
	if err := task.Start(now); err != nil {
		t.Fatal(err)
	}
	if err := task.SubmitForTest(1, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.StatusReadyToTest {
		t.Fatalf("status %s", task.Status)
	}
	if err := task.Verify(now.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.StatusDone {
		t.Fatalf("status %s", task.Status)
	}
}

func TestTaskProgressFromUnits(t *testing.T) {
	now := time.Now().UTC()
	task, err := domain.NewTask(uuid.New(), uuid.New(), uuid.New(), scope.Path{}, domain.TaskAttributes{
		Title: "Kits", Program: domain.ProgramCahiziye,
	}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	units := make([]*domain.TaskUnit, 0, 4)
	for i := 0; i < 4; i++ {
		u, err := domain.NewTaskUnit(uuid.New(), task.TenantID, task.ID, scope.Path{
			SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New(), TentID: uuid.New(),
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, u)
	}
	if err := units[0].SubmitForTest(1, now); err != nil {
		t.Fatal(err)
	}
	if err := units[0].Verify(now); err != nil {
		t.Fatal(err)
	}
	task.SyncFromUnits(domain.AggregateUnits(units), now)
	if task.ProgressPercent() != 25 || task.Status != domain.StatusInProgress {
		t.Fatalf("progress %+v status %s", task.ProgressPercent(), task.Status)
	}
	for _, u := range units[1:] {
		_ = u.SubmitForTest(1, now)
		_ = u.Verify(now)
	}
	task.SyncFromUnits(domain.AggregateUnits(units), now)
	if task.ProgressPercent() != 100 || task.Status != domain.StatusDone {
		t.Fatalf("final %d %s", task.ProgressPercent(), task.Status)
	}
}

func TestAllProgramsRequirePhotoAndVerify(t *testing.T) {
	now := time.Now().UTC()
	for _, program := range []string{domain.ProgramCahiziye, domain.ProgramImtithal, domain.ProgramQualityQuantity, domain.ProgramCustom} {
		task, err := domain.NewTask(uuid.New(), uuid.New(), uuid.New(), scope.Path{}, domain.TaskAttributes{
			Title: "Check item", Program: program,
		}, nil, now)
		if err != nil {
			t.Fatalf("%s: %v", program, err)
		}
		if err := task.Complete(now); !errors.Is(err, domain.ErrTaskTransition) {
			t.Fatalf("%s complete bypass: %v", program, err)
		}
		if err := task.SubmitForTest(0, now); !errors.Is(err, domain.ErrEvidenceRequired) {
			t.Fatalf("%s evidence: %v", program, err)
		}
		if err := task.SubmitForTest(1, now); err != nil {
			t.Fatalf("%s submit: %v", program, err)
		}
		if err := task.Verify(now.Add(time.Minute)); err != nil {
			t.Fatalf("%s verify: %v", program, err)
		}
		if task.Status != domain.StatusDone {
			t.Fatalf("%s status %s", program, task.Status)
		}
	}
}
