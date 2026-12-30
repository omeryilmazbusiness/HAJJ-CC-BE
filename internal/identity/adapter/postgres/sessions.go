package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
)

const sessionColumns = "id, tenant_id, user_id, refresh_hash, prev_refresh_hash, rotated_at, remember, device_name, " +
	"user_agent, ip, created_at, last_used_at, expires_at, revoked_at, revoke_reason"

// SessionRepository implements the identity ports on the sessions table.
type SessionRepository struct {
	db *pg.DB
}

func NewSessionRepository(db *pg.DB) *SessionRepository { return &SessionRepository{db: db} }

func (r *SessionRepository) Insert(ctx context.Context, session *domain.Session) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := session.Snapshot()
	_, err = q.Exec(ctx,
		"INSERT INTO sessions ("+sessionColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)",
		s.ID, s.TenantID, s.UserID, s.RefreshHash[:], nullHash(s.PrevRefreshHash), nullTime(s.RotatedAt), s.Remember,
		s.DeviceName, s.UserAgent, s.IP, s.CreatedAt, s.LastUsedAt, s.ExpiresAt, nullTime(s.RevokedAt),
		nullText(string(s.RevokeReason)))
	if err != nil {
		return fmt.Errorf("insert session: %w", err)
	}
	return nil
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
// An unknown session is reported like any other unusable refresh token.
func (r *SessionRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Session, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var (
		s                    domain.SessionSnapshot
		refresh, prev        []byte
		rotatedAt, revokedAt *time.Time
		reason               *string
	)
	err = q.QueryRow(ctx, "SELECT "+sessionColumns+" FROM sessions WHERE id = $1 FOR UPDATE", id).Scan(
		&s.ID, &s.TenantID, &s.UserID, &refresh, &prev, &rotatedAt, &s.Remember, &s.DeviceName,
		&s.UserAgent, &s.IP, &s.CreatedAt, &s.LastUsedAt, &s.ExpiresAt, &revokedAt, &reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrInvalidRefreshToken
	}
	if err != nil {
		return nil, fmt.Errorf("find session: %w", err)
	}
	copy(s.RefreshHash[:], refresh)
	copy(s.PrevRefreshHash[:], prev)
	s.RotatedAt, s.RevokedAt = timeOrZero(rotatedAt), timeOrZero(revokedAt)
	s.RevokeReason = domain.RevokeReason(textOrEmpty(reason))
	return domain.RehydrateSession(s), nil
}

// Update persists what rotation and revocation change.
func (r *SessionRepository) Update(ctx context.Context, session *domain.Session) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := session.Snapshot()
	tag, err := q.Exec(ctx, `
		UPDATE sessions SET refresh_hash = $2, prev_refresh_hash = $3, rotated_at = $4, last_used_at = $5,
		       expires_at = $6, revoked_at = $7, revoke_reason = $8
		WHERE id = $1`,
		s.ID, s.RefreshHash[:], nullHash(s.PrevRefreshHash), nullTime(s.RotatedAt), s.LastUsedAt, s.ExpiresAt,
		nullTime(s.RevokedAt), nullText(string(s.RevokeReason)))
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrInvalidRefreshToken
	}
	return nil
}

func (r *SessionRepository) RevokeAllForUser(ctx context.Context, userID, except uuid.UUID, reason domain.RevokeReason, now time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		UPDATE sessions SET revoked_at = $3, revoke_reason = $4
		WHERE user_id = $1 AND id <> $2 AND revoked_at IS NULL`,
		userID, except, now, string(reason))
	if err != nil {
		return fmt.Errorf("revoke sessions: %w", err)
	}
	return nil
}

// DeleteStale removes the user's sessions that were revoked or expired
// before endedBefore.
func (r *SessionRepository) DeleteStale(ctx context.Context, userID uuid.UUID, endedBefore time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx,
		"DELETE FROM sessions WHERE user_id = $1 AND (revoked_at < $2 OR expires_at < $2)", userID, endedBefore)
	if err != nil {
		return fmt.Errorf("delete stale sessions: %w", err)
	}
	return nil
}

const resetColumns = "id, tenant_id, user_id, token_hash, created_at, expires_at, used_at"

// ResetRepository implements the identity ports on the password_resets table.
type ResetRepository struct {
	db *pg.DB
}

func NewResetRepository(db *pg.DB) *ResetRepository { return &ResetRepository{db: db} }

func (r *ResetRepository) Insert(ctx context.Context, reset *domain.PasswordReset) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := reset.Snapshot()
	_, err = q.Exec(ctx, "INSERT INTO password_resets ("+resetColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7)",
		s.ID, s.TenantID, s.UserID, s.TokenHash[:], s.CreatedAt, s.ExpiresAt, nullTime(s.UsedAt))
	if err != nil {
		return fmt.Errorf("insert password reset: %w", err)
	}
	return nil
}

// LockByHash must run inside a transaction, so that a token cannot be
// redeemed twice at once.
func (r *ResetRepository) LockByHash(ctx context.Context, hash domain.TokenHash) (*domain.PasswordReset, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var (
		s      domain.PasswordResetSnapshot
		token  []byte
		usedAt *time.Time
	)
	err = q.QueryRow(ctx, "SELECT "+resetColumns+" FROM password_resets WHERE token_hash = $1 FOR UPDATE", hash[:]).
		Scan(&s.ID, &s.TenantID, &s.UserID, &token, &s.CreatedAt, &s.ExpiresAt, &usedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrInvalidResetToken
	}
	if err != nil {
		return nil, fmt.Errorf("find password reset: %w", err)
	}
	copy(s.TokenHash[:], token)
	s.UsedAt = timeOrZero(usedAt)
	return domain.RehydratePasswordReset(s), nil
}

func (r *ResetRepository) Update(ctx context.Context, reset *domain.PasswordReset) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := reset.Snapshot()
	if _, err := q.Exec(ctx, "UPDATE password_resets SET used_at = $2 WHERE id = $1", s.ID, nullTime(s.UsedAt)); err != nil {
		return fmt.Errorf("update password reset: %w", err)
	}
	return nil
}

func (r *ResetRepository) CountSince(ctx context.Context, userID uuid.UUID, since time.Time) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	if err := q.QueryRow(ctx, "SELECT count(*) FROM password_resets WHERE user_id = $1 AND created_at > $2", userID, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("count password resets: %w", err)
	}
	return n, nil
}

func (r *ResetRepository) Supersede(ctx context.Context, userID uuid.UUID, now, keepSince time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "DELETE FROM password_resets WHERE user_id = $1 AND created_at < $2", userID, keepSince); err != nil {
		return fmt.Errorf("delete old password resets: %w", err)
	}
	if _, err := q.Exec(ctx, "UPDATE password_resets SET used_at = $2 WHERE user_id = $1 AND used_at IS NULL", userID, now); err != nil {
		return fmt.Errorf("supersede password resets: %w", err)
	}
	return nil
}

func (r *ResetRepository) DeleteForUser(ctx context.Context, userID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "DELETE FROM password_resets WHERE user_id = $1", userID); err != nil {
		return fmt.Errorf("delete password resets: %w", err)
	}
	return nil
}

func nullHash(h domain.TokenHash) []byte {
	if h.IsZero() {
		return nil
	}
	return h[:]
}
