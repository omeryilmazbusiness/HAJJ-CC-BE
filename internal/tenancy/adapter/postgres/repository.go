// Package postgres stores tenants in PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

const (
	columns        = "id, slug, name, status, default_locale, timezone, created_at, updated_at"
	slugConstraint = "tenants_slug_key"
)

// Repository implements the tenancy ports on the control-plane tenants table.
type Repository struct {
	db *pg.DB
}

func NewRepository(db *pg.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Insert(ctx context.Context, t *domain.Tenant) error {
	s := t.Snapshot()
	_, err := r.db.Querier(ctx).Exec(ctx,
		"INSERT INTO tenants ("+columns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8)",
		s.ID, string(s.Slug), s.Name, string(s.Status), string(s.Locale), s.Timezone, s.CreatedAt, s.UpdatedAt)
	if pg.IsUniqueViolation(err, slugConstraint) {
		return domain.ErrSlugTaken
	}
	if err != nil {
		return fmt.Errorf("insert tenant: %w", err)
	}
	return nil
}

func (r *Repository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error) {
	return r.findOne(ctx, "SELECT "+columns+" FROM tenants WHERE id = $1", id)
}

func (r *Repository) FindBySlug(ctx context.Context, slug domain.Slug) (*domain.Tenant, error) {
	return r.findOne(ctx, "SELECT "+columns+" FROM tenants WHERE slug = $1", string(slug))
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *Repository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error) {
	return r.findOne(ctx, "SELECT "+columns+" FROM tenants WHERE id = $1 FOR UPDATE", id)
}

// Update persists the mutable attributes. id, slug and created_at never change.
func (r *Repository) Update(ctx context.Context, t *domain.Tenant) error {
	s := t.Snapshot()
	tag, err := r.db.Querier(ctx).Exec(ctx,
		"UPDATE tenants SET name = $2, status = $3, default_locale = $4, timezone = $5, updated_at = $6 WHERE id = $1",
		s.ID, s.Name, string(s.Status), string(s.Locale), s.Timezone, s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update tenant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) List(ctx context.Context, after uuid.UUID, limit int) ([]*domain.Tenant, error) {
	rows, err := r.db.Querier(ctx).Query(ctx,
		"SELECT "+columns+" FROM tenants WHERE id > $1 ORDER BY id LIMIT $2", after, limit)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	tenants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Tenant, error) {
		return scan(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	return tenants, nil
}

func (r *Repository) findOne(ctx context.Context, query string, arg any) (*domain.Tenant, error) {
	tenant, err := scan(r.db.Querier(ctx).QueryRow(ctx, query, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find tenant: %w", err)
	}
	return tenant, nil
}

func scan(row pgx.Row) (*domain.Tenant, error) {
	var (
		s                    domain.Snapshot
		slug, status, locale string
	)
	if err := row.Scan(&s.ID, &slug, &s.Name, &status, &locale, &s.Timezone, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.Slug, s.Status, s.Locale = domain.Slug(slug), domain.Status(status), domain.Locale(locale)
	return domain.Rehydrate(s), nil
}
