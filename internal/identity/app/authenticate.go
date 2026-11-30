package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// PrincipalState is the server's current knowledge about a token's bearer.
type PrincipalState struct {
	Status             domain.UserStatus
	ScopeVersion       int64
	MustChangePassword bool
	// SessionActive is false once the token's session was revoked or expired.
	SessionActive bool
	// Level is the level of the most senior role held, or authz.Unranked.
	Level       int
	FullAccess  bool
	Permissions []authz.Permission
}

type principalLoader interface {
	// LoadPrincipal reads the user, the session and the user's permissions
	// in one go. It returns domain.ErrUserNotFound.
	LoadPrincipal(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) (PrincipalState, error)
}

// Authenticate turns an access token into the principal of a request.
//
// The token only proves who is asking. Whether the account still exists, the
// session is still alive and what the user may do is read from the database
// on every request, so signing out, disabling an account and changing a role
// all take effect at once, not when the token expires.
type Authenticate struct {
	tx         Transactor
	tokens     AccessTokenVerifier
	principals principalLoader
	now        func() time.Time
}

func NewAuthenticate(tx Transactor, tokens AccessTokenVerifier, principals principalLoader, now func() time.Time) *Authenticate {
	return &Authenticate{tx: tx, tokens: tokens, principals: principals, now: now}
}

// Execute returns the principal, domain.ErrInvalidAccessToken, or
// domain.ErrTokenStale when the user's access changed since the token was
// issued.
func (uc *Authenticate) Execute(ctx context.Context, token string) (authz.Principal, error) {
	tenant, err := currentTenant(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	now := uc.now()
	claims, err := uc.tokens.Verify(token, now)
	// A token of another tenant is as good as no token: the tenant the
	// request addresses and the one the user belongs to must be the same.
	if err != nil || claims.TenantID != tenant.ID {
		return authz.Principal{}, domain.ErrInvalidAccessToken
	}

	var state PrincipalState
	err = uc.tx.WithinTenantTx(ctx, tenant.ID, func(ctx context.Context) error {
		state, err = uc.principals.LoadPrincipal(ctx, claims.UserID, claims.SessionID, now)
		return err
	})
	switch {
	case errors.Is(err, domain.ErrUserNotFound):
		return authz.Principal{}, domain.ErrInvalidAccessToken
	case err != nil:
		return authz.Principal{}, err
	case state.Status == domain.UserDisabled || !state.SessionActive:
		return authz.Principal{}, domain.ErrInvalidAccessToken
	case state.ScopeVersion != claims.ScopeVersion:
		return authz.Principal{}, domain.ErrTokenStale
	}
	return authz.Principal{
		UserID:                 claims.UserID,
		TenantID:               claims.TenantID,
		SessionID:              claims.SessionID,
		ScopeVersion:           state.ScopeVersion,
		Level:                  state.Level,
		FullAccess:             state.FullAccess,
		PasswordChangeRequired: state.MustChangePassword,
		Granted:                state.Permissions,
	}, nil
}

// RoleGrant is one role a user holds, and where.
type RoleGrant struct {
	RoleID    uuid.UUID
	RoleName  string
	Level     int
	ScopeType domain.ScopeType
	// ScopeID is the organization node the role is held on; uuid.Nil means
	// the whole company.
	ScopeID uuid.UUID
}

// Profile is what a signed-in user may know about themselves.
type Profile struct {
	User        domain.UserSnapshot
	Roles       []RoleGrant
	Permissions []authz.Permission
}

type profileStore interface {
	FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	// ListGrants returns the user's roles, most senior first.
	ListGrants(ctx context.Context, userID uuid.UUID) ([]RoleGrant, error)
}

// GetProfile serves GET /me.
type GetProfile struct {
	tx    Transactor
	users profileStore
}

func NewGetProfile(tx Transactor, users profileStore) *GetProfile {
	return &GetProfile{tx: tx, users: users}
}

func (uc *GetProfile) Execute(ctx context.Context) (Profile, error) {
	principal, err := currentPrincipal(ctx)
	if err != nil {
		return Profile{}, err
	}
	profile := Profile{Permissions: principal.Permissions()}
	err = uc.tx.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) error {
		user, err := uc.users.FindByID(ctx, principal.UserID)
		if err != nil {
			return err
		}
		profile.User = user.Snapshot()
		profile.Roles, err = uc.users.ListGrants(ctx, principal.UserID)
		return err
	})
	if err != nil {
		return Profile{}, err
	}
	return profile, nil
}
