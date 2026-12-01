// Package http serves media upload/download routes.
package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
)

// Handler serves media routes.
type Handler struct {
	rsp     *httpx.Responder
	uploads *app.Uploads
}

// NewHandler wires media HTTP adapters.
func NewHandler(rsp *httpx.Responder, uploads *app.Uploads) *Handler {
	return &Handler{rsp: rsp, uploads: uploads}
}

// Register mounts media routes behind tenant + auth middleware.
func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	mount := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	mount("POST /api/v1/media/uploads", h.presignUpload)
	mount("POST /api/v1/media/downloads", h.presignDownload)
}

type uploadRequest struct {
	Purpose     string     `json:"purpose"`
	Kind        string     `json:"kind"`
	ContentType string     `json:"content_type"`
	TaskID      *uuid.UUID `json:"task_id"`
	UnitID      *uuid.UUID `json:"unit_id"`
}

type uploadResponse struct {
	ObjectKey   string            `json:"object_key"`
	ObjectID    uuid.UUID         `json:"object_id"`
	Kind        string            `json:"kind"`
	ContentType string            `json:"content_type"`
	UploadURL   string            `json:"upload_url"`
	Headers     map[string]string `json:"headers"`
	ExpiresAt   time.Time         `json:"expires_at"`
}

type downloadRequest struct {
	ObjectKey string `json:"object_key"`
}

type downloadResponse struct {
	ObjectKey string    `json:"object_key"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *Handler) presignUpload(w http.ResponseWriter, r *http.Request) error {
	var req uploadRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	cmd := app.PresignUploadCommand{
		Purpose: req.Purpose, Kind: req.Kind, ContentType: req.ContentType,
	}
	if req.TaskID != nil {
		cmd.TaskID = *req.TaskID
	}
	if req.UnitID != nil {
		cmd.UnitID = *req.UnitID
	}
	out, err := h.uploads.PresignUpload(r.Context(), cmd)
	if err != nil {
		return err
	}
	headers := out.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	return httpx.JSON(w, http.StatusOK, uploadResponse{
		ObjectKey: out.ObjectKey, ObjectID: out.ObjectID, Kind: out.Kind,
		ContentType: out.ContentType, UploadURL: out.UploadURL, Headers: headers,
		ExpiresAt: out.ExpiresAt,
	})
}

func (h *Handler) presignDownload(w http.ResponseWriter, r *http.Request) error {
	var req downloadRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.ObjectKey == "" {
		return domain.ErrObjectInvalid.WithFields(map[string]string{"object_key": "required"})
	}
	out, err := h.uploads.PresignDownload(r.Context(), req.ObjectKey)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, downloadResponse{
		ObjectKey: out.ObjectKey, URL: out.URL, ExpiresAt: out.ExpiresAt,
	})
}
