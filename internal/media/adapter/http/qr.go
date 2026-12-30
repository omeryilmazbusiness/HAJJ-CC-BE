package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

// QRHandler serves QR label and site-asset routes.
type QRHandler struct {
	rsp *httpx.Responder
	qr  *app.QRService
	// botCheckKey is the public key of the bot check; empty when it is off.
	botCheckKey string
}

// NewQRHandler wires QR HTTP adapters.
func NewQRHandler(rsp *httpx.Responder, qr *app.QRService) *QRHandler {
	return &QRHandler{rsp: rsp, qr: qr}
}

// WithBotCheck tells whoever scans a label which Turnstile widget to pass
// before reporting. Empty means that reports are not checked.
func (h *QRHandler) WithBotCheck(siteKey string) *QRHandler {
	h.botCheckKey = siteKey
	return h
}

// Register mounts authenticated QR routes. Resolve is registered separately
// without a tenant guard.
func (h *QRHandler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	auth := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	manage := func(pattern string, fn httpx.HandlerFunc) {
		guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, authz.QRManage, authz.TopologyManage))
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
	}

	manage("POST /api/v1/tents/{id}/qr/ensure", h.ensureTent)
	manage("POST /api/v1/camps/{id}/qr/ensure", h.ensureCamp)
	manage("POST /api/v1/qr/labels", h.issuePlace)
	manage("GET /api/v1/qr/labels", h.findLabels)
	manage("GET /api/v1/qr/codes", h.listCodes)
	manage("POST /api/v1/qr/labels/{id}/revoke", h.revoke)
	manage("POST /api/v1/tents/{id}/assets", h.createAsset)
	manage("POST /api/v1/tents/{id}/assets/import", h.importAssets)
	manage("POST /api/v1/tents/{id}/assets/remove", h.removeAssets)

	auth("GET /api/v1/tents/{id}/qr", h.listTentLabels)
	auth("GET /api/v1/tents/{id}/assets", h.listAssets)
	auth("GET /api/v1/qr/labels/{id}", h.getLabel)
}

// RegisterResolve mounts the public scan endpoint outside the tenant plane.
func (h *QRHandler) RegisterResolve(mux *http.ServeMux, middleware ...httpx.Middleware) {
	mux.Handle("GET /q/{token}", httpx.Chain(h.rsp.Handle(h.resolve), middleware...))
}

type codeResponse struct {
	Code string `json:"code"`
	On   string `json:"on"`
}

func (h *QRHandler) listCodes(w http.ResponseWriter, r *http.Request) error {
	codes, err := h.qr.ListCodes(r.Context())
	if err != nil {
		return err
	}
	items := make([]codeResponse, len(codes))
	for i, c := range codes {
		items[i] = codeResponse{Code: c.PlaceCode, On: c.CreatedAt.UTC().Format(time.DateOnly)}
	}
	return httpx.JSONCompact(w, r, map[string]any{"items": items})
}

func (h *QRHandler) findLabels(w http.ResponseWriter, r *http.Request) error {
	labels, err := h.qr.FindByCodes(r.Context(), r.URL.Query()["code"])
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapLabels(labels)})
}

func (h *QRHandler) ensureTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathUUID(r, "id", domain.ErrQRNotFound)
	if err != nil {
		return err
	}
	labels, err := h.qr.EnsureTentLabels(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapLabels(labels)})
}

func (h *QRHandler) ensureCamp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathUUID(r, "id", domain.ErrQRNotFound)
	if err != nil {
		return err
	}
	label, err := h.qr.EnsureCampLabel(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapLabel(label, ""))
}

func (h *QRHandler) issuePlace(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Purpose   string    `json:"purpose"`
		SubjectID uuid.UUID `json:"subject_id"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	label, err := h.qr.IssuePlaceLabel(r.Context(), req.Purpose, req.SubjectID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, mapLabel(label, ""))
}

func (h *QRHandler) revoke(w http.ResponseWriter, r *http.Request) error {
	id, err := pathUUID(r, "id", domain.ErrQRNotFound)
	if err != nil {
		return err
	}
	label, err := h.qr.RevokeLabel(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapLabel(label, ""))
}

func (h *QRHandler) createAsset(w http.ResponseWriter, r *http.Request) error {
	tentID, err := pathUUID(r, "id", domain.ErrAssetNotFound)
	if err != nil {
		return err
	}
	var req struct {
		Kind      string `json:"kind"`
		LocalCode string `json:"local_code"`
		Name      string `json:"name"`
		Notes     string `json:"notes"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	asset, label, err := h.qr.CreateAsset(r.Context(), tentID, req.Kind, req.LocalCode, req.Name, req.Notes)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/qr/labels/"+label.ID.String())
	return httpx.JSON(w, http.StatusCreated, map[string]any{
		"asset": mapAsset(asset),
		"label": mapLabel(label, ""),
	})
}

func (h *QRHandler) importAssets(w http.ResponseWriter, r *http.Request) error {
	tentID, err := pathUUID(r, "id", domain.ErrAssetNotFound)
	if err != nil {
		return err
	}
	var req struct {
		Assets []struct {
			Kind      string `json:"kind"`
			LocalCode string `json:"local_code"`
			Name      string `json:"name"`
			Notes     string `json:"notes"`
		} `json:"assets"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	rows := make([]domain.AssetInput, 0, len(req.Assets))
	for _, a := range req.Assets {
		rows = append(rows, domain.AssetInput(a))
	}
	made, err := h.qr.ImportAssets(r.Context(), tentID, rows)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]any{"created": len(made)})
}

func (h *QRHandler) removeAssets(w http.ResponseWriter, r *http.Request) error {
	tentID, err := pathUUID(r, "id", domain.ErrAssetNotFound)
	if err != nil {
		return err
	}
	var req struct {
		LocalCodes []string `json:"local_codes"`
	}
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	removed, err := h.qr.RemoveAssets(r.Context(), tentID, req.LocalCodes)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]int{"removed": removed})
}

func (h *QRHandler) listAssets(w http.ResponseWriter, r *http.Request) error {
	tentID, err := pathUUID(r, "id", domain.ErrAssetNotFound)
	if err != nil {
		return err
	}
	rows, err := h.qr.ListAssets(r.Context(), tentID)
	if err != nil {
		return err
	}
	items := make([]assetResponse, 0, len(rows))
	for _, a := range rows {
		items = append(items, mapAsset(a))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *QRHandler) listTentLabels(w http.ResponseWriter, r *http.Request) error {
	tentID, err := pathUUID(r, "id", domain.ErrQRNotFound)
	if err != nil {
		return err
	}
	rows, err := h.qr.ListTentLabels(r.Context(), tentID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": mapLabels(rows)})
}

func (h *QRHandler) getLabel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathUUID(r, "id", domain.ErrQRNotFound)
	if err != nil {
		return err
	}
	label, download, err := h.qr.GetLabel(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapLabel(label, download))
}

func (h *QRHandler) resolve(w http.ResponseWriter, r *http.Request) error {
	token := r.PathValue("token")
	out, err := h.qr.Resolve(r.Context(), token)
	if err != nil {
		return err
	}
	access := domain.AccessStatus(out.Label)
	available := access != domain.AccessRevoked && domain.AllowsPublicReport(out.Label)
	report := map[string]any{
		"available":        available,
		"access_status":    access,
		"requires_session": true,
	}
	if available {
		report["session_path"] = "/q/" + token + "/session"
		report["upload_path"] = "/q/" + token + "/upload-intent"
		report["submit_path"] = "/q/" + token + "/issues"
		if h.botCheckKey != "" {
			report["turnstile_site_key"] = h.botCheckKey
		}
		if access == domain.AccessStrict {
			report["requires_strict_code"] = true
		}
	}
	resp := map[string]any{
		"revoked":       out.Revoked,
		"access_status": access,
		"purpose":       out.Label.Purpose,
		"subject_kind":  out.Label.SubjectKind,
		"subject_id":    out.Label.SubjectID,
		"place_code":    out.Label.PlaceCode,
		"label_text":    out.Label.LabelText,
		"breadcrumb":    out.Breadcrumb,
		"tenant_id":     out.Label.TenantID,
		"sector_id":     nullUUID(out.Label.SectorID),
		"region_id":     nullUUID(out.Label.RegionID),
		"camp_id":       nullUUID(out.Label.CampID),
		"tent_id":       nullUUID(out.Label.TentID),
		"asset_id":      nullUUID(out.Label.AssetID),
		"report":        report,
	}
	if out.CampName != "" {
		resp["camp_name"] = out.CampName
	}
	if out.Things != nil {
		things := make([]map[string]any, len(out.Things))
		for i, t := range out.Things {
			things[i] = map[string]any{"code": t.Code, "count": t.Count}
		}
		resp["things"] = things
	}
	if out.Asset != nil {
		resp["asset"] = mapAsset(out.Asset)
	}
	return httpx.JSON(w, http.StatusOK, resp)
}

func pathUUID(r *http.Request, name string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

type labelResponse struct {
	ID          uuid.UUID  `json:"id"`
	Purpose     string     `json:"purpose"`
	SubjectKind string     `json:"subject_kind"`
	SubjectID   uuid.UUID  `json:"subject_id"`
	PlaceCode   string     `json:"place_code"`
	LabelText   string     `json:"label_text"`
	PayloadURL  string     `json:"payload_url"`
	ObjectKey   string     `json:"object_key"`
	DownloadURL string     `json:"download_url,omitempty"`
	SectorID    *uuid.UUID `json:"sector_id"`
	RegionID    *uuid.UUID `json:"region_id"`
	CampID      *uuid.UUID `json:"camp_id"`
	TentID      *uuid.UUID `json:"tent_id"`
	AssetID     *uuid.UUID `json:"asset_id"`
	CreatedAt   time.Time  `json:"created_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
}

type assetResponse struct {
	ID        uuid.UUID `json:"id"`
	TentID    uuid.UUID `json:"tent_id"`
	Kind      string    `json:"kind"`
	LocalCode string    `json:"local_code"`
	Name      string    `json:"name"`
	PlaceCode string    `json:"place_code"`
	Status    string    `json:"status"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func mapLabel(l *domain.QRLabel, download string) labelResponse {
	return labelResponse{
		ID: l.ID, Purpose: l.Purpose, SubjectKind: l.SubjectKind, SubjectID: l.SubjectID,
		PlaceCode: l.PlaceCode, LabelText: l.LabelText, PayloadURL: l.PayloadURL, ObjectKey: l.ObjectKey,
		DownloadURL: download,
		SectorID:    nullUUID(l.SectorID), RegionID: nullUUID(l.RegionID), CampID: nullUUID(l.CampID),
		TentID: nullUUID(l.TentID), AssetID: nullUUID(l.AssetID),
		CreatedAt: l.CreatedAt, RevokedAt: l.RevokedAt,
	}
}

func mapLabels(rows []*domain.QRLabel) []labelResponse {
	out := make([]labelResponse, 0, len(rows))
	for _, l := range rows {
		out = append(out, mapLabel(l, ""))
	}
	return out
}

func mapAsset(a *domain.SiteAsset) assetResponse {
	return assetResponse{
		ID: a.ID, TentID: a.TentID, Kind: a.Kind, LocalCode: a.LocalCode, Name: a.Name,
		PlaceCode: a.PlaceCode, Status: a.Status, Notes: a.Notes,
		CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

func nullUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
