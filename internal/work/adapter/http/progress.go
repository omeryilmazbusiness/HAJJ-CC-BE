package http

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

type progressResponse struct {
	Places  []placeProgressResponse `json:"places"`
	History []historyResponse       `json:"history"`
	Limits  []limitsResponse        `json:"limits"`
}

type placeProgressResponse struct {
	SectorID *uuid.UUID `json:"sector_id"`
	RegionID *uuid.UUID `json:"region_id"`
	CampID   *uuid.UUID `json:"camp_id"`
	// TentID is only there with by=tent.
	TentID  *uuid.UUID `json:"tent_id,omitempty"`
	Program string     `json:"program"`
	Total   int        `json:"total"`
	Done    int        `json:"done"`
}

type historyResponse struct {
	SectorID *uuid.UUID              `json:"sector_id"`
	Program  string                  `json:"program"`
	Total    [domain.HistoryDays]int `json:"total"`
	Done     [domain.HistoryDays]int `json:"done"`
}

type limitsResponse struct {
	SectorID *uuid.UUID `json:"sector_id"`
	Due      int        `json:"due"`
	InTime   int        `json:"in_time"`
}

func (h *Handler) taskProgress(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	byTent := q.OneOf("by", "camp", "tent") == "tent"
	if err := q.Err(); err != nil {
		return err
	}
	p, err := h.tasks.Progress(r.Context(), byTent)
	if err != nil {
		return err
	}
	out := progressResponse{
		Places:  make([]placeProgressResponse, 0, len(p.Places)),
		History: make([]historyResponse, 0, len(p.History)),
		Limits:  make([]limitsResponse, 0, len(p.Limits)),
	}
	for _, x := range p.Places {
		out.Places = append(out.Places, placeProgressResponse{
			SectorID: optID(x.SectorID), RegionID: optID(x.RegionID), CampID: optID(x.CampID), TentID: optID(x.TentID),
			Program: x.Program, Total: x.Total, Done: x.Done,
		})
	}
	for _, x := range p.History {
		out.History = append(out.History, historyResponse{SectorID: optID(x.SectorID), Program: x.Program, Total: x.Total, Done: x.Done})
	}
	for _, x := range p.Limits {
		out.Limits = append(out.Limits, limitsResponse{SectorID: optID(x.SectorID), Due: x.Due, InTime: x.InTime})
	}
	return httpx.JSONCompact(w, r, out)
}
