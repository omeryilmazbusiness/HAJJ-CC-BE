package http

import (
	"net/http"
	"strings"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/reqinfo"
)

const sessionHeader = "X-QR-Session"
const sessionCookie = "qr_session"

// RegisterPublic mounts anonymous QR report routes. Token is the capability;
// no X-Tenant / auth. Pass a tight rate-limit middleware from main.
func (h *Handler) RegisterPublic(mux *http.ServeMux, middleware ...httpx.Middleware) {
	mount := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), middleware...))
	}
	mount("POST /q/{token}/session", h.publicSession)
	mount("POST /q/{token}/upload-intent", h.publicUploadIntent)
	mount("POST /q/{token}/media/uploads", h.publicUploadIntent) // alias
	mount("POST /q/{token}/issues", h.publicCreate)
}

type publicSessionRequest struct {
	TurnstileToken string `json:"turnstile_token"`
	StrictCode     string `json:"strict_code"`
}

type publicUploadRequest struct {
	ContentType string `json:"content_type"`
}

type publicCreateRequest struct {
	SessionToken string      `json:"session_token"`
	Description  string      `json:"description"`
	Severity     string      `json:"severity"`
	Photos       []photoBody `json:"photos"`
}

func (h *Handler) publicSession(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicSessionRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	ip := reqinfo.From(r.Context()).ClientIP
	sess, err := h.issues.OpenReportSession(r.Context(), token, req.TurnstileToken, req.StrictCode, ip)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    sess.Token,
		Path:     "/q/" + token,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		MaxAge:   int(time.Until(sess.ExpiresAt).Seconds()),
		Expires:  sess.ExpiresAt,
	})
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"session_token": sess.Token,
		"expires_at":    sess.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"access_mode":   sess.Mode,
	})
}

func (h *Handler) publicUploadIntent(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicUploadRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	ip := reqinfo.From(r.Context()).ClientIP
	sessTok := sessionFrom(r)
	out, err := h.issues.PresignFromQRSession(r.Context(), token, sessTok, req.ContentType, ip)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"object_key":   out.ObjectKey,
		"content_type": out.ContentType,
		"upload_url":   out.UploadURL,
		"headers":      out.Headers,
		"expires_at":   out.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"max_bytes":    domain.PublicMaxPhotoBytes,
	})
}

func (h *Handler) publicCreate(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicCreateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	ip := reqinfo.From(r.Context()).ClientIP
	sessTok := req.SessionToken
	if sessTok == "" {
		sessTok = sessionFrom(r)
	}
	cmd := app.CreateFromQRCommand{
		SessionToken: sessTok, Description: req.Description, Severity: req.Severity, ClientIP: ip,
	}
	for _, p := range req.Photos {
		cmd.Photos = append(cmd.Photos, app.PhotoInput{ObjectKey: p.ObjectKey, ContentType: p.ContentType})
	}
	issue, err := h.issues.CreateFromQR(r.Context(), token, cmd)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]any{
		"id":         issue.ID,
		"status":     issue.Status,
		"place_code": issue.PlaceCode,
		"source":     issue.Source,
		"created_at": issue.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

func sessionFrom(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get(sessionHeader)); v != "" {
		return v
	}
	if c, err := r.Cookie(sessionCookie); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}
