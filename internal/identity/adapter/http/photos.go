package http

import (
	"context"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// maxPhotoBytes caps the picture that a photo is made of. A phone takes
// photos of 2 to 5 MB.
const maxPhotoBytes = 8 << 20

// PhotoLinks hands out short-lived addresses of profile photos; "" when there
// is no storage.
type PhotoLinks interface {
	Link(ctx context.Context, tenantID uuid.UUID, objectKey string) (string, error)
}

func photoURL(ctx context.Context, links PhotoLinks, u domain.UserSnapshot) (*string, error) {
	if u.PhotoKey == "" {
		return nil, nil
	}
	url, err := links.Link(ctx, u.TenantID, u.PhotoKey)
	return optional(url), err
}

type photoChanger interface {
	Set(ctx context.Context, userID uuid.UUID, picture []byte) (app.UserDetails, error)
	Remove(ctx context.Context, userID uuid.UUID) error
}

// PhotoHandler serves the profile photos: everyone's own, and those of the
// people whose accounts the caller may change.
type PhotoHandler struct {
	rsp    *httpx.Responder
	photos photoChanger
	links  PhotoLinks
}

func NewPhotoHandler(rsp *httpx.Responder, photos photoChanger, links PhotoLinks) *PhotoHandler {
	return &PhotoHandler{rsp: rsp, photos: photos, links: links}
}

// Register mounts the routes. limit throttles a user who sends one picture
// after the other.
func (h *PhotoHandler) Register(mux *http.ServeMux, g Guards, limit httpx.Middleware) {
	staffing := httpx.RequirePermission(h.rsp, authz.UserProvisionChild)
	mux.Handle("PUT /api/v1/me/photo", httpx.Chain(h.rsp.Handle(h.handleSet(ownID)), g.Tenant, g.Authenticated, limit))
	mux.Handle("DELETE /api/v1/me/photo", httpx.Chain(h.rsp.Handle(h.handleRemove(ownID)), g.Tenant, g.Authenticated))
	mux.Handle("PUT /api/v1/users/{id}/photo", httpx.Chain(h.rsp.Handle(h.handleSet(userID)), g.Tenant, g.Authenticated, staffing, limit))
	mux.Handle("DELETE /api/v1/users/{id}/photo", httpx.Chain(h.rsp.Handle(h.handleRemove(userID)), g.Tenant, g.Authenticated, staffing))
}

func ownID(r *http.Request) (uuid.UUID, error) {
	principal, ok := authz.From(r.Context())
	if !ok {
		return uuid.Nil, domain.ErrInvalidAccessToken
	}
	return principal.UserID, nil
}

type photoResponse struct {
	PhotoURL *string `json:"photo_url"`
}

// handleSet takes the picture itself as the body. What it says to be does
// not matter: the bytes decide.
func (h *PhotoHandler) handleSet(whose func(*http.Request) (uuid.UUID, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := whose(r)
		if err != nil {
			return err
		}
		picture, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhotoBytes))
		if err != nil {
			return httpx.BodyError(err)
		}
		user, err := h.photos.Set(r.Context(), id, picture)
		if err != nil {
			return err
		}
		url, err := photoURL(r.Context(), h.links, user.User)
		if err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		return httpx.JSON(w, http.StatusOK, photoResponse{PhotoURL: url})
	}
}

func (h *PhotoHandler) handleRemove(whose func(*http.Request) (uuid.UUID, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := whose(r)
		if err != nil {
			return err
		}
		if err := h.photos.Remove(r.Context(), id); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}
