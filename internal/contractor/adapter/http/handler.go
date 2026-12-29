// Package http exposes M9 Contractor Profiles and Contractor Portal routes.
package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

type Handler struct {
	rsp *httpx.Responder
	svc *app.Service
}

func NewHandler(rsp *httpx.Responder, svc *app.Service) *Handler {
	return &Handler{rsp: rsp, svc: svc}
}

func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	auth := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	manage := func(pattern string, fn httpx.HandlerFunc) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, authz.TopologyManage))
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}
	portal := func(pattern string, fn httpx.HandlerFunc) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, authz.ContractorSelfRead))
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}

	// Contractor profile, contracts, documents, members, portfolio, KPI
	auth("GET /api/v1/contractors/{id}/profile", h.getProfile)
	manage("PUT /api/v1/contractors/{id}/profile", h.putProfile)

	auth("GET /api/v1/contractors/{id}/contracts", h.listContracts)
	manage("POST /api/v1/contractors/{id}/contracts", h.createContract)
	manage("PATCH /api/v1/contractors/{id}/contracts/{contractId}", h.updateContract)
	manage("DELETE /api/v1/contractors/{id}/contracts/{contractId}", h.deleteContract)

	auth("GET /api/v1/contractors/{id}/documents", h.listDocuments)
	manage("POST /api/v1/contractors/{id}/documents", h.addDocument)
	manage("DELETE /api/v1/contractors/{id}/documents/{docId}", h.deleteDocument)

	manage("GET /api/v1/contractors/{id}/members", h.listMembers)
	manage("POST /api/v1/contractors/{id}/members", h.addMember)
	manage("DELETE /api/v1/contractors/{id}/members/{userId}", h.removeMember)

	auth("GET /api/v1/contractors/{id}/portfolio", h.portfolio)
	auth("GET /api/v1/contractors/{id}/kpi", h.kpi)
	auth("GET /api/v1/contractors/{id}/scope", h.scope)
	auth("GET /api/v1/contractors/overview", h.overview)
	auth("GET /api/v1/camps/{id}/contractors", h.campParts)

	// Contractor Portal
	portal("GET /api/v1/contractor-portal/me", h.portalMe)
	auth("GET /api/v1/contractor-portal/{contractorId}/issues", h.portalIssues)
}

// --- Profile ---

type profileBody struct {
	LegalName      string `json:"legal_name"`
	RegistrationNo string `json:"registration_no"`
	TaxID          string `json:"tax_id"`
	ContactName    string `json:"contact_name"`
	ContactEmail   string `json:"contact_email"`
	ContactPhone   string `json:"contact_phone"`
	Address        string `json:"address"`
	Notes          string `json:"notes"`
	TradeGroup     string `json:"trade_group"`
	Work           string `json:"work"`
	LicenceNo      string `json:"licence_no"`
}

type profileResponse struct {
	ContractorID   uuid.UUID `json:"contractor_id"`
	LegalName      string    `json:"legal_name"`
	RegistrationNo string    `json:"registration_no"`
	TaxID          string    `json:"tax_id"`
	ContactName    string    `json:"contact_name"`
	ContactEmail   string    `json:"contact_email"`
	ContactPhone   string    `json:"contact_phone"`
	Address        string    `json:"address"`
	Notes          string    `json:"notes"`
	TradeGroup     string    `json:"trade_group"`
	Work           string    `json:"work"`
	LicenceNo      string    `json:"licence_no"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// NewContractorProfile saves the profile that came along with a new contractor.
// It joins the transaction of ctx, so both are stored or neither.
func (h *Handler) NewContractorProfile(ctx context.Context, contractorID uuid.UUID, raw json.RawMessage) error {
	var body profileBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return domain.ErrProfileInvalid.Wrap(err)
	}
	_, err := h.svc.UpsertProfile(ctx, contractorID, domain.ProfileFields(body))
	return err
}

func (h *Handler) getProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	p, err := h.svc.GetProfile(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapProfile(p))
}

func (h *Handler) putProfile(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	var req profileBody
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	p, err := h.svc.UpsertProfile(r.Context(), id, domain.ProfileFields(req))
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapProfile(p))
}

// --- Contracts ---

type contractBody struct {
	SeasonID     *uuid.UUID `json:"season_id"`
	ContractNo   string     `json:"contract_no"`
	Title        string     `json:"title"`
	Status       string     `json:"status"`
	StartsOn     string     `json:"starts_on"`
	EndsOn       string     `json:"ends_on"`
	ValueAmount  int64      `json:"value_amount"`
	Currency     string     `json:"currency"`
	ScopeSummary string     `json:"scope_summary"`
}

type contractResponse struct {
	ID           uuid.UUID  `json:"id"`
	ContractorID uuid.UUID  `json:"contractor_id"`
	SeasonID     *uuid.UUID `json:"season_id"`
	ContractNo   string     `json:"contract_no"`
	Title        string     `json:"title"`
	Status       string     `json:"status"`
	StartsOn     string     `json:"starts_on"`
	EndsOn       string     `json:"ends_on"`
	ValueAmount  int64      `json:"value_amount"`
	Currency     string     `json:"currency"`
	ScopeSummary string     `json:"scope_summary"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func (h *Handler) listContracts(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	rows, err := h.svc.ListContracts(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]contractResponse, 0, len(rows))
	for _, c := range rows {
		items = append(items, mapContract(c))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) createContract(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	cmd, err := decodeContract(w, r)
	if err != nil {
		return err
	}
	c, err := h.svc.CreateContract(r.Context(), id, cmd)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapContract(c))
}

func (h *Handler) updateContract(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	cid, err := parseID(r, "contractId", domain.ErrContractNotFound)
	if err != nil {
		return err
	}
	cmd, err := decodeContract(w, r)
	if err != nil {
		return err
	}
	c, err := h.svc.UpdateContract(r.Context(), id, cid, cmd)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapContract(c))
}

func (h *Handler) deleteContract(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	cid, err := parseID(r, "contractId", domain.ErrContractNotFound)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteContract(r.Context(), id, cid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func decodeContract(w http.ResponseWriter, r *http.Request) (app.ContractCommand, error) {
	var req contractBody
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return app.ContractCommand{}, err
	}
	startsOn, err := parseDate(req.StartsOn)
	if err != nil {
		return app.ContractCommand{}, domain.ErrContractInvalid.WithFields(map[string]string{"starts_on": "must be YYYY-MM-DD"})
	}
	endsOn, err := parseDate(req.EndsOn)
	if err != nil {
		return app.ContractCommand{}, domain.ErrContractInvalid.WithFields(map[string]string{"ends_on": "must be YYYY-MM-DD"})
	}
	cmd := app.ContractCommand{
		ContractNo: req.ContractNo, Title: req.Title, Status: req.Status,
		StartsOn: startsOn, EndsOn: endsOn, ValueAmount: req.ValueAmount,
		Currency: req.Currency, ScopeSummary: req.ScopeSummary,
	}
	if req.SeasonID != nil {
		cmd.SeasonID = *req.SeasonID
	}
	return cmd, nil
}

// --- Documents ---

type documentBody struct {
	Kind        string  `json:"kind"`
	Title       string  `json:"title"`
	ObjectKey   string  `json:"object_key"`
	ContentType string  `json:"content_type"`
	ExpiresOn   *string `json:"expires_on"`
}

type documentResponse struct {
	ID           uuid.UUID `json:"id"`
	ContractorID uuid.UUID `json:"contractor_id"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	ObjectKey    string    `json:"object_key"`
	URL          string    `json:"url"`
	ContentType  string    `json:"content_type"`
	ExpiresOn    *string   `json:"expires_on"`
	UploadedBy   uuid.UUID `json:"uploaded_by"`
	CreatedAt    time.Time `json:"created_at"`
}

func (h *Handler) listDocuments(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	rows, err := h.svc.ListDocuments(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]documentResponse, 0, len(rows))
	for _, d := range rows {
		items = append(items, mapDocument(d))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) addDocument(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	var req documentBody
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	var exp *time.Time
	if req.ExpiresOn != nil && *req.ExpiresOn != "" {
		d, err := parseDate(*req.ExpiresOn)
		if err != nil {
			return domain.ErrDocumentInvalid.WithFields(map[string]string{"expires_on": "must be YYYY-MM-DD"})
		}
		exp = &d
	}
	doc, err := h.svc.AddDocument(r.Context(), id, app.AddDocumentCommand{
		Kind: req.Kind, Title: req.Title, ObjectKey: req.ObjectKey,
		ContentType: req.ContentType, ExpiresOn: exp,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapDocument(doc))
}

func (h *Handler) deleteDocument(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	docID, err := parseID(r, "docId", domain.ErrDocumentNotFound)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteDocument(r.Context(), id, docID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- Members ---

type memberBody struct {
	UserID uuid.UUID `json:"user_id"`
}

type memberResponse struct {
	UserID    uuid.UUID `json:"user_id"`
	FullName  string    `json:"full_name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
}

func (h *Handler) listMembers(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	rows, err := h.svc.ListMembers(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]memberResponse, 0, len(rows))
	for _, m := range rows {
		items = append(items, memberResponse{UserID: m.UserID, FullName: m.FullName, Email: m.Email, CreatedAt: m.CreatedAt})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	var req memberBody
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if err := h.svc.AddMember(r.Context(), id, req.UserID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	uid, err := parseID(r, "userId", domain.ErrMemberNotFound)
	if err != nil {
		return err
	}
	if err := h.svc.RemoveMember(r.Context(), id, uid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// --- Portfolio, KPI & Portal ---

func (h *Handler) portfolio(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	rows, err := h.svc.Portfolio(r.Context(), id)
	if err != nil {
		return err
	}
	type item struct {
		TentID         uuid.UUID `json:"tent_id"`
		CampID         uuid.UUID `json:"camp_id"`
		PlaceCode      string    `json:"place_code"`
		Component      string    `json:"component"`
		HandoverStatus string    `json:"handover_status"`
	}
	items := make([]item, 0, len(rows))
	for _, p := range rows {
		items = append(items, item{TentID: p.TentID, CampID: p.CampID, PlaceCode: p.PlaceCode, Component: p.Component, HandoverStatus: p.HandoverStatus})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) kpi(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r, "id", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	k, err := h.svc.KPI(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapKPI(k))
}

func (h *Handler) portalMe(w http.ResponseWriter, r *http.Request) error {
	rows, err := h.svc.PortalMe(r.Context())
	if err != nil {
		return err
	}
	type item struct {
		ContractorID   uuid.UUID       `json:"contractor_id"`
		ContractorName string          `json:"contractor_name"`
		Status         string          `json:"status"`
		Profile        profileResponse `json:"profile"`
		KPI            kpiResponse     `json:"kpi"`
	}
	items := make([]item, 0, len(rows))
	for _, s := range rows {
		items = append(items, item{
			ContractorID: s.ContractorID, ContractorName: s.ContractorName, Status: s.Status,
			Profile: mapProfile(s.Profile), KPI: mapKPI(s.KPI),
		})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) portalIssues(w http.ResponseWriter, r *http.Request) error {
	cid, err := parseID(r, "contractorId", domain.ErrContractorNotFound)
	if err != nil {
		return err
	}
	q := httpx.ParseQuery(r)
	status := q.OneOf("status", "open", "acknowledged", "in_progress", "blocked", "resolved", "closed", "rejected", "")
	limit := q.Limit(200)
	if err := q.Err(); err != nil {
		return err
	}
	rows, err := h.svc.PortalIssues(r.Context(), cid, status, limit)
	if err != nil {
		return err
	}
	type item struct {
		ID                uuid.UUID  `json:"id"`
		Title             string     `json:"title"`
		Status            string     `json:"status"`
		Severity          string     `json:"severity"`
		EffectiveSeverity string     `json:"effective_severity"`
		Category          string     `json:"category"`
		PlaceCode         string     `json:"place_code"`
		CreatedAt         time.Time  `json:"created_at"`
		ResolvedAt        *time.Time `json:"resolved_at"`
	}
	items := make([]item, 0, len(rows))
	for _, it := range rows {
		items = append(items, item{
			ID: it.ID, Title: it.Title, Status: it.Status, Severity: it.Severity,
			EffectiveSeverity: it.EffectiveSeverity, Category: it.Category,
			PlaceCode: it.PlaceCode, CreatedAt: it.CreatedAt, ResolvedAt: it.ResolvedAt,
		})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

// --- mappers ---

type kpiResponse struct {
	ContractorID         uuid.UUID `json:"contractor_id"`
	AssignedTents        int       `json:"assigned_tents"`
	AssignedComponents   int       `json:"assigned_components"`
	ActiveContracts      int       `json:"active_contracts"`
	ExpiringDocuments30d int       `json:"expiring_documents_30d"`
	TotalIssues          int       `json:"total_issues"`
	OpenIssues           int       `json:"open_issues"`
	ResolvedIssues       int       `json:"resolved_issues"`
	CriticalOpenIssues   int       `json:"critical_open_issues"`
	AvgResolutionHours   *float64  `json:"avg_resolution_hours"`
}

func mapKPI(k domain.KPI) kpiResponse {
	return kpiResponse{
		ContractorID: k.ContractorID, AssignedTents: k.AssignedTents, AssignedComponents: k.AssignedComponents,
		ActiveContracts: k.ActiveContracts, ExpiringDocuments30d: k.ExpiringDocuments30d,
		TotalIssues: k.TotalIssues, OpenIssues: k.OpenIssues, ResolvedIssues: k.ResolvedIssues,
		CriticalOpenIssues: k.CriticalOpenIssues, AvgResolutionHours: k.AvgResolutionHours,
	}
}

func mapProfile(p domain.Profile) profileResponse {
	return profileResponse{
		ContractorID: p.ContractorID, LegalName: p.LegalName, RegistrationNo: p.RegistrationNo,
		TaxID: p.TaxID, ContactName: p.ContactName, ContactEmail: p.ContactEmail,
		ContactPhone: p.ContactPhone, Address: p.Address, Notes: p.Notes,
		TradeGroup: p.TradeGroup, Work: p.Work, LicenceNo: p.LicenceNo, UpdatedAt: p.UpdatedAt,
	}
}

func mapContract(c *domain.Contract) contractResponse {
	var sid *uuid.UUID
	if c.SeasonID != uuid.Nil {
		v := c.SeasonID
		sid = &v
	}
	return contractResponse{
		ID: c.ID, ContractorID: c.ContractorID, SeasonID: sid, ContractNo: c.ContractNo,
		Title: c.Title, Status: c.Status, StartsOn: c.StartsOn.Format("2006-01-02"),
		EndsOn: c.EndsOn.Format("2006-01-02"), ValueAmount: c.ValueAmount, Currency: c.Currency,
		ScopeSummary: c.ScopeSummary, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func mapDocument(d *domain.Document) documentResponse {
	var exp *string
	if d.ExpiresOn != nil {
		s := d.ExpiresOn.Format("2006-01-02")
		exp = &s
	}
	return documentResponse{
		ID: d.ID, ContractorID: d.ContractorID, Kind: d.Kind, Title: d.Title,
		ObjectKey: d.ObjectKey, URL: d.URL, ContentType: d.ContentType, ExpiresOn: exp,
		UploadedBy: d.UploadedBy, CreatedAt: d.CreatedAt,
	}
}

func parseID(r *http.Request, name string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}
