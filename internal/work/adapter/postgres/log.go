package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// LogRepository stores the log of the tasks. It only ever grows.
type LogRepository struct {
	db *pg.DB
}

func NewLogRepository(db *pg.DB) *LogRepository { return &LogRepository{db: db} }

func (r *LogRepository) Insert(ctx context.Context, e *domain.LogEntry) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO task_log (id, tenant_id, task_id, unit_id, action, actor_id, person_id, note, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		e.ID, e.TenantID, e.TaskID, nullUUID(e.UnitID), e.Action, e.ActorID, nullUUID(e.PersonID), e.Note, e.At)
	if err != nil {
		return fmt.Errorf("insert task log: %w", err)
	}
	return nil
}

func (r *LogRepository) ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.LogEntry, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT l.id, l.tenant_id, l.task_id, l.unit_id, l.action, l.actor_id, a.full_name, l.person_id, coalesce(p.full_name, ''), l.note, l.created_at
		FROM task_log l JOIN users a ON a.id = l.actor_id LEFT JOIN users p ON p.id = l.person_id
		WHERE l.task_id = $1 ORDER BY l.created_at, l.id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list task log: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.LogEntry, error) {
		var e domain.LogEntry
		var unit, person *uuid.UUID
		if err := row.Scan(&e.ID, &e.TenantID, &e.TaskID, &unit, &e.Action, &e.ActorID, &e.ActorName, &person, &e.PersonName, &e.Note, &e.At); err != nil {
			return nil, err
		}
		e.UnitID, e.PersonID, e.At = derefID(unit), derefID(person), e.At.UTC()
		return &e, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list task log: %w", err)
	}
	return out, nil
}
