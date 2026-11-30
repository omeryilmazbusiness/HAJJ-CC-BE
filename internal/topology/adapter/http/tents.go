package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// MaxImportBytes caps the body of a tent import. A row is some 150 bytes,
// so the largest import (domain.MaxImportSize rows) fits several times.
const MaxImportBytes = 4 << 20

type packageBody struct {
	Tier  string `json:"tier"`
	Grade string `json:"grade"`
}

type hoursBody struct {
	OpensAt  string `json:"opens_at"`
	ClosesAt string `json:"closes_at"`
}

// tentRequest is a tent as a client describes it. Which fields are needed
// depends on the type; the domain says which.
type tentRequest struct {
	Name         string       `json:"name"`
	Type         string       `json:"type"`
	Package      *packageBody `json:"package"`
	PublicKind   string       `json:"public_kind"`
	Capacity     *int         `json:"capacity"`
	ServiceHours *hoursBody   `json:"service_hours"`
}

type createTentRequest struct {
	CampID uuid.UUID `json:"camp_id"`
	tentRequest
}

type importTentsRequest struct {
	Tents []tentRequest `json:"tents"`
}

func (r tentRequest) attributes() domain.TentAttributes {
	attrs := domain.TentAttributes{Name: r.Name, Type: r.Type, PublicKind: r.PublicKind, Capacity: r.Capacity}
	if r.Package != nil {
		attrs.PackageTier, attrs.PackageGrade = r.Package.Tier, r.Package.Grade
	}
	if r.ServiceHours != nil {
		attrs.OpensAt, attrs.ClosesAt = r.ServiceHours.OpensAt, r.ServiceHours.ClosesAt
	}
	return attrs
}

type hoursResponse struct {
	OpensAt  string `json:"opens_at"`
	ClosesAt string `json:"closes_at"`
	// AroundTheClock is set when the tent never closes.
	AroundTheClock bool `json:"around_the_clock"`
}

type tentResponse struct {
	ID       uuid.UUID `json:"id"`
	SectorID uuid.UUID `json:"sector_id"`
	RegionID uuid.UUID `json:"region_id"`
	CampID   uuid.UUID `json:"camp_id"`
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	// Package is null for public tents; PublicKind and ServiceHours are
	// null for hajj tents; Capacity is null when not recorded.
	Package      *packageBody   `json:"package"`
	PublicKind   *string        `json:"public_kind"`
	Capacity     *int           `json:"capacity"`
	ServiceHours *hoursResponse `json:"service_hours"`
	InScope      bool           `json:"in_scope"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

func toTentResponse(s app.Seen[*domain.Tent]) tentResponse {
	t := s.Node
	resp := tentResponse{
		ID: t.ID, SectorID: t.SectorID, RegionID: t.RegionID, CampID: t.CampID, Name: t.Name, Type: string(t.Type),
		InScope: s.InScope, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
	if t.Capacity > 0 {
		resp.Capacity = &t.Capacity
	}
	switch t.Type {
	case domain.TentHajj:
		resp.Package = &packageBody{Tier: string(t.Package.Tier), Grade: string(t.Package.Grade)}
	case domain.TentPublic:
		kind := string(t.PublicKind)
		resp.PublicKind = &kind
		resp.ServiceHours = &hoursResponse{
			OpensAt: t.Hours.OpensAt.String(), ClosesAt: t.Hours.ClosesAt.String(), AroundTheClock: t.Hours.AroundTheClock(),
		}
	}
	return resp
}

func (h *Handler) listTents(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListTents{
		PageRequest: pageRequest(q),
		SectorID:    q.UUID("sector_id"), RegionID: q.UUID("region_id"), CampID: q.UUID("camp_id"),
		Type: domain.TentType(q.OneOf("type", string(domain.TentHajj), string(domain.TentPublic))),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.tents.List(r.Context(), in)
	if err != nil {
		return err
	}
	return writePage(w, page, toTentResponse)
}

func (h *Handler) getTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	tent, err := h.tents.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTentResponse(tent))
}

func (h *Handler) createTent(w http.ResponseWriter, r *http.Request) error {
	var req createTentRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tent, err := h.tents.Create(r.Context(), req.CampID, req.attributes())
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tents/"+tent.Node.ID.String(), toTentResponse(tent))
}

func (h *Handler) updateTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	var req tentRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tent, err := h.tents.Update(r.Context(), id, req.attributes())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTentResponse(tent))
}

func (h *Handler) deleteTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	if err := h.tents.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}

func (h *Handler) importTents(w http.ResponseWriter, r *http.Request) error {
	campID, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req importTentsRequest
	if err := httpx.DecodeLargeJSON(w, r, &req, MaxImportBytes); err != nil {
		return err
	}
	rows := make([]domain.TentAttributes, 0, len(req.Tents))
	for _, tent := range req.Tents {
		rows = append(rows, tent.attributes())
	}
	imported, err := h.tents.Import(r.Context(), campID, rows)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]int{"imported": imported})
}
