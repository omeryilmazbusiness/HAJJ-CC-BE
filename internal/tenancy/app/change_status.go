package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/tenancy/domain"
)

// StatusAction is a lifecycle command an operator can issue for a tenant.
type StatusAction string

const (
	ActionSuspend  StatusAction = "suspend"
	ActionActivate StatusAction = "activate"
	ActionArchive  StatusAction = "archive"
)

// Transactor runs fn atomically. Repositories called with the context passed
// to fn take part in the same transaction.
type Transactor interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type tenantStatusStore interface {
	// LockByID loads a tenant and holds it against concurrent changes until
	// the surrounding transaction ends.
	LockByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error)
	Update(ctx context.Context, t *domain.Tenant) error
}

// SlugInvalidator drops whatever is cached for a slug.
type SlugInvalidator interface {
	Invalidate(slug domain.Slug)
}

// ChangeTenantStatus suspends, re-activates or archives a tenant.
type ChangeTenantStatus struct {
	tx      Transactor
	tenants tenantStatusStore
	cache   SlugInvalidator
	now     func() time.Time
}

func NewChangeTenantStatus(tx Transactor, tenants tenantStatusStore, cache SlugInvalidator, now func() time.Time) *ChangeTenantStatus {
	return &ChangeTenantStatus{tx: tx, tenants: tenants, cache: cache, now: now}
}

func (uc *ChangeTenantStatus) Execute(ctx context.Context, id uuid.UUID, action StatusAction) (*domain.Tenant, error) {
	var tenant *domain.Tenant
	err := uc.tx.WithinTx(ctx, func(ctx context.Context) error {
		t, err := uc.tenants.LockByID(ctx, id)
		if err != nil {
			return err
		}
		switch action {
		case ActionSuspend:
			err = t.Suspend(uc.now())
		case ActionActivate:
			err = t.Activate(uc.now())
		case ActionArchive:
			err = t.Archive(uc.now())
		default:
			err = fmt.Errorf("tenancy: unknown status action %q", action)
		}
		if err != nil {
			return err
		}
		tenant = t
		return uc.tenants.Update(ctx, t)
	})
	if err != nil {
		return nil, err
	}
	// Only after commit: invalidating earlier would let a concurrent request
	// read the old row and cache it again. A lookup already in flight can
	// still do that; the cache TTL bounds how long it lasts.
	uc.cache.Invalidate(tenant.Slug())
	return tenant, nil
}
