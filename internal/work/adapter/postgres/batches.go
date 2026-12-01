package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

const batchColumns = `id, tenant_id, program, name, season_id, source, item_count, created_by, created_at, updated_at`

// BatchRepository stores work batches.
type BatchRepository struct {
	db *pg.DB
}

func NewBatchRepository(db *pg.DB) *BatchRepository { return &BatchRepository{db: db} }

func (r *BatchRepository) Insert(ctx context.Context, b *domain.WorkBatch) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO work_batches ("+batchColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)",
		b.ID, b.TenantID, b.Program, b.Name, nullUUID(b.SeasonID), b.Source, b.ItemCount, b.CreatedBy, b.CreatedAt, b.UpdatedAt)
	if err != nil {
		return fmt.Errorf("insert work batch: %w", err)
	}
	return nil
}

func (r *BatchRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.WorkBatch, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	b, err := scanBatch(q.QueryRow(ctx, "SELECT "+batchColumns+" FROM work_batches WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrBatchNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find work batch: %w", err)
	}
	return b, nil
}

func (r *BatchRepository) List(ctx context.Context, program string, after uuid.UUID, limit int) ([]*domain.WorkBatch, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", after)
	f.text("program", program)
	query, args := f.query("SELECT "+batchColumns+" FROM work_batches", limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list work batches: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.WorkBatch, error) {
		return scanBatch(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list work batches: %w", err)
	}
	return out, nil
}

func scanBatch(row pgx.Row) (*domain.WorkBatch, error) {
	var b domain.WorkBatch
	var season *uuid.UUID
	err := row.Scan(
		&b.ID, &b.TenantID, &b.Program, &b.Name, &season, &b.Source, &b.ItemCount,
		&b.CreatedBy, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	b.SeasonID = derefID(season)
	b.CreatedAt, b.UpdatedAt = b.CreatedAt.UTC(), b.UpdatedAt.UTC()
	return &b, nil
}
