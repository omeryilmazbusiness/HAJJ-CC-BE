// Package http exposes the tenancy module over HTTP: the control-plane API
// operators use to manage tenants, and the middleware that binds every
// tenant-plane request to its tenant.
package http

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

type (
	provisioner interface {
		Execute(ctx context.Context, cmd app.ProvisionTenantCommand) (app.ProvisionedTenant, error)
	}
	adminAdder interface {
		Execute(ctx context.Context, tenantID uuid.UUID, cmd app.AdminCommand) (app.AdminAccount, error)
	}
	statusChanger interface {
		Execute(ctx context.Context, id uuid.UUID, action app.StatusAction) (*domain.Tenant, error)
	}
	tenantQueries interface {
		Get(ctx context.Context, id uuid.UUID) (*domain.Tenant, error)
		List(ctx context.Context, q app.ListTenantsQuery) (app.TenantPage, error)
	}
)

// PlatformHandler serves the control plane: /platform/v1/tenants.
type PlatformHandler struct {
	rsp       *httpx.Responder
	provision provisioner
	addAdmin  adminAdder
	status    statusChanger
	queries   tenantQueries
}

func NewPlatformHandler(rsp *httpx.Responder, provision provisioner, addAdmin adminAdder, status statusChanger, queries tenantQueries) *PlatformHandler {
	return &PlatformHandler{rsp: rsp, provision: provision, addAdmin: addAdmin, status: status, queries: queries}
}

// Register mounts the control-plane routes, each wrapped in protect. The
// routes cross tenant boundaries, so protect must authenticate an operator.
func (h *PlatformHandler) Register(mux *http.ServeMux, protect httpx.Middleware) {
	handle := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, protect(h.rsp.Handle(fn)))
	}
	handle("POST /platform/v1/tenants", h.create)
	handle("GET /platform/v1/tenants", h.list)
	handle("GET /platform/v1/tenants/{id}", h.get)
	handle("POST /platform/v1/tenants/{id}/admins", h.createAdmin)
	handle("POST /platform/v1/tenants/{id}/suspend", h.changeStatus(app.ActionSuspend))
	handle("POST /platform/v1/tenants/{id}/activate", h.changeStatus(app.ActionActivate))
	handle("POST /platform/v1/tenants/{id}/archive", h.changeStatus(app.ActionArchive))
}

type createTenantRequest struct {
	Slug          string       `json:"slug"`
	Name          string       `json:"name"`
	DefaultLocale string       `json:"default_locale"`
	Timezone      string       `json:"timezone"`
	Admin         adminRequest `json:"admin"`
}

type adminRequest struct {
	FullName string `json:"full_name"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
}

func (a adminRequest) command() app.AdminCommand {
	return app.AdminCommand{FullName: a.FullName, Email: a.Email, Phone: a.Phone}
}

// adminResponse carries the temporary password. This is the only time it is
// ever shown: the operator hands it to the customer, who has to replace it
// at the first sign-in.
type adminResponse struct {
	ID                uuid.UUID `json:"id"`
	TemporaryPassword string    `json:"temporary_password"`
}

type provisionedTenantResponse struct {
	tenantResponse
	Admin adminResponse `json:"admin"`
}

func toAdminResponse(a app.AdminAccount) adminResponse {
	return adminResponse{ID: a.UserID, TemporaryPassword: a.TemporaryPassword}
}

type tenantResponse struct {
	ID            uuid.UUID `json:"id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Status        string    `json:"status"`
	DefaultLocale string    `json:"default_locale"`
	Timezone      string    `json:"timezone"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type tenantListResponse struct {
	Items      []tenantResponse `json:"items"`
	NextCursor *uuid.UUID       `json:"next_cursor"`
}

func toResponse(t *domain.Tenant) tenantResponse {
	s := t.Snapshot()
	return tenantResponse{
		ID:            s.ID,
		Slug:          string(s.Slug),
		Name:          s.Name,
		Status:        string(s.Status),
		DefaultLocale: string(s.Locale),
		Timezone:      s.Timezone,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}
}

func (h *PlatformHandler) create(w http.ResponseWriter, r *http.Request) error {
	var req createTenantRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	provisioned, err := h.provision.Execute(r.Context(), app.ProvisionTenantCommand{
		Slug:     req.Slug,
		Name:     req.Name,
		Locale:   req.DefaultLocale,
		Timezone: req.Timezone,
		Admin:    req.Admin.command(),
	})
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/platform/v1/tenants/"+provisioned.Tenant.ID().String())
	w.Header().Set("Cache-Control", "no-store") // the body carries a password
	return httpx.JSON(w, http.StatusCreated, provisionedTenantResponse{
		tenantResponse: toResponse(provisioned.Tenant),
		Admin:          toAdminResponse(provisioned.Admin),
	})
}

func (h *PlatformHandler) createAdmin(w http.ResponseWriter, r *http.Request) error {
	id, err := tenantID(r)
	if err != nil {
		return err
	}
	var req adminRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	admin, err := h.addAdmin.Execute(r.Context(), id, req.command())
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store") // the body carries a password
	return httpx.JSON(w, http.StatusCreated, toAdminResponse(admin))
}

func (h *PlatformHandler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := tenantID(r)
	if err != nil {
		return err
	}
	tenant, err := h.queries.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toResponse(tenant))
}

func (h *PlatformHandler) list(w http.ResponseWriter, r *http.Request) error {
	query, err := parseListQuery(r)
	if err != nil {
		return err
	}
	page, err := h.queries.List(r.Context(), query)
	if err != nil {
		return err
	}
	resp := tenantListResponse{Items: make([]tenantResponse, 0, len(page.Items))}
	for _, tenant := range page.Items {
		resp.Items = append(resp.Items, toResponse(tenant))
	}
	if page.Next != uuid.Nil {
		resp.NextCursor = &page.Next
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func (h *PlatformHandler) changeStatus(action app.StatusAction) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := tenantID(r)
		if err != nil {
			return err
		}
		tenant, err := h.status.Execute(r.Context(), id, action)
		if err != nil {
			return err
		}
		return httpx.JSON(w, http.StatusOK, toResponse(tenant))
	}
}

// tenantID reads the {id} path segment. A malformed id cannot name a tenant,
// so it is simply not found.
func tenantID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrNotFound
	}
	return id, nil
}

var errInvalidQuery = apperr.Invalid("invalid_query", "Query parameters are invalid.")

func parseListQuery(r *http.Request) (app.ListTenantsQuery, error) {
	var (
		query  app.ListTenantsQuery
		fields = map[string]string{}
		params = r.URL.Query()
	)
	if raw := params.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > app.MaxPageSize {
			fields["limit"] = "must be an integer between 1 and " + strconv.Itoa(app.MaxPageSize)
		}
		query.Limit = limit
	}
	if raw := params.Get("after"); raw != "" {
		after, err := uuid.Parse(raw)
		if err != nil {
			fields["after"] = "must be the next_cursor of a previous page"
		}
		query.After = after
	}
	if len(fields) > 0 {
		return app.ListTenantsQuery{}, errInvalidQuery.WithFields(fields)
	}
	return query, nil
}
