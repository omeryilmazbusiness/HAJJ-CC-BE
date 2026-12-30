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
)

// UserHandler serves user management: creating the people below the caller
// and deciding what they hold.
type UserHandler struct {
	rsp   *httpx.Responder
	staff *app.Staff
	links PhotoLinks
}

func NewUserHandler(rsp *httpx.Responder, staff *app.Staff, links PhotoLinks) *UserHandler {
	return &UserHandler{rsp: rsp, staff: staff, links: links}
}

// Register mounts the routes behind the staffing permission. Holding it
// somewhere only opens the door: every use case then narrows what the
// caller sees and may change to the part of the organization they staff.
func (h *UserHandler) Register(mux *http.ServeMux, g Guards) {
	staffing := httpx.RequirePermission(h.rsp, authz.UserProvisionChild)
	handle := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), g.Tenant, g.Authenticated, staffing))
	}
	handle("GET /api/v1/users", h.handleList)
	handle("POST /api/v1/users", h.handleCreate)
	handle("GET /api/v1/users/{id}", h.handleGet)
	handle("PUT /api/v1/users/{id}", h.handleUpdate)
	handle("POST /api/v1/users/{id}/disable", h.handleDisable)
	handle("POST /api/v1/users/{id}/enable", h.handleEnable)
	handle("POST /api/v1/users/{id}/password-reset", h.handlePasswordReset)
	handle("POST /api/v1/users/{id}/assignments", h.handleAssign)
	handle("DELETE /api/v1/users/{id}/assignments/{assignmentId}", h.handleUnassign)
}

type assignmentRequest struct {
	RoleID uuid.UUID `json:"role_id"`
	// ScopeID is the node the role is held on; absent for a company-wide
	// role.
	ScopeID *uuid.UUID `json:"scope_id"`
}

func (r assignmentRequest) input() app.AssignmentInput {
	in := app.AssignmentInput{RoleID: r.RoleID}
	if r.ScopeID != nil {
		in.ScopeID = *r.ScopeID
	}
	return in
}

type profileRequest struct {
	FullName string `json:"full_name"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
}

type createUserRequest struct {
	profileRequest
	Assignments []assignmentRequest `json:"assignments"`
}

// grantResponse is a role a user holds and the place it is held on.
type grantResponse struct {
	// ID identifies the assignment: it is what is removed to take the
	// role away.
	ID        uuid.UUID `json:"id"`
	RoleID    uuid.UUID `json:"role_id"`
	RoleName  string    `json:"role_name"`
	Level     int       `json:"level"`
	ScopeType string    `json:"scope_type"`
	// ScopeID is null for a role held on the whole company. The four ids
	// after it are the node's place in the tree, null below its own level.
	ScopeID  *uuid.UUID `json:"scope_id"`
	SectorID *uuid.UUID `json:"sector_id"`
	RegionID *uuid.UUID `json:"region_id"`
	CampID   *uuid.UUID `json:"camp_id"`
	TentID   *uuid.UUID `json:"tent_id"`
}

func toGrantResponse(g app.RoleGrant) grantResponse {
	return grantResponse{
		ID: g.AssignmentID, RoleID: g.RoleID, RoleName: g.RoleName, Level: g.Level, ScopeType: string(g.ScopeType),
		ScopeID: optionalID(g.ScopeID), SectorID: optionalID(g.Path.SectorID), RegionID: optionalID(g.Path.RegionID),
		CampID: optionalID(g.Path.CampID), TentID: optionalID(g.Path.TentID),
	}
}

func toGrantResponses(grants []app.RoleGrant) []grantResponse {
	out := make([]grantResponse, 0, len(grants))
	for _, g := range grants {
		out = append(out, toGrantResponse(g))
	}
	return out
}

func optionalID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

type userResponse struct {
	ID                     uuid.UUID  `json:"id"`
	Email                  *string    `json:"email"`
	Phone                  *string    `json:"phone"`
	FullName               string     `json:"full_name"`
	PhotoURL               *string    `json:"photo_url"`
	Status                 string     `json:"status"`
	PasswordChangeRequired bool       `json:"password_change_required"`
	LastLoginAt            *time.Time `json:"last_login_at"`
	// Assignments are the roles held inside the part of the organization
	// the caller staffs; the user may hold others elsewhere.
	Assignments []grantResponse `json:"assignments"`
	// Manageable says whether the caller may change the account itself.
	Manageable bool      `json:"manageable"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func toUserResponse(ctx context.Context, links PhotoLinks, d app.UserDetails) (userResponse, error) {
	u := d.User
	photo, err := photoURL(ctx, links, u)
	if err != nil {
		return userResponse{}, err
	}
	resp := userResponse{
		ID: u.ID, Email: optional(u.Email), Phone: optional(u.Phone), FullName: u.FullName, PhotoURL: photo, Status: string(u.Status),
		PasswordChangeRequired: u.MustChangePassword, Assignments: toGrantResponses(d.Roles), Manageable: d.Manageable,
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
	if !u.LastLoginAt.IsZero() {
		resp.LastLoginAt = &u.LastLoginAt
	}
	return resp, nil
}

func (h *UserHandler) writeUser(w http.ResponseWriter, r *http.Request, d app.UserDetails) error {
	user, err := toUserResponse(r.Context(), h.links, d)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, user)
}

type userListResponse struct {
	Items      []userResponse `json:"items"`
	NextCursor *uuid.UUID     `json:"next_cursor"`
}

func (h *UserHandler) handleList(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	query := app.ListUsersQuery{
		Search: q.Text("q", 100),
		Status: domain.UserStatus(q.OneOf("status",
			string(domain.UserInvited), string(domain.UserActive), string(domain.UserDisabled))),
		RoleID:  q.UUID("role_id"),
		ScopeID: q.UUID("scope_id"),
		After:   q.Cursor(),
		Limit:   q.Limit(app.MaxPageSize),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.staff.Queries.List(r.Context(), query)
	if err != nil {
		return err
	}
	resp := userListResponse{Items: make([]userResponse, 0, len(page.Items)), NextCursor: optionalID(page.Next)}
	for _, item := range page.Items {
		user, err := toUserResponse(r.Context(), h.links, item)
		if err != nil {
			return err
		}
		resp.Items = append(resp.Items, user)
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func (h *UserHandler) handleGet(w http.ResponseWriter, r *http.Request) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	user, err := h.staff.Queries.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return h.writeUser(w, r, user)
}

func (h *UserHandler) handleCreate(w http.ResponseWriter, r *http.Request) error {
	var req createUserRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	cmd := app.CreateUserCommand{FullName: req.FullName, Email: req.Email, Phone: req.Phone}
	for _, a := range req.Assignments {
		cmd.Assignments = append(cmd.Assignments, a.input())
	}
	created, err := h.staff.Create.Execute(r.Context(), cmd)
	if err != nil {
		return err
	}
	user, err := toUserResponse(r.Context(), h.links, created.UserDetails)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/users/"+created.User.ID.String())
	// The response carries a password: it must not be stored anywhere.
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusCreated, map[string]any{
		"user":               user,
		"temporary_password": created.TemporaryPassword,
	})
}

func (h *UserHandler) handleUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	var req profileRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	user, err := h.staff.Update.Execute(r.Context(), id, domain.Profile{FullName: req.FullName, Email: req.Email, Phone: req.Phone})
	if err != nil {
		return err
	}
	return h.writeUser(w, r, user)
}

func (h *UserHandler) handleDisable(w http.ResponseWriter, r *http.Request) error {
	return h.setStatus(w, r, h.staff.SetStatus.Disable)
}

func (h *UserHandler) handleEnable(w http.ResponseWriter, r *http.Request) error {
	return h.setStatus(w, r, h.staff.SetStatus.Enable)
}

func (h *UserHandler) setStatus(w http.ResponseWriter, r *http.Request,
	set func(ctx context.Context, id uuid.UUID) (app.UserDetails, error)) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	user, err := set(r.Context(), id)
	if err != nil {
		return err
	}
	return h.writeUser(w, r, user)
}

func (h *UserHandler) handlePasswordReset(w http.ResponseWriter, r *http.Request) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	password, err := h.staff.ResetPassword.Execute(r.Context(), id)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusOK, map[string]string{"temporary_password": password})
}

func (h *UserHandler) handleAssign(w http.ResponseWriter, r *http.Request) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	var req assignmentRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	grant, err := h.staff.Assign.Execute(r.Context(), id, req.input())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, toGrantResponse(grant))
}

func (h *UserHandler) handleUnassign(w http.ResponseWriter, r *http.Request) error {
	id, err := userID(r)
	if err != nil {
		return err
	}
	assignmentID, err := uuid.Parse(r.PathValue("assignmentId"))
	if err != nil {
		return domain.ErrAssignmentNotFound
	}
	if err := h.staff.Unassign.Execute(r.Context(), id, assignmentID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// userID reads the {id} path segment. A malformed id cannot name a user, so
// it is simply not found.
func userID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrUserNotFound
	}
	return id, nil
}
