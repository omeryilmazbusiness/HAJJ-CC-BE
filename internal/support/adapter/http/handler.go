// Package http serves the support module's route.
package http

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/support/app"
)

type Handler struct {
	rsp  *httpx.Responder
	send *app.SendMessage
}

func NewHandler(rsp *httpx.Responder, send *app.SendMessage) *Handler {
	return &Handler{rsp: rsp, send: send}
}

// Register mounts the route. Every signed-in user may ask for help, so there
// is no permission to hold; guards must authenticate the request.
func (h *Handler) Register(mux *http.ServeMux, guards ...httpx.Middleware) {
	mux.Handle("POST /api/v1/support/messages", httpx.Chain(h.rsp.Handle(h.handleSend), guards...))
}

// ByUser keys a rate limit on the signed-in user.
func ByUser(r *http.Request) string {
	principal, _ := authz.From(r.Context())
	return principal.UserID.String()
}

type sendRequest struct {
	ID      uuid.UUID `json:"id"`
	Topic   string    `json:"topic"`
	Message string    `json:"message"`
	Screen  string    `json:"screen"`
}

func (h *Handler) handleSend(w http.ResponseWriter, r *http.Request) error {
	var req sendRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	err := h.send.Execute(r.Context(), app.Command{ID: req.ID, Topic: req.Topic, Text: req.Message, Screen: req.Screen})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
