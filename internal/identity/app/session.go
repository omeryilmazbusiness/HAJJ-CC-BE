package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
)

type (
	sessionStore interface {
		// LockByID loads the session and holds it until the transaction
		// ends, so two uses of one refresh token cannot both succeed. It
		// returns domain.ErrInvalidRefreshToken for an unknown session.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Session, error)
		Update(ctx context.Context, s *domain.Session) error
	}
	sessionRevoker interface {
		// RevokeAllForUser ends the user's live sessions, except the one
		// named (uuid.Nil spares none).
		RevokeAllForUser(ctx context.Context, userID, except uuid.UUID, reason domain.RevokeReason, now time.Time) error
	}
	userFinder interface {
		// FindByID returns the user, or domain.ErrUserNotFound.
		FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	}
)

// RefreshSession exchanges a refresh token for a new pair of tokens. Every
// refresh token works once.
type RefreshSession struct {
	tx       Transactor
	sessions sessionStore
	users    userFinder
	tokens   AccessTokenIssuer
	log      audit.Recorder
	policy   Policy
	now      func() time.Time
}

func NewRefreshSession(tx Transactor, sessions sessionStore, users userFinder, tokens AccessTokenIssuer,
	log audit.Recorder, policy Policy, now func() time.Time) *RefreshSession {
	return &RefreshSession{tx: tx, sessions: sessions, users: users, tokens: tokens, log: log, policy: policy, now: now}
}

// Execute returns new tokens, or domain.ErrInvalidRefreshToken. Presenting a
// token that was already replaced ends the session for everyone holding it.
func (uc *RefreshSession) Execute(ctx context.Context, refreshToken string) (Tokens, error) {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return Tokens{}, err
	}
	presented, err := domain.ParseRefreshToken(refreshToken)
	if err != nil {
		return Tokens{}, err
	}

	var tokens Tokens
	// Detected reuse has to commit the revocation, so it leaves the
	// transaction through `refused` rather than through an error.
	var refused error
	err = uc.tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		now := uc.now()
		session, err := uc.sessions.LockByID(ctx, presented.SessionID)
		if err != nil {
			return err
		}
		user, err := uc.users.FindByID(ctx, session.UserID())
		if err != nil {
			return err
		}
		if user.Status() == domain.UserDisabled {
			return domain.ErrInvalidRefreshToken
		}
		next, err := newRefreshToken(session.ID())
		if err != nil {
			return err
		}

		switch err := session.Rotate(presented.Hash(), next.Hash(), now, uc.policy.Session); {
		case errors.Is(err, domain.ErrRefreshTokenReused):
			refused = domain.ErrInvalidRefreshToken
			if err := uc.sessions.Update(ctx, session); err != nil {
				return err
			}
			return uc.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(user.ID()), Action: actionRefreshReused,
				EntityType: entitySession, EntityID: session.ID(),
			})
		case err != nil:
			return err
		}
		if err := uc.sessions.Update(ctx, session); err != nil {
			return err
		}
		tokens, err = issueTokens(uc.tokens, user, session, next, now)
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	if refused != nil {
		return Tokens{}, refused
	}
	return tokens, nil
}

// Logout ends the session the request was made with.
type Logout struct {
	tx       Transactor
	sessions sessionStore
	log      audit.Recorder
	now      func() time.Time
}

func NewLogout(tx Transactor, sessions sessionStore, log audit.Recorder, now func() time.Time) *Logout {
	return &Logout{tx: tx, sessions: sessions, log: log, now: now}
}

func (uc *Logout) Execute(ctx context.Context) error {
	principal, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	return uc.tx.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) error {
		now := uc.now()
		session, err := uc.sessions.LockByID(ctx, principal.SessionID)
		if err != nil {
			return err
		}
		session.Revoke(domain.RevokedLogout, now)
		if err := uc.sessions.Update(ctx, session); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(principal.UserID), Action: actionLogout,
			EntityType: entitySession, EntityID: session.ID(),
		})
	})
}

// LogoutAll ends every session of the user, on every device.
type LogoutAll struct {
	tx       Transactor
	sessions sessionRevoker
	log      audit.Recorder
	now      func() time.Time
}

func NewLogoutAll(tx Transactor, sessions sessionRevoker, log audit.Recorder, now func() time.Time) *LogoutAll {
	return &LogoutAll{tx: tx, sessions: sessions, log: log, now: now}
}

func (uc *LogoutAll) Execute(ctx context.Context) error {
	principal, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	return uc.tx.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) error {
		now := uc.now()
		if err := uc.sessions.RevokeAllForUser(ctx, principal.UserID, uuid.Nil, domain.RevokedLogoutAll, now); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(principal.UserID), Action: actionLogoutAll,
			EntityType: entityUser, EntityID: principal.UserID,
		})
	})
}
