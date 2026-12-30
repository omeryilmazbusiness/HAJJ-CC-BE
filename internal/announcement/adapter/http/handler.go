// Package http exposes M10 Announcements HTTP endpoints.
package http

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	auth := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	pub := func(pattern string, fn httpx.HandlerFunc) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, authz.AnnouncementPublish))
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}

	auth("GET /api/v1/announcements/feed", h.feed)
	auth("POST /api/v1/announcements/{id}/acknowledge", h.acknowledge)
	auth("GET /api/v1/announcements/{id}", h.get)

	pub("GET /api/v1/announcements", h.list)
	pub("POST /api/v1/announcements", h.create)
	pub("PATCH /api/v1/announcements/{id}", h.update)
	pub("POST /api/v1/announcements/{id}/publish", h.publish)
	pub("POST /api/v1/announcements/{id}/archive", h.archive)
	pub("GET /api/v1/announcements/{id}/recipients", h.recipients)
}

type createRequest struct {
	ID           *uuid.UUID `json:"id"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	Priority     string     `json:"priority"`
	ScopeKind    string     `json:"scope_kind"`
	SectorID     *uuid.UUID `json:"sector_id"`
	RegionID     *uuid.UUID `json:"region_id"`
	CampID       *uuid.UUID `json:"camp_id"`
	RecipientIDs []string   `json:"recipient_ids"`
	ExpiresAt    *time.Time `json:"expires_at"`
	Publish      bool       `json:"publish"`
}

type updateRequest struct {
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Priority  string     `json:"priority"`
	ExpiresAt *time.Time `json:"expires_at"`
}

type publishRequest struct {
	RecipientIDs []string `json:"recipient_ids"`
}

type announcementResponse struct {
	ID          uuid.UUID        `json:"id"`
	Title       string           `json:"title"`
	Body        string           `json:"body"`
	Priority    string           `json:"priority"`
	Status      string           `json:"status"`
	ScopeKind   string           `json:"scope_kind"`
	SectorID    *uuid.UUID       `json:"sector_id,omitempty"`
	RegionID    *uuid.UUID       `json:"region_id,omitempty"`
	CampID      *uuid.UUID       `json:"camp_id,omitempty"`
	CreatedBy   uuid.UUID        `json:"created_by"`
	PublishedAt *time.Time       `json:"published_at,omitempty"`
	ArchivedAt  *time.Time       `json:"archived_at,omitempty"`
	ExpiresAt   *time.Time       `json:"expires_at,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
	Summary     *summaryResponse `json:"summary,omitempty"`
}

type summaryResponse struct {
	Total        int `json:"total"`
	Acknowledged int `json:"acknowledged"`
	Pending      int `json:"pending"`
}

type recipientResponse struct {
	UserID         uuid.UUID  `json:"user_id"`
	FullName       string     `json:"full_name"`
	Email          string     `json:"email"`
	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
}

type feedItemResponse struct {
	Announcement   announcementResponse `json:"announcement"`
	AcknowledgedAt *time.Time           `json:"acknowledged_at,omitempty"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var req createRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	recIDs, err := parseUUIDs(req.RecipientIDs)
	if err != nil {
		return err
	}
	detail, err := h.svc.Create(r.Context(), app.CreateCommand{
		ID:           derefUUID(req.ID),
		Title:        req.Title,
		Body:         req.Body,
		Priority:     req.Priority,
		ScopeKind:    req.ScopeKind,
		Path:         scope.Path{SectorID: derefUUID(req.SectorID), RegionID: derefUUID(req.RegionID), CampID: derefUUID(req.CampID)},
		RecipientIDs: recIDs,
		ExpiresAt:    req.ExpiresAt,
		Publish:      req.Publish,
	})
	if err != nil {
		return err
	}
	resp := mapAnnouncement(detail.Announcement)
	if detail.Announcement.Status == domain.StatusPublished {
		resp.Summary = mapSummary(detail.Summary)
	}
	return httpx.JSON(w, http.StatusCreated, resp)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	var req updateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	a, err := h.svc.Update(r.Context(), id, app.UpdateCommand{
		Title:     req.Title,
		Body:      req.Body,
		Priority:  req.Priority,
		ExpiresAt: req.ExpiresAt,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapAnnouncement(a))
}

func (h *Handler) publish(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	var req publishRequest
	if r.ContentLength > 0 {
		if err := httpx.DecodeJSON(w, r, &req); err != nil {
			return err
		}
	}
	recIDs, err := parseUUIDs(req.RecipientIDs)
	if err != nil {
		return err
	}
	detail, err := h.svc.Publish(r.Context(), id, app.PublishCommand{RecipientIDs: recIDs})
	if err != nil {
		return err
	}
	resp := mapAnnouncement(detail.Announcement)
	resp.Summary = mapSummary(detail.Summary)
	return httpx.JSON(w, http.StatusOK, resp)
}

func (h *Handler) archive(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	a, err := h.svc.Archive(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapAnnouncement(a))
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	detail, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return err
	}
	resp := mapAnnouncement(detail.Announcement)
	resp.Summary = mapSummary(detail.Summary)
	return httpx.JSON(w, http.StatusOK, resp)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := h.svc.List(r.Context(), app.ListFilter{
		Status:   q.Get("status"),
		Priority: q.Get("priority"),
		Limit:    limit,
	})
	if err != nil {
		return err
	}
	out := make([]announcementResponse, len(items))
	for i, a := range items {
		out[i] = mapAnnouncement(a)
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *Handler) recipients(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	list, sum, err := h.svc.Recipients(r.Context(), id)
	if err != nil {
		return err
	}
	out := make([]recipientResponse, len(list))
	for i, rec := range list {
		out[i] = recipientResponse{
			UserID:         rec.UserID,
			FullName:       rec.FullName,
			Email:          rec.Email,
			AcknowledgedAt: rec.AcknowledgedAt,
		}
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"summary": mapSummary(sum),
		"items":   out,
	})
}

func (h *Handler) feed(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	onlyUnread := q.Get("unread") == "true"
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := h.svc.Feed(r.Context(), onlyUnread, limit)
	if err != nil {
		return err
	}
	out := make([]feedItemResponse, len(items))
	for i, it := range items {
		a := it.Announcement
		out[i] = feedItemResponse{
			Announcement:   mapAnnouncement(&a),
			AcknowledgedAt: it.AcknowledgedAt,
		}
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *Handler) acknowledge(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id")
	if err != nil {
		return err
	}
	at, err := h.svc.Acknowledge(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"announcement_id": id,
		"acknowledged_at": at,
	})
}

func mapAnnouncement(a *domain.Announcement) announcementResponse {
	return announcementResponse{
		ID:          a.ID,
		Title:       a.Title,
		Body:        a.Body,
		Priority:    a.Priority,
		Status:      a.Status,
		ScopeKind:   a.ScopeKind,
		SectorID:    ptrUUID(a.Path.SectorID),
		RegionID:    ptrUUID(a.Path.RegionID),
		CampID:      ptrUUID(a.Path.CampID),
		CreatedBy:   a.CreatedBy,
		PublishedAt: a.PublishedAt,
		ArchivedAt:  a.ArchivedAt,
		ExpiresAt:   a.ExpiresAt,
		CreatedAt:   a.CreatedAt,
		UpdatedAt:   a.UpdatedAt,
	}
}

func mapSummary(s domain.ReceiptSummary) *summaryResponse {
	return &summaryResponse{Total: s.Total, Acknowledged: s.Acknowledged, Pending: s.Pending}
}

func parseID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, apperr.Invalid("invalid_id", name+" must be a UUID")
	}
	return id, nil
}

func parseUUIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]uuid.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, domain.ErrAnnouncementInvalid.WithFields(map[string]string{"recipient_ids": "every recipient_id must be a UUID"})
		}
		out = append(out, id)
	}
	return out, nil
}

func derefUUID(p *uuid.UUID) uuid.UUID {
	if p == nil {
		return uuid.Nil
	}
	return *p
}

func ptrUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
