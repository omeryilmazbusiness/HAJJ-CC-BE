package http

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

// TenantHeader names the tenant for clients that do not use a tenant
// subdomain: mobile apps, integrations and local development.
const TenantHeader = "X-Tenant"

// IdentifierSource extracts the tenant identifier a request arrived with.
// New ways to address a tenant (a custom domain, a path prefix) are new
// implementations; the middleware does not change.
type IdentifierSource interface {
	Identify(r *http.Request) (identifier string, ok bool)
}

// SubdomainSource reads the tenant from "{slug}.{BaseDomain}".
type SubdomainSource struct {
	BaseDomain string
}

func (s SubdomainSource) Identify(r *http.Request) (string, bool) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	label, ok := strings.CutSuffix(host, "."+s.BaseDomain)
	// Exactly one label: "a.b.example.com" is not tenant "a.b".
	if !ok || label == "" || strings.Contains(label, ".") {
		return "", false
	}
	return label, true
}

// HeaderSource reads the tenant from a request header.
type HeaderSource struct {
	Header string
}

func (s HeaderSource) Identify(r *http.Request) (string, bool) {
	v := strings.TrimSpace(r.Header.Get(s.Header))
	return v, v != ""
}

type tenantResolver interface {
	Execute(ctx context.Context, identifier string) (*domain.Tenant, error)
}

var errTenantRequired = apperr.Invalid("tenant_required",
	"The request does not identify a tenant. Use the tenant's subdomain or the "+TenantHeader+" header.")

// RequireTenant binds each request to the tenant it addresses, trying the
// sources in order, and refuses requests for unknown, suspended or archived
// tenants.
//
// The identifier only selects which tenant a request is addressed to; it
// grants nothing. Authentication (identity module) must additionally verify
// that the caller's token was issued for this same tenant.
func RequireTenant(rsp *httpx.Responder, resolver tenantResolver, sources ...IdentifierSource) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			identifier, ok := identify(r, sources)
			if !ok {
				rsp.Error(w, r, errTenantRequired)
				return
			}
			tenant, err := resolver.Execute(r.Context(), identifier)
			if err != nil {
				rsp.Error(w, r, err)
				return
			}
			s := tenant.Snapshot()
			ctx := tenantctx.With(r.Context(), tenantctx.Tenant{
				ID:       s.ID,
				Slug:     string(s.Slug),
				Name:     s.Name,
				Locale:   string(s.Locale),
				Timezone: s.Timezone,
			})
			httpx.AddLogAttrs(ctx, slog.String("tenant", string(s.Slug)))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func identify(r *http.Request, sources []IdentifierSource) (string, bool) {
	for _, source := range sources {
		if identifier, ok := source.Identify(r); ok {
			return identifier, true
		}
	}
	return "", false
}

// TenantHandler serves the tenant plane's view of the current tenant.
type TenantHandler struct {
	rsp *httpx.Responder
}

func NewTenantHandler(rsp *httpx.Responder) *TenantHandler { return &TenantHandler{rsp: rsp} }

// Register mounts the tenant-plane routes behind requireTenant.
func (h *TenantHandler) Register(mux *http.ServeMux, requireTenant httpx.Middleware) {
	mux.Handle("GET /api/v1/tenant", requireTenant(h.rsp.Handle(h.current)))
}

// currentTenantResponse is public: clients fetch it before login to localise
// and brand the sign-in screen. It must never carry internal attributes.
type currentTenantResponse struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	DefaultLocale string `json:"default_locale"`
	Timezone      string `json:"timezone"`
}

func (h *TenantHandler) current(w http.ResponseWriter, r *http.Request) error {
	tenant, ok := tenantctx.From(r.Context())
	if !ok {
		return errTenantRequired
	}
	return httpx.JSON(w, http.StatusOK, currentTenantResponse{
		Slug:          tenant.Slug,
		Name:          tenant.Name,
		DefaultLocale: tenant.Locale,
		Timezone:      tenant.Timezone,
	})
}
