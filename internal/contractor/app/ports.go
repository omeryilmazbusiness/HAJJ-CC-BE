// Package app implements M9 Contractor Profiles use cases: profile, contracts,
// compliance documents, portfolio, KPIs and the contractor portal.
package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/contractor/domain"
)

type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

// ContractorInfo is the thin directory record owned by topology.
type ContractorInfo struct {
	ID     uuid.UUID
	Name   string
	Status string
}

type ContractorReader interface {
	FindContractor(ctx context.Context, id uuid.UUID) (*ContractorInfo, error)
}

type ProfileStore interface {
	Load(ctx context.Context, contractorID uuid.UUID) (domain.Profile, bool, error)
	Save(ctx context.Context, p domain.Profile) error
}

type ContractStore interface {
	Insert(ctx context.Context, c *domain.Contract) error
	Update(ctx context.Context, c *domain.Contract) error
	FindByID(ctx context.Context, contractorID, id uuid.UUID) (*domain.Contract, error)
	List(ctx context.Context, contractorID uuid.UUID) ([]*domain.Contract, error)
	Delete(ctx context.Context, contractorID, id uuid.UUID) error
}

type DocumentStore interface {
	Insert(ctx context.Context, d *domain.Document) error
	List(ctx context.Context, contractorID uuid.UUID) ([]*domain.Document, error)
	Delete(ctx context.Context, contractorID, id uuid.UUID) error
}

type MemberStore interface {
	Add(ctx context.Context, tenantID, contractorID, userID uuid.UUID, at time.Time) error
	Remove(ctx context.Context, contractorID, userID uuid.UUID) error
	ListByContractor(ctx context.Context, contractorID uuid.UUID) ([]domain.Member, error)
	ListContractorsForUser(ctx context.Context, userID uuid.UUID) ([]ContractorInfo, error)
	IsMember(ctx context.Context, contractorID, userID uuid.UUID) (bool, error)
}

type AnalyticsReader interface {
	Portfolio(ctx context.Context, contractorID uuid.UUID) ([]domain.PortfolioItem, error)
	KPI(ctx context.Context, contractorID uuid.UUID, now time.Time) (domain.KPI, error)
	Overview(ctx context.Context, now time.Time) ([]domain.Overview, error)
	Scope(ctx context.Context, contractorID uuid.UUID) (domain.Scope, error)
	CampParts(ctx context.Context, campID uuid.UUID) ([]domain.CampPart, error)
	PortalIssues(ctx context.Context, contractorID uuid.UUID, status string, limit int) ([]domain.PortalIssue, error)
}

// ObjectGuard verifies that an uploaded document exists in the tenant's bucket.
type ObjectGuard interface {
	EnsureUploaded(ctx context.Context, tenantID uuid.UUID, objectKey string) error
}
