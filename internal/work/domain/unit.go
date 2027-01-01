package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var errUnitIDs = errors.New("work: unit id, tenant id and task id are required")

// MaxUnitsPerTask caps how many places/recipients one task may cover.
const MaxUnitsPerTask = 2000

// TaskUnit is one place or one recipient inside a task's impact area.
type TaskUnit struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	TaskID      uuid.UUID
	Status      string
	Path        scope.Path
	BlockReason string
	// ReturnNote is why the work came back; empty once it is sent in again.
	ReturnNote  string
	ReturnedAt  time.Time
	RecipientID uuid.UUID // set for announcement units (the person who must ack)
	StartedAt   time.Time
	SubmittedAt time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// NewTaskUnit builds an open place unit on path for taskID.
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

// NewRecipientUnit builds an announcement unit for one person (company scope).
func NewRecipientUnit(id, tenantID, taskID, recipientID uuid.UUID, now time.Time) (*TaskUnit, error) {
	if id == uuid.Nil || tenantID == uuid.Nil || taskID == uuid.Nil || recipientID == uuid.Nil {
		return nil, errUnitIDs
	}
	now = storable(now)
	return &TaskUnit{
		ID: id, TenantID: tenantID, TaskID: taskID, RecipientID: recipientID,
		Status: StatusOpen, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Start moves open → in_progress, and blocked → in_progress when it can go on.
func (u *TaskUnit) Start(now time.Time) error {
	if u.Status != StatusOpen && u.Status != StatusBlocked {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status, u.BlockReason = StatusInProgress, ""
	if u.StartedAt.IsZero() {
		u.StartedAt = now
	}
	u.UpdatedAt = now
	return nil
}

// Block says why the work here cannot go on.
func (u *TaskUnit) Block(reason string, now time.Time) error {
	if u.RecipientID != uuid.Nil {
		return ErrAckInvalid
	}
	if u.Status != StatusOpen && u.Status != StatusInProgress {
		return ErrTaskTransition
	}
	u.Status, u.BlockReason = StatusBlocked, reason
	u.UpdatedAt = storable(now)
	return nil
}

// SubmitForTest moves open/in_progress/blocked → ready_to_test after evidence.
// evidenceCount leaves out what was sent in before the work came back.
func (u *TaskUnit) SubmitForTest(evidenceCount int, now time.Time) error {
	if u.RecipientID != uuid.Nil {
		return ErrAckInvalid
	}
	if u.Status != StatusOpen && u.Status != StatusInProgress && u.Status != StatusBlocked {
		return ErrTaskTransition
	}
	if evidenceCount < 1 {
		return ErrEvidenceRequired
	}
	now = storable(now)
	if u.StartedAt.IsZero() {
		u.StartedAt = now
	}
	u.Status, u.BlockReason, u.ReturnNote = StatusReadyToTest, "", ""
	u.SubmittedAt = now
	u.UpdatedAt = now
	return nil
}

// Verify moves ready_to_test → done.
func (u *TaskUnit) Verify(now time.Time) error {
	if u.RecipientID != uuid.Nil {
		return ErrAckInvalid
	}
	if u.Status != StatusReadyToTest {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status = StatusDone
	u.CompletedAt = now
	u.UpdatedAt = now
	return nil
}

// Return gives work that was sent in back to be done again.
func (u *TaskUnit) Return(note string, now time.Time) error {
	if u.RecipientID != uuid.Nil {
		return ErrAckInvalid
	}
	if u.Status != StatusReadyToTest {
		return ErrTaskTransition
	}
	now = storable(now)
	u.Status, u.ReturnNote, u.ReturnedAt = StatusInProgress, note, now
	u.UpdatedAt = now
	return nil
}

// Acknowledge records "okudum anladım" for an announcement recipient.
func (u *TaskUnit) Acknowledge(actorID uuid.UUID, now time.Time) error {
	if u.RecipientID == uuid.Nil {
		return ErrAckInvalid
	}
	if actorID != u.RecipientID {
		return ErrAckForbidden
	}
	if u.Status == StatusDone {
		return nil
	}
	if u.Status != StatusOpen && u.Status != StatusInProgress {
		return ErrTaskTransition
	}
	now = storable(now)
	if u.StartedAt.IsZero() {
		u.StartedAt = now
	}
	u.Status = StatusDone
	u.SubmittedAt = now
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
	u.Status, u.BlockReason = StatusCancelled, ""
	u.CompletedAt = now
	u.UpdatedAt = now
	return nil
}

// UnitProgress summarises how far a multi-site / multi-recipient task has got.
type UnitProgress struct {
	Total      int
	Done       int
	Ready      int
	InProgress int
	Open       int
	Cancelled  int
	Blocked    int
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
		case StatusBlocked:
			p.Blocked++
		case StatusCancelled:
			p.Cancelled++
		default:
			p.Open++
		}
	}
	return p
}
