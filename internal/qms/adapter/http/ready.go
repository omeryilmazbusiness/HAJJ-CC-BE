package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// ReadyHandler serves the ready issues behind the stickers.
type ReadyHandler struct {
	rsp   *httpx.Responder
	ready *app.ReadyIssues
}

func NewReadyHandler(rsp *httpx.Responder, ready *app.ReadyIssues) *ReadyHandler {
	return &ReadyHandler{rsp: rsp, ready: ready}
}

func (h *ReadyHandler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	manage := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, authz.QMSIssueManage))
	mux.Handle("POST /api/v1/qms/ready-issues", httpx.Chain(h.rsp.Handle(h.create), manage...))
	mux.Handle("PUT /api/v1/qms/ready-issues/{id}", httpx.Chain(h.rsp.Handle(h.update), manage...))
	mux.Handle("DELETE /api/v1/qms/ready-issues/{id}", httpx.Chain(h.rsp.Handle(h.remove), manage...))
	mux.Handle("GET /api/v1/qms/ready-issues", httpx.Chain(h.rsp.Handle(h.list), authenticated...))
}

type readyRequest struct {
	ID       *uuid.UUID `json:"id"`
	Item     string     `json:"item"`
	Name     string     `json:"name"`
	NameAR   string     `json:"name_ar"`
	Icon     string     `json:"icon"`
	Severity string     `json:"severity"`
}

type readyResponse struct {
	ID        uuid.UUID `json:"id"`
	Item      string    `json:"item"`
	Name      string    `json:"name"`
	NameAR    string    `json:"name_ar"`
	Icon      string    `json:"icon"`
	Severity  string    `json:"severity"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func mapReady(x *domain.ReadyIssue) readyResponse {
	return readyResponse{
		ID: x.ID, Item: x.Item, Name: x.Name, NameAR: x.NameAR, Icon: x.Icon,
		Severity: x.Severity, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt,
	}
}

func (h *ReadyHandler) create(w http.ResponseWriter, r *http.Request) error {
	var req readyRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	cmd := app.ReadyIssueCommand{Item: req.Item, Name: req.Name, NameAR: req.NameAR, Icon: req.Icon, Severity: req.Severity}
	if req.ID != nil {
		cmd.ID = *req.ID
	}
	issue, err := h.ready.Create(r.Context(), cmd)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapReady(issue))
}

func readyID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrReadyIssueNotFound
	}
	return id, nil
}

type readyChange struct {
	Name     string `json:"name"`
	NameAR   string `json:"name_ar"`
	Icon     string `json:"icon"`
	Severity string `json:"severity"`
}

func (h *ReadyHandler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := readyID(r)
	if err != nil {
		return err
	}
	var req readyChange
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	issue, err := h.ready.Update(r.Context(), id, app.ReadyIssueCommand{Name: req.Name, NameAR: req.NameAR, Icon: req.Icon, Severity: req.Severity})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapReady(issue))
}

func (h *ReadyHandler) remove(w http.ResponseWriter, r *http.Request) error {
	id, err := readyID(r)
	if err != nil {
		return err
	}
	if err := h.ready.Delete(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *ReadyHandler) list(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	item := q.OneOf("item", append(append([]string{}, domain.ReadyItems...), "")...)
	after, limit := q.Cursor(), q.Limit(app.MaxPageSize)
	if err := q.Err(); err != nil {
		return err
	}
	if limit <= 0 {
		limit = app.DefaultPageSize
	}
	rows, err := h.ready.List(r.Context(), item, after, limit+1)
	if err != nil {
		return err
	}
	var next *uuid.UUID
	if len(rows) > limit {
		rows = rows[:limit]
		next = &rows[limit-1].ID
	}
	items := make([]readyResponse, 0, len(rows))
	for _, x := range rows {
		items = append(items, mapReady(x))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
}
