package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ScopeDirectory tells where an organization node is. The tree belongs to
// another module; identity only needs to turn the id a client names into
// the path a role is held on.
type ScopeDirectory interface {
	// Locate returns the path of the node of the given kind, or
	// domain.ErrScopeNotFound. It runs inside the caller's transaction.
	Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error)
}

type (
	staffStore interface {
		// Insert stores a new user, or returns domain.ErrIdentifierTaken.
		Insert(ctx context.Context, u *domain.User) error
		// FindByID returns the user, or domain.ErrUserNotFound.
		FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
		// LockByID is FindByID holding the user against concurrent changes
		// until the transaction ends.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.User, error)
		// Update persists the account state: status, password, lock.
		Update(ctx context.Context, u *domain.User) error
		// UpdateProfile persists the name and the identifiers, or returns
		// domain.ErrIdentifierTaken.
		UpdateProfile(ctx context.Context, u *domain.User) error
		// UpdatePhoto persists where the photo stands.
		UpdatePhoto(ctx context.Context, u *domain.User) error
		// BumpScopeVersion makes the user's access tokens stale, so that a
		// change to what they may reach takes effect at their next request.
		BumpScopeVersion(ctx context.Context, userID uuid.UUID) error
		// ListGrants returns the roles of the given users, grouped by user,
		// most senior first.
		ListGrants(ctx context.Context, userIDs ...uuid.UUID) ([]RoleGrant, error)
		// List returns up to Limit users with an id greater than After, in
		// id order.
		List(ctx context.Context, f UserFilter) ([]*domain.User, error)
	}
	assignmentStore interface {
		// LockByID loads the role and holds it until the transaction ends:
		// what a role grants must not change while it is being handed out.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Role, error)
		// Assign stores the assignment. It returns domain.ErrScopeNotFound
		// when the node it is held on has gone.
		Assign(ctx context.Context, a domain.RoleAssignment) error
		Unassign(ctx context.Context, assignmentID uuid.UUID) error
		// LockAdministrators serialises every change that could leave the
		// tenant without an administrator.
		LockAdministrators(ctx context.Context) error
		// CountActiveAdministrators counts the users, other than except,
		// who hold the administrator role and are not disabled.
		CountActiveAdministrators(ctx context.Context, except uuid.UUID) (int, error)
	}
	sessionEnder interface {
		RevokeAllForUser(ctx context.Context, userID, except uuid.UUID, reason domain.RevokeReason, now time.Time) error
	}
	resetCanceller interface {
		DeleteForUser(ctx context.Context, userID uuid.UUID) error
	}
	accountUnlinker interface {
		// Unlink forgets which company account the user signs in with.
		Unlink(ctx context.Context, userID uuid.UUID) error
	}
)

// UserFilter narrows the list of users. Visible is set by the use case from
// the caller; the rest is what the caller asked for, the zero value meaning
// "any".
type UserFilter struct {
	// Visible is the part of the organization the caller staffs. A user is
	// listed if they hold a role inside it.
	Visible scope.Set
	// Search matches part of the name, e-mail address or phone number.
	Search string
	Status domain.UserStatus
	RoleID uuid.UUID
	// ScopeID keeps the users who hold a role on that node or below it.
	ScopeID uuid.UUID
	After   uuid.UUID
	Limit   int
}

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
	// maxAssignmentsPerRequest bounds the work of creating one user.
	maxAssignmentsPerRequest = 50
)

// UserDetails is a user as one caller may see them.
type UserDetails struct {
	User domain.UserSnapshot
	// Roles are the roles the user holds inside the part of the
	// organization the caller staffs. The user may hold others.
	Roles []RoleGrant
	// Manageable says whether the caller may change the account itself.
	Manageable bool
}

// AssignmentInput names a role and where it is to be held.
type AssignmentInput struct {
	RoleID uuid.UUID
	// ScopeID is the node of the kind the role is held on; uuid.Nil for a
	// company-wide role.
	ScopeID uuid.UUID
}

// StaffDeps are the ports the user-management use cases share.
type StaffDeps struct {
	Tx        Transactor
	Users     staffStore
	Roles     assignmentStore
	Sessions  sessionEnder
	Resets    resetCanceller
	Links     accountUnlinker
	Directory ScopeDirectory
	Hasher    PasswordHasher
	Log       audit.Recorder
	Now       func() time.Time
}

type staff struct{ StaffDeps }

func newStaff(deps StaffDeps) (staff, error) {
	if deps.Tx == nil || deps.Users == nil || deps.Roles == nil || deps.Sessions == nil || deps.Resets == nil || deps.Links == nil ||
		deps.Directory == nil || deps.Hasher == nil || deps.Log == nil || deps.Now == nil {
		return staff{}, errors.New("identity: user management needs every one of its ports")
	}
	return staff{deps}, nil
}

// Staff bundles the user-management use cases, which share their ports.
type Staff struct {
	Create        *CreateUser
	Update        *UpdateUser
	Assign        *AssignRole
	Unassign      *UnassignRole
	SetStatus     *SetUserStatus
	ResetPassword *ResetUserPassword
	Queries       *UserQueries
}

// NewStaff wires the user-management use cases.
func NewStaff(deps StaffDeps) (*Staff, error) {
	s, err := newStaff(deps)
	if err != nil {
		return nil, err
	}
	return &Staff{
		Create: &CreateUser{s}, Update: &UpdateUser{s}, Assign: &AssignRole{s}, Unassign: &UnassignRole{s},
		SetStatus: &SetUserStatus{s}, ResetPassword: &ResetUserPassword{s}, Queries: &UserQueries{s},
	}, nil
}

// place resolves an assignment request to the role and the path it is to be
// held on, and checks that actor may make it.
func (s staff) place(ctx context.Context, actor authz.Principal, in AssignmentInput) (*domain.Role, scope.Path, error) {
	invalid := func(field, problem string) (*domain.Role, scope.Path, error) {
		return nil, scope.Path{}, domain.ErrAssignmentInvalid.WithFields(map[string]string{field: problem})
	}
	role, err := s.Roles.LockByID(ctx, in.RoleID)
	if errors.Is(err, domain.ErrRoleNotFound) {
		return invalid("role_id", "no such role")
	}
	if err != nil {
		return nil, scope.Path{}, err
	}

	var path scope.Path
	switch kind := role.ScopeType(); {
	case kind == scope.Company:
		if in.ScopeID != uuid.Nil {
			return invalid("scope_id", "must be empty: the role is held on the whole company")
		}
	case kind.InTree():
		noSuchNode := "must name a " + string(kind) + ": that is what the role is held on"
		if in.ScopeID == uuid.Nil {
			return invalid("scope_id", noSuchNode)
		}
		path, err = s.Directory.Locate(ctx, kind, in.ScopeID)
		// A node the actor cannot see does not exist for them: the answer
		// must not tell whether an id from elsewhere is real.
		if errors.Is(err, domain.ErrScopeNotFound) || (err == nil && !actor.Scope().Touches(path)) {
			return invalid("scope_id", noSuchNode)
		}
		if err != nil {
			return nil, scope.Path{}, err
		}
	default:
		return invalid("role_id", "roles held on a "+string(kind)+" cannot be assigned yet")
	}

	if err := domain.EnsureAssignable(actor, role, path); err != nil {
		return nil, scope.Path{}, err
	}
	return role, path, nil
}

// grant stores the assignment and records it.
func (s staff) grant(ctx context.Context, actor authz.Principal, userID uuid.UUID, role *domain.Role, path scope.Path, now time.Time) (RoleGrant, error) {
	id, err := newID()
	if err != nil {
		return RoleGrant{}, err
	}
	snap := role.Snapshot()
	err = s.Roles.Assign(ctx, domain.RoleAssignment{
		ID: id, TenantID: actor.TenantID, UserID: userID, RoleID: snap.ID, ScopeID: path.NodeID(), Path: path,
		CreatedAt: now, CreatedBy: actor.UserID,
	})
	if errors.Is(err, domain.ErrScopeNotFound) {
		return RoleGrant{}, domain.ErrAssignmentInvalid.WithFields(map[string]string{"scope_id": "no longer exists"})
	}
	if err != nil {
		return RoleGrant{}, err
	}
	err = s.Log.Record(ctx, audit.Entry{
		At: now, Actor: audit.User(actor.UserID), Action: actionRoleAssigned,
		EntityType: entityUser, EntityID: userID,
		Details: map[string]any{"assignment_id": id, "role_id": snap.ID, "role_name": snap.Name, "scope_type": string(snap.ScopeType), "scope_id": nullableID(path.NodeID())},
	})
	if err != nil {
		return RoleGrant{}, err
	}
	return RoleGrant{
		AssignmentID: id, UserID: userID, RoleID: snap.ID, RoleName: snap.Name, Level: snap.Level,
		FullAccess: snap.FullAccess, ScopeType: snap.ScopeType, ScopeID: path.NodeID(), Path: path, CreatedAt: now,
	}, nil
}

// subject loads the user an action is about, locked, together with the
// roles they hold. A user outside the part of the organization the actor
// staffs does not exist for the actor.
func (s staff) subject(ctx context.Context, actor authz.Principal, userID uuid.UUID) (*domain.User, []RoleGrant, error) {
	user, err := s.Users.LockByID(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	held, err := s.Users.ListGrants(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	if !domain.VisibleTo(actor, held) {
		return nil, nil, domain.ErrUserNotFound
	}
	return user, held, nil
}

// ensureAnotherAdministrator refuses to take the last active administrator
// away from the tenant. Every path that could do so takes the same lock
// first, so two administrators cannot remove each other at once.
func (s staff) ensureAnotherAdministrator(ctx context.Context, userID uuid.UUID) error {
	if err := s.Roles.LockAdministrators(ctx); err != nil {
		return err
	}
	others, err := s.Roles.CountActiveAdministrators(ctx, userID)
	if err != nil {
		return err
	}
	if others == 0 {
		return domain.ErrLastAdmin
	}
	return nil
}

func details(actor authz.Principal, user *domain.User, held []RoleGrant) UserDetails {
	return UserDetails{
		User:       user.Snapshot(),
		Roles:      domain.VisibleRoles(actor, held),
		Manageable: domain.EnsureManageable(actor, user.ID(), held) == nil,
	}
}

func userRecord(user *domain.User) map[string]any {
	s := user.Snapshot()
	return map[string]any{"email": s.Email, "phone": s.Phone, "full_name": s.FullName, "status": s.Status}
}

func nullableID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

// --- creating a user ---------------------------------------------------------

// CreateUser creates an account for someone below the caller, with the
// roles they are to hold. This is how a company staffs itself, level by
// level: the caller can only give what they hold, where they hold it.
type CreateUser struct{ staff }

// CreateUserCommand is the input for creating a user.
type CreateUserCommand struct {
	FullName    string
	Email       string
	Phone       string
	Assignments []AssignmentInput
}

// NewUser is a created account and the password to hand to its user.
type NewUser struct {
	UserDetails
	// TemporaryPassword is shown once and must be replaced at first sign-in.
	TemporaryPassword string
}

func (uc *CreateUser) Execute(ctx context.Context, cmd CreateUserCommand) (NewUser, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return NewUser{}, err
	}
	// A user without a role could do nothing and would be invisible to
	// everyone who does not staff the whole company.
	if n := len(cmd.Assignments); n == 0 || n > maxAssignmentsPerRequest {
		return NewUser{}, domain.ErrUserInvalid.WithFields(map[string]string{
			"assignments": fmt.Sprintf("must contain between 1 and %d role assignments", maxAssignmentsPerRequest),
		})
	}
	userID, err := newID()
	if err != nil {
		return NewUser{}, err
	}
	password, err := newTemporaryPassword()
	if err != nil {
		return NewUser{}, err
	}
	hash, err := uc.Hasher.Hash(password)
	if err != nil {
		return NewUser{}, fmt.Errorf("hash temporary password: %w", err)
	}
	now := uc.Now()
	user, err := domain.NewUser(domain.NewUserParams{
		ID: userID, TenantID: actor.TenantID, Email: cmd.Email, Phone: cmd.Phone, FullName: cmd.FullName,
		PasswordHash: hash, Now: now,
	})
	if err != nil {
		return NewUser{}, err
	}

	var held []RoleGrant
	// One transaction: the rules are checked against the same state the
	// user and the assignments are stored in, and a refused assignment
	// leaves no user behind.
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		type placement struct {
			role *domain.Role
			path scope.Path
		}
		placements := make([]placement, 0, len(cmd.Assignments))
		for i, in := range cmd.Assignments {
			role, path, err := uc.place(ctx, actor, in)
			if err != nil {
				return under(fmt.Sprintf("assignments[%d]", i), err)
			}
			if slicesContain(placements, func(p placement) bool { return p.role.ID() == role.ID() && p.path == path }) {
				return domain.ErrUserInvalid.WithFields(map[string]string{
					fmt.Sprintf("assignments[%d]", i): "repeats an earlier assignment",
				})
			}
			placements = append(placements, placement{role, path})
		}
		if err := uc.Users.Insert(ctx, user); err != nil {
			return err
		}
		err := uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionUserCreated,
			EntityType: entityUser, EntityID: userID, After: userRecord(user),
		})
		if err != nil {
			return err
		}
		for _, p := range placements {
			grant, err := uc.grant(ctx, actor, userID, p.role, p.path, now)
			if err != nil {
				return err
			}
			held = append(held, grant)
		}
		return nil
	})
	if err != nil {
		return NewUser{}, err
	}
	return NewUser{UserDetails: details(actor, user, held), TemporaryPassword: password}, nil
}

func slicesContain[T any](items []T, match func(T) bool) bool {
	for _, item := range items {
		if match(item) {
			return true
		}
	}
	return false
}

// --- changing a user -----------------------------------------------------------

// UpdateUser changes a user's name and identifiers.
type UpdateUser struct{ staff }

func (uc *UpdateUser) Execute(ctx context.Context, userID uuid.UUID, profile domain.Profile) (UserDetails, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return UserDetails{}, err
	}
	var out UserDetails
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, held, err := uc.subject(ctx, actor, userID)
		if err != nil {
			return err
		}
		if err := domain.EnsureManageable(actor, userID, held); err != nil {
			return err
		}
		now := uc.Now()
		before, oldEmail := userRecord(user), user.Email()
		if err := user.UpdateProfile(profile, now); err != nil {
			return err
		}
		if err := uc.Users.UpdateProfile(ctx, user); err != nil {
			return err
		}
		if user.Email() != oldEmail {
			// Whoever holds the old address must not get in any more, with a
			// link sent there or with the company account behind it.
			if err := uc.Resets.DeleteForUser(ctx, userID); err != nil {
				return err
			}
			if err := uc.Links.Unlink(ctx, userID); err != nil {
				return err
			}
		}
		out = details(actor, user, held)
		return uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionUserUpdated,
			EntityType: entityUser, EntityID: userID, Before: before, After: userRecord(user),
		})
	})
	return out, err
}

// SetUserStatus disables and enables accounts. Users are never deleted:
// their tasks, reports and audit entries keep pointing at them.
type SetUserStatus struct{ staff }

// Disable ends every session of the user and refuses new sign-ins.
func (uc *SetUserStatus) Disable(ctx context.Context, userID uuid.UUID) (UserDetails, error) {
	return uc.execute(ctx, userID, true)
}

// Enable lets a disabled user sign in again.
func (uc *SetUserStatus) Enable(ctx context.Context, userID uuid.UUID) (UserDetails, error) {
	return uc.execute(ctx, userID, false)
}

func (uc *SetUserStatus) execute(ctx context.Context, userID uuid.UUID, disable bool) (UserDetails, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return UserDetails{}, err
	}
	var out UserDetails
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, held, err := uc.subject(ctx, actor, userID)
		if err != nil {
			return err
		}
		if err := domain.EnsureManageable(actor, userID, held); err != nil {
			return err
		}
		now := uc.Now()
		before := userRecord(user)
		action := actionUserEnabled
		changed := false
		if disable {
			action = actionUserDisabled
			if changed = user.Disable(now); changed && domain.HoldsFullAccess(held) {
				if err := uc.ensureAnotherAdministrator(ctx, userID); err != nil {
					return err
				}
			}
		} else {
			changed = user.Enable(now)
		}
		out = details(actor, user, held)
		if !changed {
			return nil // already so: nothing to store, nothing to record
		}
		if err := uc.Users.Update(ctx, user); err != nil {
			return err
		}
		if disable {
			if err := uc.Sessions.RevokeAllForUser(ctx, userID, uuid.Nil, domain.RevokedUserDisabled, now); err != nil {
				return err
			}
		}
		return uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: action,
			EntityType: entityUser, EntityID: userID, Before: before, After: userRecord(user),
		})
	})
	return out, err
}

// ResetUserPassword gives a user a new temporary password. It is the way
// back in for someone who forgot theirs, in a company that has no
// self-service reset: the person asks whoever manages them.
type ResetUserPassword struct{ staff }

// Execute returns the temporary password, which is shown once. Every
// session of the user ends.
func (uc *ResetUserPassword) Execute(ctx context.Context, userID uuid.UUID) (string, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return "", err
	}
	password, err := newTemporaryPassword()
	if err != nil {
		return "", err
	}
	hash, err := uc.Hasher.Hash(password)
	if err != nil {
		return "", fmt.Errorf("hash temporary password: %w", err)
	}
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, held, err := uc.subject(ctx, actor, userID)
		if err != nil {
			return err
		}
		if err := domain.EnsureManageable(actor, userID, held); err != nil {
			return err
		}
		now := uc.Now()
		user.SetTemporaryPassword(hash, now)
		if err := uc.Users.Update(ctx, user); err != nil {
			return err
		}
		if err := uc.Sessions.RevokeAllForUser(ctx, userID, uuid.Nil, domain.RevokedPasswordReset, now); err != nil {
			return err
		}
		// A reset link requested earlier must not outlive this reset.
		if err := uc.Resets.DeleteForUser(ctx, userID); err != nil {
			return err
		}
		// It is also the way back in for somebody whose company account was
		// made anew: the next sign-in links it.
		if err := uc.Links.Unlink(ctx, userID); err != nil {
			return err
		}
		return uc.Log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionUserPasswordReset,
			EntityType: entityUser, EntityID: userID,
		})
	})
	if err != nil {
		return "", err
	}
	return password, nil
}

// --- assignments ---------------------------------------------------------------

// AssignRole gives an existing user one more role.
type AssignRole struct{ staff }

func (uc *AssignRole) Execute(ctx context.Context, userID uuid.UUID, in AssignmentInput) (RoleGrant, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return RoleGrant{}, err
	}
	if actor.UserID == userID {
		return RoleGrant{}, domain.ErrCannotManageSelf
	}
	var grant RoleGrant
	err = uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		_, held, err := uc.subject(ctx, actor, userID)
		if err != nil {
			return err
		}
		role, path, err := uc.place(ctx, actor, in)
		if err != nil {
			return err
		}
		for _, h := range held {
			if h.RoleID == role.ID() && h.Path == path && h.ScopeID == path.NodeID() {
				return domain.ErrAssignmentExists
			}
		}
		if grant, err = uc.grant(ctx, actor, userID, role, path, uc.Now()); err != nil {
			return err
		}
		// What the user may reach has changed: their tokens must not keep
		// saying otherwise.
		return uc.Users.BumpScopeVersion(ctx, userID)
	})
	return grant, err
}

// UnassignRole takes one role assignment away from a user.
type UnassignRole struct{ staff }

func (uc *UnassignRole) Execute(ctx context.Context, userID, assignmentID uuid.UUID) error {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	if actor.UserID == userID {
		return domain.ErrCannotManageSelf
	}
	return uc.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, held, err := uc.subject(ctx, actor, userID)
		if err != nil {
			return err
		}
		// Only what the actor can see can be taken away; the rest is not
		// there for them.
		var target *RoleGrant
		for _, h := range domain.VisibleRoles(actor, held) {
			if h.AssignmentID == assignmentID {
				target = &h
				break
			}
		}
		if target == nil {
			return domain.ErrAssignmentNotFound
		}
		if err := domain.EnsureRevocable(actor, *target); err != nil {
			return err
		}
		if target.FullAccess && user.Status() != domain.UserDisabled {
			if err := uc.ensureAnotherAdministrator(ctx, userID); err != nil {
				return err
			}
		}
		if err := uc.Roles.Unassign(ctx, assignmentID); err != nil {
			return err
		}
		if err := uc.Users.BumpScopeVersion(ctx, userID); err != nil {
			return err
		}
		return uc.Log.Record(ctx, audit.Entry{
			At: uc.Now(), Actor: audit.User(actor.UserID), Action: actionRoleUnassigned,
			EntityType: entityUser, EntityID: userID,
			Details: map[string]any{
				"assignment_id": assignmentID, "role_id": target.RoleID, "role_name": target.RoleName,
				"scope_type": string(target.ScopeType), "scope_id": nullableID(target.ScopeID),
			},
		})
	})
}

// --- reading users ---------------------------------------------------------------

// UserQueries is the read side of user management. Both queries only ever
// return users who hold a role inside the part of the organization the
// caller staffs.
type UserQueries struct{ staff }

func (q *UserQueries) Get(ctx context.Context, userID uuid.UUID) (UserDetails, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return UserDetails{}, err
	}
	var out UserDetails
	err = q.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		user, err := q.Users.FindByID(ctx, userID)
		if err != nil {
			return err
		}
		held, err := q.Users.ListGrants(ctx, userID)
		if err != nil {
			return err
		}
		if !domain.VisibleTo(actor, held) {
			return domain.ErrUserNotFound
		}
		out = details(actor, user, held)
		return nil
	})
	return out, err
}

// ListUsersQuery selects one page of users; zero values mean "any".
type ListUsersQuery struct {
	Search  string
	Status  domain.UserStatus
	RoleID  uuid.UUID
	ScopeID uuid.UUID
	// After is the cursor returned by the previous page; uuid.Nil for the first.
	After uuid.UUID
	// Limit is clamped to 1..MaxPageSize; zero means DefaultPageSize.
	Limit int
}

// UserPage is one page of users in creation order.
type UserPage struct {
	Items []UserDetails
	// Next is the cursor for the following page, or uuid.Nil on the last page.
	Next uuid.UUID
}

func (q *UserQueries) List(ctx context.Context, in ListUsersQuery) (UserPage, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return UserPage{}, err
	}
	limit := in.Limit
	switch {
	case limit <= 0:
		limit = DefaultPageSize
	case limit > MaxPageSize:
		limit = MaxPageSize
	}
	var page UserPage
	err = q.Tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		// One extra row tells us whether another page exists without a COUNT.
		users, err := q.Users.List(ctx, UserFilter{
			Visible: domain.StaffingScope(actor), Search: in.Search, Status: in.Status, RoleID: in.RoleID,
			ScopeID: in.ScopeID, After: in.After, Limit: limit + 1,
		})
		if err != nil {
			return err
		}
		if len(users) > limit {
			users = users[:limit]
			page.Next = users[limit-1].ID()
		}
		ids := make([]uuid.UUID, len(users))
		for i, user := range users {
			ids[i] = user.ID()
		}
		grants, err := q.Users.ListGrants(ctx, ids...)
		if err != nil {
			return err
		}
		held := map[uuid.UUID][]RoleGrant{}
		for _, g := range grants {
			held[g.UserID] = append(held[g.UserID], g)
		}
		page.Items = make([]UserDetails, 0, len(users))
		for _, user := range users {
			page.Items = append(page.Items, details(actor, user, held[user.ID()]))
		}
		return nil
	})
	return page, err
}
