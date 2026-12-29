// Package postgres implements M9 Contractor Profiles storage and analytics.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

// Repository implements every M9 port on PostgreSQL with tenant RLS.
type Repository struct{ db *pg.DB }

func NewRepository(db *pg.DB) *Repository { return &Repository{db: db} }

// --- ContractorReader ---

func (r *Repository) FindContractor(ctx context.Context, id uuid.UUID) (*app.ContractorInfo, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var c app.ContractorInfo
	err = q.QueryRow(ctx, `SELECT id, name, status FROM contractors WHERE id=$1`, id).
		Scan(&c.ID, &c.Name, &c.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrContractorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find contractor: %w", err)
	}
	return &c, nil
}

// --- ProfileStore ---

func (r *Repository) Load(ctx context.Context, contractorID uuid.UUID) (domain.Profile, bool, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return domain.Profile{}, false, err
	}
	var p domain.Profile
	err = q.QueryRow(ctx, `SELECT tenant_id, contractor_id, legal_name, registration_no, tax_id,
		contact_name, contact_email, contact_phone, address, notes, trade_group, work, licence_no, updated_at
		FROM contractor_profiles WHERE contractor_id=$1`, contractorID).
		Scan(&p.TenantID, &p.ContractorID, &p.LegalName, &p.RegistrationNo, &p.TaxID,
			&p.ContactName, &p.ContactEmail, &p.ContactPhone, &p.Address, &p.Notes,
			&p.TradeGroup, &p.Work, &p.LicenceNo, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Profile{}, false, nil
	}
	if err != nil {
		return domain.Profile{}, false, fmt.Errorf("load contractor profile: %w", err)
	}
	p.UpdatedAt = p.UpdatedAt.UTC()
	return p, true, nil
}

func (r *Repository) Save(ctx context.Context, p domain.Profile) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO contractor_profiles
		(tenant_id, contractor_id, legal_name, registration_no, tax_id,
		 contact_name, contact_email, contact_phone, address, notes, trade_group, work, licence_no, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (tenant_id, contractor_id) DO UPDATE SET
			legal_name=EXCLUDED.legal_name,
			registration_no=EXCLUDED.registration_no,
			tax_id=EXCLUDED.tax_id,
			contact_name=EXCLUDED.contact_name,
			contact_email=EXCLUDED.contact_email,
			contact_phone=EXCLUDED.contact_phone,
			address=EXCLUDED.address,
			notes=EXCLUDED.notes,
			trade_group=EXCLUDED.trade_group,
			work=EXCLUDED.work,
			licence_no=EXCLUDED.licence_no,
			updated_at=EXCLUDED.updated_at`,
		p.TenantID, p.ContractorID, p.LegalName, p.RegistrationNo, p.TaxID,
		p.ContactName, p.ContactEmail, p.ContactPhone, p.Address, p.Notes,
		p.TradeGroup, p.Work, p.LicenceNo, p.UpdatedAt.UTC())
	if err != nil {
		return fmt.Errorf("save contractor profile: %w", err)
	}
	return nil
}

// --- ContractStore ---

func (r *Repository) Insert(ctx context.Context, c *domain.Contract) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO contractor_contracts
		(id, tenant_id, contractor_id, season_id, contract_no, title, status,
		 starts_on, ends_on, value_amount, currency, scope_summary, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		c.ID, c.TenantID, c.ContractorID, nullUUID(c.SeasonID), c.ContractNo, c.Title, c.Status,
		c.StartsOn, c.EndsOn, c.ValueAmount, c.Currency, c.ScopeSummary, c.CreatedAt.UTC(), c.UpdatedAt.UTC())
	if isUniqueViolation(err) {
		return domain.ErrContractDuplicate
	}
	if err != nil {
		return fmt.Errorf("insert contract: %w", err)
	}
	return nil
}

func (r *Repository) Update(ctx context.Context, c *domain.Contract) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `UPDATE contractor_contracts SET
		contract_no=$3, title=$4, status=$5, starts_on=$6, ends_on=$7,
		value_amount=$8, currency=$9, scope_summary=$10, updated_at=$11
		WHERE contractor_id=$1 AND id=$2`,
		c.ContractorID, c.ID, c.ContractNo, c.Title, c.Status, c.StartsOn, c.EndsOn,
		c.ValueAmount, c.Currency, c.ScopeSummary, c.UpdatedAt.UTC())
	if isUniqueViolation(err) {
		return domain.ErrContractDuplicate
	}
	if err != nil {
		return fmt.Errorf("update contract: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrContractNotFound
	}
	return nil
}

func (r *Repository) FindByID(ctx context.Context, contractorID, id uuid.UUID) (*domain.Contract, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var (
		c        domain.Contract
		seasonID *uuid.UUID
	)
	err = q.QueryRow(ctx, `SELECT id, tenant_id, contractor_id, season_id, contract_no, title, status,
		starts_on, ends_on, value_amount, currency, scope_summary, created_at, updated_at
		FROM contractor_contracts WHERE contractor_id=$1 AND id=$2`, contractorID, id).
		Scan(&c.ID, &c.TenantID, &c.ContractorID, &seasonID, &c.ContractNo, &c.Title, &c.Status,
			&c.StartsOn, &c.EndsOn, &c.ValueAmount, &c.Currency, &c.ScopeSummary, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrContractNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find contract: %w", err)
	}
	if seasonID != nil {
		c.SeasonID = *seasonID
	}
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return &c, nil
}

func (r *Repository) List(ctx context.Context, contractorID uuid.UUID) ([]*domain.Contract, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT id, tenant_id, contractor_id, season_id, contract_no, title, status,
		starts_on, ends_on, value_amount, currency, scope_summary, created_at, updated_at
		FROM contractor_contracts WHERE contractor_id=$1 ORDER BY starts_on DESC, id DESC`, contractorID)
	if err != nil {
		return nil, fmt.Errorf("list contracts: %w", err)
	}
	defer rows.Close()
	var out []*domain.Contract
	for rows.Next() {
		var (
			c        domain.Contract
			seasonID *uuid.UUID
		)
		if err := rows.Scan(&c.ID, &c.TenantID, &c.ContractorID, &seasonID, &c.ContractNo, &c.Title, &c.Status,
			&c.StartsOn, &c.EndsOn, &c.ValueAmount, &c.Currency, &c.ScopeSummary, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		if seasonID != nil {
			c.SeasonID = *seasonID
		}
		c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
		out = append(out, &c)
	}
	return out, rows.Err()
}

func (r *Repository) Delete(ctx context.Context, contractorID, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM contractor_contracts WHERE contractor_id=$1 AND id=$2`, contractorID, id)
	if err != nil {
		return fmt.Errorf("delete contract: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrContractNotFound
	}
	return nil
}

// --- DocumentStore (separate wrapper so method names don't collide) ---

type DocumentRepository struct{ db *pg.DB }

func NewDocumentRepository(db *pg.DB) *DocumentRepository { return &DocumentRepository{db: db} }

func (r *DocumentRepository) Insert(ctx context.Context, d *domain.Document) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO contractor_documents
		(id, tenant_id, contractor_id, kind, title, object_key, content_type, expires_on, uploaded_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		d.ID, d.TenantID, d.ContractorID, d.Kind, d.Title, d.ObjectKey, d.ContentType, d.ExpiresOn, d.UploadedBy, d.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("insert contractor document: %w", err)
	}
	return nil
}

func (r *DocumentRepository) List(ctx context.Context, contractorID uuid.UUID) ([]*domain.Document, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT id, tenant_id, contractor_id, kind, title, object_key, content_type, expires_on, uploaded_by, created_at
		FROM contractor_documents WHERE contractor_id=$1 ORDER BY created_at DESC, id DESC`, contractorID)
	if err != nil {
		return nil, fmt.Errorf("list contractor documents: %w", err)
	}
	defer rows.Close()
	var out []*domain.Document
	for rows.Next() {
		var d domain.Document
		if err := rows.Scan(&d.ID, &d.TenantID, &d.ContractorID, &d.Kind, &d.Title,
			&d.ObjectKey, &d.ContentType, &d.ExpiresOn, &d.UploadedBy, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.CreatedAt = d.CreatedAt.UTC()
		out = append(out, &d)
	}
	return out, rows.Err()
}

func (r *DocumentRepository) Delete(ctx context.Context, contractorID, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM contractor_documents WHERE contractor_id=$1 AND id=$2`, contractorID, id)
	if err != nil {
		return fmt.Errorf("delete contractor document: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrDocumentNotFound
	}
	return nil
}

// --- MemberStore ---

func (r *Repository) Add(ctx context.Context, tenantID, contractorID, userID uuid.UUID, at time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO contractor_members (tenant_id, contractor_id, user_id, created_at)
		VALUES ($1,$2,$3,$4) ON CONFLICT (tenant_id, contractor_id, user_id) DO NOTHING`,
		tenantID, contractorID, userID, at.UTC())
	if err != nil {
		return fmt.Errorf("add contractor member: %w", err)
	}
	return nil
}

func (r *Repository) Remove(ctx context.Context, contractorID, userID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM contractor_members WHERE contractor_id=$1 AND user_id=$2`, contractorID, userID)
	if err != nil {
		return fmt.Errorf("remove contractor member: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrMemberNotFound
	}
	return nil
}

func (r *Repository) ListByContractor(ctx context.Context, contractorID uuid.UUID) ([]domain.Member, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT m.tenant_id, m.contractor_id, m.user_id, u.full_name, COALESCE(u.email, ''), m.created_at
		FROM contractor_members m
		JOIN users u ON u.tenant_id = m.tenant_id AND u.id = m.user_id
		WHERE m.contractor_id=$1 ORDER BY m.created_at, m.user_id`, contractorID)
	if err != nil {
		return nil, fmt.Errorf("list contractor members: %w", err)
	}
	defer rows.Close()
	var out []domain.Member
	for rows.Next() {
		var m domain.Member
		if err := rows.Scan(&m.TenantID, &m.ContractorID, &m.UserID, &m.FullName, &m.Email, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.CreatedAt = m.CreatedAt.UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repository) ListContractorsForUser(ctx context.Context, userID uuid.UUID) ([]app.ContractorInfo, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT c.id, c.name, c.status
		FROM contractor_members m
		JOIN contractors c ON c.tenant_id = m.tenant_id AND c.id = m.contractor_id
		WHERE m.user_id=$1 ORDER BY lower(c.name)`, userID)
	if err != nil {
		return nil, fmt.Errorf("list user contractors: %w", err)
	}
	defer rows.Close()
	var out []app.ContractorInfo
	for rows.Next() {
		var c app.ContractorInfo
		if err := rows.Scan(&c.ID, &c.Name, &c.Status); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repository) IsMember(ctx context.Context, contractorID, userID uuid.UUID) (bool, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return false, err
	}
	var ok bool
	err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM contractor_members WHERE contractor_id=$1 AND user_id=$2)`,
		contractorID, userID).Scan(&ok)
	return ok, err
}

// --- AnalyticsReader (Portfolio, KPI, PortalIssues) ---

func (r *Repository) Portfolio(ctx context.Context, contractorID uuid.UUID) ([]domain.PortfolioItem, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT tc.tent_id, t.camp_id, t.code, tc.component, tc.handover_status
		FROM tent_components tc
		JOIN tents t ON t.tenant_id = tc.tenant_id AND t.id = tc.tent_id
		WHERE tc.contractor_id=$1
		ORDER BY t.code, tc.component`, contractorID)
	if err != nil {
		return nil, fmt.Errorf("contractor portfolio: %w", err)
	}
	defer rows.Close()
	var out []domain.PortfolioItem
	for rows.Next() {
		var it domain.PortfolioItem
		if err := rows.Scan(&it.TentID, &it.CampID, &it.PlaceCode, &it.Component, &it.HandoverStatus); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r *Repository) KPI(ctx context.Context, contractorID uuid.UUID, now time.Time) (domain.KPI, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return domain.KPI{}, err
	}
	kpi := domain.KPI{ContractorID: contractorID}
	if err := q.QueryRow(ctx, `SELECT COUNT(DISTINCT tent_id), COUNT(*) FROM tent_components WHERE contractor_id=$1`,
		contractorID).Scan(&kpi.AssignedTents, &kpi.AssignedComponents); err != nil {
		return domain.KPI{}, fmt.Errorf("kpi components: %w", err)
	}
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM contractor_contracts WHERE contractor_id=$1 AND status='active'`,
		contractorID).Scan(&kpi.ActiveContracts); err != nil {
		return domain.KPI{}, fmt.Errorf("kpi contracts: %w", err)
	}
	cutoff := now.UTC().AddDate(0, 0, 30)
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM contractor_documents
		WHERE contractor_id=$1 AND expires_on IS NOT NULL AND expires_on <= $2`,
		contractorID, cutoff).Scan(&kpi.ExpiringDocuments30d); err != nil {
		return domain.KPI{}, fmt.Errorf("kpi documents: %w", err)
	}
	if err := q.QueryRow(ctx, `SELECT
		COUNT(*),
		COUNT(*) FILTER (WHERE i.status IN ('open', 'acknowledged', 'in_progress', 'blocked')),
		COUNT(*) FILTER (WHERE i.status IN ('resolved', 'closed')),
		COUNT(*) FILTER (WHERE i.status IN ('open', 'acknowledged', 'in_progress', 'blocked') AND COALESCE(NULLIF(i.triage_severity,''), i.severity) = 'critical'),
		AVG(EXTRACT(EPOCH FROM (i.resolved_at - i.created_at)) / 3600.0) FILTER (WHERE i.resolved_at IS NOT NULL)
		FROM qms_issues i
		WHERE i.status <> 'pending_verification'
		  AND EXISTS (SELECT 1 FROM tent_components tc WHERE tc.tenant_id = i.tenant_id AND tc.tent_id = i.tent_id AND tc.contractor_id = $1)`,
		contractorID).Scan(&kpi.TotalIssues, &kpi.OpenIssues, &kpi.ResolvedIssues, &kpi.CriticalOpenIssues, &kpi.AvgResolutionHours); err != nil {
		return domain.KPI{}, fmt.Errorf("kpi issues: %w", err)
	}
	return kpi, nil
}

func (r *Repository) PortalIssues(ctx context.Context, contractorID uuid.UUID, status string, limit int) ([]domain.PortalIssue, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	args := []any{contractorID}
	where := `WHERE i.status <> 'pending_verification'
		AND EXISTS (SELECT 1 FROM tent_components tc WHERE tc.tenant_id = i.tenant_id AND tc.tent_id = i.tent_id AND tc.contractor_id = $1)`
	if status != "" {
		args = append(args, status)
		where += fmt.Sprintf(" AND i.status = $%d", len(args))
	}
	args = append(args, limit)
	rows, err := q.Query(ctx, `SELECT i.id, i.title, i.status, i.severity,
		COALESCE(NULLIF(i.triage_severity,''), i.severity), i.category, i.place_code, i.created_at, i.resolved_at
		FROM qms_issues i `+where+fmt.Sprintf(" ORDER BY i.created_at DESC, i.id DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("portal issues: %w", err)
	}
	defer rows.Close()
	var out []domain.PortalIssue
	for rows.Next() {
		var it domain.PortalIssue
		if err := rows.Scan(&it.ID, &it.Title, &it.Status, &it.Severity, &it.EffectiveSeverity,
			&it.Category, &it.PlaceCode, &it.CreatedAt, &it.ResolvedAt); err != nil {
			return nil, err
		}
		it.CreatedAt = it.CreatedAt.UTC()
		out = append(out, it)
	}
	return out, rows.Err()
}

func nullUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
