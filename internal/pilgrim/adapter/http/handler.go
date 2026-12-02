// Package http exposes M11 Pilgrim Experience endpoints (public sofa-session plane + staff plane).
package http

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
)

const PilgrimSessionHeader = "X-Pilgrim-Session"

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux, publicRateLimit httpx.Middleware, authenticated ...httpx.Middleware) {
	pub := func(pattern string, fn httpx.HandlerFunc) {
		var hdl http.Handler = h.rsp.Handle(fn)
		if publicRateLimit != nil {
			hdl = publicRateLimit(hdl)
		}
		mux.Handle(pattern, hdl)
	}
	auth := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}

	// Pilgrim plane (no tenant header, no JWT — QR / sofa_session_token resolves tenant)
	pub("POST /pilgrim/v1/sessions", h.startSession)
	pub("GET /pilgrim/v1/guides", h.pilgrimGuides)
	pub("GET /pilgrim/v1/requests", h.pilgrimListRequests)
	pub("POST /pilgrim/v1/requests", h.pilgrimCreateRequest)

	// Staff plane (tenant + JWT)
	auth("GET /api/v1/pilgrim/guides", h.staffListGuides)
	auth("POST /api/v1/pilgrim/guides", h.staffCreateGuide)
	auth("PATCH /api/v1/pilgrim/guides/{id}", h.staffUpdateGuide)
	auth("DELETE /api/v1/pilgrim/guides/{id}", h.staffDeleteGuide)
	auth("GET /api/v1/pilgrim/requests", h.staffListRequests)
	auth("PATCH /api/v1/pilgrim/requests/{id}", h.staffUpdateRequest)
}

type startSessionRequest struct {
	QRToken string `json:"qr_token"`
}

type createPilgrimRequest struct {
	Category string `json:"category"`
	Note     string `json:"note"`
}

type guideRequest struct {
	CampID    *uuid.UUID `json:"camp_id"`
	Category  string     `json:"category"`
	Locale    string     `json:"locale"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	SortOrder int        `json:"sort_order"`
	Active    *bool      `json:"active"`
}

type updateRequestStatusBody struct {
	Action         string `json:"action"`
	ResolutionNote string `json:"resolution_note"`
}

type guideResponse struct {
	ID        uuid.UUID  `json:"id"`
	CampID    *uuid.UUID `json:"camp_id,omitempty"`
	Category  string     `json:"category"`
	Locale    string     `json:"locale"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	SortOrder int        `json:"sort_order"`
	Active    bool       `json:"active"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type requestResponse struct {
	ID             uuid.UUID  `json:"id"`
	TentID         uuid.UUID  `json:"tent_id"`
	PlaceCode      string     `json:"place_code"`
	Category       string     `json:"category"`
	Note           string     `json:"note"`
	Status         string     `json:"status"`
	HandledBy      *uuid.UUID `json:"handled_by,omitempty"`
	ResolutionNote string     `json:"resolution_note,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
}

func (h *Handler) startSession(w http.ResponseWriter, r *http.Request) error {
	var req startSessionRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	token, sess, err := h.svc.StartSession(r.Context(), req.QRToken)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]any{
		"sofa_session_token": token,
		"session_id":         sess.ID,
		"tent_id":            sess.TentID,
		"place_code":         sess.PlaceCode,
		"expires_at":         sess.ExpiresAt,
	})
}

func (h *Handler) pilgrimGuides(w http.ResponseWriter, r *http.Request) error {
	guides, sess, err := h.svc.ListGuidesForSession(r.Context(), r.Header.Get(PilgrimSessionHeader), r.URL.Query().Get("locale"))
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"place_code": sess.PlaceCode,
		"items":      mapGuides(guides),
	})
}

func (h *Handler) pilgrimCreateRequest(w http.ResponseWriter, r *http.Request) error {
	var body createPilgrimRequest
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	req, err := h.svc.CreateRequestForSession(r.Context(), r.Header.Get(PilgrimSessionHeader), body.Category, body.Note)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapRequest(req))
}

func (h *Handler) pilgrimListRequests(w http.ResponseWriter, r *http.Request) error {
	list, err := h.svc.ListRequestsForSession(r.Context(), r.Header.Get(PilgrimSessionHeader))
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapRequests(list)})
}

func (h *Handler) staffListGuides(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var campID *uuid.UUID
	if raw := q.Get("camp_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return apperr.Invalid("invalid_id", "camp_id must be a UUID")
		}
		campID = &id
	}
	list, err := h.svc.ListGuides(r.Context(), campID, q.Get("locale"))
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapGuides(list)})
}

func (h *Handler) staffCreateGuide(w http.ResponseWriter, r *http.Request) error {
	var body guideRequest
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	g, err := h.svc.CreateGuide(r.Context(), app.GuideCommand{
		CampID:    body.CampID,
		Category:  body.Category,
		Locale:    body.Locale,
		Title:     body.Title,
		Body:      body.Body,
		SortOrder: body.SortOrder,
		Active:    true,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapGuide(g))
}

func (h *Handler) staffUpdateGuide(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	var body guideRequest
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	active := true
	if body.Active != nil {
		active = *body.Active
	}
	g, err := h.svc.UpdateGuide(r.Context(), id, app.GuideCommand{
		CampID:    body.CampID,
		Category:  body.Category,
		Locale:    body.Locale,
		Title:     body.Title,
		Body:      body.Body,
		SortOrder: body.SortOrder,
		Active:    active,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapGuide(g))
}

func (h *Handler) staffDeleteGuide(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	if err := h.svc.DeleteGuide(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) staffListRequests(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := h.svc.ListStaffRequests(r.Context(), q.Get("status"), limit)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapRequests(list)})
}

func (h *Handler) staffUpdateRequest(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	var body updateRequestStatusBody
	if err := httpx.DecodeJSON(w, r, &body); err != nil {
		return err
	}
	req, err := h.svc.UpdateRequestStatus(r.Context(), id, body.Action, body.ResolutionNote)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapRequest(req))
}

func mapGuide(g *domain.Guide) guideResponse {
	return guideResponse{
		ID: g.ID, CampID: g.CampID, Category: g.Category, Locale: g.Locale,
		Title: g.Title, Body: g.Body, SortOrder: g.SortOrder, Active: g.Active, UpdatedAt: g.UpdatedAt,
	}
}

func mapGuides(list []*domain.Guide) []guideResponse {
	out := make([]guideResponse, len(list))
	for i, g := range list {
		out[i] = mapGuide(g)
	}
	return out
}

func mapRequest(r *domain.Request) requestResponse {
	return requestResponse{
		ID: r.ID, TentID: r.TentID, PlaceCode: r.PlaceCode, Category: r.Category,
		Note: r.Note, Status: r.Status, HandledBy: r.HandledBy, ResolutionNote: r.ResolutionNote,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, ResolvedAt: r.ResolvedAt,
	}
}

func mapRequests(list []*domain.Request) []requestResponse {
	out := make([]requestResponse, len(list))
	for i, r := range list {
		out[i] = mapRequest(r)
	}
	return out
}

func parseID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, apperr.Invalid("invalid_id", name+" must be a UUID")
	}
	return id, nil
}
