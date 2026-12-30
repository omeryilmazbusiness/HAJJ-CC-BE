// Package postgres stores the company profile in PostgreSQL.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

type Repository struct {
	db *pg.DB
}

func NewRepository(db *pg.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Find(ctx context.Context, tenantID uuid.UUID) (*domain.Profile, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	p := domain.Unsaved("")
	var at *time.Time
	err = q.QueryRow(ctx, `
		SELECT t.name, coalesce(c.name_ar, ''), coalesce(c.registration_no, ''), coalesce(c.vat_no, ''), coalesce(c.city, ''),
		       coalesce(c.phone_country, $2), coalesce(c.phone, ''), coalesce(c.logo, ''),
		       coalesce(c.critical_hours, $3), coalesce(c.high_hours, $4), coalesce(c.medium_hours, $5), coalesce(c.low_hours, $6),
		       coalesce(c.warn_percent, $7), c.updated_at
		  FROM tenants t LEFT JOIN company_profiles c ON c.tenant_id = t.id
		 WHERE t.id = $1`,
		tenantID, p.PhoneCountry, p.Limits.Critical, p.Limits.High, p.Limits.Medium, p.Limits.Low, p.WarnPercent,
	).Scan(&p.Name, &p.NameAr, &p.RegistrationNo, &p.VATNo, &p.City, &p.PhoneCountry, &p.Phone, &p.Logo,
		&p.Limits.Critical, &p.Limits.High, &p.Limits.Medium, &p.Limits.Low, &p.WarnPercent, &at)
	if err != nil {
		return nil, fmt.Errorf("find company profile: %w", err)
	}
	if at != nil {
		p.UpdatedAt = at.UTC()
	}
	return p, nil
}

func (r *Repository) Save(ctx context.Context, tenantID uuid.UUID, p *domain.Profile) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `UPDATE tenants SET name = $2, updated_at = $3 WHERE id = $1 AND name <> $2`, tenantID, p.Name, p.UpdatedAt); err != nil {
		return fmt.Errorf("rename company: %w", err)
	}
	_, err = q.Exec(ctx, `
		INSERT INTO company_profiles (tenant_id, name_ar, registration_no, vat_no, city, phone_country, phone, logo,
			critical_hours, high_hours, medium_hours, low_hours, warn_percent, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (tenant_id) DO UPDATE SET name_ar = EXCLUDED.name_ar, registration_no = EXCLUDED.registration_no, vat_no = EXCLUDED.vat_no,
			city = EXCLUDED.city, phone_country = EXCLUDED.phone_country, phone = EXCLUDED.phone, logo = EXCLUDED.logo,
			critical_hours = EXCLUDED.critical_hours, high_hours = EXCLUDED.high_hours, medium_hours = EXCLUDED.medium_hours, low_hours = EXCLUDED.low_hours,
			warn_percent = EXCLUDED.warn_percent, updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		tenantID, p.NameAr, p.RegistrationNo, p.VATNo, p.City, p.PhoneCountry, p.Phone, p.Logo,
		p.Limits.Critical, p.Limits.High, p.Limits.Medium, p.Limits.Low, p.WarnPercent, p.UpdatedBy, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save company profile: %w", err)
	}
	return nil
}
