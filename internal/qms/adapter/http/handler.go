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
	manage("POST /api/v1/qms/issues/screen", h.screen)
	manage("POST /api/v1/qms/issues/{id}/acknowledge", h.acknowledge)
	manage("POST /api/v1/qms/issues/{id}/start", h.start)
	manage("POST /api/v1/qms/issues/{id}/submit", h.review(h.issues.Submit))
	manage("POST /api/v1/qms/issues/{id}/approve", h.review(h.issues.Approve))
	manage("POST /api/v1/qms/issues/{id}/return", h.review(h.issues.Return))
	manage("POST /api/v1/qms/issues/{id}/block", h.review(h.issues.Block))
	manage("POST /api/v1/qms/issues/{id}/reject", h.reject)
	manage("POST /api/v1/qms/issues/{id}/classification", h.classify)
	auth("GET /api/v1/qms/issues/{id}/classifications", h.classifications)
}

type createRequest struct {
	ID          *uuid.UUID  `json:"id"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Severity    string      `json:"severity"`
	Item        string      `json:"item"`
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
		Title: req.Title, Description: req.Description, Severity: req.Severity, Item: req.Item,
		ScopeKind: scope.Kind(req.ScopeKind), ScopeID: req.ScopeID,
	}
	if req.ID != nil {
		cmd.ID = *req.ID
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
		domain.StatusInProgress, domain.StatusBlocked, domain.StatusResolved, domain.StatusClosed, domain.StatusRejected, domain.StatusSuspicious, "")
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
		ChangedSince:   q.Time("changed_since"),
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
	rows, next, err := h.issues.List(r.Context(), f)
	if err != nil {
		return err
	}
	return writeList(w, rows, next)
}

func (h *Handler) inbox(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	status, classification, category := statusFilter(q), classificationFilter(q), categoryFilter(q)
	after, limit := q.Cursor(), q.Limit(app.MaxPageSize)
	if err := q.Err(); err != nil {
		return err
	}
	rows, next, err := h.issues.Inbox(r.Context(), status, classification, category, after, limit)
	if err != nil {
		return err
	}
	return writeList(w, rows, next)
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

type screenRequest struct {
	IDs    []uuid.UUID `json:"ids"`
	Accept bool        `json:"accept"`
}

// screen decides about suspicious reports, up to a page of them at once.
func (h *Handler) screen(w http.ResponseWriter, r *http.Request) error {
	var req screenRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	if len(req.IDs) == 0 || len(req.IDs) > app.MaxPageSize {
		return domain.ErrIssueInvalid.WithFields(map[string]string{"ids": "must be between 1 and 200 issues"})
	}
	done, err := h.issues.Screen(r.Context(), req.IDs, req.Accept)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"decided": done})
}

type reviewRequest struct {
	Note   string      `json:"note"`
	Photos []photoBody `json:"photos"`
}

func (h *Handler) review(fn func(context.Context, uuid.UUID, app.ReviewCommand) (*domain.Issue, error)) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req reviewRequest
		if err := httpx.DecodeJSON(w, r, &req); err != nil {
			return err
		}
		cmd := app.ReviewCommand{Note: req.Note}
		for _, p := range req.Photos {
			cmd.Photos = append(cmd.Photos, app.PhotoInput{ObjectKey: p.ObjectKey, ContentType: p.ContentType})
		}
		return h.mutate(w, r, func(ctx context.Context, id uuid.UUID) (*domain.Issue, error) { return fn(ctx, id, cmd) })
	}
}

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, domain.ErrIssueNotFound
	}
	return id, nil
}

func writeList(w http.ResponseWriter, rows []*domain.Issue, next uuid.UUID) error {
	items := make([]issueResponse, 0, len(rows))
	for _, iss := range rows {
		items = append(items, mapIssue(iss))
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": ptr(next)})
}

type contractorResponse struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Phone string    `json:"phone"`
}

type issueResponse struct {
	ID                  uuid.UUID            `json:"id"`
	Number              int64                `json:"number"`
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
	Reports             int                  `json:"reports"`
	PlaceCode           string               `json:"place_code"`
	ScopeKind           string               `json:"scope_kind"`
	SectorID            *uuid.UUID           `json:"sector_id"`
	RegionID            *uuid.UUID           `json:"region_id"`
	CampID              *uuid.UUID           `json:"camp_id"`
	TentID              *uuid.UUID           `json:"tent_id"`
	AssetID             *uuid.UUID           `json:"asset_id"`
	ReportedBy          *uuid.UUID           `json:"reported_by"`
	QRLabelID           *uuid.UUID           `json:"qr_label_id"`
	RegionName          string               `json:"region_name"`
	CountryCode         string               `json:"country_code"`
	CampName            string               `json:"camp_name"`
	TentNumber          *int                 `json:"tent_number"`
	HeldBy              string               `json:"held_by"`
	Contractor          *contractorResponse  `json:"contractor"`
	Log                 []logResponse        `json:"log"`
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
	URL         string    `json:"url"`
	Round       int       `json:"round"`
	CreatedAt   time.Time `json:"created_at"`
}

type logResponse struct {
	ID        uuid.UUID `json:"id"`
	Action    string    `json:"action"`
	ByID      uuid.UUID `json:"by_id"`
	ByName    string    `json:"by_name"`
	ByRole    string    `json:"by_role"`
	Round     int       `json:"round"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// roleAt names a level of the chain, for people who do not know the numbers.
func roleAt(level int) string {
	switch {
	case level <= 0:
		return ""
	case level <= domain.LevelGPM:
		return domain.RecipientGPM
	case level <= domain.LevelSectorGM:
		return domain.RecipientSectorGM
	case level <= domain.LevelRegionSupervisor:
		return domain.RecipientSupervisor
	}
	return domain.RecipientManager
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
		ID: iss.ID, Number: iss.Number, Title: iss.Title, TitleAR: iss.TitleAR, Item: iss.Item, Description: iss.Description,
		Status: iss.Status, Severity: iss.Severity, EffectiveSeverity: iss.EffectiveSeverity(),
		Category: iss.Category, ClassificationState: iss.Classification,
		Reports: max(iss.Reports, 1), Source: source, PlaceCode: iss.PlaceCode,
		ScopeKind: string(iss.Path.Kind()), ReportedBy: ptr(iss.ReportedBy), QRLabelID: ptr(iss.QRLabelID),
		SectorID: ptr(iss.Path.SectorID), RegionID: ptr(iss.Path.RegionID),
		CampID: ptr(iss.Path.CampID), TentID: ptr(iss.Path.TentID), AssetID: ptr(iss.AssetID),
		CreatedAt: iss.CreatedAt, UpdatedAt: iss.UpdatedAt,
		AcknowledgedAt: iss.AcknowledgedAt, ResolvedAt: iss.ResolvedAt, ClosedAt: iss.ClosedAt,
		RegionName: iss.RegionName, CountryCode: iss.CountryCode, CampName: iss.CampName, HeldBy: roleAt(iss.HeldBy),
		Log:         make([]logResponse, 0, len(iss.Log)),
		Attachments: make([]attachmentResponse, 0, len(iss.Attachments)),
		Recipients:  make([]recipientResponse, 0, len(iss.Recipients)),
	}
	if c := iss.Contractor; c != nil {
		resp.Contractor = &contractorResponse{ID: c.ID, Name: c.Name, Phone: c.Phone}
	}
	if iss.TentNumber > 0 {
		resp.TentNumber = &iss.TentNumber
	}
	for _, e := range iss.Log {
		resp.Log = append(resp.Log, logResponse{
			ID: e.ID, Action: e.Action, ByID: e.ActorID, ByName: e.ActorName, ByRole: roleAt(e.ActorLevel),
			Round: e.Round, Note: e.Note, CreatedAt: e.CreatedAt,
		})
	}
	for _, a := range iss.Attachments {
		resp.Attachments = append(resp.Attachments, attachmentResponse{
			ID: a.ID, ObjectKey: a.ObjectKey, ContentType: a.ContentType, URL: a.URL, Round: a.Round, CreatedAt: a.CreatedAt,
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
