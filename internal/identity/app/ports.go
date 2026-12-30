// Package app holds the identity use cases. Each use case is its own type and
// declares only the ports it needs.
package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

// Transactor runs fn atomically, able to see and write only the given
// tenant's rows. Repositories called with the context passed to fn take part
// in the same transaction.
type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

// PasswordHasher turns passwords into hashes that are slow to guess.
type PasswordHasher interface {
	Hash(password string) (string, error)
	// Verify reports whether password is the one hash was made from.
	Verify(hash, password string) (bool, error)
}

// AccessClaims is what an access token says about its bearer. It names the
// user and the state the token was issued against, never what the user may
// do: permissions and scope are resolved on the server for every request.
type AccessClaims struct {
	UserID       uuid.UUID
	TenantID     uuid.UUID
	SessionID    uuid.UUID
	ScopeVersion int64
}

// AccessTokenIssuer signs short-lived access tokens.
type AccessTokenIssuer interface {
	Issue(claims AccessClaims, now time.Time) (token string, expiresAt time.Time, err error)
}

// AccessTokenVerifier checks tokens an AccessTokenIssuer produced. It fails
// for anything else, including an expired token.
type AccessTokenVerifier interface {
	Verify(token string, now time.Time) (AccessClaims, error)
}

// Policy is the tunable part of authentication.
type Policy struct {
	Lockout domain.LockoutPolicy
	Session domain.SessionPolicy
	// ResetTTL is how long a password reset token can be redeemed.
	ResetTTL time.Duration
}

// Tokens is what a client holds for a session.
type Tokens struct {
	AccessToken      string
	AccessExpiresAt  time.Time
	RefreshToken     string
	RefreshExpiresAt time.Time
	// PasswordChangeRequired tells the client that the access token is good
	// for one thing only: choosing a new password.
	PasswordChangeRequired bool
}

// Names of audited actions and of the records they are about.
const (
	actionLoginSucceeded    = "auth.login_succeeded"
	actionLoginFailed       = "auth.login_failed"
	actionRefreshReused     = "auth.refresh_token_reused"
	actionLogout            = "auth.logout"
	actionLogoutAll         = "auth.logout_all"
	actionPasswordChanged   = "auth.password_changed"
	actionPasswordRejected  = "auth.password_change_rejected"
	actionResetRequested    = "auth.password_reset_requested"
	actionPasswordReset     = "auth.password_reset"
	actionUserCreated       = "user.created"
	actionUserUpdated       = "user.updated"
	actionUserPhotoChanged  = "user.photo_changed"
	actionUserPhotoRemoved  = "user.photo_removed"
	actionUserDisabled      = "user.disabled"
	actionUserEnabled       = "user.enabled"
	actionUserPasswordReset = "user.password_reset"
	actionSSOChanged        = "company.sso_changed"
	actionSSOLinked         = "auth.sso_linked"
	actionRoleUnassigned    = "role.unassigned"
	actionRoleCreated       = "role.created"
	actionRoleUpdated       = "role.updated"
	actionRolePermsChanged  = "role.permissions_changed"
	actionRoleDeleted       = "role.deleted"
	actionRoleAssigned      = "role.assigned"
	actionDefaultRolesAdded = "role.defaults_created"

	entityUser    = "user"
	entitySession = "session"
	entityRole    = "role"
)

var errNoTenant = errors.New("identity: the request is not bound to a tenant")

// currentTenant returns the tenant the request was resolved to. Every
// identity route sits behind tenant resolution, so its absence is a wiring
// bug, not something a client can cause.
func currentTenant(ctx context.Context) (tenantctx.Tenant, error) {
	tenant, ok := tenantctx.From(ctx)
	if !ok {
		return tenantctx.Tenant{}, errNoTenant
	}
	return tenant, nil
}

// currentPrincipal returns the authenticated user of the request.
func currentPrincipal(ctx context.Context) (authz.Principal, error) {
	principal, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, domain.ErrInvalidAccessToken
	}
	return principal, nil
}

// newID returns a UUIDv7: time-ordered, so it indexes well and lists in
// creation order.
func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate id: %w", err)
	}
	return id, nil
}

func newRefreshToken(sessionID uuid.UUID) (domain.RefreshToken, error) {
	token := domain.RefreshToken{SessionID: sessionID}
	if _, err := rand.Read(token.Secret[:]); err != nil {
		return domain.RefreshToken{}, fmt.Errorf("generate refresh token: %w", err)
	}
	return token, nil
}

func newResetToken() (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("generate reset token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(secret), nil
}

// temporaryPasswordAlphabet leaves out the characters people confuse when a
// password is read aloud or copied by hand: 0/O, 1/l/I.
const (
	temporaryPasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	temporaryPasswordLength   = 16
)

// newTemporaryPassword returns a random password for an account someone else
// creates. It carries about 93 bits of entropy and has to be replaced at the
// first sign-in.
func newTemporaryPassword() (string, error) {
	size := big.NewInt(int64(len(temporaryPasswordAlphabet)))
	password := make([]byte, temporaryPasswordLength)
	for i := range password {
		n, err := rand.Int(rand.Reader, size)
		if err != nil {
			return "", fmt.Errorf("generate temporary password: %w", err)
		}
		password[i] = temporaryPasswordAlphabet[n.Int64()]
	}
	return string(password), nil
}
