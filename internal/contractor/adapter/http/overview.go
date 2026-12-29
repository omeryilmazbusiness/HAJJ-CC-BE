package http

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
)

type overviewResponse struct {
	ID                 uuid.UUID       `json:"id"`
	Name               string          `json:"name"`
	Status             string          `json:"status"`
	Profile            profileResponse `json:"profile"`
	SectorIDs          []uuid.UUID     `json:"sector_ids"`
	Camps              int             `json:"camps"`
	Tents              int             `json:"tents"`
	Parts              int             `json:"parts"`
	PartsApproved      int             `json:"parts_approved"`
	ActiveContracts    int             `json:"active_contracts"`
	PapersDue          int             `json:"papers_due"`
	OpenIssues         int             `json:"open_issues"`
	CriticalIssues     int             `json:"critical_issues"`
	ResolvedIssues     int             `json:"resolved_issues"`
	AvgResolutionHours *float64        `json:"avg_resolution_hours"`
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.svc.Overview(r.Context())
	if err != nil {
		return err
	}
	items := make([]overviewResponse, 0, len(rows))
	for _, o := range rows {
		items = append(items, overviewResponse{
			ID: o.ID, Name: o.Name, Status: o.Status, Profile: mapProfile(o.Profile),
			SectorIDs: o.SectorIDs, Camps: o.Camps, Tents: o.Tents, Parts: o.Parts, PartsApproved: o.PartsApproved,
			ActiveContracts: o.ActiveContracts, PapersDue: o.PapersDue, OpenIssues: o.OpenIssues,
			CriticalIssues: o.CriticalIssues, ResolvedIssues: o.ResolvedIssues, AvgResolutionHours: o.AvgResolutionHours,
		})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

type scopeCampResponse struct {
	CampID   uuid.UUID `json:"camp_id"`
	Tents    int       `json:"tents"`
	Parts    int       `json:"parts"`
	Approved int       `json:"approved"`
}

type scopePartResponse struct {
	Component  string `json:"component"`
	Pending    int    `json:"pending"`
	InProgress int    `json:"in_progress"`
	Approved   int    `json:"approved"`
	Rejected   int    `json:"rejected"`
}

func (h *Handler) scope(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	s, err := h.svc.Scope(r.Context(), id)
	if err != nil {
		return err
	}
	camps, parts := make([]scopeCampResponse, 0, len(s.Camps)), make([]scopePartResponse, 0, len(s.Parts))
	for _, c := range s.Camps {
		camps = append(camps, scopeCampResponse(c))
	}
	for _, p := range s.Parts {
		parts = append(parts, scopePartResponse(p))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"camps": camps, "parts": parts})
}

type campPartResponse struct {
	TentID         uuid.UUID        `json:"tent_id"`
	TentNumber     int              `json:"tent_number"`
	Component      string           `json:"component"`
	HandoverStatus string           `json:"handover_status"`
	Contractor     contractorInTent `json:"contractor"`
}

type contractorInTent struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Work  string    `json:"work"`
	Phone string    `json:"phone"`
}

func (h *Handler) campParts(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	rows, err := h.svc.CampParts(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]campPartResponse, 0, len(rows))
	for _, p := range rows {
		items = append(items, campPartResponse{
			TentID: p.TentID, TentNumber: p.TentNumber, Component: p.Component, HandoverStatus: p.HandoverStatus,
			Contractor: contractorInTent{ID: p.ContractorID, Name: p.Name, Work: p.Work, Phone: p.Call},
		})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}
