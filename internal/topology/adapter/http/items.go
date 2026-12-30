package http

import (
	"fmt"
	"net/http"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

type tentOnSite struct {
	tentBrief
	// Position is null for a tent without a place on the map.
	Position  []float64 `json:"position"`
	RotationY float64   `json:"rotation_y_deg"`
	Set       int       `json:"set"`
}

func (h *Handler) listTentsOnSite(w http.ResponseWriter, r *http.Request) error {
	site, err := h.tents.Site(r.Context())
	if err != nil {
		return err
	}
	tents := make([]tentOnSite, len(site.Tents))
	for i, t := range site.Tents {
		tents[i] = tentOnSite{tentBrief: tentBrief(t.TentBrief), Position: t.Position, RotationY: t.RotationY, Set: t.Set}
	}
	sets := site.Sets
	if sets == nil {
		sets = []domain.Items{}
	}
	return httpx.JSONCompact(w, r, map[string]any{"sets": sets, "tents": tents})
}

type itemsBody struct {
	Items domain.Items `json:"items"`
}

func (h *Handler) setTentItems(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	var req itemsBody
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if req.Items == nil {
		return domain.ErrTentItemsInvalid.WithFields(map[string]string{"items": "is required"})
	}
	if err := h.tents.SetItems(r.Context(), id, req.Items); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, req)
}

func (h *Handler) setCampItems(w http.ResponseWriter, r *http.Request) error {
	campID, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req struct {
		Tents []struct {
			Number int          `json:"number"`
			Items  domain.Items `json:"items"`
		} `json:"tents"`
	}
	if err := httpx.DecodeLargeJSON(w, r, &req, MaxImportBytes); err != nil {
		return err
	}
	tents := make(map[int]domain.Items, len(req.Tents))
	for i, t := range req.Tents {
		if _, twice := tents[t.Number]; twice {
			return domain.ErrTentItemsInvalid.WithFields(map[string]string{fmt.Sprintf("tents[%d].number", i): "is listed twice"})
		}
		tents[t.Number] = t.Items
	}
	changed, err := h.tents.SetCampItems(r.Context(), campID, tents)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]int{"changed": changed})
}
