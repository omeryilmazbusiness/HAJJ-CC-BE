// Package http serves the company profile.
package http

import (
	"net/http"
	"time"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/company/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
)

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux, guards ...httpx.Middleware) {
	mux.Handle("GET /api/v1/company", httpx.Chain(h.rsp.Handle(h.get), guards...))
	mux.Handle("PUT /api/v1/company", httpx.Chain(h.rsp.Handle(h.put), guards...))
}

// maxBody leaves room for the logo, which is part of the profile.
const maxBody = 512 << 10

type hours struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
}

type profileBody struct {
	Name           string `json:"name"`
	NameAr         string `json:"name_ar"`
	RegistrationNo string `json:"registration_no"`
	VATNo          string `json:"vat_no"`
	City           string `json:"city"`
	PhoneCountry   string `json:"phone_country"`
	Phone          string `json:"phone"`
	Logo           string `json:"logo"`
	IssueHours     hours  `json:"issue_hours"`
	WarnPercent    int    `json:"warn_percent"`
}

type profileResponse struct {
	profileBody
	UpdatedAt *time.Time `json:"updated_at"`
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	p, err := h.svc.Get(r.Context())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toResponse(p))
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) error {
	var b profileBody
	if err := httpx.DecodeLargeJSON(w, r, &b, maxBody); err != nil {
		return err
	}
	p, err := h.svc.Update(r.Context(), domain.Profile{
		Name: b.Name, NameAr: b.NameAr, RegistrationNo: b.RegistrationNo, VATNo: b.VATNo, City: b.City,
		PhoneCountry: b.PhoneCountry, Phone: b.Phone, Logo: b.Logo, Limits: domain.Limits(b.IssueHours), WarnPercent: b.WarnPercent,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toResponse(p))
}

func toResponse(p *domain.Profile) profileResponse {
	out := profileResponse{profileBody: profileBody{
		Name: p.Name, NameAr: p.NameAr, RegistrationNo: p.RegistrationNo, VATNo: p.VATNo, City: p.City,
		PhoneCountry: p.PhoneCountry, Phone: p.Phone, Logo: p.Logo, IssueHours: hours(p.Limits), WarnPercent: p.WarnPercent,
	}}
	if !p.UpdatedAt.IsZero() {
		out.UpdatedAt = &p.UpdatedAt
	}
	return out
}
