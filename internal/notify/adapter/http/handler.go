// Package http serves the phones that want to hear of news.
package http

import (
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/notify/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
)

type Handler struct {
	rsp     *httpx.Responder
	devices *app.Devices
}

func NewHandler(rsp *httpx.Responder, devices *app.Devices) *Handler {
	return &Handler{rsp: rsp, devices: devices}
}

func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	handle := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	handle("GET /api/v1/push/key", h.key)
	handle("PUT /api/v1/me/devices/{id}", h.save)
	handle("DELETE /api/v1/me/devices/{id}", h.remove)
}

func (h *Handler) key(w http.ResponseWriter, _ *http.Request) error {
	key, err := h.devices.Key()
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]string{"key": key})
}

type deviceRequest struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Language string `json:"language"`
}

// bytesOf reads what browsers write with or without padding. What is no
// base64 comes out empty, which the domain refuses.
func bytesOf(s string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return nil
	}
	return b
}

func (h *Handler) save(w http.ResponseWriter, r *http.Request) error {
	var req deviceRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	id, _ := uuid.Parse(r.PathValue("id")) // the domain refuses the zero id
	if err := h.devices.Save(r.Context(), domain.Device{
		ID: id, Endpoint: req.Endpoint, P256dh: bytesOf(req.P256dh), Auth: bytesOf(req.Auth), Language: req.Language,
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request) error {
	if id, err := uuid.Parse(r.PathValue("id")); err == nil {
		if err := h.devices.Remove(r.Context(), id); err != nil {
			return err
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
