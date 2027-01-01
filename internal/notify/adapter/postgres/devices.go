// Package postgres stores phones and the messages to them, and reads what the
// messages are about.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

type Store struct{ db *pg.DB }

func NewStore(db *pg.DB) *Store { return &Store{db: db} }

func (s *Store) exec(ctx context.Context, what, query string, args ...any) error {
	q, err := s.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func (s *Store) Save(ctx context.Context, d domain.Device) error {
	// The same browser under another id: signed out without a connection.
	if err := s.exec(ctx, "free push endpoint", `DELETE FROM push_devices WHERE endpoint = $1 AND id <> $2`, d.Endpoint, d.ID); err != nil {
		return err
	}
	return s.exec(ctx, "save push device", `
		INSERT INTO push_devices (id, tenant_id, user_id, session_id, endpoint, p256dh, auth, language, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (tenant_id, id) DO UPDATE SET
			user_id = excluded.user_id, session_id = excluded.session_id, endpoint = excluded.endpoint,
			p256dh = excluded.p256dh, auth = excluded.auth, language = excluded.language, updated_at = excluded.updated_at`,
		d.ID, d.TenantID, d.UserID, d.SessionID, d.Endpoint, d.P256dh, d.Auth, d.Language, d.UpdatedAt)
}

func (s *Store) Delete(ctx context.Context, userID, id uuid.UUID) error {
	return s.exec(ctx, "delete push device", `DELETE FROM push_devices WHERE id = $1 AND user_id = $2`, id, userID)
}

// DevicesOf leaves out phones whose session has ended and people whose
// account is closed.
func (s *Store) DevicesOf(ctx context.Context, userIDs []uuid.UUID, now time.Time) ([]domain.Device, error) {
	q, err := s.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT d.id, d.user_id, d.language
		FROM push_devices d
		JOIN sessions s ON s.id = d.session_id AND s.revoked_at IS NULL AND s.expires_at > $2
		JOIN users u ON u.id = d.user_id AND u.status <> 'disabled'
		WHERE d.user_id = ANY($1)
		ORDER BY d.id`, userIDs, now)
	if err != nil {
		return nil, fmt.Errorf("list push devices: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (d domain.Device, err error) {
		err = row.Scan(&d.ID, &d.UserID, &d.Language)
		return d, err
	})
}

func (s *Store) Queue(ctx context.Context, tenantID uuid.UUID, messages []domain.Message) error {
	q, err := s.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	for _, m := range messages {
		if _, err := q.Exec(ctx, `
			INSERT INTO push_messages (id, tenant_id, device_id, title, body, kind, subject_id, urgent, next_at, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`,
			m.ID, tenantID, m.Device.ID, m.Title, m.Body, m.About, m.Subject, m.Urgent, m.CreatedAt); err != nil {
			return fmt.Errorf("queue push message: %w", err)
		}
	}
	return nil
}

func (s *Store) Claim(ctx context.Context, now, until time.Time, limit int) ([]domain.Message, error) {
	q, err := s.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		WITH due AS (
			SELECT id FROM push_messages WHERE next_at <= $1
			ORDER BY urgent DESC, next_at LIMIT $3 FOR UPDATE SKIP LOCKED
		), taken AS (
			UPDATE push_messages m SET next_at = $2 FROM due WHERE m.id = due.id RETURNING m.*
		)
		SELECT t.id, t.title, t.body, t.kind, t.subject_id, t.urgent, t.attempts, t.created_at,
		       d.id, d.endpoint, d.p256dh, d.auth, d.language
		FROM taken t JOIN push_devices d ON d.tenant_id = t.tenant_id AND d.id = t.device_id
		ORDER BY t.urgent DESC, t.created_at, t.id`, now, until, limit)
	if err != nil {
		return nil, fmt.Errorf("claim push messages: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (m domain.Message, err error) {
		err = row.Scan(&m.ID, &m.Title, &m.Body, &m.About, &m.Subject, &m.Urgent, &m.Attempts, &m.CreatedAt,
			&m.Device.ID, &m.Device.Endpoint, &m.Device.P256dh, &m.Device.Auth, &m.Device.Language)
		return m, err
	})
}

func (s *Store) Done(ctx context.Context, ids []uuid.UUID) error {
	return s.exec(ctx, "drop push messages", `DELETE FROM push_messages WHERE id = ANY($1)`, ids)
}

func (s *Store) Retry(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.exec(ctx, "retry push message", `UPDATE push_messages SET attempts = attempts + 1, next_at = $2 WHERE id = $1`, id, at)
}

func (s *Store) Forget(ctx context.Context, deviceIDs []uuid.UUID) error {
	return s.exec(ctx, "forget push devices", `DELETE FROM push_devices WHERE id = ANY($1)`, deviceIDs)
}

func (s *Store) Expire(ctx context.Context, before time.Time) error {
	return s.exec(ctx, "expire push messages", `DELETE FROM push_messages WHERE created_at < $1`, before)
}
