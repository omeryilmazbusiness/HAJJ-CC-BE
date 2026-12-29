package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

const readyColumns = "id, tenant_id, item, name, name_ar, icon, severity, created_by, created_at, updated_at"

// ReadyIssueRepository is the qms_ready_issues table.
type ReadyIssueRepository struct{ db *pg.DB }

func NewReadyIssueRepository(db *pg.DB) *ReadyIssueRepository { return &ReadyIssueRepository{db: db} }

func (r *ReadyIssueRepository) Insert(ctx context.Context, x *domain.ReadyIssue) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO qms_ready_issues ("+readyColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)",
		x.ID, x.TenantID, x.Item, x.Name, x.NameAR, x.Icon, x.Severity, x.CreatedBy, x.CreatedAt, x.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, "qms_ready_issues_pkey"):
		return domain.ErrReadyIssueExists
	case pg.IsUniqueViolation(err, "qms_ready_issues_name_key"):
		return domain.ErrReadyIssueNameTaken
	case err != nil:
		return fmt.Errorf("insert ready issue: %w", err)
	}
	return nil
}

func (r *ReadyIssueRepository) List(ctx context.Context, item string, after uuid.UUID, limit int) ([]*domain.ReadyIssue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	// The cursor is the last row seen; client-made ids need not follow the clock.
	rows, err := q.Query(ctx, "SELECT "+readyColumns+` FROM qms_ready_issues
		WHERE ($1 = '' OR item = $1)
		  AND ($2 = '00000000-0000-0000-0000-000000000000'::uuid
		       OR (created_at, id) > (SELECT c.created_at, c.id FROM qms_ready_issues c WHERE c.id = $2))
		ORDER BY created_at, id LIMIT $3`, item, after, limit)
	if err != nil {
		return nil, fmt.Errorf("list ready issues: %w", err)
	}
	return pgx.CollectRows(rows, scanReady)
}

func scanReady(row pgx.CollectableRow) (*domain.ReadyIssue, error) {
	x := &domain.ReadyIssue{}
	err := row.Scan(&x.ID, &x.TenantID, &x.Item, &x.Name, &x.NameAR, &x.Icon, &x.Severity, &x.CreatedBy, &x.CreatedAt, &x.UpdatedAt)
	return x, err
}

func (r *ReadyIssueRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.ReadyIssue, error) {
	return r.find(ctx, id, "")
}

func (r *ReadyIssueRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.ReadyIssue, error) {
	return r.find(ctx, id, " FOR UPDATE")
}

func (r *ReadyIssueRepository) find(ctx context.Context, id uuid.UUID, lock string) (*domain.ReadyIssue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT "+readyColumns+" FROM qms_ready_issues WHERE id = $1"+lock, id)
	if err != nil {
		return nil, fmt.Errorf("find ready issue: %w", err)
	}
	x, err := pgx.CollectExactlyOneRow(rows, scanReady)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, domain.ErrReadyIssueNotFound
	case err != nil:
		return nil, fmt.Errorf("find ready issue: %w", err)
	}
	return x, nil
}

func (r *ReadyIssueRepository) Update(ctx context.Context, x *domain.ReadyIssue) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "UPDATE qms_ready_issues SET name = $2, name_ar = $3, icon = $4, severity = $5, updated_at = $6 WHERE id = $1",
		x.ID, x.Name, x.NameAR, x.Icon, x.Severity, x.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, "qms_ready_issues_name_key"):
		return domain.ErrReadyIssueNameTaken
	case err != nil:
		return fmt.Errorf("update ready issue: %w", err)
	}
	return nil
}

func (r *ReadyIssueRepository) Delete(ctx context.Context, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err = q.Exec(ctx, "DELETE FROM qms_ready_issues WHERE id = $1", id); err != nil {
		return fmt.Errorf("delete ready issue: %w", err)
	}
	return nil
}
