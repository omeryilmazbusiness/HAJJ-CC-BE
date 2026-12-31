package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
)

// issueOfContractor joins an issue to whoever holds the part of the tent it is about.
const issueOfContractor = `EXISTS (SELECT 1 FROM tent_components tc WHERE tc.tenant_id = i.tenant_id AND tc.tent_id = i.tent_id
	AND tc.component = tent_component_of(i.item) AND tc.contractor_id = $1)`

// Overview lists every contractor of the company with its numbers.
func (r *Repository) Overview(ctx context.Context, now time.Time) ([]domain.Overview, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `WITH work AS (
			SELECT tc.contractor_id, array_agg(DISTINCT t.sector_id) AS sectors, count(DISTINCT t.camp_id) AS camps,
				count(DISTINCT t.id) AS tents, count(*) AS parts, count(*) FILTER (WHERE tc.handover_status = 'approved') AS approved
			FROM tent_components tc JOIN tents t ON t.tenant_id = tc.tenant_id AND t.id = tc.tent_id
			GROUP BY tc.contractor_id
		), contracts AS (
			SELECT contractor_id, count(*) AS n FROM contractor_contracts WHERE status = 'active' GROUP BY contractor_id
		), papers AS (
			SELECT contractor_id, count(*) AS n FROM contractor_documents WHERE expires_on <= $1 GROUP BY contractor_id
		), issues AS (
			SELECT tc.contractor_id,
				count(*) FILTER (WHERE i.status IN ('open', 'acknowledged', 'in_progress', 'blocked')) AS open,
				count(*) FILTER (WHERE i.status IN ('open', 'acknowledged', 'in_progress', 'blocked')
					AND coalesce(nullif(i.triage_severity, ''), i.severity) = 'critical') AS critical,
				count(*) FILTER (WHERE i.status IN ('resolved', 'closed')) AS resolved,
				(avg(extract(epoch FROM i.resolved_at - i.created_at)) FILTER (WHERE i.resolved_at IS NOT NULL) / 3600)::float8 AS hours
			FROM qms_issues i JOIN tent_components tc ON tc.tenant_id = i.tenant_id AND tc.tent_id = i.tent_id AND tc.component = tent_component_of(i.item)
			WHERE i.status NOT IN ('pending_verification', 'suspicious') GROUP BY tc.contractor_id
		)
		SELECT c.id, c.name, c.status, c.tenant_id,
			coalesce(p.legal_name, ''), coalesce(p.registration_no, ''), coalesce(p.tax_id, ''), coalesce(p.contact_name, ''),
			coalesce(p.contact_email, ''), coalesce(p.contact_phone, ''), coalesce(p.address, ''), coalesce(p.notes, ''),
			coalesce(p.trade_group, ''), coalesce(p.work, ''), coalesce(p.licence_no, ''), coalesce(p.updated_at, c.updated_at),
			coalesce(w.sectors, '{}'), coalesce(w.camps, 0), coalesce(w.tents, 0), coalesce(w.parts, 0), coalesce(w.approved, 0),
			coalesce(k.n, 0), coalesce(d.n, 0), coalesce(s.open, 0), coalesce(s.critical, 0), coalesce(s.resolved, 0), s.hours
		FROM contractors c
			LEFT JOIN contractor_profiles p ON p.tenant_id = c.tenant_id AND p.contractor_id = c.id
			LEFT JOIN work w ON w.contractor_id = c.id LEFT JOIN contracts k ON k.contractor_id = c.id
			LEFT JOIN papers d ON d.contractor_id = c.id LEFT JOIN issues s ON s.contractor_id = c.id
		ORDER BY lower(c.name), c.id`, now.UTC().AddDate(0, 0, 30))
	if err != nil {
		return nil, fmt.Errorf("contractor overview: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Overview, error) {
		var o domain.Overview
		p := &o.Profile
		err := row.Scan(&o.ID, &o.Name, &o.Status, &p.TenantID,
			&p.LegalName, &p.RegistrationNo, &p.TaxID, &p.ContactName, &p.ContactEmail, &p.ContactPhone, &p.Address, &p.Notes,
			&p.TradeGroup, &p.Work, &p.LicenceNo, &p.UpdatedAt,
			&o.SectorIDs, &o.Camps, &o.Tents, &o.Parts, &o.PartsApproved,
			&o.ActiveContracts, &o.PapersDue, &o.OpenIssues, &o.CriticalIssues, &o.ResolvedIssues, &o.AvgResolutionHours)
		p.ContractorID, p.UpdatedAt = o.ID, p.UpdatedAt.UTC()
		return o, err
	})
}

// Scope adds up the tents of one contractor by camp and by part.
func (r *Repository) Scope(ctx context.Context, contractorID uuid.UUID) (domain.Scope, error) {
	var out domain.Scope
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return out, err
	}
	rows, err := q.Query(ctx, `SELECT t.camp_id, count(DISTINCT t.id), count(*), count(*) FILTER (WHERE tc.handover_status = 'approved')
		FROM tent_components tc JOIN tents t ON t.tenant_id = tc.tenant_id AND t.id = tc.tent_id
		WHERE tc.contractor_id = $1 GROUP BY t.camp_id ORDER BY 2 DESC, 1`, contractorID)
	if err != nil {
		return out, fmt.Errorf("contractor camps: %w", err)
	}
	if out.Camps, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c domain.ScopeCamp, err error) {
		err = row.Scan(&c.CampID, &c.Tents, &c.Parts, &c.Approved)
		return c, err
	}); err != nil {
		return out, fmt.Errorf("contractor camps: %w", err)
	}
	rows, err = q.Query(ctx, `SELECT component, count(*) FILTER (WHERE handover_status = 'pending'), count(*) FILTER (WHERE handover_status = 'in_progress'),
			count(*) FILTER (WHERE handover_status = 'approved'), count(*) FILTER (WHERE handover_status = 'rejected')
		FROM tent_components WHERE contractor_id = $1 GROUP BY component ORDER BY count(*) DESC, component`, contractorID)
	if err != nil {
		return out, fmt.Errorf("contractor parts: %w", err)
	}
	if out.Parts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p domain.ScopePart, err error) {
		err = row.Scan(&p.Component, &p.Pending, &p.InProgress, &p.Approved, &p.Rejected)
		return p, err
	}); err != nil {
		return out, fmt.Errorf("contractor parts: %w", err)
	}
	return out, nil
}

// CampParts lists the parts of the tents of one camp, tent by tent.
func (r *Repository) CampParts(ctx context.Context, campID uuid.UUID) ([]domain.CampPart, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT t.id, t.number, tc.component, c.id, c.name, coalesce(p.work, ''), coalesce(p.contact_phone, ''), tc.handover_status
		FROM tents t JOIN tent_components tc ON tc.tenant_id = t.tenant_id AND tc.tent_id = t.id
			JOIN contractors c ON c.tenant_id = tc.tenant_id AND c.id = tc.contractor_id
			LEFT JOIN contractor_profiles p ON p.tenant_id = c.tenant_id AND p.contractor_id = c.id
		WHERE t.camp_id = $1 ORDER BY t.number, tc.component`, campID)
	if err != nil {
		return nil, fmt.Errorf("camp parts: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p domain.CampPart, err error) {
		err = row.Scan(&p.TentID, &p.TentNumber, &p.Component, &p.ContractorID, &p.Name, &p.Work, &p.Call, &p.HandoverStatus)
		return p, err
	})
}
