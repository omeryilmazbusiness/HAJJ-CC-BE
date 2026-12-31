package http

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

const sessionHeader = "X-QR-Session"
const sessionCookie = "qr_session"

// RegisterPublic mounts anonymous QR report routes. Token is the capability;
// no X-Tenant / auth. Pass a tight rate-limit middleware from main.
func (h *Handler) RegisterPublic(mux *http.ServeMux, middleware ...httpx.Middleware) {
	mount := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), middleware...))
	}
	mux.Handle("GET /q/{token}/ready-issues", h.rsp.Handle(h.publicReady))
	mount("DELETE /q/{token}/issues/{id}", h.publicWithdraw)
	mount("GET /q/{token}/challenge", h.publicChallenge)
	mount("POST /q/{token}/session", h.publicSession)
	mount("POST /q/{token}/upload-intent", h.publicUploadIntent)
	mount("POST /q/{token}/issues", h.publicCreate)
}

type publicSessionRequest struct {
	Proof      string `json:"proof"`
	StrictCode string `json:"strict_code"`
}

type publicUploadRequest struct {
	ContentType string `json:"content_type"`
	// Size is that of the file in bytes: the link takes nothing else.
	Size int64 `json:"size"`
}

type publicCreateRequest struct {
	ID           *uuid.UUID  `json:"id"`
	SessionToken string      `json:"session_token"`
	ReadyIssueID *uuid.UUID  `json:"ready_issue_id"`
	Item         string      `json:"item"`
	Description  string      `json:"description"`
	Severity     string      `json:"severity"`
	Photos       []photoBody `json:"photos"`
}

func (h *Handler) publicChallenge(w http.ResponseWriter, r *http.Request) error {
	challenge, err := h.issues.ReportChallenge(r.Context(), r.PathValue("token"), httpx.ByClientIP(r))
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusOK, map[string]any{"challenge": challenge})
}

func (h *Handler) publicSession(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicSessionRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	ip := httpx.ByClientIP(r)
	sess, err := h.issues.OpenReportSession(r.Context(), token, req.Proof, req.StrictCode, ip)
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
	ip := httpx.ByClientIP(r)
	sessTok := sessionFrom(r)
	out, err := h.issues.PresignFromQRSession(r.Context(), token, sessTok, req.ContentType, req.Size, ip)
	if err != nil {
		return err
	}
	most := domain.PublicMaxPhotoBytes
	if strings.HasPrefix(out.ContentType, "video/") {
		most = domain.PublicMaxVideoBytes
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{
		"object_key":   out.ObjectKey,
		"content_type": out.ContentType,
		"upload_url":   out.UploadURL,
		"headers":      out.Headers,
		"expires_at":   out.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"max_bytes":    most,
	})
}

func (h *Handler) publicCreate(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	var req publicCreateRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	ip := httpx.ByClientIP(r)
	sessTok := req.SessionToken
	if sessTok == "" {
		sessTok = sessionFrom(r)
	}
	cmd := app.CreateFromQRCommand{
		SessionToken: sessTok, Item: req.Item, Description: req.Description, Severity: req.Severity, ClientIP: ip,
	}
	if req.ID != nil {
		cmd.ID = *req.ID
	}
	if req.ReadyIssueID != nil {
		cmd.ReadyIssueID = *req.ReadyIssueID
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
		"status":     receiptStatus(issue.Status),
		"place_code": issue.PlaceCode,
		"source":     issue.Source,
		"created_at": issue.CreatedAt.UTC().Format(time.RFC3339Nano),
	})
}

// receiptStatus does not tell a sender that the report is held as suspicious.
func receiptStatus(status string) string {
	if status == domain.StatusSuspicious {
		return domain.StatusOpen
	}
	return status
}

func (h *Handler) publicWithdraw(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := h.issues.WithdrawFromQR(r.Context(), r.PathValue("token"), id, httpx.ByClientIP(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type publicReadyIssue struct {
	ID       uuid.UUID `json:"id"`
	Item     string    `json:"item"`
	Name     string    `json:"name"`
	NameAR   string    `json:"name_ar"`
	Icon     string    `json:"icon"`
	Severity string    `json:"severity"`
}

func (h *Handler) publicReady(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.issues.ReadyFromQR(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	items := make([]publicReadyIssue, len(rows))
	for i, x := range rows {
		items[i] = publicReadyIssue{ID: x.ID, Item: x.Item, Name: x.Name, NameAR: x.NameAR, Icon: x.Icon, Severity: x.Severity}
	}
	return httpx.JSONCompact(w, r, map[string]any{"items": items})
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
