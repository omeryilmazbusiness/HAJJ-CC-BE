package authz

import (
	"context"
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Unranked is the level of a principal that holds no role. Levels grow
// downwards: 0 is the most senior, so Unranked is junior to every role.
const Unranked = math.MaxInt32

// Grant is one role a principal holds, and where it holds it. A permission
// is never held in general: it is held on a node of the organization, and
// reaches that node and everything below it.
type Grant struct {
	RoleID      uuid.UUID
	Level       int
	FullAccess  bool
	Permissions []Permission
	// Kind is the kind of node the role is held on.
	Kind scope.Kind
	// Path locates the node; it is the zero Path for company-wide and for
	// contractor roles.
	Path scope.Path
}

// Reach is the part of the organization the grant applies to. A grant whose
// kind and path disagree reaches nothing: bad data must never widen access.
func (g Grant) Reach() scope.Set {
	switch {
	case g.Kind == scope.Company && g.Path == (scope.Path{}):
		return scope.All()
	case g.Kind.InTree() && g.Path.Kind() == g.Kind:
		return scope.Of(g.Path)
	}
	return scope.Set{}
}

func (g Grant) holds(perm Permission) bool {
	return g.FullAccess || slices.Contains(g.Permissions, perm)
}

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
	// Grants are the roles behind Level, FullAccess and Granted, each with
	// the place it is held on.
	Grants []Grant
}

// NewPrincipal returns a principal holding the given grants. Level,
// FullAccess and Granted are derived from them, so the three views of the
// same roles cannot disagree.
func NewPrincipal(userID, tenantID, sessionID uuid.UUID, grants []Grant) Principal {
	p := Principal{UserID: userID, TenantID: tenantID, SessionID: sessionID, Level: Unranked, Grants: grants}
	for _, g := range grants {
		p.Level = min(p.Level, g.Level)
		p.FullAccess = p.FullAccess || g.FullAccess
		p.Granted = append(p.Granted, g.Permissions...)
	}
	slices.Sort(p.Granted)
	p.Granted = slices.Compact(p.Granted)
	return p
}

// Can reports whether the principal holds perm anywhere. It decides whether
// a request may be made at all; whether it may touch a particular record is
// CanIn's question.
func (p Principal) Can(perm Permission) bool {
	return p.FullAccess || slices.Contains(p.Granted, perm)
}

// Scope is everything the principal has a role on: what it may see.
func (p Principal) Scope() scope.Set {
	var set scope.Set
	for _, g := range p.Grants {
		set = set.Union(g.Reach())
	}
	return set
}

// ScopeFor is the part of the organization in which the principal holds
// perm: the records it may use the permission on.
func (p Principal) ScopeFor(perm Permission) scope.Set {
	var set scope.Set
	for _, g := range p.Grants {
		if g.holds(perm) {
			set = set.Union(g.Reach())
		}
	}
	return set
}

// CanIn reports whether the principal holds perm on the record at path.
func (p Principal) CanIn(perm Permission, path scope.Path) bool {
	return p.ScopeFor(perm).Covers(path)
}

// Authority describes how senior a principal is at one place.
type Authority struct {
	// Level is the level of the most senior role that applies there.
	Level int
	// FullAccess is set when the administrator role applies there.
	FullAccess bool
}

// Outranks reports whether the authority is strictly senior to a role of
// the given level. The administrator role outranks everything, itself
// included: administrators manage each other.
func (a Authority) Outranks(level int) bool { return a.FullAccess || a.Level < level }

// AuthorityIn returns the principal's seniority at path, counting only the
// roles that hold perm there. ok is false when no such role reaches path.
//
// Seniority is local: a region supervisor who is also an amir elsewhere is
// a supervisor in the region and an amir in the tent, nowhere both.
func (p Principal) AuthorityIn(perm Permission, path scope.Path) (a Authority, ok bool) {
	a.Level = Unranked
	for _, g := range p.Grants {
		if !g.holds(perm) || !g.Reach().Covers(path) {
			continue
		}
		ok = true
		a.Level = min(a.Level, g.Level)
		a.FullAccess = a.FullAccess || g.FullAccess
	}
	return a, ok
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
