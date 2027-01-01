// Package app holds the work-management use cases.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Transactor runs fn atomically for one tenant.
type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

// PathLocator resolves a tree node id into its denormalized path.
type PathLocator interface {
	Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error)
}

// PlaceEnumerator expands a parent place into the sites a task must cover.
type PlaceEnumerator interface {
	ListTentPaths(ctx context.Context, campID uuid.UUID) ([]scope.Path, error)
}

// Superiors tells who is above somebody.
type Superiors interface {
	SuperiorIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

// PageRequest selects one page of a list.
type PageRequest struct {
	After uuid.UUID
	Limit int
}

func (p PageRequest) size() int {
	switch {
	case p.Limit <= 0:
		return DefaultPageSize
	case p.Limit > MaxPageSize:
		return MaxPageSize
	}
	return p.Limit
}

// Page is one page of a list.
type Page[T any] struct {
	Items []T
	Next  uuid.UUID
}

// TaskFilter narrows a task list.
type TaskFilter struct {
	Visible  scope.Set
	Status   string
	Program  string
	Assignee uuid.UUID
	BatchID  uuid.UUID
	// ChangedSince leaves out what has not changed from then on.
	ChangedSince time.Time
	After        uuid.UUID
	Limit        int
}

type (
	slaStore interface {
		Insert(ctx context.Context, p *domain.SLAProfile) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.SLAProfile, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.SLAProfile, error)
		Update(ctx context.Context, p *domain.SLAProfile) error
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, after uuid.UUID, limit int) ([]*domain.SLAProfile, error)
	}
	taskStore interface {
		Insert(ctx context.Context, t *domain.Task) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Task, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Task, error)
		Update(ctx context.Context, t *domain.Task) error
		List(ctx context.Context, f TaskFilter) ([]*domain.Task, error)
		Progress(ctx context.Context, visible scope.Set, now time.Time, byTent bool) (*domain.Progress, error)
		DueForWarn(ctx context.Context, now time.Time, limit int) ([]*domain.Task, error)
		DueForBreach(ctx context.Context, now time.Time, limit int) ([]*domain.Task, error)
	}
	batchStore interface {
		Insert(ctx context.Context, b *domain.WorkBatch) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.WorkBatch, error)
		List(ctx context.Context, program string, after uuid.UUID, limit int) ([]*domain.WorkBatch, error)
	}
	evidenceStore interface {
		Insert(ctx context.Context, e *domain.TaskEvidence) error
		CountByTask(ctx context.Context, taskID uuid.UUID) (int, error)
		CountByUnit(ctx context.Context, unitID uuid.UUID, since time.Time) (int, error)
		ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskEvidence, error)
		ListByUnit(ctx context.Context, unitID uuid.UUID) ([]*domain.TaskEvidence, error)
		FindByID(ctx context.Context, id uuid.UUID) (*domain.TaskEvidence, error)
	}
	unitStore interface {
		Insert(ctx context.Context, u *domain.TaskUnit) error
		InsertMany(ctx context.Context, units []*domain.TaskUnit) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.TaskUnit, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.TaskUnit, error)
		Update(ctx context.Context, u *domain.TaskUnit) error
		ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskUnit, error)
	}
	logStore interface {
		Insert(ctx context.Context, e *domain.LogEntry) error
		ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.LogEntry, error)
	}
	outboxStore interface {
		Insert(ctx context.Context, e *domain.OutboxEvent) error
		ListPending(ctx context.Context, limit int) ([]*domain.OutboxEvent, error)
		MarkProcessed(ctx context.Context, id uuid.UUID, at time.Time) error
	}
)

const (
	entityTask     = "task"
	entitySLA      = "sla_profile"
	entityBatch    = "work_batch"
	entityEvidence = "task_evidence"
	entityUnit     = "task_unit"

	// ExpandTent asks create/import to open one unit per tent under a camp.
	ExpandTent = "tent"

	didCreate      = ".created"
	didUpdate      = ".updated"
	didDelete      = ".deleted"
	didAssign      = ".assigned"
	didStart       = ".started"
	didBlock       = ".blocked"
	didComplete    = ".completed"
	didCancel      = ".cancelled"
	didSubmitTest  = ".submitted_for_test"
	didVerify      = ".verified"
	didReturn      = ".returned"
	didAcknowledge = ".acknowledged"
	didImport      = ".imported"
	didWarn        = ".sla_warned"
	didBreach      = ".sla_breached"
)

type base struct {
	tx  Transactor
	log audit.Recorder
	now func() time.Time
}

func (b base) record(ctx context.Context, actor authz.Principal, entity, did string, id uuid.UUID, before, after any, details map[string]any) error {
	return b.log.Record(ctx, audit.Entry{
		At: b.now(), Actor: audit.User(actor.UserID), Action: entity + did,
		EntityType: entity, EntityID: id, Before: before, After: after, Details: details,
	})
}

func (b base) recordSystem(ctx context.Context, entity, did string, id uuid.UUID, details map[string]any) error {
	return b.log.Record(ctx, audit.Entry{
		At: b.now(), Actor: audit.System(), Action: entity + did,
		EntityType: entity, EntityID: id, Details: details,
	})
}

var errNoPrincipal = errors.New("work: the request is not authenticated")

func caller(ctx context.Context) (authz.Principal, error) {
	principal, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, errNoPrincipal
	}
	return principal, nil
}

func ensureReadable(actor authz.Principal, path scope.Path, notFound error) error {
	if !actor.Scope().Touches(path) || !actor.CanIn(authz.TaskReadSubtree, path) {
		return notFound
	}
	return nil
}

func ensureCreatable(actor authz.Principal, path scope.Path) error {
	if !actor.Scope().Touches(path) {
		return domain.ErrTaskNotFound
	}
	if !actor.CanIn(authz.TaskCreate, path) {
		return scope.ErrOutOfScope
	}
	return nil
}

func ensureAssignable(actor authz.Principal, path scope.Path, notFound error) error {
	if !actor.Scope().Touches(path) {
		return notFound
	}
	if !actor.CanIn(authz.TaskAssign, path) {
		return scope.ErrOutOfScope
	}
	return nil
}

func ensureMutable(actor authz.Principal, path scope.Path) error {
	if !actor.Scope().Touches(path) {
		return domain.ErrTaskNotFound
	}
	if actor.CanIn(authz.TaskCreate, path) || actor.CanIn(authz.TaskAssign, path) {
		return nil
	}
	return scope.ErrOutOfScope
}

func ensureSubmitTest(actor authz.Principal, path scope.Path) error {
	if !actor.Scope().Touches(path) {
		return domain.ErrTaskNotFound
	}
	if !actor.CanIn(authz.TaskSubmitTest, path) {
		return scope.ErrOutOfScope
	}
	return nil
}

func ensureVerify(actor authz.Principal, path scope.Path) error {
	if !actor.Scope().Touches(path) {
		return domain.ErrTaskNotFound
	}
	if !actor.CanIn(authz.TaskVerify, path) {
		return scope.ErrOutOfScope
	}
	return nil
}

func ensureProgramImport(actor authz.Principal) error {
	if !actor.Can(authz.ProgramImport) {
		return scope.ErrOutOfScope
	}
	return nil
}

func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate id: %w", err)
	}
	return id, nil
}

func pageOf[T any](rows []T, limit int, id func(T) uuid.UUID) Page[T] {
	var out Page[T]
	if len(rows) > limit {
		rows = rows[:limit]
		out.Next = id(rows[limit-1])
	}
	out.Items = rows
	return out
}

func enqueue(ctx context.Context, box outboxStore, tenantID uuid.UUID, eventType string, payload any, now time.Time) error {
	id, err := newID()
	if err != nil {
		return err
	}
	ev, err := domain.NewOutboxEvent(id, tenantID, eventType, payload, now)
	if err != nil {
		return err
	}
	return box.Insert(ctx, ev)
}
