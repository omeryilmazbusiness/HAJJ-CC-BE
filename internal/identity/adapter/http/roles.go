package http

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

type profileReader interface {
	Execute(ctx context.Context) (app.Profile, error)
}

// ProfileHandler serves GET /api/v1/me.
type ProfileHandler struct {
	rsp     *httpx.Responder
	profile profileReader
}

func NewProfileHandler(rsp *httpx.Responder, profile profileReader) *ProfileHandler {
	return &ProfileHandler{rsp: rsp, profile: profile}
}

// Register mounts /me behind Session: a client needs the profile to find out
// that the user has to change their password.
func (h *ProfileHandler) Register(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/me", httpx.Chain(h.rsp.Handle(h.handleMe), g.Tenant, g.Session))
}

type profileResponse struct {
	ID                     uuid.UUID       `json:"id"`
	Email                  *string         `json:"email"`
	Phone                  *string         `json:"phone"`
	FullName               string          `json:"full_name"`
	Status                 string          `json:"status"`
	PasswordChangeRequired bool            `json:"password_change_required"`
	ScopeVersion           int64           `json:"scope_version"`
	Tenant                 profileTenant   `json:"tenant"`
	Roles                  []grantResponse `json:"roles"`
	Permissions            []string        `json:"permissions"`
}

type profileTenant struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type grantResponse struct {
	RoleID    uuid.UUID `json:"role_id"`
	RoleName  string    `json:"role_name"`
	Level     int       `json:"level"`
	ScopeType string    `json:"scope_type"`
	// ScopeID is null for a role held on the whole company.
	ScopeID *uuid.UUID `json:"scope_id"`
}

func (h *ProfileHandler) handleMe(w http.ResponseWriter, r *http.Request) error {
	profile, err := h.profile.Execute(r.Context())
	if err != nil {
		return err
	}
	tenant, _ := tenantctx.From(r.Context())
	u := profile.User
	resp := profileResponse{
		ID:                     u.ID,
		Email:                  optional(u.Email),
		Phone:                  optional(u.Phone),
		FullName:               u.FullName,
		Status:                 string(u.Status),
		PasswordChangeRequired: u.MustChangePassword,
		ScopeVersion:           u.ScopeVersion,
		Tenant:                 profileTenant{Slug: tenant.Slug, Name: tenant.Name},
		Roles:                  make([]grantResponse, 0, len(profile.Roles)),
		Permissions:            permissionCodes(profile.Permissions),
	}
	for _, g := range profile.Roles {
		grant := grantResponse{RoleID: g.RoleID, RoleName: g.RoleName, Level: g.Level, ScopeType: string(g.ScopeType)}
		if g.ScopeID != uuid.Nil {
			grant.ScopeID = &g.ScopeID
		}
		resp.Roles = append(resp.Roles, grant)
	}
	// The profile says what the user may do; it must not outlive a change.
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusOK, resp)
}

type (
	roleCreator interface {
		Execute(ctx context.Context, cmd app.RoleCommand) (*domain.Role, error)
	}
	roleUpdater interface {
		Execute(ctx context.Context, id uuid.UUID, attrs domain.RoleAttributes) (*domain.Role, error)
	}
	rolePermissionSetter interface {
		Execute(ctx context.Context, id uuid.UUID, permissions []string) (*domain.Role, error)
	}
	roleDeleter interface {
		Execute(ctx context.Context, id uuid.UUID) error
	}
	roleQueries interface {
		Get(ctx context.Context, id uuid.UUID) (*domain.Role, error)
		List(ctx context.Context) ([]*domain.Role, error)
	}
)

// RoleHandler serves role management and the permission catalog.
type RoleHandler struct {
	rsp            *httpx.Responder
	create         roleCreator
	update         roleUpdater
	setPermissions rolePermissionSetter
	remove         roleDeleter
	queries        roleQueries
}

func NewRoleHandler(rsp *httpx.Responder, create roleCreator, update roleUpdater,
	setPermissions rolePermissionSetter, remove roleDeleter, queries roleQueries) *RoleHandler {
	return &RoleHandler{rsp: rsp, create: create, update: update, setPermissions: setPermissions, remove: remove, queries: queries}
}

func (h *RoleHandler) Register(mux *http.ServeMux, g Guards) {
	// Whoever creates users has to see which roles exist; only role
	// managers may change them.
	read := httpx.RequirePermission(h.rsp, authz.RoleManage, authz.UserProvisionChild)
	manage := httpx.RequirePermission(h.rsp, authz.RoleManage)
	handle := func(pattern string, permission httpx.Middleware, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), g.Tenant, g.Authenticated, permission))
	}
	handle("GET /api/v1/permissions", read, h.handleCatalog)
	handle("GET /api/v1/roles", read, h.handleList)
	handle("GET /api/v1/roles/{id}", read, h.handleGet)
	handle("POST /api/v1/roles", manage, h.handleCreate)
	handle("PUT /api/v1/roles/{id}", manage, h.handleUpdate)
	handle("PUT /api/v1/roles/{id}/permissions", manage, h.handleSetPermissions)
	handle("DELETE /api/v1/roles/{id}", manage, h.handleDelete)
}

type roleRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Level       int    `json:"level"`
	ScopeType   string `json:"scope_type"`
}

type createRoleRequest struct {
	roleRequest
	Permissions []string `json:"permissions"`
}

type permissionsRequest struct {
	Permissions []string `json:"permissions"`
}

type roleResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Level       int       `json:"level"`
	ScopeType   string    `json:"scope_type"`
	// FullAccess marks the administrator role, which holds every permission
	// and whose permissions cannot be edited.
	FullAccess  bool      `json:"full_access"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type permissionResponse struct {
	Code        string `json:"code"`
	Description string `json:"description"`
}

func toRoleResponse(r *domain.Role) roleResponse {
	s := r.Snapshot()
	// For the administrator role the effective permissions are the whole
	// catalog; a principal with full access knows how to list them.
	effective := authz.Principal{FullAccess: s.FullAccess, Granted: s.Permissions}.Permissions()
	return roleResponse{
		ID:          s.ID,
		Name:        s.Name,
		Description: s.Description,
		Level:       s.Level,
		ScopeType:   string(s.ScopeType),
		FullAccess:  s.FullAccess,
		Permissions: permissionCodes(effective),
		CreatedAt:   s.CreatedAt,
		UpdatedAt:   s.UpdatedAt,
	}
}

func (r roleRequest) attributes() domain.RoleAttributes {
	return domain.RoleAttributes{Name: r.Name, Description: r.Description, Level: r.Level, ScopeType: r.ScopeType}
}

func (h *RoleHandler) handleCatalog(w http.ResponseWriter, _ *http.Request) error {
	catalog := authz.Catalog()
	items := make([]permissionResponse, 0, len(catalog))
	for _, p := range catalog {
		items = append(items, permissionResponse{Code: string(p.Code), Description: p.Description})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *RoleHandler) handleList(w http.ResponseWriter, r *http.Request) error {
	roles, err := h.queries.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]roleResponse, 0, len(roles))
	for _, role := range roles {
		items = append(items, toRoleResponse(role))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *RoleHandler) handleGet(w http.ResponseWriter, r *http.Request) error {
	id, err := roleID(r)
	if err != nil {
		return err
	}
	role, err := h.queries.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRoleResponse(role))
}

func (h *RoleHandler) handleCreate(w http.ResponseWriter, r *http.Request) error {
	var req createRoleRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	role, err := h.create.Execute(r.Context(), app.RoleCommand{RoleAttributes: req.attributes(), Permissions: req.Permissions})
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/roles/"+role.ID().String())
	return httpx.JSON(w, http.StatusCreated, toRoleResponse(role))
}

func (h *RoleHandler) handleUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := roleID(r)
	if err != nil {
		return err
	}
	var req roleRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	role, err := h.update.Execute(r.Context(), id, req.attributes())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRoleResponse(role))
}

func (h *RoleHandler) handleSetPermissions(w http.ResponseWriter, r *http.Request) error {
	id, err := roleID(r)
	if err != nil {
		return err
	}
	var req permissionsRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	role, err := h.setPermissions.Execute(r.Context(), id, req.Permissions)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRoleResponse(role))
}

func (h *RoleHandler) handleDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := roleID(r)
	if err != nil {
		return err
	}
	if err := h.remove.Execute(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// roleID reads the {id} path segment. A malformed id cannot name a role, so
// it is simply not found.
func roleID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrRoleNotFound
	}
	return id, nil
}

func permissionCodes(perms []authz.Permission) []string {
	codes := make([]string, 0, len(perms))
	for _, p := range perms {
		codes = append(codes, string(p))
	}
	return codes
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
