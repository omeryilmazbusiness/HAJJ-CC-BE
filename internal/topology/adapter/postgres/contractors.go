package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

const (
	contractorColumns        = "id, tenant_id, name, status, created_at, updated_at, logo_key"
	contractorNameConstraint = "contractors_name_key"
)

// ContractorRepository implements the contractor directory on PostgreSQL.
type ContractorRepository struct {
	db *pg.DB
}

func NewContractorRepository(db *pg.DB) *ContractorRepository {
	return &ContractorRepository{db: db}
}

func (r *ContractorRepository) Insert(ctx context.Context, c *domain.Contractor) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO contractors ("+contractorColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7)",
		c.ID, c.TenantID, c.Name, string(c.Status), c.CreatedAt, c.UpdatedAt, c.LogoKey)
	switch {
	case pg.IsUniqueViolation(err, contractorNameConstraint):
		return domain.ErrContractorNameTaken
	case err != nil:
		return fmt.Errorf("insert contractor: %w", err)
	}
	return nil
}

func (r *ContractorRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error) {
	return r.findOne(ctx, "SELECT "+contractorColumns+" FROM contractors WHERE id = $1", id)
}

func (r *ContractorRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error) {
	return r.findOne(ctx, "SELECT "+contractorColumns+" FROM contractors WHERE id = $1 FOR UPDATE", id)
}

func (r *ContractorRepository) Update(ctx context.Context, c *domain.Contractor) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "UPDATE contractors SET name = $2, status = $3, updated_at = $4 WHERE id = $1",
		c.ID, c.Name, string(c.Status), c.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, contractorNameConstraint):
		return domain.ErrContractorNameTaken
	case err != nil:
		return fmt.Errorf("update contractor: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrContractorNotFound
	}
	return nil
}

// UpdateLogo persists where the logo stands.
func (r *ContractorRepository) UpdateLogo(ctx context.Context, c *domain.Contractor) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "UPDATE contractors SET logo_key = $2, updated_at = $3 WHERE id = $1", c.ID, c.LogoKey, c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update contractor logo: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrContractorNotFound
	}
	return nil
}

func (r *ContractorRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "contractors", id, domain.ErrContractorNotFound, domain.ErrContractorInUse)
}

func (r *ContractorRepository) List(ctx context.Context, in app.ContractorFilter) ([]*domain.Contractor, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	query, args := f.query("SELECT "+contractorColumns+" FROM contractors", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list contractors: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Contractor, error) {
		return scanContractor(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list contractors: %w", err)
	}
	return out, nil
}

func (r *ContractorRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Contractor, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	c, err := scanContractor(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrContractorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find contractor: %w", err)
	}
	return c, nil
}

func scanContractor(row pgx.Row) (*domain.Contractor, error) {
	var c domain.Contractor
	var status string
	if err := row.Scan(&c.ID, &c.TenantID, &c.Name, &status, &c.CreatedAt, &c.UpdatedAt, &c.LogoKey); err != nil {
		return nil, err
	}
	c.Status = domain.ContractorStatus(status)
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return &c, nil
}
