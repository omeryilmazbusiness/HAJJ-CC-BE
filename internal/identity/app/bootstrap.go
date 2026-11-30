package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
)

// AddAdministratorCommand names the person who is to administer a tenant.
type AddAdministratorCommand struct {
	TenantID uuid.UUID
	FullName string
	Email    string
	Phone    string
}

// NewAdministrator is the created account. The temporary password exists
// only in this value: it is not stored and cannot be shown again.
type NewAdministrator struct {
	UserID            uuid.UUID
	TemporaryPassword string
}

type (
	bootstrapRoles interface {
		List(ctx context.Context) ([]*domain.Role, error)
		Insert(ctx context.Context, r *domain.Role) error
		// Assign gives a user a role, or returns nil if they already hold it
		// on the same scope.
		Assign(ctx context.Context, a domain.RoleAssignment) error
	}
	userInserter interface {
		// Insert stores a new user, or returns domain.ErrIdentifierTaken.
		Insert(ctx context.Context, u *domain.User) error
	}
)

// AddAdministrator creates an administrator account for a tenant, giving the
// tenant its default roles first if it has none.
//
// It is the control plane's way into a tenant: how a new company gets its
// first user, and how a company that lost every administrator gets one back.
// It is not reachable from the tenant plane.
type AddAdministrator struct {
	tx     Transactor
	users  userInserter
	roles  bootstrapRoles
	hasher PasswordHasher
	log    audit.Recorder
	now    func() time.Time
}

func NewAddAdministrator(tx Transactor, users userInserter, roles bootstrapRoles, hasher PasswordHasher,
	log audit.Recorder, now func() time.Time) *AddAdministrator {
	return &AddAdministrator{tx: tx, users: users, roles: roles, hasher: hasher, log: log, now: now}
}

// Execute joins the caller's transaction when there is one for the same
// tenant, so a tenant and its first administrator are created atomically.
func (uc *AddAdministrator) Execute(ctx context.Context, cmd AddAdministratorCommand) (NewAdministrator, error) {
	userID, err := newID()
	if err != nil {
		return NewAdministrator{}, err
	}
	password, err := newTemporaryPassword()
	if err != nil {
		return NewAdministrator{}, err
	}
	hash, err := uc.hasher.Hash(password)
	if err != nil {
		return NewAdministrator{}, fmt.Errorf("hash temporary password: %w", err)
	}
	now := uc.now()
	user, err := domain.NewUser(domain.NewUserParams{
		ID:           userID,
		TenantID:     cmd.TenantID,
		Email:        cmd.Email,
		Phone:        cmd.Phone,
		FullName:     cmd.FullName,
		PasswordHash: hash,
		Now:          now,
	})
	if err != nil {
		return NewAdministrator{}, underAdmin(err)
	}

	err = uc.tx.WithinTenantTx(ctx, cmd.TenantID, func(ctx context.Context) error {
		adminRole, err := uc.adminRole(ctx, cmd.TenantID, now)
		if err != nil {
			return err
		}
		if err := uc.users.Insert(ctx, user); err != nil {
			return err
		}
		assignmentID, err := newID()
		if err != nil {
			return err
		}
		err = uc.roles.Assign(ctx, domain.RoleAssignment{
			ID: assignmentID, TenantID: cmd.TenantID, UserID: userID, RoleID: adminRole.ID(), CreatedAt: now,
		})
		if err != nil {
			return err
		}
		s := user.Snapshot()
		err = uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.Platform(), Action: actionUserCreated,
			EntityType: entityUser, EntityID: userID,
			After: map[string]any{"email": s.Email, "phone": s.Phone, "full_name": s.FullName, "status": s.Status},
		})
		if err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.Platform(), Action: actionRoleAssigned,
			EntityType: entityUser, EntityID: userID,
			Details: map[string]any{"role_id": adminRole.ID(), "scope_id": nil},
		})
	})
	if err != nil {
		return NewAdministrator{}, underAdmin(err)
	}
	return NewAdministrator{UserID: userID, TemporaryPassword: password}, nil
}

// adminRole returns the tenant's administrator role, creating the default
// role set when the tenant has no roles at all.
func (uc *AddAdministrator) adminRole(ctx context.Context, tenantID uuid.UUID, now time.Time) (*domain.Role, error) {
	roles, err := uc.roles.List(ctx)
	if err != nil {
		return nil, err
	}
	if len(roles) == 0 {
		if roles, err = uc.seedDefaultRoles(ctx, tenantID, now); err != nil {
			return nil, err
		}
	}
	for _, role := range roles {
		if role.FullAccess() {
			return role, nil
		}
	}
	// Unreachable through the API: the administrator role cannot be deleted.
	return nil, errors.New("identity: tenant has roles but no administrator role")
}

func (uc *AddAdministrator) seedDefaultRoles(ctx context.Context, tenantID uuid.UUID, now time.Time) ([]*domain.Role, error) {
	var roles []*domain.Role
	var names []string
	for _, template := range domain.DefaultRoles() {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		role := domain.NewRoleFromTemplate(id, tenantID, template, now)
		if err := uc.roles.Insert(ctx, role); err != nil {
			return nil, err
		}
		roles = append(roles, role)
		names = append(names, template.Name)
	}
	err := uc.log.Record(ctx, audit.Entry{
		At: now, Actor: audit.Platform(), Action: actionDefaultRolesAdded,
		EntityType: entityRole, Details: map[string]any{"roles": names},
	})
	return roles, err
}

// underAdmin moves validation messages under the "admin" object of the
// request, where the control-plane client sent the fields.
func underAdmin(err error) error { return under("admin", err) }

// under prefixes the field names of an error that carries per-field
// messages, so that a client can tell which part of the request a message
// is about. Other errors pass through.
func under(prefix string, err error) error {
	e, ok := apperr.As(err)
	if !ok || len(e.Fields) == 0 {
		return err
	}
	fields := make(map[string]string, len(e.Fields))
	for name, message := range e.Fields {
		fields[prefix+"."+name] = message
	}
	return e.WithFields(fields)
}
