package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

// staleSessionRetention is how long an ended session is kept for
// investigations before the user's next sign-in removes it.
const staleSessionRetention = 30 * 24 * time.Hour

// LoginCommand is what a user submits to sign in.
type LoginCommand struct {
	// Identifier is an e-mail address or a phone number.
	Identifier string
	Password   string
	// RememberDevice asks for a session that survives longer without use.
	RememberDevice bool
	DeviceName     string
}

type (
	loginUsers interface {
		// LockByIdentifier loads the user and holds it against concurrent
		// sign-ins until the transaction ends, so failed attempts are
		// counted one at a time. It returns domain.ErrUserNotFound.
		LockByIdentifier(ctx context.Context, id domain.Identifier) (*domain.User, error)
		Update(ctx context.Context, u *domain.User) error
	}
	loginSessions interface {
		Insert(ctx context.Context, s *domain.Session) error
		// DeleteStale removes the user's sessions that ended before the
		// given time.
		DeleteStale(ctx context.Context, userID uuid.UUID, endedBefore time.Time) error
	}
)

// Login signs a user in and opens a session for the device.
type Login struct {
	tx       Transactor
	users    loginUsers
	sessions loginSessions
	hasher   PasswordHasher
	tokens   AccessTokenIssuer
	log      audit.Recorder
	policy   Policy
	now      func() time.Time
	// decoyHash is verified when there is no account to check, so that the
	// response time does not reveal whether the identifier exists.
	decoyHash string
}

func NewLogin(tx Transactor, users loginUsers, sessions loginSessions, hasher PasswordHasher,
	tokens AccessTokenIssuer, log audit.Recorder, policy Policy, now func() time.Time) (*Login, error) {
	decoy, err := hasher.Hash("decoy password for unknown accounts")
	if err != nil {
		return nil, fmt.Errorf("hash decoy password: %w", err)
	}
	return &Login{tx: tx, users: users, sessions: sessions, hasher: hasher, tokens: tokens,
		log: log, policy: policy, now: now, decoyHash: decoy}, nil
}

// Execute returns tokens, or domain.ErrInvalidCredentials whatever the reason
// for the refusal was.
func (uc *Login) Execute(ctx context.Context, cmd LoginCommand) (Tokens, error) {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return Tokens{}, err
	}
	identifier, err := domain.ParseIdentifier(cmd.Identifier)
	if err != nil {
		uc.burnTime(cmd.Password)
		return Tokens{}, domain.ErrInvalidCredentials
	}

	var tokens Tokens
	// A refused sign-in still has to commit: the failed attempt is counted
	// and audited. So a refusal leaves the transaction through `refused`,
	// not through an error that would roll it back.
	var refused error
	err = uc.tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		now := uc.now()
		user, err := uc.users.LockByIdentifier(ctx, identifier)
		if errors.Is(err, domain.ErrUserNotFound) {
			uc.burnTime(cmd.Password)
			refused = domain.ErrInvalidCredentials
			return nil
		}
		if err != nil {
			return err
		}

		if err := user.EnsureCanSignIn(now); err != nil {
			uc.burnTime(cmd.Password)
			refused = domain.ErrInvalidCredentials
			return uc.recordFailure(ctx, user, now, refusalReason(err), false)
		}
		ok, err := uc.hasher.Verify(user.PasswordHash(), cmd.Password)
		if err != nil {
			return fmt.Errorf("verify password: %w", err)
		}
		if !ok {
			locked := user.RecordFailedLogin(now, uc.policy.Lockout)
			if err := uc.users.Update(ctx, user); err != nil {
				return err
			}
			refused = domain.ErrInvalidCredentials
			return uc.recordFailure(ctx, user, now, "wrong_password", locked)
		}

		user.RecordLogin(now)
		if err := uc.users.Update(ctx, user); err != nil {
			return err
		}
		if err := uc.sessions.DeleteStale(ctx, user.ID(), now.Add(-staleSessionRetention)); err != nil {
			return err
		}
		tokens, err = uc.openSession(ctx, user, cmd, "password", now)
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

// openSession signs in a user whose identity was proved by method.
func (uc *Login) openSession(ctx context.Context, user *domain.User, cmd LoginCommand, method string, now time.Time) (Tokens, error) {
	sessionID, err := newID()
	if err != nil {
		return Tokens{}, err
	}
	refresh, err := newRefreshToken(sessionID)
	if err != nil {
		return Tokens{}, err
	}
	request := reqinfo.From(ctx)
	session := domain.NewSession(domain.NewSessionParams{
		ID:          sessionID,
		TenantID:    user.TenantID(),
		UserID:      user.ID(),
		RefreshHash: refresh.Hash(),
		Remember:    cmd.RememberDevice,
		DeviceName:  cmd.DeviceName,
		UserAgent:   request.UserAgent,
		IP:          request.ClientIP,
		Now:         now,
	}, uc.policy.Session)
	if err := uc.sessions.Insert(ctx, session); err != nil {
		return Tokens{}, err
	}
	err = uc.log.Record(ctx, audit.Entry{
		At: now, Actor: audit.User(user.ID()), Action: actionLoginSucceeded,
		EntityType: entitySession, EntityID: sessionID,
		Details: map[string]any{"remember_device": cmd.RememberDevice, "method": method},
	})
	if err != nil {
		return Tokens{}, err
	}
	return issueTokens(uc.tokens, user, session, refresh, now)
}

func (uc *Login) recordFailure(ctx context.Context, user *domain.User, now time.Time, reason string, locked bool) error {
	return uc.log.Record(ctx, audit.Entry{
		At: now, Actor: audit.User(user.ID()), Action: actionLoginFailed,
		EntityType: entityUser, EntityID: user.ID(),
		Details: map[string]any{"reason": reason, "account_locked": locked},
	})
}

// burnTime spends what a real password check costs. Its result is
// deliberately ignored.
func (uc *Login) burnTime(password string) {
	_, _ = uc.hasher.Verify(uc.decoyHash, password)
}

func refusalReason(err error) string {
	switch {
	case errors.Is(err, domain.ErrUserDisabled):
		return "disabled"
	case errors.Is(err, domain.ErrUserLocked):
		return "locked"
	}
	return "refused"
}

// issueTokens signs an access token for the session and pairs it with the
// refresh token the client has to present next.
func issueTokens(issuer AccessTokenIssuer, user *domain.User, session *domain.Session, refresh domain.RefreshToken, now time.Time) (Tokens, error) {
	access, expiresAt, err := issuer.Issue(AccessClaims{
		UserID:       user.ID(),
		TenantID:     user.TenantID(),
		SessionID:    session.ID(),
		ScopeVersion: user.ScopeVersion(),
	}, now)
	if err != nil {
		return Tokens{}, fmt.Errorf("issue access token: %w", err)
	}
	return Tokens{
		AccessToken:            access,
		AccessExpiresAt:        expiresAt,
		RefreshToken:           refresh.String(),
		RefreshExpiresAt:       session.ExpiresAt(),
		PasswordChangeRequired: user.MustChangePassword(),
	}, nil
}
