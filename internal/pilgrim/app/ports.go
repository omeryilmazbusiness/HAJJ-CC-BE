// Package app implements M11 Pilgrim Experience use cases: QR sofa sessions,
// multilingual camp/company guides, and pilgrim service requests.
package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/pilgrim/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

type QRInfo struct {
	LabelID   uuid.UUID
	TenantID  uuid.UUID
	Purpose   string
	Path      scope.Path
	TentID    uuid.UUID
	PlaceCode string
}

type QRResolver interface {
	ResolveQR(ctx context.Context, token string) (*QRInfo, error)
}

type SessionStore interface {
	InsertSession(ctx context.Context, s *domain.Session, tokenHash string, now time.Time) error
	ResolveSession(ctx context.Context, tokenHash string) (*domain.Session, error)
	TouchSession(ctx context.Context, sessionID uuid.UUID, now time.Time) error
}

type GuideStore interface {
	InsertGuide(ctx context.Context, g *domain.Guide) error
	UpdateGuide(ctx context.Context, g *domain.Guide) error
	FindGuide(ctx context.Context, id uuid.UUID) (*domain.Guide, error)
	DeleteGuide(ctx context.Context, id uuid.UUID) error
	ListGuides(ctx context.Context, campID *uuid.UUID, locale string, activeOnly bool) ([]*domain.Guide, error)
}

type RequestStore interface {
	InsertRequest(ctx context.Context, r *domain.Request) error
	UpdateRequest(ctx context.Context, r *domain.Request) error
	FindRequest(ctx context.Context, id uuid.UUID) (*domain.Request, error)
	ListRequestsBySession(ctx context.Context, sessionID uuid.UUID) ([]*domain.Request, error)
	ListRequests(ctx context.Context, status string, limit int) ([]*domain.Request, error)
}

type OutboxWriter interface {
	Insert(ctx context.Context, tenantID uuid.UUID, topic string, payload map[string]any, at time.Time) error
}
