// Package http exposes the organization topology over HTTP: seasons and the
// tree of sectors, regions, camps and tents.
package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Handler serves the topology routes.
type Handler struct {
	rsp         *httpx.Responder
	seasons     *app.Seasons
	sectors     *app.Sectors
	regions     *app.Regions
	camps       *app.Camps
	tents       *app.Tents
	contractors *app.Contractors
	newProfile  ProfileWriter
	logos       LogoLinks
	limitLogos  httpx.Middleware
}

// ProfileWriter stores the extended profile sent along with a new contractor,
// inside the transaction of ctx. The profile belongs to another module.
type ProfileWriter func(ctx context.Context, contractorID uuid.UUID, profile json.RawMessage) error

// NewHandler wires the routes. limitLogos throttles a user who sends one
// picture after the other.
func NewHandler(rsp *httpx.Responder, seasons *app.Seasons, sectors *app.Sectors, regions *app.Regions,
	camps *app.Camps, tents *app.Tents, contractors *app.Contractors, newProfile ProfileWriter,
	logos LogoLinks, limitLogos httpx.Middleware) *Handler {
	return &Handler{
		rsp: rsp, seasons: seasons, sectors: sectors, regions: regions,
		camps: camps, tents: tents, contractors: contractors,
		newProfile: newProfile, logos: logos, limitLogos: limitLogos,
	}
}

// Register mounts the routes behind the given middlewares, which must bind
// the tenant and authenticate the user, in that order.
//
// Reading needs no permission: everyone signed in sees their own part of the
// tree, and the use cases narrow every answer to it. The permission checked
// here only says that the user may change the tree somewhere; where, the use
// case decides.
func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	read := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	write := func(pattern string, permission authz.Permission, fn httpx.HandlerFunc, more ...httpx.Middleware) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, permission))
		guards = append(guards, more...)
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}

	read("GET /api/v1/seasons", h.listSeasons)
	read("GET /api/v1/seasons/{id}", h.getSeason)
	write("POST /api/v1/seasons", authz.SeasonManage, h.createSeason)
	write("PUT /api/v1/seasons/{id}", authz.SeasonManage, h.updateSeason)
	write("POST /api/v1/seasons/{id}/activate", authz.SeasonManage, h.activateSeason)
	write("POST /api/v1/seasons/{id}/close", authz.SeasonManage, h.closeSeason)
	write("DELETE /api/v1/seasons/{id}", authz.SeasonManage, h.deleteSeason)

	read("GET /api/v1/sectors", h.listSectors)
	read("GET /api/v1/sectors/{id}", h.getSector)
	write("POST /api/v1/sectors", authz.TopologyManage, h.createSector)
	write("PUT /api/v1/sectors/{id}", authz.TopologyManage, h.updateSector)
	write("DELETE /api/v1/sectors/{id}", authz.TopologyManage, h.deleteSector)

	read("GET /api/v1/regions", h.listRegions)
	read("GET /api/v1/regions/{id}", h.getRegion)
	write("POST /api/v1/regions", authz.TopologyManage, h.createRegion)
	write("PUT /api/v1/regions/{id}", authz.TopologyManage, h.updateRegion)
	write("PUT /api/v1/regions/{id}/center", authz.TopologyManage, h.setRegionCenter)
	write("DELETE /api/v1/regions/{id}", authz.TopologyManage, h.deleteRegion)

	read("GET /api/v1/camps", h.listCamps)
	read("GET /api/v1/camps/{id}", h.getCamp)
	write("POST /api/v1/camps", authz.TopologyManage, h.createCamp)
	write("PUT /api/v1/camps/{id}", authz.TopologyManage, h.updateCamp)
	write("PUT /api/v1/camps/{id}/plan", authz.TopologyManage, h.setCampPlan)
	write("PUT /api/v1/camps/{id}/place", authz.TopologyManage, h.setCampPlace)
	write("DELETE /api/v1/camps/{id}", authz.TopologyManage, h.deleteCamp)
	write("POST /api/v1/camps/{id}/tents/import", authz.TopologyManage, h.importTents)
	write("PUT /api/v1/camps/{id}/tents/items", authz.TopologyManage, h.setCampItems)

	read("GET /api/v1/tents", h.listTents)
	read("GET /api/v1/tents/brief", h.listTentsBrief)
	read("GET /api/v1/tents/site", h.listTentsOnSite)
	read("GET /api/v1/tents/{id}", h.getTent)
	write("POST /api/v1/tents", authz.TopologyManage, h.createTent)
	write("PUT /api/v1/tents/{id}", authz.TopologyManage, h.updateTent)
	write("DELETE /api/v1/tents/{id}", authz.TopologyManage, h.deleteTent)
	write("PUT /api/v1/tents/{id}/items", authz.TopologyManage, h.setTentItems)

	read("GET /api/v1/contractors", h.listContractors)
	read("GET /api/v1/contractors/{id}", h.getContractor)
	write("POST /api/v1/contractors", authz.TopologyManage, h.createContractor)
	write("PUT /api/v1/contractors/{id}", authz.TopologyManage, h.updateContractor)
	write("DELETE /api/v1/contractors/{id}", authz.TopologyManage, h.deleteContractor)
	write("PUT /api/v1/contractors/{id}/logo", authz.TopologyManage, h.setLogo, h.limitLogos)
	write("DELETE /api/v1/contractors/{id}/logo", authz.TopologyManage, h.removeLogo)
}

// pathID reads the {id} path segment. A malformed id cannot name anything,
// so it is simply not found.
func pathID(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

// listResponse is one page of a list.
type listResponse[T any] struct {
	Items []T `json:"items"`
	// NextCursor is the "after" of the following page; null on the last one.
	NextCursor *uuid.UUID `json:"next_cursor"`
}

func writePage[N, T any](w http.ResponseWriter, page app.Page[app.Seen[N]], render func(app.Seen[N]) T) error {
	resp := listResponse[T]{Items: make([]T, 0, len(page.Items))}
	for _, item := range page.Items {
		resp.Items = append(resp.Items, render(item))
	}
	if page.Next != uuid.Nil {
		resp.NextCursor = &page.Next
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func pageRequest(q *httpx.Query) app.PageRequest {
	return app.PageRequest{After: q.Cursor(), Limit: q.Limit(app.MaxPageSize)}
}

func created(w http.ResponseWriter, location string, body any) error {
	w.Header().Set("Location", location)
	return httpx.JSON(w, http.StatusCreated, body)
}

func noContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- seasons ----------------------------------------------------------------

type seasonRequest struct {
	Name     string `json:"name"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Phase    string `json:"phase"`
}

type createSeasonRequest struct {
	Year int `json:"year"`
	seasonRequest
}

func (r seasonRequest) attributes() domain.SeasonAttributes {
	return domain.SeasonAttributes{Name: r.Name, StartsOn: r.StartsOn, EndsOn: r.EndsOn, Phase: r.Phase}
}

type seasonResponse struct {
	ID       uuid.UUID `json:"id"`
	Year     int       `json:"year"`
	Name     string    `json:"name"`
	StartsOn string    `json:"starts_on"`
	EndsOn   string    `json:"ends_on"`
	Phase    string    `json:"phase"`
	Status   string    `json:"status"`
	// ClosedAt is null until the season is closed.
	ClosedAt  *time.Time `json:"closed_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func toSeasonResponse(season *domain.Season) seasonResponse {
	s := season.Snapshot()
	resp := seasonResponse{
		ID: s.ID, Year: s.Year, Name: s.Name,
		StartsOn: s.StartsOn.Format(domain.DateLayout), EndsOn: s.EndsOn.Format(domain.DateLayout),
		Phase: string(s.Phase), Status: string(s.Status), CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	if !s.ClosedAt.IsZero() {
		resp.ClosedAt = &s.ClosedAt
	}
	return resp
}

func (h *Handler) listSeasons(w http.ResponseWriter, r *http.Request) error {
	seasons, err := h.seasons.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]seasonResponse, 0, len(seasons))
	for _, season := range seasons {
		items = append(items, toSeasonResponse(season))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) getSeason(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSeasonNotFound)
	if err != nil {
		return err
	}
	season, err := h.seasons.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSeasonResponse(season))
}

func (h *Handler) createSeason(w http.ResponseWriter, r *http.Request) error {
	var req createSeasonRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	season, err := h.seasons.Create(r.Context(), req.Year, req.attributes())
	if err != nil {
		return err
	}
	return created(w, "/api/v1/seasons/"+season.ID().String(), toSeasonResponse(season))
}

func (h *Handler) updateSeason(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSeasonNotFound)
	if err != nil {
		return err
	}
	var req seasonRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	season, err := h.seasons.Update(r.Context(), id, req.attributes())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSeasonResponse(season))
}

func (h *Handler) activateSeason(w http.ResponseWriter, r *http.Request) error {
	return h.moveSeason(w, r, h.seasons.Activate)
}

func (h *Handler) closeSeason(w http.ResponseWriter, r *http.Request) error {
	return h.moveSeason(w, r, h.seasons.Close)
}

func (h *Handler) moveSeason(w http.ResponseWriter, r *http.Request,
	move func(ctx context.Context, id uuid.UUID) (*domain.Season, error)) error {
	id, err := pathID(r, domain.ErrSeasonNotFound)
	if err != nil {
		return err
	}
	season, err := move(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSeasonResponse(season))
}

func (h *Handler) deleteSeason(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSeasonNotFound)
	if err != nil {
		return err
	}
	if err := h.seasons.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}
