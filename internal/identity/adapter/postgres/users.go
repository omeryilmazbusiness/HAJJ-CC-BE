// Package postgres stores users, sessions and roles in PostgreSQL. Every
// table is tenant-owned: the repositories work only inside a tenant-scoped
// transaction.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
)

const (
	userColumns = "id, tenant_id, email, phone, full_name, status, password_hash, must_change_password, " +
		"failed_login_count, locked_until, scope_version, password_changed_at, last_login_at, created_at, updated_at"
	userEmailConstraint = "users_tenant_email_key"
	userPhoneConstraint = "users_tenant_phone_key"
)

// UserRepository implements the identity ports on the users table.
type UserRepository struct {
	db *pg.DB
}

func NewUserRepository(db *pg.DB) *UserRepository { return &UserRepository{db: db} }

func (r *UserRepository) Insert(ctx context.Context, u *domain.User) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := u.Snapshot()
	_, err = q.Exec(ctx,
		"INSERT INTO users ("+userColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)",
		s.ID, s.TenantID, nullText(s.Email), nullText(s.Phone), s.FullName, string(s.Status), s.PasswordHash,
		s.MustChangePassword, s.FailedLogins, nullTime(s.LockedUntil), s.ScopeVersion,
		nullTime(s.PasswordChangedAt), nullTime(s.LastLoginAt), s.CreatedAt, s.UpdatedAt)
	if pg.IsUniqueViolation(err, userEmailConstraint) || pg.IsUniqueViolation(err, userPhoneConstraint) {
		return domain.ErrIdentifierTaken
	}
	if err != nil {
		return fmt.Errorf("insert user: %w", err)
	}
	return nil
}

func (r *UserRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	return r.findOne(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *UserRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	return r.findOne(ctx, "SELECT "+userColumns+" FROM users WHERE id = $1 FOR UPDATE", id)
}

// LockByIdentifier finds a user by e-mail address or phone number. The tenant
// is not part of the query: row-level security confines it to the tenant of
// the transaction.
func (r *UserRepository) LockByIdentifier(ctx context.Context, id domain.Identifier) (*domain.User, error) {
	if id.Email != "" {
		return r.findOne(ctx, "SELECT "+userColumns+" FROM users WHERE email = $1 FOR UPDATE", id.Email)
	}
	return r.findOne(ctx, "SELECT "+userColumns+" FROM users WHERE phone = $1 FOR UPDATE", id.Phone)
}

// Update persists the mutable attributes. The identifiers, the name and the
// scope version have their own operations.
func (r *UserRepository) Update(ctx context.Context, u *domain.User) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := u.Snapshot()
	tag, err := q.Exec(ctx, `
		UPDATE users SET status = $2, password_hash = $3, must_change_password = $4, failed_login_count = $5,
		       locked_until = $6, password_changed_at = $7, last_login_at = $8, updated_at = $9
		WHERE id = $1`,
		s.ID, string(s.Status), s.PasswordHash, s.MustChangePassword, s.FailedLogins,
		nullTime(s.LockedUntil), nullTime(s.PasswordChangedAt), nullTime(s.LastLoginAt), s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

// ListGrants returns the roles a user holds, most senior first.
func (r *UserRepository) ListGrants(ctx context.Context, userID uuid.UUID) ([]app.RoleGrant, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT r.id, r.name, r.level, r.scope_type, a.scope_id
		FROM role_assignments a
		JOIN roles r ON r.id = a.role_id
		WHERE a.user_id = $1
		ORDER BY r.level, r.name, a.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list role grants: %w", err)
	}
	grants, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.RoleGrant, error) {
		var (
			g       app.RoleGrant
			scope   string
			scopeID *uuid.UUID
		)
		if err := row.Scan(&g.RoleID, &g.RoleName, &g.Level, &scope, &scopeID); err != nil {
			return g, err
		}
		g.ScopeType = domain.ScopeType(scope)
		if scopeID != nil {
			g.ScopeID = *scopeID
		}
		return g, nil
	})
	if err != nil {
		return nil, fmt.Errorf("list role grants: %w", err)
	}
	return grants, nil
}

// LoadPrincipal answers, in one statement, everything authentication needs
// to know about a token's bearer.
func (r *UserRepository) LoadPrincipal(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) (app.PrincipalState, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return app.PrincipalState{}, err
	}
	var (
		state  app.PrincipalState
		status string
		level  *int
		perms  []string
	)
	err = q.QueryRow(ctx, `
		SELECT u.status, u.scope_version, u.must_change_password,
		       EXISTS (SELECT 1 FROM sessions s
		               WHERE s.id = $2 AND s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > $3),
		       (SELECT min(r.level) FROM role_assignments a JOIN roles r ON r.id = a.role_id WHERE a.user_id = u.id),
		       EXISTS (SELECT 1 FROM role_assignments a JOIN roles r ON r.id = a.role_id
		               WHERE a.user_id = u.id AND r.full_access),
		       ARRAY(SELECT DISTINCT p.permission
		             FROM role_assignments a JOIN role_permissions p ON p.role_id = a.role_id
		             WHERE a.user_id = u.id ORDER BY p.permission)
		FROM users u
		WHERE u.id = $1`, userID, sessionID, now).
		Scan(&status, &state.ScopeVersion, &state.MustChangePassword, &state.SessionActive, &level, &state.FullAccess, &perms)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.PrincipalState{}, domain.ErrUserNotFound
	}
	if err != nil {
		return app.PrincipalState{}, fmt.Errorf("load principal: %w", err)
	}
	state.Status = domain.UserStatus(status)
	state.Level = authz.Unranked
	if level != nil {
		state.Level = *level
	}
	for _, p := range perms {
		state.Permissions = append(state.Permissions, authz.Permission(p))
	}
	return state, nil
}

func (r *UserRepository) findOne(ctx context.Context, query string, arg any) (*domain.User, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var (
		s                                       domain.UserSnapshot
		status                                  string
		email, phone                            *string
		lockedUntil, passwordChangedAt, lastLog *time.Time
	)
	err = q.QueryRow(ctx, query, arg).Scan(&s.ID, &s.TenantID, &email, &phone, &s.FullName, &status, &s.PasswordHash,
		&s.MustChangePassword, &s.FailedLogins, &lockedUntil, &s.ScopeVersion, &passwordChangedAt, &lastLog,
		&s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user: %w", err)
	}
	s.Status = domain.UserStatus(status)
	s.Email, s.Phone = textOrEmpty(email), textOrEmpty(phone)
	s.LockedUntil, s.PasswordChangedAt, s.LastLoginAt = timeOrZero(lockedUntil), timeOrZero(passwordChangedAt), timeOrZero(lastLog)
	return domain.RehydrateUser(s), nil
}

// The domain uses "" and the zero time for "none"; the database uses NULL.

func nullText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func textOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func nullUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}
