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

// AdminCommand names the person who is to administer a tenant. They need an
// e-mail address or a phone number to sign in with.
type AdminCommand struct {
	FullName string
	Email    string
	Phone    string
}

// AdminAccount is a created administrator. The temporary password is shown
// to the operator once, to hand over to the customer; it is stored nowhere.
type AdminAccount struct {
	UserID            uuid.UUID
	TemporaryPassword string
}

// AdminCreator creates an administrator account inside a tenant, together
// with whatever the tenant needs to have one (its default roles). Users are
// not this module's business: the port is implemented by the identity module
// and wired in the composition root.
type AdminCreator interface {
	CreateAdmin(ctx context.Context, tenantID uuid.UUID, admin AdminCommand) (AdminAccount, error)
}

// TenantTransactor runs fn atomically in a transaction scoped to one tenant.
// Unlike a plain transaction, it lets fn write that tenant's own rows.
type TenantTransactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

// ProvisionTenantCommand is the input for onboarding a customer company.
type ProvisionTenantCommand struct {
	Slug     string
	Name     string
	Locale   string
	Timezone string
	// Admin becomes the tenant's first user.
	Admin AdminCommand
}

// ProvisionedTenant is a new tenant and the account to sign in to it with.
type ProvisionedTenant struct {
	Tenant *domain.Tenant
	Admin  AdminAccount
}

type tenantInserter interface {
	// Insert stores a new tenant, or returns domain.ErrSlugTaken.
	Insert(ctx context.Context, t *domain.Tenant) error
}

// ProvisionTenant onboards a new customer company.
type ProvisionTenant struct {
	tx      TenantTransactor
	tenants tenantInserter
	admins  AdminCreator
	now     func() time.Time
}

func NewProvisionTenant(tx TenantTransactor, tenants tenantInserter, admins AdminCreator, now func() time.Time) *ProvisionTenant {
	return &ProvisionTenant{tx: tx, tenants: tenants, admins: admins, now: now}
}

// Execute creates the tenant and its first administrator together: a tenant
// nobody can sign in to would be of no use to the customer, and an operator
// would have to notice and repair it.
func (uc *ProvisionTenant) Execute(ctx context.Context, cmd ProvisionTenantCommand) (ProvisionedTenant, error) {
	// UUIDv7 ids are time-ordered: they index well and give keyset pagination
	// a natural, stable order.
	id, err := uuid.NewV7()
	if err != nil {
		return ProvisionedTenant{}, fmt.Errorf("generate tenant id: %w", err)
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
		return ProvisionedTenant{}, err
	}

	var admin AdminAccount
	// The transaction is scoped to the tenant being created, which is what
	// allows the administrator's rows to be written in it.
	err = uc.tx.WithinTenantTx(ctx, tenant.ID(), func(ctx context.Context) error {
		if err := uc.tenants.Insert(ctx, tenant); err != nil {
			return err
		}
		admin, err = uc.admins.CreateAdmin(ctx, tenant.ID(), cmd.Admin)
		return err
	})
	if err != nil {
		return ProvisionedTenant{}, err
	}
	return ProvisionedTenant{Tenant: tenant, Admin: admin}, nil
}

type tenantFinder interface {
	// FindByID returns the tenant, or domain.ErrNotFound.
	FindByID(ctx context.Context, id uuid.UUID) (*domain.Tenant, error)
}

// AddTenantAdmin gives an existing tenant another administrator. It is how an
// operator helps a customer whose administrators have all left or lost
// access.
type AddTenantAdmin struct {
	tx      TenantTransactor
	tenants tenantFinder
	admins  AdminCreator
}

func NewAddTenantAdmin(tx TenantTransactor, tenants tenantFinder, admins AdminCreator) *AddTenantAdmin {
	return &AddTenantAdmin{tx: tx, tenants: tenants, admins: admins}
}

func (uc *AddTenantAdmin) Execute(ctx context.Context, tenantID uuid.UUID, cmd AdminCommand) (AdminAccount, error) {
	tenant, err := uc.tenants.FindByID(ctx, tenantID)
	if err != nil {
		return AdminAccount{}, err
	}
	// A suspended tenant may still be prepared for its return; an archived
	// one is gone for good.
	if tenant.Status() == domain.StatusArchived {
		return AdminAccount{}, domain.ErrNotFound
	}
	var admin AdminAccount
	err = uc.tx.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error {
		admin, err = uc.admins.CreateAdmin(ctx, tenantID, cmd)
		return err
	})
	if err != nil {
		return AdminAccount{}, err
	}
	return admin, nil
}
