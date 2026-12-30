// Package http exposes the identity module over HTTP: sign-in and session
// endpoints, the caller's profile, role management, and the middleware that
// authenticates every tenant-plane request.
package http

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// Guards are the middlewares identity routes are mounted behind. They are
// built once in the composition root and shared with every other module.
type Guards struct {
	// Tenant binds the request to the tenant it addresses.
	Tenant httpx.Middleware
	// Authenticated admits signed-in users who may use the product.
	Authenticated httpx.Middleware
	// Session admits every signed-in user, including one who still has to
	// replace a temporary password. Only the routes needed to do that, and
	// to sign out, sit behind it.
	Session httpx.Middleware
	// CredentialLimit throttles the routes that accept secrets from
	// unauthenticated callers.
	CredentialLimit httpx.Middleware
}

type authenticator interface {
	Execute(ctx context.Context, token string) (authz.Principal, error)
}

// Authenticate resolves the bearer token of a request to a principal. It
// must run inside tenant resolution. With allowPendingPasswordChange false,
// users who have to change their password first are turned away.
func Authenticate(rsp *httpx.Responder, auth authenticator, allowPendingPasswordChange bool) httpx.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, ok := httpx.BearerToken(r)
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				rsp.Error(w, r, domain.ErrInvalidAccessToken)
				return
			}
			principal, err := auth.Execute(r.Context(), token)
			if err != nil {
				if apperr.KindOf(err) == apperr.KindUnauthenticated {
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				}
				rsp.Error(w, r, err)
				return
			}
			if principal.PasswordChangeRequired && !allowPendingPasswordChange {
				rsp.Error(w, r, domain.ErrPasswordChangeRequired)
				return
			}
			ctx := authz.With(r.Context(), principal)
			httpx.AddLogAttrs(ctx, slog.String("user_id", principal.UserID.String()))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type (
	loginUseCase interface {
		Execute(ctx context.Context, cmd app.LoginCommand) (app.Tokens, error)
	}
	refreshUseCase interface {
		Execute(ctx context.Context, refreshToken string) (app.Tokens, error)
	}
	sessionEnder interface {
		Execute(ctx context.Context) error
	}
	passwordChanger interface {
		Execute(ctx context.Context, cmd app.ChangePasswordCommand) error
	}
	resetRequester interface {
		Execute(ctx context.Context, cmd app.RequestResetCommand) error
	}
	passwordResetter interface {
		Execute(ctx context.Context, cmd app.ResetPasswordCommand) error
	}
)

// AuthHandler serves /api/v1/auth.
type AuthHandler struct {
	rsp            *httpx.Responder
	login          loginUseCase
	refresh        refreshUseCase
	logout         sessionEnder
	logoutAll      sessionEnder
	changePassword passwordChanger
}

func NewAuthHandler(rsp *httpx.Responder, login loginUseCase, refresh refreshUseCase,
	logout, logoutAll sessionEnder, changePassword passwordChanger) *AuthHandler {
	return &AuthHandler{rsp: rsp, login: login, refresh: refresh, logout: logout, logoutAll: logoutAll, changePassword: changePassword}
}

func (h *AuthHandler) Register(mux *http.ServeMux, g Guards) {
	credential := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), g.CredentialLimit, g.Tenant))
	}
	session := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), g.Tenant, g.Session))
	}
	credential("POST /api/v1/auth/login", h.handleLogin)
	credential("POST /api/v1/auth/refresh", h.handleRefresh)
	session("POST /api/v1/auth/logout", h.handleLogout)
	session("POST /api/v1/auth/logout-all", h.handleLogoutAll)
	// Throttled although it is authenticated: it checks a password.
	mux.Handle("POST /api/v1/auth/password/change",
		httpx.Chain(h.rsp.Handle(h.handleChangePassword), g.CredentialLimit, g.Tenant, g.Session))
}

type loginRequest struct {
	Identifier     string `json:"identifier"`
	Password       string `json:"password"`
	RememberDevice bool   `json:"remember_device"`
	DeviceName     string `json:"device_name"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type tokensResponse struct {
	AccessToken            string    `json:"access_token"`
	TokenType              string    `json:"token_type"`
	AccessExpiresAt        time.Time `json:"access_expires_at"`
	RefreshToken           string    `json:"refresh_token"`
	RefreshExpiresAt       time.Time `json:"refresh_expires_at"`
	PasswordChangeRequired bool      `json:"password_change_required"`
}

func writeTokens(w http.ResponseWriter, t app.Tokens) error {
	// Tokens are secrets: no cache, shared or private, may keep them.
	w.Header().Set("Cache-Control", "no-store")
	return httpx.JSON(w, http.StatusOK, tokensResponse{
		AccessToken:            t.AccessToken,
		TokenType:              "Bearer",
		AccessExpiresAt:        t.AccessExpiresAt,
		RefreshToken:           t.RefreshToken,
		RefreshExpiresAt:       t.RefreshExpiresAt,
		PasswordChangeRequired: t.PasswordChangeRequired,
	})
}

func (h *AuthHandler) handleLogin(w http.ResponseWriter, r *http.Request) error {
	var req loginRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tokens, err := h.login.Execute(r.Context(), app.LoginCommand{
		Identifier:     req.Identifier,
		Password:       req.Password,
		RememberDevice: req.RememberDevice,
		DeviceName:     req.DeviceName,
	})
	if err != nil {
		return err
	}
	return writeTokens(w, tokens)
}

func (h *AuthHandler) handleRefresh(w http.ResponseWriter, r *http.Request) error {
	var req refreshRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tokens, err := h.refresh.Execute(r.Context(), req.RefreshToken)
	if err != nil {
		return err
	}
	return writeTokens(w, tokens)
}

func (h *AuthHandler) handleLogout(w http.ResponseWriter, r *http.Request) error {
	if err := h.logout.Execute(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *AuthHandler) handleLogoutAll(w http.ResponseWriter, r *http.Request) error {
	if err := h.logoutAll.Execute(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *AuthHandler) handleChangePassword(w http.ResponseWriter, r *http.Request) error {
	var req changePasswordRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	err := h.changePassword.Execute(r.Context(), app.ChangePasswordCommand{
		CurrentPassword: req.CurrentPassword,
		NewPassword:     req.NewPassword,
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// PasswordResetHandler serves self-service password reset. It is mounted
// only when a delivery channel for reset tokens is configured.
type PasswordResetHandler struct {
	rsp     *httpx.Responder
	request resetRequester
	reset   passwordResetter
}

func NewPasswordResetHandler(rsp *httpx.Responder, request resetRequester, reset passwordResetter) *PasswordResetHandler {
	return &PasswordResetHandler{rsp: rsp, request: request, reset: reset}
}

func (h *PasswordResetHandler) Register(mux *http.ServeMux, g Guards) {
	mux.Handle("POST /api/v1/auth/password/forgot",
		httpx.Chain(h.rsp.Handle(h.handleForgot), g.CredentialLimit, g.Tenant))
	mux.Handle("POST /api/v1/auth/password/reset",
		httpx.Chain(h.rsp.Handle(h.handleReset), g.CredentialLimit, g.Tenant))
}

type forgotPasswordRequest struct {
	Identifier string `json:"identifier"`
	Locale     string `json:"locale"`
}

type resetPasswordRequest struct {
	Token       string `json:"token"`
	NewPassword string `json:"new_password"`
	Locale      string `json:"locale"`
}

// handleForgot always answers 202, whether or not the identifier is known.
func (h *PasswordResetHandler) handleForgot(w http.ResponseWriter, r *http.Request) error {
	var req forgotPasswordRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := h.request.Execute(r.Context(), app.RequestResetCommand(req)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

func (h *PasswordResetHandler) handleReset(w http.ResponseWriter, r *http.Request) error {
	var req resetPasswordRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	err := h.reset.Execute(r.Context(), app.ResetPasswordCommand(req))
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
