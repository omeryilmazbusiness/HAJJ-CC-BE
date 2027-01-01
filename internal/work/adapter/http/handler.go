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
	programs *app.Programs
}

func NewHandler(rsp *httpx.Responder, profiles *app.SLAProfiles, tasks *app.Tasks, programs *app.Programs) *Handler {
	return &Handler{rsp: rsp, profiles: profiles, tasks: tasks, programs: programs}
}

// Register mounts SLA, task and program routes behind tenant + auth middleware.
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
	read("GET /api/v1/tasks/progress", h.taskProgress)
	read("GET /api/v1/tasks/{id}", h.getTask)
	write("POST /api/v1/tasks", authz.TaskCreate, h.createTask)
	write("PUT /api/v1/tasks/{id}", authz.TaskCreate, h.updateTask)
	write("POST /api/v1/tasks/{id}/assign", authz.TaskAssign, h.assignTask)
	write("POST /api/v1/tasks/{id}/start", authz.TaskCreate, h.startTask)
	write("POST /api/v1/tasks/{id}/complete", authz.TaskCreate, h.completeTask)
	write("POST /api/v1/tasks/{id}/cancel", authz.TaskCreate, h.cancelTask)
	write("POST /api/v1/tasks/{id}/evidence", authz.TaskSubmitTest, h.addEvidence)
	read("GET /api/v1/tasks/{id}/evidence", h.listEvidence)
	write("POST /api/v1/tasks/{id}/submit-test", authz.TaskSubmitTest, h.submitTest)
	write("POST /api/v1/tasks/{id}/verify", authz.TaskVerify, h.verifyTask)
	read("GET /api/v1/tasks/{id}/log", h.listLog)
	read("POST /api/v1/tasks/{id}/comments", h.addComment)
	read("GET /api/v1/tasks/{id}/units", h.listUnits)
	write("POST /api/v1/tasks/{id}/units/{unitId}/start", authz.TaskSubmitTest, h.startUnit)
	write("POST /api/v1/tasks/{id}/units/{unitId}/block", authz.TaskSubmitTest, h.blockUnit)
	write("POST /api/v1/tasks/{id}/units/{unitId}/evidence", authz.TaskSubmitTest, h.addUnitEvidence)
	write("POST /api/v1/tasks/{id}/units/{unitId}/submit-test", authz.TaskSubmitTest, h.submitUnit)
	write("POST /api/v1/tasks/{id}/units/{unitId}/verify", authz.TaskVerify, h.verifyUnit)
	write("POST /api/v1/tasks/{id}/units/{unitId}/return", authz.TaskVerify, h.returnUnit)
	read("POST /api/v1/tasks/{id}/units/{unitId}/acknowledge", h.acknowledgeUnit)

	write("POST /api/v1/programs/cahiziye/imports", authz.ProgramImport, h.importCahiziye)
	write("POST /api/v1/programs/imtithal/checklists", authz.ProgramImport, h.spawnImtithal)
	read("GET /api/v1/work-batches", h.listBatches)
	read("GET /api/v1/work-batches/{id}", h.getBatch)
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
	ID           *uuid.UUID  `json:"id"`
	Title        string      `json:"title"`
	Description  string      `json:"description"`
	Priority     string      `json:"priority"`
	Program      string      `json:"program"`
	ExternalCode string      `json:"external_code"`
	ScopeKind    string      `json:"scope_kind"`
	ScopeID      *uuid.UUID  `json:"scope_id"`
	SLAProfileID *uuid.UUID  `json:"sla_profile_id"`
	AssigneeID   *uuid.UUID  `json:"assignee_id"`
	ExpandUnits  string      `json:"expand_units"`
	RecipientIDs []uuid.UUID `json:"recipient_ids"`
}

type assignRequest struct {
	AssigneeID *uuid.UUID `json:"assignee_id"`
}

type evidenceRequest struct {
	Kind        string `json:"kind"`
	ObjectKey   string `json:"object_key"`
	ContentType string `json:"content_type"`
}

type taskResponse struct {
	ID               uuid.UUID  `json:"id"`
	Number           int64      `json:"number"`
	Title            string     `json:"title"`
	Description      string     `json:"description"`
	Status           string     `json:"status"`
	Priority         string     `json:"priority"`
	Program          string     `json:"program"`
	ExternalCode     string     `json:"external_code"`
	BatchID          *uuid.UUID `json:"batch_id"`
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
	UnitsTotal       int        `json:"units_total"`
	UnitsDone        int        `json:"units_done"`
	UnitsBlocked     int        `json:"units_blocked"`
	UnitsReady       int        `json:"units_ready"`
	ProgressPercent  int        `json:"progress_percent"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type unitResponse struct {
	ID          uuid.UUID  `json:"id"`
	TaskID      uuid.UUID  `json:"task_id"`
	Status      string     `json:"status"`
	BlockReason string     `json:"block_reason"`
	ReturnNote  string     `json:"return_note"`
	ScopeKind   string     `json:"scope_kind"`
	ScopeID     *uuid.UUID `json:"scope_id"`
	SectorID    *uuid.UUID `json:"sector_id"`
	RegionID    *uuid.UUID `json:"region_id"`
	CampID      *uuid.UUID `json:"camp_id"`
	TentID      *uuid.UUID `json:"tent_id"`
	RecipientID *uuid.UUID `json:"recipient_id"`
	StartedAt   *time.Time `json:"started_at"`
	SubmittedAt *time.Time `json:"submitted_at"`
	CompletedAt *time.Time `json:"completed_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type evidenceResponse struct {
	ID          uuid.UUID `json:"id"`
	TaskID      uuid.UUID `json:"task_id"`
	UnitID      uuid.UUID `json:"unit_id"`
	Kind        string    `json:"kind"`
	ObjectKey   string    `json:"object_key"`
	ContentType string    `json:"content_type"`
	URL         string    `json:"url"`
	UploadedBy  uuid.UUID `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
}

type batchResponse struct {
	ID        uuid.UUID  `json:"id"`
	Program   string     `json:"program"`
	Name      string     `json:"name"`
	SeasonID  *uuid.UUID `json:"season_id"`
	Source    string     `json:"source"`
	ItemCount int        `json:"item_count"`
	CreatedBy uuid.UUID  `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type batchImportResponse struct {
	Batch batchResponse  `json:"batch"`
	Tasks []taskResponse `json:"tasks"`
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
		ID: t.ID, Number: t.Number, Title: t.Title, Description: t.Description, Status: t.Status, Priority: t.Priority,
		Program: t.Program, ExternalCode: t.ExternalCode, BatchID: optID(t.BatchID),
		ScopeKind: string(t.Path.Kind()), ScopeID: optID(t.Path.NodeID()),
		SectorID: optID(t.Path.SectorID), RegionID: optID(t.Path.RegionID),
		CampID: optID(t.Path.CampID), TentID: optID(t.Path.TentID),
		AssigneeID: optID(t.AssigneeID), CreatedBy: t.CreatedBy, SLAProfileID: optID(t.SLAProfileID),
		DueAt: optTime(t.DueAt), WarnAt: optTime(t.WarnAt), BreachAt: optTime(t.BreachAt),
		WarnSent: t.WarnSent, BreachedHandled: t.BreachedHandled, LastEscalationAt: optTime(t.LastEscalationAt),
		StartedAt: optTime(t.StartedAt), CompletedAt: optTime(t.CompletedAt),
		UnitsTotal: t.UnitsTotal, UnitsDone: t.UnitsDone, UnitsBlocked: t.UnitsBlocked, UnitsReady: t.UnitsReady, ProgressPercent: t.ProgressPercent(),
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

func toUnit(u *domain.TaskUnit) unitResponse {
	return unitResponse{
		ID: u.ID, TaskID: u.TaskID, Status: u.Status, BlockReason: u.BlockReason, ReturnNote: u.ReturnNote,
		ScopeKind: string(u.Path.Kind()), ScopeID: optID(u.Path.NodeID()),
		SectorID: optID(u.Path.SectorID), RegionID: optID(u.Path.RegionID),
		CampID: optID(u.Path.CampID), TentID: optID(u.Path.TentID), RecipientID: optID(u.RecipientID),
		StartedAt: optTime(u.StartedAt), SubmittedAt: optTime(u.SubmittedAt), CompletedAt: optTime(u.CompletedAt),
		CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
}

func toEvidence(e *domain.TaskEvidence) evidenceResponse {
	return evidenceResponse{
		ID: e.ID, TaskID: e.TaskID, UnitID: e.UnitID, Kind: e.Kind, ObjectKey: e.ObjectKey,
		ContentType: e.ContentType, URL: e.URL, UploadedBy: e.UploadedBy, CreatedAt: e.CreatedAt,
	}
}

func toBatch(b *domain.WorkBatch) batchResponse {
	return batchResponse{
		ID: b.ID, Program: b.Program, Name: b.Name, SeasonID: optID(b.SeasonID),
		Source: b.Source, ItemCount: b.ItemCount, CreatedBy: b.CreatedBy,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) error {
	var req taskRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	in := app.CreateTask{
		Title: req.Title, Description: req.Description, Priority: req.Priority,
		Program: req.Program, ExternalCode: req.ExternalCode, ExpandUnits: req.ExpandUnits,
		ScopeKind: scope.Kind(req.ScopeKind), RecipientIDs: req.RecipientIDs,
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
		Status: q.OneOf("status", domain.StatusOpen, domain.StatusInProgress, domain.StatusReadyToTest,
			domain.StatusDone, domain.StatusCancelled),
		Program: q.OneOf("program", domain.ProgramCahiziye, domain.ProgramImtithal, domain.ProgramQualityQuantity,
			domain.ProgramCustom, domain.ProgramAnnouncement),
		Assignee:     q.UUID("assignee_id"),
		BatchID:      q.UUID("batch_id"),
		ChangedSince: q.Time("changed_since"),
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

type updateTaskRequest struct {
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	Priority     string     `json:"priority"`
	Program      string     `json:"program"`
	SLAProfileID *uuid.UUID `json:"sla_profile_id"`
	AssigneeID   *uuid.UUID `json:"assignee_id"`
}

func (h *Handler) updateTask(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	var req updateTaskRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	in := app.UpdateTask{Title: req.Title, Description: req.Description, Priority: req.Priority, Program: req.Program}
	if req.SLAProfileID != nil {
		in.SLAProfileID = *req.SLAProfileID
	}
	if req.AssigneeID != nil {
		in.AssigneeID = *req.AssigneeID
	}
	task, err := h.tasks.Update(r.Context(), id, in)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTask(task))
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

func (h *Handler) submitTest(w http.ResponseWriter, r *http.Request) error {
	return h.moveTask(w, r, h.tasks.SubmitForTest)
}

func (h *Handler) verifyTask(w http.ResponseWriter, r *http.Request) error {
	return h.moveTask(w, r, h.tasks.Verify)
}

func unitPathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("unitId"))
	if err != nil {
		return uuid.Nil, domain.ErrUnitNotFound
	}
	return id, nil
}

func (h *Handler) listUnits(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	rows, err := h.tasks.ListUnits(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]unitResponse, 0, len(rows))
	for _, u := range rows {
		items = append(items, toUnit(u))
	}
	return writeList(w, items, uuid.Nil)
}

func (h *Handler) addUnitEvidence(w http.ResponseWriter, r *http.Request) error {
	taskID, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	unitID, err := unitPathID(r)
	if err != nil {
		return err
	}
	var req evidenceRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Kind == "" {
		req.Kind = domain.EvidencePhoto
	}
	ev, err := h.tasks.AddUnitEvidence(r.Context(), taskID, unitID, req.Kind, req.ObjectKey, req.ContentType)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tasks/"+taskID.String()+"/units/"+unitID.String()+"/evidence/"+ev.ID.String(), toEvidence(ev))
}

func (h *Handler) submitUnit(w http.ResponseWriter, r *http.Request) error {
	taskID, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	unitID, err := unitPathID(r)
	if err != nil {
		return err
	}
	unit, err := h.tasks.SubmitUnit(r.Context(), taskID, unitID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toUnit(unit))
}

func (h *Handler) verifyUnit(w http.ResponseWriter, r *http.Request) error {
	taskID, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	unitID, err := unitPathID(r)
	if err != nil {
		return err
	}
	unit, err := h.tasks.VerifyUnit(r.Context(), taskID, unitID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toUnit(unit))
}

func (h *Handler) acknowledgeUnit(w http.ResponseWriter, r *http.Request) error {
	taskID, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	unitID, err := unitPathID(r)
	if err != nil {
		return err
	}
	unit, err := h.tasks.Acknowledge(r.Context(), taskID, unitID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toUnit(unit))
}

func (h *Handler) addEvidence(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	var req evidenceRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Kind == "" {
		req.Kind = domain.EvidencePhoto
	}
	ev, err := h.tasks.AddEvidence(r.Context(), id, req.Kind, req.ObjectKey, req.ContentType)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tasks/"+id.String()+"/evidence/"+ev.ID.String(), toEvidence(ev))
}

func (h *Handler) listEvidence(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	rows, err := h.tasks.ListEvidence(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]evidenceResponse, 0, len(rows))
	for _, e := range rows {
		items = append(items, toEvidence(e))
	}
	return writeList(w, items, uuid.Nil)
}

type cahiziyeImportRequest struct {
	Name     string     `json:"name"`
	SeasonID *uuid.UUID `json:"season_id"`
	Items    []struct {
		Code         string     `json:"code"`
		Title        string     `json:"title"`
		Description  string     `json:"description"`
		Priority     string     `json:"priority"`
		ScopeKind    string     `json:"scope_kind"`
		ScopeID      *uuid.UUID `json:"scope_id"`
		SLAProfileID *uuid.UUID `json:"sla_profile_id"`
		AssigneeID   *uuid.UUID `json:"assignee_id"`
		ExpandUnits  string     `json:"expand_units"`
	} `json:"items"`
}

func (h *Handler) importCahiziye(w http.ResponseWriter, r *http.Request) error {
	var req cahiziyeImportRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	in := app.ImportCahiziye{Name: req.Name, Items: make([]app.ImportItem, 0, len(req.Items))}
	if req.SeasonID != nil {
		in.SeasonID = *req.SeasonID
	}
	for _, item := range req.Items {
		row := app.ImportItem{
			Code: item.Code, Title: item.Title, Description: item.Description, Priority: item.Priority,
			ScopeKind: scope.Kind(item.ScopeKind), ExpandUnits: item.ExpandUnits,
		}
		if row.ScopeKind == "" {
			row.ScopeKind = scope.Company
		}
		if item.ScopeID != nil {
			row.ScopeID = *item.ScopeID
		}
		if item.SLAProfileID != nil {
			row.SLAProfileID = *item.SLAProfileID
		}
		if item.AssigneeID != nil {
			row.AssigneeID = *item.AssigneeID
		}
		in.Items = append(in.Items, row)
	}
	batch, tasks, err := h.programs.ImportCahiziye(r.Context(), in)
	if err != nil {
		return err
	}
	resp := batchImportResponse{Batch: toBatch(batch), Tasks: make([]taskResponse, 0, len(tasks))}
	for _, t := range tasks {
		resp.Tasks = append(resp.Tasks, toTask(t))
	}
	return created(w, "/api/v1/work-batches/"+batch.ID.String(), resp)
}

type imtithalSpawnRequest struct {
	Name    string      `json:"name"`
	CampIDs []uuid.UUID `json:"camp_ids"`
	Items   []struct {
		Code        string `json:"code"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Priority    string `json:"priority"`
	} `json:"items"`
}

func (h *Handler) spawnImtithal(w http.ResponseWriter, r *http.Request) error {
	var req imtithalSpawnRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	in := app.SpawnImtithal{Name: req.Name, CampIDs: req.CampIDs, Items: make([]app.ChecklistItem, 0, len(req.Items))}
	for _, item := range req.Items {
		in.Items = append(in.Items, app.ChecklistItem{
			Code: item.Code, Title: item.Title, Description: item.Description, Priority: item.Priority,
		})
	}
	batch, tasks, err := h.programs.SpawnImtithal(r.Context(), in)
	if err != nil {
		return err
	}
	resp := batchImportResponse{Batch: toBatch(batch), Tasks: make([]taskResponse, 0, len(tasks))}
	for _, t := range tasks {
		resp.Tasks = append(resp.Tasks, toTask(t))
	}
	return created(w, "/api/v1/work-batches/"+batch.ID.String(), resp)
}

func (h *Handler) getBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrBatchNotFound)
	if err != nil {
		return err
	}
	batch, err := h.programs.GetBatch(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toBatch(batch))
}

func (h *Handler) listBatches(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListBatches{
		PageRequest: pageRequest(q),
		Program:     q.OneOf("program", domain.ProgramCahiziye, domain.ProgramImtithal, domain.ProgramQualityQuantity),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.programs.ListBatches(r.Context(), in)
	if err != nil {
		return err
	}
	items := make([]batchResponse, 0, len(page.Items))
	for _, b := range page.Items {
		items = append(items, toBatch(b))
	}
	return writeList(w, items, page.Next)
}
