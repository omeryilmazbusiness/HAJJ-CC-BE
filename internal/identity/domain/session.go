package domain

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// TokenHash is the SHA-256 of a secret token. Only hashes are stored, so a
// copy of the database does not let anyone sign in. The secrets are random
// and long, which is why a fast hash is the right one here.
type TokenHash [sha256.Size]byte

func (h TokenHash) IsZero() bool { return h == TokenHash{} }

// Equal compares in constant time.
func (h TokenHash) Equal(other TokenHash) bool {
	return subtle.ConstantTimeCompare(h[:], other[:]) == 1
}

// RefreshSecretLength is the size of the random part of a refresh token.
const RefreshSecretLength = 32

// RefreshToken is what a client presents to continue a session. It names its
// session, so a token of a known session that is not the current one can be
// told apart from garbage: the former is evidence of theft.
type RefreshToken struct {
	SessionID uuid.UUID
	Secret    [RefreshSecretLength]byte
}

func (t RefreshToken) String() string {
	return t.SessionID.String() + "." + base64.RawURLEncoding.EncodeToString(t.Secret[:])
}

func (t RefreshToken) Hash() TokenHash { return sha256.Sum256(t.Secret[:]) }

// ParseRefreshToken reads the form produced by String.
func ParseRefreshToken(raw string) (RefreshToken, error) {
	var token RefreshToken
	id, secret, ok := strings.Cut(raw, ".")
	if !ok {
		return token, ErrInvalidRefreshToken
	}
	sessionID, err := uuid.Parse(id)
	if err != nil {
		return token, ErrInvalidRefreshToken
	}
	decoded, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(decoded) != RefreshSecretLength {
		return token, ErrInvalidRefreshToken
	}
	token.SessionID = sessionID
	copy(token.Secret[:], decoded)
	return token, nil
}

// RevokeReason says why a session ended before it expired.
type RevokeReason string

const (
	RevokedLogout          RevokeReason = "logout"
	RevokedLogoutAll       RevokeReason = "logout_all"
	RevokedPasswordChanged RevokeReason = "password_changed"
	RevokedPasswordReset   RevokeReason = "password_reset"
	RevokedReuseDetected   RevokeReason = "reuse_detected"
	RevokedUserDisabled    RevokeReason = "user_disabled"
)

// ErrRefreshTokenReused means a refresh token that had already been replaced
// was presented again: it was stolen, or the client is broken. Either way the
// session is over. Clients only ever see ErrInvalidRefreshToken.
var ErrRefreshTokenReused = errors.New("identity: refresh token reuse detected")

// SessionPolicy sets how long sessions live.
type SessionPolicy struct {
	// TTL is how long a session survives without being refreshed.
	TTL time.Duration
	// RememberTTL replaces TTL on devices the user asked to be remembered on.
	RememberTTL time.Duration
	// ReuseGrace is how long the previous refresh token is still accepted
	// after a rotation. Field devices lose responses on bad connections; a
	// retry within the grace period is not treated as theft.
	ReuseGrace time.Duration
}

func (p SessionPolicy) ttl(remember bool) time.Duration {
	if remember {
		return p.RememberTTL
	}
	return p.TTL
}

const maxDeviceNameLength = 80

// Session is one signed-in device. Its refresh token is replaced on every
// use, and the session remembers only the current and the previous one.
type Session struct {
	id              uuid.UUID
	tenantID        uuid.UUID
	userID          uuid.UUID
	refreshHash     TokenHash
	prevRefreshHash TokenHash // zero before the first rotation
	rotatedAt       time.Time // zero before the first rotation
	remember        bool
	deviceName      string
	userAgent       string
	ip              string
	createdAt       time.Time
	lastUsedAt      time.Time
	expiresAt       time.Time
	revokedAt       time.Time // zero while not revoked
	revokeReason    RevokeReason
}

// NewSessionParams is the input for NewSession.
type NewSessionParams struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	UserID      uuid.UUID
	RefreshHash TokenHash
	Remember    bool
	DeviceName  string
	UserAgent   string
	IP          string
	Now         time.Time
}

func NewSession(p NewSessionParams, policy SessionPolicy) *Session {
	now := storable(p.Now)
	return &Session{
		id:          p.ID,
		tenantID:    p.TenantID,
		userID:      p.UserID,
		refreshHash: p.RefreshHash,
		remember:    p.Remember,
		deviceName:  truncate(strings.TrimSpace(p.DeviceName), maxDeviceNameLength),
		userAgent:   p.UserAgent,
		ip:          p.IP,
		createdAt:   now,
		lastUsedAt:  now,
		expiresAt:   storable(p.Now.Add(policy.ttl(p.Remember))),
	}
}

func (s *Session) ID() uuid.UUID        { return s.id }
func (s *Session) UserID() uuid.UUID    { return s.userID }
func (s *Session) ExpiresAt() time.Time { return s.expiresAt }

// Active reports whether the session can still be used.
func (s *Session) Active(now time.Time) bool {
	return s.revokedAt.IsZero() && now.Before(s.expiresAt)
}

// Rotate exchanges the presented refresh token for next and extends the
// session.
//
// A token that belongs to this session but is neither current nor a recent
// predecessor has been used twice. The session revokes itself and returns
// ErrRefreshTokenReused; the caller must still store the session.
func (s *Session) Rotate(presented, next TokenHash, now time.Time, policy SessionPolicy) error {
	if !s.Active(now) {
		return ErrInvalidRefreshToken
	}
	switch {
	case presented.Equal(s.refreshHash):
		s.prevRefreshHash = s.refreshHash
		s.rotatedAt = storable(now)
	case !s.prevRefreshHash.IsZero() && presented.Equal(s.prevRefreshHash) && now.Sub(s.rotatedAt) <= policy.ReuseGrace:
		// A retry: the response carrying the successor never arrived. The
		// successor is replaced, and rotatedAt stays put so that retries
		// cannot stretch the grace period.
	default:
		s.Revoke(RevokedReuseDetected, now)
		return ErrRefreshTokenReused
	}
	s.refreshHash = next
	s.lastUsedAt = storable(now)
	s.expiresAt = storable(now.Add(policy.ttl(s.remember)))
	return nil
}

// Revoke ends the session. Revoking twice keeps the first reason.
func (s *Session) Revoke(reason RevokeReason, now time.Time) {
	if s.revokedAt.IsZero() {
		s.revokedAt = storable(now)
		s.revokeReason = reason
	}
}

// SessionSnapshot is the plain-data form of a Session.
type SessionSnapshot struct {
	ID              uuid.UUID
	TenantID        uuid.UUID
	UserID          uuid.UUID
	RefreshHash     TokenHash
	PrevRefreshHash TokenHash
	RotatedAt       time.Time
	Remember        bool
	DeviceName      string
	UserAgent       string
	IP              string
	CreatedAt       time.Time
	LastUsedAt      time.Time
	ExpiresAt       time.Time
	RevokedAt       time.Time
	RevokeReason    RevokeReason
}

func (s *Session) Snapshot() SessionSnapshot {
	return SessionSnapshot{
		ID:              s.id,
		TenantID:        s.tenantID,
		UserID:          s.userID,
		RefreshHash:     s.refreshHash,
		PrevRefreshHash: s.prevRefreshHash,
		RotatedAt:       s.rotatedAt,
		Remember:        s.remember,
		DeviceName:      s.deviceName,
		UserAgent:       s.userAgent,
		IP:              s.ip,
		CreatedAt:       s.createdAt,
		LastUsedAt:      s.lastUsedAt,
		ExpiresAt:       s.expiresAt,
		RevokedAt:       s.revokedAt,
		RevokeReason:    s.revokeReason,
	}
}

// RehydrateSession rebuilds a Session from stored state.
func RehydrateSession(s SessionSnapshot) *Session {
	return &Session{
		id:              s.ID,
		tenantID:        s.TenantID,
		userID:          s.UserID,
		refreshHash:     s.RefreshHash,
		prevRefreshHash: s.PrevRefreshHash,
		rotatedAt:       storable(s.RotatedAt),
		remember:        s.Remember,
		deviceName:      s.DeviceName,
		userAgent:       s.UserAgent,
		ip:              s.IP,
		createdAt:       storable(s.CreatedAt),
		lastUsedAt:      storable(s.LastUsedAt),
		expiresAt:       storable(s.ExpiresAt),
		revokedAt:       storable(s.RevokedAt),
		revokeReason:    s.RevokeReason,
	}
}

// PasswordReset is a single-use permission to choose a new password without
// knowing the old one.
type PasswordReset struct {
	id        uuid.UUID
	tenantID  uuid.UUID
	userID    uuid.UUID
	tokenHash TokenHash
	createdAt time.Time
	expiresAt time.Time
	usedAt    time.Time // zero until redeemed
}

// HashResetToken hashes the secret a user received out of band.
func HashResetToken(token string) TokenHash { return sha256.Sum256([]byte(token)) }

func NewPasswordReset(id, tenantID, userID uuid.UUID, tokenHash TokenHash, now time.Time, ttl time.Duration) *PasswordReset {
	return &PasswordReset{
		id:        id,
		tenantID:  tenantID,
		userID:    userID,
		tokenHash: tokenHash,
		createdAt: storable(now),
		expiresAt: storable(now.Add(ttl)),
	}
}

func (p *PasswordReset) UserID() uuid.UUID { return p.userID }

// Redeem uses the token up. A used or expired token is refused the same way
// as one that never existed.
func (p *PasswordReset) Redeem(now time.Time) error {
	if !p.usedAt.IsZero() || !now.Before(p.expiresAt) {
		return ErrInvalidResetToken
	}
	p.usedAt = storable(now)
	return nil
}

// PasswordResetSnapshot is the plain-data form of a PasswordReset.
type PasswordResetSnapshot struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	UserID    uuid.UUID
	TokenHash TokenHash
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    time.Time
}

func (p *PasswordReset) Snapshot() PasswordResetSnapshot {
	return PasswordResetSnapshot{
		ID:        p.id,
		TenantID:  p.tenantID,
		UserID:    p.userID,
		TokenHash: p.tokenHash,
		CreatedAt: p.createdAt,
		ExpiresAt: p.expiresAt,
		UsedAt:    p.usedAt,
	}
}

// RehydratePasswordReset rebuilds a PasswordReset from stored state.
func RehydratePasswordReset(s PasswordResetSnapshot) *PasswordReset {
	return &PasswordReset{
		id:        s.ID,
		tenantID:  s.TenantID,
		userID:    s.UserID,
		tokenHash: s.TokenHash,
		createdAt: storable(s.CreatedAt),
		expiresAt: storable(s.ExpiresAt),
		usedAt:    storable(s.UsedAt),
	}
}

func truncate(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}
