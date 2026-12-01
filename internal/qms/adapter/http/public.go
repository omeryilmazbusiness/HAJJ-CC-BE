package http

import (
	"net/http"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
)

// RegisterPublic mounts anonymous QR report routes. Token is the capability;
// no X-Tenant / auth. Pass a tight rate-limit middleware from main.
func (h *Handler) RegisterPublic(mux *http.ServeMux, middleware ...httpx.Middleware) {
	mount := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), middleware...))
	}
	mount("POST /q/{token}/media/uploads", h.publicUpload)
	mount("POST /q/{token}/issues", h.publicCreate)
}

type publicUploadRequest struct {
	ContentType string `json:"content_type"`
}

type publicCreateRequest struct {
	Description string      `json:"description"`
	Severity    string      `json:"severity"`
	Photos      []photoBody `json:"photos"`
}

func (h *Handler) publicUpload(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicUploadRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	out, err := h.issues.PresignFromQR(r.Context(), token, req.ContentType)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"object_key":   out.ObjectKey,
		"content_type": out.ContentType,
		"upload_url":   out.UploadURL,
		"headers":      out.Headers,
		"expires_at":   out.ExpiresAt.UTC().Format(time.RFC3339Nano),
	})
}

func (h *Handler) publicCreate(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicCreateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	cmd := app.CreateFromQRCommand{Description: req.Description, Severity: req.Severity}
	for _, p := range req.Photos {
		cmd.Photos = append(cmd.Photos, app.PhotoInput{ObjectKey: p.ObjectKey, ContentType: p.ContentType})
	}
	issue, err := h.issues.CreateFromQR(r.Context(), token, cmd)
	if err != nil {
		return err
	}
	// Minimal receipt — do not leak staff recipient identities to the public.
	return httpx.JSON(w, http.StatusCreated, map[string]any{
		"id":          issue.ID,
		"status":      issue.Status,
		"place_code":  issue.PlaceCode,
		"source":      issue.Source,
		"created_at":  issue.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}
