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
	LogoURL   *string   `json:"logo_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LogoLinks hands out short-lived addresses of logos; "" when there is no
// storage.
type LogoLinks interface {
	Link(ctx context.Context, tenantID uuid.UUID, objectKey string) (string, error)
}

func (h *Handler) contractorResponse(ctx context.Context, c *domain.Contractor) (contractorResponse, error) {
	resp := contractorResponse{
		ID: c.ID, Name: c.Name, Status: string(c.Status),
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
	if c.LogoKey != "" {
		url, err := h.logos.Link(ctx, c.TenantID, c.LogoKey)
		if err != nil {
			return resp, err
		}
		if url != "" {
			resp.LogoURL = &url
		}
	}
	return resp, nil
}

func (h *Handler) writeContractor(w http.ResponseWriter, r *http.Request, c *domain.Contractor) error {
	resp, err := h.contractorResponse(r.Context(), c)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, resp)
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
		contractor, err := h.contractorResponse(r.Context(), item)
		if err != nil {
			return err
		}
		resp.Items = append(resp.Items, contractor)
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
	return h.writeContractor(w, r, c)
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
	resp, err := h.contractorResponse(r.Context(), c)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/contractors/"+c.ID.String(), resp)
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
	return h.writeContractor(w, r, c)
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

// setLogo takes the picture itself as the body. What it says to be does not
// matter: the bytes decide.
func (h *Handler) setLogo(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	picture, err := httpx.ReadBody(w, r, httpx.MaxPictureBytes)
	if err != nil {
		return err
	}
	c, err := h.contractors.SetLogo(r.Context(), id, picture)
	if err != nil {
		return err
	}
	return h.writeContractor(w, r, c)
}

func (h *Handler) removeLogo(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	if err := h.contractors.RemoveLogo(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}
