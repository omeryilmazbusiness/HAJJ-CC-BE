package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var errUnitIDs = errors.New("work: unit id, tenant id and task id are required")

// MaxUnitsPerTask caps how many places one task may cover (e.g. 60 tents).
const MaxUnitsPerTask = 2000

// TaskUnit is one place inside a task's impact area. Closing a unit requires
// photo evidence → ready_to_test → Field Test Engineer verify.
type TaskUnit struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	TaskID      uuid.UUID
	Status      string
	Path        scope.Path
	StartedAt   time.Time
	SubmittedAt time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// NewTaskUnit builds an open unit on path for taskID.
func NewTaskUnit(id, tenantID, taskID uuid.UUID, path scope.Path, now time.Time) (*TaskUnit, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || taskID == uuid.Nil {
		return nil, errUnitIDs
	}
	if err := validatePath(path); err != nil {
		return nil, err
	}
	now = storable(now)
	return &TaskUnit{
		ID: id, TenantID: tenantID, TaskID: taskID, Path: path,
		Status: StatusOpen, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Start moves open → in_progress.
func (u *TaskUnit) Start(now time.Time) error {
	if u.Status != StatusOpen {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status = StatusInProgress
	u.StartedAt = now
	u.UpdatedAt = now
	return nil
}

// SubmitForTest moves open/in_progress → ready_to_test after evidence.
func (u *TaskUnit) SubmitForTest(evidenceCount int, now time.Time) error {
	if u.Status != StatusOpen && u.Status != StatusInProgress {
		return ErrTaskTransition
	}
	if evidenceCount < 1 {
		return ErrEvidenceRequired
	}
	now = storable(now)
	if u.StartedAt.IsZero() {
		u.StartedAt = now
	}
	u.Status = StatusReadyToTest
	u.SubmittedAt = now
	u.UpdatedAt = now
	return nil
}

// Verify moves ready_to_test → done.
func (u *TaskUnit) Verify(now time.Time) error {
	if u.Status != StatusReadyToTest {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status = StatusDone
	u.CompletedAt = now
	u.UpdatedAt = now
	return nil
}

// Cancel closes an unfinished unit.
func (u *TaskUnit) Cancel(now time.Time) error {
	if u.Status == StatusDone || u.Status == StatusCancelled {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status = StatusCancelled
	u.CompletedAt = now
	u.UpdatedAt = now
	return nil
}

// UnitProgress summarises how far a multi-site task has got.
type UnitProgress struct {
	Total      int
	Done       int
	Ready      int
	InProgress int
	Open       int
	Cancelled  int
}

// ProgressPercent is done/total as 0–100 (0 when total is 0).
func (p UnitProgress) ProgressPercent() int {
	if p.Total <= 0 {
		return 0
	}
	return (p.Done * 100) / p.Total
}

// AggregateUnits counts statuses for SyncFromUnits.
func AggregateUnits(units []*TaskUnit) UnitProgress {
	var p UnitProgress
	p.Total = len(units)
	for _, u := range units {
		switch u.Status {
		case StatusDone:
			p.Done++
		case StatusReadyToTest:
			p.Ready++
		case StatusInProgress:
			p.InProgress++
		case StatusCancelled:
			p.Cancelled++
		default:
			p.Open++
		}
	}
	return p
}
