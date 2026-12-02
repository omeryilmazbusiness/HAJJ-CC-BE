// Package app implements M10 Announcements use cases: drafting, scope/direct
// targeting, publishing, recipient feeds and read-acknowledgement tracking.
package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/announcement/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type ListFilter struct {
	Status   string
	Priority string
	Limit    int
}

type AnnouncementStore interface {
	Insert(ctx context.Context, a *domain.Announcement) error
	Update(ctx context.Context, a *domain.Announcement) error
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Announcement, error)
	List(ctx context.Context, f ListFilter) ([]*domain.Announcement, error)
}

type RecipientStore interface {
	AddRecipients(ctx context.Context, tenantID, announcementID uuid.UUID, userIDs []uuid.UUID) error
	ListRecipients(ctx context.Context, announcementID uuid.UUID) ([]domain.Recipient, error)
	Summary(ctx context.Context, announcementID uuid.UUID) (domain.ReceiptSummary, error)
	IsRecipient(ctx context.Context, announcementID, userID uuid.UUID) (bool, error)
	Acknowledge(ctx context.Context, announcementID, userID uuid.UUID, at time.Time) (bool, *time.Time, error)
	FeedForUser(ctx context.Context, userID uuid.UUID, onlyUnread bool, limit int) ([]domain.FeedItem, error)
}

type AudienceResolver interface {
	ResolveScopeUsers(ctx context.Context, scopeKind string, path scope.Path) ([]uuid.UUID, error)
	FilterExistingUsers(ctx context.Context, userIDs []uuid.UUID) ([]uuid.UUID, error)
}

type OutboxWriter interface {
	Insert(ctx context.Context, tenantID uuid.UUID, topic string, payload map[string]any, at time.Time) error
}
