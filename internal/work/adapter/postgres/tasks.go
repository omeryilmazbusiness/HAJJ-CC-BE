package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

const taskColumns = `id, tenant_id, number, units_blocked, units_ready, title, description, status, priority, program, external_code, batch_id,
	sector_id, region_id, camp_id, tent_id,
	assignee_id, created_by, sla_profile_id,
	due_at, warn_at, breach_at, warn_sent, breached_handled, last_escalation_at,
	started_at, completed_at, units_total, units_done, created_at, updated_at`

var taskPath = pg.ScopeColumns{Sector: "sector_id", Region: "region_id", Camp: "camp_id", Tent: "tent_id"}

// TaskRepository stores tasks.
type TaskRepository struct {
	db *pg.DB
}

func NewTaskRepository(db *pg.DB) *TaskRepository { return &TaskRepository{db: db} }

func (r *TaskRepository) Insert(ctx context.Context, t *domain.Task) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	// One task at a time per company, so that no two get the same number.
	if _, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('tasks.number:' || $1::text, 0))`, t.TenantID); err != nil {
		return fmt.Errorf("lock task number: %w", err)
	}
	err = q.QueryRow(ctx, "INSERT INTO tasks ("+taskColumns+") VALUES ("+
		"$1,$2,(SELECT coalesce(max(number), 0) + 1 FROM tasks WHERE tenant_id = $2),$29,$30,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28) RETURNING number",
		t.ID, t.TenantID, t.Title, t.Description, t.Status, t.Priority, t.Program, t.ExternalCode, nullUUID(t.BatchID),
		nullUUID(t.Path.SectorID), nullUUID(t.Path.RegionID), nullUUID(t.Path.CampID), nullUUID(t.Path.TentID),
		nullUUID(t.AssigneeID), t.CreatedBy, nullUUID(t.SLAProfileID),
		nullTime(t.DueAt), nullTime(t.WarnAt), nullTime(t.BreachAt), t.WarnSent, t.BreachedHandled, nullTime(t.LastEscalationAt),
		nullTime(t.StartedAt), nullTime(t.CompletedAt), t.UnitsTotal, t.UnitsDone, t.CreatedAt, t.UpdatedAt, t.UnitsBlocked, t.UnitsReady).Scan(&t.Number)
	switch {
	case pg.IsUniqueViolation(err, "tasks_pkey") || pg.IsUniqueViolation(err, "tasks_tenant_id_id_key"):
		return domain.ErrTaskExists
	case pg.IsForeignKeyViolation(err):
		// The place and the SLA profile were read in this transaction.
		return domain.ErrAssigneeNotFound
	case err != nil:
		return fmt.Errorf("insert task: %w", err)
	}
	return nil
}

func (r *TaskRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return r.findOne(ctx, "SELECT "+taskColumns+" FROM tasks WHERE id = $1", id)
}

func (r *TaskRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Task, error) {
	return r.findOne(ctx, "SELECT "+taskColumns+" FROM tasks WHERE id = $1 FOR UPDATE", id)
}

func (r *TaskRepository) Update(ctx context.Context, t *domain.Task) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE tasks SET
			title = $2, description = $3, status = $4, priority = $5,
			program = $6, external_code = $7, batch_id = $8,
			assignee_id = $9, sla_profile_id = $10,
			due_at = $11, warn_at = $12, breach_at = $13,
			warn_sent = $14, breached_handled = $15, last_escalation_at = $16,
			started_at = $17, completed_at = $18, units_total = $19, units_done = $20, updated_at = $21, units_blocked = $22, units_ready = $23
		WHERE id = $1`,
		t.ID, t.Title, t.Description, t.Status, t.Priority,
		t.Program, t.ExternalCode, nullUUID(t.BatchID),
		nullUUID(t.AssigneeID), nullUUID(t.SLAProfileID),
		nullTime(t.DueAt), nullTime(t.WarnAt), nullTime(t.BreachAt),
		t.WarnSent, t.BreachedHandled, nullTime(t.LastEscalationAt),
		nullTime(t.StartedAt), nullTime(t.CompletedAt), t.UnitsTotal, t.UnitsDone, t.UpdatedAt, t.UnitsBlocked, t.UnitsReady)
	switch {
	case pg.IsForeignKeyViolation(err):
		return domain.ErrAssigneeNotFound
	case err != nil:
		return fmt.Errorf("update task: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrTaskNotFound
	}
	return nil
}

func (r *TaskRepository) List(ctx context.Context, in app.TaskFilter) ([]*domain.Task, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.text("status", in.Status)
	f.text("program", in.Program)
	f.equal("assignee_id", in.Assignee)
	f.equal("batch_id", in.BatchID)
	f.since("updated_at", in.ChangedSince)
	f.conditions = append(f.conditions, pg.Covered(in.Visible, taskPath, &f.args))
	query, args := f.query("SELECT "+taskColumns+" FROM tasks", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Task, error) {
		return scanTask(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	return out, nil
}

func (r *TaskRepository) DueForWarn(ctx context.Context, now time.Time, limit int) ([]*domain.Task, error) {
	return r.due(ctx, `
		SELECT `+taskColumns+` FROM tasks
		WHERE status IN ('open', 'in_progress', 'ready_to_test')
		  AND warn_at IS NOT NULL AND warn_at <= $1 AND NOT warn_sent
		ORDER BY warn_at, id LIMIT $2`, now, limit)
}

func (r *TaskRepository) DueForBreach(ctx context.Context, now time.Time, limit int) ([]*domain.Task, error) {
	return r.due(ctx, `
		SELECT `+taskColumns+` FROM tasks
		WHERE status IN ('open', 'in_progress', 'ready_to_test')
		  AND breach_at IS NOT NULL AND breach_at <= $1 AND NOT breached_handled
		ORDER BY breach_at, id LIMIT $2`, now, limit)
}

func (r *TaskRepository) due(ctx context.Context, query string, now time.Time, limit int) ([]*domain.Task, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, query, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list due tasks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Task, error) {
		return scanTask(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list due tasks: %w", err)
	}
	return out, nil
}

func (r *TaskRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Task, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	t, err := scanTask(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find task: %w", err)
	}
	return t, nil
}

func scanTask(row pgx.Row) (*domain.Task, error) {
	var t domain.Task
	var batch, sector, region, camp, tent, assignee, sla *uuid.UUID
	var due, warn, breach, lastEsc, started, completed *time.Time
	err := row.Scan(
		&t.ID, &t.TenantID, &t.Number, &t.UnitsBlocked, &t.UnitsReady, &t.Title, &t.Description, &t.Status, &t.Priority, &t.Program, &t.ExternalCode, &batch,
		&sector, &region, &camp, &tent,
		&assignee, &t.CreatedBy, &sla,
		&due, &warn, &breach, &t.WarnSent, &t.BreachedHandled, &lastEsc,
		&started, &completed, &t.UnitsTotal, &t.UnitsDone, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	t.BatchID = derefID(batch)
	t.Path = scope.Path{
		SectorID: derefID(sector), RegionID: derefID(region),
		CampID: derefID(camp), TentID: derefID(tent),
	}
	t.AssigneeID = derefID(assignee)
	t.SLAProfileID = derefID(sla)
	t.DueAt, t.WarnAt, t.BreachAt = derefTime(due), derefTime(warn), derefTime(breach)
	t.LastEscalationAt, t.StartedAt, t.CompletedAt = derefTime(lastEsc), derefTime(started), derefTime(completed)
	t.CreatedAt, t.UpdatedAt = t.CreatedAt.UTC(), t.UpdatedAt.UTC()
	return &t, nil
}

func derefID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}
