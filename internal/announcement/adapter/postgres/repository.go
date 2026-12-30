// Package postgres stores M10 announcements and recipient acknowledgements under tenant RLS.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Repository struct {
	db *pg.DB
}

func NewRepository(db *pg.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Insert(ctx context.Context, a *domain.Announcement) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO announcements (
			id, tenant_id, title, body, priority, status, scope_kind,
			sector_id, region_id, camp_id, created_by,
			published_at, archived_at, expires_at, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		a.ID, a.TenantID, a.Title, a.Body, a.Priority, a.Status, a.ScopeKind,
		nullUUID(a.Path.SectorID), nullUUID(a.Path.RegionID), nullUUID(a.Path.CampID), a.CreatedBy,
		a.PublishedAt, a.ArchivedAt, a.ExpiresAt, a.CreatedAt, a.UpdatedAt,
	)
	if pg.IsUniqueViolation(err, "announcements_pkey") {
		return domain.ErrAnnouncementExists
	}
	return err
}

func (r *Repository) Update(ctx context.Context, a *domain.Announcement) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, `
		UPDATE announcements
		   SET title = $2,
		       body = $3,
		       priority = $4,
		       status = $5,
		       published_at = $6,
		       archived_at = $7,
		       expires_at = $8,
		       updated_at = $9
		 WHERE id = $1`,
		a.ID, a.Title, a.Body, a.Priority, a.Status,
		a.PublishedAt, a.ArchivedAt, a.ExpiresAt, a.UpdatedAt,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrAnnouncementNotFound
	}
	return nil
}

func (r *Repository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Announcement, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	row := q.QueryRow(ctx, `
		SELECT id, tenant_id, title, body, priority, status, scope_kind,
		       sector_id, region_id, camp_id, created_by,
		       published_at, archived_at, expires_at, created_at, updated_at
		  FROM announcements
		 WHERE id = $1`, id)
	a, err := scanAnnouncement(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrAnnouncementNotFound
	}
	return a, err
}

func (r *Repository) List(ctx context.Context, f app.ListFilter) ([]*domain.Announcement, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	sql := `
		SELECT id, tenant_id, title, body, priority, status, scope_kind,
		       sector_id, region_id, camp_id, created_by,
		       published_at, archived_at, expires_at, created_at, updated_at
		  FROM announcements
		 WHERE 1 = 1`
	var args []any
	if f.Status != "" {
		args = append(args, f.Status)
		sql += fmt.Sprintf(" AND status = $%d", len(args))
	}
	if f.Priority != "" {
		args = append(args, f.Priority)
		sql += fmt.Sprintf(" AND priority = $%d", len(args))
	}
	args = append(args, f.Limit)
	sql += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*domain.Announcement
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *Repository) AddRecipients(ctx context.Context, tenantID, announcementID uuid.UUID, userIDs []uuid.UUID) error {
	if len(userIDs) == 0 {
		return nil
	}
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	for _, uid := range userIDs {
		if _, err := q.Exec(ctx, `
			INSERT INTO announcement_recipients (tenant_id, announcement_id, user_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (announcement_id, user_id) DO NOTHING`,
			tenantID, announcementID, uid,
		); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) ListRecipients(ctx context.Context, announcementID uuid.UUID) ([]domain.Recipient, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT r.user_id, u.full_name, u.email, r.acknowledged_at
		  FROM announcement_recipients r
		  JOIN users u ON u.id = r.user_id
		 WHERE r.announcement_id = $1
		 ORDER BY (r.acknowledged_at IS NULL) DESC, u.full_name ASC`, announcementID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Recipient
	for rows.Next() {
		var rec domain.Recipient
		if err := rows.Scan(&rec.UserID, &rec.FullName, &rec.Email, &rec.AcknowledgedAt); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *Repository) Summary(ctx context.Context, announcementID uuid.UUID) (domain.ReceiptSummary, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return domain.ReceiptSummary{}, err
	}
	var s domain.ReceiptSummary
	err = q.QueryRow(ctx, `
		SELECT COUNT(*)::int,
		       COUNT(*) FILTER (WHERE acknowledged_at IS NOT NULL)::int
		  FROM announcement_recipients
		 WHERE announcement_id = $1`, announcementID,
	).Scan(&s.Total, &s.Acknowledged)
	s.Pending = s.Total - s.Acknowledged
	return s, err
}

func (r *Repository) IsRecipient(ctx context.Context, announcementID, userID uuid.UUID) (bool, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return false, err
	}
	var ok bool
	err = q.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM announcement_recipients
			 WHERE announcement_id = $1 AND user_id = $2
		)`, announcementID, userID).Scan(&ok)
	return ok, err
}

func (r *Repository) Acknowledge(ctx context.Context, announcementID, userID uuid.UUID, at time.Time) (bool, *time.Time, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return false, nil, err
	}
	var ackAt time.Time
	err = q.QueryRow(ctx, `
		UPDATE announcement_recipients
		   SET acknowledged_at = COALESCE(acknowledged_at, $3)
		 WHERE announcement_id = $1 AND user_id = $2
		RETURNING acknowledged_at`, announcementID, userID, at.UTC(),
	).Scan(&ackAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	return true, &ackAt, nil
}

func (r *Repository) FeedForUser(ctx context.Context, userID uuid.UUID, onlyUnread bool, limit int) ([]domain.FeedItem, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	sql := `
		SELECT a.id, a.tenant_id, a.title, a.body, a.priority, a.status, a.scope_kind,
		       a.sector_id, a.region_id, a.camp_id, a.created_by,
		       a.published_at, a.archived_at, a.expires_at, a.created_at, a.updated_at,
		       r.acknowledged_at
		  FROM announcement_recipients r
		  JOIN announcements a ON a.id = r.announcement_id
		 WHERE r.user_id = $1
		   AND a.status = 'published'`
	if onlyUnread {
		sql += " AND r.acknowledged_at IS NULL"
	}
	sql += " ORDER BY (a.priority = 'urgent') DESC, a.published_at DESC, a.id DESC LIMIT $2"

	rows, err := q.Query(ctx, sql, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.FeedItem
	for rows.Next() {
		var a domain.Announcement
		var sec, reg, camp *uuid.UUID
		var ack *time.Time
		if err := rows.Scan(
			&a.ID, &a.TenantID, &a.Title, &a.Body, &a.Priority, &a.Status, &a.ScopeKind,
			&sec, &reg, &camp, &a.CreatedBy,
			&a.PublishedAt, &a.ArchivedAt, &a.ExpiresAt, &a.CreatedAt, &a.UpdatedAt,
			&ack,
		); err != nil {
			return nil, err
		}
		a.Path = scope.Path{SectorID: valUUID(sec), RegionID: valUUID(reg), CampID: valUUID(camp)}
		out = append(out, domain.FeedItem{Announcement: a, AcknowledgedAt: ack})
	}
	return out, rows.Err()
}

func (r *Repository) ResolveScopeUsers(ctx context.Context, scopeKind string, path scope.Path) ([]uuid.UUID, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var rows pgx.Rows
	switch scopeKind {
	case domain.TargetCompany:
		rows, err = q.Query(ctx, `SELECT id FROM users WHERE status = 'active'`)
	case domain.TargetSector:
		rows, err = q.Query(ctx, `
			SELECT DISTINCT u.id
			  FROM users u
			  JOIN role_assignments ra ON ra.user_id = u.id
			 WHERE u.status = 'active' AND ra.sector_id = $1`, path.SectorID)
	case domain.TargetRegion:
		rows, err = q.Query(ctx, `
			SELECT DISTINCT u.id
			  FROM users u
			  JOIN role_assignments ra ON ra.user_id = u.id
			 WHERE u.status = 'active' AND ra.sector_id = $1 AND ra.region_id = $2`,
			path.SectorID, path.RegionID)
	case domain.TargetCamp:
		rows, err = q.Query(ctx, `
			SELECT DISTINCT u.id
			  FROM users u
			  JOIN role_assignments ra ON ra.user_id = u.id
			 WHERE u.status = 'active' AND ra.sector_id = $1 AND ra.region_id = $2 AND ra.camp_id = $3`,
			path.SectorID, path.RegionID, path.CampID)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUUIDs(rows)
}

func (r *Repository) FilterExistingUsers(ctx context.Context, userIDs []uuid.UUID) ([]uuid.UUID, error) {
	if len(userIDs) == 0 {
		return nil, nil
	}
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx,
		`SELECT id FROM users WHERE id = ANY($1) AND status = 'active'`, userIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUUIDs(rows)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAnnouncement(row rowScanner) (*domain.Announcement, error) {
	var a domain.Announcement
	var sec, reg, camp *uuid.UUID
	if err := row.Scan(
		&a.ID, &a.TenantID, &a.Title, &a.Body, &a.Priority, &a.Status, &a.ScopeKind,
		&sec, &reg, &camp, &a.CreatedBy,
		&a.PublishedAt, &a.ArchivedAt, &a.ExpiresAt, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	a.Path = scope.Path{SectorID: valUUID(sec), RegionID: valUUID(reg), CampID: valUUID(camp)}
	return &a, nil
}

func scanUUIDs(rows pgx.Rows) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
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

// OutboxWriter writes announcement domain events to the shared outbox_events table.
type OutboxWriter struct {
	db *pg.DB
}

func NewOutboxWriter(db *pg.DB) *OutboxWriter {
	return &OutboxWriter{db: db}
}

func (o *OutboxWriter) Insert(ctx context.Context, tenantID uuid.UUID, topic string, payload map[string]any, at time.Time) error {
	q, err := o.db.TenantQuerier(ctx)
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
