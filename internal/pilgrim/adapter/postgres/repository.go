// Package postgres stores M11 pilgrim sessions, guides, and service requests under tenant RLS.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Repository struct {
	db *pg.DB
}

func NewRepository(db *pg.DB) *Repository {
	return &Repository{db: db}
}

// ResolveQR calls the SECURITY DEFINER resolve_qr_label function and enriches
// the tent's scope path so a pilgrim session knows its sector/region/camp/tent.
func (r *Repository) ResolveQR(ctx context.Context, token string) (*app.QRInfo, error) {
	var info app.QRInfo
	var subjectKind string
	var subjectID uuid.UUID
	var labelText string
	var active bool

	err := r.db.Querier(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, purpose, subject_kind, subject_id, place_code, label_text, active
		  FROM resolve_qr_label($1)`, token,
	).Scan(&info.LabelID, &info.TenantID, &info.Purpose, &subjectKind, &subjectID, &info.PlaceCode, &labelText, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !active || subjectKind != "tent" {
		return nil, nil
	}
	info.TentID = subjectID

	// Look up the tent's full scope path within its tenant transaction.
	if err := r.db.WithinTenantTx(ctx, info.TenantID, func(ctx context.Context) error {
		q, err := r.db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		var sec, reg, camp uuid.UUID
		if err := q.QueryRow(ctx, `
			SELECT sector_id, region_id, camp_id FROM tents WHERE id = $1`, info.TentID,
		).Scan(&sec, &reg, &camp); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		info.Path = scope.Path{SectorID: sec, RegionID: reg, CampID: camp, TentID: info.TentID}
		return nil
	}); err != nil {
		return nil, err
	}
	return &info, nil
}

func (r *Repository) InsertSession(ctx context.Context, s *domain.Session, tokenHash string, now time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO pilgrim_sessions (
			id, tenant_id, qr_label_id, sector_id, region_id, camp_id, tent_id,
			place_code, token_hash, expires_at, created_at, last_seen_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)`,
		s.ID, s.TenantID, s.QRLabelID,
		nullUUID(s.Path.SectorID), nullUUID(s.Path.RegionID), nullUUID(s.Path.CampID), s.TentID,
		s.PlaceCode, tokenHash, s.ExpiresAt, now.UTC(),
	)
	return err
}

func (r *Repository) ResolveSession(ctx context.Context, tokenHash string) (*domain.Session, error) {
	var s domain.Session
	var sec, reg, camp *uuid.UUID
	err := r.db.Querier(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, qr_label_id, sector_id, region_id, camp_id, tent_id, place_code, expires_at
		  FROM resolve_pilgrim_session($1)`, tokenHash,
	).Scan(&s.ID, &s.TenantID, &s.QRLabelID, &sec, &reg, &camp, &s.TentID, &s.PlaceCode, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.Path = scope.Path{SectorID: valUUID(sec), RegionID: valUUID(reg), CampID: valUUID(camp), TentID: s.TentID}
	return &s, nil
}

func (r *Repository) TouchSession(ctx context.Context, sessionID uuid.UUID, now time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `UPDATE pilgrim_sessions SET last_seen_at = $2 WHERE id = $1`, sessionID, now.UTC())
	return err
}

func (r *Repository) InsertGuide(ctx context.Context, g *domain.Guide) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO pilgrim_guides (
			id, tenant_id, camp_id, category, locale, title, body, sort_order, active, created_by, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		g.ID, g.TenantID, g.CampID, g.Category, g.Locale, g.Title, g.Body, g.SortOrder, g.Active, g.CreatedBy, g.CreatedAt, g.UpdatedAt,
	)
	return err
}

func (r *Repository) UpdateGuide(ctx context.Context, g *domain.Guide) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE pilgrim_guides
		   SET category = $2, locale = $3, title = $4, body = $5, sort_order = $6, active = $7, updated_at = $8
		 WHERE id = $1`,
		g.ID, g.Category, g.Locale, g.Title, g.Body, g.SortOrder, g.Active, g.UpdatedAt,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrGuideNotFound
	}
	return nil
}

func (r *Repository) FindGuide(ctx context.Context, id uuid.UUID) (*domain.Guide, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var g domain.Guide
	err = q.QueryRow(ctx, `
		SELECT id, tenant_id, camp_id, category, locale, title, body, sort_order, active, created_by, created_at, updated_at
		  FROM pilgrim_guides
		 WHERE id = $1`, id,
	).Scan(&g.ID, &g.TenantID, &g.CampID, &g.Category, &g.Locale, &g.Title, &g.Body, &g.SortOrder, &g.Active, &g.CreatedBy, &g.CreatedAt, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrGuideNotFound
	}
	return &g, err
}

func (r *Repository) DeleteGuide(ctx context.Context, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `DELETE FROM pilgrim_guides WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrGuideNotFound
	}
	return nil
}

func (r *Repository) ListGuides(ctx context.Context, campID *uuid.UUID, locale string, activeOnly bool) ([]*domain.Guide, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	sql := `
		SELECT id, tenant_id, camp_id, category, locale, title, body, sort_order, active, created_by, created_at, updated_at
		  FROM pilgrim_guides
		 WHERE 1 = 1`
	var args []any
	if activeOnly {
		sql += " AND active = true"
	}
	if campID != nil {
		args = append(args, *campID)
		sql += fmt.Sprintf(" AND (camp_id IS NULL OR camp_id = $%d)", len(args))
	}
	if locale != "" {
		args = append(args, locale)
		sql += fmt.Sprintf(" AND locale = $%d", len(args))
	}
	sql += " ORDER BY sort_order ASC, created_at ASC"

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.Guide
	for rows.Next() {
		var g domain.Guide
		if err := rows.Scan(&g.ID, &g.TenantID, &g.CampID, &g.Category, &g.Locale, &g.Title, &g.Body, &g.SortOrder, &g.Active, &g.CreatedBy, &g.CreatedAt, &g.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &g)
	}
	return out, rows.Err()
}

func (r *Repository) InsertRequest(ctx context.Context, req *domain.Request) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO pilgrim_requests (
			id, tenant_id, session_id, sector_id, region_id, camp_id, tent_id,
			place_code, category, note, status, handled_by, resolution_note, created_at, updated_at, resolved_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		req.ID, req.TenantID, req.SessionID,
		nullUUID(req.Path.SectorID), nullUUID(req.Path.RegionID), nullUUID(req.Path.CampID), req.TentID,
		req.PlaceCode, req.Category, req.Note, req.Status, req.HandledBy, req.ResolutionNote,
		req.CreatedAt, req.UpdatedAt, req.ResolvedAt,
	)
	return err
}

func (r *Repository) UpdateRequest(ctx context.Context, req *domain.Request) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE pilgrim_requests
		   SET status = $2, handled_by = $3, resolution_note = $4, updated_at = $5, resolved_at = $6
		 WHERE id = $1`,
		req.ID, req.Status, req.HandledBy, req.ResolutionNote, req.UpdatedAt, req.ResolvedAt,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrRequestNotFound
	}
	return nil
}

func (r *Repository) FindRequest(ctx context.Context, id uuid.UUID) (*domain.Request, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	row := q.QueryRow(ctx, `
		SELECT id, tenant_id, session_id, sector_id, region_id, camp_id, tent_id,
		       place_code, category, note, status, handled_by, resolution_note, created_at, updated_at, resolved_at
		  FROM pilgrim_requests
		 WHERE id = $1`, id)
	req, err := scanRequest(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrRequestNotFound
	}
	return req, err
}

func (r *Repository) ListRequestsBySession(ctx context.Context, sessionID uuid.UUID) ([]*domain.Request, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT id, tenant_id, session_id, sector_id, region_id, camp_id, tent_id,
		       place_code, category, note, status, handled_by, resolution_note, created_at, updated_at, resolved_at
		  FROM pilgrim_requests
		 WHERE session_id = $1
		 ORDER BY created_at DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRequests(rows)
}

func (r *Repository) ListRequests(ctx context.Context, status string, limit int) ([]*domain.Request, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	sql := `
		SELECT id, tenant_id, session_id, sector_id, region_id, camp_id, tent_id,
		       place_code, category, note, status, handled_by, resolution_note, created_at, updated_at, resolved_at
		  FROM pilgrim_requests
		 WHERE 1 = 1`
	var args []any
	if status != "" {
		args = append(args, status)
		sql += fmt.Sprintf(" AND status = $%d", len(args))
	}
	args = append(args, limit)
	sql += fmt.Sprintf(" ORDER BY created_at DESC LIMIT $%d", len(args))

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRequests(rows)
}

func (r *Repository) Insert(ctx context.Context, tenantID uuid.UUID, topic string, payload map[string]any, at time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO outbox_events (id, tenant_id, event_type, payload, created_at)
		VALUES ($1, $2, $3, $4, $5)`,
		uuid.New(), tenantID, topic, raw, at.UTC(),
	)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRequest(row rowScanner) (*domain.Request, error) {
	var req domain.Request
	var sec, reg, camp *uuid.UUID
	if err := row.Scan(
		&req.ID, &req.TenantID, &req.SessionID, &sec, &reg, &camp, &req.TentID,
		&req.PlaceCode, &req.Category, &req.Note, &req.Status, &req.HandledBy, &req.ResolutionNote,
		&req.CreatedAt, &req.UpdatedAt, &req.ResolvedAt,
	); err != nil {
		return nil, err
	}
	req.Path = scope.Path{SectorID: valUUID(sec), RegionID: valUUID(reg), CampID: valUUID(camp), TentID: req.TentID}
	return &req, nil
}

func scanRequests(rows pgx.Rows) ([]*domain.Request, error) {
	var out []*domain.Request
	for rows.Next() {
		req, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

func nullUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func valUUID(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}
