package http_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	tenancyhttp "github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/adapter/http"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/tenancytest"
)

const (
	platformKey = "test-platform-key-0123456789abcdef"
	baseDomain  = "hajj360.test"
	adminJSON   = `"admin":{"full_name":"Aisha Admin","email":"admin@example.com"}`
)

// newAPI wires the tenancy module the way cmd/api does, on an in-memory store.
func newAPI() http.Handler {
	repo := tenancytest.NewRepository()
	rsp := httpx.NewResponder(slog.New(slog.NewTextHandler(io.Discard, nil)))
	cache := app.NewCachingSlugFinder(repo, time.Minute, time.Now)
	mux := http.NewServeMux()

	admins := &tenancytest.Admins{}
	tenancyhttp.NewPlatformHandler(rsp,
		app.NewProvisionTenant(repo, repo, admins, time.Now),
		app.NewAddTenantAdmin(repo, repo, admins),
		app.NewChangeTenantStatus(repo, repo, cache, time.Now),
		app.NewTenantQueries(repo),
	).Register(mux, httpx.BearerAuth(rsp, platformKey))

	tenancyhttp.NewTenantHandler(rsp).Register(mux, tenancyhttp.RequireTenant(rsp, app.NewResolveTenant(cache),
		tenancyhttp.SubdomainSource{BaseDomain: baseDomain},
		tenancyhttp.HeaderSource{Header: tenancyhttp.TenantHeader},
	))
	return httpx.Chain(mux, httpx.RequestID())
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

type request struct {
	method, path, body string
	host               string
	header             map[string]string
	noAuth             bool
}

func do(t *testing.T, api http.Handler, in request) response {
	t.Helper()
	req := httptest.NewRequest(in.method, in.path, strings.NewReader(in.body))
	if in.host != "" {
		req.Host = in.host
	}
	if !in.noAuth && strings.HasPrefix(in.path, "/platform/") {
		req.Header.Set("Authorization", "Bearer "+platformKey)
	}
	for k, v := range in.header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, req)

	out := response{status: rec.Code, header: rec.Header()}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out.body); err != nil {
			t.Fatalf("%s %s: response is not JSON: %v\n%s", in.method, in.path, err, rec.Body)
		}
	}
	return out
}

func createTenant(t *testing.T, api http.Handler, slug string) response {
	t.Helper()
	res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants",
		body: `{"slug":"` + slug + `","name":"Tenant ` + slug + `","default_locale":"tr","timezone":"Asia/Riyadh",` + adminJSON + `}`})
	if res.status != http.StatusCreated {
		t.Fatalf("create tenant %s: status %d, body %v", slug, res.status, res.body)
	}
	return res
}

func TestControlPlaneRequiresPlatformKey(t *testing.T) {
	api := newAPI()
	routes := []request{
		{method: http.MethodPost, path: "/platform/v1/tenants", body: `{}`},
		{method: http.MethodGet, path: "/platform/v1/tenants"},
		{method: http.MethodGet, path: "/platform/v1/tenants/0190a000-0000-7000-8000-000000000000"},
		{method: http.MethodPost, path: "/platform/v1/tenants/0190a000-0000-7000-8000-000000000000/admins", body: `{}`},
		{method: http.MethodPost, path: "/platform/v1/tenants/0190a000-0000-7000-8000-000000000000/suspend"},
		{method: http.MethodPost, path: "/platform/v1/tenants/0190a000-0000-7000-8000-000000000000/activate"},
		{method: http.MethodPost, path: "/platform/v1/tenants/0190a000-0000-7000-8000-000000000000/archive"},
	}
	for _, route := range routes {
		route.noAuth = true
		if res := do(t, api, route); res.status != http.StatusUnauthorized {
			t.Errorf("%s %s without a key: status %d, want 401", route.method, route.path, res.status)
		}
		route.header = map[string]string{"Authorization": "Bearer wrong-key-wrong-key-wrong-key-wrong"}
		if res := do(t, api, route); res.status != http.StatusUnauthorized {
			t.Errorf("%s %s with a wrong key: status %d, want 401", route.method, route.path, res.status)
		}
	}

	// A valid tenant header is not a credential for the control plane.
	createTenant(t, api, "acme")
	res := do(t, api, request{method: http.MethodGet, path: "/platform/v1/tenants", noAuth: true,
		header: map[string]string{tenancyhttp.TenantHeader: "acme"}})
	if res.status != http.StatusUnauthorized {
		t.Errorf("tenant header on the control plane: status %d, want 401", res.status)
	}
}

func TestProvisionTenant(t *testing.T) {
	api := newAPI()

	created := createTenant(t, api, "acme")
	id := created.str("id")
	if created.str("status") != "active" || created.str("slug") != "acme" || created.str("default_locale") != "tr" {
		t.Errorf("unexpected tenant: %v", created.body)
	}
	if got, want := created.header.Get("Location"), "/platform/v1/tenants/"+id; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	fetched := do(t, api, request{method: http.MethodGet, path: created.header.Get("Location")})
	if fetched.status != http.StatusOK || fetched.str("id") != id {
		t.Errorf("GET Location: status %d, body %v", fetched.status, fetched.body)
	}

	t.Run("duplicate slug", func(t *testing.T) {
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants",
			body: `{"slug":"acme","name":"Other","default_locale":"en","timezone":"Asia/Riyadh",` + adminJSON + `}`})
		if res.status != http.StatusConflict || res.str("code") != "tenant_slug_taken" {
			t.Errorf("status %d code %q, want 409 tenant_slug_taken", res.status, res.str("code"))
		}
	})

	t.Run("invalid fields are all reported", func(t *testing.T) {
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants",
			body: `{"slug":"api","name":"","default_locale":"xx","timezone":"Nowhere",` + adminJSON + `}`})
		if res.status != http.StatusBadRequest || res.str("code") != "tenant_invalid" {
			t.Fatalf("status %d code %q, want 400 tenant_invalid", res.status, res.str("code"))
		}
		fields, _ := res.body["errors"].(map[string]any)
		for _, field := range []string{"slug", "name", "default_locale", "timezone"} {
			if fields[field] == nil {
				t.Errorf("no error reported for %q: %v", field, fields)
			}
		}
	})

	t.Run("unknown JSON field", func(t *testing.T) {
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants",
			body: `{"slug":"other","name":"Other","default_locale":"en","timezone":"Asia/Riyadh","status":"archived"}`})
		if res.status != http.StatusBadRequest || res.str("code") != "invalid_json" {
			t.Errorf("status %d code %q, want 400 invalid_json", res.status, res.str("code"))
		}
	})

	t.Run("unknown and malformed ids are not found", func(t *testing.T) {
		for _, id := range []string{"0190a000-0000-7000-8000-000000000000", "not-a-uuid"} {
			res := do(t, api, request{method: http.MethodGet, path: "/platform/v1/tenants/" + id})
			if res.status != http.StatusNotFound || res.str("code") != "tenant_not_found" {
				t.Errorf("GET %s: status %d code %q, want 404 tenant_not_found", id, res.status, res.str("code"))
			}
		}
	})
}

func TestProvisionTenantReturnsItsFirstAdministrator(t *testing.T) {
	api := newAPI()

	created := createTenant(t, api, "acme")
	admin, _ := created.body["admin"].(map[string]any)
	if admin["id"] == "" || admin["id"] == nil || admin["temporary_password"] == "" || admin["temporary_password"] == nil {
		t.Errorf("the response carries no administrator account: %v", created.body)
	}
	if got := created.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q on a response that carries a password, want no-store", got)
	}

	// The password is shown once: reading the tenant back must not repeat it.
	fetched := do(t, api, request{method: http.MethodGet, path: created.header.Get("Location")})
	if _, ok := fetched.body["admin"]; ok {
		t.Errorf("GET tenant exposes the administrator account: %v", fetched.body)
	}

	t.Run("an administrator who cannot sign in is refused with the tenant", func(t *testing.T) {
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants",
			body: `{"slug":"globex","name":"Globex","default_locale":"en","timezone":"Asia/Riyadh","admin":{"full_name":"Nobody"}}`})
		if res.status != http.StatusBadRequest {
			t.Fatalf("status %d, want 400 (%v)", res.status, res.body)
		}
		list := do(t, api, request{method: http.MethodGet, path: "/platform/v1/tenants"})
		if items := list.body["items"].([]any); len(items) != 1 {
			t.Errorf("%d tenants exist after a refused provisioning, want 1", len(items))
		}
	})
}

func TestAddTenantAdministrator(t *testing.T) {
	api := newAPI()
	id := createTenant(t, api, "acme").str("id")

	res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants/" + id + "/admins",
		body: `{"full_name":"Second Admin","phone":"+966500000001"}`})
	if res.status != http.StatusCreated || res.str("id") == "" || res.str("temporary_password") == "" {
		t.Fatalf("status %d, body %v; want 201 with an account", res.status, res.body)
	}
	if got := res.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	for _, unknown := range []string{"0190a000-0000-7000-8000-000000000000", "not-a-uuid"} {
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants/" + unknown + "/admins",
			body: `{"full_name":"Second Admin","phone":"+966500000001"}`})
		if res.status != http.StatusNotFound || res.str("code") != "tenant_not_found" {
			t.Errorf("tenant %s: status %d code %q, want 404 tenant_not_found", unknown, res.status, res.str("code"))
		}
	}
}

func TestListTenants(t *testing.T) {
	api := newAPI()
	var want []string
	for _, slug := range []string{"one", "two", "three"} {
		want = append(want, createTenant(t, api, slug).str("slug"))
	}

	var got []string
	path := "/platform/v1/tenants?limit=2"
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("pagination does not terminate")
		}
		res := do(t, api, request{method: http.MethodGet, path: path})
		if res.status != http.StatusOK {
			t.Fatalf("list: status %d, body %v", res.status, res.body)
		}
		for _, item := range res.body["items"].([]any) {
			got = append(got, item.(map[string]any)["slug"].(string))
		}
		cursor, _ := res.body["next_cursor"].(string)
		if cursor == "" {
			break
		}
		path = "/platform/v1/tenants?limit=2&after=" + cursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("paged through %v, want %v", got, want)
	}

	empty := do(t, newAPI(), request{method: http.MethodGet, path: "/platform/v1/tenants"})
	if items, ok := empty.body["items"].([]any); !ok || len(items) != 0 {
		t.Errorf(`an empty list must be "items": [], got %v`, empty.body["items"])
	}

	for _, query := range []string{"limit=0", "limit=201", "limit=abc", "after=xyz"} {
		res := do(t, api, request{method: http.MethodGet, path: "/platform/v1/tenants?" + query})
		if res.status != http.StatusBadRequest || res.str("code") != "invalid_query" {
			t.Errorf("?%s: status %d code %q, want 400 invalid_query", query, res.status, res.str("code"))
		}
	}
}

func TestTenantLifecycleGovernsTenantPlane(t *testing.T) {
	api := newAPI()
	id := createTenant(t, api, "acme").str("id")

	current := func() response {
		t.Helper()
		return do(t, api, request{method: http.MethodGet, path: "/api/v1/tenant",
			header: map[string]string{tenancyhttp.TenantHeader: "acme"}})
	}
	transition := func(action string, wantStatus int, wantState string) {
		t.Helper()
		res := do(t, api, request{method: http.MethodPost, path: "/platform/v1/tenants/" + id + "/" + action})
		if res.status != wantStatus {
			t.Fatalf("%s: status %d, want %d (%v)", action, res.status, wantStatus, res.body)
		}
		if wantState != "" && res.str("status") != wantState {
			t.Fatalf("%s: tenant status %q, want %q", action, res.str("status"), wantState)
		}
	}

	if res := current(); res.status != http.StatusOK || res.str("name") != "Tenant acme" {
		t.Fatalf("active tenant: status %d, body %v", res.status, res.body)
	}

	transition("suspend", http.StatusOK, "suspended")
	if res := current(); res.status != http.StatusForbidden || res.str("code") != "tenant_suspended" {
		t.Errorf("suspended tenant: status %d code %q, want 403 tenant_suspended", res.status, res.str("code"))
	}
	transition("suspend", http.StatusConflict, "")

	transition("activate", http.StatusOK, "active")
	if res := current(); res.status != http.StatusOK {
		t.Errorf("re-activated tenant: status %d, want 200", res.status)
	}

	transition("archive", http.StatusOK, "archived")
	if res := current(); res.status != http.StatusNotFound || res.str("code") != "tenant_not_found" {
		t.Errorf("archived tenant: status %d code %q, want 404 tenant_not_found", res.status, res.str("code"))
	}
	transition("activate", http.StatusConflict, "")

	// The operator still sees the archived tenant.
	if res := do(t, api, request{method: http.MethodGet, path: "/platform/v1/tenants/" + id}); res.str("status") != "archived" {
		t.Errorf("control plane view of archived tenant: %v", res.body)
	}
}

func TestTenantResolution(t *testing.T) {
	api := newAPI()
	createTenant(t, api, "acme")
	createTenant(t, api, "globex")

	tests := []struct {
		name     string
		host     string
		header   string
		want     int
		wantSlug string
		wantCode string
	}{
		{name: "header", header: "acme", want: http.StatusOK, wantSlug: "acme"},
		{name: "header is case-insensitive", header: "ACME", want: http.StatusOK, wantSlug: "acme"},
		{name: "subdomain", host: "acme." + baseDomain, want: http.StatusOK, wantSlug: "acme"},
		{name: "subdomain with port and mixed case", host: "Acme." + baseDomain + ":8443", want: http.StatusOK, wantSlug: "acme"},
		{name: "subdomain wins over a conflicting header", host: "acme." + baseDomain, header: "globex", want: http.StatusOK, wantSlug: "acme"},
		{name: "header applies on a non-tenant host", host: "api.example.com", header: "globex", want: http.StatusOK, wantSlug: "globex"},
		{name: "no tenant at all", want: http.StatusBadRequest, wantCode: "tenant_required"},
		{name: "bare base domain", host: baseDomain, want: http.StatusBadRequest, wantCode: "tenant_required"},
		{name: "nested subdomain is not a tenant", host: "acme.evil." + baseDomain, want: http.StatusBadRequest, wantCode: "tenant_required"},
		{name: "look-alike domain", host: "acme.not" + baseDomain, want: http.StatusBadRequest, wantCode: "tenant_required"},
		{name: "unknown tenant", header: "nobody", want: http.StatusNotFound, wantCode: "tenant_not_found"},
		{name: "unknown subdomain", host: "nobody." + baseDomain, want: http.StatusNotFound, wantCode: "tenant_not_found"},
		{name: "malformed identifier", header: "../../etc", want: http.StatusNotFound, wantCode: "tenant_not_found"},
		{name: "reserved slug", host: "www." + baseDomain, want: http.StatusNotFound, wantCode: "tenant_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := request{method: http.MethodGet, path: "/api/v1/tenant", host: tt.host}
			if tt.header != "" {
				in.header = map[string]string{tenancyhttp.TenantHeader: tt.header}
			}
			res := do(t, api, in)
			if res.status != tt.want {
				t.Fatalf("status %d, want %d (%v)", res.status, tt.want, res.body)
			}
			if tt.wantSlug != "" && res.str("slug") != tt.wantSlug {
				t.Errorf("resolved tenant %q, want %q", res.str("slug"), tt.wantSlug)
			}
			if tt.wantCode != "" && res.str("code") != tt.wantCode {
				t.Errorf("code %q, want %q", res.str("code"), tt.wantCode)
			}
		})
	}
}

func TestCurrentTenantExposesOnlyPublicAttributes(t *testing.T) {
	api := newAPI()
	createTenant(t, api, "acme")

	res := do(t, api, request{method: http.MethodGet, path: "/api/v1/tenant",
		header: map[string]string{tenancyhttp.TenantHeader: "acme"}})

	// This endpoint is reachable without credentials: its shape is a contract.
	want := map[string]bool{"slug": true, "name": true, "default_locale": true, "timezone": true}
	for key := range res.body {
		if !want[key] {
			t.Errorf("unauthenticated tenant endpoint exposes %q", key)
		}
	}
	if len(res.body) != len(want) {
		t.Errorf("body = %v, want exactly the keys %v", res.body, want)
	}
}
