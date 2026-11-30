// Package app holds the tenancy use cases. Each use case is its own type and
// declares only the ports it needs, so adapters stay swappable and tests need
// no more than a small fake.
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

// ProvisionTenantCommand is the input for onboarding a customer company.
type ProvisionTenantCommand struct {
	Slug     string
	Name     string
	Locale   string
	Timezone string
}

type tenantInserter interface {
	// Insert stores a new tenant, or returns domain.ErrSlugTaken.
	Insert(ctx context.Context, t *domain.Tenant) error
}

// ProvisionTenant onboards a new customer company.
type ProvisionTenant struct {
	tenants tenantInserter
	now     func() time.Time
}

func NewProvisionTenant(tenants tenantInserter, now func() time.Time) *ProvisionTenant {
	return &ProvisionTenant{tenants: tenants, now: now}
}

func (uc *ProvisionTenant) Execute(ctx context.Context, cmd ProvisionTenantCommand) (*domain.Tenant, error) {
	// UUIDv7 ids are time-ordered: they index well and give keyset pagination
	// a natural, stable order.
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generate tenant id: %w", err)
	}
	tenant, err := domain.NewTenant(domain.NewTenantParams{
		ID:       id,
		Slug:     cmd.Slug,
		Name:     cmd.Name,
		Locale:   cmd.Locale,
		Timezone: cmd.Timezone,
		Now:      uc.now(),
	})
	if err != nil {
		return nil, err
	}
	if err := uc.tenants.Insert(ctx, tenant); err != nil {
		return nil, err
	}
	return tenant, nil
}
