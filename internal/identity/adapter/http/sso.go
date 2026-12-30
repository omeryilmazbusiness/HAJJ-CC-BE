package http

import (
	"net/http"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
)

// SSOHandler serves sign-in with the account of the company, its settings,
// and what the sign-in page has to know before anybody has signed in.
type SSOHandler struct {
	rsp           *httpx.Responder
	sso           *app.SSO
	passwordReset bool
}

// NewSSOHandler takes whether self-service password reset is mounted.
func NewSSOHandler(rsp *httpx.Responder, sso *app.SSO, passwordReset bool) *SSOHandler {
	return &SSOHandler{rsp: rsp, sso: sso, passwordReset: passwordReset}
}

func (h *SSOHandler) Register(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/auth/options", httpx.Chain(h.rsp.Handle(h.handleOptions), g.Tenant))
	mux.Handle("POST /api/v1/auth/sso/start", httpx.Chain(h.rsp.Handle(h.handleStart), g.CredentialLimit, g.Tenant))
	mux.Handle("POST /api/v1/auth/sso/finish", httpx.Chain(h.rsp.Handle(h.handleFinish), g.CredentialLimit, g.Tenant))
	mux.Handle("GET /api/v1/company/sso", httpx.Chain(h.rsp.Handle(h.handleGet), g.Tenant, g.Authenticated))
	// Throttled: every call makes this server call another one.
	mux.Handle("PUT /api/v1/company/sso", httpx.Chain(h.rsp.Handle(h.handlePut), g.CredentialLimit, g.Tenant, g.Authenticated))
}

func (h *SSOHandler) handleOptions(w http.ResponseWriter, r *http.Request) error {
	provider, err := h.sso.Offered(r.Context())
	if err != nil {
		return err
	}
	out := struct {
		PasswordReset bool    `json:"password_reset"`
		SSO           *string `json:"sso_provider"`
	}{PasswordReset: h.passwordReset}
	if provider != "" {
		name := string(provider)
		out.SSO = &name
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type startSSORequest struct {
	RememberDevice bool `json:"remember_device"`
}

type startSSOResponse struct {
	AuthorizationURL string `json:"authorization_url"`
	State            string `json:"state"`
	Token            string `json:"token"`
}

func (h *SSOHandler) handleStart(w http.ResponseWriter, r *http.Request) error {
	var req startSSORequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	s, err := h.sso.Start(r.Context(), req.RememberDevice)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusOK, startSSOResponse(s))
}

type finishSSORequest struct {
	Token      string `json:"token"`
	State      string `json:"state"`
	Code       string `json:"code"`
	DeviceName string `json:"device_name"`
}

func (h *SSOHandler) handleFinish(w http.ResponseWriter, r *http.Request) error {
	var req finishSSORequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tokens, err := h.sso.Finish(r.Context(), app.FinishSSOCommand(req))
	if err != nil {
		return err
	}
	return writeTokens(w, tokens)
}

type ssoSettingsRequest struct {
	Provider     string   `json:"provider"`
	DirectoryID  string   `json:"directory_id"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	Domains      []string `json:"domains"`
	Enabled      bool     `json:"enabled"`
}

type ssoSettingsResponse struct {
	Available   bool       `json:"available"`
	RedirectURI string     `json:"redirect_uri"`
	Provider    *string    `json:"provider"`
	DirectoryID string     `json:"directory_id"`
	Issuer      string     `json:"issuer"`
	ClientID    string     `json:"client_id"`
	HasSecret   bool       `json:"has_secret"`
	Domains     []string   `json:"domains"`
	Enabled     bool       `json:"enabled"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

func ssoSettings(v app.SSOView) ssoSettingsResponse {
	out := ssoSettingsResponse{Available: v.Available, RedirectURI: v.RedirectURI, Domains: []string{}}
	if s := v.Settings; s != nil {
		provider := string(s.Provider)
		out.Provider, out.DirectoryID, out.Issuer, out.ClientID = &provider, s.DirectoryID(), s.Issuer, s.ClientID
		out.HasSecret, out.Domains, out.Enabled, out.UpdatedAt = len(s.SealedSecret) > 0, s.Domains, s.Enabled, &s.UpdatedAt
	}
	return out
}

func (h *SSOHandler) handleGet(w http.ResponseWriter, r *http.Request) error {
	v, err := h.sso.View(r.Context())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, ssoSettings(v))
}

func (h *SSOHandler) handlePut(w http.ResponseWriter, r *http.Request) error {
	var req ssoSettingsRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	v, err := h.sso.Save(r.Context(), app.SaveSSOCommand{Secret: req.ClientSecret, SSOInput: domain.SSOInput{
		Provider: domain.SSOProvider(req.Provider), DirectoryID: req.DirectoryID, Issuer: req.Issuer,
		ClientID: req.ClientID, Domains: req.Domains, Enabled: req.Enabled,
	}})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, ssoSettings(v))
}
