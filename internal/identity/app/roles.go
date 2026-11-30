package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
)

type (
	roleReader interface {
		// FindByID returns the role, or domain.ErrRoleNotFound.
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Role, error)
		// List returns the tenant's roles, most senior first.
		List(ctx context.Context) ([]*domain.Role, error)
	}
	roleStore interface {
		// Insert stores a new role, or returns domain.ErrRoleNameTaken.
		Insert(ctx context.Context, r *domain.Role) error
		// LockByID loads the role and holds it against concurrent changes
		// until the transaction ends. It returns domain.ErrRoleNotFound.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Role, error)
		// Update persists the attributes and permissions, or returns
		// domain.ErrRoleNameTaken.
		Update(ctx context.Context, r *domain.Role) error
		Delete(ctx context.Context, id uuid.UUID) error
		// CountAssignments reports how many times the role is held.
		CountAssignments(ctx context.Context, roleID uuid.UUID) (int, error)
		// BumpScopeVersions invalidates the access tokens of everyone
		// holding the role.
		BumpScopeVersions(ctx context.Context, roleID uuid.UUID) error
	}
)

// RoleCommand is the input for creating a role.
type RoleCommand struct {
	domain.RoleAttributes
	Permissions []string
}

// roleAdmin is what the role-changing use cases share.
type roleAdmin struct {
	tx    Transactor
	roles roleStore
	log   audit.Recorder
	now   func() time.Time
}

// CreateRole defines a new role for the tenant.
type CreateRole struct{ roleAdmin }

func NewCreateRole(tx Transactor, roles roleStore, log audit.Recorder, now func() time.Time) *CreateRole {
	return &CreateRole{roleAdmin{tx: tx, roles: roles, log: log, now: now}}
}

func (uc *CreateRole) Execute(ctx context.Context, cmd RoleCommand) (*domain.Role, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	now := uc.now()
	role, err := domain.NewRole(id, actor.TenantID, cmd.RoleAttributes, cmd.Permissions, now)
	if err != nil {
		return nil, err
	}
	if err := role.EnsureManageableBy(actor); err != nil {
		return nil, err
	}
	if err := domain.EnsureGrantable(actor, role.Permissions()); err != nil {
		return nil, err
	}
	err = uc.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := uc.roles.Insert(ctx, role); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionRoleCreated,
			EntityType: entityRole, EntityID: role.ID(), After: roleRecord(role),
		})
	})
	if err != nil {
		return nil, err
	}
	return role, nil
}

// UpdateRole changes a role's name, description, level and scope type.
type UpdateRole struct{ roleAdmin }

func NewUpdateRole(tx Transactor, roles roleStore, log audit.Recorder, now func() time.Time) *UpdateRole {
	return &UpdateRole{roleAdmin{tx: tx, roles: roles, log: log, now: now}}
}

func (uc *UpdateRole) Execute(ctx context.Context, id uuid.UUID, attrs domain.RoleAttributes) (*domain.Role, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var role *domain.Role
	err = uc.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		now := uc.now()
		if role, err = uc.roles.LockByID(ctx, id); err != nil {
			return err
		}
		if err := role.EnsureManageableBy(actor); err != nil {
			return err
		}
		before := roleRecord(role)
		heldOn := role.ScopeType()
		if err := role.Update(attrs, now); err != nil {
			return err
		}
		// Checked again: a role must not be moved above its editor either.
		if err := role.EnsureManageableBy(actor); err != nil {
			return err
		}
		if role.ScopeType() != heldOn {
			// Existing assignments point at nodes of the old kind.
			if err := uc.ensureUnassigned(ctx, id); err != nil {
				return err
			}
		}
		if err := uc.roles.Update(ctx, role); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionRoleUpdated,
			EntityType: entityRole, EntityID: id, Before: before, After: roleRecord(role),
		})
	})
	if err != nil {
		return nil, err
	}
	return role, nil
}

// SetRolePermissions replaces the permissions a role grants.
type SetRolePermissions struct{ roleAdmin }

func NewSetRolePermissions(tx Transactor, roles roleStore, log audit.Recorder, now func() time.Time) *SetRolePermissions {
	return &SetRolePermissions{roleAdmin{tx: tx, roles: roles, log: log, now: now}}
}

func (uc *SetRolePermissions) Execute(ctx context.Context, id uuid.UUID, permissions []string) (*domain.Role, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var role *domain.Role
	err = uc.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		now := uc.now()
		if role, err = uc.roles.LockByID(ctx, id); err != nil {
			return err
		}
		if err := role.EnsureManageableBy(actor); err != nil {
			return err
		}
		before := roleRecord(role)
		added, removed, err := role.SetPermissions(permissions, now)
		if err != nil {
			return err
		}
		if len(added) == 0 && len(removed) == 0 {
			return nil
		}
		// Only what is being added needs to be held: an editor may keep,
		// and may take away, permissions they do not have themselves.
		if err := domain.EnsureGrantable(actor, added); err != nil {
			return err
		}
		if err := uc.roles.Update(ctx, role); err != nil {
			return err
		}
		if err := uc.roles.BumpScopeVersions(ctx, id); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: now, Actor: audit.User(actor.UserID), Action: actionRolePermsChanged,
			EntityType: entityRole, EntityID: id, Before: before, After: roleRecord(role),
			Details: map[string]any{"added": added, "removed": removed},
		})
	})
	if err != nil {
		return nil, err
	}
	return role, nil
}

// DeleteRole removes a role nobody holds.
type DeleteRole struct{ roleAdmin }

func NewDeleteRole(tx Transactor, roles roleStore, log audit.Recorder, now func() time.Time) *DeleteRole {
	return &DeleteRole{roleAdmin{tx: tx, roles: roles, log: log, now: now}}
}

func (uc *DeleteRole) Execute(ctx context.Context, id uuid.UUID) error {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return err
	}
	return uc.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		role, err := uc.roles.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := role.EnsureManageableBy(actor); err != nil {
			return err
		}
		// Without its administrator role a tenant could never be
		// administered again.
		if role.FullAccess() {
			return domain.ErrRoleProtected
		}
		if err := uc.ensureUnassigned(ctx, id); err != nil {
			return err
		}
		if err := uc.roles.Delete(ctx, id); err != nil {
			return err
		}
		return uc.log.Record(ctx, audit.Entry{
			At: uc.now(), Actor: audit.User(actor.UserID), Action: actionRoleDeleted,
			EntityType: entityRole, EntityID: id, Before: roleRecord(role),
		})
	})
}

func (a roleAdmin) ensureUnassigned(ctx context.Context, roleID uuid.UUID) error {
	held, err := a.roles.CountAssignments(ctx, roleID)
	if err != nil {
		return err
	}
	if held > 0 {
		return domain.ErrRoleInUse
	}
	return nil
}

// RoleQueries is the read side of role management.
type RoleQueries struct {
	tx    Transactor
	roles roleReader
}

func NewRoleQueries(tx Transactor, roles roleReader) *RoleQueries {
	return &RoleQueries{tx: tx, roles: roles}
}

func (q *RoleQueries) Get(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var role *domain.Role
	err = q.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		role, err = q.roles.FindByID(ctx, id)
		return err
	})
	return role, err
}

func (q *RoleQueries) List(ctx context.Context) ([]*domain.Role, error) {
	actor, err := currentPrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var roles []*domain.Role
	err = q.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		roles, err = q.roles.List(ctx)
		return err
	})
	return roles, err
}

// roleRecord is how a role appears in the audit log.
func roleRecord(r *domain.Role) map[string]any {
	s := r.Snapshot()
	record := map[string]any{
		"name":        s.Name,
		"description": s.Description,
		"level":       s.Level,
		"scope_type":  s.ScopeType,
		"full_access": s.FullAccess,
		"permissions": s.Permissions,
	}
	if s.Permissions == nil {
		record["permissions"] = []string{}
	}
	return record
}
