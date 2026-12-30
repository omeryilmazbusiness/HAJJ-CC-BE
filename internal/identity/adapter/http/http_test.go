package http_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	identityhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/http"
	identityjwt "github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/adapter/jwt"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/identitytest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

const (
	tenantHeader = "X-Tenant"
	ownPassword  = "a password of my own"
	adminEmail   = "aisha@acme.example"
)

var policy = app.Policy{
	Lockout:  domain.LockoutPolicy{MaxFailedLogins: 5, LockDuration: 15 * time.Minute},
	Session:  domain.SessionPolicy{TTL: 24 * time.Hour, RememberTTL: 30 * 24 * time.Hour, ReuseGrace: 30 * time.Second},
	ResetTTL: 30 * time.Minute,
}

// api is the identity module behind its real HTTP adapter, on in-memory
// stores.
type api struct {
	t       *testing.T
	handler http.Handler
	store   *identitytest.Store
	clock   *identitytest.Clock
	sender  *identitytest.ResetSender
	hasher  *identitytest.Hasher
	photos  *identitytest.Photos
	tenants map[string]tenantctx.Tenant

	addAdmin *app.AddAdministrator
}

type options struct {
	// credentialsPerMinute limits the routes that accept secrets; 0 disables.
	credentialsPerMinute int
	// withoutPasswordReset leaves the reset routes out, as when no delivery
	// channel is configured.
	withoutPasswordReset bool
}

func newAPI(t *testing.T, opts options) *api {
	t.Helper()
	store, clock := identitytest.NewStore(), identitytest.NewClock()
	hasher, sender := &identitytest.Hasher{}, &identitytest.ResetSender{}
	tokens, err := identityjwt.New(strings.Repeat("k", identityjwt.MinKeyLength), "", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	users, sessions, resets, roles, log := store.Users(), store.Sessions(), store.Resets(), store.Roles(), store.Audit()
	login, err := app.NewLogin(store, users, sessions, hasher, tokens, log, policy, clock.Now)
	if err != nil {
		t.Fatal(err)
	}

	a := &api{
		t: t, store: store, clock: clock, sender: sender, hasher: hasher,
		tenants: map[string]tenantctx.Tenant{
			"acme":   {ID: uuid.Must(uuid.NewV7()), Slug: "acme", Name: "Acme Hajj Services"},
			"globex": {ID: uuid.Must(uuid.NewV7()), Slug: "globex", Name: "Globex"},
		},
		photos:   identitytest.NewPhotos(),
		addAdmin: app.NewAddAdministrator(store, users, roles, hasher, log, clock.Now),
	}

	rsp := httpx.NewResponder(slog.New(slog.NewTextHandler(io.Discard, nil)))
	authenticate := app.NewAuthenticate(store, tokens, users, clock.Now)
	var limiter *httpx.RateLimiter
	if opts.credentialsPerMinute > 0 {
		limiter = httpx.NewRateLimiter(opts.credentialsPerMinute, opts.credentialsPerMinute, clock.Now)
	}
	guards := identityhttp.Guards{
		Tenant:          a.requireTenant(rsp),
		Authenticated:   identityhttp.Authenticate(rsp, authenticate, false),
		Session:         identityhttp.Authenticate(rsp, authenticate, true),
		CredentialLimit: httpx.RateLimit(rsp, limiter, httpx.ByClientIP),
	}

	mux := http.NewServeMux()
	identityhttp.NewAuthHandler(rsp, login,
		app.NewRefreshSession(store, sessions, users, tokens, log, policy, clock.Now),
		app.NewLogout(store, sessions, log, clock.Now),
		app.NewLogoutAll(store, sessions, log, clock.Now),
		app.NewChangePassword(store, users, sessions, hasher, log, policy, clock.Now),
	).Register(mux, guards)
	identityhttp.NewProfileHandler(rsp, app.NewGetProfile(store, users), app.NewGetSuperiors(store, users), a.photos).Register(mux, guards)
	staffDeps := app.StaffDeps{
		Tx: store, Users: users, Roles: roles, Sessions: sessions, Resets: resets, Links: store.Links(), Directory: store.Directory(),
		Hasher: hasher, Log: log, Now: clock.Now,
	}
	staff, err := app.NewStaff(staffDeps)
	if err != nil {
		t.Fatal(err)
	}
	photos, err := app.NewPhotos(staffDeps, a.photos, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	identityhttp.NewUserHandler(rsp, staff, a.photos).Register(mux, guards)
	identityhttp.NewPhotoHandler(rsp, photos, a.photos).Register(mux, guards, httpx.RateLimit(rsp, nil, httpx.ByClientIP))
	identityhttp.NewRoleHandler(rsp,
		app.NewCreateRole(store, roles, log, clock.Now),
		app.NewUpdateRole(store, roles, log, clock.Now),
		app.NewSetRolePermissions(store, roles, log, clock.Now),
		app.NewDeleteRole(store, roles, log, clock.Now),
		app.NewRoleQueries(store, roles),
	).Register(mux, guards)
	if !opts.withoutPasswordReset {
		identityhttp.NewPasswordResetHandler(rsp,
			app.NewRequestPasswordReset(store, users, resets, sender, log, policy, clock.Now),
			app.NewResetPassword(store, users, resets, sessions, hasher, sender, log, clock.Now),
		).Register(mux, guards)
	}

	a.handler = httpx.Chain(rsp.Routes(mux), httpx.RequestID(), httpx.RequestInfo(httpx.NewClientIPResolver(nil)))
	return a
}

// requireTenant stands in for the tenancy module's middleware: it resolves
// the X-Tenant header against the tenants of the test.
func (a *api) requireTenant(rsp *httpx.Responder) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tenant, ok := a.tenants[r.Header.Get(tenantHeader)]
			if !ok {
				rsp.Error(w, r, apperr.NotFound("tenant_not_found", "Tenant not found."))
				return
			}
			next.ServeHTTP(w, r.WithContext(tenantctx.With(r.Context(), tenant)))
		})
	}
}

type response struct {
	status int
	header http.Header
	body   map[string]any
}

func (r response) str(key string) string {
	s, _ := r.body[key].(string)
	return s
}

func (r response) fields() map[string]any {
	fields, _ := r.body["errors"].(map[string]any)
	return fields
}

type request struct {
	method, path string
	body         string
	tenant       string // defaults to acme
	token        string
}

func (a *api) do(in request) response {
	a.t.Helper()
	req := httptest.NewRequest(in.method, in.path, strings.NewReader(in.body))
	req.RemoteAddr = "203.0.113.7:51000"
	tenant := in.tenant
	if tenant == "" {
		tenant = "acme"
	}
	req.Header.Set(tenantHeader, tenant)
	if in.token != "" {
		req.Header.Set("Authorization", "Bearer "+in.token)
	}
	rec := httptest.NewRecorder()
	a.handler.ServeHTTP(rec, req)

	out := response{status: rec.Code, header: rec.Header()}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out.body); err != nil {
			a.t.Fatalf("%s %s: response is not JSON: %v\n%s", in.method, in.path, err, rec.Body)
		}
	}
	return out
}

func (a *api) want(res response, status int, code string) {
	a.t.Helper()
	if res.status != status || res.str("code") != code {
		a.t.Fatalf("status %d code %q, want %d %q (%v)", res.status, res.str("code"), status, code, res.body)
	}
}

type account struct {
	id         uuid.UUID
	identifier string
	password   string
}

func (a *api) admin(tenant, email string) account {
	a.t.Helper()
	created, err := a.addAdmin.Execute(context.Background(), app.AddAdministratorCommand{
		TenantID: a.tenants[tenant].ID, FullName: "Aisha Admin", Email: email,
	})
	if err != nil {
		a.t.Fatalf("add administrator: %v", err)
	}
	return account{id: created.UserID, identifier: email, password: created.TemporaryPassword}
}

// member stores a user holding the named role, as user provisioning (a later
// module) will.
func (a *api) member(email, roleName string) account {
	a.t.Helper()
	const password = "temporary-secret"
	tenantID := a.tenants["acme"].ID
	hash, _ := a.hasher.Hash(password)
	user, err := domain.NewUser(domain.NewUserParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Email: email, FullName: "Staff Member",
		PasswordHash: hash, Now: a.clock.Now(),
	})
	if err != nil {
		a.t.Fatal(err)
	}
	err = a.store.WithinTenantTx(context.Background(), tenantID, func(ctx context.Context) error {
		if err := a.store.Users().Insert(ctx, user); err != nil {
			return err
		}
		roles, err := a.store.Roles().List(ctx)
		if err != nil {
			return err
		}
		for _, role := range roles {
			if role.Snapshot().Name == roleName {
				return a.store.Roles().Assign(ctx, domain.RoleAssignment{
					ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, UserID: user.ID(), RoleID: role.ID(), CreatedAt: a.clock.Now(),
				})
			}
		}
		return nil
	})
	if err != nil {
		a.t.Fatalf("add member: %v", err)
	}
	return account{id: user.ID(), identifier: email, password: password}
}

func (a *api) login(acct account) response {
	a.t.Helper()
	res := a.do(request{method: http.MethodPost, path: "/api/v1/auth/login",
		body: `{"identifier":"` + acct.identifier + `","password":"` + acct.password + `"}`})
	if res.status != http.StatusOK {
		a.t.Fatalf("login as %s: status %d, body %v", acct.identifier, res.status, res.body)
	}
	return res
}

// signedIn signs the account in and replaces its temporary password, and
// returns an access token that may use the whole API.
func (a *api) signedIn(acct account) (token string, tokens response) {
	a.t.Helper()
	tokens = a.login(acct)
	token = tokens.str("access_token")
	res := a.do(request{method: http.MethodPost, path: "/api/v1/auth/password/change", token: token,
		body: `{"current_password":"` + acct.password + `","new_password":"` + ownPassword + `"}`})
	if res.status != http.StatusNoContent {
		a.t.Fatalf("activate %s: status %d, body %v", acct.identifier, res.status, res.body)
	}
	return token, tokens
}

func (a *api) roleID(token, name string) string {
	a.t.Helper()
	res := a.do(request{method: http.MethodGet, path: "/api/v1/roles", token: token})
	for _, item := range res.body["items"].([]any) {
		if role := item.(map[string]any); role["name"] == name {
			return role["id"].(string)
		}
	}
	a.t.Fatalf("no role named %q in %v", name, res.body)
	return ""
}

// --- signing in ----------------------------------------------------------------

func TestLogin(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)

	res := a.login(admin)
	for _, key := range []string{"access_token", "refresh_token", "access_expires_at", "refresh_expires_at"} {
		if res.str(key) == "" {
			t.Errorf("the response lacks %q: %v", key, res.body)
		}
	}
	if res.str("token_type") != "Bearer" || res.body["password_change_required"] != true {
		t.Errorf("unexpected body: %v", res.body)
	}
	// Tokens are secrets: nothing between the server and the app may keep them.
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if len(res.body) != 6 {
		t.Errorf("the response has %d fields, want exactly the 6 documented ones: %v", len(res.body), res.body)
	}
}

func TestLoginRefusals(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	login := func(body, tenant string) response {
		return a.do(request{method: http.MethodPost, path: "/api/v1/auth/login", body: body, tenant: tenant})
	}

	refused := []response{
		login(`{"identifier":"`+admin.identifier+`","password":"wrong"}`, ""),
		login(`{"identifier":"nobody@acme.example","password":"`+admin.password+`"}`, ""),
		login(`{"identifier":"","password":""}`, ""),
		login(`{}`, ""),
		// The right credentials, addressed to another company.
		login(`{"identifier":"`+admin.identifier+`","password":"`+admin.password+`"}`, "globex"),
	}
	for i, res := range refused {
		a.want(res, http.StatusUnauthorized, "invalid_credentials")
		// Every refusal is the same document: nothing tells them apart.
		if res.str("detail") != refused[0].str("detail") || res.fields() != nil {
			t.Errorf("refusal %d differs from the others: %v", i, res.body)
		}
	}

	a.want(login(`{"identifier":"a@b.co","password":"x","role":"admin"}`, ""), http.StatusBadRequest, "invalid_json")
	a.want(login(`not json`, ""), http.StatusBadRequest, "invalid_json")
	a.want(login(`{"identifier":"a@b.co","password":"x"}`, "nowhere"), http.StatusNotFound, "tenant_not_found")
}

func TestCredentialRoutesAreRateLimited(t *testing.T) {
	a := newAPI(t, options{credentialsPerMinute: 3})
	admin := a.admin("acme", adminEmail)
	attempt := func(path, body string) response {
		return a.do(request{method: http.MethodPost, path: path, body: body})
	}
	guess := `{"identifier":"` + admin.identifier + `","password":"guess"}`

	for range 3 {
		a.want(attempt("/api/v1/auth/login", guess), http.StatusUnauthorized, "invalid_credentials")
	}
	res := attempt("/api/v1/auth/login", guess)
	a.want(res, http.StatusTooManyRequests, "rate_limited")
	if res.header.Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	// The budget is shared by every route that takes a secret, so an
	// attacker cannot move on to the next one.
	a.want(attempt("/api/v1/auth/refresh", `{"refresh_token":"x"}`), http.StatusTooManyRequests, "rate_limited")
	a.want(attempt("/api/v1/auth/password/forgot", `{"identifier":"x"}`), http.StatusTooManyRequests, "rate_limited")
	a.want(attempt("/api/v1/auth/password/reset", `{"token":"x","new_password":"x"}`), http.StatusTooManyRequests, "rate_limited")
	a.want(attempt("/api/v1/auth/password/change", `{}`), http.StatusTooManyRequests, "rate_limited")
	// The limiter ran before anything was counted against the account.
	if user, _ := a.store.User(admin.id); user.FailedLogins != 3 {
		t.Errorf("%d failed sign-ins recorded, want the 3 that got through", user.FailedLogins)
	}

	a.clock.Advance(time.Minute)
	if res := a.login(admin); res.status != http.StatusOK {
		t.Errorf("after the window: status %d", res.status)
	}
}

// --- authenticated requests ------------------------------------------------------

func TestBearerAuthentication(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	a.admin("globex", "admin@globex.example")
	token, tokens := a.signedIn(admin)

	me := func(token, tenant string) response {
		return a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token, tenant: tenant})
	}
	if res := me(token, ""); res.status != http.StatusOK {
		t.Fatalf("a valid token: status %d, body %v", res.status, res.body)
	}

	for name, res := range map[string]response{
		"no token":             me("", ""),
		"garbage":              me("garbage", ""),
		"refresh token":        me(tokens.str("refresh_token"), ""),
		"token of another org": me(token, "globex"),
	} {
		if res.status != http.StatusUnauthorized || res.str("code") != "invalid_token" {
			t.Errorf("%s: status %d code %q, want 401 invalid_token", name, res.status, res.str("code"))
		}
		if !strings.HasPrefix(res.header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: 401 without a Bearer challenge", name)
		}
	}

	a.clock.Advance(15 * time.Minute)
	a.want(me(token, ""), http.StatusUnauthorized, "invalid_token")
}

// Until the temporary password is replaced, the account can do exactly three
// things: look at itself, change the password, and sign out.
func TestPendingPasswordChangeLocksTheAPI(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	token := a.login(admin).str("access_token")

	me := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token})
	if me.status != http.StatusOK || me.body["password_change_required"] != true || me.str("status") != "invited" {
		t.Fatalf("GET /me before the change: status %d, body %v", me.status, me.body)
	}

	for _, route := range []request{
		{method: http.MethodGet, path: "/api/v1/roles"},
		{method: http.MethodGet, path: "/api/v1/permissions"},
		{method: http.MethodPost, path: "/api/v1/roles", body: `{}`},
		{method: http.MethodDelete, path: "/api/v1/roles/0190a000-0000-7000-8000-000000000000"},
	} {
		route.token = token
		res := a.do(route)
		if res.status != http.StatusForbidden || res.str("code") != "password_change_required" {
			t.Errorf("%s %s: status %d code %q, want 403 password_change_required", route.method, route.path, res.status, res.str("code"))
		}
	}

	res := a.do(request{method: http.MethodPost, path: "/api/v1/auth/password/change", token: token,
		body: `{"current_password":"` + admin.password + `","new_password":"` + ownPassword + `"}`})
	if res.status != http.StatusNoContent {
		t.Fatalf("change password: status %d, body %v", res.status, res.body)
	}

	// The same token works everywhere now: no second sign-in needed.
	me = a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token})
	if me.body["password_change_required"] != false || me.str("status") != "active" {
		t.Errorf("GET /me after the change: %v", me.body)
	}
	if res := a.do(request{method: http.MethodGet, path: "/api/v1/roles", token: token}); res.status != http.StatusOK {
		t.Errorf("GET /roles after the change: status %d, body %v", res.status, res.body)
	}
}

func TestMe(t *testing.T) {
	a := newAPI(t, options{})
	a.admin("acme", adminEmail)
	manager := a.member("manager@acme.example", "Camp Manager")
	token, _ := a.signedIn(manager)

	res := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token})
	if res.status != http.StatusOK {
		t.Fatalf("status %d, body %v", res.status, res.body)
	}
	if res.str("id") != manager.id.String() || res.str("email") != manager.identifier || res.str("full_name") != "Staff Member" {
		t.Errorf("unexpected profile: %v", res.body)
	}
	// "No phone" is null, not an empty string a client would have to guess at.
	if phone, present := res.body["phone"]; !present || phone != nil {
		t.Errorf("phone = %v (present: %t), want null", phone, present)
	}
	if tenant, _ := res.body["tenant"].(map[string]any); tenant["slug"] != "acme" || tenant["name"] != "Acme Hajj Services" {
		t.Errorf("tenant = %v", res.body["tenant"])
	}

	roles := res.body["roles"].([]any)
	if len(roles) != 1 {
		t.Fatalf("roles = %v, want one", roles)
	}
	role := roles[0].(map[string]any)
	if role["role_name"] != "Camp Manager" || role["scope_type"] != "camp" || role["level"] != float64(40) {
		t.Errorf("unexpected role: %v", role)
	}
	// Held on the whole company until the organization tree exists.
	if scope, present := role["scope_id"]; !present || scope != nil {
		t.Errorf("scope_id = %v (present: %t), want null", scope, present)
	}

	var permissions []string
	for _, p := range res.body["permissions"].([]any) {
		permissions = append(permissions, p.(string))
	}
	if !slices.Contains(permissions, "task.submit_test") || slices.Contains(permissions, "task.create") ||
		slices.Contains(permissions, "role.manage") || !slices.IsSorted(permissions) {
		t.Errorf("permissions = %v", permissions)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	// The password hash and the lockout counters are nobody's business.
	for _, secret := range []string{"password_hash", "password", "failed_logins", "locked_until"} {
		if _, exposed := res.body[secret]; exposed {
			t.Errorf("GET /me exposes %q", secret)
		}
	}
}

// --- sessions ------------------------------------------------------------------

func TestRefresh(t *testing.T) {
	a := newAPI(t, options{})
	_, tokens := a.signedIn(a.admin("acme", adminEmail))
	refresh := func(token string) response {
		return a.do(request{method: http.MethodPost, path: "/api/v1/auth/refresh", body: `{"refresh_token":"` + token + `"}`})
	}

	first := refresh(tokens.str("refresh_token"))
	if first.status != http.StatusOK || first.str("refresh_token") == tokens.str("refresh_token") {
		t.Fatalf("refresh: status %d, body %v", first.status, first.body)
	}
	if first.header.Get("Cache-Control") != "no-store" || first.body["password_change_required"] != false {
		t.Errorf("unexpected refresh response: %v %v", first.header, first.body)
	}
	if res := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: first.str("access_token")}); res.status != http.StatusOK {
		t.Errorf("the refreshed access token: status %d", res.status)
	}

	// The token that was replaced, presented again after the grace period:
	// someone has a copy. The whole session ends.
	a.clock.Advance(time.Minute)
	a.want(refresh(tokens.str("refresh_token")), http.StatusUnauthorized, "invalid_refresh_token")
	a.want(refresh(first.str("refresh_token")), http.StatusUnauthorized, "invalid_refresh_token")
	a.want(a.do(request{method: http.MethodGet, path: "/api/v1/me", token: first.str("access_token")}),
		http.StatusUnauthorized, "invalid_token")

	a.want(refresh("garbage"), http.StatusUnauthorized, "invalid_refresh_token")
	a.want(refresh(""), http.StatusUnauthorized, "invalid_refresh_token")
}

func TestLogout(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	token, tokens := a.signedIn(admin)
	admin.password = ownPassword
	other := a.login(admin)

	res := a.do(request{method: http.MethodPost, path: "/api/v1/auth/logout", token: token})
	if res.status != http.StatusNoContent {
		t.Fatalf("logout: status %d, body %v", res.status, res.body)
	}
	a.want(a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token}), http.StatusUnauthorized, "invalid_token")
	a.want(a.do(request{method: http.MethodPost, path: "/api/v1/auth/refresh",
		body: `{"refresh_token":"` + tokens.str("refresh_token") + `"}`}), http.StatusUnauthorized, "invalid_refresh_token")
	// Signing out twice is an unauthenticated request, not a server error.
	a.want(a.do(request{method: http.MethodPost, path: "/api/v1/auth/logout", token: token}), http.StatusUnauthorized, "invalid_token")

	if res := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: other.str("access_token")}); res.status != http.StatusOK {
		t.Errorf("the other device was signed out too: status %d", res.status)
	}

	res = a.do(request{method: http.MethodPost, path: "/api/v1/auth/logout-all", token: other.str("access_token")})
	if res.status != http.StatusNoContent {
		t.Fatalf("logout-all: status %d, body %v", res.status, res.body)
	}
	a.want(a.do(request{method: http.MethodGet, path: "/api/v1/me", token: other.str("access_token")}),
		http.StatusUnauthorized, "invalid_token")
}

// --- passwords -----------------------------------------------------------------

func TestChangePasswordRefusals(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	token := a.login(admin).str("access_token")
	change := func(token, body string) response {
		return a.do(request{method: http.MethodPost, path: "/api/v1/auth/password/change", token: token, body: body})
	}

	res := change(token, `{"current_password":"`+admin.password+`","new_password":"short"}`)
	a.want(res, http.StatusBadRequest, "password_invalid")
	if res.fields()["new_password"] == nil {
		t.Errorf("the problem does not say what is wrong with new_password: %v", res.body)
	}
	a.want(change(token, `{"current_password":"not it","new_password":"`+ownPassword+`"}`),
		http.StatusBadRequest, "current_password_incorrect")
	a.want(change("", `{"current_password":"`+admin.password+`","new_password":"`+ownPassword+`"}`),
		http.StatusUnauthorized, "invalid_token")
	a.want(change(token, `{"current_password":"x","new_password":"y","user_id":"someone-else"}`),
		http.StatusBadRequest, "invalid_json")
}

func TestPasswordReset(t *testing.T) {
	a := newAPI(t, options{})
	admin := a.admin("acme", adminEmail)
	token, _ := a.signedIn(admin)
	forgot := func(identifier string) response {
		return a.do(request{method: http.MethodPost, path: "/api/v1/auth/password/forgot", body: `{"identifier":"` + identifier + `"}`})
	}
	reset := func(token, password string) response {
		return a.do(request{method: http.MethodPost, path: "/api/v1/auth/password/reset",
			body: `{"token":"` + token + `","new_password":"` + password + `"}`})
	}

	// The same answer whether the account exists or not.
	for _, identifier := range []string{admin.identifier, "nobody@acme.example", "nonsense"} {
		if res := forgot(identifier); res.status != http.StatusAccepted || len(res.body) != 0 {
			t.Errorf("forgot %q: status %d, body %v; want an empty 202", identifier, res.status, res.body)
		}
	}
	notices := a.sender.Notices()
	if len(notices) != 1 {
		t.Fatalf("%d notices sent, want 1", len(notices))
	}
	secret := notices[0].Token

	a.want(reset("made-up", "a brand new password"), http.StatusBadRequest, "invalid_reset_token")
	res := reset(secret, "short")
	a.want(res, http.StatusBadRequest, "password_invalid")

	if res := reset(secret, "a brand new password"); res.status != http.StatusNoContent {
		t.Fatalf("reset: status %d, body %v", res.status, res.body)
	}
	a.want(reset(secret, "yet another password"), http.StatusBadRequest, "invalid_reset_token")
	// Everyone who was signed in with the old password is out.
	a.want(a.do(request{method: http.MethodGet, path: "/api/v1/me", token: token}), http.StatusUnauthorized, "invalid_token")

	admin.password = "a brand new password"
	if res := a.login(admin); res.body["password_change_required"] != false {
		t.Errorf("sign in after the reset: %v", res.body)
	}
}

// Without a channel to deliver tokens the feature must not half-exist.
func TestPasswordResetCanBeLeftOut(t *testing.T) {
	a := newAPI(t, options{withoutPasswordReset: true})
	for _, path := range []string{"/api/v1/auth/password/forgot", "/api/v1/auth/password/reset"} {
		res := a.do(request{method: http.MethodPost, path: path, body: `{}`})
		if res.status != http.StatusNotFound {
			t.Errorf("POST %s: status %d, want 404", path, res.status)
		}
	}
}

// --- roles ---------------------------------------------------------------------

func TestRolesRequirePermissions(t *testing.T) {
	a := newAPI(t, options{})
	adminToken, _ := a.signedIn(a.admin("acme", adminEmail))
	amirToken, _ := a.signedIn(a.member("amir@acme.example", "Amir"))               // neither permission
	managerToken, _ := a.signedIn(a.member("manager@acme.example", "Camp Manager")) // user.provision.child
	roleID := a.roleID(adminToken, "Contractor Admin")

	reads := []request{
		{method: http.MethodGet, path: "/api/v1/roles"},
		{method: http.MethodGet, path: "/api/v1/roles/" + roleID},
		{method: http.MethodGet, path: "/api/v1/permissions"},
	}
	writes := []request{
		{method: http.MethodPost, path: "/api/v1/roles", body: `{"name":"New","level":70,"scope_type":"camp"}`},
		{method: http.MethodPut, path: "/api/v1/roles/" + roleID, body: `{"name":"Renamed","level":60,"scope_type":"contractor"}`},
		{method: http.MethodPut, path: "/api/v1/roles/" + roleID + "/permissions", body: `{"permissions":[]}`},
		{method: http.MethodDelete, path: "/api/v1/roles/" + roleID},
	}
	call := func(route request, token string) response {
		route.token = token
		return a.do(route)
	}

	for _, route := range append(slices.Clone(reads), writes...) {
		res := call(route, "")
		if res.status != http.StatusUnauthorized {
			t.Errorf("%s %s without a token: status %d, want 401", route.method, route.path, res.status)
		}
		res = call(route, amirToken)
		if res.status != http.StatusForbidden || res.str("code") != "permission_denied" {
			t.Errorf("%s %s as an Amir: status %d code %q, want 403 permission_denied", route.method, route.path, res.status, res.str("code"))
		}
	}
	// Whoever creates users has to see which roles there are.
	for _, route := range reads {
		if res := call(route, managerToken); res.status != http.StatusOK {
			t.Errorf("%s %s as a Camp Manager: status %d, want 200", route.method, route.path, res.status)
		}
	}
	for _, route := range writes {
		res := call(route, managerToken)
		if res.status != http.StatusForbidden || res.str("code") != "permission_denied" {
			t.Errorf("%s %s as a Camp Manager: status %d code %q, want 403 permission_denied", route.method, route.path, res.status, res.str("code"))
		}
	}
	if got := a.roleID(adminToken, "Contractor Admin"); got != roleID {
		t.Error("a refused request changed the role")
	}
}

func TestPermissionCatalog(t *testing.T) {
	a := newAPI(t, options{})
	token, _ := a.signedIn(a.admin("acme", adminEmail))

	res := a.do(request{method: http.MethodGet, path: "/api/v1/permissions", token: token})
	if res.status != http.StatusOK {
		t.Fatalf("status %d, body %v", res.status, res.body)
	}
	items := res.body["items"].([]any)
	if len(items) != len(authz.Catalog()) {
		t.Fatalf("%d permissions listed, the catalog has %d", len(items), len(authz.Catalog()))
	}
	for i, info := range authz.Catalog() {
		item := items[i].(map[string]any)
		if item["code"] != string(info.Code) || item["description"] == "" {
			t.Errorf("item %d = %v, want %s with a description", i, item, info.Code)
		}
	}
}

func TestRoleLifecycle(t *testing.T) {
	a := newAPI(t, options{})
	token, _ := a.signedIn(a.admin("acme", adminEmail))
	call := func(method, path, body string) response {
		return a.do(request{method: method, path: path, body: body, token: token})
	}

	list := call(http.MethodGet, "/api/v1/roles", "")
	items := list.body["items"].([]any)
	if len(items) != 9 {
		t.Fatalf("a new tenant has %d roles, want the 9 defaults", len(items))
	}
	// The administrator role is listed with what it effectively grants.
	admin := items[0].(map[string]any)
	if admin["full_access"] != true || admin["level"] != float64(0) || len(admin["permissions"].([]any)) != len(authz.Catalog()) {
		t.Errorf("unexpected administrator role: %v", admin)
	}

	created := call(http.MethodPost, "/api/v1/roles",
		`{"name":"Shift Lead","description":"Leads a shift.","level":42,"scope_type":"camp","permissions":["task.create","checklist.submit"]}`)
	if created.status != http.StatusCreated {
		t.Fatalf("create: status %d, body %v", created.status, created.body)
	}
	id := created.str("id")
	if got, want := created.header.Get("Location"), "/api/v1/roles/"+id; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if created.body["full_access"] != false || created.body["level"] != float64(42) || len(created.body["permissions"].([]any)) != 2 {
		t.Errorf("unexpected role: %v", created.body)
	}

	fetched := call(http.MethodGet, created.header.Get("Location"), "")
	if fetched.status != http.StatusOK || fetched.str("name") != "Shift Lead" {
		t.Errorf("GET Location: status %d, body %v", fetched.status, fetched.body)
	}

	updated := call(http.MethodPut, "/api/v1/roles/"+id, `{"name":"Night Shift Lead","description":"","level":43,"scope_type":"camp"}`)
	if updated.status != http.StatusOK || updated.str("name") != "Night Shift Lead" || len(updated.body["permissions"].([]any)) != 2 {
		t.Errorf("update: status %d, body %v", updated.status, updated.body)
	}

	perms := call(http.MethodPut, "/api/v1/roles/"+id+"/permissions", `{"permissions":["qms.issue.create"]}`)
	if perms.status != http.StatusOK || len(perms.body["permissions"].([]any)) != 1 {
		t.Errorf("set permissions: status %d, body %v", perms.status, perms.body)
	}
	// A role may grant nothing; the list is then empty, not null.
	perms = call(http.MethodPut, "/api/v1/roles/"+id+"/permissions", `{"permissions":[]}`)
	if got, ok := perms.body["permissions"].([]any); !ok || len(got) != 0 {
		t.Errorf(`an empty permission set must be "permissions": [], got %v`, perms.body["permissions"])
	}

	if res := call(http.MethodDelete, "/api/v1/roles/"+id, ""); res.status != http.StatusNoContent {
		t.Fatalf("delete: status %d, body %v", res.status, res.body)
	}
	a.want(call(http.MethodGet, "/api/v1/roles/"+id, ""), http.StatusNotFound, "role_not_found")
}

func TestRoleRefusals(t *testing.T) {
	a := newAPI(t, options{})
	token, _ := a.signedIn(a.admin("acme", adminEmail))
	a.member("amir@acme.example", "Amir")
	call := func(method, path, body string) response {
		return a.do(request{method: method, path: path, body: body, token: token})
	}
	adminRole, amir := a.roleID(token, "Company Admin"), a.roleID(token, "Amir")

	res := call(http.MethodPost, "/api/v1/roles", `{"name":"","level":0,"scope_type":"moon","permissions":["task.fly"]}`)
	a.want(res, http.StatusBadRequest, "role_invalid")
	for _, field := range []string{"name", "level", "scope_type", "permissions"} {
		if res.fields()[field] == nil {
			t.Errorf("no error reported for %q: %v", field, res.fields())
		}
	}
	a.want(call(http.MethodPost, "/api/v1/roles", `{"name":"amir","level":50,"scope_type":"camp"}`), http.StatusConflict, "role_name_taken")
	a.want(call(http.MethodPost, "/api/v1/roles", `{"name":"X","level":50,"scope_type":"camp","full_access":true}`),
		http.StatusBadRequest, "invalid_json")

	a.want(call(http.MethodDelete, "/api/v1/roles/"+amir, ""), http.StatusConflict, "role_in_use")
	a.want(call(http.MethodDelete, "/api/v1/roles/"+adminRole, ""), http.StatusConflict, "role_protected")
	a.want(call(http.MethodPut, "/api/v1/roles/"+adminRole+"/permissions", `{"permissions":[]}`), http.StatusConflict, "role_protected")

	for _, id := range []string{"0190a000-0000-7000-8000-000000000000", "not-a-uuid"} {
		a.want(call(http.MethodGet, "/api/v1/roles/"+id, ""), http.StatusNotFound, "role_not_found")
		a.want(call(http.MethodPut, "/api/v1/roles/"+id, `{"name":"Ghost","level":5,"scope_type":"camp"}`), http.StatusNotFound, "role_not_found")
		a.want(call(http.MethodDelete, "/api/v1/roles/"+id, ""), http.StatusNotFound, "role_not_found")
	}
}

// A role's holders learn that their access changed on their next request.
func TestRoleChangeMakesHoldersTokensStale(t *testing.T) {
	a := newAPI(t, options{})
	adminToken, _ := a.signedIn(a.admin("acme", adminEmail))
	managerToken, managerTokens := a.signedIn(a.member("manager@acme.example", "Camp Manager"))
	roleID := a.roleID(adminToken, "Camp Manager")

	res := a.do(request{method: http.MethodPut, path: "/api/v1/roles/" + roleID + "/permissions", token: adminToken,
		body: `{"permissions":["task.create"]}`})
	if res.status != http.StatusOK {
		t.Fatalf("set permissions: status %d, body %v", res.status, res.body)
	}

	stale := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: managerToken})
	a.want(stale, http.StatusUnauthorized, "token_stale")

	refreshed := a.do(request{method: http.MethodPost, path: "/api/v1/auth/refresh",
		body: `{"refresh_token":"` + managerTokens.str("refresh_token") + `"}`})
	if refreshed.status != http.StatusOK {
		t.Fatalf("refresh: status %d, body %v", refreshed.status, refreshed.body)
	}
	me := a.do(request{method: http.MethodGet, path: "/api/v1/me", token: refreshed.str("access_token")})
	if perms := me.body["permissions"].([]any); len(perms) != 1 || perms[0] != "task.create" {
		t.Errorf("permissions after the change = %v, want [task.create]", perms)
	}
	// What let the manager read roles is gone with the permission.
	a.want(a.do(request{method: http.MethodGet, path: "/api/v1/roles", token: refreshed.str("access_token")}),
		http.StatusForbidden, "permission_denied")
}
