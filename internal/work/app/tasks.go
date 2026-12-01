package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Tasks manages create, assign and lifecycle of work items.
type Tasks struct {
	base
	tasks    taskStore
	profiles slaStore
	outbox   outboxStore
	paths    PathLocator
}

func NewTasks(tx Transactor, tasks taskStore, profiles slaStore, outbox outboxStore, paths PathLocator, log audit.Recorder, now func() time.Time) *Tasks {
	return &Tasks{
		base:  base{tx: tx, log: log, now: now},
		tasks: tasks, profiles: profiles, outbox: outbox, paths: paths,
	}
}

// CreateTask is the input for creating a task. ID may be client-supplied
// (idempotent retries); uuid.Nil asks the server to mint one.
type CreateTask struct {
	ID           uuid.UUID
	Title        string
	Description  string
	Priority     string
	ScopeKind    scope.Kind
	ScopeID      uuid.UUID
	SLAProfileID uuid.UUID
	AssigneeID   uuid.UUID
}

func (s *Tasks) Create(ctx context.Context, in CreateTask) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	id := in.ID
	if id == uuid.Nil {
		if id, err = newID(); err != nil {
			return nil, err
		}
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		path, err := s.resolvePath(ctx, in.ScopeKind, in.ScopeID)
		if err != nil {
			return err
		}
		if err := ensureCreatable(actor, path); err != nil {
			return err
		}
		var profile *domain.SLAProfile
		if in.SLAProfileID != uuid.Nil {
			if profile, err = s.profiles.FindByID(ctx, in.SLAProfileID); err != nil {
				return err
			}
		}
		attrs := domain.TaskAttributes{
			Title: in.Title, Description: in.Description, Priority: in.Priority,
			SLAProfileID: in.SLAProfileID, AssigneeID: in.AssigneeID,
		}
		if task, err = domain.NewTask(id, actor.TenantID, actor.UserID, path, attrs, profile, s.now()); err != nil {
			return err
		}
		if err := s.tasks.Insert(ctx, task); err != nil {
			return err
		}
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskCreated, taskPayload(task), s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTask, didCreate, task.ID, nil, taskRecord(task), nil)
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

func (s *Tasks) Assign(ctx context.Context, id, assigneeID uuid.UUID) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if task, err = s.tasks.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureAssignable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		before := taskRecord(task)
		if err := task.Assign(assigneeID, s.now()); err != nil {
			return err
		}
		if err := s.tasks.Update(ctx, task); err != nil {
			return err
		}
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskAssigned, taskPayload(task), s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTask, didAssign, id, before, taskRecord(task), nil)
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

func (s *Tasks) Start(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return s.transition(ctx, id, didStart, (*domain.Task).Start, "")
}

func (s *Tasks) Complete(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return s.transition(ctx, id, didComplete, (*domain.Task).Complete, domain.EventTaskCompleted)
}

func (s *Tasks) Cancel(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return s.transition(ctx, id, didCancel, (*domain.Task).Cancel, domain.EventTaskCancelled)
}

func (s *Tasks) transition(ctx context.Context, id uuid.UUID, did string, move func(*domain.Task, time.Time) error, event string) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if task, err = s.tasks.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureMutable(actor, task.Path); err != nil {
			return err
		}
		before := taskRecord(task)
		if err := move(task, s.now()); err != nil {
			return err
		}
		if err := s.tasks.Update(ctx, task); err != nil {
			return err
		}
		if event != "" {
			if err := enqueue(ctx, s.outbox, actor.TenantID, event, taskPayload(task), s.now()); err != nil {
				return err
			}
		}
		return s.record(ctx, actor, entityTask, did, id, before, taskRecord(task), nil)
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

func (s *Tasks) Get(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if task, err = s.tasks.FindByID(ctx, id); err != nil {
			return err
		}
		return ensureReadable(actor, task.Path, domain.ErrTaskNotFound)
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

// ListTasks selects one page of tasks.
type ListTasks struct {
	PageRequest
	Status   string
	Assignee uuid.UUID
}

func (s *Tasks) List(ctx context.Context, in ListTasks) (Page[*domain.Task], error) {
	actor, err := caller(ctx)
	if err != nil {
		return Page[*domain.Task]{}, err
	}
	limit := in.size()
	visible := actor.ScopeFor(authz.TaskReadSubtree)
	if visible.Empty() {
		return Page[*domain.Task]{}, nil
	}
	var rows []*domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		rows, err = s.tasks.List(ctx, TaskFilter{
			Visible: visible, Status: in.Status, Assignee: in.Assignee,
			After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return Page[*domain.Task]{}, err
	}
	return pageOf(rows, limit, func(t *domain.Task) uuid.UUID { return t.ID }), nil
}

func (s *Tasks) resolvePath(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	if kind == "" || kind == scope.Company {
		if id != uuid.Nil {
			return scope.Path{}, domain.ErrScopeInvalid.WithFields(map[string]string{"scope_id": "must be empty for company scope"})
		}
		return scope.Path{}, nil
	}
	if id == uuid.Nil {
		return scope.Path{}, domain.ErrScopeInvalid.WithFields(map[string]string{"scope_id": "is required"})
	}
	if s.paths == nil {
		return scope.Path{}, domain.ErrScopeInvalid
	}
	return s.paths.Locate(ctx, kind, id)
}

func taskRecord(t *domain.Task) map[string]any {
	return map[string]any{
		"title": t.Title, "status": t.Status, "priority": t.Priority,
		"assignee_id": nullID(t.AssigneeID), "sla_profile_id": nullID(t.SLAProfileID),
		"sector_id": nullID(t.Path.SectorID), "region_id": nullID(t.Path.RegionID),
		"camp_id": nullID(t.Path.CampID), "tent_id": nullID(t.Path.TentID),
	}
}

func taskPayload(t *domain.Task) map[string]any {
	return map[string]any{
		"task_id": t.ID, "title": t.Title, "status": t.Status,
		"assignee_id": nullID(t.AssigneeID), "priority": t.Priority,
	}
}

func nullID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}
