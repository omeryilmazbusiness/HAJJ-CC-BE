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
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

const unitColumns = `id, tenant_id, task_id, status, block_reason,
	sector_id, region_id, camp_id, tent_id, recipient_id,
	started_at, submitted_at, completed_at, created_at, updated_at, return_note, returned_at`

// UnitRepository stores task units (per-place progress).
type UnitRepository struct {
	db *pg.DB
}

func NewUnitRepository(db *pg.DB) *UnitRepository { return &UnitRepository{db: db} }

func (r *UnitRepository) Insert(ctx context.Context, u *domain.TaskUnit) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO task_units ("+unitColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)",
		u.ID, u.TenantID, u.TaskID, u.Status, u.BlockReason,
		nullUUID(u.Path.SectorID), nullUUID(u.Path.RegionID), nullUUID(u.Path.CampID), nullUUID(u.Path.TentID),
		nullUUID(u.RecipientID),
		nullTime(u.StartedAt), nullTime(u.SubmittedAt), nullTime(u.CompletedAt), u.CreatedAt, u.UpdatedAt, u.ReturnNote, nullTime(u.ReturnedAt))
	if err != nil {
		return fmt.Errorf("insert task unit: %w", err)
	}
	return nil
}

func (r *UnitRepository) InsertMany(ctx context.Context, units []*domain.TaskUnit) error {
	for _, u := range units {
		if err := r.Insert(ctx, u); err != nil {
			return err
		}
	}
	return nil
}

func (r *UnitRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.TaskUnit, error) {
	return r.findOne(ctx, "SELECT "+unitColumns+" FROM task_units WHERE id = $1", id)
}

func (r *UnitRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.TaskUnit, error) {
	return r.findOne(ctx, "SELECT "+unitColumns+" FROM task_units WHERE id = $1 FOR UPDATE", id)
}

func (r *UnitRepository) Update(ctx context.Context, u *domain.TaskUnit) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE task_units SET
			status = $2, started_at = $3, submitted_at = $4, completed_at = $5, updated_at = $6, block_reason = $7,
			return_note = $8, returned_at = $9
		WHERE id = $1`,
		u.ID, u.Status, nullTime(u.StartedAt), nullTime(u.SubmittedAt), nullTime(u.CompletedAt), u.UpdatedAt, u.BlockReason,
		u.ReturnNote, nullTime(u.ReturnedAt))
	switch {
	case err != nil:
		return fmt.Errorf("update task unit: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrUnitNotFound
	}
	return nil
}

func (r *UnitRepository) ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskUnit, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT "+unitColumns+" FROM task_units WHERE task_id = $1 ORDER BY id", taskID)
	if err != nil {
		return nil, fmt.Errorf("list task units: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.TaskUnit, error) {
		return scanUnit(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list task units: %w", err)
	}
	return out, nil
}

func (r *UnitRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.TaskUnit, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	u, err := scanUnit(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUnitNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find task unit: %w", err)
	}
	return u, nil
}

func scanUnit(row pgx.Row) (*domain.TaskUnit, error) {
	var u domain.TaskUnit
	var sector, region, camp, tent, recipient *uuid.UUID
	var started, submitted, completed, returned *time.Time
	err := row.Scan(
		&u.ID, &u.TenantID, &u.TaskID, &u.Status, &u.BlockReason,
		&sector, &region, &camp, &tent, &recipient,
		&started, &submitted, &completed, &u.CreatedAt, &u.UpdatedAt, &u.ReturnNote, &returned,
	)
	if err != nil {
		return nil, err
	}
	u.Path = scope.Path{
		SectorID: derefID(sector), RegionID: derefID(region),
		CampID: derefID(camp), TentID: derefID(tent),
	}
	u.RecipientID = derefID(recipient)
	u.StartedAt, u.SubmittedAt, u.CompletedAt = derefTime(started), derefTime(submitted), derefTime(completed)
	u.ReturnedAt = derefTime(returned)
	u.CreatedAt, u.UpdatedAt = u.CreatedAt.UTC(), u.UpdatedAt.UTC()
	return &u, nil
}
