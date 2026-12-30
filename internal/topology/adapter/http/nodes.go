package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// --- sectors ----------------------------------------------------------------

type nameRequest struct {
	Name string `json:"name"`
}

type sectorRequest struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type sectorResponse struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
	// InScope is false when the caller sees the node only as the place
	// their own part of the organization is in.
	InScope   bool      `json:"in_scope"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toSectorResponse(s app.Seen[*domain.Sector]) sectorResponse {
	return sectorResponse{
		ID: s.Node.ID, Code: s.Node.Code, Name: s.Node.Name, InScope: s.InScope,
		CreatedAt: s.Node.CreatedAt, UpdatedAt: s.Node.UpdatedAt,
	}
}

func (h *Handler) listSectors(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := pageRequest(q)
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.sectors.List(r.Context(), in)
	if err != nil {
		return err
	}
	return writePage(w, page, toSectorResponse)
}

func (h *Handler) getSector(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSectorNotFound)
	if err != nil {
		return err
	}
	sector, err := h.sectors.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSectorResponse(sector))
}

func (h *Handler) createSector(w http.ResponseWriter, r *http.Request) error {
	var req sectorRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	sector, err := h.sectors.Create(r.Context(), req.Code, req.Name)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/sectors/"+sector.Node.ID.String(), toSectorResponse(sector))
}

func (h *Handler) updateSector(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSectorNotFound)
	if err != nil {
		return err
	}
	var req sectorRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	sector, err := h.sectors.Update(r.Context(), id, req.Code, req.Name)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toSectorResponse(sector))
}

func (h *Handler) deleteSector(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrSectorNotFound)
	if err != nil {
		return err
	}
	if err := h.sectors.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}

// --- regions ----------------------------------------------------------------

type regionRequest struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	CountryCode string `json:"country_code"`
}

type createRegionRequest struct {
	SectorID uuid.UUID        `json:"sector_id"`
	Center   *domain.GeoPoint `json:"center"`
	regionRequest
}

func (r regionRequest) attributes() domain.RegionAttributes {
	return domain.RegionAttributes{Code: r.Code, Name: r.Name, CountryCode: r.CountryCode}
}

type regionResponse struct {
	ID          uuid.UUID `json:"id"`
	SectorID    uuid.UUID `json:"sector_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	CountryCode string    `json:"country_code"`
	// Center is null until somebody has said where the region lies.
	Center    *domain.GeoPoint `json:"center"`
	InScope   bool             `json:"in_scope"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

func toRegionResponse(s app.Seen[*domain.Region]) regionResponse {
	n := s.Node
	return regionResponse{
		ID: n.ID, SectorID: n.SectorID, Code: n.Code, Name: n.Name, CountryCode: n.CountryCode, Center: n.Center, InScope: s.InScope,
		CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
	}
}

func (h *Handler) listRegions(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListRegions{PageRequest: pageRequest(q), SectorID: q.UUID("sector_id")}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.regions.List(r.Context(), in)
	if err != nil {
		return err
	}
	return writePage(w, page, toRegionResponse)
}

func (h *Handler) getRegion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrRegionNotFound)
	if err != nil {
		return err
	}
	region, err := h.regions.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRegionResponse(region))
}

func (h *Handler) createRegion(w http.ResponseWriter, r *http.Request) error {
	var req createRegionRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	region, err := h.regions.Create(r.Context(), req.SectorID, req.attributes(), req.Center)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/regions/"+region.Node.ID.String(), toRegionResponse(region))
}

func (h *Handler) updateRegion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrRegionNotFound)
	if err != nil {
		return err
	}
	var req regionRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	region, err := h.regions.Update(r.Context(), id, req.attributes())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRegionResponse(region))
}

func (h *Handler) setRegionCenter(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrRegionNotFound)
	if err != nil {
		return err
	}
	var req domain.GeoPoint
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	region, err := h.regions.SetCenter(r.Context(), id, req)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toRegionResponse(region))
}

func (h *Handler) deleteRegion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrRegionNotFound)
	if err != nil {
		return err
	}
	if err := h.regions.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}

// --- camps ------------------------------------------------------------------

type createCampRequest struct {
	RegionID uuid.UUID         `json:"region_id"`
	SeasonID uuid.UUID         `json:"season_id"`
	Number   int               `json:"number"`
	Name     string            `json:"name"`
	Plan     domain.CampPlan   `json:"plan"`
	Place    *domain.CampPlace `json:"place"`
}

type campResponse struct {
	ID       uuid.UUID       `json:"id"`
	SeasonID uuid.UUID       `json:"season_id"`
	SectorID uuid.UUID       `json:"sector_id"`
	RegionID uuid.UUID       `json:"region_id"`
	Number   int             `json:"number"`
	Name     string          `json:"name"`
	Plan     domain.CampPlan `json:"plan"`
	// Place is null until somebody has said where the camp lies.
	Place     *domain.CampPlace `json:"place"`
	InScope   bool              `json:"in_scope"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

func toCampResponse(s app.Seen[*domain.Camp]) campResponse {
	n := s.Node
	return campResponse{
		ID: n.ID, SeasonID: n.SeasonID, SectorID: n.SectorID, RegionID: n.RegionID,
		Number: n.Number, Name: n.Name, Plan: n.Plan, Place: n.Place, InScope: s.InScope,
		CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
	}
}

func (h *Handler) listCamps(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListCamps{
		PageRequest: pageRequest(q),
		SeasonID:    q.UUID("season_id"), SectorID: q.UUID("sector_id"), RegionID: q.UUID("region_id"),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.camps.List(r.Context(), in)
	if err != nil {
		return err
	}
	return writePage(w, page, toCampResponse)
}

func (h *Handler) getCamp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	camp, err := h.camps.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toCampResponse(camp))
}

func (h *Handler) createCamp(w http.ResponseWriter, r *http.Request) error {
	var req createCampRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	camp, err := h.camps.Create(r.Context(), app.NewCamp{
		RegionID: req.RegionID, SeasonID: req.SeasonID, Number: req.Number, Name: req.Name, Plan: req.Plan, Place: req.Place,
	})
	if err != nil {
		return err
	}
	return created(w, "/api/v1/camps/"+camp.Node.ID.String(), toCampResponse(camp))
}

func (h *Handler) updateCamp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req nameRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	camp, err := h.camps.Rename(r.Context(), id, req.Name)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toCampResponse(camp))
}

func (h *Handler) setCampPlan(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req domain.CampPlan
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	camp, err := h.camps.SetPlan(r.Context(), id, req)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toCampResponse(camp))
}

type movedTent struct {
	ID          uuid.UUID       `json:"id"`
	Coordinates domain.GeoPoint `json:"coordinates"`
	Position    [3]float64      `json:"position"`
	RotationY   float64         `json:"rotation_y_deg"`
}

type campPlaceRequest struct {
	domain.CampPlace
	Tents []movedTent `json:"tents"`
}

func (h *Handler) setCampPlace(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req campPlaceRequest
	if err := httpx.DecodeLargeJSON(w, r, &req, MaxImportBytes); err != nil {
		return err
	}
	moved := make([]app.MovedTent, len(req.Tents))
	for i, t := range req.Tents {
		moved[i] = app.MovedTent{ID: t.ID, At: t.Coordinates, Position: t.Position, RotationY: t.RotationY}
	}
	camp, err := h.camps.SetPlace(r.Context(), id, req.CampPlace, moved)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toCampResponse(camp))
}

func (h *Handler) deleteCamp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	if err := h.camps.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}
