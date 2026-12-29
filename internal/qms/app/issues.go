// Package app holds QMS issue use cases.
package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type IssueStore interface {
	Insert(ctx context.Context, issue *domain.Issue) error
	Update(ctx context.Context, issue *domain.Issue) error
	Delete(ctx context.Context, id uuid.UUID) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Issue, error)
	List(ctx context.Context, f IssueFilter) ([]*domain.Issue, error)
}

type PlaceLocator interface {
	Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error)
	PlaceCode(ctx context.Context, path scope.Path) (string, error)
}

// StaffRouter finds camp managers and region supervisors for a place.
type StaffRouter interface {
	// ListCampManagers returns active users holding camp-scoped manager roles on campID.
	ListCampManagers(ctx context.Context, campID uuid.UUID) ([]uuid.UUID, error)
	// ListRegionSupervisors returns active users holding region-scoped supervisor roles on regionID.
	ListRegionSupervisors(ctx context.Context, regionID uuid.UUID) ([]uuid.UUID, error)
}

type ObjectGuard interface {
	EnsureUploaded(ctx context.Context, tenantID uuid.UUID, objectKey string) error
}

type OutboxWriter interface {
	Insert(ctx context.Context, tenantID uuid.UUID, eventType string, payload map[string]any, at time.Time) error
}

type IssueFilter struct {
	Visible        scope.Set
	Status         string
	Classification string    // classification state, e.g. manual
	Category       string    // triage category, e.g. hvac
	InboxFor       uuid.UUID // recipient inbox
	ReportedBy     uuid.UUID
	CampID         uuid.UUID
	After          uuid.UUID
	Limit          int
}

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
	entityIssue     = "qms_issue"
)

// Issues is the QMS issue application service.
type Issues struct {
	tx          Transactor
	store       IssueStore
	places      PlaceLocator
	staff       StaffRouter
	objects     ObjectGuard
	outbox      OutboxWriter
	log         audit.Recorder
	now         func() time.Time
	newID       func() (uuid.UUID, error)
	history     ClassificationLog
	ready       ReadyIssueStore
	scan        ScanSite
	kv          OneTimeStore
	bots        BotGuard
	tempUploads PublicTempUploader
	sessionCfg  SessionConfig
}

func NewIssues(
	tx Transactor, store IssueStore, places PlaceLocator, staff StaffRouter,
	objects ObjectGuard, outbox OutboxWriter, log audit.Recorder, now func() time.Time,
) *Issues {
	if now == nil {
		now = time.Now
	}
	return &Issues{
		tx: tx, store: store, places: places, staff: staff, objects: objects,
		outbox: outbox, log: log, now: now, newID: uuid.NewV7,
	}
}

// CreateCommand opens a new QMS issue with photo evidence.
type CreateCommand struct {
	Title       string
	Description string
	Severity    string
	ScopeKind   scope.Kind
	ScopeID     uuid.UUID
	AssetID     uuid.UUID
	Photos      []PhotoInput
}

type PhotoInput struct {
	ObjectKey   string
	ContentType string
}

func (s *Issues) Create(ctx context.Context, cmd CreateCommand) (*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueCreate) {
		return nil, apperr.Forbidden("forbidden", "Missing permission qms.issue.create.")
	}
	if cmd.ScopeKind == "" || cmd.ScopeID == uuid.Nil {
		return nil, domain.ErrIssueInvalid.WithFields(map[string]string{
			"scope_kind": "required", "scope_id": "required",
		})
	}
	id, err := s.newID()
	if err != nil {
		return nil, err
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		path, err := s.places.Locate(ctx, cmd.ScopeKind, cmd.ScopeID)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QMSIssueCreate, path) {
			return scope.ErrOutOfScope
		}
		placeCode, err := s.places.PlaceCode(ctx, path)
		if err != nil {
			return err
		}
		photos := make([]domain.Attachment, 0, len(cmd.Photos))
		for _, p := range cmd.Photos {
			if s.objects != nil {
				if err := s.objects.EnsureUploaded(ctx, actor.TenantID, p.ObjectKey); err != nil {
					return err
				}
			}
			aid, err := s.newID()
			if err != nil {
				return err
			}
			photos = append(photos, domain.Attachment{
				ID: aid, ObjectKey: p.ObjectKey, ContentType: p.ContentType,
			})
		}
		recipients, err := s.routeRecipients(ctx, path)
		if err != nil {
			return err
		}
		issue, err = domain.CreateIssue(id, actor.TenantID, actor.UserID,
			cmd.Title, cmd.Description, cmd.Severity, path, placeCode, cmd.AssetID,
			photos, recipients, s.now())
		if err != nil {
			return err
		}
		issue.MarkClassificationManual()
		if err := s.store.Insert(ctx, issue); err != nil {
			return err
		}
		if s.outbox != nil {
			_ = s.outbox.Insert(ctx, actor.TenantID, domain.EventIssueOpened, map[string]any{
				"issue_id": issue.ID, "title": issue.Title, "severity": issue.Severity,
				"place_code": issue.PlaceCode, "reported_by": issue.ReportedBy,
				"recipient_ids": recipientIDs(recipients),
			}, s.now())
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: s.now(), Actor: audit.User(actor.UserID),
				Action: entityIssue + ".created", EntityType: entityIssue, EntityID: issue.ID,
				After: map[string]any{"status": issue.Status, "place_code": issue.PlaceCode},
			})
		}
		return nil
	})
	return issue, err
}

func (s *Issues) Get(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if err := s.ensureReadable(actor, iss); err != nil {
			return err
		}
		issue = iss
		return nil
	})
	return issue, err
}

func (s *Issues) List(ctx context.Context, f IssueFilter) ([]*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if f.Limit <= 0 {
		f.Limit = DefaultPageSize
	}
	if f.Limit > MaxPageSize {
		f.Limit = MaxPageSize
	}
	f.Visible = actor.ScopeFor(authz.QMSIssueReadSubtree)
	if f.Visible.Empty() {
		f.Visible = actor.ScopeFor(authz.QMSIssueManage)
	}
	// Reporters without manage/read still see their own via ReportedBy default.
	if f.Visible.Empty() && f.InboxFor == uuid.Nil && f.ReportedBy == uuid.Nil {
		f.ReportedBy = actor.UserID
	}
	var rows []*domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		rows, err = s.store.List(ctx, f)
		return err
	})
	return rows, err
}

func (s *Issues) Inbox(ctx context.Context, status, classification, category string, after uuid.UUID, limit int) ([]*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	return s.List(ctx, IssueFilter{
		InboxFor: actor.UserID, Status: status, Classification: classification, Category: category, After: after, Limit: limit,
	})
}

func (s *Issues) Acknowledge(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.transition(ctx, id, domain.EventIssueAcknowledged, (*domain.Issue).Acknowledge)
}

func (s *Issues) Start(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.transition(ctx, id, "", (*domain.Issue).Start)
}

func (s *Issues) Resolve(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.transition(ctx, id, domain.EventIssueResolved, (*domain.Issue).Resolve)
}

func (s *Issues) Close(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.transition(ctx, id, domain.EventIssueClosed, (*domain.Issue).Close)
}

func (s *Issues) Reject(ctx context.Context, id uuid.UUID) (*domain.Issue, error) {
	return s.transition(ctx, id, domain.EventIssueRejected, (*domain.Issue).Reject)
}

type transitionFn func(*domain.Issue, time.Time) error

func (s *Issues) transition(ctx context.Context, id uuid.UUID, event string, fn transitionFn) (*domain.Issue, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.QMSIssueManage) {
		return nil, apperr.Forbidden("forbidden", "Missing permission qms.issue.manage.")
	}
	var issue *domain.Issue
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		iss, err := s.store.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !actor.CanIn(authz.QMSIssueManage, iss.Path) && !isRecipient(actor.UserID, iss) {
			return scope.ErrOutOfScope
		}
		if err := fn(iss, s.now()); err != nil {
			return err
		}
		if err := s.store.Update(ctx, iss); err != nil {
			return err
		}
		if event != "" && s.outbox != nil {
			_ = s.outbox.Insert(ctx, actor.TenantID, event, map[string]any{
				"issue_id": iss.ID, "status": iss.Status, "by": actor.UserID,
			}, s.now())
		}
		issue = iss
		return nil
	})
	return issue, err
}

func (s *Issues) routeRecipients(ctx context.Context, path scope.Path) ([]domain.Recipient, error) {
	now := s.now().UTC()
	seen := map[uuid.UUID]string{}
	add := func(ids []uuid.UUID, kind string) {
		for _, id := range ids {
			if id == uuid.Nil {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = kind
		}
	}
	if path.CampID != uuid.Nil && s.staff != nil {
		ids, err := s.staff.ListCampManagers(ctx, path.CampID)
		if err != nil {
			return nil, err
		}
		add(ids, domain.RecipientManager)
	}
	if path.RegionID != uuid.Nil && s.staff != nil {
		ids, err := s.staff.ListRegionSupervisors(ctx, path.RegionID)
		if err != nil {
			return nil, err
		}
		add(ids, domain.RecipientSupervisor)
	}
	out := make([]domain.Recipient, 0, len(seen))
	for id, kind := range seen {
		out = append(out, domain.Recipient{UserID: id, Kind: kind, CreatedAt: now})
	}
	return out, nil
}

func (s *Issues) ensureReadable(actor authz.Principal, iss *domain.Issue) error {
	if iss.ReportedBy == actor.UserID {
		return nil
	}
	if isRecipient(actor.UserID, iss) {
		return nil
	}
	if actor.CanIn(authz.QMSIssueManage, iss.Path) || actor.CanIn(authz.QMSIssueReadSubtree, iss.Path) {
		return nil
	}
	return domain.ErrIssueNotFound
}

func isRecipient(userID uuid.UUID, iss *domain.Issue) bool {
	for _, r := range iss.Recipients {
		if r.UserID == userID {
			return true
		}
	}
	return false
}

func recipientIDs(rs []domain.Recipient) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.UserID)
	}
	return out
}

func caller(ctx context.Context) (authz.Principal, error) {
	p, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("invalid_token", "Authentication required.")
	}
	return p, nil
}
