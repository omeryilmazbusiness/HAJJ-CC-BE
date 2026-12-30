package app

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Deps struct {
	Tx            Transactor
	Announcements AnnouncementStore
	Recipients    RecipientStore
	Audience      AudienceResolver
	Outbox        OutboxWriter
	Log           audit.Recorder
	Now           func() time.Time
}

type Service struct {
	tx            Transactor
	announcements AnnouncementStore
	recipients    RecipientStore
	audience      AudienceResolver
	outbox        OutboxWriter
	log           audit.Recorder
	now           func() time.Time
}

func NewService(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{
		tx:            d.Tx,
		announcements: d.Announcements,
		recipients:    d.Recipients,
		audience:      d.Audience,
		outbox:        d.Outbox,
		log:           d.Log,
		now:           d.Now,
	}
}

type CreateCommand struct {
	// ID may come from the client, so that a second try after a lost answer does
	// not publish twice; uuid.Nil asks the server to make one.
	ID           uuid.UUID
	Title        string
	Body         string
	Priority     string
	ScopeKind    string
	Path         scope.Path
	RecipientIDs []uuid.UUID
	ExpiresAt    *time.Time
	Publish      bool
}

type UpdateCommand struct {
	Title     string
	Body      string
	Priority  string
	ExpiresAt *time.Time
}

type PublishCommand struct {
	RecipientIDs []uuid.UUID
}

type Detail struct {
	Announcement *domain.Announcement
	Summary      domain.ReceiptSummary
}

func (s *Service) Create(ctx context.Context, cmd CreateCommand) (*Detail, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	id := cmd.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	a, err := domain.New(id, actor.TenantID, actor.UserID, cmd.Title, cmd.Body, cmd.Priority, cmd.ScopeKind, cmd.Path, cmd.ExpiresAt, now)
	if err != nil {
		return nil, err
	}
	if !canPublishIn(actor, a.ScopeKind, a.Path) {
		return nil, domain.ErrScopeForbidden
	}

	var summary domain.ReceiptSummary
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.announcements.Insert(ctx, a); err != nil {
			return err
		}
		if cmd.Publish {
			n, err := s.publishInTx(ctx, actor, a, cmd.RecipientIDs, now)
			if err != nil {
				return err
			}
			summary = domain.ReceiptSummary{Total: n, Pending: n}
			return nil
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "announcement.created", EntityType: "announcement", EntityID: a.ID,
				After: map[string]any{"scope_kind": a.ScopeKind, "priority": a.Priority},
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Detail{Announcement: a, Summary: summary}, nil
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, cmd UpdateCommand) (*domain.Announcement, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var out *domain.Announcement
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !canPublishIn(actor, a.ScopeKind, a.Path) {
			return domain.ErrScopeForbidden
		}
		if err := a.Update(cmd.Title, cmd.Body, cmd.Priority, cmd.ExpiresAt, now); err != nil {
			return err
		}
		if err := s.announcements.Update(ctx, a); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "announcement.updated", EntityType: "announcement", EntityID: a.ID,
				After: map[string]any{"title": a.Title, "priority": a.Priority},
			})
		}
		out = a
		return nil
	})
	return out, err
}

func (s *Service) Publish(ctx context.Context, id uuid.UUID, cmd PublishCommand) (*Detail, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var out *domain.Announcement
	var summary domain.ReceiptSummary
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !canPublishIn(actor, a.ScopeKind, a.Path) {
			return domain.ErrScopeForbidden
		}
		n, err := s.publishInTx(ctx, actor, a, cmd.RecipientIDs, now)
		if err != nil {
			return err
		}
		out = a
		summary = domain.ReceiptSummary{Total: n, Pending: n}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &Detail{Announcement: out, Summary: summary}, nil
}

func (s *Service) Archive(ctx context.Context, id uuid.UUID) (*domain.Announcement, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var out *domain.Announcement
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !canPublishIn(actor, a.ScopeKind, a.Path) {
			return domain.ErrScopeForbidden
		}
		if err := a.Archive(now); err != nil {
			return err
		}
		if err := s.announcements.Update(ctx, a); err != nil {
			return err
		}
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "announcement.archived", EntityType: "announcement", EntityID: a.ID,
			})
		}
		out = a
		return nil
	})
	return out, err
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (*Detail, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var out *Detail
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !canPublishIn(actor, a.ScopeKind, a.Path) {
			ok, err := s.recipients.IsRecipient(ctx, a.ID, actor.UserID)
			if err != nil {
				return err
			}
			if !ok || a.Status == domain.StatusDraft {
				return domain.ErrNotRecipient
			}
		}
		sum, err := s.recipients.Summary(ctx, a.ID)
		if err != nil {
			return err
		}
		out = &Detail{Announcement: a, Summary: sum}
		return nil
	})
	return out, err
}

func (s *Service) List(ctx context.Context, f ListFilter) ([]*domain.Announcement, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if !actor.Can(authz.AnnouncementPublish) {
		return nil, domain.ErrScopeForbidden
	}
	if f.Status != "" && !domain.ValidStatus(strings.ToLower(f.Status)) {
		return nil, domain.ErrAnnouncementInvalid.WithFields(map[string]string{"status": "must be draft, published or archived"})
	}
	if f.Priority != "" && !domain.ValidPriority(strings.ToLower(f.Priority)) {
		return nil, domain.ErrAnnouncementInvalid.WithFields(map[string]string{"priority": "must be normal or urgent"})
	}
	f.Status = strings.ToLower(f.Status)
	f.Priority = strings.ToLower(f.Priority)
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	var out []*domain.Announcement
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		list, err := s.announcements.List(ctx, f)
		if err != nil {
			return err
		}
		// Only return announcements the caller is permitted to manage in scope.
		for _, a := range list {
			if canPublishIn(actor, a.ScopeKind, a.Path) {
				out = append(out, a)
			}
		}
		return nil
	})
	return out, err
}

func (s *Service) Recipients(ctx context.Context, id uuid.UUID) ([]domain.Recipient, domain.ReceiptSummary, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, domain.ReceiptSummary{}, err
	}
	var list []domain.Recipient
	var sum domain.ReceiptSummary
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if !canPublishIn(actor, a.ScopeKind, a.Path) {
			return domain.ErrScopeForbidden
		}
		list, err = s.recipients.ListRecipients(ctx, a.ID)
		if err != nil {
			return err
		}
		sum, err = s.recipients.Summary(ctx, a.ID)
		return err
	})
	return list, sum, err
}

func (s *Service) Feed(ctx context.Context, onlyUnread bool, limit int) ([]domain.FeedItem, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var items []domain.FeedItem
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		var err error
		items, err = s.recipients.FeedForUser(ctx, actor.UserID, onlyUnread, limit)
		return err
	})
	return items, err
}

func (s *Service) Acknowledge(ctx context.Context, id uuid.UUID) (*time.Time, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var ackAt *time.Time
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		a, err := s.announcements.FindByID(ctx, id)
		if err != nil {
			return err
		}
		if a.Status != domain.StatusPublished {
			return domain.ErrAnnouncementState
		}
		found, at, err := s.recipients.Acknowledge(ctx, a.ID, actor.UserID, now)
		if err != nil {
			return err
		}
		if !found {
			return domain.ErrNotRecipient
		}
		ackAt = at
		if s.log != nil {
			_ = s.log.Record(ctx, audit.Entry{
				At: now, Actor: audit.User(actor.UserID),
				Action: "announcement.acknowledged", EntityType: "announcement", EntityID: a.ID,
			})
		}
		return nil
	})
	return ackAt, err
}

func (s *Service) publishInTx(ctx context.Context, actor authz.Principal, a *domain.Announcement, extraRecipients []uuid.UUID, now time.Time) (int, error) {
	if err := a.Publish(now); err != nil {
		return 0, err
	}
	recipients, err := s.resolveRecipients(ctx, a.ScopeKind, a.Path, extraRecipients)
	if err != nil {
		return 0, err
	}
	if a.ScopeKind == domain.TargetDirect && len(recipients) == 0 {
		return 0, domain.ErrAnnouncementInvalid.WithFields(map[string]string{"recipient_ids": "at least one valid tenant user is required for direct announcements"})
	}
	if err := s.announcements.Update(ctx, a); err != nil {
		return 0, err
	}
	if len(recipients) > 0 {
		if err := s.recipients.AddRecipients(ctx, actor.TenantID, a.ID, recipients); err != nil {
			return 0, err
		}
	}
	if s.outbox != nil {
		_ = s.outbox.Insert(ctx, actor.TenantID, "announcement.published", map[string]any{
			"announcement_id": a.ID.String(),
			"priority":        a.Priority,
			"scope_kind":      a.ScopeKind,
			"recipient_count": len(recipients),
		}, now)
	}
	if s.log != nil {
		_ = s.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID),
			Action: "announcement.published", EntityType: "announcement", EntityID: a.ID,
			After: map[string]any{"recipient_count": len(recipients), "priority": a.Priority},
		})
	}
	return len(recipients), nil
}

func (s *Service) resolveRecipients(ctx context.Context, scopeKind string, path scope.Path, extra []uuid.UUID) ([]uuid.UUID, error) {
	seen := make(map[uuid.UUID]struct{})
	var merged []uuid.UUID
	add := func(ids []uuid.UUID) {
		for _, id := range ids {
			if id == uuid.Nil {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			merged = append(merged, id)
		}
	}
	if scopeKind != domain.TargetDirect {
		scoped, err := s.audience.ResolveScopeUsers(ctx, scopeKind, path)
		if err != nil {
			return nil, err
		}
		add(scoped)
	}
	if len(extra) > 0 {
		valid, err := s.audience.FilterExistingUsers(ctx, extra)
		if err != nil {
			return nil, err
		}
		add(valid)
	}
	return merged, nil
}

func caller(ctx context.Context) (authz.Principal, error) {
	p, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, apperr.Unauthenticated("unauthenticated", "Authentication required.")
	}
	return p, nil
}

func canPublishIn(actor authz.Principal, scopeKind string, path scope.Path) bool {
	if !actor.Can(authz.AnnouncementPublish) {
		return false
	}
	switch scopeKind {
	case domain.TargetDirect:
		return true
	case domain.TargetCompany:
		return actor.CanIn(authz.AnnouncementPublish, scope.Path{})
	default:
		return actor.CanIn(authz.AnnouncementPublish, path)
	}
}
