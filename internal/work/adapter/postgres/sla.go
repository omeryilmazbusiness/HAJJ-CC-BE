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

const (
	slaColumns        = "id, tenant_id, name, warn_after_minutes, breach_after_minutes, escalation_ladder, created_at, updated_at"
	slaNameConstraint = "sla_profiles_name_key"
)

// SLARepository stores SLA profiles.
type SLARepository struct {
	db *pg.DB
}

func NewSLARepository(db *pg.DB) *SLARepository { return &SLARepository{db: db} }

func (r *SLARepository) Insert(ctx context.Context, p *domain.SLAProfile) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	ladder, err := p.LadderJSON()
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, "INSERT INTO sla_profiles ("+slaColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8)",
		p.ID, p.TenantID, p.Name, p.WarnAfterMinutes, p.BreachAfterMinutes, ladder, p.CreatedAt, p.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, slaNameConstraint):
		return domain.ErrSLAProfileNameTaken
	case err != nil:
		return fmt.Errorf("insert sla profile: %w", err)
	}
	return nil
}

func (r *SLARepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.SLAProfile, error) {
	return r.findOne(ctx, "SELECT "+slaColumns+" FROM sla_profiles WHERE id = $1", id)
}

func (r *SLARepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.SLAProfile, error) {
	return r.findOne(ctx, "SELECT "+slaColumns+" FROM sla_profiles WHERE id = $1 FOR UPDATE", id)
}

func (r *SLARepository) Update(ctx context.Context, p *domain.SLAProfile) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	ladder, err := p.LadderJSON()
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE sla_profiles
		SET name = $2, warn_after_minutes = $3, breach_after_minutes = $4,
		    escalation_ladder = $5, updated_at = $6
		WHERE id = $1`,
		p.ID, p.Name, p.WarnAfterMinutes, p.BreachAfterMinutes, ladder, p.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, slaNameConstraint):
		return domain.ErrSLAProfileNameTaken
	case err != nil:
		return fmt.Errorf("update sla profile: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrSLAProfileNotFound
	}
	return nil
}

func (r *SLARepository) Delete(ctx context.Context, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "DELETE FROM sla_profiles WHERE id = $1", id)
	switch {
	case pg.IsForeignKeyViolation(err):
		return domain.ErrSLAProfileInUse
	case err != nil:
		return fmt.Errorf("delete sla profile: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrSLAProfileNotFound
	}
	return nil
}

func (r *SLARepository) List(ctx context.Context, after uuid.UUID, limit int) ([]*domain.SLAProfile, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", after)
	query, args := f.query("SELECT "+slaColumns+" FROM sla_profiles", limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list sla profiles: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.SLAProfile, error) {
		return scanSLA(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list sla profiles: %w", err)
	}
	return out, nil
}

func (r *SLARepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.SLAProfile, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	p, err := scanSLA(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrSLAProfileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find sla profile: %w", err)
	}
	return p, nil
}

func scanSLA(row pgx.Row) (*domain.SLAProfile, error) {
	var p domain.SLAProfile
	var ladder []byte
	if err := row.Scan(&p.ID, &p.TenantID, &p.Name, &p.WarnAfterMinutes, &p.BreachAfterMinutes,
		&ladder, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	steps, err := domain.ParseLadderJSON(ladder)
	if err != nil {
		return nil, err
	}
	p.EscalationLadder = steps
	p.CreatedAt, p.UpdatedAt = p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	return &p, nil
}
