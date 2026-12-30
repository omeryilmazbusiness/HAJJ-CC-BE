// Package identitytest provides in-memory stand-ins for the identity ports,
// for tests that need neither a database nor real password hashing.
//
// The store imitates the two properties of the real one that the use cases
// rely on: a transaction that fails leaves nothing behind, and a transaction
// sees only the rows of the tenant it is scoped to.
package identitytest

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
	scopes "github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ErrNoTenantScope is returned when a repository is used outside a tenant
// transaction, which the real repositories refuse as well.
var ErrNoTenantScope = errors.New("identitytest: no tenant-scoped transaction")

var errTenantScopeMismatch = errors.New("identitytest: nested transaction for another tenant")

// AuditRecord is a recorded audit entry with what the real recorder adds.
type AuditRecord struct {
	audit.Entry
	TenantID  uuid.UUID
	RequestID string
	ClientIP  string
}

type state struct {
	users       map[uuid.UUID]domain.UserSnapshot
	sessions    map[uuid.UUID]domain.SessionSnapshot
	resets      map[uuid.UUID]domain.PasswordResetSnapshot
	roles       map[uuid.UUID]domain.RoleSnapshot
	assignments []domain.RoleAssignment
	audit       []AuditRecord
	nodes       map[scopes.Path]bool
	unlinked    []uuid.UUID
}

func (s state) clone() state {
	return state{
		users:       maps.Clone(s.users),
		sessions:    maps.Clone(s.sessions),
		resets:      maps.Clone(s.resets),
		roles:       maps.Clone(s.roles),
		assignments: slices.Clone(s.assignments),
		audit:       slices.Clone(s.audit),
		nodes:       maps.Clone(s.nodes),
		unlinked:    slices.Clone(s.unlinked),
	}
}

// Store holds every identity table in memory.
type Store struct {
	mu sync.Mutex
	state
}

func NewStore() *Store {
	return &Store{state: state{
		users:    map[uuid.UUID]domain.UserSnapshot{},
		sessions: map[uuid.UUID]domain.SessionSnapshot{},
		resets:   map[uuid.UUID]domain.PasswordResetSnapshot{},
		roles:    map[uuid.UUID]domain.RoleSnapshot{},
		nodes:    map[scopes.Path]bool{},
	}}
}

type tenantKey struct{}

// WithinTenantTx runs fn scoped to a tenant and undoes everything fn stored
// if it fails. A nested call for the same tenant joins the outer one.
//
// Transactions are not isolated from each other: the tests that use this
// store run their requests one after another.
func (s *Store) WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error {
	if tenantID == uuid.Nil {
		return ErrNoTenantScope
	}
	if outer, ok := ctx.Value(tenantKey{}).(uuid.UUID); ok {
		if outer != tenantID {
			return errTenantScopeMismatch
		}
		return fn(ctx)
	}
	s.mu.Lock()
	before := s.state.clone()
	s.mu.Unlock()

	err := fn(context.WithValue(ctx, tenantKey{}, tenantID))
	if err != nil {
		s.mu.Lock()
		s.state = before
		s.mu.Unlock()
	}
	return err
}

func scope(ctx context.Context) (uuid.UUID, error) {
	tenantID, ok := ctx.Value(tenantKey{}).(uuid.UUID)
	if !ok {
		return uuid.Nil, ErrNoTenantScope
	}
	return tenantID, nil
}

func (s *Store) Users() *Users         { return &Users{s} }
func (s *Store) Sessions() *Sessions   { return &Sessions{s} }
func (s *Store) Resets() *Resets       { return &Resets{s} }
func (s *Store) Links() *Links         { return &Links{s} }
func (s *Store) Roles() *Roles         { return &Roles{s} }
func (s *Store) Audit() *Audit         { return &Audit{s} }
func (s *Store) Directory() *Directory { return &Directory{s} }

// --- users ------------------------------------------------------------------

// Users stands in for the users table.
type Users struct{ s *Store }

func (r *Users) Insert(ctx context.Context, u *domain.User) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := u.Snapshot()
	if snap.TenantID != tenantID {
		return errors.New("identitytest: row violates the tenant's row-level security")
	}
	for _, other := range r.s.users {
		if other.TenantID != tenantID {
			continue
		}
		if (snap.Email != "" && other.Email == snap.Email) || (snap.Phone != "" && other.Phone == snap.Phone) {
			return domain.ErrIdentifierTaken
		}
	}
	r.s.users[snap.ID] = snap
	return nil
}

func (r *Users) FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap, ok := r.s.users[id]
	if !ok || snap.TenantID != tenantID {
		return nil, domain.ErrUserNotFound
	}
	return domain.RehydrateUser(snap), nil
}

func (r *Users) LockByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	return r.FindByID(ctx, id)
}

func (r *Users) LockByIdentifier(ctx context.Context, id domain.Identifier) (*domain.User, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, snap := range r.s.users {
		if snap.TenantID != tenantID {
			continue
		}
		if (id.Email != "" && snap.Email == id.Email) || (id.Email == "" && id.Phone != "" && snap.Phone == id.Phone) {
			return domain.RehydrateUser(snap), nil
		}
	}
	return nil, domain.ErrUserNotFound
}

// Update persists what the real repository's Update persists: everything
// except the identifiers, the name, the photo and the scope version.
func (r *Users) Update(ctx context.Context, u *domain.User) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := u.Snapshot()
	stored, ok := r.s.users[snap.ID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrUserNotFound
	}
	snap.Email, snap.Phone, snap.FullName, snap.PhotoKey, snap.ScopeVersion = stored.Email, stored.Phone, stored.FullName, stored.PhotoKey, stored.ScopeVersion
	r.s.users[snap.ID] = snap
	return nil
}

// UpdatePhoto persists where the photo stands.
func (r *Users) UpdatePhoto(ctx context.Context, u *domain.User) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := u.Snapshot()
	stored, ok := r.s.users[snap.ID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrUserNotFound
	}
	stored.PhotoKey, stored.UpdatedAt = snap.PhotoKey, snap.UpdatedAt
	r.s.users[snap.ID] = stored
	return nil
}

// UpdateProfile persists the name and the identifiers.
func (r *Users) UpdateProfile(ctx context.Context, u *domain.User) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := u.Snapshot()
	stored, ok := r.s.users[snap.ID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrUserNotFound
	}
	for id, other := range r.s.users {
		if id == snap.ID || other.TenantID != tenantID {
			continue
		}
		if (snap.Email != "" && other.Email == snap.Email) || (snap.Phone != "" && other.Phone == snap.Phone) {
			return domain.ErrIdentifierTaken
		}
	}
	stored.Email, stored.Phone, stored.FullName, stored.UpdatedAt = snap.Email, snap.Phone, snap.FullName, snap.UpdatedAt
	r.s.users[snap.ID] = stored
	return nil
}

func (r *Users) BumpScopeVersion(ctx context.Context, userID uuid.UUID) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	stored, ok := r.s.users[userID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrUserNotFound
	}
	stored.ScopeVersion++
	r.s.users[userID] = stored
	return nil
}

// List filters the way the real repository's query does.
func (r *Users) List(ctx context.Context, f app.UserFilter) ([]*domain.User, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	holds := func(userID uuid.UUID, match func(domain.RoleAssignment) bool) bool {
		return slices.ContainsFunc(r.s.assignments, func(a domain.RoleAssignment) bool {
			return a.UserID == userID && a.TenantID == tenantID && match(a)
		})
	}
	search := strings.ToLower(f.Search)
	var users []*domain.User
	for id, snap := range r.s.users {
		switch {
		case snap.TenantID != tenantID, bytes.Compare(id[:], f.After[:]) <= 0:
			continue
		case !f.Visible.Unrestricted() && !holds(id, func(a domain.RoleAssignment) bool {
			return a.Path.Kind() != scopes.Company && f.Visible.Covers(a.Path)
		}):
			continue
		case f.Status != "" && snap.Status != f.Status:
			continue
		case f.RoleID != uuid.Nil && !holds(id, func(a domain.RoleAssignment) bool { return a.RoleID == f.RoleID }):
			continue
		case f.ScopeID != uuid.Nil && !holds(id, func(a domain.RoleAssignment) bool {
			p := a.Path
			return f.ScopeID == p.SectorID || f.ScopeID == p.RegionID || f.ScopeID == p.CampID || f.ScopeID == p.TentID
		}):
			continue
		case search != "" && !strings.Contains(strings.ToLower(snap.FullName), search) &&
			!strings.Contains(snap.Email, search) && !strings.Contains(snap.Phone, search):
			continue
		}
		users = append(users, domain.RehydrateUser(snap))
	}
	slices.SortFunc(users, func(a, b *domain.User) int {
		x, y := a.ID(), b.ID()
		return bytes.Compare(x[:], y[:])
	})
	if len(users) > f.Limit {
		users = users[:f.Limit]
	}
	return users, nil
}

func (r *Users) ListGrants(ctx context.Context, userIDs ...uuid.UUID) ([]app.RoleGrant, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var grants []app.RoleGrant
	for _, a := range r.s.assignments {
		if !slices.Contains(userIDs, a.UserID) || a.TenantID != tenantID {
			continue
		}
		role := r.s.roles[a.RoleID]
		grants = append(grants, app.RoleGrant{
			AssignmentID: a.ID, UserID: a.UserID, RoleID: role.ID, RoleName: role.Name, Level: role.Level,
			FullAccess: role.FullAccess, ScopeType: role.ScopeType, ScopeID: a.ScopeID, Path: a.Path, CreatedAt: a.CreatedAt,
		})
	}
	slices.SortStableFunc(grants, func(a, b app.RoleGrant) int {
		return cmp.Or(bytes.Compare(a.UserID[:], b.UserID[:]), cmp.Compare(a.Level, b.Level), cmp.Compare(a.RoleName, b.RoleName))
	})
	return grants, nil
}

// ListSuperiors follows the rules of the real repository.
func (r *Users) ListSuperiors(ctx context.Context, userID uuid.UUID) ([]app.Superior, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	above := func(up, own uuid.UUID) bool { return up == uuid.Nil || up == own }
	var found []app.Superior
	for _, a := range r.s.assignments {
		role, user := r.s.roles[a.RoleID], r.s.users[a.UserID]
		if a.TenantID != tenantID || a.UserID == userID || role.FullAccess || user.Status == domain.UserDisabled ||
			!slices.Contains(role.Permissions, authz.QMSIssueManage) {
			continue
		}
		for _, m := range r.s.assignments {
			own := r.s.roles[m.RoleID]
			if m.UserID != userID || own.FullAccess || role.Level >= own.Level || !above(a.Path.SectorID, m.Path.SectorID) ||
				!above(a.Path.RegionID, m.Path.RegionID) || !above(a.Path.CampID, m.Path.CampID) || !above(a.Path.TentID, m.Path.TentID) {
				continue
			}
			found = append(found, app.Superior{User: user, Role: app.RoleGrant{
				AssignmentID: a.ID, UserID: a.UserID, RoleID: role.ID, RoleName: role.Name, Level: role.Level,
				ScopeType: role.ScopeType, ScopeID: a.ScopeID, Path: a.Path, CreatedAt: a.CreatedAt,
			}})
			break
		}
	}
	slices.SortStableFunc(found, func(a, b app.Superior) int { return cmp.Compare(b.Role.Level, a.Role.Level) })
	return found, nil
}

func (r *Users) LoadPrincipal(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) (app.PrincipalState, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return app.PrincipalState{}, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	user, ok := r.s.users[userID]
	if !ok || user.TenantID != tenantID {
		return app.PrincipalState{}, domain.ErrUserNotFound
	}
	state := app.PrincipalState{
		Status:             user.Status,
		ScopeVersion:       user.ScopeVersion,
		MustChangePassword: user.MustChangePassword,
	}
	if session, ok := r.s.sessions[sessionID]; ok && session.UserID == userID && session.TenantID == tenantID {
		state.SessionActive = domain.RehydrateSession(session).Active(now)
	}
	for _, a := range r.s.assignments {
		if a.UserID != userID || a.TenantID != tenantID {
			continue
		}
		role := r.s.roles[a.RoleID]
		state.Grants = append(state.Grants, authz.Grant{
			RoleID: role.ID, Level: role.Level, FullAccess: role.FullAccess,
			Permissions: slices.Clone(role.Permissions), Kind: role.ScopeType, Path: a.Path,
		})
	}
	return state, nil
}

// --- sessions and password resets --------------------------------------------

// Sessions stands in for the sessions table.
type Sessions struct{ s *Store }

func (r *Sessions) Insert(ctx context.Context, session *domain.Session) error {
	if _, err := scope(ctx); err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := session.Snapshot()
	r.s.sessions[snap.ID] = snap
	return nil
}

func (r *Sessions) LockByID(ctx context.Context, id uuid.UUID) (*domain.Session, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap, ok := r.s.sessions[id]
	if !ok || snap.TenantID != tenantID {
		return nil, domain.ErrInvalidRefreshToken
	}
	return domain.RehydrateSession(snap), nil
}

func (r *Sessions) Update(ctx context.Context, session *domain.Session) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := session.Snapshot()
	if stored, ok := r.s.sessions[snap.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrInvalidRefreshToken
	}
	r.s.sessions[snap.ID] = snap
	return nil
}

func (r *Sessions) RevokeAllForUser(ctx context.Context, userID, except uuid.UUID, reason domain.RevokeReason, now time.Time) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for id, snap := range r.s.sessions {
		if snap.TenantID != tenantID || snap.UserID != userID || id == except || !snap.RevokedAt.IsZero() {
			continue
		}
		session := domain.RehydrateSession(snap)
		session.Revoke(reason, now)
		r.s.sessions[id] = session.Snapshot()
	}
	return nil
}

func (r *Sessions) DeleteStale(ctx context.Context, userID uuid.UUID, endedBefore time.Time) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for id, snap := range r.s.sessions {
		if snap.TenantID != tenantID || snap.UserID != userID {
			continue
		}
		revokedLongAgo := !snap.RevokedAt.IsZero() && snap.RevokedAt.Before(endedBefore)
		if revokedLongAgo || snap.ExpiresAt.Before(endedBefore) {
			delete(r.s.sessions, id)
		}
	}
	return nil
}

// Resets stands in for the password_resets table.
type Resets struct{ s *Store }

func (r *Resets) Insert(ctx context.Context, reset *domain.PasswordReset) error {
	if _, err := scope(ctx); err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := reset.Snapshot()
	r.s.resets[snap.ID] = snap
	return nil
}

func (r *Resets) LockByHash(ctx context.Context, hash domain.TokenHash) (*domain.PasswordReset, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, snap := range r.s.resets {
		if snap.TenantID == tenantID && snap.TokenHash == hash {
			return domain.RehydratePasswordReset(snap), nil
		}
	}
	return nil, domain.ErrInvalidResetToken
}

func (r *Resets) Update(ctx context.Context, reset *domain.PasswordReset) error {
	if _, err := scope(ctx); err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := reset.Snapshot()
	r.s.resets[snap.ID] = snap
	return nil
}

func (r *Resets) CountSince(ctx context.Context, userID uuid.UUID, since time.Time) (int, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return 0, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	n := 0
	for _, snap := range r.s.resets {
		if snap.TenantID == tenantID && snap.UserID == userID && snap.CreatedAt.After(since) {
			n++
		}
	}
	return n, nil
}

func (r *Resets) Supersede(ctx context.Context, userID uuid.UUID, now, keepSince time.Time) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for id, snap := range r.s.resets {
		switch {
		case snap.TenantID != tenantID || snap.UserID != userID:
		case snap.CreatedAt.Before(keepSince):
			delete(r.s.resets, id)
		case snap.UsedAt.IsZero():
			snap.UsedAt = now
			r.s.resets[id] = snap
		}
	}
	return nil
}

// Links notes whose company account was forgotten.
type Links struct{ s *Store }

func (r *Links) Unlink(ctx context.Context, userID uuid.UUID) error {
	if _, err := scope(ctx); err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.unlinked = append(r.s.unlinked, userID)
	return nil
}

// Unlinked returns the users whose company account was forgotten.
func (s *Store) Unlinked() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.unlinked)
}

func (r *Resets) DeleteForUser(ctx context.Context, userID uuid.UUID) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for id, snap := range r.s.resets {
		if snap.TenantID == tenantID && snap.UserID == userID {
			delete(r.s.resets, id)
		}
	}
	return nil
}

// --- roles ------------------------------------------------------------------

// Roles stands in for the roles, role_permissions and role_assignments
// tables.
type Roles struct{ s *Store }

func (r *Roles) nameTaken(tenantID, except uuid.UUID, name string) bool {
	for id, other := range r.s.roles {
		if id != except && other.TenantID == tenantID && strings.EqualFold(other.Name, name) {
			return true
		}
	}
	return false
}

func (r *Roles) Insert(ctx context.Context, role *domain.Role) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := role.Snapshot()
	if snap.TenantID != tenantID {
		return errors.New("identitytest: row violates the tenant's row-level security")
	}
	if r.nameTaken(tenantID, snap.ID, snap.Name) {
		return domain.ErrRoleNameTaken
	}
	r.s.roles[snap.ID] = snap
	return nil
}

func (r *Roles) FindByID(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap, ok := r.s.roles[id]
	if !ok || snap.TenantID != tenantID {
		return nil, domain.ErrRoleNotFound
	}
	return domain.RehydrateRole(snap), nil
}

func (r *Roles) LockByID(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	return r.FindByID(ctx, id)
}

func (r *Roles) List(ctx context.Context) ([]*domain.Role, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var snaps []domain.RoleSnapshot
	for _, snap := range r.s.roles {
		if snap.TenantID == tenantID {
			snaps = append(snaps, snap)
		}
	}
	slices.SortFunc(snaps, func(a, b domain.RoleSnapshot) int {
		return cmp.Or(cmp.Compare(a.Level, b.Level), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	roles := make([]*domain.Role, 0, len(snaps))
	for _, snap := range snaps {
		roles = append(roles, domain.RehydrateRole(snap))
	}
	return roles, nil
}

func (r *Roles) Update(ctx context.Context, role *domain.Role) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	snap := role.Snapshot()
	if stored, ok := r.s.roles[snap.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrRoleNotFound
	}
	if r.nameTaken(tenantID, snap.ID, snap.Name) {
		return domain.ErrRoleNameTaken
	}
	r.s.roles[snap.ID] = snap
	return nil
}

func (r *Roles) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if snap, ok := r.s.roles[id]; !ok || snap.TenantID != tenantID {
		return domain.ErrRoleNotFound
	}
	for _, a := range r.s.assignments {
		if a.RoleID == id {
			return errors.New("identitytest: role is still referenced by an assignment")
		}
	}
	delete(r.s.roles, id)
	return nil
}

func (r *Roles) CountAssignments(ctx context.Context, roleID uuid.UUID) (int, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return 0, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	count := 0
	for _, a := range r.s.assignments {
		if a.RoleID == roleID && a.TenantID == tenantID {
			count++
		}
	}
	return count, nil
}

func (r *Roles) BumpScopeVersions(ctx context.Context, roleID uuid.UUID) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	bumped := map[uuid.UUID]bool{}
	for _, a := range r.s.assignments {
		if a.RoleID != roleID || a.TenantID != tenantID || bumped[a.UserID] {
			continue
		}
		bumped[a.UserID] = true
		user := r.s.users[a.UserID]
		user.ScopeVersion++
		r.s.users[a.UserID] = user
	}
	return nil
}

func (r *Roles) Assign(ctx context.Context, a domain.RoleAssignment) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if a.TenantID != tenantID {
		return errors.New("identitytest: row violates the tenant's row-level security")
	}
	for _, existing := range r.s.assignments {
		if existing.UserID == a.UserID && existing.RoleID == a.RoleID && existing.ScopeID == a.ScopeID {
			return nil
		}
	}
	// The composite foreign keys of the real table: the user, the role and
	// the node must exist.
	if _, ok := r.s.users[a.UserID]; !ok {
		return errors.New("identitytest: assignment refers to a user that does not exist")
	}
	if _, ok := r.s.roles[a.RoleID]; !ok {
		return errors.New("identitytest: assignment refers to a role that does not exist")
	}
	if a.Path.Kind() != scopes.Company && !r.s.nodes[a.Path] {
		return domain.ErrScopeNotFound
	}
	r.s.assignments = append(r.s.assignments, a)
	return nil
}

func (r *Roles) Unassign(ctx context.Context, assignmentID uuid.UUID) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for i, a := range r.s.assignments {
		if a.ID == assignmentID && a.TenantID == tenantID {
			r.s.assignments = slices.Delete(slices.Clone(r.s.assignments), i, i+1)
			return nil
		}
	}
	return domain.ErrAssignmentNotFound
}

// LockAdministrators has nothing to lock: the tests that use this store
// run their requests one after another.
func (r *Roles) LockAdministrators(ctx context.Context) error {
	_, err := scope(ctx)
	return err
}

func (r *Roles) CountActiveAdministrators(ctx context.Context, except uuid.UUID) (int, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return 0, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	admins := map[uuid.UUID]bool{}
	for _, a := range r.s.assignments {
		user := r.s.users[a.UserID]
		if a.TenantID == tenantID && a.UserID != except && r.s.roles[a.RoleID].FullAccess && user.Status != domain.UserDisabled {
			admins[a.UserID] = true
		}
	}
	return len(admins), nil
}

// --- the organization tree -----------------------------------------------------

// Directory stands in for the topology module: it knows the nodes the tests
// put into it and nothing else.
type Directory struct{ s *Store }

func (d *Directory) Locate(ctx context.Context, kind scopes.Kind, id uuid.UUID) (scopes.Path, error) {
	if _, err := scope(ctx); err != nil {
		return scopes.Path{}, err
	}
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	for path := range d.s.nodes {
		if path.Kind() == kind && path.NodeID() == id {
			return path, nil
		}
	}
	return scopes.Path{}, domain.ErrScopeNotFound
}

// Put adds nodes to the tree. Tenants are not told apart: ids are unique.
func (d *Directory) Put(paths ...scopes.Path) {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	for _, path := range paths {
		d.s.nodes[path] = true
	}
}

// Remove takes a node out of the tree, as deleting it would.
func (d *Directory) Remove(path scopes.Path) {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	delete(d.s.nodes, path)
}

// --- audit ------------------------------------------------------------------

// Audit stands in for the audit log. Like the real one it takes part in the
// transaction: entries of a failed transaction are gone.
type Audit struct{ s *Store }

func (a *Audit) Record(ctx context.Context, entry audit.Entry) error {
	tenantID, err := scope(ctx)
	if err != nil {
		return err
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	request := reqinfo.From(ctx)
	a.s.audit = append(a.s.audit, AuditRecord{
		Entry: entry, TenantID: tenantID, RequestID: request.RequestID, ClientIP: request.ClientIP,
	})
	return nil
}

// Records returns the tenant's audit entries, oldest first.
func (a *Audit) Records(tenantID uuid.UUID) []AuditRecord {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	var records []AuditRecord
	for _, record := range a.s.audit {
		if record.TenantID == tenantID {
			records = append(records, record)
		}
	}
	return records
}

// Actions returns the names of the tenant's audited actions, oldest first.
func (a *Audit) Actions(tenantID uuid.UUID) []string {
	var actions []string
	for _, record := range a.Records(tenantID) {
		actions = append(actions, record.Action)
	}
	return actions
}

// --- direct access for test setup and assertions ------------------------------

// User returns a stored user regardless of tenant, for assertions.
func (s *Store) User(id uuid.UUID) (domain.UserSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.users[id]
	return snap, ok
}

// PutUser overwrites a stored user, for arranging states the API cannot
// produce yet (a disabled account, for instance).
func (s *Store) PutUser(snap domain.UserSnapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[snap.ID] = snap
}

// Session returns a stored session regardless of tenant.
func (s *Store) Session(id uuid.UUID) (domain.SessionSnapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.sessions[id]
	return snap, ok
}

// SessionsOf returns the user's stored sessions.
func (s *Store) SessionsOf(userID uuid.UUID) []domain.SessionSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sessions []domain.SessionSnapshot
	for _, snap := range s.sessions {
		if snap.UserID == userID {
			sessions = append(sessions, snap)
		}
	}
	return sessions
}

// --- password hashing and reset delivery --------------------------------------

// Hasher is a PasswordHasher that costs nothing. It must never leave tests:
// its "hash" is the password.
type Hasher struct {
	mu      sync.Mutex
	verifys int
}

const fakeHashPrefix = "fake$"

func (h *Hasher) Hash(password string) (string, error) { return fakeHashPrefix + password, nil }

func (h *Hasher) Verify(hash, password string) (bool, error) {
	h.mu.Lock()
	h.verifys++
	h.mu.Unlock()
	stored, ok := strings.CutPrefix(hash, fakeHashPrefix)
	if !ok {
		return false, errors.New("identitytest: not a fake hash")
	}
	return stored == password, nil
}

// Verifications reports how many passwords were checked. Tests use it to
// show that a refused sign-in costs the same work whatever the reason.
func (h *Hasher) Verifications() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.verifys
}

// ResetSender collects the reset notices that would have been delivered.
type ResetSender struct {
	mu      sync.Mutex
	notices []app.ResetNotice
	changed []app.ResetNotice
	// Err, when set, is returned instead of delivering.
	Err error
}

func (s *ResetSender) SendPasswordReset(_ context.Context, notice app.ResetNotice) error {
	if s.Err != nil {
		return s.Err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notices = append(s.notices, notice)
	return nil
}

func (s *ResetSender) SendPasswordChanged(_ context.Context, notice app.ResetNotice) error {
	if s.Err != nil {
		return s.Err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = append(s.changed, notice)
	return nil
}

// Changed returns who was told that their password was replaced.
func (s *ResetSender) Changed() []app.ResetNotice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.changed)
}

// Notices returns everything sent so far.
func (s *ResetSender) Notices() []app.ResetNotice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notices)
}

// Photos keeps profile photos in memory. It takes any picture as it is.
type Photos struct {
	mu    sync.Mutex
	files map[string][]byte
	// Err, when set, is returned instead of saving or deleting.
	Err error
}

func NewPhotos() *Photos { return &Photos{files: map[string][]byte{}} }

func (p *Photos) SaveUserPhoto(_ context.Context, tenantID, userID uuid.UUID, picture []byte) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Err != nil {
		return "", p.Err
	}
	key := "tenants/" + tenantID.String() + "/users/" + userID.String() + "/photo/" + uuid.NewString() + ".jpg"
	p.files[key] = picture
	return key, nil
}

func (p *Photos) DeleteUserPhoto(_ context.Context, _ uuid.UUID, key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Err != nil {
		return p.Err
	}
	delete(p.files, key)
	return nil
}

func (p *Photos) Link(_ context.Context, _ uuid.UUID, key string) (string, error) {
	return "https://files.test/" + key, nil
}

// Files returns every photo that is kept.
func (p *Photos) Files() map[string][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.files)
}

// Clock is a manually advanced time source.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

func NewClock() *Clock {
	return &Clock{t: time.Date(2026, 5, 20, 6, 0, 0, 0, time.UTC)}
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
