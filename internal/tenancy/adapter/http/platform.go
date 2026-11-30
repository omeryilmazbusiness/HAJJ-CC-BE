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
		Execute(ctx context.Context, cmd app.ProvisionTenantCommand) (*domain.Tenant, error)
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
	status    statusChanger
	queries   tenantQueries
}

func NewPlatformHandler(rsp *httpx.Responder, provision provisioner, status statusChanger, queries tenantQueries) *PlatformHandler {
	return &PlatformHandler{rsp: rsp, provision: provision, status: status, queries: queries}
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
	handle("POST /platform/v1/tenants/{id}/suspend", h.changeStatus(app.ActionSuspend))
	handle("POST /platform/v1/tenants/{id}/activate", h.changeStatus(app.ActionActivate))
	handle("POST /platform/v1/tenants/{id}/archive", h.changeStatus(app.ActionArchive))
}

type createTenantRequest struct {
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	DefaultLocale string `json:"default_locale"`
	Timezone      string `json:"timezone"`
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
	tenant, err := h.provision.Execute(r.Context(), app.ProvisionTenantCommand{
		Slug:     req.Slug,
		Name:     req.Name,
		Locale:   req.DefaultLocale,
		Timezone: req.Timezone,
	})
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/platform/v1/tenants/"+tenant.ID().String())
	return httpx.JSON(w, http.StatusCreated, toResponse(tenant))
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
