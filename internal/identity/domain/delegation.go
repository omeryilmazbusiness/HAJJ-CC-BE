package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Delegation is how a company staffs itself: an administrator creates the
// managers, each manager the people below them. The rules here keep that
// from ever being a way up or sideways. Whoever creates or changes an
// account can only
//
//   - act inside the part of the organization they hold user.provision.child
//     in,
//   - give roles strictly junior to the role they hold there,
//   - give roles whose every permission they hold there themselves.
//
// "There" matters: all three are judged at the node the role is to be held
// on, not on the actor's best role anywhere.

// HeldRole is a role assignment as it is read back: the assignment together
// with what the role is.
type HeldRole struct {
	AssignmentID uuid.UUID
	UserID       uuid.UUID
	RoleID       uuid.UUID
	RoleName     string
	Level        int
	FullAccess   bool
	ScopeType    ScopeType
	// ScopeID is the node the role is held on; uuid.Nil means the whole
	// company.
	ScopeID uuid.UUID
	// Path locates the node; the zero Path for a company-wide role and for
	// a role held on something outside the tree.
	Path      scope.Path
	CreatedAt time.Time
}

// HeldOn reports whether path is a place the role can be held on: the whole
// company for a company role, a node of the role's kind otherwise.
func (r *Role) HeldOn(path scope.Path) bool {
	return path.Valid() && path.Kind() == r.scopeType
}

// EnsureAssignable refuses unless actor may give the role to someone on the
// node at path.
func EnsureAssignable(actor authz.Principal, role *Role, path scope.Path) error {
	if !role.HeldOn(path) {
		return ErrAssignmentInvalid.WithFields(map[string]string{
			"scope_id": "must name a " + string(role.scopeType) + ": that is what the role is held on",
		})
	}
	authority, ok := actor.AuthorityIn(authz.UserProvisionChild, path)
	if !ok {
		return scope.ErrOutOfScope
	}
	if !authority.Outranks(role.level) {
		return ErrRoleNotJunior
	}
	var missing []string
	for _, p := range role.permissions {
		if !actor.CanIn(p, path) {
			missing = append(missing, string(p))
		}
	}
	if len(missing) > 0 {
		return ErrPermissionNotHeld.WithFields(map[string]string{
			"role_id": "the role grants what you do not hold there: " + strings.Join(missing, ", "),
		})
	}
	return nil
}

// outranks reports whether actor is, at the place the role is held, senior
// to its holder and in charge of staffing.
func outranks(actor authz.Principal, held HeldRole) bool {
	authority, ok := actor.AuthorityIn(authz.UserProvisionChild, held.Path)
	return ok && authority.Outranks(held.Level)
}

// EnsureRevocable refuses unless actor may take the held role away.
func EnsureRevocable(actor authz.Principal, held HeldRole) error {
	if !outranks(actor, held) {
		return ErrUserNotManageable
	}
	return nil
}

// EnsureManageable refuses unless actor may change the account itself: its
// name and identifiers, its password, whether it may sign in. Those affect
// everything the user does, so actor must outrank the user everywhere the
// user holds a role. A user who holds nothing is only manageable by someone
// who staffs the whole company.
func EnsureManageable(actor authz.Principal, userID uuid.UUID, held []HeldRole) error {
	if actor.UserID == userID {
		return ErrCannotManageSelf
	}
	if len(held) == 0 {
		if _, ok := actor.AuthorityIn(authz.UserProvisionChild, scope.Path{}); !ok {
			return ErrUserNotManageable
		}
		return nil
	}
	for _, h := range held {
		if !outranks(actor, h) {
			return ErrUserNotManageable
		}
	}
	return nil
}

// StaffingScope is the part of the organization actor creates and manages
// users in.
func StaffingScope(actor authz.Principal) scope.Set {
	return actor.ScopeFor(authz.UserProvisionChild)
}

// VisibleRoles returns the held roles that lie inside the part of the
// organization actor staffs. What a user holds elsewhere is not actor's to
// know.
func VisibleRoles(actor authz.Principal, held []HeldRole) []HeldRole {
	staffing := StaffingScope(actor)
	var visible []HeldRole
	for _, h := range held {
		if staffing.Covers(h.Path) {
			visible = append(visible, h)
		}
	}
	return visible
}

// VisibleTo reports whether actor may know the user at all: the user holds
// a role somewhere actor staffs, or actor staffs the whole company.
func VisibleTo(actor authz.Principal, held []HeldRole) bool {
	return StaffingScope(actor).Unrestricted() || len(VisibleRoles(actor, held)) > 0
}

// HoldsFullAccess reports whether one of the held roles is the
// administrator role.
func HoldsFullAccess(held []HeldRole) bool {
	for _, h := range held {
		if h.FullAccess {
			return true
		}
	}
	return false
}
