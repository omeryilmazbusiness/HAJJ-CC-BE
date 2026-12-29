package http

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Handler serves QMS issue routes.
type Handler struct {
	rsp    *httpx.Responder
	issues *app.Issues
}

func NewHandler(rsp *httpx.Responder, issues *app.Issues) *Handler {
	return &Handler{rsp: rsp, issues: issues}
}

func (h *Handler) Register(mux *http.ServeMux, authenticated ...httpx.Middleware) {
	auth := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), authenticated...))
	}
	guarded := func(perm authz.Permission) func(string, httpx.HandlerFunc) {
		return func(pattern string, fn httpx.HandlerFunc) {
			guards := append(append([]httpx.Middleware{}, authenticated...), httpx.RequirePermission(h.rsp, perm))
			mux.Handle(pattern, httpx.Chain(h.rsp.Handle(fn), guards...))
		}
	}
	create := guarded(authz.QMSIssueCreate)
	manage := guarded(authz.QMSIssueManage)

	create("POST /api/v1/qms/issues", h.create)
	auth("GET /api/v1/qms/issues", h.list)
	auth("GET /api/v1/qms/issues/inbox", h.inbox)
	auth("GET /api/v1/qms/issues/{id}", h.get)
	manage("POST /api/v1/qms/issues/{id}/acknowledge", h.acknowledge)
	manage("POST /api/v1/qms/issues/{id}/start", h.start)
	manage("POST /api/v1/qms/issues/{id}/resolve", h.resolve)
	manage("POST /api/v1/qms/issues/{id}/close", h.close)
	manage("POST /api/v1/qms/issues/{id}/reject", h.reject)
	manage("POST /api/v1/qms/issues/{id}/classification", h.classify)
	auth("GET /api/v1/qms/issues/{id}/classifications", h.classifications)
}

type createRequest struct {
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Severity    string      `json:"severity"`
	ScopeKind   string      `json:"scope_kind"`
	ScopeID     uuid.UUID   `json:"scope_id"`
	AssetID     *uuid.UUID  `json:"asset_id"`
	Photos      []photoBody `json:"photos"`
}

type photoBody struct {
	ObjectKey   string `json:"object_key"`
	ContentType string `json:"content_type"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var req createRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	cmd := app.CreateCommand{
		Title: req.Title, Description: req.Description, Severity: req.Severity,
		ScopeKind: scope.Kind(req.ScopeKind), ScopeID: req.ScopeID,
	}
	if req.AssetID != nil {
		cmd.AssetID = *req.AssetID
	}
	for _, p := range req.Photos {
		cmd.Photos = append(cmd.Photos, app.PhotoInput{ObjectKey: p.ObjectKey, ContentType: p.ContentType})
	}
	issue, err := h.issues.Create(r.Context(), cmd)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/qms/issues/"+issue.ID.String())
	return httpx.JSON(w, http.StatusCreated, mapIssue(issue))
}

// statusFilter and classificationFilter list the accepted query values.
func statusFilter(q *httpx.Query) string {
	return q.OneOf("status", domain.StatusPendingVerification, domain.StatusOpen, domain.StatusAcknowledged,
		domain.StatusInProgress, domain.StatusResolved, domain.StatusClosed, domain.StatusRejected, "")
}

func classificationFilter(q *httpx.Query) string {
	return q.OneOf("classification", domain.ClassNone, domain.ClassManual, domain.ClassReviewed, "")
}

func categoryFilter(q *httpx.Query) string {
	return q.OneOf("category", append(append([]string{}, domain.Categories...), "")...)
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	f := app.IssueFilter{
		Status:         statusFilter(q),
		Classification: classificationFilter(q),
		Category:       categoryFilter(q),
		After:          q.Cursor(), Limit: q.Limit(app.MaxPageSize),
	}
	if mine := q.Text("mine", 8); mine == "1" || mine == "true" {
		if p, ok := authz.From(r.Context()); ok {
			f.ReportedBy = p.UserID
		}
	}
	if err := q.Err(); err != nil {
		return err
	}
	rows, err := h.issues.List(r.Context(), f)
	if err != nil {
		return err
	}
	return writeList(w, rows)
}

func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	status, classification, category := statusFilter(q), classificationFilter(q), categoryFilter(q)
	after, limit := q.Cursor(), q.Limit(app.MaxPageSize)
	if err := q.Err(); err != nil {
		return err
	}
	rows, err := h.issues.Inbox(r.Context(), status, classification, category, after, limit)
	if err != nil {
		return err
	}
	return writeList(w, rows)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	issue, err := h.issues.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapIssue(issue))
}

func (h *Handler) acknowledge(w http.ResponseWriter, r *http.Request) error {
	return h.mutate(w, r, h.issues.Acknowledge)
}
func (h *Handler) start(w http.ResponseWriter, r *http.Request) error {
	return h.mutate(w, r, h.issues.Start)
}
func (h *Handler) resolve(w http.ResponseWriter, r *http.Request) error {
	return h.mutate(w, r, h.issues.Resolve)
}
func (h *Handler) close(w http.ResponseWriter, r *http.Request) error {
	return h.mutate(w, r, h.issues.Close)
}
func (h *Handler) reject(w http.ResponseWriter, r *http.Request) error {
	return h.mutate(w, r, h.issues.Reject)
}

func (h *Handler) mutate(w http.ResponseWriter, r *http.Request, fn func(context.Context, uuid.UUID) (*domain.Issue, error)) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	issue, err := fn(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapIssue(issue))
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrIssueNotFound
	}
	return id, nil
}

func writeList(w http.ResponseWriter, rows []*domain.Issue) error {
	items := make([]issueResponse, 0, len(rows))
	for _, iss := range rows {
		items = append(items, mapIssue(iss))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}

type issueResponse struct {
	ID                  uuid.UUID            `json:"id"`
	Title               string               `json:"title"`
	TitleAR             string               `json:"title_ar"`
	Item                string               `json:"item"`
	Description         string               `json:"description"`
	Status              string               `json:"status"`
	Severity            string               `json:"severity"`
	EffectiveSeverity   string               `json:"effective_severity"`
	Category            string               `json:"category"`
	ClassificationState string               `json:"classification_state"`
	Source              string               `json:"source"`
	PlaceCode           string               `json:"place_code"`
	ScopeKind           string               `json:"scope_kind"`
	SectorID            *uuid.UUID           `json:"sector_id"`
	RegionID            *uuid.UUID           `json:"region_id"`
	CampID              *uuid.UUID           `json:"camp_id"`
	TentID              *uuid.UUID           `json:"tent_id"`
	AssetID             *uuid.UUID           `json:"asset_id"`
	ReportedBy          *uuid.UUID           `json:"reported_by"`
	QRLabelID           *uuid.UUID           `json:"qr_label_id"`
	Attachments         []attachmentResponse `json:"attachments"`
	Recipients          []recipientResponse  `json:"recipients"`
	CreatedAt           time.Time            `json:"created_at"`
	UpdatedAt           time.Time            `json:"updated_at"`
	AcknowledgedAt      *time.Time           `json:"acknowledged_at"`
	ResolvedAt          *time.Time           `json:"resolved_at"`
	ClosedAt            *time.Time           `json:"closed_at"`
}

type attachmentResponse struct {
	ID          uuid.UUID `json:"id"`
	ObjectKey   string    `json:"object_key"`
	ContentType string    `json:"content_type"`
	CreatedAt   time.Time `json:"created_at"`
}

type recipientResponse struct {
	UserID uuid.UUID `json:"user_id"`
	Kind   string    `json:"kind"`
}

func mapIssue(iss *domain.Issue) issueResponse {
	source := iss.Source
	if source == "" {
		source = domain.SourceStaff
	}
	resp := issueResponse{
		ID: iss.ID, Title: iss.Title, TitleAR: iss.TitleAR, Item: iss.Item, Description: iss.Description,
		Status: iss.Status, Severity: iss.Severity, EffectiveSeverity: iss.EffectiveSeverity(),
		Category: iss.Category, ClassificationState: iss.Classification,
		Source: source, PlaceCode: iss.PlaceCode,
		ScopeKind: string(iss.Path.Kind()), ReportedBy: ptr(iss.ReportedBy), QRLabelID: ptr(iss.QRLabelID),
		SectorID: ptr(iss.Path.SectorID), RegionID: ptr(iss.Path.RegionID),
		CampID: ptr(iss.Path.CampID), TentID: ptr(iss.Path.TentID), AssetID: ptr(iss.AssetID),
		CreatedAt: iss.CreatedAt, UpdatedAt: iss.UpdatedAt,
		AcknowledgedAt: iss.AcknowledgedAt, ResolvedAt: iss.ResolvedAt, ClosedAt: iss.ClosedAt,
		Attachments: make([]attachmentResponse, 0, len(iss.Attachments)),
		Recipients:  make([]recipientResponse, 0, len(iss.Recipients)),
	}
	for _, a := range iss.Attachments {
		resp.Attachments = append(resp.Attachments, attachmentResponse{
			ID: a.ID, ObjectKey: a.ObjectKey, ContentType: a.ContentType, CreatedAt: a.CreatedAt,
		})
	}
	for _, r := range iss.Recipients {
		resp.Recipients = append(resp.Recipients, recipientResponse{UserID: r.UserID, Kind: r.Kind})
	}
	return resp
}

func ptr(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
