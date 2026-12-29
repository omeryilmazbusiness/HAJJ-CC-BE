package app

import (
	"context"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// WithLog keeps the log that the task board shows.
func (s *Tasks) WithLog(history logStore) *Tasks {
	s.history = history
	return s
}

// WithLog keeps the log of the tasks that a list brings in.
func (s *Programs) WithLog(history logStore) *Programs {
	s.history = history
	return s
}

func write(ctx context.Context, b base, history logStore, actor authz.Principal, e domain.LogEntry) (*domain.LogEntry, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	e.ID, e.TenantID, e.ActorID, e.At = id, actor.TenantID, actor.UserID, b.now().UTC()
	if history == nil {
		return &e, nil
	}
	return &e, history.Insert(ctx, &e)
}

// tell adds one step of a task to its log.
func (s *Tasks) tell(ctx context.Context, actor authz.Principal, task, unit uuid.UUID, action, note string) error {
	_, err := write(ctx, s.base, s.history, actor, domain.LogEntry{TaskID: task, UnitID: unit, Action: action, Note: note})
	return err
}

// tellAssigned says who has the task now.
func (s *Tasks) tellAssigned(ctx context.Context, actor authz.Principal, task *domain.Task) error {
	_, err := write(ctx, s.base, s.history, actor, domain.LogEntry{TaskID: task.ID, Action: domain.LogAssigned, PersonID: task.AssigneeID})
	return err
}

func (s *Tasks) tellCreated(ctx context.Context, actor authz.Principal, task *domain.Task) error {
	if err := s.tell(ctx, actor, task.ID, uuid.Nil, domain.LogCreated, ""); err != nil || task.AssigneeID == uuid.Nil {
		return err
	}
	return s.tellAssigned(ctx, actor, task)
}

// Log is everything that happened to a task and was said about it, oldest first.
func (s *Tasks) Log(ctx context.Context, taskID uuid.UUID) ([]*domain.LogEntry, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.LogEntry
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, err := s.tasks.FindByID(ctx, taskID)
		if err != nil {
			return err
		}
		if err := ensureReadable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		rows, err = s.history.ListByTask(ctx, taskID)
		return err
	})
	return rows, err
}

// Comment adds what the caller has to say. Whoever sees the task may.
func (s *Tasks) Comment(ctx context.Context, taskID uuid.UUID, text string) (*domain.LogEntry, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	note, err := domain.CleanNote(text)
	if err != nil {
		return nil, err
	}
	var entry *domain.LogEntry
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, err := s.tasks.FindByID(ctx, taskID)
		if err != nil {
			return err
		}
		if err := ensureReadable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		made, err := write(ctx, s.base, s.history, actor, domain.LogEntry{TaskID: taskID, Action: domain.LogCommented, Note: note})
		if err != nil {
			return err
		}
		// Read again for the name of the writer.
		rows, err := s.history.ListByTask(ctx, taskID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID == made.ID {
				entry = row
			}
		}
		return nil
	})
	return entry, err
}

// StartUnit begins the work at one place, or goes on after it was blocked.
func (s *Tasks) StartUnit(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
	return s.moveUnit(ctx, taskID, unitID, didStart, domain.LogStarted, "", func(u *domain.TaskUnit) error { return u.Start(s.now()) })
}

// BlockUnit says that the work at one place cannot go on, and why.
func (s *Tasks) BlockUnit(ctx context.Context, taskID, unitID uuid.UUID, reason string) (*domain.TaskUnit, error) {
	note, err := domain.CleanNote(reason)
	if err != nil {
		return nil, err
	}
	return s.moveUnit(ctx, taskID, unitID, didBlock, domain.LogBlocked, note, func(u *domain.TaskUnit) error { return u.Block(note, s.now()) })
}

func (s *Tasks) moveUnit(ctx context.Context, taskID, unitID uuid.UUID, did, action, note string, move func(*domain.TaskUnit) error) (*domain.TaskUnit, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var unit *domain.TaskUnit
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, u, err := s.lockTaskUnit(ctx, taskID, unitID)
		if err != nil {
			return err
		}
		if err := ensureSubmitTest(actor, task.Path); err != nil {
			return err
		}
		if !domain.PolicyFor(task.Program).AllowsReadyToTest() {
			return domain.ErrAckInvalid
		}
		before := unitRecord(u)
		if err := move(u); err != nil {
			return err
		}
		if err := s.units.Update(ctx, u); err != nil {
			return err
		}
		if err := s.resyncTask(ctx, task); err != nil {
			return err
		}
		unit = u
		if err := s.tell(ctx, actor, taskID, unitID, action, note); err != nil {
			return err
		}
		return s.record(ctx, actor, entityUnit, did, unitID, before, unitRecord(u), map[string]any{"task_id": taskID})
	})
	return unit, err
}
