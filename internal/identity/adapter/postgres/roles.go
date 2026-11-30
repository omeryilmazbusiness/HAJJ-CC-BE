package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

const (
	// A role is always read together with its permissions.
	roleSelect = `
		SELECT r.id, r.tenant_id, r.name, r.description, r.level, r.scope_type, r.full_access, r.created_at, r.updated_at,
		       ARRAY(SELECT p.permission FROM role_permissions p WHERE p.role_id = r.id ORDER BY p.permission)
		FROM roles r`
	roleNameConstraint = "roles_tenant_name_key"
)

// RoleRepository implements the identity ports on the role tables.
type RoleRepository struct {
	db *pg.DB
}

func NewRoleRepository(db *pg.DB) *RoleRepository { return &RoleRepository{db: db} }

func (r *RoleRepository) Insert(ctx context.Context, role *domain.Role) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := role.Snapshot()
	_, err = q.Exec(ctx, `
		INSERT INTO roles (id, tenant_id, name, description, level, scope_type, full_access, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		s.ID, s.TenantID, s.Name, s.Description, s.Level, string(s.ScopeType), s.FullAccess, s.CreatedAt, s.UpdatedAt)
	if pg.IsUniqueViolation(err, roleNameConstraint) {
		return domain.ErrRoleNameTaken
	}
	if err != nil {
		return fmt.Errorf("insert role: %w", err)
	}
	return insertPermissions(ctx, q, s)
}

func (r *RoleRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	return r.findOne(ctx, roleSelect+" WHERE r.id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *RoleRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	return r.findOne(ctx, roleSelect+" WHERE r.id = $1 FOR UPDATE OF r", id)
}

// List returns the tenant's roles, most senior first.
func (r *RoleRepository) List(ctx context.Context) ([]*domain.Role, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, roleSelect+" ORDER BY r.level, lower(r.name)")
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	roles, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Role, error) {
		return scanRole(row)
	})
	if err != nil {
		return nil, fmt.Errorf("list roles: %w", err)
	}
	return roles, nil
}

// Update persists the attributes and replaces the permission set.
func (r *RoleRepository) Update(ctx context.Context, role *domain.Role) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := role.Snapshot()
	tag, err := q.Exec(ctx,
		"UPDATE roles SET name = $2, description = $3, level = $4, scope_type = $5, updated_at = $6 WHERE id = $1",
		s.ID, s.Name, s.Description, s.Level, string(s.ScopeType), s.UpdatedAt)
	if pg.IsUniqueViolation(err, roleNameConstraint) {
		return domain.ErrRoleNameTaken
	}
	if err != nil {
		return fmt.Errorf("update role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrRoleNotFound
	}
	if _, err := q.Exec(ctx, "DELETE FROM role_permissions WHERE role_id = $1", s.ID); err != nil {
		return fmt.Errorf("replace role permissions: %w", err)
	}
	return insertPermissions(ctx, q, s)
}

func (r *RoleRepository) Delete(ctx context.Context, id uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "DELETE FROM roles WHERE id = $1", id)
	if err != nil {
		return fmt.Errorf("delete role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrRoleNotFound
	}
	return nil
}

func (r *RoleRepository) CountAssignments(ctx context.Context, roleID uuid.UUID) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	var count int
	if err := q.QueryRow(ctx, "SELECT count(*) FROM role_assignments WHERE role_id = $1", roleID).Scan(&count); err != nil {
		return 0, fmt.Errorf("count role assignments: %w", err)
	}
	return count, nil
}

// BumpScopeVersions makes the access tokens of the role's holders stale, so
// their clients reload what they may do.
func (r *RoleRepository) BumpScopeVersions(ctx context.Context, roleID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		UPDATE users SET scope_version = scope_version + 1
		WHERE id IN (SELECT user_id FROM role_assignments WHERE role_id = $1)`, roleID)
	if err != nil {
		return fmt.Errorf("bump scope versions: %w", err)
	}
	return nil
}

// Assign is idempotent: holding the same role on the same scope twice means
// nothing more than holding it once.
func (r *RoleRepository) Assign(ctx context.Context, a domain.RoleAssignment) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `
		INSERT INTO role_assignments
		    (id, tenant_id, user_id, role_id, scope_id, sector_id, region_id, camp_id, tent_id, created_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT ON CONSTRAINT role_assignments_key DO NOTHING`,
		a.ID, a.TenantID, a.UserID, a.RoleID, nullUUID(a.ScopeID),
		nullUUID(a.Path.SectorID), nullUUID(a.Path.RegionID), nullUUID(a.Path.CampID), nullUUID(a.Path.TentID),
		a.CreatedAt, nullUUID(a.CreatedBy))
	if pg.IsForeignKeyViolation(err) {
		// The user and the role were just read under lock; what can have
		// gone is the node, deleted between its lookup and this insert.
		return domain.ErrScopeNotFound
	}
	if err != nil {
		return fmt.Errorf("assign role: %w", err)
	}
	return nil
}

func (r *RoleRepository) Unassign(ctx context.Context, assignmentID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "DELETE FROM role_assignments WHERE id = $1", assignmentID)
	if err != nil {
		return fmt.Errorf("unassign role: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrAssignmentNotFound
	}
	return nil
}

// LockAdministrators takes the row lock on the tenant's administrator role.
// Whoever is about to remove an administrator holds it while counting the
// ones that remain, so two removals cannot both see the other as remaining.
func (r *RoleRepository) LockAdministrators(ctx context.Context) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "SELECT id FROM roles WHERE full_access FOR UPDATE"); err != nil {
		return fmt.Errorf("lock administrator role: %w", err)
	}
	return nil
}

func (r *RoleRepository) CountActiveAdministrators(ctx context.Context, except uuid.UUID) (int, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return 0, err
	}
	var count int
	err = q.QueryRow(ctx, `
		SELECT count(DISTINCT u.id)
		FROM users u
		JOIN role_assignments a ON a.user_id = u.id
		JOIN roles r ON r.id = a.role_id
		WHERE r.full_access AND u.status <> 'disabled' AND u.id <> $1`, except).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count administrators: %w", err)
	}
	return count, nil
}

func (r *RoleRepository) findOne(ctx context.Context, query string, arg any) (*domain.Role, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	role, err := scanRole(q.QueryRow(ctx, query, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrRoleNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find role: %w", err)
	}
	return role, nil
}

func scanRole(row pgx.Row) (*domain.Role, error) {
	var (
		s     domain.RoleSnapshot
		scope string
		perms []string
	)
	if err := row.Scan(&s.ID, &s.TenantID, &s.Name, &s.Description, &s.Level, &scope, &s.FullAccess,
		&s.CreatedAt, &s.UpdatedAt, &perms); err != nil {
		return nil, err
	}
	s.ScopeType = domain.ScopeType(scope)
	for _, p := range perms {
		s.Permissions = append(s.Permissions, authz.Permission(p))
	}
	return domain.RehydrateRole(s), nil
}

func insertPermissions(ctx context.Context, q pg.Querier, s domain.RoleSnapshot) error {
	if len(s.Permissions) == 0 {
		return nil
	}
	codes := make([]string, len(s.Permissions))
	for i, p := range s.Permissions {
		codes[i] = string(p)
	}
	_, err := q.Exec(ctx,
		"INSERT INTO role_permissions (tenant_id, role_id, permission) SELECT $1, $2, unnest($3::text[])",
		s.TenantID, s.ID, codes)
	if err != nil {
		return fmt.Errorf("insert role permissions: %w", err)
	}
	return nil
}
