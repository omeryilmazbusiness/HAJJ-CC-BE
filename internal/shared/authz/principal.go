package authz

import (
	"context"
	"math"
	"slices"

	"github.com/google/uuid"
)

// Unranked is the level of a principal that holds no role. Levels grow
// downwards: 0 is the most senior, so Unranked is junior to every role.
const Unranked = math.MaxInt32

// Principal is the authenticated user of a request, as resolved on the server
// for this request. Nothing in it is taken from the client on trust.
type Principal struct {
	UserID    uuid.UUID
	TenantID  uuid.UUID
	SessionID uuid.UUID
	// ScopeVersion changes whenever the user's roles or scope change.
	ScopeVersion int64
	// Level is the level of the user's most senior role, or Unranked.
	Level int
	// FullAccess is set for holders of the tenant's administrator role, which
	// grants every permission in the catalog, including future ones.
	FullAccess bool
	// PasswordChangeRequired limits the principal to changing its password.
	PasswordChangeRequired bool
	// Granted lists the permissions the user's roles name explicitly.
	Granted []Permission
}

// Can reports whether the principal holds perm.
func (p Principal) Can(perm Permission) bool {
	return p.FullAccess || slices.Contains(p.Granted, perm)
}

// Permissions returns the effective permissions, sorted.
func (p Principal) Permissions() []Permission {
	var perms []Permission
	if p.FullAccess {
		for _, info := range catalog {
			perms = append(perms, info.Code)
		}
	} else {
		perms = slices.Clone(p.Granted)
	}
	slices.Sort(perms)
	return slices.Compact(perms)
}

type key struct{}

func With(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, key{}, p)
}

// From returns the principal of the current request. ok is false when the
// request did not pass through authentication.
func From(ctx context.Context) (p Principal, ok bool) {
	p, ok = ctx.Value(key{}).(Principal)
	return p, ok
}
