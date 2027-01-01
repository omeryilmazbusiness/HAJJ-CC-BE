package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

const evidenceColumns = `id, tenant_id, task_id, unit_id, kind, object_key, content_type, uploaded_by, created_at`

// EvidenceRepository stores task evidence attachments.
type EvidenceRepository struct {
	db *pg.DB
}

func NewEvidenceRepository(db *pg.DB) *EvidenceRepository { return &EvidenceRepository{db: db} }

func (r *EvidenceRepository) Insert(ctx context.Context, e *domain.TaskEvidence) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO task_evidence ("+evidenceColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)",
		e.ID, e.TenantID, e.TaskID, e.UnitID, e.Kind, e.ObjectKey, e.ContentType, e.UploadedBy, e.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert task evidence: %w", err)
	}
	return nil
}

// CountByUnit counts what was added after since; the zero time counts all.
func (r *EvidenceRepository) CountByUnit(ctx context.Context, unitID uuid.UUID, since time.Time) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM task_evidence WHERE unit_id = $1 AND created_at > $2`, unitID, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("count unit evidence: %w", err)
	}
	return n, nil
}

func (r *EvidenceRepository) CountByTask(ctx context.Context, taskID uuid.UUID) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM task_evidence WHERE task_id = $1`, taskID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count task evidence: %w", err)
	}
	return n, nil
}

func (r *EvidenceRepository) ListByTask(ctx context.Context, taskID uuid.UUID) ([]*domain.TaskEvidence, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT "+evidenceColumns+" FROM task_evidence WHERE task_id = $1 ORDER BY created_at, id", taskID)
	if err != nil {
		return nil, fmt.Errorf("list task evidence: %w", err)
	}
	return collectEvidence(rows)
}

func (r *EvidenceRepository) ListByUnit(ctx context.Context, unitID uuid.UUID) ([]*domain.TaskEvidence, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT "+evidenceColumns+" FROM task_evidence WHERE unit_id = $1 ORDER BY created_at, id", unitID)
	if err != nil {
		return nil, fmt.Errorf("list unit evidence: %w", err)
	}
	return collectEvidence(rows)
}

func (r *EvidenceRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.TaskEvidence, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	e, err := scanEvidence(q.QueryRow(ctx, "SELECT "+evidenceColumns+" FROM task_evidence WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrEvidenceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find task evidence: %w", err)
	}
	return e, nil
}

func collectEvidence(rows pgx.Rows) ([]*domain.TaskEvidence, error) {
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.TaskEvidence, error) {
		return scanEvidence(row)
	})
	if err != nil {
		return nil, fmt.Errorf("collect evidence: %w", err)
	}
	return out, nil
}

func scanEvidence(row pgx.Row) (*domain.TaskEvidence, error) {
	var e domain.TaskEvidence
	err := row.Scan(&e.ID, &e.TenantID, &e.TaskID, &e.UnitID, &e.Kind, &e.ObjectKey, &e.ContentType, &e.UploadedBy, &e.CreatedAt)
	if err != nil {
		return nil, err
	}
	e.CreatedAt = e.CreatedAt.UTC()
	return &e, nil
}
