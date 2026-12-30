package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	identityjwt "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/jwt"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/identitytest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

const (
	accessTTL   = 15 * time.Minute
	ownPassword = "a password of my own"
	adminEmail  = "aisha@acme.example"
)

var policy = app.Policy{
	Lockout:  domain.LockoutPolicy{MaxFailedLogins: 3, LockDuration: 15 * time.Minute},
	Session:  domain.SessionPolicy{TTL: 24 * time.Hour, RememberTTL: 30 * 24 * time.Hour, ReuseGrace: 30 * time.Second},
	ResetTTL: 30 * time.Minute,
}

// world is the identity module wired on in-memory stores, with two tenants.
type world struct {
	t      *testing.T
	store  *identitytest.Store
	clock  *identitytest.Clock
	hasher *identitytest.Hasher
	sender *identitytest.ResetSender

	acme, globex tenantctx.Tenant

	addAdmin       *app.AddAdministrator
	login          *app.Login
	refresh        *app.RefreshSession
	logout         *app.Logout
	logoutAll      *app.LogoutAll
	changePassword *app.ChangePassword
	requestReset   *app.RequestPasswordReset
	resetPassword  *app.ResetPassword
	authenticate   *app.Authenticate
	profile        *app.GetProfile
	createRole     *app.CreateRole
	updateRole     *app.UpdateRole
	setPermissions *app.SetRolePermissions
	deleteRole     *app.DeleteRole
	roles          *app.RoleQueries
}

func newWorld(t *testing.T) *world {
	t.Helper()
	store, clock := identitytest.NewStore(), identitytest.NewClock()
	hasher, sender := &identitytest.Hasher{}, &identitytest.ResetSender{}
	tokens, err := identityjwt.New(strings.Repeat("k", identityjwt.MinKeyLength), "", accessTTL)
	if err != nil {
		t.Fatal(err)
	}
	users, sessions, resets, roles, log := store.Users(), store.Sessions(), store.Resets(), store.Roles(), store.Audit()

	login, err := app.NewLogin(store, users, sessions, hasher, tokens, log, policy, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	return &world{
		t: t, store: store, clock: clock, hasher: hasher, sender: sender,
		acme:   tenantctx.Tenant{ID: uuid.Must(uuid.NewV7()), Slug: "acme", Name: "Acme"},
		globex: tenantctx.Tenant{ID: uuid.Must(uuid.NewV7()), Slug: "globex", Name: "Globex"},

		addAdmin:       app.NewAddAdministrator(store, users, roles, hasher, log, clock.Now),
		login:          login,
		refresh:        app.NewRefreshSession(store, sessions, users, tokens, log, policy, clock.Now),
		logout:         app.NewLogout(store, sessions, log, clock.Now),
		logoutAll:      app.NewLogoutAll(store, sessions, log, clock.Now),
		changePassword: app.NewChangePassword(store, users, sessions, hasher, log, policy, clock.Now),
		requestReset:   app.NewRequestPasswordReset(store, users, resets, sender, log, policy, clock.Now),
		resetPassword:  app.NewResetPassword(store, users, resets, sessions, hasher, sender, log, clock.Now),
		authenticate:   app.NewAuthenticate(store, tokens, users, clock.Now),
		profile:        app.NewGetProfile(store, users),
		createRole:     app.NewCreateRole(store, roles, log, clock.Now),
		updateRole:     app.NewUpdateRole(store, roles, log, clock.Now),
		setPermissions: app.NewSetRolePermissions(store, roles, log, clock.Now),
		deleteRole:     app.NewDeleteRole(store, roles, log, clock.Now),
		roles:          app.NewRoleQueries(store, roles),
	}
}

// in returns the context of an unauthenticated request to a tenant.
func in(tenant tenantctx.Tenant) context.Context {
	return tenantctx.With(context.Background(), tenant)
}

// account is a user the tests can sign in as.
type account struct {
	id         uuid.UUID
	identifier string
	password   string
}

// admin provisions an administrator the way the control plane does.
func (w *world) admin(tenant tenantctx.Tenant, email string) account {
	w.t.Helper()
	created, err := w.addAdmin.Execute(context.Background(), app.AddAdministratorCommand{
		TenantID: tenant.ID, FullName: "Aisha Admin", Email: email,
	})
	if err != nil {
		w.t.Fatalf("add administrator: %v", err)
	}
	return account{id: created.UserID, identifier: email, password: created.TemporaryPassword}
}

// member stores a user holding the named default role, as user provisioning
// (a later module) will.
func (w *world) member(tenant tenantctx.Tenant, email, roleName string) account {
	w.t.Helper()
	const password = "temporary-secret"
	hash, _ := w.hasher.Hash(password)
	user, err := domain.NewUser(domain.NewUserParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenant.ID, Email: email, FullName: "Staff Member",
		PasswordHash: hash, Now: w.clock.Now(),
	})
	if err != nil {
		w.t.Fatal(err)
	}
	err = w.store.WithinTenantTx(context.Background(), tenant.ID, func(ctx context.Context) error {
		if err := w.store.Users().Insert(ctx, user); err != nil {
			return err
		}
		if roleName == "" {
			return nil
		}
		roles, err := w.store.Roles().List(ctx)
		if err != nil {
			return err
		}
		for _, role := range roles {
			if role.Snapshot().Name == roleName {
				return w.store.Roles().Assign(ctx, domain.RoleAssignment{
					ID: uuid.Must(uuid.NewV7()), TenantID: tenant.ID, UserID: user.ID(), RoleID: role.ID(), CreatedAt: w.clock.Now(),
				})
			}
		}
		return errors.New("no such role: " + roleName)
	})
	if err != nil {
		w.t.Fatalf("add member: %v", err)
	}
	return account{id: user.ID(), identifier: email, password: password}
}

func (w *world) signIn(tenant tenantctx.Tenant, a account) app.Tokens {
	w.t.Helper()
	tokens, err := w.login.Execute(in(tenant), app.LoginCommand{Identifier: a.identifier, Password: a.password})
	if err != nil {
		w.t.Fatalf("sign in as %s: %v", a.identifier, err)
	}
	return tokens
}

// as returns the context of a request authenticated with the access token.
func (w *world) as(tenant tenantctx.Tenant, accessToken string) context.Context {
	w.t.Helper()
	principal, err := w.authenticate.Execute(in(tenant), accessToken)
	if err != nil {
		w.t.Fatalf("authenticate: %v", err)
	}
	return authz.With(in(tenant), principal)
}

// activated signs the account in and replaces its temporary password, which
// is what every new user has to do first.
func (w *world) activated(tenant tenantctx.Tenant, a account) (account, app.Tokens) {
	w.t.Helper()
	tokens := w.signIn(tenant, a)
	err := w.changePassword.Execute(w.as(tenant, tokens.AccessToken),
		app.ChangePasswordCommand{CurrentPassword: a.password, NewPassword: ownPassword})
	if err != nil {
		w.t.Fatalf("activate %s: %v", a.identifier, err)
	}
	a.password = ownPassword
	return a, tokens
}

func (w *world) roleNamed(tenant tenantctx.Tenant, name string) *domain.Role {
	w.t.Helper()
	var found *domain.Role
	_ = w.store.WithinTenantTx(context.Background(), tenant.ID, func(ctx context.Context) error {
		roles, _ := w.store.Roles().List(ctx)
		for _, role := range roles {
			if role.Snapshot().Name == name {
				found = role
			}
		}
		return nil
	})
	if found == nil {
		w.t.Fatalf("tenant %s has no role %q", tenant.Slug, name)
	}
	return found
}

func (w *world) wantActions(tenant tenantctx.Tenant, want ...string) {
	w.t.Helper()
	got := w.store.Audit().Actions(tenant.ID)
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		w.t.Errorf("audit log ends with %v, want it to end with %v", got, want)
	}
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// --- provisioning the first administrator --------------------------------------

func TestAddAdministratorSeedsANewTenant(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)

	user, ok := w.store.User(admin.id)
	if !ok || user.TenantID != w.acme.ID || user.Status != domain.UserInvited || !user.MustChangePassword {
		t.Fatalf("unexpected administrator: %+v", user)
	}
	if len(admin.password) != 16 || user.PasswordHash == admin.password {
		t.Errorf("temporary password %q must be 16 characters and stored hashed", admin.password)
	}

	principal, _ := authz.From(w.as(w.acme, w.signIn(w.acme, admin).AccessToken))
	if !principal.FullAccess || principal.Level != domain.AdminLevel {
		t.Errorf("the administrator does not hold the administrator role: %+v", principal)
	}
	for _, info := range authz.Catalog() {
		if !principal.Can(info.Code) {
			t.Errorf("the administrator lacks %s", info.Code)
		}
	}

	records := w.store.Audit().Records(w.acme.ID)
	var actions []string
	for _, r := range records[:3] {
		actions = append(actions, r.Action)
		if r.Actor != audit.Platform() {
			t.Errorf("%s was recorded for %+v, want the platform", r.Action, r.Actor)
		}
	}
	if want := []string{"role.defaults_created", "user.created", "role.assigned"}; !slices.Equal(actions, want) {
		t.Errorf("audited %v, want %v", actions, want)
	}
}

func TestAddAdministratorToAnEstablishedTenant(t *testing.T) {
	w := newWorld(t)
	w.admin(w.acme, adminEmail)
	before := len(w.store.Audit().Records(w.acme.ID))

	second := w.admin(w.acme, "second@acme.example")

	// The tenant's roles are its own by now: they are not created again.
	ctx := w.as(w.acme, w.signIn(w.acme, second).AccessToken)
	if principal, _ := authz.From(ctx); !principal.FullAccess {
		t.Error("the second administrator does not hold the administrator role")
	}
	if got := w.store.Audit().Actions(w.acme.ID)[before:]; !slices.Equal(got, []string{"user.created", "role.assigned", "auth.login_succeeded"}) {
		t.Errorf("audited %v; the default roles must be seeded only once", got)
	}
	// An identifier is unique within a tenant, not across tenants.
	w.admin(w.globex, adminEmail)
}

func TestAddAdministratorRefusals(t *testing.T) {
	w := newWorld(t)
	w.admin(w.acme, adminEmail)
	records := len(w.store.Audit().Records(w.acme.ID))

	_, err := w.addAdmin.Execute(context.Background(), app.AddAdministratorCommand{
		TenantID: w.acme.ID, FullName: "Impostor", Email: strings.ToUpper(adminEmail),
	})
	wantErr(t, err, domain.ErrIdentifierTaken)

	_, err = w.addAdmin.Execute(context.Background(), app.AddAdministratorCommand{TenantID: w.globex.ID, FullName: "x", Phone: "12"})
	wantErr(t, err, domain.ErrUserInvalid)
	// The control plane sent these fields inside an "admin" object.
	e, _ := apperr.As(err)
	if e.Fields["admin.full_name"] == "" || e.Fields["admin.phone"] == "" {
		t.Errorf("fields = %v, want them under admin.", e.Fields)
	}

	if got := len(w.store.Audit().Records(w.acme.ID)); got != records {
		t.Errorf("a refused administrator left %d audit entries behind", got-records)
	}
	if got := w.store.Audit().Records(w.globex.ID); len(got) != 0 {
		t.Errorf("a refused administrator seeded the tenant: %v", got)
	}
}

// --- signing in ----------------------------------------------------------------

func TestLogin(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)

	ctx := reqinfo.With(in(w.acme), reqinfo.Info{RequestID: "req-1", ClientIP: "203.0.113.7", UserAgent: "FieldApp/1.0"})
	tokens, err := w.login.Execute(ctx, app.LoginCommand{
		Identifier: "  " + strings.ToUpper(adminEmail), Password: admin.password, DeviceName: "Gate tablet",
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	now := w.clock.Now()
	if !tokens.AccessExpiresAt.Equal(now.Add(accessTTL)) || !tokens.RefreshExpiresAt.Equal(now.Add(policy.Session.TTL)) {
		t.Errorf("token lifetimes: access until %v, refresh until %v", tokens.AccessExpiresAt, tokens.RefreshExpiresAt)
	}
	// The client must know that this token is good for one thing only.
	if !tokens.PasswordChangeRequired {
		t.Error("a first sign-in with a temporary password must announce the password change")
	}

	principal, err := w.authenticate.Execute(in(w.acme), tokens.AccessToken)
	if err != nil || principal.UserID != admin.id || principal.TenantID != w.acme.ID || !principal.PasswordChangeRequired {
		t.Fatalf("the access token does not authenticate its user: %+v, %v", principal, err)
	}

	session, ok := w.store.Session(principal.SessionID)
	if !ok || session.DeviceName != "Gate tablet" || session.IP != "203.0.113.7" || session.UserAgent != "FieldApp/1.0" {
		t.Errorf("the session does not describe the device: %+v", session)
	}
	// The refresh token is a secret: only its hash is kept.
	refresh, _ := domain.ParseRefreshToken(tokens.RefreshToken)
	if session.RefreshHash != refresh.Hash() || refresh.SessionID != session.ID {
		t.Error("the stored hash is not the hash of the issued refresh token")
	}

	if user, _ := w.store.User(admin.id); !user.LastLoginAt.Equal(now) {
		t.Errorf("last sign-in = %v, want %v", user.LastLoginAt, now)
	}
	records := w.store.Audit().Records(w.acme.ID)
	if last := records[len(records)-1]; last.Action != "auth.login_succeeded" || last.Actor != audit.User(admin.id) ||
		last.RequestID != "req-1" || last.ClientIP != "203.0.113.7" {
		t.Errorf("unexpected audit entry: %+v", last)
	}
}

func TestLoginByPhone(t *testing.T) {
	w := newWorld(t)
	created, err := w.addAdmin.Execute(context.Background(), app.AddAdministratorCommand{
		TenantID: w.acme.ID, FullName: "Field Lead", Phone: "+966 50 123 4567",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, typed := range []string{"+966501234567", "00966 50 123-4567"} {
		if _, err := w.login.Execute(in(w.acme), app.LoginCommand{Identifier: typed, Password: created.TemporaryPassword}); err != nil {
			t.Errorf("sign in with %q: %v", typed, err)
		}
	}
}

func TestLoginRememberDevice(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	tokens, err := w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: admin.password, RememberDevice: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := tokens.RefreshExpiresAt.Sub(w.clock.Now()); got != policy.Session.RememberTTL {
		t.Errorf("a remembered device's session lives %v, want %v", got, policy.Session.RememberTTL)
	}
}

// Whatever the reason, a refused sign-in looks the same from outside and
// costs the same work, so it cannot be used to find out who has an account.
func TestLoginRefusalsAreIndistinguishable(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	disabled := w.member(w.acme, "gone@acme.example", "")
	snap, _ := w.store.User(disabled.id)
	snap.Status = domain.UserDisabled
	w.store.PutUser(snap)

	attempts := map[string]app.LoginCommand{
		"wrong password":       {Identifier: admin.identifier, Password: "not the password"},
		"empty password":       {Identifier: admin.identifier},
		"unknown user":         {Identifier: "nobody@acme.example", Password: admin.password},
		"unknown phone":        {Identifier: "+966500000000", Password: admin.password},
		"malformed identifier": {Identifier: "not an identifier", Password: admin.password},
		"disabled account":     {Identifier: disabled.identifier, Password: disabled.password},
	}
	for name, cmd := range attempts {
		t.Run(name, func(t *testing.T) {
			before := w.hasher.Verifications()
			_, err := w.login.Execute(in(w.acme), cmd)
			if !errors.Is(err, domain.ErrInvalidCredentials) {
				t.Fatalf("got %v, want ErrInvalidCredentials", err)
			}
			if e, _ := apperr.As(err); len(e.Fields) != 0 || e.Message != domain.ErrInvalidCredentials.Message {
				t.Errorf("the refusal says more than it should: %+v", e)
			}
			if got := w.hasher.Verifications() - before; got != 1 {
				t.Errorf("%d password checks, want exactly 1 as for a real account", got)
			}
		})
	}
}

// A user of one company is nobody in another, even with the right password.
func TestLoginIsConfinedToTheTenant(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	w.admin(w.globex, "other@globex.example")

	_, err := w.login.Execute(in(w.globex), app.LoginCommand{Identifier: admin.identifier, Password: admin.password})
	wantErr(t, err, domain.ErrInvalidCredentials)
	if user, _ := w.store.User(admin.id); user.FailedLogins != 0 {
		t.Error("an attempt in another tenant was counted against the user")
	}
}

func TestLoginLockout(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	wrong := app.LoginCommand{Identifier: admin.identifier, Password: "guess"}
	right := app.LoginCommand{Identifier: admin.identifier, Password: admin.password}

	for range policy.Lockout.MaxFailedLogins {
		_, err := w.login.Execute(in(w.acme), wrong)
		wantErr(t, err, domain.ErrInvalidCredentials)
	}
	// The refusals were committed, not rolled back with the error.
	user, _ := w.store.User(admin.id)
	if !user.LockedUntil.Equal(w.clock.Now().Add(policy.Lockout.LockDuration)) {
		t.Fatalf("after %d failures the account is locked until %v", policy.Lockout.MaxFailedLogins, user.LockedUntil)
	}
	w.wantActions(w.acme, "auth.login_failed", "auth.login_failed", "auth.login_failed")
	records := w.store.Audit().Records(w.acme.ID)
	if details := records[len(records)-1].Details; details["account_locked"] != true || details["reason"] != "wrong_password" {
		t.Errorf("the locking attempt is not marked in the audit log: %v", details)
	}

	// While locked, even the right password is refused, and looks the same.
	_, err := w.login.Execute(in(w.acme), right)
	wantErr(t, err, domain.ErrInvalidCredentials)
	records = w.store.Audit().Records(w.acme.ID)
	if details := records[len(records)-1].Details; details["reason"] != "locked" {
		t.Errorf("audit reason = %v, want locked", details["reason"])
	}

	w.clock.Advance(policy.Lockout.LockDuration)
	if _, err := w.login.Execute(in(w.acme), right); err != nil {
		t.Fatalf("after the lock expired: %v", err)
	}
	if user, _ := w.store.User(admin.id); user.FailedLogins != 0 || !user.LockedUntil.IsZero() {
		t.Errorf("a successful sign-in must clear the failures: %+v", user)
	}
}

func TestLoginRemovesLongEndedSessions(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	w.signIn(w.acme, admin)
	w.signIn(w.acme, admin)

	w.clock.Advance(policy.Session.TTL + 31*24*time.Hour)
	w.signIn(w.acme, admin)

	if sessions := w.store.SessionsOf(admin.id); len(sessions) != 1 {
		t.Errorf("%d sessions kept, want only the new one", len(sessions))
	}
}

// --- authenticating requests ---------------------------------------------------

func TestAuthenticateRejectsUnusableTokens(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	tokens := w.signIn(w.acme, admin)

	otherKey, _ := identityjwt.New(strings.Repeat("x", identityjwt.MinKeyLength), "", accessTTL)
	forged, _, _ := otherKey.Issue(app.AccessClaims{UserID: admin.id, TenantID: w.acme.ID, SessionID: uuid.New(), ScopeVersion: 1}, w.clock.Now())

	for name, token := range map[string]string{
		"empty":                 "",
		"garbage":               "not.a.token",
		"signed with other key": forged,
		"refresh token":         tokens.RefreshToken,
	} {
		_, err := w.authenticate.Execute(in(w.acme), token)
		if !errors.Is(err, domain.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v, want ErrInvalidAccessToken", name, err)
		}
	}

	// A valid token of one tenant opens nothing in another.
	_, err := w.authenticate.Execute(in(w.globex), tokens.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)

	w.clock.Advance(accessTTL)
	_, err = w.authenticate.Execute(in(w.acme), tokens.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)
}

// The token only says who is asking. Everything else is today's truth.
func TestAuthenticateSeesChangesImmediately(t *testing.T) {
	t.Run("disabled account", func(t *testing.T) {
		w := newWorld(t)
		admin := w.admin(w.acme, adminEmail)
		tokens := w.signIn(w.acme, admin)

		snap, _ := w.store.User(admin.id)
		snap.Status = domain.UserDisabled
		w.store.PutUser(snap)

		_, err := w.authenticate.Execute(in(w.acme), tokens.AccessToken)
		wantErr(t, err, domain.ErrInvalidAccessToken)
		_, err = w.refresh.Execute(in(w.acme), tokens.RefreshToken)
		wantErr(t, err, domain.ErrInvalidRefreshToken)
	})

	t.Run("changed access", func(t *testing.T) {
		w := newWorld(t)
		admin := w.admin(w.acme, adminEmail)
		tokens := w.signIn(w.acme, admin)

		snap, _ := w.store.User(admin.id)
		snap.ScopeVersion++
		w.store.PutUser(snap)

		// Not "invalid": the client is told to refresh, not to sign in again.
		_, err := w.authenticate.Execute(in(w.acme), tokens.AccessToken)
		wantErr(t, err, domain.ErrTokenStale)

		refreshed, err := w.refresh.Execute(in(w.acme), tokens.RefreshToken)
		if err != nil {
			t.Fatalf("refresh after a scope change: %v", err)
		}
		if _, err := w.authenticate.Execute(in(w.acme), refreshed.AccessToken); err != nil {
			t.Errorf("the refreshed token: %v", err)
		}
	})

	t.Run("user without roles", func(t *testing.T) {
		w := newWorld(t)
		w.admin(w.acme, adminEmail)
		nobody := w.member(w.acme, "nobody@acme.example", "")

		principal, _ := authz.From(w.as(w.acme, w.signIn(w.acme, nobody).AccessToken))
		if principal.Level != authz.Unranked || principal.FullAccess || len(principal.Permissions()) != 0 {
			t.Errorf("a user without roles must hold nothing: %+v", principal)
		}
	})
}

// --- sessions ------------------------------------------------------------------

func TestRefreshRotatesTheToken(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	first := w.signIn(w.acme, admin)

	w.clock.Advance(10 * time.Minute)
	second, err := w.refresh.Execute(in(w.acme), first.RefreshToken)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if second.RefreshToken == first.RefreshToken || second.AccessToken == first.AccessToken {
		t.Error("refreshing must issue new tokens")
	}
	if !second.RefreshExpiresAt.Equal(w.clock.Now().Add(policy.Session.TTL)) {
		t.Errorf("the session was not extended: expires %v", second.RefreshExpiresAt)
	}
	if !second.PasswordChangeRequired {
		t.Error("refreshing must not drop the pending password change")
	}

	before, _ := authz.From(w.as(w.acme, first.AccessToken))
	after, _ := authz.From(w.as(w.acme, second.AccessToken))
	if before.SessionID != after.SessionID {
		t.Error("refreshing must continue the same session")
	}
}

func TestRefreshToleratesALostResponse(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	first := w.signIn(w.acme, admin)

	lost, err := w.refresh.Execute(in(w.acme), first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	w.clock.Advance(policy.Session.ReuseGrace)
	retried, err := w.refresh.Execute(in(w.acme), first.RefreshToken)
	if err != nil {
		t.Fatalf("retry within the grace period: %v", err)
	}
	if retried.RefreshToken == lost.RefreshToken {
		t.Error("the retry handed out the token that was lost instead of a new one")
	}
	if _, err := w.authenticate.Execute(in(w.acme), retried.AccessToken); err != nil {
		t.Errorf("the retried access token: %v", err)
	}
}

func TestRefreshTokenReuseEndsTheSession(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	stolen := w.signIn(w.acme, admin)

	current, err := w.refresh.Execute(in(w.acme), stolen.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	w.clock.Advance(policy.Session.ReuseGrace + time.Second)

	_, err = w.refresh.Execute(in(w.acme), stolen.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)

	// The revocation was committed although the caller got an error: the
	// legitimate holder is signed out too, and has to sign in again.
	_, err = w.refresh.Execute(in(w.acme), current.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)
	_, err = w.authenticate.Execute(in(w.acme), current.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)

	sessions := w.store.SessionsOf(admin.id)
	if len(sessions) != 1 || sessions[0].RevokeReason != domain.RevokedReuseDetected {
		t.Errorf("the session is not marked as compromised: %+v", sessions)
	}
	w.wantActions(w.acme, "auth.refresh_token_reused")
}

func TestRefreshRejectsUnusableTokens(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	tokens := w.signIn(w.acme, admin)

	unknown := domain.RefreshToken{SessionID: uuid.New()}
	for name, token := range map[string]string{
		"empty":           "",
		"garbage":         "garbage",
		"access token":    tokens.AccessToken,
		"unknown session": unknown.String(),
	} {
		_, err := w.refresh.Execute(in(w.acme), token)
		if !errors.Is(err, domain.ErrInvalidRefreshToken) {
			t.Errorf("%s: got %v, want ErrInvalidRefreshToken", name, err)
		}
	}

	// Another tenant cannot even see the session, let alone revoke it.
	_, err := w.refresh.Execute(in(w.globex), tokens.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)

	// A guessed secret for a real session is reuse, and ends it.
	guess, _ := domain.ParseRefreshToken(tokens.RefreshToken)
	guess.Secret[0] ^= 0xff
	_, err = w.refresh.Execute(in(w.acme), guess.String())
	wantErr(t, err, domain.ErrInvalidRefreshToken)
	_, err = w.refresh.Execute(in(w.acme), tokens.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)
}

func TestRefreshAfterExpiry(t *testing.T) {
	w := newWorld(t)
	tokens := w.signIn(w.acme, w.admin(w.acme, adminEmail))

	w.clock.Advance(policy.Session.TTL)
	_, err := w.refresh.Execute(in(w.acme), tokens.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)
}

func TestLogout(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	phone, tablet := w.signIn(w.acme, admin), w.signIn(w.acme, admin)

	if err := w.logout.Execute(w.as(w.acme, phone.AccessToken)); err != nil {
		t.Fatalf("logout: %v", err)
	}
	// The access token dies with its session, not when it expires.
	_, err := w.authenticate.Execute(in(w.acme), phone.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)
	_, err = w.refresh.Execute(in(w.acme), phone.RefreshToken)
	wantErr(t, err, domain.ErrInvalidRefreshToken)
	w.wantActions(w.acme, "auth.logout")

	if _, err := w.authenticate.Execute(in(w.acme), tablet.AccessToken); err != nil {
		t.Errorf("signing out one device signed out another: %v", err)
	}
}

func TestLogoutAll(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	other := w.member(w.acme, "other@acme.example", "Amir")
	phone, tablet := w.signIn(w.acme, admin), w.signIn(w.acme, admin)
	bystander := w.signIn(w.acme, other)

	if err := w.logoutAll.Execute(w.as(w.acme, phone.AccessToken)); err != nil {
		t.Fatalf("logout all: %v", err)
	}
	for _, tokens := range []app.Tokens{phone, tablet} {
		_, err := w.authenticate.Execute(in(w.acme), tokens.AccessToken)
		wantErr(t, err, domain.ErrInvalidAccessToken)
		_, err = w.refresh.Execute(in(w.acme), tokens.RefreshToken)
		wantErr(t, err, domain.ErrInvalidRefreshToken)
	}
	if _, err := w.authenticate.Execute(in(w.acme), bystander.AccessToken); err != nil {
		t.Errorf("another user was signed out: %v", err)
	}
	w.wantActions(w.acme, "auth.logout_all")
}

// --- passwords -----------------------------------------------------------------

func TestChangePassword(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	here, elsewhere := w.signIn(w.acme, admin), w.signIn(w.acme, admin)

	err := w.changePassword.Execute(w.as(w.acme, here.AccessToken),
		app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: ownPassword})
	if err != nil {
		t.Fatalf("change password: %v", err)
	}

	user, _ := w.store.User(admin.id)
	if user.Status != domain.UserActive || user.MustChangePassword || user.PasswordHash == ownPassword {
		t.Errorf("the account was not activated, or the password not hashed: %+v", user)
	}
	// The device the change was made on stays signed in, with the same
	// token; every other device is signed out.
	principal, err := w.authenticate.Execute(in(w.acme), here.AccessToken)
	if err != nil || principal.PasswordChangeRequired {
		t.Errorf("this device after the change: %+v, %v", principal, err)
	}
	_, err = w.authenticate.Execute(in(w.acme), elsewhere.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)
	w.wantActions(w.acme, "auth.password_changed")

	_, err = w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: admin.password})
	wantErr(t, err, domain.ErrInvalidCredentials)
	tokens, err := w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: ownPassword})
	if err != nil || tokens.PasswordChangeRequired {
		t.Errorf("sign in with the new password: %+v, %v", tokens, err)
	}
}

func TestChangePasswordRefusals(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	ctx := w.as(w.acme, w.signIn(w.acme, admin).AccessToken)

	for name, tt := range map[string]struct {
		cmd  app.ChangePasswordCommand
		want error
	}{
		"too short":            {app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: "short"}, domain.ErrPasswordInvalid},
		"common":               {app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: "password123"}, domain.ErrPasswordInvalid},
		"built from the email": {app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: "aisha-is-my-password"}, domain.ErrPasswordInvalid},
		"same as the current":  {app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: admin.password}, domain.ErrPasswordInvalid},
	} {
		err := w.changePassword.Execute(ctx, tt.cmd)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
			continue
		}
		if e, _ := apperr.As(err); e.Fields["new_password"] == "" {
			t.Errorf("%s: the error does not say what is wrong with new_password", name)
		}
	}
	if user, _ := w.store.User(admin.id); !user.MustChangePassword || user.FailedLogins != 0 {
		t.Errorf("refused changes altered the account: %+v", user)
	}

	err := w.changePassword.Execute(in(w.acme), app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: ownPassword})
	wantErr(t, err, domain.ErrInvalidAccessToken)
}

// A stolen access token must not be a way to guess the password without
// limit: wrong guesses count like failed sign-ins.
func TestChangePasswordCountsWrongCurrentPassword(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	ctx := w.as(w.acme, w.signIn(w.acme, admin).AccessToken)
	guess := app.ChangePasswordCommand{CurrentPassword: "a guess", NewPassword: ownPassword}

	for range policy.Lockout.MaxFailedLogins {
		wantErr(t, w.changePassword.Execute(ctx, guess), domain.ErrCurrentPasswordIncorrect)
	}
	w.wantActions(w.acme, "auth.password_change_rejected", "auth.password_change_rejected", "auth.password_change_rejected")

	// Locked now: the right password is refused as well, here and at sign-in.
	err := w.changePassword.Execute(ctx, app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: ownPassword})
	wantErr(t, err, domain.ErrCurrentPasswordIncorrect)
	_, err = w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: admin.password})
	wantErr(t, err, domain.ErrInvalidCredentials)

	w.clock.Advance(policy.Lockout.LockDuration)
	err = w.changePassword.Execute(ctx, app.ChangePasswordCommand{CurrentPassword: admin.password, NewPassword: ownPassword})
	if err != nil {
		t.Errorf("after the lock expired: %v", err)
	}
}

func TestPasswordReset(t *testing.T) {
	w := newWorld(t)
	admin, tokens := w.activated(w.acme, w.admin(w.acme, adminEmail))

	if err := w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: strings.ToUpper(admin.identifier)}); err != nil {
		t.Fatalf("request reset: %v", err)
	}
	notices := w.sender.Notices()
	if len(notices) != 1 {
		t.Fatalf("%d notices sent, want 1", len(notices))
	}
	notice := notices[0]
	if notice.Email != adminEmail || notice.TenantSlug != "acme" || !notice.ExpiresAt.Equal(w.clock.Now().Add(policy.ResetTTL)) {
		t.Errorf("unexpected notice: %+v", notice)
	}
	w.wantActions(w.acme, "auth.password_reset_requested")

	const fresh = "a brand new password"

	// A rejected password does not burn the token: the user can try again.
	err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: notice.Token, NewPassword: "short"})
	wantErr(t, err, domain.ErrPasswordInvalid)
	// The token belongs to its tenant.
	err = w.resetPassword.Execute(in(w.globex), app.ResetPasswordCommand{Token: notice.Token, NewPassword: fresh})
	wantErr(t, err, domain.ErrInvalidResetToken)

	if err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: notice.Token, NewPassword: fresh}); err != nil {
		t.Fatalf("reset: %v", err)
	}
	w.wantActions(w.acme, "auth.password_reset")

	// Whoever knew the old password is signed out everywhere.
	_, err = w.authenticate.Execute(in(w.acme), tokens.AccessToken)
	wantErr(t, err, domain.ErrInvalidAccessToken)
	_, err = w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: admin.password})
	wantErr(t, err, domain.ErrInvalidCredentials)
	if _, err := w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: fresh}); err != nil {
		t.Errorf("sign in with the reset password: %v", err)
	}

	err = w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: notice.Token, NewPassword: "yet another password"})
	wantErr(t, err, domain.ErrInvalidResetToken)
}

func TestPasswordResetLiftsALock(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	for range policy.Lockout.MaxFailedLogins {
		_, _ = w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: "guess"})
	}

	if err := w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier}); err != nil {
		t.Fatal(err)
	}
	token := w.sender.Notices()[0].Token
	if err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: token, NewPassword: ownPassword}); err != nil {
		t.Fatalf("reset while locked: %v", err)
	}
	tokens, err := w.login.Execute(in(w.acme), app.LoginCommand{Identifier: admin.identifier, Password: ownPassword})
	if err != nil || tokens.PasswordChangeRequired {
		t.Errorf("sign in after the reset: %+v, %v", tokens, err)
	}
}

func TestPasswordResetTokenLifetime(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)

	_ = w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier})
	_ = w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier})
	notices := w.sender.Notices()
	if len(notices) != 2 || notices[0].Token == notices[1].Token {
		t.Fatalf("unexpected notices: %+v", notices)
	}
	// Only the newest message works.
	err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: notices[0].Token, NewPassword: ownPassword})
	wantErr(t, err, domain.ErrInvalidResetToken)

	w.clock.Advance(policy.ResetTTL)
	err = w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: notices[1].Token, NewPassword: ownPassword})
	wantErr(t, err, domain.ErrInvalidResetToken)

	for _, token := range []string{"", "made-up-token"} {
		err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: token, NewPassword: ownPassword})
		wantErr(t, err, domain.ErrInvalidResetToken)
	}
}

// Asking for a reset must not reveal whether an account exists.
func TestRequestPasswordResetIsSilent(t *testing.T) {
	w := newWorld(t)
	w.admin(w.acme, adminEmail)
	disabled := w.member(w.acme, "gone@acme.example", "")
	snap, _ := w.store.User(disabled.id)
	snap.Status = domain.UserDisabled
	w.store.PutUser(snap)
	records := len(w.store.Audit().Records(w.acme.ID))

	for _, identifier := range []string{"nobody@acme.example", "not an identifier", "", disabled.identifier} {
		if err := w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: identifier}); err != nil {
			t.Errorf("request for %q: %v, want silence", identifier, err)
		}
	}
	// An account of another tenant is unknown here.
	if err := w.requestReset.Execute(in(w.globex), app.RequestResetCommand{Identifier: adminEmail}); err != nil {
		t.Errorf("request in another tenant: %v", err)
	}
	if n := len(w.sender.Notices()); n != 0 {
		t.Errorf("%d notices were sent for accounts that cannot be reset", n)
	}
	if got := len(w.store.Audit().Records(w.acme.ID)); got != records {
		t.Errorf("%d audit entries for requests that did nothing", got-records)
	}
}

// A stranger who knows an address can neither fill the inbox nor take the
// last link away from its owner.
func TestPasswordResetsAreLimitedPerAccount(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	for range 8 {
		if err := w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier, Locale: "ar"}); err != nil {
			t.Fatal(err)
		}
		w.clock.Advance(time.Minute)
	}
	notices := w.sender.Notices()
	if len(notices) != 5 {
		t.Fatalf("%d notices, want 5", len(notices))
	}
	last := notices[4]
	if last.Locale != "ar" || last.FullName != "Aisha Admin" || last.Company != "Acme" || last.UserID != admin.id {
		t.Errorf("notice: %+v", last)
	}
	if err := w.resetPassword.Execute(in(w.acme), app.ResetPasswordCommand{Token: last.Token, NewPassword: ownPassword}); err != nil {
		t.Errorf("the last link: %v", err)
	}
	if told := w.sender.Changed(); len(told) != 1 || told[0].Token != "" || told[0].Email != adminEmail {
		t.Errorf("the owner was told: %+v", told)
	}
	w.clock.Advance(time.Hour)
	if _ = w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier}); len(w.sender.Notices()) != 6 {
		t.Error("nothing was sent an hour later")
	}
}

func TestRequestPasswordResetReportsDeliveryFailure(t *testing.T) {
	w := newWorld(t)
	admin := w.admin(w.acme, adminEmail)
	w.sender.Err = errors.New("gateway down")

	if err := w.requestReset.Execute(in(w.acme), app.RequestResetCommand{Identifier: admin.identifier}); err == nil {
		t.Error("a failed delivery was reported as success")
	} else if _, classified := apperr.As(err); classified {
		t.Errorf("a delivery failure is an internal error, got %v", err)
	}
}

// --- profile -------------------------------------------------------------------

func TestGetProfile(t *testing.T) {
	w := newWorld(t)
	w.admin(w.acme, adminEmail)
	manager := w.member(w.acme, "manager@acme.example", "Camp Manager")

	profile, err := w.profile.Execute(w.as(w.acme, w.signIn(w.acme, manager).AccessToken))
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if profile.User.ID != manager.id || profile.User.Email != manager.identifier {
		t.Errorf("unexpected user: %+v", profile.User)
	}
	if len(profile.Roles) != 1 || profile.Roles[0].RoleName != "Camp Manager" || profile.Roles[0].ScopeType != domain.ScopeCamp ||
		profile.Roles[0].ScopeID != uuid.Nil {
		t.Errorf("unexpected roles: %+v", profile.Roles)
	}
	if !slices.Contains(profile.Permissions, authz.TaskSubmitTest) || slices.Contains(profile.Permissions, authz.TaskCreate) ||
		slices.Contains(profile.Permissions, authz.RoleManage) {
		t.Errorf("unexpected permissions: %v", profile.Permissions)
	}
	if !slices.IsSorted(profile.Permissions) {
		t.Errorf("permissions are not sorted: %v", profile.Permissions)
	}

	_, err = w.profile.Execute(in(w.acme))
	wantErr(t, err, domain.ErrInvalidAccessToken)
}

// --- roles ---------------------------------------------------------------------

func shiftLead(level int, permissions ...string) app.RoleCommand {
	return app.RoleCommand{
		RoleAttributes: domain.RoleAttributes{Name: "Shift Lead", Description: "Leads a shift.", Level: level, ScopeType: "camp"},
		Permissions:    permissions,
	}
}

func TestDefaultRolesAreListedBySeniority(t *testing.T) {
	w := newWorld(t)
	_, tokens := w.activated(w.acme, w.admin(w.acme, adminEmail))

	roles, err := w.roles.List(w.as(w.acme, tokens.AccessToken))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var names []string
	for _, role := range roles {
		names = append(names, role.Snapshot().Name)
	}
	want := []string{"Company Admin", "GPM", "Sector GM", "Region Supervisor", "Field Test Engineer", "Camp Manager", "QMS Inspector", "Amir", "Contractor Admin"}
	if !slices.Equal(names, want) {
		t.Errorf("roles = %v\nwant   %v", names, want)
	}
}

func TestCreateRole(t *testing.T) {
	w := newWorld(t)
	_, tokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	ctx := w.as(w.acme, tokens.AccessToken)

	role, err := w.createRole.Execute(ctx, shiftLead(42, "task.create", "checklist.submit"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := w.roles.Get(ctx, role.ID())
	if err != nil || got.Snapshot().Name != "Shift Lead" || len(got.Permissions()) != 2 {
		t.Errorf("stored role: %+v, %v", got, err)
	}
	records := w.store.Audit().Records(w.acme.ID)
	last := records[len(records)-1]
	if last.Action != "role.created" || last.EntityID != role.ID() || last.After == nil || last.Before != nil {
		t.Errorf("unexpected audit entry: %+v", last)
	}

	_, err = w.createRole.Execute(ctx, app.RoleCommand{
		RoleAttributes: domain.RoleAttributes{Name: "  shift LEAD ", Level: 43, ScopeType: "camp"},
	})
	wantErr(t, err, domain.ErrRoleNameTaken)

	_, err = w.createRole.Execute(ctx, shiftLead(0))
	wantErr(t, err, domain.ErrRoleInvalid)
	_, err = w.createRole.Execute(in(w.acme), shiftLead(42))
	wantErr(t, err, domain.ErrInvalidAccessToken)
}

// Role management must not be a way to climb: nobody creates a role above
// their own, or hands out what they do not hold.
func TestRoleGuardsForANonAdministrator(t *testing.T) {
	w := newWorld(t)
	w.admin(w.acme, adminEmail)
	_, tokens := w.activated(w.acme, w.member(w.acme, "gpm@acme.example", "GPM"))
	ctx := w.as(w.acme, tokens.AccessToken) // level 10; holds role.manage but not pilgrim.request.create

	t.Run("create", func(t *testing.T) {
		_, err := w.createRole.Execute(ctx, shiftLead(9, "task.create"))
		wantErr(t, err, domain.ErrRoleOutranksActor)
		_, err = w.createRole.Execute(ctx, shiftLead(20, "task.create", "pilgrim.request.create"))
		wantErr(t, err, domain.ErrPermissionNotHeld)

		if _, err := w.createRole.Execute(ctx, shiftLead(10, "task.create", "role.manage")); err != nil {
			t.Errorf("a peer role with held permissions: %v", err)
		}
	})

	t.Run("the administrator role is out of reach", func(t *testing.T) {
		admin := w.roleNamed(w.acme, "Company Admin")
		_, err := w.updateRole.Execute(ctx, admin.ID(), domain.RoleAttributes{Name: "Mine now", Level: 0, ScopeType: "company"})
		wantErr(t, err, domain.ErrRoleOutranksActor)
		_, err = w.setPermissions.Execute(ctx, admin.ID(), nil)
		wantErr(t, err, domain.ErrRoleOutranksActor)
		wantErr(t, w.deleteRole.Execute(ctx, admin.ID()), domain.ErrRoleOutranksActor)
	})

	t.Run("a role cannot be moved above its editor", func(t *testing.T) {
		amir := w.roleNamed(w.acme, "Amir")
		_, err := w.updateRole.Execute(ctx, amir.ID(), domain.RoleAttributes{Name: "Amir", Level: 5, ScopeType: "camp"})
		wantErr(t, err, domain.ErrRoleOutranksActor)
		if got := w.roleNamed(w.acme, "Amir").Level(); got != 50 {
			t.Errorf("the refused update moved the role to level %d", got)
		}
	})
}

func TestSetPermissionsGrantGuard(t *testing.T) {
	w := newWorld(t)
	_, adminTokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	_, gpmTokens := w.activated(w.acme, w.member(w.acme, "gpm@acme.example", "GPM"))
	adminCtx, gpmCtx := w.as(w.acme, adminTokens.AccessToken), w.as(w.acme, gpmTokens.AccessToken)
	amir := w.roleNamed(w.acme, "Amir")

	// The administrator gives Amir something the GPM does not hold.
	if _, err := w.setPermissions.Execute(adminCtx, amir.ID(), []string{"checklist.submit", "pilgrim.request.create"}); err != nil {
		t.Fatalf("administrator: %v", err)
	}

	// The GPM may keep it, and may take it away...
	role, err := w.setPermissions.Execute(gpmCtx, amir.ID(), []string{"pilgrim.request.create", "task.create"})
	if err != nil {
		t.Fatalf("keeping a permission the editor does not hold: %v", err)
	}
	if got := role.Permissions(); !slices.Equal(got, []authz.Permission{authz.PilgrimRequestCreate, authz.TaskCreate}) {
		t.Errorf("permissions = %v", got)
	}
	if _, err := w.setPermissions.Execute(gpmCtx, amir.ID(), []string{"task.create"}); err != nil {
		t.Fatalf("removing a permission the editor does not hold: %v", err)
	}
	// ...but may not hand it out.
	_, err = w.setPermissions.Execute(gpmCtx, amir.ID(), []string{"task.create", "pilgrim.request.create"})
	wantErr(t, err, domain.ErrPermissionNotHeld)
	if got := w.roleNamed(w.acme, "Amir").Permissions(); !slices.Equal(got, []authz.Permission{authz.TaskCreate}) {
		t.Errorf("a refused change altered the role: %v", got)
	}

	_, err = w.setPermissions.Execute(adminCtx, amir.ID(), []string{"task.create", "task.fly"})
	wantErr(t, err, domain.ErrRoleInvalid)
	_, err = w.setPermissions.Execute(adminCtx, uuid.New(), nil)
	wantErr(t, err, domain.ErrRoleNotFound)
}

// Changing what a role grants changes what its holders may do, at once.
func TestSetPermissionsTakesEffectImmediately(t *testing.T) {
	w := newWorld(t)
	_, adminTokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	amirUser, amirTokens := w.activated(w.acme, w.member(w.acme, "amir@acme.example", "Amir"))
	adminCtx := w.as(w.acme, adminTokens.AccessToken)
	amir := w.roleNamed(w.acme, "Amir")

	if _, err := w.setPermissions.Execute(adminCtx, amir.ID(), []string{"checklist.submit"}); err != nil {
		t.Fatal(err)
	}
	w.wantActions(w.acme, "role.permissions_changed")
	records := w.store.Audit().Records(w.acme.ID)
	last := records[len(records)-1]
	if last.Before == nil || last.After == nil || last.Details["removed"] == nil {
		t.Errorf("the audit entry must carry before, after and the difference: %+v", last)
	}

	// The holder's token says "your access changed", and a refresh picks the
	// new permissions up.
	_, err := w.authenticate.Execute(in(w.acme), amirTokens.AccessToken)
	wantErr(t, err, domain.ErrTokenStale)
	refreshed, err := w.refresh.Execute(in(w.acme), amirTokens.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	principal, _ := authz.From(w.as(w.acme, refreshed.AccessToken))
	if principal.UserID != amirUser.id || principal.Can(authz.QMSIssueCreate) || !principal.Can(authz.ChecklistSubmit) {
		t.Errorf("the holder's permissions did not follow the role: %v", principal.Permissions())
	}
	// Someone who does not hold the role is not disturbed.
	if _, err := w.authenticate.Execute(in(w.acme), adminTokens.AccessToken); err != nil {
		t.Errorf("the administrator's token: %v", err)
	}

	// Setting the same permissions again changes nothing and disturbs nobody.
	before := len(w.store.Audit().Records(w.acme.ID))
	if _, err := w.setPermissions.Execute(adminCtx, amir.ID(), []string{"checklist.submit"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.authenticate.Execute(in(w.acme), refreshed.AccessToken); err != nil {
		t.Errorf("a no-op made the holder's token stale: %v", err)
	}
	if got := len(w.store.Audit().Records(w.acme.ID)); got != before {
		t.Errorf("a no-op was audited %d times", got-before)
	}
}

func TestUpdateRole(t *testing.T) {
	w := newWorld(t)
	_, tokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	w.member(w.acme, "amir@acme.example", "Amir")
	ctx := w.as(w.acme, tokens.AccessToken)
	inspector, amir := w.roleNamed(w.acme, "QMS Inspector"), w.roleNamed(w.acme, "Amir")

	updated, err := w.updateRole.Execute(ctx, inspector.ID(),
		domain.RoleAttributes{Name: "Quality Inspector", Description: "Inspects.", Level: 44, ScopeType: "region"})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if s := updated.Snapshot(); s.Name != "Quality Inspector" || s.Level != 44 || s.ScopeType != domain.ScopeRegion || len(s.Permissions) != 4 {
		t.Errorf("unexpected role after update: %+v", s)
	}
	w.wantActions(w.acme, "role.updated")

	_, err = w.updateRole.Execute(ctx, amir.ID(), domain.RoleAttributes{Name: "gpm", Level: 50, ScopeType: "tent"})
	wantErr(t, err, domain.ErrRoleNameTaken)

	// Existing assignments point at nodes of the old kind.
	_, err = w.updateRole.Execute(ctx, amir.ID(), domain.RoleAttributes{Name: "Amir", Level: 50, ScopeType: "region"})
	wantErr(t, err, domain.ErrRoleInUse)
	// Anything else about a role in use may change.
	if _, err := w.updateRole.Execute(ctx, amir.ID(), domain.RoleAttributes{Name: "Emir", Level: 51, ScopeType: "tent"}); err != nil {
		t.Errorf("renaming a role in use: %v", err)
	}

	admin := w.roleNamed(w.acme, "Company Admin")
	_, err = w.updateRole.Execute(ctx, admin.ID(), domain.RoleAttributes{Name: "Company Admin", Level: 1, ScopeType: "company"})
	wantErr(t, err, domain.ErrRoleProtected)
	if _, err := w.updateRole.Execute(ctx, admin.ID(), domain.RoleAttributes{Name: "Owner", Level: 0, ScopeType: "company"}); err != nil {
		t.Errorf("renaming the administrator role: %v", err)
	}

	_, err = w.updateRole.Execute(ctx, uuid.New(), domain.RoleAttributes{Name: "Ghost", Level: 5, ScopeType: "camp"})
	wantErr(t, err, domain.ErrRoleNotFound)
}

func TestDeleteRole(t *testing.T) {
	w := newWorld(t)
	_, tokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	w.member(w.acme, "amir@acme.example", "Amir")
	ctx := w.as(w.acme, tokens.AccessToken)

	// A role somebody holds stays.
	wantErr(t, w.deleteRole.Execute(ctx, w.roleNamed(w.acme, "Amir").ID()), domain.ErrRoleInUse)
	// Without its administrator role a tenant could never be administered
	// again, so it stays even if (impossibly) nobody held it.
	wantErr(t, w.deleteRole.Execute(ctx, w.roleNamed(w.acme, "Company Admin").ID()), domain.ErrRoleProtected)

	unused := w.roleNamed(w.acme, "Contractor Admin")
	if err := w.deleteRole.Execute(ctx, unused.ID()); err != nil {
		t.Fatalf("delete an unused role: %v", err)
	}
	_, err := w.roles.Get(ctx, unused.ID())
	wantErr(t, err, domain.ErrRoleNotFound)
	w.wantActions(w.acme, "role.deleted")
	records := w.store.Audit().Records(w.acme.ID)
	if last := records[len(records)-1]; last.Before == nil || last.After != nil {
		t.Errorf("a deletion is audited with what was deleted: %+v", last)
	}

	wantErr(t, w.deleteRole.Execute(ctx, unused.ID()), domain.ErrRoleNotFound)
}

// Another company's roles do not exist, whatever id is asked for.
func TestRolesAreConfinedToTheTenant(t *testing.T) {
	w := newWorld(t)
	_, acmeTokens := w.activated(w.acme, w.admin(w.acme, adminEmail))
	w.admin(w.globex, "admin@globex.example")
	ctx := w.as(w.acme, acmeTokens.AccessToken)
	foreign := w.roleNamed(w.globex, "Amir")

	_, err := w.roles.Get(ctx, foreign.ID())
	wantErr(t, err, domain.ErrRoleNotFound)
	_, err = w.updateRole.Execute(ctx, foreign.ID(), domain.RoleAttributes{Name: "Taken over", Level: 50, ScopeType: "camp"})
	wantErr(t, err, domain.ErrRoleNotFound)
	_, err = w.setPermissions.Execute(ctx, foreign.ID(), nil)
	wantErr(t, err, domain.ErrRoleNotFound)
	wantErr(t, w.deleteRole.Execute(ctx, foreign.ID()), domain.ErrRoleNotFound)

	if got := w.roleNamed(w.globex, "Amir").Snapshot(); got.Name != "Amir" || len(got.Permissions) != 5 {
		t.Errorf("another tenant's role was changed: %+v", got)
	}
	roles, _ := w.roles.List(ctx)
	for _, role := range roles {
		if role.Snapshot().TenantID != w.acme.ID {
			t.Errorf("the list shows a role of another tenant: %+v", role.Snapshot())
		}
	}
}
