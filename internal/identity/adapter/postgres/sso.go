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

// SSORepository implements the identity ports on the sso_* tables. As
// everywhere, row-level security confines each statement to the tenant of the
// transaction.
type SSORepository struct {
	db *pg.DB
}

func NewSSORepository(db *pg.DB) *SSORepository { return &SSORepository{db: db} }

func (r *SSORepository) FindSettings(ctx context.Context) (*domain.SSOSettings, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var s domain.SSOSettings
	err = q.QueryRow(ctx, "SELECT tenant_id, provider, issuer, client_id, client_secret, domains, enabled, updated_by, updated_at FROM sso_settings").
		Scan(&s.TenantID, &s.Provider, &s.Issuer, &s.ClientID, &s.SealedSecret, &s.Domains, &s.Enabled, &s.UpdatedBy, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find sso settings: %w", err)
	}
	s.UpdatedAt = s.UpdatedAt.UTC()
	return &s, nil
}

func (r *SSORepository) SaveSettings(ctx context.Context, s *domain.SSOSettings) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO sso_settings (tenant_id, provider, issuer, client_id, client_secret, domains, enabled, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (tenant_id) DO UPDATE SET provider = EXCLUDED.provider, issuer = EXCLUDED.issuer, client_id = EXCLUDED.client_id,
			client_secret = EXCLUDED.client_secret, domains = EXCLUDED.domains, enabled = EXCLUDED.enabled,
			updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
		s.TenantID, string(s.Provider), s.Issuer, s.ClientID, s.SealedSecret, s.Domains, s.Enabled, s.UpdatedBy, s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save sso settings: %w", err)
	}
	return nil
}

func (r *SSORepository) InsertFlow(ctx context.Context, f domain.SSOFlow, now time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "DELETE FROM sso_flows WHERE expires_at < $1", now); err != nil {
		return fmt.Errorf("delete expired sso flows: %w", err)
	}
	_, err = q.Exec(ctx, `
		INSERT INTO sso_flows (tenant_id, token_hash, issuer, state, nonce, verifier, remember, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		f.TenantID, f.TokenHash[:], f.Issuer, f.State, f.Nonce, f.Verifier, f.Remember, f.ExpiresAt)
	if err != nil {
		return fmt.Errorf("insert sso flow: %w", err)
	}
	return nil
}

func (r *SSORepository) TakeFlow(ctx context.Context, hash domain.TokenHash) (domain.SSOFlow, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return domain.SSOFlow{}, err
	}
	f := domain.SSOFlow{TokenHash: hash}
	err = q.QueryRow(ctx, "DELETE FROM sso_flows WHERE token_hash = $1 RETURNING tenant_id, issuer, state, nonce, verifier, remember, expires_at", hash[:]).
		Scan(&f.TenantID, &f.Issuer, &f.State, &f.Nonce, &f.Verifier, &f.Remember, &f.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.SSOFlow{}, domain.ErrSSOFailed
	}
	if err != nil {
		return domain.SSOFlow{}, fmt.Errorf("take sso flow: %w", err)
	}
	return f, nil
}

func (r *SSORepository) FindLinked(ctx context.Context, issuer, subject string) (uuid.UUID, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = q.QueryRow(ctx, "SELECT user_id FROM sso_identities WHERE issuer = $1 AND subject = $2", issuer, subject).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find sso identity: %w", err)
	}
	return id, nil
}

func (r *SSORepository) Link(ctx context.Context, tenantID, userID uuid.UUID, issuer, subject string, now time.Time) (bool, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO sso_identities (tenant_id, user_id, issuer, subject, created_at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`, tenantID, userID, issuer, subject, now)
	if err != nil {
		return false, fmt.Errorf("insert sso identity: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (r *SSORepository) Unlink(ctx context.Context, userID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "DELETE FROM sso_identities WHERE user_id = $1", userID); err != nil {
		return fmt.Errorf("delete sso identities: %w", err)
	}
	return nil
}
