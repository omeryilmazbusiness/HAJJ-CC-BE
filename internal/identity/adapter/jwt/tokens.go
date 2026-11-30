// Package jwt issues and verifies access tokens as HS256-signed JWTs.
package jwt

import (
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
)

const issuer = "hajj-cc"

// MinKeyLength is the shortest signing key accepted: HS256 keys shorter than
// the hash output weaken the signature.
const MinKeyLength = 32

var errInvalidToken = errors.New("jwt: invalid access token")

// claims is the token payload. Besides the registered claims it carries the
// tenant, the session and the scope version, and deliberately nothing about
// what the user may do.
type claims struct {
	jwt.RegisteredClaims
	TenantID     string `json:"tid"`
	SessionID    string `json:"sid"`
	ScopeVersion int64  `json:"sv"`
}

// Tokens implements the identity module's AccessTokenIssuer and
// AccessTokenVerifier ports.
type Tokens struct {
	signingKey []byte
	// verifyKeys holds the signing key and, during a key rotation, the
	// previous one: tokens signed before the switch stay valid until they
	// expire.
	verifyKeys [][]byte
	ttl        time.Duration
	parser     *jwt.Parser
}

// New returns Tokens that sign with signingKey. previousKey may be empty.
func New(signingKey, previousKey string, ttl time.Duration) (*Tokens, error) {
	if len(signingKey) < MinKeyLength {
		return nil, fmt.Errorf("jwt: signing key must be at least %d characters", MinKeyLength)
	}
	if previousKey != "" && len(previousKey) < MinKeyLength {
		return nil, fmt.Errorf("jwt: previous signing key must be at least %d characters", MinKeyLength)
	}
	if ttl <= 0 {
		return nil, errors.New("jwt: access token lifetime must be positive")
	}
	t := &Tokens{
		signingKey: []byte(signingKey),
		verifyKeys: [][]byte{[]byte(signingKey)},
		ttl:        ttl,
		// Pinning the algorithm is what stops a token that names "none" or
		// an asymmetric algorithm from being accepted. The claims are
		// checked in validate, against the caller's clock, so the parser's
		// own claim validation is off.
		parser: jwt.NewParser(jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
			jwt.WithoutClaimsValidation()),
	}
	if previousKey != "" {
		t.verifyKeys = append(t.verifyKeys, []byte(previousKey))
	}
	return t, nil
}

func (t *Tokens) Issue(c app.AccessClaims, now time.Time) (string, time.Time, error) {
	// What the client is told must be what the token says: the "exp" claim
	// counts whole seconds, and API timestamps are UTC.
	expiresAt := now.Add(t.ttl).UTC().Truncate(time.Second)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   c.UserID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
		TenantID:     c.TenantID.String(),
		SessionID:    c.SessionID.String(),
		ScopeVersion: c.ScopeVersion,
	})
	signed, err := token.SignedString(t.signingKey)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("jwt: sign access token: %w", err)
	}
	return signed, expiresAt, nil
}

// Verify returns the claims of a token signed with one of the accepted keys
// that has not expired at now. Every failure is the same error: callers have
// no use for the reason, and clients must not learn it.
func (t *Tokens) Verify(raw string, now time.Time) (app.AccessClaims, error) {
	for _, key := range t.verifyKeys {
		var c claims
		_, err := t.parser.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return key, nil })
		if err != nil {
			continue
		}
		return validate(c, now)
	}
	return app.AccessClaims{}, errInvalidToken
}

func validate(c claims, now time.Time) (app.AccessClaims, error) {
	if c.Issuer != issuer || c.ExpiresAt == nil || !now.Before(c.ExpiresAt.Time) {
		return app.AccessClaims{}, errInvalidToken
	}
	userID, err := uuid.Parse(c.Subject)
	if err != nil {
		return app.AccessClaims{}, errInvalidToken
	}
	tenantID, err := uuid.Parse(c.TenantID)
	if err != nil {
		return app.AccessClaims{}, errInvalidToken
	}
	sessionID, err := uuid.Parse(c.SessionID)
	if err != nil {
		return app.AccessClaims{}, errInvalidToken
	}
	return app.AccessClaims{UserID: userID, TenantID: tenantID, SessionID: sessionID, ScopeVersion: c.ScopeVersion}, nil
}
