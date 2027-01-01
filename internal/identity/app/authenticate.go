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
	// Grants are the roles the user holds, each with the place it is held
	// on. Everything the principal may do, and where, follows from them.
	Grants []authz.Grant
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
	principal := authz.NewPrincipal(claims.UserID, claims.TenantID, claims.SessionID, state.Grants)
	principal.ScopeVersion = state.ScopeVersion
	principal.PasswordChangeRequired = state.MustChangePassword
	return principal, nil
}

// RoleGrant is one role a user holds, and where.
type RoleGrant = domain.HeldRole

// Profile is what a signed-in user may know about themselves.
type Profile struct {
	User        domain.UserSnapshot
	Roles       []RoleGrant
	Permissions []authz.Permission
}

type profileStore interface {
	FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
	// ListGrants returns the roles of the given users, grouped by user,
	// most senior first.
	ListGrants(ctx context.Context, userIDs ...uuid.UUID) ([]RoleGrant, error)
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

// Superior is somebody above a user in the line that the issues of the field go
// up, with the role and the place that make them so.
type Superior struct {
	User domain.UserSnapshot
	Role RoleGrant
}

// Nearest keeps those of the level next above, out of all the superiors of
// somebody, the nearest first.
func Nearest(superiors []Superior) []uuid.UUID {
	var ids []uuid.UUID
	for _, s := range superiors {
		if s.Role.Level == superiors[0].Role.Level {
			ids = append(ids, s.User.ID)
		}
	}
	return ids
}

type superiorStore interface {
	// ListSuperiors returns the active users who manage the issues of a place
	// around one of the user's own and are more senior there, the nearest first.
	ListSuperiors(ctx context.Context, userID uuid.UUID) ([]Superior, error)
}

// GetSuperiors serves GET /me/superiors: whom to call. The people below are
// listed by the user management; the ones above are not visible there.
type GetSuperiors struct {
	tx    Transactor
	users superiorStore
}

func NewGetSuperiors(tx Transactor, users superiorStore) *GetSuperiors {
	return &GetSuperiors{tx: tx, users: users}
}

func (uc *GetSuperiors) Execute(ctx context.Context) ([]Superior, error) {
	principal, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var found []Superior
	err = uc.tx.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) error {
		found, err = uc.users.ListSuperiors(ctx, principal.UserID)
		return err
	})
	return found, err
}
