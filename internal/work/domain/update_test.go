package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

func TestTaskUpdateKeepsTheClock(t *testing.T) {
	start := time.Date(2027, 5, 1, 8, 0, 0, 0, time.UTC)
	limit := func(hours int) *domain.SLAProfile {
		return &domain.SLAProfile{ID: uuid.New(), WarnAfterMinutes: hours * 45, BreachAfterMinutes: hours * 60}
	}
	day, week := limit(24), limit(168)
	attrs := func(title string, p *domain.SLAProfile) domain.TaskAttributes {
		return domain.TaskAttributes{Title: title, Priority: "normal", Program: "cahiziye", SLAProfileID: p.ID}
	}
	task, err := domain.NewTask(uuid.New(), uuid.New(), uuid.New(), scope.Path{SectorID: uuid.New()}, attrs("Fix it", day), day, start)
	if err != nil {
		t.Fatal(err)
	}

	later := start.Add(30 * time.Hour)
	_ = task.MarkWarned(later)
	_ = task.MarkBreached(later)
	if err := task.Update(attrs("Fix it now", day), day, later); err != nil {
		t.Fatal(err)
	}
	if !task.BreachAt.Equal(start.Add(24*time.Hour)) || !task.BreachedHandled || !task.WarnSent {
		t.Errorf("another title moved the deadline: %v, handled %v, warned %v", task.BreachAt, task.BreachedHandled, task.WarnSent)
	}

	if err := task.Update(attrs("Fix it now", week), week, later); err != nil {
		t.Fatal(err)
	}
	if !task.DueAt.Equal(start.Add(168*time.Hour)) || task.BreachedHandled || task.WarnSent {
		t.Errorf("a longer limit: due %v, handled %v, warned %v; want a week from creation, nothing sent", task.DueAt, task.BreachedHandled, task.WarnSent)
	}

	announcement := attrs("Read this", week)
	announcement.Program = "announcement"
	if err := task.Update(announcement, week, later); !errors.Is(err, domain.ErrTaskInvalid) {
		t.Errorf("field work became an announcement: %v", err)
	}
	if err := task.Cancel(later); err != nil {
		t.Fatal(err)
	}
	if err := task.Update(attrs("Too late", week), week, later); !errors.Is(err, domain.ErrTaskClosed) {
		t.Errorf("a cancelled task was changed: %v", err)
	}
}
