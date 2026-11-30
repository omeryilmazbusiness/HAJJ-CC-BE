package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	ctx           = context.Background()
	sessionPolicy = domain.SessionPolicy{TTL: 24 * time.Hour, RememberTTL: 30 * 24 * time.Hour, ReuseGrace: 30 * time.Second}
)

type fixture struct {
	t        *testing.T
	db       *pg.DB
	users    *postgres.UserRepository
	sessions *postgres.SessionRepository
	resets   *postgres.ResetRepository
	roles    *postgres.RoleRepository
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db := pg.NewDB(pgtest.App(t))
	return &fixture{
		t: t, db: db,
		users:    postgres.NewUserRepository(db),
		sessions: postgres.NewSessionRepository(db),
		resets:   postgres.NewResetRepository(db),
		roles:    postgres.NewRoleRepository(db),
	}
}

// tenant creates a tenant nothing else uses and removes it, with everything
// stored under it, when the test ends.
func (f *fixture) tenant() uuid.UUID {
	f.t.Helper()
	return pgtest.NewTenant(f.t)
}

// in runs fn in a transaction scoped to the tenant and fails the test if it
// returns an error.
func (f *fixture) in(tenantID uuid.UUID, fn func(ctx context.Context) error) {
	f.t.Helper()
	if err := f.db.WithinTenantTx(ctx, tenantID, fn); err != nil {
		f.t.Fatalf("transaction: %v", err)
	}
}

func newUser(t *testing.T, tenantID uuid.UUID, email, phone string) *domain.User {
	t.Helper()
	user, err := domain.NewUser(domain.NewUserParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Email: email, Phone: phone,
		FullName: "Aisha Admin", PasswordHash: "hash", Now: time.Now(),
	})
	if err != nil {
		t.Fatalf("new user: %v", err)
	}
	return user
}

func (f *fixture) user(tenantID uuid.UUID, email string) *domain.User {
	f.t.Helper()
	user := newUser(f.t, tenantID, email, "")
	f.in(tenantID, func(ctx context.Context) error { return f.users.Insert(ctx, user) })
	return user
}

func newRole(t *testing.T, tenantID uuid.UUID, name string, level int, permissions ...string) *domain.Role {
	t.Helper()
	role, err := domain.NewRole(uuid.Must(uuid.NewV7()), tenantID,
		domain.RoleAttributes{Name: name, Description: "A role.", Level: level, ScopeType: "camp"}, permissions, time.Now())
	if err != nil {
		t.Fatalf("new role: %v", err)
	}
	return role
}

func (f *fixture) role(tenantID uuid.UUID, name string, level int, permissions ...string) *domain.Role {
	f.t.Helper()
	role := newRole(f.t, tenantID, name, level, permissions...)
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Insert(ctx, role) })
	return role
}

func (f *fixture) assign(tenantID uuid.UUID, user *domain.User, role *domain.Role) {
	f.t.Helper()
	f.in(tenantID, func(ctx context.Context) error {
		return f.roles.Assign(ctx, domain.RoleAssignment{
			ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, UserID: user.ID(), RoleID: role.ID(), CreatedAt: time.Now(),
		})
	})
}

func newSession(tenantID uuid.UUID, user *domain.User, now time.Time) *domain.Session {
	var hash domain.TokenHash
	_, _ = rand.Read(hash[:])
	return domain.NewSession(domain.NewSessionParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, UserID: user.ID(), RefreshHash: hash,
		DeviceName: "Gate tablet", UserAgent: "FieldApp/1.0", IP: "203.0.113.7", Now: now,
	}, sessionPolicy)
}

// --- users -------------------------------------------------------------------

func TestUserRoundTrip(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := newUser(t, tenantID, "aisha@example.com", "+966501234567")
	f.in(tenantID, func(ctx context.Context) error { return f.users.Insert(ctx, user) })

	f.in(tenantID, func(ctx context.Context) error {
		byID, err := f.users.FindByID(ctx, user.ID())
		if err != nil {
			return err
		}
		// Equality after a round trip is what the domain's timestamp
		// normalisation exists for; NULLs must come back as "none".
		if byID.Snapshot() != user.Snapshot() {
			t.Errorf("FindByID returned %+v\nwant %+v", byID.Snapshot(), user.Snapshot())
		}
		for _, id := range []domain.Identifier{{Email: "aisha@example.com"}, {Phone: "+966501234567"}} {
			found, err := f.users.LockByIdentifier(ctx, id)
			if err != nil || found.ID() != user.ID() {
				t.Errorf("LockByIdentifier(%+v) = %v, %v", id, found, err)
			}
		}
		if _, err := f.users.LockByIdentifier(ctx, domain.Identifier{Email: "nobody@example.com"}); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("unknown identifier: got %v, want ErrUserNotFound", err)
		}
		if _, err := f.users.FindByID(ctx, uuid.New()); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("unknown id: got %v, want ErrUserNotFound", err)
		}
		return nil
	})
}

func TestUserUpdate(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")

	now := time.Now()
	user.RecordFailedLogin(now, domain.LockoutPolicy{MaxFailedLogins: 1, LockDuration: time.Hour})
	f.in(tenantID, func(ctx context.Context) error { return f.users.Update(ctx, user) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.users.LockByID(ctx, user.ID())
		if err != nil {
			return err
		}
		if stored.Snapshot() != user.Snapshot() {
			t.Errorf("after a lock: stored %+v\nwant %+v", stored.Snapshot(), user.Snapshot())
		}
		return nil
	})

	user.RecordLogin(now)
	user.SetPassword("new-hash", now)
	f.in(tenantID, func(ctx context.Context) error { return f.users.Update(ctx, user) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.users.FindByID(ctx, user.ID())
		if err != nil {
			return err
		}
		if stored.Snapshot() != user.Snapshot() {
			t.Errorf("after a password change: stored %+v\nwant %+v", stored.Snapshot(), user.Snapshot())
		}
		return nil
	})

	ghost := newUser(t, tenantID, "ghost@example.com", "")
	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.users.Update(ctx, ghost) })
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("updating a user that was never stored: got %v, want ErrUserNotFound", err)
	}
}

func TestUserIdentifiersAreUniqueWithinATenant(t *testing.T) {
	f := setup(t)
	acme, globex := f.tenant(), f.tenant()
	first := newUser(t, acme, "aisha@example.com", "+966501234567")
	f.in(acme, func(ctx context.Context) error { return f.users.Insert(ctx, first) })

	for name, duplicate := range map[string]*domain.User{
		"same e-mail": newUser(t, acme, "AISHA@example.com", ""),
		"same phone":  newUser(t, acme, "", "+966 50 123 4567"),
	} {
		err := f.db.WithinTenantTx(ctx, acme, func(ctx context.Context) error { return f.users.Insert(ctx, duplicate) })
		if !errors.Is(err, domain.ErrIdentifierTaken) {
			t.Errorf("%s: got %v, want ErrIdentifierTaken", name, err)
		}
	}

	// Two users without a phone number do not collide on "no phone".
	f.user(acme, "second@example.com")
	f.user(acme, "third@example.com")
	// The same person may work for another company under the same address.
	other := newUser(t, globex, "aisha@example.com", "+966501234567")
	f.in(globex, func(ctx context.Context) error { return f.users.Insert(ctx, other) })
}

// --- tenant isolation ----------------------------------------------------------

func TestRepositoriesRequireATenantTransaction(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := newUser(t, tenantID, "aisha@example.com", "")

	if err := f.users.Insert(ctx, user); !errors.Is(err, pg.ErrNoTenantScope) {
		t.Errorf("Insert outside a transaction: got %v, want ErrNoTenantScope", err)
	}
	err := f.db.WithinTx(ctx, func(ctx context.Context) error {
		_, err := f.roles.List(ctx)
		return err
	})
	if !errors.Is(err, pg.ErrNoTenantScope) {
		t.Errorf("List in a control-plane transaction: got %v, want ErrNoTenantScope", err)
	}
}

// One company must not be able to see, change or reference anything of
// another, whatever ids it gets hold of.
func TestTenantIsolation(t *testing.T) {
	f := setup(t)
	acme, globex := f.tenant(), f.tenant()
	now := time.Now()

	user := f.user(acme, "aisha@example.com")
	role := f.role(acme, "Shift Lead", 42, "task.create")
	f.assign(acme, user, role)
	session := newSession(acme, user, now)
	reset := domain.NewPasswordReset(uuid.Must(uuid.NewV7()), acme, user.ID(), domain.HashResetToken("secret-"+user.ID().String()), now, time.Hour)
	f.in(acme, func(ctx context.Context) error {
		if err := f.sessions.Insert(ctx, session); err != nil {
			return err
		}
		return f.resets.Insert(ctx, reset)
	})

	f.in(globex, func(ctx context.Context) error {
		if _, err := f.users.FindByID(ctx, user.ID()); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("FindByID across tenants: got %v, want ErrUserNotFound", err)
		}
		if _, err := f.users.LockByIdentifier(ctx, domain.Identifier{Email: "aisha@example.com"}); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("LockByIdentifier across tenants: got %v, want ErrUserNotFound", err)
		}
		if _, err := f.users.LoadPrincipal(ctx, user.ID(), session.ID(), now); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("LoadPrincipal across tenants: got %v, want ErrUserNotFound", err)
		}
		if err := f.users.Update(ctx, user); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("Update across tenants: got %v, want ErrUserNotFound", err)
		}
		if _, err := f.sessions.LockByID(ctx, session.ID()); !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("session across tenants: got %v, want ErrInvalidRefreshToken", err)
		}
		if _, err := f.resets.LockByHash(ctx, reset.Snapshot().TokenHash); !errors.Is(err, domain.ErrInvalidResetToken) {
			t.Errorf("reset token across tenants: got %v, want ErrInvalidResetToken", err)
		}
		if _, err := f.roles.FindByID(ctx, role.ID()); !errors.Is(err, domain.ErrRoleNotFound) {
			t.Errorf("role across tenants: got %v, want ErrRoleNotFound", err)
		}
		if err := f.roles.Delete(ctx, role.ID()); !errors.Is(err, domain.ErrRoleNotFound) {
			t.Errorf("Delete across tenants: got %v, want ErrRoleNotFound", err)
		}
		if roles, err := f.roles.List(ctx); err != nil || len(roles) != 0 {
			t.Errorf("List in an empty tenant = %d roles, %v", len(roles), err)
		}
		if n, err := f.roles.CountAssignments(ctx, role.ID()); err != nil || n != 0 {
			t.Errorf("CountAssignments across tenants = %d, %v", n, err)
		}
		// Blind writes find nothing to write to.
		if err := f.sessions.RevokeAllForUser(ctx, user.ID(), uuid.Nil, domain.RevokedLogoutAll, now); err != nil {
			return err
		}
		if err := f.roles.BumpScopeVersions(ctx, role.ID()); err != nil {
			return err
		}
		return f.resets.DeleteForUser(ctx, user.ID())
	})

	// Writing a row for another tenant is refused by the database itself.
	err := f.db.WithinTenantTx(ctx, globex, func(ctx context.Context) error {
		return f.users.Insert(ctx, newUser(t, acme, "intruder@example.com", ""))
	})
	if err == nil {
		t.Error("a row for another tenant was inserted")
	}
	// So is pointing at another tenant's rows: foreign-key checks ignore
	// row-level security, the composite keys do not.
	mine := f.user(globex, "mine@example.com")
	err = f.db.WithinTenantTx(ctx, globex, func(ctx context.Context) error {
		return f.roles.Assign(ctx, domain.RoleAssignment{
			ID: uuid.Must(uuid.NewV7()), TenantID: globex, UserID: mine.ID(), RoleID: role.ID(), CreatedAt: now,
		})
	})
	if err == nil {
		t.Error("a user was given a role of another tenant")
	}

	// Nothing of the first tenant was touched.
	f.in(acme, func(ctx context.Context) error {
		state, err := f.users.LoadPrincipal(ctx, user.ID(), session.ID(), now)
		if err != nil {
			return err
		}
		if !state.SessionActive || state.ScopeVersion != 1 || len(state.Grants) != 1 ||
			!slices.Equal(state.Grants[0].Permissions, []authz.Permission{authz.TaskCreate}) {
			t.Errorf("the first tenant's data changed: %+v", state)
		}
		if _, err := f.resets.LockByHash(ctx, reset.Snapshot().TokenHash); err != nil {
			t.Errorf("the first tenant's reset token is gone: %v", err)
		}
		return nil
	})
}

// --- sessions and password resets --------------------------------------------

func TestSessionRoundTrip(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")
	now := time.Now()
	session := newSession(tenantID, user, now)

	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Insert(ctx, session) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.sessions.LockByID(ctx, session.ID())
		if err != nil {
			return err
		}
		if stored.Snapshot() != session.Snapshot() {
			t.Errorf("stored %+v\nwant %+v", stored.Snapshot(), session.Snapshot())
		}
		return nil
	})

	var next domain.TokenHash
	next[0] = 0xAB
	if err := session.Rotate(session.Snapshot().RefreshHash, next, now.Add(time.Minute), sessionPolicy); err != nil {
		t.Fatal(err)
	}
	session.Revoke(domain.RevokedLogout, now.Add(time.Hour))
	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Update(ctx, session) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.sessions.LockByID(ctx, session.ID())
		if err != nil {
			return err
		}
		if stored.Snapshot() != session.Snapshot() {
			t.Errorf("after rotation and revocation: stored %+v\nwant %+v", stored.Snapshot(), session.Snapshot())
		}
		if _, err := f.sessions.LockByID(ctx, uuid.New()); !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("unknown session: got %v, want ErrInvalidRefreshToken", err)
		}
		return nil
	})
}

func TestRevokeAllForUser(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user, bystander := f.user(tenantID, "aisha@example.com"), f.user(tenantID, "other@example.com")
	now := time.Now()
	kept, ended, alreadyEnded := newSession(tenantID, user, now), newSession(tenantID, user, now), newSession(tenantID, user, now)
	alreadyEnded.Revoke(domain.RevokedLogout, now)
	foreign := newSession(tenantID, bystander, now)

	f.in(tenantID, func(ctx context.Context) error {
		for _, s := range []*domain.Session{kept, ended, alreadyEnded, foreign} {
			if err := f.sessions.Insert(ctx, s); err != nil {
				return err
			}
		}
		return f.sessions.RevokeAllForUser(ctx, user.ID(), kept.ID(), domain.RevokedPasswordChanged, now.Add(time.Minute))
	})

	f.in(tenantID, func(ctx context.Context) error {
		reasons := map[uuid.UUID]domain.RevokeReason{}
		for _, s := range []*domain.Session{kept, ended, alreadyEnded, foreign} {
			stored, err := f.sessions.LockByID(ctx, s.ID())
			if err != nil {
				return err
			}
			reasons[s.ID()] = stored.Snapshot().RevokeReason
		}
		if reasons[kept.ID()] != "" || reasons[foreign.ID()] != "" {
			t.Errorf("the spared session or another user's session was revoked: %v", reasons)
		}
		if reasons[ended.ID()] != domain.RevokedPasswordChanged {
			t.Errorf("the user's other session: reason %q, want password_changed", reasons[ended.ID()])
		}
		// A session that had already ended keeps its own story.
		if reasons[alreadyEnded.ID()] != domain.RevokedLogout {
			t.Errorf("an ended session's reason was overwritten: %q", reasons[alreadyEnded.ID()])
		}
		return nil
	})
}

func TestDeleteStaleSessions(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")
	now := time.Now()
	cutoff := now.Add(-30 * 24 * time.Hour)

	live := newSession(tenantID, user, now)
	expiredLongAgo := newSession(tenantID, user, cutoff.Add(-sessionPolicy.TTL-time.Hour))
	revokedLongAgo := newSession(tenantID, user, cutoff.Add(-2*time.Hour))
	revokedLongAgo.Revoke(domain.RevokedLogout, cutoff.Add(-time.Hour))
	revokedRecently := newSession(tenantID, user, now.Add(-time.Hour))
	revokedRecently.Revoke(domain.RevokedLogout, now)

	f.in(tenantID, func(ctx context.Context) error {
		for _, s := range []*domain.Session{live, expiredLongAgo, revokedLongAgo, revokedRecently} {
			if err := f.sessions.Insert(ctx, s); err != nil {
				return err
			}
		}
		return f.sessions.DeleteStale(ctx, user.ID(), cutoff)
	})

	f.in(tenantID, func(ctx context.Context) error {
		for name, tt := range map[string]struct {
			session *domain.Session
			kept    bool
		}{
			"live":             {live, true},
			"revoked recently": {revokedRecently, true},
			"expired long ago": {expiredLongAgo, false},
			"revoked long ago": {revokedLongAgo, false},
		} {
			_, err := f.sessions.LockByID(ctx, tt.session.ID())
			if kept := err == nil; kept != tt.kept {
				t.Errorf("%s: kept = %t, want %t (%v)", name, kept, tt.kept, err)
			}
		}
		return nil
	})
}

func TestPasswordResetRoundTrip(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")
	now := time.Now()
	hash := domain.HashResetToken("secret-" + user.ID().String())
	reset := domain.NewPasswordReset(uuid.Must(uuid.NewV7()), tenantID, user.ID(), hash, now, 30*time.Minute)

	f.in(tenantID, func(ctx context.Context) error { return f.resets.Insert(ctx, reset) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.resets.LockByHash(ctx, hash)
		if err != nil {
			return err
		}
		if stored.Snapshot() != reset.Snapshot() {
			t.Errorf("stored %+v\nwant %+v", stored.Snapshot(), reset.Snapshot())
		}
		if err := stored.Redeem(now.Add(time.Minute)); err != nil {
			return err
		}
		return f.resets.Update(ctx, stored)
	})
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.resets.LockByHash(ctx, hash)
		if err != nil {
			return err
		}
		if stored.Snapshot().UsedAt.IsZero() {
			t.Error("the redemption was not stored")
		}
		if _, err := f.resets.LockByHash(ctx, domain.HashResetToken("another")); !errors.Is(err, domain.ErrInvalidResetToken) {
			t.Errorf("unknown token: got %v, want ErrInvalidResetToken", err)
		}
		return f.resets.DeleteForUser(ctx, user.ID())
	})
	f.in(tenantID, func(ctx context.Context) error {
		if _, err := f.resets.LockByHash(ctx, hash); !errors.Is(err, domain.ErrInvalidResetToken) {
			t.Errorf("after DeleteForUser: got %v, want ErrInvalidResetToken", err)
		}
		return nil
	})
}

// --- roles -------------------------------------------------------------------

func roleEqual(a, b domain.RoleSnapshot) bool {
	return a.ID == b.ID && a.TenantID == b.TenantID && a.Name == b.Name && a.Description == b.Description &&
		a.Level == b.Level && a.ScopeType == b.ScopeType && a.FullAccess == b.FullAccess &&
		a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt) && slices.Equal(a.Permissions, b.Permissions)
}

func TestRoleRoundTrip(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	role := f.role(tenantID, "Shift Lead", 42, "task.create", "checklist.submit")
	bare := f.role(tenantID, "Observer", 90)
	admin := domain.NewAdminRole(uuid.Must(uuid.NewV7()), tenantID, "Company Admin", "Administers.", time.Now())
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Insert(ctx, admin) })

	f.in(tenantID, func(ctx context.Context) error {
		for _, want := range []*domain.Role{role, bare, admin} {
			for name, find := range map[string]func(context.Context, uuid.UUID) (*domain.Role, error){
				"FindByID": f.roles.FindByID, "LockByID": f.roles.LockByID,
			} {
				got, err := find(ctx, want.ID())
				if err != nil {
					return err
				}
				if !roleEqual(got.Snapshot(), want.Snapshot()) {
					t.Errorf("%s returned %+v\nwant %+v", name, got.Snapshot(), want.Snapshot())
				}
			}
		}
		// Most senior first: the order the role editor shows.
		roles, err := f.roles.List(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, r := range roles {
			names = append(names, r.Snapshot().Name)
		}
		if !slices.Equal(names, []string{"Company Admin", "Shift Lead", "Observer"}) {
			t.Errorf("List = %v", names)
		}
		if _, err := f.roles.FindByID(ctx, uuid.New()); !errors.Is(err, domain.ErrRoleNotFound) {
			t.Errorf("unknown role: got %v, want ErrRoleNotFound", err)
		}
		return nil
	})
}

func TestRoleUpdateReplacesPermissions(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	role := f.role(tenantID, "Shift Lead", 42, "task.create", "checklist.submit")
	f.role(tenantID, "Observer", 90)

	now := time.Now()
	if err := role.Update(domain.RoleAttributes{Name: "Night Shift Lead", Description: "Nights.", Level: 43, ScopeType: "region"}, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := role.SetPermissions([]string{"qms.issue.create", "task.create"}, now); err != nil {
		t.Fatal(err)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Update(ctx, role) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.roles.FindByID(ctx, role.ID())
		if err != nil {
			return err
		}
		if !roleEqual(stored.Snapshot(), role.Snapshot()) {
			t.Errorf("stored %+v\nwant %+v", stored.Snapshot(), role.Snapshot())
		}
		return nil
	})

	// Names are unique whatever their casing, on insert and on rename.
	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		return f.roles.Insert(ctx, newRole(t, tenantID, "OBSERVER", 91))
	})
	if !errors.Is(err, domain.ErrRoleNameTaken) {
		t.Errorf("insert with a taken name: got %v, want ErrRoleNameTaken", err)
	}
	_ = role.Update(domain.RoleAttributes{Name: "observer", Level: 43, ScopeType: "region"}, now)
	err = f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.roles.Update(ctx, role) })
	if !errors.Is(err, domain.ErrRoleNameTaken) {
		t.Errorf("rename to a taken name: got %v, want ErrRoleNameTaken", err)
	}
	// Another tenant may use the name.
	f.role(f.tenant(), "Observer", 90)
}

func TestRoleDelete(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	unused, held := f.role(tenantID, "Unused", 80, "task.create"), f.role(tenantID, "Held", 81)
	user := f.user(tenantID, "aisha@example.com")
	f.assign(tenantID, user, held)

	f.in(tenantID, func(ctx context.Context) error {
		if n, err := f.roles.CountAssignments(ctx, held.ID()); err != nil || n != 1 {
			t.Errorf("CountAssignments(held) = %d, %v", n, err)
		}
		if n, err := f.roles.CountAssignments(ctx, unused.ID()); err != nil || n != 0 {
			t.Errorf("CountAssignments(unused) = %d, %v", n, err)
		}
		return f.roles.Delete(ctx, unused.ID())
	})
	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.roles.Delete(ctx, unused.ID()) })
	if !errors.Is(err, domain.ErrRoleNotFound) {
		t.Errorf("deleting twice: got %v, want ErrRoleNotFound", err)
	}

	// The use case checks first; the database is the backstop if it ever
	// forgets to.
	err = f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.roles.Delete(ctx, held.ID()) })
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "role_assignments_role_fkey" {
		t.Errorf("deleting a held role: got %v, want a foreign-key violation", err)
	}
}

// A tenant has exactly one administrator role: the database refuses a second.
func TestSingleAdministratorRolePerTenant(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	now := time.Now()
	f.in(tenantID, func(ctx context.Context) error {
		return f.roles.Insert(ctx, domain.NewAdminRole(uuid.Must(uuid.NewV7()), tenantID, "Company Admin", "", now))
	})
	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		return f.roles.Insert(ctx, domain.NewAdminRole(uuid.Must(uuid.NewV7()), tenantID, "Second Admin", "", now))
	})
	if err == nil {
		t.Error("a second administrator role was stored")
	}
}

func TestAssignIsIdempotent(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user, role := f.user(tenantID, "aisha@example.com"), f.role(tenantID, "Shift Lead", 42)

	for range 3 {
		f.assign(tenantID, user, role)
	}
	f.in(tenantID, func(ctx context.Context) error {
		if n, err := f.roles.CountAssignments(ctx, role.ID()); err != nil || n != 1 {
			t.Errorf("after assigning three times: %d assignments, %v; want 1", n, err)
		}
		return nil
	})
}

// --- principal and grants ------------------------------------------------------

func TestLoadPrincipal(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	now := time.Now()
	user := f.user(tenantID, "aisha@example.com")
	session := newSession(tenantID, user, now)
	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Insert(ctx, session) })

	load := func(sessionID uuid.UUID, at time.Time) app.PrincipalState {
		t.Helper()
		var state app.PrincipalState
		f.in(tenantID, func(ctx context.Context) (err error) {
			state, err = f.users.LoadPrincipal(ctx, user.ID(), sessionID, at)
			return err
		})
		return state
	}

	bare := load(session.ID(), now)
	if bare.Status != domain.UserInvited || !bare.MustChangePassword || bare.ScopeVersion != 1 || !bare.SessionActive {
		t.Errorf("unexpected state: %+v", bare)
	}
	if len(bare.Grants) != 0 {
		t.Errorf("a user without roles: %+v", bare)
	}

	junior := f.role(tenantID, "Amir", 50, "checklist.submit", "qms.issue.create")
	senior := f.role(tenantID, "Camp Manager", 40, "task.create", "checklist.submit")
	f.assign(tenantID, user, junior)
	f.assign(tenantID, user, senior)

	// One grant per role held, most senior first, each with its own
	// permissions: where a permission applies depends on which role it
	// comes from.
	both := load(session.ID(), now).Grants
	if len(both) != 2 || both[0].RoleID != senior.ID() || both[0].Level != 40 || both[1].RoleID != junior.ID() || both[1].Level != 50 {
		t.Fatalf("grants = %+v, want the camp manager's, then the amir's", both)
	}
	if want := []authz.Permission{authz.ChecklistSubmit, authz.TaskCreate}; !slices.Equal(both[0].Permissions, want) {
		t.Errorf("the senior role grants %v, want %v", both[0].Permissions, want)
	}
	if want := []authz.Permission{authz.ChecklistSubmit, authz.QMSIssueCreate}; !slices.Equal(both[1].Permissions, want) {
		t.Errorf("the junior role grants %v, want %v", both[1].Permissions, want)
	}
	for _, g := range both {
		if g.Kind != scope.Camp || g.Path != (scope.Path{}) || g.FullAccess {
			t.Errorf("unexpected grant: %+v", g)
		}
	}

	admin := domain.NewAdminRole(uuid.Must(uuid.NewV7()), tenantID, "Company Admin", "", now)
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Insert(ctx, admin) })
	f.assign(tenantID, user, admin)
	grants := load(session.ID(), now).Grants
	if len(grants) != 3 || !grants[0].FullAccess || grants[0].Level != 0 || grants[0].Kind != scope.Company {
		t.Errorf("an administrator: %+v", grants)
	}

	// The session part of the answer.
	if load(uuid.New(), now).SessionActive {
		t.Error("an unknown session is reported active")
	}
	if load(session.ID(), now.Add(sessionPolicy.TTL)).SessionActive {
		t.Error("an expired session is reported active")
	}
	other := f.user(tenantID, "other@example.com")
	theirs := newSession(tenantID, other, now)
	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Insert(ctx, theirs) })
	if load(theirs.ID(), now).SessionActive {
		t.Error("another user's session authenticates this user")
	}
	session.Revoke(domain.RevokedLogout, now)
	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Update(ctx, session) })
	if load(session.ID(), now).SessionActive {
		t.Error("a revoked session is reported active")
	}
}

func TestListGrants(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")
	junior, senior := f.role(tenantID, "Amir", 50), f.role(tenantID, "Camp Manager", 40)
	f.assign(tenantID, user, junior)
	f.assign(tenantID, user, senior)

	f.in(tenantID, func(ctx context.Context) error {
		grants, err := f.users.ListGrants(ctx, user.ID())
		if err != nil {
			return err
		}
		want := []app.RoleGrant{
			{RoleID: senior.ID(), RoleName: "Camp Manager", Level: 40, ScopeType: domain.ScopeCamp},
			{RoleID: junior.ID(), RoleName: "Amir", Level: 50, ScopeType: domain.ScopeCamp},
		}
		for i := range grants {
			if grants[i].AssignmentID == uuid.Nil || grants[i].UserID != user.ID() || grants[i].CreatedAt.IsZero() {
				t.Errorf("grant %d lacks its assignment: %+v", i, grants[i])
			}
			grants[i].AssignmentID, grants[i].UserID, grants[i].CreatedAt = uuid.Nil, uuid.Nil, time.Time{}
		}
		if !slices.Equal(grants, want) {
			t.Errorf("grants = %+v\nwant %+v", grants, want)
		}
		none, err := f.users.ListGrants(ctx, uuid.New())
		if err != nil || len(none) != 0 {
			t.Errorf("grants of an unknown user = %v, %v", none, err)
		}
		return nil
	})
}

func TestBumpScopeVersions(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	holder, bystander := f.user(tenantID, "holder@example.com"), f.user(tenantID, "bystander@example.com")
	role := f.role(tenantID, "Shift Lead", 42)
	f.assign(tenantID, holder, role)

	f.in(tenantID, func(ctx context.Context) error { return f.roles.BumpScopeVersions(ctx, role.ID()) })
	f.in(tenantID, func(ctx context.Context) error {
		for user, want := range map[*domain.User]int64{holder: 2, bystander: 1} {
			stored, err := f.users.FindByID(ctx, user.ID())
			if err != nil {
				return err
			}
			if got := stored.ScopeVersion(); got != want {
				t.Errorf("%s: scope version %d, want %d", stored.Email(), got, want)
			}
		}
		return nil
	})

	// Saving the user afterwards must not put the old version back: the
	// version belongs to role management, not to the user aggregate.
	f.in(tenantID, func(ctx context.Context) error { return f.users.Update(ctx, holder) })
	f.in(tenantID, func(ctx context.Context) error {
		stored, err := f.users.FindByID(ctx, holder.ID())
		if err == nil && stored.ScopeVersion() != 2 {
			t.Errorf("a stale user aggregate reset the scope version to %d", stored.ScopeVersion())
		}
		return err
	})
}

// --- concurrency and privileges ------------------------------------------------

// Two requests presenting the same refresh token at the same moment must not
// both get a successor: the row lock makes them take turns.
func TestSessionLockSerialisesRotation(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")
	now := time.Now()
	session := newSession(tenantID, user, now)
	presented := session.Snapshot().RefreshHash
	f.in(tenantID, func(ctx context.Context) error { return f.sessions.Insert(ctx, session) })

	// No grace period at all, not even for the same instant: a second use
	// of the token is always reuse, so the outcome shows who came second.
	strict := domain.SessionPolicy{TTL: time.Hour, RememberTTL: time.Hour, ReuseGrace: -1}
	const workers = 4
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			var rotateErr error
			err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
				locked, err := f.sessions.LockByID(ctx, session.ID())
				if err != nil {
					return err
				}
				var next domain.TokenHash
				next[0] = byte(i + 1)
				rotateErr = locked.Rotate(presented, next, now, strict)
				return f.sessions.Update(ctx, locked)
			})
			if err != nil {
				rotateErr = err
			}
			results <- rotateErr
		})
	}
	wg.Wait()
	close(results)

	succeeded := 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, domain.ErrRefreshTokenReused), errors.Is(err, domain.ErrInvalidRefreshToken):
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if succeeded != 1 {
		t.Errorf("%d concurrent rotations of one token succeeded, want exactly 1", succeeded)
	}
}

// Users are disabled, never deleted: history keeps pointing at them. The API
// role is not even able to.
func TestAPIRoleCannotDeleteUsers(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "aisha@example.com")

	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		q, err := f.db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, "DELETE FROM users WHERE id = $1", user.ID())
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("DELETE FROM users as the API role: got %v, want insufficient_privilege", err)
	}
}
