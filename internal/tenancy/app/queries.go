package app

import (
	"context"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

type tenantReader interface {
	// FindByID returns the tenant, or domain.ErrNotFound.
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error)
	// List returns up to limit tenants with an id greater than after, in id
	// order. uuid.Nil starts from the beginning.
	List(ctx context.Context, after uuid.UUID, limit int) ([]*domain.Tenant, error)
}

// ListTenantsQuery selects one page of tenants.
type ListTenantsQuery struct {
	// After is the cursor returned by the previous page; uuid.Nil for the first.
	After uuid.UUID
	// Limit is clamped to 1..MaxPageSize; zero means DefaultPageSize.
	Limit int
}

// TenantPage is one page of tenants in creation order.
type TenantPage struct {
	Items []*domain.Tenant
	// Next is the cursor for the following page, or uuid.Nil on the last page.
	Next uuid.UUID
}

// TenantQueries is the read side of the control plane.
type TenantQueries struct {
	tenants tenantReader
}

func NewTenantQueries(tenants tenantReader) *TenantQueries {
	return &TenantQueries{tenants: tenants}
}

func (q *TenantQueries) Get(ctx context.Context, id uuid.UUID) (*domain.Tenant, error) {
	return q.tenants.FindByID(ctx, id)
}

func (q *TenantQueries) List(ctx context.Context, in ListTenantsQuery) (TenantPage, error) {
	limit := in.Limit
	switch {
	case limit <= 0:
		limit = DefaultPageSize
	case limit > MaxPageSize:
		limit = MaxPageSize
	}
	// One extra row tells us whether another page exists without a COUNT.
	tenants, err := q.tenants.List(ctx, in.After, limit+1)
	if err != nil {
		return TenantPage{}, err
	}
	page := TenantPage{Items: tenants}
	if len(tenants) > limit {
		page.Items = tenants[:limit]
		page.Next = tenants[limit-1].ID()
	}
	return page, nil
}
