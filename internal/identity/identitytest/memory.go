// Package identitytest provides in-memory stand-ins for the identity ports,
// for tests that need neither a database nor real password hashing.
//
// The store imitates the two properties of the real one that the use cases
// rely on: a transaction that fails leaves nothing behind, and a transaction
// sees only the rows of the tenant it is scoped to.
package identitytest

import (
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
}

func (s state) clone() state {
	return state{
		users:       maps.Clone(s.users),
		sessions:    maps.Clone(s.sessions),
		resets:      maps.Clone(s.resets),
		roles:       maps.Clone(s.roles),
		assignments: slices.Clone(s.assignments),
		audit:       slices.Clone(s.audit),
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

func (s *Store) Users() *Users       { return &Users{s} }
func (s *Store) Sessions() *Sessions { return &Sessions{s} }
func (s *Store) Resets() *Resets     { return &Resets{s} }
func (s *Store) Roles() *Roles       { return &Roles{s} }
func (s *Store) Audit() *Audit       { return &Audit{s} }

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

// Update persists what the real repository persists: everything except the
// identifiers, the name and the scope version.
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
	snap.Email, snap.Phone, snap.FullName, snap.ScopeVersion = stored.Email, stored.Phone, stored.FullName, stored.ScopeVersion
	r.s.users[snap.ID] = snap
	return nil
}

func (r *Users) ListGrants(ctx context.Context, userID uuid.UUID) ([]app.RoleGrant, error) {
	tenantID, err := scope(ctx)
	if err != nil {
		return nil, err
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	var grants []app.RoleGrant
	for _, a := range r.s.assignments {
		if a.UserID != userID || a.TenantID != tenantID {
			continue
		}
		role := r.s.roles[a.RoleID]
		grants = append(grants, app.RoleGrant{
			RoleID: role.ID, RoleName: role.Name, Level: role.Level, ScopeType: role.ScopeType, ScopeID: a.ScopeID,
		})
	}
	slices.SortStableFunc(grants, func(a, b app.RoleGrant) int {
		return cmp.Or(cmp.Compare(a.Level, b.Level), cmp.Compare(a.RoleName, b.RoleName))
	})
	return grants, nil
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
		Level:              authz.Unranked,
	}
	if session, ok := r.s.sessions[sessionID]; ok && session.UserID == userID && session.TenantID == tenantID {
		state.SessionActive = domain.RehydrateSession(session).Active(now)
	}
	for _, a := range r.s.assignments {
		if a.UserID != userID || a.TenantID != tenantID {
			continue
		}
		role := r.s.roles[a.RoleID]
		state.Level = min(state.Level, role.Level)
		state.FullAccess = state.FullAccess || role.FullAccess
		state.Permissions = append(state.Permissions, role.Permissions...)
	}
	slices.Sort(state.Permissions)
	state.Permissions = slices.Compact(state.Permissions)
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
	r.s.assignments = append(r.s.assignments, a)
	return nil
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

// Notices returns everything sent so far.
func (s *ResetSender) Notices() []app.ResetNotice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notices)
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
