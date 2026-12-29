package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

type contractorRequest struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type newContractorRequest struct {
	contractorRequest
	Profile json.RawMessage `json:"profile"`
}

type contractorResponse struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func toContractorResponse(c *domain.Contractor) contractorResponse {
	return contractorResponse{
		ID: c.ID, Name: c.Name, Status: string(c.Status),
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func (h *Handler) listContractors(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := pageRequest(q)
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.contractors.List(r.Context(), in)
	if err != nil {
		return err
	}
	resp := listResponse[contractorResponse]{Items: make([]contractorResponse, 0, len(page.Items))}
	for _, item := range page.Items {
		resp.Items = append(resp.Items, toContractorResponse(item))
	}
	if page.Next != uuid.Nil {
		resp.NextCursor = &page.Next
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func (h *Handler) getContractor(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	c, err := h.contractors.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toContractorResponse(c))
}

func (h *Handler) createContractor(w http.ResponseWriter, r *http.Request) error {
	var req newContractorRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	var with func(context.Context, uuid.UUID) error
	if len(req.Profile) > 0 && h.newProfile != nil {
		with = func(ctx context.Context, id uuid.UUID) error { return h.newProfile(ctx, id, req.Profile) }
	}
	c, err := h.contractors.CreateWith(r.Context(), req.Name, req.Status, with)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/contractors/"+c.ID.String(), toContractorResponse(c))
}

func (h *Handler) updateContractor(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	var req contractorRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	c, err := h.contractors.Update(r.Context(), id, req.Name, req.Status)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toContractorResponse(c))
}

func (h *Handler) deleteContractor(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	if err := h.contractors.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}
