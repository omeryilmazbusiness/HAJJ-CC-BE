// Package http serves the weather module's route.
package http

import (
	"net/http"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/weather/app"
)

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

// Register mounts the route. Everybody who has signed in may see it.
func (h *Handler) Register(mux *http.ServeMux, guards ...httpx.Middleware) {
	mux.Handle("GET /api/v1/weather", httpx.Chain(h.rsp.Handle(h.now), guards...))
}

type placeResponse struct {
	Place        string    `json:"place"`
	TemperatureC float64   `json:"temperature_c"`
	At           time.Time `json:"at"`
	IssuedAt     time.Time `json:"issued_at"`
}

func (h *Handler) now(w http.ResponseWriter, r *http.Request) error {
	readings, err := h.svc.Now(r.Context())
	if err != nil {
		return err
	}
	items := make([]placeResponse, len(readings))
	for i, x := range readings {
		items[i] = placeResponse{Place: x.Place, TemperatureC: x.Celsius, At: x.At, IssuedAt: x.IssuedAt}
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}
