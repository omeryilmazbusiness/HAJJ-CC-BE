// Package http serves the pilgrims' ratings.
package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

// Register mounts the figures for the staff.
func (h *Handler) Register(mux *http.ServeMux, guards ...httpx.Middleware) {
	guards = append(append([]httpx.Middleware{}, guards...), httpx.RequirePermission(h.rsp, authz.QMSIssueReadSubtree))
	mux.Handle("GET /api/v1/satisfaction", httpx.Chain(h.rsp.Handle(h.summary), guards...))
}

// RegisterPublic mounts what the page behind a sticker uses: no sign-in, the
// token is the capability.
func (h *Handler) RegisterPublic(mux *http.ServeMux, middleware ...httpx.Middleware) {
	mux.Handle("GET /q/{token}/rating", h.rsp.Handle(h.open))
	mux.Handle("PUT /q/{token}/rating", httpx.Chain(h.rsp.Handle(h.rate), middleware...))
}

func (h *Handler) open(w http.ResponseWriter, r *http.Request) error {
	open, err := h.svc.Open(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]bool{"open": open})
}

type ratingBody struct {
	Score   int      `json:"score"`
	Reasons []string `json:"reasons"`
}

func (h *Handler) rate(w http.ResponseWriter, r *http.Request) error {
	var b ratingBody
	if err := httpx.DecodeJSON(w, r, &b); err != nil {
		return err
	}
	x, err := h.svc.Rate(r.Context(), r.PathValue("token"), r.Header.Get("X-QR-Session"), b.Score, b.Reasons)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, ratingBody{Score: x.Score, Reasons: x.Reasons})
}

type seasonResponse struct {
	Year     int    `json:"year"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Open     bool   `json:"open"`
}

type campResponse struct {
	SectorID uuid.UUID      `json:"sector_id"`
	RegionID uuid.UUID      `json:"region_id"`
	CampID   uuid.UUID      `json:"camp_id"`
	Scores   [5]int         `json:"scores"`
	Reasons  map[string]int `json:"reasons"`
}

type dayResponse struct {
	On        string    `json:"on"`
	SectorID  uuid.UUID `json:"sector_id"`
	Ratings   int       `json:"ratings"`
	Satisfied int       `json:"satisfied"`
}

func (h *Handler) summary(w http.ResponseWriter, r *http.Request) error {
	s, err := h.svc.Summary(r.Context())
	if err != nil {
		return err
	}
	out := struct {
		Season *seasonResponse `json:"season"`
		Camps  []campResponse  `json:"camps"`
		Days   []dayResponse   `json:"days"`
	}{Camps: make([]campResponse, len(s.Camps)), Days: make([]dayResponse, len(s.Days))}
	if s.Season != nil {
		out.Season = &seasonResponse{Year: s.Season.Year, StartsOn: s.Season.StartsOn.Format(time.DateOnly), EndsOn: s.Season.EndsOn.Format(time.DateOnly), Open: s.Season.Open}
	}
	for i, c := range s.Camps {
		out.Camps[i] = campResponse(c)
	}
	for i, d := range s.Days {
		out.Days[i] = dayResponse{On: d.On.Format(time.DateOnly), SectorID: d.SectorID, Ratings: d.Ratings, Satisfied: d.Satisfied}
	}
	return httpx.JSON(w, http.StatusOK, out)
}
