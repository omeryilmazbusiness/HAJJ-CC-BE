package http

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

// Handler serves work-management routes.
type Handler struct {
	rsp      *httpx.Responder
	profiles *app.SLAProfiles
	tasks    *app.Tasks
}

func NewHandler(rsp *httpx.Responder, profiles *app.SLAProfiles, tasks *app.Tasks) *Handler {
	return &Handler{rsp: rsp, profiles: profiles, tasks: tasks}
}

// Register mounts SLA and task routes behind tenant + auth middleware.
func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	read := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	write := func(pattern string, permission authz.Permission, fn httpx.HandlerFunc) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, permission))
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}

	read("GET /api/v1/sla-profiles", h.listSLA)
	read("GET /api/v1/sla-profiles/{id}", h.getSLA)
	write("POST /api/v1/sla-profiles", authz.SLAManage, h.createSLA)
	write("PUT /api/v1/sla-profiles/{id}", authz.SLAManage, h.updateSLA)
	write("DELETE /api/v1/sla-profiles/{id}", authz.SLAManage, h.deleteSLA)

	read("GET /api/v1/tasks", h.listTasks)
	read("GET /api/v1/tasks/{id}", h.getTask)
	write("POST /api/v1/tasks", authz.TaskCreate, h.createTask)
	write("POST /api/v1/tasks/{id}/assign", authz.TaskAssign, h.assignTask)
	write("POST /api/v1/tasks/{id}/start", authz.TaskCreate, h.startTask)
	write("POST /api/v1/tasks/{id}/complete", authz.TaskCreate, h.completeTask)
	write("POST /api/v1/tasks/{id}/cancel", authz.TaskCreate, h.cancelTask)
}

func pathID(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

func created(w http.ResponseWriter, location string, body any) error {
	w.Header().Set("Location", location)
	return httpx.JSON(w, http.StatusCreated, body)
}

type listResponse[T any] struct {
	Items      []T        `json:"items"`
	NextCursor *uuid.UUID `json:"next_cursor"`
}

func writeList[T any](w http.ResponseWriter, items []T, next uuid.UUID) error {
	resp := listResponse[T]{Items: items}
	if next != uuid.Nil {
		resp.NextCursor = &next
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func pageRequest(q *httpx.Query) app.PageRequest {
	return app.PageRequest{After: q.Cursor(), Limit: q.Limit(app.MaxPageSize)}
}

// --- SLA profiles ------------------------------------------------------------

type escalationStepBody struct {
	AfterMinutes int    `json:"after_minutes"`
	Label        string `json:"label"`
}

type slaRequest struct {
	ID                 *uuid.UUID           `json:"id"`
	Name               string               `json:"name"`
	WarnAfterMinutes   int                  `json:"warn_after_minutes"`
	BreachAfterMinutes int                  `json:"breach_after_minutes"`
	EscalationLadder   []escalationStepBody `json:"escalation_ladder"`
}

type slaResponse struct {
	ID                 uuid.UUID            `json:"id"`
	Name               string               `json:"name"`
	WarnAfterMinutes   int                  `json:"warn_after_minutes"`
	BreachAfterMinutes int                  `json:"breach_after_minutes"`
	EscalationLadder   []escalationStepBody `json:"escalation_ladder"`
	CreatedAt          time.Time            `json:"created_at"`
	UpdatedAt          time.Time            `json:"updated_at"`
}

func toSLA(p *domain.SLAProfile) slaResponse {
	ladder := make([]escalationStepBody, 0, len(p.EscalationLadder))
	for _, s := range p.EscalationLadder {
		ladder = append(ladder, escalationStepBody{AfterMinutes: s.AfterMinutes, Label: s.Label})
	}
	return slaResponse{
		ID: p.ID, Name: p.Name, WarnAfterMinutes: p.WarnAfterMinutes, BreachAfterMinutes: p.BreachAfterMinutes,
		EscalationLadder: ladder, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func (r slaRequest) ladder() []domain.EscalationStep {
	out := make([]domain.EscalationStep, 0, len(r.EscalationLadder))
	for _, s := range r.EscalationLadder {
		out = append(out, domain.EscalationStep{AfterMinutes: s.AfterMinutes, Label: s.Label})
	}
	return out
}

func (h *Handler) createSLA(w http.ResponseWriter, r *http.Request) error {
	var req slaRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	id := uuid.Nil
	if req.ID != nil {
		id = *req.ID
	}
	p, err := h.profiles.Create(r.Context(), id, req.Name, req.WarnAfterMinutes, req.BreachAfterMinutes, req.ladder())
	if err != nil {
		return err
	}
	return created(w, "/api/v1/sla-profiles/"+p.ID.String(), toSLA(p))
}

func (h *Handler) updateSLA(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSLAProfileNotFound)
	if err != nil {
		return err
	}
	var req slaRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	p, err := h.profiles.Update(r.Context(), id, req.Name, req.WarnAfterMinutes, req.BreachAfterMinutes, req.ladder())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSLA(p))
}

func (h *Handler) deleteSLA(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSLAProfileNotFound)
	if err != nil {
		return err
	}
	if err := h.profiles.Delete(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) getSLA(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSLAProfileNotFound)
	if err != nil {
		return err
	}
	p, err := h.profiles.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSLA(p))
}

func (h *Handler) listSLA(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := pageRequest(q)
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.profiles.List(r.Context(), in)
	if err != nil {
		return err
	}
	items := make([]slaResponse, 0, len(page.Items))
	for _, p := range page.Items {
		items = append(items, toSLA(p))
	}
	return writeList(w, items, page.Next)
}

// --- tasks -------------------------------------------------------------------

type taskRequest struct {
	ID           *uuid.UUID `json:"id"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	Priority     string     `json:"priority"`
	ScopeKind    string     `json:"scope_kind"`
	ScopeID      *uuid.UUID `json:"scope_id"`
	SLAProfileID *uuid.UUID `json:"sla_profile_id"`
	AssigneeID   *uuid.UUID `json:"assignee_id"`
}

type assignRequest struct {
	AssigneeID *uuid.UUID `json:"assignee_id"`
}

type taskResponse struct {
	ID               uuid.UUID  `json:"id"`
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	Status           string     `json:"status"`
	Priority         string     `json:"priority"`
	ScopeKind        string     `json:"scope_kind"`
	ScopeID          *uuid.UUID `json:"scope_id"`
	SectorID         *uuid.UUID `json:"sector_id"`
	RegionID         *uuid.UUID `json:"region_id"`
	CampID           *uuid.UUID `json:"camp_id"`
	TentID           *uuid.UUID `json:"tent_id"`
	AssigneeID       *uuid.UUID `json:"assignee_id"`
	CreatedBy        uuid.UUID  `json:"created_by"`
	SLAProfileID     *uuid.UUID `json:"sla_profile_id"`
	DueAt            *time.Time `json:"due_at"`
	WarnAt           *time.Time `json:"warn_at"`
	BreachAt         *time.Time `json:"breach_at"`
	WarnSent         bool       `json:"warn_sent"`
	BreachedHandled  bool       `json:"breached_handled"`
	LastEscalationAt *time.Time `json:"last_escalation_at"`
	StartedAt        *time.Time `json:"started_at"`
	CompletedAt      *time.Time `json:"completed_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

func optID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func toTask(t *domain.Task) taskResponse {
	return taskResponse{
		ID: t.ID, Title: t.Title, Description: t.Description, Status: t.Status, Priority: t.Priority,
		ScopeKind: string(t.Path.Kind()), ScopeID: optID(t.Path.NodeID()),
		SectorID: optID(t.Path.SectorID), RegionID: optID(t.Path.RegionID),
		CampID: optID(t.Path.CampID), TentID: optID(t.Path.TentID),
		AssigneeID: optID(t.AssigneeID), CreatedBy: t.CreatedBy, SLAProfileID: optID(t.SLAProfileID),
		DueAt: optTime(t.DueAt), WarnAt: optTime(t.WarnAt), BreachAt: optTime(t.BreachAt),
		WarnSent: t.WarnSent, BreachedHandled: t.BreachedHandled, LastEscalationAt: optTime(t.LastEscalationAt),
		StartedAt: optTime(t.StartedAt), CompletedAt: optTime(t.CompletedAt),
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) error {
	var req taskRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	in := app.CreateTask{
		Title: req.Title, Description: req.Description, Priority: req.Priority,
		ScopeKind: scope.Kind(req.ScopeKind),
	}
	if req.ID != nil {
		in.ID = *req.ID
	}
	if req.ScopeID != nil {
		in.ScopeID = *req.ScopeID
	}
	if req.SLAProfileID != nil {
		in.SLAProfileID = *req.SLAProfileID
	}
	if req.AssigneeID != nil {
		in.AssigneeID = *req.AssigneeID
	}
	if in.ScopeKind == "" {
		in.ScopeKind = scope.Company
	}
	task, err := h.tasks.Create(r.Context(), in)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tasks/"+task.ID.String(), toTask(task))
}

func (h *Handler) getTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	task, err := h.tasks.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTask(task))
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListTasks{
		PageRequest: pageRequest(q),
		Status:      q.OneOf("status", domain.StatusOpen, domain.StatusInProgress, domain.StatusDone, domain.StatusCancelled),
		Assignee:    q.UUID("assignee_id"),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.tasks.List(r.Context(), in)
	if err != nil {
		return err
	}
	items := make([]taskResponse, 0, len(page.Items))
	for _, t := range page.Items {
		items = append(items, toTask(t))
	}
	return writeList(w, items, page.Next)
}

func (h *Handler) assignTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	var req assignRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	var assignee uuid.UUID
	if req.AssigneeID != nil {
		assignee = *req.AssigneeID
	}
	task, err := h.tasks.Assign(r.Context(), id, assignee)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTask(task))
}

func (h *Handler) startTask(w http.ResponseWriter, r *http.Request) error {
	return h.moveTask(w, r, h.tasks.Start)
}

func (h *Handler) completeTask(w http.ResponseWriter, r *http.Request) error {
	return h.moveTask(w, r, h.tasks.Complete)
}

func (h *Handler) cancelTask(w http.ResponseWriter, r *http.Request) error {
	return h.moveTask(w, r, h.tasks.Cancel)
}

func (h *Handler) moveTask(w http.ResponseWriter, r *http.Request, move func(ctx context.Context, id uuid.UUID) (*domain.Task, error)) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	task, err := move(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTask(task))
}
