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

// ObjectGuard verifies that evidence object keys were issued for this tenant
// and that the bytes exist in object storage. Nil disables the check (local
// tests without a bucket).
type ObjectGuard interface {
	EnsureUploaded(ctx context.Context, tenantID uuid.UUID, objectKey string) error
}

// MediaLinks signs links to look at a photo.
type MediaLinks interface {
	Link(ctx context.Context, tenantID uuid.UUID, objectKey string) (string, error)
}

// EvidenceKeyCheck validates a work-evidence object_key layout for one unit.
type EvidenceKeyCheck func(tenantID, taskID, unitID uuid.UUID, objectKey string) error

// Tasks manages create, assign and lifecycle of work items.
type Tasks struct {
	base
	tasks    taskStore
	units    unitStore
	profiles slaStore
	evidence evidenceStore
	outbox   outboxStore
	paths    PathLocator
	places   PlaceEnumerator
	objects  ObjectGuard
	keyCheck EvidenceKeyCheck
	links    MediaLinks
	history  logStore
	chain    Superiors
}

func NewTasks(
	tx Transactor, tasks taskStore, units unitStore, profiles slaStore, evidence evidenceStore,
	outbox outboxStore, paths PathLocator, places PlaceEnumerator, log audit.Recorder, now func() time.Time,
) *Tasks {
	return &Tasks{
		base:  base{tx: tx, log: log, now: now},
		tasks: tasks, units: units, profiles: profiles, evidence: evidence,
		outbox: outbox, paths: paths, places: places,
	}
}

// WithObjectStore enables server-issued key + HeadObject checks on evidence.
func (s *Tasks) WithObjectStore(objects ObjectGuard, keyCheck EvidenceKeyCheck) *Tasks {
	s.objects = objects
	s.keyCheck = keyCheck
	return s
}

// WithSuperiors keeps people from checking the work of those above them.
func (s *Tasks) WithSuperiors(chain Superiors) *Tasks {
	s.chain = chain
	return s
}

// ensureMayCheck lets whoever answers for the whole company check everything:
// nobody is above them to do it.
func (s *Tasks) ensureMayCheck(ctx context.Context, actor authz.Principal, task *domain.Task, unitID uuid.UUID) error {
	if actor.ScopeFor(authz.TaskVerify).Unrestricted() {
		return nil
	}
	evidence, err := s.evidence.ListByUnit(ctx, unitID)
	if err != nil {
		return err
	}
	did := make([]uuid.UUID, 0, len(evidence)+1)
	if task.AssigneeID != uuid.Nil {
		did = append(did, task.AssigneeID)
	}
	for _, e := range evidence {
		did = append(did, e.UploadedBy)
	}
	var above []uuid.UUID
	if s.chain != nil {
		if above, err = s.chain.SuperiorIDs(ctx, actor.UserID); err != nil {
			return err
		}
	}
	return domain.EnsureMayCheck(actor.UserID, above, did)
}

// WithMediaLinks adds a link to look at it to the evidence that is listed.
func (s *Tasks) WithMediaLinks(links MediaLinks) *Tasks {
	s.links = links
	return s
}

// CreateTask is the input for creating a task. ID may be client-supplied
// (idempotent retries); uuid.Nil asks the server to mint one.
// ExpandUnits=ExpandTent under a camp opens one unit per tent (impact area).
type CreateTask struct {
	ID           uuid.UUID
	Title        string
	Description  string
	Priority     string
	Program      string
	ExternalCode string
	BatchID      uuid.UUID
	ScopeKind    scope.Kind
	ScopeID      uuid.UUID
	SLAProfileID uuid.UUID
	AssigneeID   uuid.UUID
	ExpandUnits  string
	// RecipientIDs are required for announcement tasks (who must ack).
	RecipientIDs []uuid.UUID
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
			Program: in.Program, ExternalCode: in.ExternalCode, BatchID: in.BatchID,
			SLAProfileID: in.SLAProfileID, AssigneeID: in.AssigneeID,
		}
		if task, err = domain.NewTask(id, actor.TenantID, actor.UserID, path, attrs, profile, s.now()); err != nil {
			return err
		}
		if domain.PolicyFor(task.Program).IsAnnouncement() {
			recipients := uniqueIDs(in.RecipientIDs)
			if len(recipients) == 0 {
				return domain.ErrRecipientsRequired
			}
			if len(recipients) > domain.MaxUnitsPerTask {
				return domain.ErrUnitInvalid.WithFields(map[string]string{"recipient_ids": "too many recipients"})
			}
			task.UnitsTotal = len(recipients)
			if err := s.tasks.Insert(ctx, task); err != nil {
				return err
			}
			if err := s.insertRecipientUnits(ctx, task, recipients); err != nil {
				return err
			}
		} else {
			unitPaths, err := s.unitPathsFor(ctx, path, in.ExpandUnits)
			if err != nil {
				return err
			}
			task.UnitsTotal = len(unitPaths)
			if err := s.tasks.Insert(ctx, task); err != nil {
				return err
			}
			if err := s.insertUnits(ctx, task, unitPaths); err != nil {
				return err
			}
		}
		if err := s.tellCreated(ctx, actor, task); err != nil {
			return err
		}
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskCreated, byActor(actor, taskPayload(task)), s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTask, didCreate, task.ID, nil, taskRecord(task), map[string]any{
			"units_total": task.UnitsTotal, "assignee_id": nullID(task.AssigneeID), "program": task.Program,
		})
	})
	if err != nil {
		return nil, err
	}
	return task, nil
}

// UpdateTask is everything about a task that can be changed later.
type UpdateTask struct {
	Title        string
	Description  string
	Priority     string
	Program      string
	SLAProfileID uuid.UUID
	AssigneeID   uuid.UUID
}

// Update changes a task that is not closed. Another assignee needs task.assign
// too and is announced as in Assign.
func (s *Tasks) Update(ctx context.Context, id uuid.UUID, in UpdateTask) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if task, err = s.tasks.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureCreatable(actor, task.Path); err != nil {
			return err
		}
		reassigned := in.AssigneeID != task.AssigneeID
		if reassigned {
			if err := ensureAssignable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
				return err
			}
		}
		var profile *domain.SLAProfile
		if in.SLAProfileID != uuid.Nil {
			if profile, err = s.profiles.FindByID(ctx, in.SLAProfileID); err != nil {
				return err
			}
		}
		before := taskRecord(task)
		if err := task.Update(domain.TaskAttributes{
			Title: in.Title, Description: in.Description, Priority: in.Priority, Program: in.Program,
			ExternalCode: task.ExternalCode, SLAProfileID: in.SLAProfileID, AssigneeID: in.AssigneeID,
		}, profile, s.now()); err != nil {
			return err
		}
		if err := s.tasks.Update(ctx, task); err != nil {
			return err
		}
		if reassigned {
			if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskAssigned, byActor(actor, taskPayload(task)), s.now()); err != nil {
				return err
			}
			if err := s.tellAssigned(ctx, actor, task); err != nil {
				return err
			}
		}
		if err := s.tell(ctx, actor, id, uuid.Nil, domain.LogChanged, ""); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTask, didUpdate, id, before, taskRecord(task), nil)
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
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskAssigned, byActor(actor, taskPayload(task)), s.now()); err != nil {
			return err
		}
		if err := s.tellAssigned(ctx, actor, task); err != nil {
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
	return s.transition(ctx, id, didStart, (*domain.Task).Start, "", ensureMutable)
}

func (s *Tasks) Complete(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return s.transition(ctx, id, didComplete, (*domain.Task).Complete, domain.EventTaskCompleted, ensureMutable)
}

func (s *Tasks) Cancel(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return s.transition(ctx, id, didCancel, (*domain.Task).Cancel, domain.EventTaskCancelled, ensureMutable)
}

// SubmitForTest is only valid for single-unit tasks; otherwise use SubmitUnit.
func (s *Tasks) SubmitForTest(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	unit, err := s.soleUnit(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.SubmitUnit(ctx, id, unit.ID); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Verify is only valid for single-unit tasks; otherwise use VerifyUnit.
func (s *Tasks) Verify(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	unit, err := s.soleUnit(ctx, id)
	if err != nil {
		return nil, err
	}
	if _, err := s.VerifyUnit(ctx, id, unit.ID); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func (s *Tasks) AddEvidence(ctx context.Context, taskID uuid.UUID, kind, objectKey, contentType string) (*domain.TaskEvidence, error) {
	unit, err := s.soleUnit(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.AddUnitEvidence(ctx, taskID, unit.ID, kind, objectKey, contentType)
}

func (s *Tasks) ListEvidence(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskEvidence, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.TaskEvidence
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, err := s.tasks.FindByID(ctx, taskID)
		if err != nil {
			return err
		}
		if err := ensureReadable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		rows, err = s.evidence.ListByTask(ctx, taskID)
		return err
	})
	if err != nil || s.links == nil {
		return rows, err
	}
	for _, e := range rows {
		if e.URL, err = s.links.Link(ctx, actor.TenantID, e.ObjectKey); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func (s *Tasks) ListUnits(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskUnit, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var rows []*domain.TaskUnit
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, err := s.tasks.FindByID(ctx, taskID)
		if err != nil {
			return err
		}
		if err := ensureReadable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		rows, err = s.units.ListByTask(ctx, taskID)
		return err
	})
	return rows, err
}

func (s *Tasks) AddUnitEvidence(ctx context.Context, taskID, unitID uuid.UUID, kind, objectKey, contentType string) (*domain.TaskEvidence, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.guardEvidenceObject(ctx, actor.TenantID, taskID, unitID, objectKey); err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	var ev *domain.TaskEvidence
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, unit, err := s.lockTaskUnit(ctx, taskID, unitID)
		if err != nil {
			return err
		}
		if err := ensureSubmitTest(actor, task.Path); err != nil {
			if err := ensureMutable(actor, task.Path); err != nil {
				return err
			}
		}
		if unit.Status == domain.StatusDone || unit.Status == domain.StatusCancelled {
			return domain.ErrTaskClosed
		}
		if ev, err = domain.NewTaskEvidence(id, actor.TenantID, taskID, unitID, actor.UserID, kind, objectKey, contentType, s.now()); err != nil {
			return err
		}
		if err := s.evidence.Insert(ctx, ev); err != nil {
			return err
		}
		return s.record(ctx, actor, entityEvidence, didCreate, ev.ID, nil, map[string]any{
			"task_id": taskID, "unit_id": unitID, "kind": ev.Kind, "object_key": ev.ObjectKey,
			"place": string(unit.Path.Kind()),
		}, nil)
	})
	return ev, err
}

func (s *Tasks) SubmitUnit(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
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
		if !domain.PolicyFor(task.Program).AllowsReadyToTest() {
			return domain.ErrAckInvalid
		}
		if err := ensureSubmitTest(actor, task.Path); err != nil {
			return err
		}
		count, err := s.evidence.CountByUnit(ctx, unitID, u.ReturnedAt)
		if err != nil {
			return err
		}
		before := unitRecord(u)
		if err := u.SubmitForTest(count, s.now()); err != nil {
			return err
		}
		if err := s.units.Update(ctx, u); err != nil {
			return err
		}
		if err := s.resyncTask(ctx, task); err != nil {
			return err
		}
		unit = u
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskReadyToTest, unitPayload(actor, task, u), s.now()); err != nil {
			return err
		}
		if err := s.tell(ctx, actor, taskID, unitID, domain.LogSubmitted, ""); err != nil {
			return err
		}
		return s.record(ctx, actor, entityUnit, didSubmitTest, unitID, before, unitRecord(u), map[string]any{
			"task_id": taskID, "evidence_count": count, "progress_percent": task.ProgressPercent(),
		})
	})
	return unit, err
}

func (s *Tasks) VerifyUnit(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
	return s.checkUnit(ctx, taskID, unitID, check{
		did: didVerify, step: domain.LogVerified,
		move: func(u *domain.TaskUnit) error { return u.Verify(s.now()) },
		event: func(t *domain.Task) string {
			if t.Status == domain.StatusDone {
				return domain.EventTaskCompleted
			}
			return domain.EventTaskVerified
		},
	})
}

// ReturnUnit gives work that was sent in back, with a word why.
func (s *Tasks) ReturnUnit(ctx context.Context, taskID, unitID uuid.UUID, why string) (*domain.TaskUnit, error) {
	note, err := domain.CleanNote(why)
	if err != nil {
		return nil, err
	}
	return s.checkUnit(ctx, taskID, unitID, check{
		did: didReturn, step: domain.LogReturned, note: note,
		move:  func(u *domain.TaskUnit) error { return u.Return(note, s.now()) },
		event: func(*domain.Task) string { return domain.EventTaskReturned },
	})
}

// check is what somebody says about work that was sent in.
type check struct {
	did, step, note string
	move            func(*domain.TaskUnit) error
	event           func(*domain.Task) string
}

func (s *Tasks) checkUnit(ctx context.Context, taskID, unitID uuid.UUID, c check) (*domain.TaskUnit, error) {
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
		if !domain.PolicyFor(task.Program).RequiresVerification() {
			return domain.ErrAckInvalid
		}
		if err := ensureVerify(actor, task.Path); err != nil {
			return err
		}
		if err := s.ensureMayCheck(ctx, actor, task, unitID); err != nil {
			return err
		}
		before := unitRecord(u)
		if err := c.move(u); err != nil {
			return err
		}
		if err := s.units.Update(ctx, u); err != nil {
			return err
		}
		if err := s.resyncTask(ctx, task); err != nil {
			return err
		}
		unit = u
		if err := enqueue(ctx, s.outbox, actor.TenantID, c.event(task), unitPayload(actor, task, u), s.now()); err != nil {
			return err
		}
		if err := s.tell(ctx, actor, taskID, unitID, c.step, c.note); err != nil {
			return err
		}
		return s.record(ctx, actor, entityUnit, c.did, unitID, before, unitRecord(u), map[string]any{
			"task_id": taskID, "progress_percent": task.ProgressPercent(), "task_status": task.Status,
		})
	})
	return unit, err
}

var stepOf = map[string]string{didStart: domain.LogStarted, didComplete: domain.LogCompleted, didCancel: domain.LogCancelled}

type guardFn func(authz.Principal, scope.Path) error

func (s *Tasks) transition(ctx context.Context, id uuid.UUID, did string, move func(*domain.Task, time.Time) error, event string, guard guardFn) (*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var task *domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if task, err = s.tasks.LockByID(ctx, id); err != nil {
			return err
		}
		if err := guard(actor, task.Path); err != nil {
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
			if err := enqueue(ctx, s.outbox, actor.TenantID, event, byActor(actor, taskPayload(task)), s.now()); err != nil {
				return err
			}
		}
		if err := s.tell(ctx, actor, id, uuid.Nil, stepOf[did], ""); err != nil {
			return err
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
	Program  string
	Assignee uuid.UUID
	BatchID  uuid.UUID
	// ChangedSince leaves out what has not changed from then on.
	ChangedSince time.Time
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
			Visible: visible, Status: in.Status, Program: in.Program, Assignee: in.Assignee,
			BatchID: in.BatchID, ChangedSince: in.ChangedSince, After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return Page[*domain.Task]{}, err
	}
	return pageOf(rows, limit, func(t *domain.Task) uuid.UUID { return t.ID }), nil
}

func (s *Tasks) resolvePath(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	return resolvePath(ctx, s.paths, kind, id)
}

func (s *Tasks) unitPathsFor(ctx context.Context, path scope.Path, expand string) ([]scope.Path, error) {
	switch expand {
	case "", "none":
		return []scope.Path{path}, nil
	case ExpandTent:
		if path.Kind() != scope.Camp || path.CampID == uuid.Nil {
			return nil, domain.ErrUnitInvalid.WithFields(map[string]string{
				"expand_units": "tent expansion requires a camp scope",
			})
		}
		if s.places == nil {
			return nil, domain.ErrUnitInvalid.WithFields(map[string]string{"expand_units": "is unavailable"})
		}
		paths, err := s.places.ListTentPaths(ctx, path.CampID)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, domain.ErrUnitInvalid.WithFields(map[string]string{
				"expand_units": "camp has no tents to cover",
			})
		}
		if len(paths) > domain.MaxUnitsPerTask {
			return nil, domain.ErrUnitInvalid.WithFields(map[string]string{
				"expand_units": "too many tents for one task",
			})
		}
		return paths, nil
	default:
		return nil, domain.ErrUnitInvalid.WithFields(map[string]string{
			"expand_units": "must be tent or empty",
		})
	}
}

func (s *Tasks) insertUnits(ctx context.Context, task *domain.Task, paths []scope.Path) error {
	units := make([]*domain.TaskUnit, 0, len(paths))
	for _, path := range paths {
		id, err := newID()
		if err != nil {
			return err
		}
		u, err := domain.NewTaskUnit(id, task.TenantID, task.ID, path, s.now())
		if err != nil {
			return err
		}
		units = append(units, u)
	}
	return s.units.InsertMany(ctx, units)
}

func (s *Tasks) insertRecipientUnits(ctx context.Context, task *domain.Task, recipients []uuid.UUID) error {
	units := make([]*domain.TaskUnit, 0, len(recipients))
	for _, recipientID := range recipients {
		id, err := newID()
		if err != nil {
			return err
		}
		u, err := domain.NewRecipientUnit(id, task.TenantID, task.ID, recipientID, s.now())
		if err != nil {
			return err
		}
		units = append(units, u)
	}
	return s.units.InsertMany(ctx, units)
}

func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// Acknowledge records that the caller read and understood an announcement unit.
func (s *Tasks) Acknowledge(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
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
		if !domain.PolicyFor(task.Program).IsAnnouncement() {
			return domain.ErrAckInvalid
		}
		before := unitRecord(u)
		if err := u.Acknowledge(actor.UserID, s.now()); err != nil {
			return err
		}
		if err := s.units.Update(ctx, u); err != nil {
			return err
		}
		if err := s.resyncTask(ctx, task); err != nil {
			return err
		}
		unit = u
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventTaskAcknowledged, map[string]any{
			"task_id": taskID, "unit_id": unitID, "status": u.Status,
			"progress_percent": task.ProgressPercent(),
		}, s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityUnit, didAcknowledge, unitID, before, unitRecord(u), map[string]any{
			"task_id": taskID, "progress_percent": task.ProgressPercent(), "task_status": task.Status,
		})
	})
	return unit, err
}

func (s *Tasks) soleUnit(ctx context.Context, taskID uuid.UUID) (*domain.TaskUnit, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var unit *domain.TaskUnit
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		task, err := s.tasks.FindByID(ctx, taskID)
		if err != nil {
			return err
		}
		if err := ensureReadable(actor, task.Path, domain.ErrTaskNotFound); err != nil {
			return err
		}
		rows, err := s.units.ListByTask(ctx, taskID)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return domain.ErrUnitsRequired
		}
		unit = rows[0]
		return nil
	})
	return unit, err
}

func (s *Tasks) lockTaskUnit(ctx context.Context, taskID, unitID uuid.UUID) (*domain.Task, *domain.TaskUnit, error) {
	task, err := s.tasks.LockByID(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	unit, err := s.units.LockByID(ctx, unitID)
	if err != nil {
		return nil, nil, err
	}
	if unit.TaskID != taskID {
		return nil, nil, domain.ErrUnitNotFound
	}
	return task, unit, nil
}

func (s *Tasks) resyncTask(ctx context.Context, task *domain.Task) error {
	rows, err := s.units.ListByTask(ctx, task.ID)
	if err != nil {
		return err
	}
	task.SyncFromUnits(domain.AggregateUnits(rows), s.now())
	return s.tasks.Update(ctx, task)
}

func taskRecord(t *domain.Task) map[string]any {
	return map[string]any{
		"title": t.Title, "status": t.Status, "priority": t.Priority, "program": t.Program,
		"external_code": t.ExternalCode, "batch_id": nullID(t.BatchID),
		"assignee_id": nullID(t.AssigneeID), "sla_profile_id": nullID(t.SLAProfileID),
		"sector_id": nullID(t.Path.SectorID), "region_id": nullID(t.Path.RegionID),
		"camp_id": nullID(t.Path.CampID), "tent_id": nullID(t.Path.TentID),
		"units_total": t.UnitsTotal, "units_done": t.UnitsDone, "progress_percent": t.ProgressPercent(),
	}
}

func taskPayload(t *domain.Task) map[string]any {
	return map[string]any{
		"task_id": t.ID, "title": t.Title, "status": t.Status, "program": t.Program,
		"assignee_id": nullID(t.AssigneeID), "priority": t.Priority,
		"units_total": t.UnitsTotal, "units_done": t.UnitsDone, "progress_percent": t.ProgressPercent(),
	}
}

func unitPayload(actor authz.Principal, t *domain.Task, u *domain.TaskUnit) map[string]any {
	return map[string]any{
		"task_id": t.ID, "unit_id": u.ID, "status": u.Status, "progress_percent": t.ProgressPercent(), "by": actor.UserID,
	}
}

// byActor says who did it, so that they need not be told.
func byActor(actor authz.Principal, payload map[string]any) map[string]any {
	payload["by"] = actor.UserID
	return payload
}

func unitRecord(u *domain.TaskUnit) map[string]any {
	return map[string]any{
		"status": u.Status, "task_id": u.TaskID, "recipient_id": nullID(u.RecipientID),
		"sector_id": nullID(u.Path.SectorID), "region_id": nullID(u.Path.RegionID),
		"camp_id": nullID(u.Path.CampID), "tent_id": nullID(u.Path.TentID),
	}
}

func nullID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func (s *Tasks) guardEvidenceObject(ctx context.Context, tenantID, taskID, unitID uuid.UUID, objectKey string) error {
	if s.objects == nil && s.keyCheck == nil {
		return nil
	}
	if s.keyCheck != nil {
		if err := s.keyCheck(tenantID, taskID, unitID, objectKey); err != nil {
			return err
		}
	}
	if s.objects != nil {
		return s.objects.EnsureUploaded(ctx, tenantID, objectKey)
	}
	return nil
}
