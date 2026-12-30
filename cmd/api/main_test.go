package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/config"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
)

// These tests drive the whole API, wired exactly as in production, against a
// real PostgreSQL through the restricted role. They are skipped without a
// test database (see pgtest).

const (
	platformKey = "test-platform-key-0123456789abcdef"
	ownPassword = "a password of my own"
)

// server is the API as newHandler builds it.
type server struct {
	t       *testing.T
	handler http.Handler
	pool    *pgxpool.Pool
	logs    *logBuffer
}

// logBuffer collects the API's log, which is where the development password
// reset channel "delivers" its tokens.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// records returns the logged records with the given message prefix.
func (b *logBuffer) records(prefix string) []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for line := range strings.Lines(b.buf.String()) {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) != nil {
			continue
		}
		if msg, _ := record["msg"].(string); strings.HasPrefix(msg, prefix) {
			out = append(out, record)
		}
	}
	return out
}

func testConfig() config.Config {
	return config.Config{
		Env:            "test",
		PlatformAPIKey: platformKey,
		// No cache: a status change must be visible to the next request.
		TenantCacheTTL: 0,
		Auth: config.Auth{
			SigningKey:      strings.Repeat("s", config.MinAuthSigningKeyLength),
			AccessTTL:       15 * time.Minute,
			RefreshTTL:      24 * time.Hour,
			RememberTTL:     30 * 24 * time.Hour,
			MaxFailedLogins: 3,
			LockoutDuration: 15 * time.Minute,
		},
	}
}

func newServer(t *testing.T, configure func(*config.Config)) *server {
	t.Helper()
	pool := pgtest.App(t)
	cfg := testConfig()
	if configure != nil {
		configure(&cfg)
	}
	logs := &logBuffer{}
	handler, err := newHandler(cfg, slog.New(slog.NewJSONHandler(logs, nil)), pool)
	if err != nil {
		t.Fatalf("build the API: %v", err)
	}
	return &server{t: t, handler: handler, pool: pool, logs: logs}
}

type response struct {
	t      *testing.T
	status int
	header http.Header
	body   []byte
}

// request describes one call. Zero fields are simply left out.
type request struct {
	tenant  string // X-Tenant
	bearer  string
	body    any
	headers map[string]string
}

func (s *server) do(method, path string, req request) response {
	s.t.Helper()
	var body bytes.Buffer
	if req.body != nil {
		if raw, ok := req.body.(string); ok {
			body.WriteString(raw)
		} else if err := json.NewEncoder(&body).Encode(req.body); err != nil {
			s.t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, &body)
	if req.body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if req.tenant != "" {
		r.Header.Set("X-Tenant", req.tenant)
	}
	if req.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+req.bearer)
	}
	for name, value := range req.headers {
		r.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, r)
	return response{t: s.t, status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
}

// want fails the test unless the response has the status and, for problem
// responses, the code.
func (r response) want(status int, code string) response {
	r.t.Helper()
	if r.status != status {
		r.t.Fatalf("status %d, want %d; body: %s", r.status, status, r.body)
	}
	if code != "" {
		var problem struct {
			Code string `json:"code"`
		}
		r.decode(&problem)
		if ct := r.header.Get("Content-Type"); ct != "application/problem+json" {
			r.t.Errorf("a refusal with Content-Type %q", ct)
		}
		if problem.Code != code {
			r.t.Fatalf("problem code %q, want %q; body: %s", problem.Code, code, r.body)
		}
	}
	return r
}

func (r response) decode(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		r.t.Fatalf("decode %s: %v", r.body, err)
	}
}

type tokens struct {
	AccessToken            string `json:"access_token"`
	RefreshToken           string `json:"refresh_token"`
	PasswordChangeRequired bool   `json:"password_change_required"`
}

type tenantAccount struct {
	ID    uuid.UUID `json:"id"`
	Slug  string    `json:"slug"`
	Admin struct {
		ID                uuid.UUID `json:"id"`
		TemporaryPassword string    `json:"temporary_password"`
	} `json:"admin"`
	adminEmail string
}

// provision creates a tenant with a slug nothing else uses, through the
// control plane, and removes it with everything under it after the test.
func (s *server) provision(adminEmail string) tenantAccount {
	s.t.Helper()
	slug := "e2e-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	res := s.do("POST", "/platform/v1/tenants", request{bearer: platformKey, body: map[string]any{
		"slug": slug, "name": "End-to-end " + slug, "default_locale": "ar", "timezone": "Asia/Riyadh",
		"admin": map[string]any{"full_name": "Aisha Admin", "email": adminEmail},
	}})
	// Clean up even if the assertion below fails after the tenant was stored.
	var account tenantAccount
	if res.status == http.StatusCreated {
		res.decode(&account)
		pgtest.RemoveTenantAfter(s.t, account.ID)
	}
	res.want(http.StatusCreated, "")
	account.adminEmail = adminEmail
	return account
}

func (s *server) login(tenant, identifier, password string) tokens {
	s.t.Helper()
	var out tokens
	s.do("POST", "/api/v1/auth/login", request{tenant: tenant, body: map[string]any{
		"identifier": identifier, "password": password,
	}}).want(http.StatusOK, "").decode(&out)
	return out
}

// signedInAdmin provisions a tenant and takes its administrator through the
// first sign-in, so the returned tokens open the whole API.
func (s *server) signedInAdmin(email string) (tenantAccount, tokens) {
	s.t.Helper()
	account := s.provision(email)
	first := s.login(account.Slug, email, account.Admin.TemporaryPassword)
	s.do("POST", "/api/v1/auth/password/change", request{tenant: account.Slug, bearer: first.AccessToken, body: map[string]any{
		"current_password": account.Admin.TemporaryPassword, "new_password": ownPassword,
	}}).want(http.StatusNoContent, "")
	return account, first
}

type auditEntry struct {
	Action    string
	ActorType string
	ActorID   *uuid.UUID
	RequestID string
}

// auditTrail reads the tenant's audit log, oldest first.
func (s *server) auditTrail(tenantID uuid.UUID) []auditEntry {
	s.t.Helper()
	db := pg.NewDB(s.pool)
	var trail []auditEntry
	err := db.WithinTenantTx(context.Background(), tenantID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		rows, err := q.Query(ctx, "SELECT action, actor_type, actor_id, request_id FROM audit_log ORDER BY id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e auditEntry
			if err := rows.Scan(&e.Action, &e.ActorType, &e.ActorID, &e.RequestID); err != nil {
				return err
			}
			trail = append(trail, e)
		}
		return rows.Err()
	})
	if err != nil {
		s.t.Fatalf("read audit trail: %v", err)
	}
	return trail
}

func actions(trail []auditEntry) []string {
	out := make([]string, 0, len(trail))
	for _, e := range trail {
		out = append(out, e.Action)
	}
	return out
}

// --- the journey ---------------------------------------------------------------

// A new customer, from provisioning to a working administrator: the path
// every tenant takes, through every layer.
func TestFirstAdministratorJourney(t *testing.T) {
	s := newServer(t, nil)
	const email = "aisha@acme.example"
	account := s.provision(email)
	tenant := account.Slug

	if len(account.Admin.TemporaryPassword) < 16 {
		t.Fatalf("temporary password %q is too short", account.Admin.TemporaryPassword)
	}

	// Sign-in tells nothing apart: a wrong password and an unknown user get
	// the same answer.
	for _, attempt := range []map[string]any{
		{"identifier": email, "password": "not the password"},
		{"identifier": "nobody@acme.example", "password": account.Admin.TemporaryPassword},
	} {
		s.do("POST", "/api/v1/auth/login", request{tenant: tenant, body: attempt}).want(http.StatusUnauthorized, "invalid_credentials")
	}

	// The temporary password signs in, and opens nothing but the way to
	// replace it.
	res := s.do("POST", "/api/v1/auth/login", request{tenant: tenant, body: map[string]any{
		"identifier": "  Aisha@ACME.example ", "password": account.Admin.TemporaryPassword, "device_name": "Office laptop",
	}}).want(http.StatusOK, "")
	if cc := res.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("tokens with Cache-Control %q", cc)
	}
	var first tokens
	res.decode(&first)
	if !first.PasswordChangeRequired {
		t.Error("the first sign-in does not ask for a new password")
	}
	s.do("GET", "/api/v1/roles", request{tenant: tenant, bearer: first.AccessToken}).want(http.StatusForbidden, "password_change_required")

	var me struct {
		ID                     uuid.UUID `json:"id"`
		Email                  *string   `json:"email"`
		Phone                  *string   `json:"phone"`
		Status                 string    `json:"status"`
		PasswordChangeRequired bool      `json:"password_change_required"`
		Tenant                 struct {
			Slug string `json:"slug"`
		} `json:"tenant"`
		Roles []struct {
			RoleName  string     `json:"role_name"`
			Level     int        `json:"level"`
			ScopeType string     `json:"scope_type"`
			ScopeID   *uuid.UUID `json:"scope_id"`
		} `json:"roles"`
		Permissions []string `json:"permissions"`
	}
	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: first.AccessToken}).want(http.StatusOK, "").decode(&me)
	if me.ID != account.Admin.ID || me.Email == nil || *me.Email != email || me.Phone != nil || me.Tenant.Slug != tenant {
		t.Errorf("profile: %+v", me)
	}
	if me.Status != "invited" || !me.PasswordChangeRequired {
		t.Errorf("before the password change: status %q, change required %t", me.Status, me.PasswordChangeRequired)
	}
	if len(me.Roles) != 1 || me.Roles[0].Level != 0 || me.Roles[0].ScopeType != "company" || me.Roles[0].ScopeID != nil {
		t.Errorf("the first administrator's roles: %+v", me.Roles)
	}
	if !slices.Contains(me.Permissions, "role.manage") || !slices.Contains(me.Permissions, "user.provision.child") {
		t.Errorf("the administrator's permissions: %v", me.Permissions)
	}

	// Choosing a password: a weak one is refused, a good one activates the
	// account and keeps this session.
	change := func(current, next string) response {
		return s.do("POST", "/api/v1/auth/password/change", request{tenant: tenant, bearer: first.AccessToken, body: map[string]any{
			"current_password": current, "new_password": next,
		}})
	}
	change(account.Admin.TemporaryPassword, "short").want(http.StatusBadRequest, "password_invalid")
	change("not the password", ownPassword).want(http.StatusBadRequest, "current_password_incorrect")
	change(account.Admin.TemporaryPassword, ownPassword).want(http.StatusNoContent, "")

	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: first.AccessToken}).want(http.StatusOK, "").decode(&me)
	if me.Status != "active" || me.PasswordChangeRequired {
		t.Errorf("after the password change: status %q, change required %t", me.Status, me.PasswordChangeRequired)
	}
	s.do("POST", "/api/v1/auth/login", request{tenant: tenant, body: map[string]any{
		"identifier": email, "password": account.Admin.TemporaryPassword,
	}}).want(http.StatusUnauthorized, "invalid_credentials")

	// The tenant came with the default role set, most senior first.
	var roles struct {
		Items []struct {
			ID         uuid.UUID `json:"id"`
			Name       string    `json:"name"`
			Level      int       `json:"level"`
			FullAccess bool      `json:"full_access"`
		} `json:"items"`
	}
	s.do("GET", "/api/v1/roles", request{tenant: tenant, bearer: first.AccessToken}).want(http.StatusOK, "").decode(&roles)
	if len(roles.Items) != 9 || !roles.Items[0].FullAccess || roles.Items[0].Level != 0 {
		t.Fatalf("default roles: %+v", roles.Items)
	}
	if !slices.IsSortedFunc(roles.Items, func(a, b struct {
		ID         uuid.UUID `json:"id"`
		Name       string    `json:"name"`
		Level      int       `json:"level"`
		FullAccess bool      `json:"full_access"`
	}) int {
		return a.Level - b.Level
	}) {
		t.Errorf("roles are not listed by seniority: %+v", roles.Items)
	}

	// Role management end to end: create, change, grant, remove.
	var role struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		Level       int       `json:"level"`
		Permissions []string  `json:"permissions"`
	}
	admin := request{tenant: tenant, bearer: first.AccessToken}
	with := func(body any) request { r := admin; r.body = body; return r }
	res = s.do("POST", "/api/v1/roles", with(map[string]any{
		"name": "Shift Lead", "description": "Runs a shift.", "level": 45, "scope_type": "camp", "permissions": []string{"task.create"},
	})).want(http.StatusCreated, "")
	res.decode(&role)
	if got := res.header.Get("Location"); got != "/api/v1/roles/"+role.ID.String() {
		t.Errorf("Location %q", got)
	}
	path := "/api/v1/roles/" + role.ID.String()
	s.do("POST", "/api/v1/roles", with(map[string]any{
		"name": "shift lead", "level": 46, "scope_type": "camp",
	})).want(http.StatusConflict, "role_name_taken")
	s.do("PUT", path, with(map[string]any{
		"name": "Night Shift Lead", "description": "Runs the night shift.", "level": 46, "scope_type": "camp",
	})).want(http.StatusOK, "")
	s.do("PUT", path+"/permissions", with(map[string]any{
		"permissions": []string{"checklist.submit", "task.assign"},
	})).want(http.StatusOK, "")
	s.do("PUT", path+"/permissions", with(map[string]any{
		"permissions": []string{"task.fly"},
	})).want(http.StatusBadRequest, "role_invalid")
	s.do("GET", path, admin).want(http.StatusOK, "").decode(&role)
	if role.Name != "Night Shift Lead" || role.Level != 46 || !slices.Equal(role.Permissions, []string{"checklist.submit", "task.assign"}) {
		t.Errorf("the role after its changes: %+v", role)
	}
	// The administrator role is held, and protected either way.
	s.do("DELETE", "/api/v1/roles/"+roles.Items[0].ID.String(), admin).want(http.StatusConflict, "role_protected")
	s.do("DELETE", path, admin).want(http.StatusNoContent, "")
	s.do("GET", path, admin).want(http.StatusNotFound, "role_not_found")

	// Signing out ends the session at once, not when the token expires.
	s.do("POST", "/api/v1/auth/logout", admin).want(http.StatusNoContent, "")
	s.do("GET", "/api/v1/me", admin).want(http.StatusUnauthorized, "invalid_token")
	s.do("POST", "/api/v1/auth/refresh", request{tenant: tenant, body: map[string]any{
		"refresh_token": first.RefreshToken,
	}}).want(http.StatusUnauthorized, "invalid_refresh_token")

	// And all of it is on the record, in order, each entry traceable to its
	// request.
	trail := s.auditTrail(account.ID)
	want := []string{
		"role.defaults_created", "user.created", "role.assigned",
		"auth.login_failed", // the unknown identifier belongs to no user and leaves no entry
		"auth.login_succeeded",
		// A weak new password is a validation error; a wrong current one is
		// an attempt on the account, and is recorded.
		"auth.password_change_rejected", "auth.password_changed",
		"auth.login_failed",
		"role.created", "role.updated", "role.permissions_changed", "role.deleted",
		"auth.logout",
	}
	if got := actions(trail); !slices.Equal(got, want) {
		t.Errorf("audit trail:\n got %v\nwant %v", got, want)
	}
	for i, e := range trail {
		if e.RequestID == "" {
			t.Errorf("entry %d (%s) has no request id", i, e.Action)
		}
		switch {
		case i < 3:
			if e.ActorType != "platform" || e.ActorID != nil {
				t.Errorf("entry %d (%s): actor %s %v, want the platform", i, e.Action, e.ActorType, e.ActorID)
			}
		case e.ActorType != "user" || e.ActorID == nil || *e.ActorID != account.Admin.ID:
			t.Errorf("entry %d (%s): actor %s %v, want the administrator", i, e.Action, e.ActorType, e.ActorID)
		}
	}
}

// --- sessions ------------------------------------------------------------------

func TestRefreshRotationAndReuse(t *testing.T) {
	s := newServer(t, nil)
	account, first := s.signedInAdmin("aisha@acme.example")
	tenant := account.Slug
	refresh := func(token string) response {
		return s.do("POST", "/api/v1/auth/refresh", request{tenant: tenant, body: map[string]any{"refresh_token": token}})
	}

	var second, third tokens
	refresh(first.RefreshToken).want(http.StatusOK, "").decode(&second)
	if second.RefreshToken == first.RefreshToken || second.AccessToken == "" {
		t.Fatal("refreshing did not rotate the refresh token")
	}
	if second.PasswordChangeRequired {
		t.Error("a refreshed token still asks for a password change")
	}
	refresh(second.RefreshToken).want(http.StatusOK, "").decode(&third)
	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: third.AccessToken}).want(http.StatusOK, "")

	// The first token is two generations old: whoever presents it is not
	// the device that holds the third. The whole session ends.
	refresh(first.RefreshToken).want(http.StatusUnauthorized, "invalid_refresh_token")
	refresh(third.RefreshToken).want(http.StatusUnauthorized, "invalid_refresh_token")
	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: third.AccessToken}).want(http.StatusUnauthorized, "invalid_token")

	if got := actions(s.auditTrail(account.ID)); !slices.Contains(got, "auth.refresh_token_reused") {
		t.Errorf("the reuse is not in the audit trail: %v", got)
	}

	for _, garbage := range []string{"", "nonsense", uuid.NewString() + ".AAAA"} {
		refresh(garbage).want(http.StatusUnauthorized, "invalid_refresh_token")
	}
}

func TestLogoutAllEndsEveryDevice(t *testing.T) {
	s := newServer(t, nil)
	account, laptop := s.signedInAdmin("aisha@acme.example")
	tenant := account.Slug
	phone := s.login(tenant, account.adminEmail, ownPassword)
	me := func(token string) response {
		return s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: token})
	}
	me(laptop.AccessToken).want(http.StatusOK, "")
	me(phone.AccessToken).want(http.StatusOK, "")

	s.do("POST", "/api/v1/auth/logout-all", request{tenant: tenant, bearer: phone.AccessToken}).want(http.StatusNoContent, "")
	me(laptop.AccessToken).want(http.StatusUnauthorized, "invalid_token")
	me(phone.AccessToken).want(http.StatusUnauthorized, "invalid_token")
	s.do("POST", "/api/v1/auth/refresh", request{tenant: tenant, body: map[string]any{
		"refresh_token": laptop.RefreshToken,
	}}).want(http.StatusUnauthorized, "invalid_refresh_token")

	// The account itself is untouched.
	s.login(tenant, account.adminEmail, ownPassword)
}

func TestChangingThePasswordSignsOtherDevicesOut(t *testing.T) {
	s := newServer(t, nil)
	account, laptop := s.signedInAdmin("aisha@acme.example")
	tenant := account.Slug
	phone := s.login(tenant, account.adminEmail, ownPassword)

	s.do("POST", "/api/v1/auth/password/change", request{tenant: tenant, bearer: phone.AccessToken, body: map[string]any{
		"current_password": ownPassword, "new_password": "another password of mine",
	}}).want(http.StatusNoContent, "")

	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: phone.AccessToken}).want(http.StatusOK, "")
	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: laptop.AccessToken}).want(http.StatusUnauthorized, "invalid_token")
}

func TestLockoutAfterRepeatedFailures(t *testing.T) {
	s := newServer(t, nil) // three failures lock the account
	account, _ := s.signedInAdmin("aisha@acme.example")
	attempt := func(password string) response {
		return s.do("POST", "/api/v1/auth/login", request{tenant: account.Slug, body: map[string]any{
			"identifier": account.adminEmail, "password": password,
		}})
	}
	for range 3 {
		attempt("not the password").want(http.StatusUnauthorized, "invalid_credentials")
	}
	// Locked: even the right password is refused, with the same answer.
	attempt(ownPassword).want(http.StatusUnauthorized, "invalid_credentials")
}

// --- tenants -------------------------------------------------------------------

// Two companies on one deployment share nothing: not users, not tokens, not
// roles. The same person may even be a user of both.
func TestTenantsAreIsolated(t *testing.T) {
	s := newServer(t, nil)
	const email = "shared@example.com"
	acme, acmeTokens := s.signedInAdmin(email)
	globex := s.provision(email)

	// The same address is a different account, with its own password.
	s.do("POST", "/api/v1/auth/login", request{tenant: globex.Slug, body: map[string]any{
		"identifier": email, "password": ownPassword,
	}}).want(http.StatusUnauthorized, "invalid_credentials")
	globexTokens := s.login(globex.Slug, email, globex.Admin.TemporaryPassword)
	if !globexTokens.PasswordChangeRequired {
		t.Error("the second tenant's administrator inherited the first one's password state")
	}

	// A token is good only for the tenant it was issued for, whichever way
	// the request names its tenant.
	s.do("GET", "/api/v1/me", request{tenant: globex.Slug, bearer: acmeTokens.AccessToken}).want(http.StatusUnauthorized, "invalid_token")
	s.do("GET", "/api/v1/roles", request{tenant: globex.Slug, bearer: acmeTokens.AccessToken}).want(http.StatusUnauthorized, "invalid_token")
	s.do("POST", "/api/v1/auth/refresh", request{tenant: globex.Slug, body: map[string]any{
		"refresh_token": acmeTokens.RefreshToken,
	}}).want(http.StatusUnauthorized, "invalid_refresh_token")
	// The failed attempts did not disturb the session they were stolen from.
	s.do("GET", "/api/v1/me", request{tenant: acme.Slug, bearer: acmeTokens.AccessToken}).want(http.StatusOK, "")

	// Roles: same names in both, different records; one tenant's id means
	// nothing in the other.
	listRoles := func(tenant, token string) map[string]uuid.UUID {
		var roles struct {
			Items []struct {
				ID   uuid.UUID `json:"id"`
				Name string    `json:"name"`
			} `json:"items"`
		}
		s.do("GET", "/api/v1/roles", request{tenant: tenant, bearer: token}).want(http.StatusOK, "").decode(&roles)
		byName := map[string]uuid.UUID{}
		for _, r := range roles.Items {
			byName[r.Name] = r.ID
		}
		return byName
	}
	s.do("POST", "/api/v1/auth/password/change", request{tenant: globex.Slug, bearer: globexTokens.AccessToken, body: map[string]any{
		"current_password": globex.Admin.TemporaryPassword, "new_password": ownPassword,
	}}).want(http.StatusNoContent, "")
	acmeRoles, globexRoles := listRoles(acme.Slug, acmeTokens.AccessToken), listRoles(globex.Slug, globexTokens.AccessToken)
	for name, id := range acmeRoles {
		other, ok := globexRoles[name]
		if !ok || other == id {
			t.Errorf("role %q: %s in one tenant, %s (found: %t) in the other", name, id, other, ok)
		}
		s.do("GET", "/api/v1/roles/"+id.String(), request{tenant: globex.Slug, bearer: globexTokens.AccessToken}).want(http.StatusNotFound, "role_not_found")
	}
	var amir uuid.UUID
	for name, id := range acmeRoles {
		if name != "Company Admin" {
			amir = id
			break
		}
	}
	s.do("DELETE", "/api/v1/roles/"+amir.String(), request{tenant: globex.Slug, bearer: globexTokens.AccessToken}).want(http.StatusNotFound, "role_not_found")
	s.do("GET", "/api/v1/roles/"+amir.String(), request{tenant: acme.Slug, bearer: acmeTokens.AccessToken}).want(http.StatusOK, "")

	// Neither tenant's audit trail mentions the other's users.
	for _, e := range s.auditTrail(globex.ID) {
		if e.ActorID != nil && *e.ActorID == acme.Admin.ID {
			t.Errorf("the second tenant's audit trail names the first tenant's user: %+v", e)
		}
	}
}

// Suspending a customer takes effect at once, for signed-in users too, and
// is undone just as quickly.
func TestSuspendedTenantIsLockedOut(t *testing.T) {
	s := newServer(t, nil)
	account, admin := s.signedInAdmin("aisha@acme.example")
	operator := request{bearer: platformKey}
	tenantPath := "/platform/v1/tenants/" + account.ID.String()

	s.do("POST", tenantPath+"/suspend", operator).want(http.StatusOK, "")
	s.do("GET", "/api/v1/me", request{tenant: account.Slug, bearer: admin.AccessToken}).want(http.StatusForbidden, "tenant_suspended")
	s.do("POST", "/api/v1/auth/login", request{tenant: account.Slug, body: map[string]any{
		"identifier": account.adminEmail, "password": ownPassword,
	}}).want(http.StatusForbidden, "tenant_suspended")

	s.do("POST", tenantPath+"/activate", operator).want(http.StatusOK, "")
	s.do("GET", "/api/v1/me", request{tenant: account.Slug, bearer: admin.AccessToken}).want(http.StatusOK, "")
}

// --- control plane -------------------------------------------------------------

func TestProvisioningIsAllOrNothing(t *testing.T) {
	s := newServer(t, nil)
	slug := "e2e-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	create := func(admin map[string]any) response {
		return s.do("POST", "/platform/v1/tenants", request{bearer: platformKey, body: map[string]any{
			"slug": slug, "name": "Half-made", "default_locale": "ar", "timezone": "Asia/Riyadh", "admin": admin,
		}})
	}

	// An administrator who cannot sign in is no administrator, and a tenant
	// without one is not created.
	create(map[string]any{"full_name": "Nobody"}).want(http.StatusBadRequest, "user_invalid")
	create(map[string]any{"full_name": "Aisha Admin", "email": "not-an-address"}).want(http.StatusBadRequest, "user_invalid")
	s.do("GET", "/api/v1/tenant", request{tenant: slug}).want(http.StatusNotFound, "tenant_not_found")

	// The slug is still free.
	res := create(map[string]any{"full_name": "Aisha Admin", "phone": "+966 50 123 4567"})
	var account tenantAccount
	if res.status == http.StatusCreated {
		res.decode(&account)
		pgtest.RemoveTenantAfter(t, account.ID)
	}
	res.want(http.StatusCreated, "")
	if cc := res.header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("a response carrying a password has Cache-Control %q", cc)
	}
	// Field staff sign in with a phone number, however it was typed.
	s.login(slug, "+966501234567", account.Admin.TemporaryPassword)
	s.login(slug, "+966 (50) 123-4567", account.Admin.TemporaryPassword)
}

// An operator can add an administrator to a tenant whose own one is gone.
func TestOperatorAddsAnAdministrator(t *testing.T) {
	s := newServer(t, nil)
	account := s.provision("aisha@acme.example")
	path := "/platform/v1/tenants/" + account.ID.String() + "/admins"
	operator := func(body any) request { return request{bearer: platformKey, body: body} }

	s.do("POST", path, request{body: map[string]any{"full_name": "Omar", "email": "omar@acme.example"}}).
		want(http.StatusUnauthorized, "invalid_token")
	s.do("POST", path, operator(map[string]any{"full_name": "Aisha Again", "email": "AISHA@acme.example"})).
		want(http.StatusConflict, "user_identifier_taken")
	s.do("POST", "/platform/v1/tenants/"+uuid.NewString()+"/admins", operator(map[string]any{"full_name": "Omar", "email": "omar@acme.example"})).
		want(http.StatusNotFound, "tenant_not_found")

	var added struct {
		ID                uuid.UUID `json:"id"`
		TemporaryPassword string    `json:"temporary_password"`
	}
	s.do("POST", path, operator(map[string]any{"full_name": "Omar Admin", "email": "omar@acme.example"})).
		want(http.StatusCreated, "").decode(&added)
	second := s.login(account.Slug, "omar@acme.example", added.TemporaryPassword)
	if !second.PasswordChangeRequired {
		t.Error("an added administrator is not asked for a new password")
	}

	// The roles were seeded once, with the tenant; a second administrator
	// joins the existing administrator role.
	trail := actions(s.auditTrail(account.ID))
	if n := len(slices.DeleteFunc(slices.Clone(trail), func(a string) bool { return a != "role.defaults_created" })); n != 1 {
		t.Errorf("default roles were created %d times: %v", n, trail)
	}
}

// --- password reset ------------------------------------------------------------

func TestPasswordResetIsOffWithoutADeliveryChannel(t *testing.T) {
	s := newServer(t, nil)
	account := s.provision("aisha@acme.example")
	for _, path := range []string{"/api/v1/auth/password/forgot", "/api/v1/auth/password/reset"} {
		s.do("POST", path, request{tenant: account.Slug, body: map[string]any{"identifier": account.adminEmail}}).
			want(http.StatusNotFound, "route_not_found")
	}
}

func TestPasswordResetThroughTheDevelopmentChannel(t *testing.T) {
	s := newServer(t, func(cfg *config.Config) {
		cfg.Env = config.EnvDevelopment
		cfg.Auth.PasswordResetDelivery = config.ResetDeliveryLog
	})
	account, old := s.signedInAdmin("aisha@acme.example")
	tenant := account.Slug
	forgot := func(identifier string) {
		t.Helper()
		res := s.do("POST", "/api/v1/auth/password/forgot", request{tenant: tenant, body: map[string]any{"identifier": identifier}})
		res.want(http.StatusAccepted, "")
		if len(res.body) != 0 {
			t.Errorf("the answer to a reset request says something: %s", res.body)
		}
	}

	// Asking for an unknown user looks exactly like asking for a known one,
	// and delivers nothing.
	forgot("nobody@acme.example")
	if sent := s.logs.records("password reset token ("); len(sent) != 0 {
		t.Fatalf("a token was delivered for an unknown user: %v", sent)
	}
	forgot(account.adminEmail)
	sent := s.logs.records("password reset token (")
	if len(sent) != 1 || sent[0]["tenant"] != tenant || sent[0]["email"] != account.adminEmail {
		t.Fatalf("delivered: %v", sent)
	}
	token, _ := sent[0]["token"].(string)

	reset := func(token, password string) response {
		return s.do("POST", "/api/v1/auth/password/reset", request{tenant: tenant, body: map[string]any{
			"token": token, "new_password": password,
		}})
	}
	reset("not-the-token", "a brand new password").want(http.StatusBadRequest, "invalid_reset_token")
	reset(token, "short").want(http.StatusBadRequest, "password_invalid")
	// A refused password does not burn the token.
	reset(token, "a brand new password").want(http.StatusNoContent, "")
	reset(token, "yet another password").want(http.StatusBadRequest, "invalid_reset_token")

	// The reset signs every device out and replaces the password.
	s.do("GET", "/api/v1/me", request{tenant: tenant, bearer: old.AccessToken}).want(http.StatusUnauthorized, "invalid_token")
	s.do("POST", "/api/v1/auth/login", request{tenant: tenant, body: map[string]any{
		"identifier": account.adminEmail, "password": ownPassword,
	}}).want(http.StatusUnauthorized, "invalid_credentials")
	s.login(tenant, account.adminEmail, "a brand new password")

	// The token never reaches the database or the audit trail in the clear.
	var leaked int
	db := pg.NewDB(s.pool)
	err := db.WithinTenantTx(context.Background(), account.ID, func(ctx context.Context) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		return q.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM audit_log WHERE position($1 in audit_log::text) > 0)
			     + (SELECT count(*) FROM password_resets WHERE position($1 in password_resets::text) > 0)`, token).Scan(&leaked)
	})
	if err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Errorf("the reset token is stored in the clear in %d rows", leaked)
	}
}

// --- the edge ------------------------------------------------------------------

func TestCredentialRoutesAreThrottledPerClient(t *testing.T) {
	s := newServer(t, func(cfg *config.Config) { cfg.RateLimitAuthPerMinute = 4 }) // a burst of 5
	account := s.provision("aisha@acme.example")
	attempt := func(remoteIP string) response {
		t.Helper()
		body := strings.NewReader(`{"identifier":"nobody@acme.example","password":"guess"}`)
		r := httptest.NewRequest("POST", "/api/v1/auth/login", body)
		r.RemoteAddr = remoteIP + ":40000"
		r.Header.Set("X-Tenant", account.Slug)
		// Not a trusted proxy: the header must not let a client pick its
		// own bucket.
		r.Header.Set("X-Forwarded-For", uuid.NewString())
		rec := httptest.NewRecorder()
		s.handler.ServeHTTP(rec, r)
		return response{t: t, status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
	}

	for range 5 {
		attempt("198.51.100.7").want(http.StatusUnauthorized, "invalid_credentials")
	}
	res := attempt("198.51.100.7").want(http.StatusTooManyRequests, "rate_limited")
	if res.header.Get("Retry-After") == "" {
		t.Error("a throttled response does not say when to retry")
	}
	// Another client is unaffected, and so are the probes.
	attempt("198.51.100.8").want(http.StatusUnauthorized, "invalid_credentials")
}

func TestGeneralLimitSparesTheProbes(t *testing.T) {
	s := newServer(t, func(cfg *config.Config) { cfg.RateLimitAPIPerMinute = 1 }) // a burst of 20
	var throttled bool
	for range 25 {
		if s.do("GET", "/api/v1/tenant", request{tenant: "no-such-tenant"}).status == http.StatusTooManyRequests {
			throttled = true
		}
	}
	if !throttled {
		t.Fatal("the general limit never engaged")
	}
	s.do("GET", "/healthz", request{}).want(http.StatusOK, "")
	s.do("GET", "/readyz", request{}).want(http.StatusOK, "")
}

func TestCORS(t *testing.T) {
	s := newServer(t, func(cfg *config.Config) { cfg.CORSAllowedOrigins = []string{"https://*.hajjcc.example"} })
	preflight := func(origin string) response {
		return s.do("OPTIONS", "/api/v1/auth/login", request{headers: map[string]string{
			"Origin": origin, "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type, x-tenant",
		}})
	}

	res := preflight("https://acme.hajjcc.example").want(http.StatusNoContent, "")
	if got := res.header.Get("Access-Control-Allow-Origin"); got != "https://acme.hajjcc.example" {
		t.Errorf("Access-Control-Allow-Origin %q", got)
	}
	if got := res.header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") || !strings.Contains(got, "X-Tenant") {
		t.Errorf("Access-Control-Allow-Headers %q", got)
	}
	if res.header.Get("Access-Control-Allow-Credentials") != "" {
		t.Error("cross-origin credentials are allowed; the API uses bearer tokens only")
	}
	if got := preflight("https://evil.example").header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("a foreign origin was allowed: %q", got)
	}

	// A refusal still reaches the page that asked.
	res = s.do("GET", "/api/v1/me", request{tenant: "no-such-tenant", headers: map[string]string{"Origin": "https://acme.hajjcc.example"}})
	if got := res.header.Get("Access-Control-Allow-Origin"); got != "https://acme.hajjcc.example" {
		t.Errorf("an error response without CORS headers (Access-Control-Allow-Origin %q)", got)
	}
}

func TestOperationalEndpoints(t *testing.T) {
	s := newServer(t, func(c *config.Config) { c.APIDocsEnabled = true })

	res := s.do("GET", "/openapi.yaml", request{}).want(http.StatusOK, "")
	if !bytes.HasPrefix(res.body, []byte("openapi: 3.1")) {
		t.Errorf("/openapi.yaml does not serve the specification: %.40s", res.body)
	}
	res = s.do("GET", "/docs", request{}).want(http.StatusOK, "")
	if !bytes.Contains(res.body, []byte("swagger-ui")) || !bytes.Contains(res.body, []byte("/openapi.yaml")) {
		t.Errorf("/docs does not serve Swagger UI: %.80s", res.body)
	}

	res = s.do("GET", "/api/v1/nothing-here", request{headers: map[string]string{"X-Request-ID": "trace-me-42"}})
	res.want(http.StatusNotFound, "route_not_found")
	if got := res.header.Get("X-Request-ID"); got != "trace-me-42" {
		t.Errorf("X-Request-ID %q, want the caller's", got)
	}
	res = s.do("DELETE", "/api/v1/me", request{}).want(http.StatusMethodNotAllowed, "method_not_allowed")
	if res.header.Get("Allow") == "" {
		t.Error("405 without an Allow header")
	}

	// Without a key the control plane does not exist.
	closed := newServer(t, func(cfg *config.Config) { cfg.PlatformAPIKey = "" })
	closed.do("GET", "/platform/v1/tenants", request{bearer: platformKey}).want(http.StatusNotFound, "route_not_found")
	s.do("GET", "/platform/v1/tenants", request{bearer: "wrong-" + platformKey}).want(http.StatusUnauthorized, "invalid_token")
}

// An access token signed with the previous key keeps working while keys are
// rotated; one signed with an unknown key never does.
func TestSigningKeyRotation(t *testing.T) {
	old := newServer(t, nil)
	account, issued := old.signedInAdmin("aisha@acme.example")

	rotated := newServer(t, func(cfg *config.Config) {
		cfg.Auth.PreviousSigningKey = cfg.Auth.SigningKey
		cfg.Auth.SigningKey = strings.Repeat("n", config.MinAuthSigningKeyLength)
	})
	rotated.do("GET", "/api/v1/me", request{tenant: account.Slug, bearer: issued.AccessToken}).want(http.StatusOK, "")

	replaced := newServer(t, func(cfg *config.Config) {
		cfg.Auth.SigningKey = strings.Repeat("x", config.MinAuthSigningKeyLength)
	})
	res := replaced.do("GET", "/api/v1/me", request{tenant: account.Slug, bearer: issued.AccessToken})
	res.want(http.StatusUnauthorized, "invalid_token")
	if got := res.header.Get("WWW-Authenticate"); !strings.HasPrefix(got, "Bearer") {
		t.Errorf("WWW-Authenticate %q", got)
	}
	// Sessions live in the database, not in the key: the refresh token
	// still works and yields a token under the new key.
	var renewed tokens
	replaced.do("POST", "/api/v1/auth/refresh", request{tenant: account.Slug, body: map[string]any{
		"refresh_token": issued.RefreshToken,
	}}).want(http.StatusOK, "").decode(&renewed)
	replaced.do("GET", "/api/v1/me", request{tenant: account.Slug, bearer: renewed.AccessToken}).want(http.StatusOK, "")
}

func TestNewHandlerRefusesBadConfiguration(t *testing.T) {
	pool := pgtest.App(t)
	log := slog.New(slog.NewJSONHandler(&logBuffer{}, nil))
	for name, configure := range map[string]func(*config.Config){
		"a short signing key":          func(cfg *config.Config) { cfg.Auth.SigningKey = "short" },
		"a short previous signing key": func(cfg *config.Config) { cfg.Auth.PreviousSigningKey = "short" },
		"a malformed origin":           func(cfg *config.Config) { cfg.CORSAllowedOrigins = []string{"acme.example"} },
	} {
		cfg := testConfig()
		configure(&cfg)
		if _, err := newHandler(cfg, log, pool); err == nil {
			t.Errorf("%s: the API was built", name)
		}
	}
}

// Organization topology and delegated staffing through the real HTTP stack.
func TestOrganizationTopologyJourney(t *testing.T) {
	s := newServer(t, nil)
	account, tok := s.signedInAdmin("topology@acme.example")
	tenant, bearer := account.Slug, tok.AccessToken
	admin := request{tenant: tenant, bearer: bearer}

	var season struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/seasons", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"year": 2031, "name": "Hajj 1452", "starts_on": "2031-05-01", "ends_on": "2031-06-20", "phase": "pre",
	}}).want(http.StatusCreated, "").decode(&season)
	s.do("POST", "/api/v1/seasons/"+season.ID.String()+"/activate", admin).want(http.StatusOK, "")

	var sector, region, camp, tent, contractor struct {
		ID   uuid.UUID `json:"id"`
		Code string    `json:"code"`
		Name string    `json:"name"`
	}
	s.do("POST", "/api/v1/sectors", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"code": "ARF", "name": "Arafat",
	}}).want(http.StatusCreated, "").decode(&sector)
	s.do("POST", "/api/v1/regions", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"sector_id": sector.ID, "code": "IRQ", "name": "Iraq", "country_code": "IQ",
	}}).want(http.StatusCreated, "").decode(&region)
	s.do("POST", "/api/v1/camps", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"season_id": season.ID, "region_id": region.ID, "number": 1, "name": "Camp 1",
	}}).want(http.StatusCreated, "").decode(&camp)
	s.do("POST", "/api/v1/contractors", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "CoolAir", "status": "active",
	}}).want(http.StatusCreated, "").decode(&contractor)

	s.do("POST", "/api/v1/tents", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"camp_id": camp.ID, "number": 10, "name": "T-10", "audience": "private",
		"category": "pilgrim_accommodation", "status": "planned",
		"service_class": "standard", "quality_grade": "B",
		"components": []map[string]any{{
			"component": "hvac", "contractor_id": contractor.ID, "contractor_name": "forged", "handover_status": "pending",
		}},
	}}).want(http.StatusCreated, "").decode(&tent)
	if tent.Code != "ARF-IRQ-C01-T010" {
		t.Fatalf("tent code %q", tent.Code)
	}
	var tentDetail struct {
		Components []struct {
			ContractorName string `json:"contractor_name"`
		} `json:"components"`
	}
	s.do("GET", "/api/v1/tents/"+tent.ID.String(), admin).want(http.StatusOK, "").decode(&tentDetail)
	if len(tentDetail.Components) != 1 || tentDetail.Components[0].ContractorName != "CoolAir" {
		t.Fatalf("contractor name not taken from directory: %+v", tentDetail.Components)
	}

	s.do("PUT", "/api/v1/contractors/"+contractor.ID.String(), request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "CoolAir", "status": "inactive",
	}}).want(http.StatusOK, "")
	s.do("POST", "/api/v1/tents", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"camp_id": camp.ID, "number": 11, "name": "T-11", "audience": "private",
		"category": "pilgrim_accommodation", "status": "planned",
		"service_class": "standard", "quality_grade": "B",
		"components": []map[string]any{{
			"component": "hvac", "contractor_id": contractor.ID, "contractor_name": "CoolAir", "handover_status": "pending",
		}},
	}}).want(http.StatusConflict, "contractor_inactive")

	s.do("PUT", "/api/v1/sectors/"+sector.ID.String(), request{tenant: tenant, bearer: bearer, body: map[string]any{
		"code": "AR2", "name": "Arafat",
	}}).want(http.StatusOK, "")
	s.do("GET", "/api/v1/tents/"+tent.ID.String(), admin).want(http.StatusOK, "").decode(&tent)
	if tent.Code != "AR2-IRQ-C01-T010" {
		t.Fatalf("after sector code change: tent code %q", tent.Code)
	}

	var scopedRole struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/roles", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "Camp Topologist", "level": 41, "scope_type": "camp",
		"permissions": []string{"topology.manage", "user.provision.child"},
	}}).want(http.StatusCreated, "").decode(&scopedRole)

	var staffed struct {
		User struct {
			ID uuid.UUID `json:"id"`
		} `json:"user"`
		TemporaryPassword string `json:"temporary_password"`
	}
	s.do("POST", "/api/v1/users", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"full_name": "Camp Lead", "email": "lead@acme.example",
		"assignments": []map[string]any{{
			"role_id": scopedRole.ID, "scope_id": camp.ID,
		}},
	}}).want(http.StatusCreated, "").decode(&staffed)

	leadTok := s.login(tenant, "lead@acme.example", staffed.TemporaryPassword)
	s.do("POST", "/api/v1/auth/password/change", request{tenant: tenant, bearer: leadTok.AccessToken, body: map[string]any{
		"current_password": staffed.TemporaryPassword, "new_password": ownPassword,
	}}).want(http.StatusNoContent, "")
	lead := request{tenant: tenant, bearer: leadTok.AccessToken}

	s.do("POST", "/api/v1/sectors", request{tenant: tenant, bearer: leadTok.AccessToken, body: map[string]any{
		"code": "MNA", "name": "Mina",
	}}).want(http.StatusForbidden, "out_of_scope")
	s.do("GET", "/api/v1/camps/"+camp.ID.String(), lead).want(http.StatusOK, "")

	s.do("POST", "/api/v1/users/"+staffed.User.ID.String()+"/password-reset", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/users/"+staffed.User.ID.String()+"/disable", admin).want(http.StatusOK, "")

	trail := actions(s.auditTrail(account.ID))
	for _, want := range []string{"season.created", "sector.created", "tent.created", "user.created", "user.password_reset", "user.disabled"} {
		if !slices.Contains(trail, want) {
			t.Errorf("audit missing %s in %v", want, trail)
		}
	}
}

func TestWorkManagementJourney(t *testing.T) {
	s := newServer(t, nil)
	account, tok := s.signedInAdmin("work@acme.example")
	tenant, bearer := account.Slug, tok.AccessToken
	admin := request{tenant: tenant, bearer: bearer}

	var season, sector, region, camp struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/seasons", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"year": 2032, "name": "Hajj 1453", "starts_on": "2032-05-01", "ends_on": "2032-06-20", "phase": "pre",
	}}).want(http.StatusCreated, "").decode(&season)
	s.do("POST", "/api/v1/seasons/"+season.ID.String()+"/activate", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/sectors", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"code": "MNA", "name": "Mina",
	}}).want(http.StatusCreated, "").decode(&sector)
	s.do("POST", "/api/v1/regions", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"sector_id": sector.ID, "code": "TUR", "name": "Türkiye", "country_code": "TR",
	}}).want(http.StatusCreated, "").decode(&region)
	s.do("POST", "/api/v1/camps", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"season_id": season.ID, "region_id": region.ID, "number": 1, "name": "Camp 1",
	}}).want(http.StatusCreated, "").decode(&camp)

	var profile struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/sla-profiles", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "Standard", "warn_after_minutes": 30, "breach_after_minutes": 120,
		"escalation_ladder": []map[string]any{{"after_minutes": 60, "label": "sector_gm"}},
	}}).want(http.StatusCreated, "").decode(&profile)

	var task struct {
		ID     uuid.UUID `json:"id"`
		Status string    `json:"status"`
	}
	s.do("POST", "/api/v1/tasks", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"title": "Repair HVAC", "priority": "high", "program": "custom",
		"scope_kind": "camp", "scope_id": camp.ID, "sla_profile_id": profile.ID,
	}}).want(http.StatusCreated, "").decode(&task)

	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/assign", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"assignee_id": account.Admin.ID,
	}}).want(http.StatusOK, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/start", admin).want(http.StatusOK, "").decode(&task)
	if task.Status != "in_progress" {
		t.Fatalf("status %q", task.Status)
	}
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/complete", admin).want(http.StatusConflict, "task_transition_invalid")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/evidence", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"kind": "photo", "object_key": "uploads/hvac-done.jpg", "content_type": "image/jpeg",
	}}).want(http.StatusCreated, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/submit-test", admin).want(http.StatusOK, "").decode(&task)
	if task.Status != "ready_to_test" {
		t.Fatalf("status %q", task.Status)
	}
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/verify", admin).want(http.StatusOK, "").decode(&task)
	if task.Status != "done" {
		t.Fatalf("status %q", task.Status)
	}

	trail := actions(s.auditTrail(account.ID))
	for _, want := range []string{"sla_profile.created", "task.created", "task.assigned", "task.started", "task_unit.submitted_for_test", "task_unit.verified"} {
		if !slices.Contains(trail, want) {
			t.Errorf("audit missing %s in %v", want, trail)
		}
	}
}

func TestOperationalProgramsJourney(t *testing.T) {
	s := newServer(t, nil)
	account, tok := s.signedInAdmin("programs@acme.example")
	tenant, bearer := account.Slug, tok.AccessToken
	admin := request{tenant: tenant, bearer: bearer}

	var season, sector, region, camp struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/seasons", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"year": 2033, "name": "Hajj 1454", "starts_on": "2033-05-01", "ends_on": "2033-06-20", "phase": "pre",
	}}).want(http.StatusCreated, "").decode(&season)
	s.do("POST", "/api/v1/seasons/"+season.ID.String()+"/activate", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/sectors", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"code": "MNA", "name": "Mina",
	}}).want(http.StatusCreated, "").decode(&sector)
	s.do("POST", "/api/v1/regions", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"sector_id": sector.ID, "code": "TUR", "name": "Türkiye", "country_code": "TR",
	}}).want(http.StatusCreated, "").decode(&region)
	s.do("POST", "/api/v1/camps", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"season_id": season.ID, "region_id": region.ID, "number": 1, "name": "Camp 1",
	}}).want(http.StatusCreated, "").decode(&camp)

	var cahiziye struct {
		Batch struct {
			ID      uuid.UUID `json:"id"`
			Program string    `json:"program"`
		} `json:"batch"`
		Tasks []struct {
			ID      uuid.UUID `json:"id"`
			Program string    `json:"program"`
		} `json:"tasks"`
	}
	s.do("POST", "/api/v1/programs/cahiziye/imports", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "Cahiziye master", "season_id": season.ID,
		"items": []map[string]any{{
			"code": "CZ-01", "title": "Power feed ready", "scope_kind": "camp", "scope_id": camp.ID,
		}},
	}}).want(http.StatusCreated, "").decode(&cahiziye)
	if cahiziye.Batch.Program != "cahiziye" || len(cahiziye.Tasks) != 1 {
		t.Fatalf("cahiziye %+v", cahiziye)
	}

	var imtithal struct {
		Batch struct {
			ID uuid.UUID `json:"id"`
		} `json:"batch"`
		Tasks []struct {
			ID     uuid.UUID `json:"id"`
			Status string    `json:"status"`
		} `json:"tasks"`
	}
	s.do("POST", "/api/v1/programs/imtithal/checklists", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"name": "Nusuk week-1", "camp_ids": []uuid.UUID{camp.ID},
		"items": []map[string]any{{"code": "IM-01", "title": "Fire extinguisher placed"}},
	}}).want(http.StatusCreated, "").decode(&imtithal)
	if len(imtithal.Tasks) != 1 {
		t.Fatalf("imtithal tasks %d", len(imtithal.Tasks))
	}
	taskID := imtithal.Tasks[0].ID.String()

	s.do("POST", "/api/v1/tasks/"+taskID+"/complete", admin).want(http.StatusConflict, "task_transition_invalid")
	s.do("POST", "/api/v1/tasks/"+taskID+"/evidence", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"kind": "photo", "object_key": "uploads/camp1/im-01.jpg", "content_type": "image/jpeg",
	}}).want(http.StatusCreated, "")
	s.do("POST", "/api/v1/tasks/"+taskID+"/submit-test", admin).want(http.StatusOK, "")
	var verified struct {
		Status string `json:"status"`
	}
	s.do("POST", "/api/v1/tasks/"+taskID+"/verify", admin).want(http.StatusOK, "").decode(&verified)
	if verified.Status != "done" {
		t.Fatalf("status %q", verified.Status)
	}

	var qq struct {
		ID      uuid.UUID `json:"id"`
		Program string    `json:"program"`
		Status  string    `json:"status"`
	}
	s.do("POST", "/api/v1/tasks", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"title": "Extra mattresses", "program": "quality_quantity",
		"scope_kind": "region", "scope_id": region.ID,
	}}).want(http.StatusCreated, "").decode(&qq)
	if qq.Program != "quality_quantity" {
		t.Fatalf("qq program %s", qq.Program)
	}
	s.do("POST", "/api/v1/tasks/"+qq.ID.String()+"/complete", admin).want(http.StatusConflict, "task_transition_invalid")
	s.do("POST", "/api/v1/tasks/"+qq.ID.String()+"/evidence", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"kind": "photo", "object_key": "uploads/qq-mattress.jpg",
	}}).want(http.StatusCreated, "")
	s.do("POST", "/api/v1/tasks/"+qq.ID.String()+"/submit-test", admin).want(http.StatusOK, "").decode(&qq)
	s.do("POST", "/api/v1/tasks/"+qq.ID.String()+"/verify", admin).want(http.StatusOK, "").decode(&qq)
	if qq.Status != "done" {
		t.Fatalf("qq status %q", qq.Status)
	}
}

func TestMultiSiteTaskProgress(t *testing.T) {
	s := newServer(t, nil)
	account, tok := s.signedInAdmin("multisite@acme.example")
	tenant, bearer := account.Slug, tok.AccessToken
	admin := request{tenant: tenant, bearer: bearer}

	var season, sector, region, camp struct {
		ID uuid.UUID `json:"id"`
	}
	s.do("POST", "/api/v1/seasons", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"year": 2034, "name": "Hajj 1455", "starts_on": "2034-05-01", "ends_on": "2034-06-20", "phase": "pre",
	}}).want(http.StatusCreated, "").decode(&season)
	s.do("POST", "/api/v1/seasons/"+season.ID.String()+"/activate", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/sectors", request{tenant: tenant, bearer: bearer, body: map[string]any{"code": "MNA", "name": "Mina"}}).
		want(http.StatusCreated, "").decode(&sector)
	s.do("POST", "/api/v1/regions", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"sector_id": sector.ID, "code": "TUR", "name": "Türkiye", "country_code": "TR",
	}}).want(http.StatusCreated, "").decode(&region)
	s.do("POST", "/api/v1/camps", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"season_id": season.ID, "region_id": region.ID, "number": 1, "name": "Camp 1",
	}}).want(http.StatusCreated, "").decode(&camp)
	for _, n := range []int{1, 2} {
		s.do("POST", "/api/v1/tents", request{tenant: tenant, bearer: bearer, body: map[string]any{
			"camp_id": camp.ID, "number": n, "name": "Tent-" + string(rune('A'-1+n)),
			"audience": "private", "category": "pilgrim_accommodation", "status": "planned",
			"service_class": "standard", "quality_grade": "C",
		}}).want(http.StatusCreated, "")
	}

	var task struct {
		ID              uuid.UUID  `json:"id"`
		AssigneeID      *uuid.UUID `json:"assignee_id"`
		UnitsTotal      int        `json:"units_total"`
		UnitsDone       int        `json:"units_done"`
		ProgressPercent int        `json:"progress_percent"`
		Status          string     `json:"status"`
	}
	s.do("POST", "/api/v1/tasks", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"title": "Fire kit in every tent", "program": "cahiziye",
		"scope_kind": "camp", "scope_id": camp.ID, "expand_units": "tent",
		"assignee_id": account.Admin.ID,
	}}).want(http.StatusCreated, "").decode(&task)
	if task.UnitsTotal != 2 || task.AssigneeID == nil || *task.AssigneeID != account.Admin.ID {
		t.Fatalf("task %+v", task)
	}
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/submit-test", admin).
		want(http.StatusConflict, "task_units_required")

	var units struct {
		Items []struct {
			ID     uuid.UUID  `json:"id"`
			TentID *uuid.UUID `json:"tent_id"`
			Status string     `json:"status"`
		} `json:"items"`
	}
	s.do("GET", "/api/v1/tasks/"+task.ID.String()+"/units", admin).want(http.StatusOK, "").decode(&units)
	if len(units.Items) != 2 {
		t.Fatalf("units %d", len(units.Items))
	}
	first := units.Items[0].ID.String()
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+first+"/evidence", request{
		tenant: tenant, bearer: bearer,
		body: map[string]any{"kind": "photo", "object_key": "uploads/tent-1.jpg"},
	}).want(http.StatusCreated, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+first+"/submit-test", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+first+"/verify", admin).want(http.StatusOK, "")

	s.do("GET", "/api/v1/tasks/"+task.ID.String(), admin).want(http.StatusOK, "").decode(&task)
	if task.UnitsDone != 1 || task.ProgressPercent != 50 || task.Status != "in_progress" {
		t.Fatalf("after one tent %+v", task)
	}

	second := units.Items[1].ID.String()
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+second+"/evidence", request{
		tenant: tenant, bearer: bearer,
		body: map[string]any{"kind": "photo", "object_key": "uploads/tent-2.jpg"},
	}).want(http.StatusCreated, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+second+"/submit-test", admin).want(http.StatusOK, "")
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+second+"/verify", admin).want(http.StatusOK, "")
	s.do("GET", "/api/v1/tasks/"+task.ID.String(), admin).want(http.StatusOK, "").decode(&task)
	if task.UnitsDone != 2 || task.ProgressPercent != 100 || task.Status != "done" {
		t.Fatalf("after both tents %+v", task)
	}
}

func TestAnnouncementReadUnderstood(t *testing.T) {
	s := newServer(t, nil)
	account, tok := s.signedInAdmin("announce@acme.example")
	tenant, bearer := account.Slug, tok.AccessToken
	admin := request{tenant: tenant, bearer: bearer}

	var task struct {
		ID              uuid.UUID `json:"id"`
		Program         string    `json:"program"`
		UnitsTotal      int       `json:"units_total"`
		UnitsDone       int       `json:"units_done"`
		ProgressPercent int       `json:"progress_percent"`
		Status          string    `json:"status"`
	}
	s.do("POST", "/api/v1/tasks", request{tenant: tenant, bearer: bearer, body: map[string]any{
		"title": "Safety briefing", "program": "announcement",
		"recipient_ids":  []uuid.UUID{account.Admin.ID},
		"sla_profile_id": nil,
	}}).want(http.StatusCreated, "").decode(&task)
	if task.Program != "announcement" || task.UnitsTotal != 1 {
		t.Fatalf("task %+v", task)
	}

	var units struct {
		Items []struct {
			ID          uuid.UUID  `json:"id"`
			RecipientID *uuid.UUID `json:"recipient_id"`
			Status      string     `json:"status"`
		} `json:"items"`
	}
	s.do("GET", "/api/v1/tasks/"+task.ID.String()+"/units", admin).want(http.StatusOK, "").decode(&units)
	if len(units.Items) != 1 || units.Items[0].RecipientID == nil || *units.Items[0].RecipientID != account.Admin.ID {
		t.Fatalf("units %+v", units.Items)
	}
	unitID := units.Items[0].ID.String()
	s.do("POST", "/api/v1/tasks/"+task.ID.String()+"/units/"+unitID+"/acknowledge", admin).want(http.StatusOK, "")
	s.do("GET", "/api/v1/tasks/"+task.ID.String(), admin).want(http.StatusOK, "").decode(&task)
	if task.UnitsDone != 1 || task.ProgressPercent != 100 || task.Status != "done" {
		t.Fatalf("acked %+v", task)
	}
}
