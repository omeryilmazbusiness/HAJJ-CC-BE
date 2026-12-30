package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Programs imports Cahiziye plans and spawns Imtithal checklists as task batches.
type Programs struct {
	base
	batches  batchStore
	tasks    taskStore
	units    unitStore
	profiles slaStore
	outbox   outboxStore
	paths    PathLocator
	places   PlaceEnumerator
	history  logStore
}

func NewPrograms(
	tx Transactor, batches batchStore, tasks taskStore, units unitStore, profiles slaStore,
	outbox outboxStore, paths PathLocator, places PlaceEnumerator, log audit.Recorder, now func() time.Time,
) *Programs {
	return &Programs{
		base:    base{tx: tx, log: log, now: now},
		batches: batches, tasks: tasks, units: units, profiles: profiles,
		outbox: outbox, paths: paths, places: places,
	}
}

// ImportItem is one Excel/plan row turned into a Cahiziye task.
type ImportItem struct {
	Code         string
	Title        string
	Description  string
	Priority     string
	ScopeKind    scope.Kind
	ScopeID      uuid.UUID
	SLAProfileID uuid.UUID
	AssigneeID   uuid.UUID
	ExpandUnits  string
}

// ImportCahiziye creates a batch and one task per plan row (Excel → JSON).
type ImportCahiziye struct {
	Name     string
	SeasonID uuid.UUID
	Items    []ImportItem
}

func (s *Programs) ImportCahiziye(ctx context.Context, in ImportCahiziye) (*domain.WorkBatch, []*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := ensureProgramImport(actor); err != nil {
		return nil, nil, err
	}
	if len(in.Items) == 0 {
		return nil, nil, domain.ErrBatchInvalid.WithFields(map[string]string{"items": "must contain at least one row"})
	}
	batchID, err := newID()
	if err != nil {
		return nil, nil, err
	}
	var batch *domain.WorkBatch
	var created []*domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if batch, err = domain.NewWorkBatch(batchID, actor.TenantID, actor.UserID,
			domain.ProgramCahiziye, in.Name, domain.BatchSourceExcel, in.SeasonID, len(in.Items), s.now()); err != nil {
			return err
		}
		if err := s.batches.Insert(ctx, batch); err != nil {
			return err
		}
		created = make([]*domain.Task, 0, len(in.Items))
		for _, item := range in.Items {
			task, err := s.insertProgramTask(ctx, actor.TenantID, actor.UserID, batch.ID, domain.ProgramCahiziye, item)
			if err != nil {
				return err
			}
			created = append(created, task)
		}
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventBatchImported, map[string]any{
			"batch_id": batch.ID, "program": batch.Program, "item_count": batch.ItemCount,
		}, s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityBatch, didImport, batch.ID, nil, map[string]any{
			"program": batch.Program, "name": batch.Name, "item_count": batch.ItemCount,
		}, nil)
	})
	if err != nil {
		return nil, nil, err
	}
	return batch, created, nil
}

// ChecklistItem is one Imtithal checklist line.
type ChecklistItem struct {
	Code        string
	Title       string
	Description string
	Priority    string
}

// SpawnImtithal fans a checklist out to one task per item × camp.
type SpawnImtithal struct {
	Name    string
	Items   []ChecklistItem
	CampIDs []uuid.UUID
}

func (s *Programs) SpawnImtithal(ctx context.Context, in SpawnImtithal) (*domain.WorkBatch, []*domain.Task, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := ensureProgramImport(actor); err != nil {
		return nil, nil, err
	}
	if len(in.Items) == 0 {
		return nil, nil, domain.ErrBatchInvalid.WithFields(map[string]string{"items": "must contain at least one checklist line"})
	}
	if len(in.CampIDs) == 0 {
		return nil, nil, domain.ErrBatchInvalid.WithFields(map[string]string{"camp_ids": "must contain at least one camp"})
	}
	total := len(in.Items) * len(in.CampIDs)
	batchID, err := newID()
	if err != nil {
		return nil, nil, err
	}
	var batch *domain.WorkBatch
	var created []*domain.Task
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if batch, err = domain.NewWorkBatch(batchID, actor.TenantID, actor.UserID,
			domain.ProgramImtithal, in.Name, domain.BatchSourceChecklist, uuid.Nil, total, s.now()); err != nil {
			return err
		}
		if err := s.batches.Insert(ctx, batch); err != nil {
			return err
		}
		created = make([]*domain.Task, 0, total)
		for _, campID := range in.CampIDs {
			path, err := s.paths.Locate(ctx, scope.Camp, campID)
			if err != nil {
				return err
			}
			if err := ensureCreatable(actor, path); err != nil {
				return err
			}
			for _, item := range in.Items {
				task, err := s.insertProgramTask(ctx, actor.TenantID, actor.UserID, batch.ID, domain.ProgramImtithal, ImportItem{
					Code: item.Code, Title: item.Title, Description: item.Description, Priority: item.Priority,
					ScopeKind: scope.Camp, ScopeID: campID,
				})
				if err != nil {
					return err
				}
				created = append(created, task)
			}
		}
		if err := enqueue(ctx, s.outbox, actor.TenantID, domain.EventBatchImported, map[string]any{
			"batch_id": batch.ID, "program": batch.Program, "item_count": batch.ItemCount,
		}, s.now()); err != nil {
			return err
		}
		return s.record(ctx, actor, entityBatch, didImport, batch.ID, nil, map[string]any{
			"program": batch.Program, "name": batch.Name, "item_count": batch.ItemCount,
		}, nil)
	})
	if err != nil {
		return nil, nil, err
	}
	return batch, created, nil
}

func (s *Programs) GetBatch(ctx context.Context, id uuid.UUID) (*domain.WorkBatch, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var batch *domain.WorkBatch
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		batch, err = s.batches.FindByID(ctx, id)
		return err
	})
	return batch, err
}

// ListBatches selects one page of work batches.
type ListBatches struct {
	PageRequest
	Program string
}

func (s *Programs) ListBatches(ctx context.Context, in ListBatches) (Page[*domain.WorkBatch], error) {
	actor, err := caller(ctx)
	if err != nil {
		return Page[*domain.WorkBatch]{}, err
	}
	limit := in.size()
	var rows []*domain.WorkBatch
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		rows, err = s.batches.List(ctx, in.Program, in.After, limit+1)
		return err
	})
	if err != nil {
		return Page[*domain.WorkBatch]{}, err
	}
	return pageOf(rows, limit, func(b *domain.WorkBatch) uuid.UUID { return b.ID }), nil
}

func (s *Programs) insertProgramTask(ctx context.Context, tenantID, createdBy, batchID uuid.UUID, program string, item ImportItem) (*domain.Task, error) {
	id, err := newID()
	if err != nil {
		return nil, err
	}
	path, err := resolvePath(ctx, s.paths, item.ScopeKind, item.ScopeID)
	if err != nil {
		return nil, err
	}
	actor, _ := caller(ctx)
	if err := ensureCreatable(actor, path); err != nil {
		return nil, err
	}
	var profile *domain.SLAProfile
	if item.SLAProfileID != uuid.Nil {
		if profile, err = s.profiles.FindByID(ctx, item.SLAProfileID); err != nil {
			return nil, err
		}
	}
	attrs := domain.TaskAttributes{
		Title: item.Title, Description: item.Description, Priority: item.Priority,
		Program: program, ExternalCode: item.Code, BatchID: batchID,
		SLAProfileID: item.SLAProfileID, AssigneeID: item.AssigneeID,
	}
	task, err := domain.NewTask(id, tenantID, createdBy, path, attrs, profile, s.now())
	if err != nil {
		return nil, err
	}
	helper := &Tasks{base: s.base, units: s.units, places: s.places, paths: s.paths, history: s.history}
	unitPaths, err := helper.unitPathsFor(ctx, path, item.ExpandUnits)
	if err != nil {
		return nil, err
	}
	task.UnitsTotal = len(unitPaths)
	if err := s.tasks.Insert(ctx, task); err != nil {
		return nil, err
	}
	if err := helper.insertUnits(ctx, task, unitPaths); err != nil {
		return nil, err
	}
	if err := helper.tellCreated(ctx, actor, task); err != nil {
		return nil, err
	}
	if err := enqueue(ctx, s.outbox, tenantID, domain.EventTaskCreated, taskPayload(task), s.now()); err != nil {
		return nil, err
	}
	return task, nil
}

func resolvePath(ctx context.Context, paths PathLocator, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	if kind == "" || kind == scope.Company {
		if id != uuid.Nil {
			return scope.Path{}, domain.ErrScopeInvalid.WithFields(map[string]string{"scope_id": "must be empty for company scope"})
		}
		return scope.Path{}, nil
	}
	if id == uuid.Nil {
		return scope.Path{}, domain.ErrScopeInvalid.WithFields(map[string]string{"scope_id": "is required"})
	}
	if paths == nil {
		return scope.Path{}, domain.ErrScopeInvalid
	}
	return paths.Locate(ctx, kind, id)
}
