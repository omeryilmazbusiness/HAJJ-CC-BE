// Package postgres stores users, sessions and roles in PostgreSQL. Every
// table is tenant-owned: the repositories work only inside a tenant-scoped
// transaction.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

const (
	userColumns = "id, tenant_id, email, phone, full_name, status, password_hash, must_change_password, " +
		"failed_login_count, locked_until, scope_version, password_changed_at, last_login_at, created_at, updated_at, photo_key"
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
		"INSERT INTO users ("+userColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)",
		s.ID, s.TenantID, nullText(s.Email), nullText(s.Phone), s.FullName, string(s.Status), s.PasswordHash,
		s.MustChangePassword, s.FailedLogins, nullTime(s.LockedUntil), s.ScopeVersion,
		nullTime(s.PasswordChangedAt), nullTime(s.LastLoginAt), s.CreatedAt, s.UpdatedAt, s.PhotoKey)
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

// UpdateProfile persists the name and the identifiers.
func (r *UserRepository) UpdateProfile(ctx context.Context, u *domain.User) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := u.Snapshot()
	tag, err := q.Exec(ctx, "UPDATE users SET email = $2, phone = $3, full_name = $4, updated_at = $5 WHERE id = $1",
		s.ID, nullText(s.Email), nullText(s.Phone), s.FullName, s.UpdatedAt)
	if pg.IsUniqueViolation(err, userEmailConstraint) || pg.IsUniqueViolation(err, userPhoneConstraint) {
		return domain.ErrIdentifierTaken
	}
	if err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

// UpdatePhoto persists where the photo stands.
func (r *UserRepository) UpdatePhoto(ctx context.Context, u *domain.User) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := u.Snapshot()
	tag, err := q.Exec(ctx, "UPDATE users SET photo_key = $2, updated_at = $3 WHERE id = $1", s.ID, s.PhotoKey, s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("update user photo: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

// BumpScopeVersion makes the user's access tokens stale, so their client
// reloads what the user may do and where.
func (r *UserRepository) BumpScopeVersion(ctx context.Context, userID uuid.UUID) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "UPDATE users SET scope_version = scope_version + 1 WHERE id = $1", userID)
	if err != nil {
		return fmt.Errorf("bump scope version: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrUserNotFound
	}
	return nil
}

// assignmentPath is where role_assignments keeps the path a role is held on.
var assignmentPath = pg.ScopeColumns{Sector: "a.sector_id", Region: "a.region_id", Camp: "a.camp_id", Tent: "a.tent_id"}

// List returns the users who hold a role inside f.Visible. Whoever staffs
// the whole company also sees the users who hold no role at all.
func (r *UserRepository) List(ctx context.Context, f app.UserFilter) ([]*domain.User, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	args := []any{f.After}
	where := "u.id > $1"
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if !f.Visible.Unrestricted() {
		where += " AND EXISTS (SELECT 1 FROM role_assignments a WHERE a.user_id = u.id AND " +
			pg.Covered(f.Visible, assignmentPath, &args) + ")"
	}
	if f.Status != "" {
		where += " AND u.status = " + arg(string(f.Status))
	}
	if f.RoleID != uuid.Nil {
		where += " AND EXISTS (SELECT 1 FROM role_assignments a WHERE a.user_id = u.id AND a.role_id = " + arg(f.RoleID) + ")"
	}
	if f.ScopeID != uuid.Nil {
		// A node's id appears in the path of everything held on it or below.
		n := arg(f.ScopeID)
		where += " AND EXISTS (SELECT 1 FROM role_assignments a WHERE a.user_id = u.id AND (a.sector_id = " + n +
			" OR a.region_id = " + n + " OR a.camp_id = " + n + " OR a.tent_id = " + n + "))"
	}
	if f.Search != "" {
		n := arg("%" + likeEscaper.Replace(f.Search) + "%")
		where += " AND (u.full_name ILIKE " + n + " OR u.email ILIKE " + n + " OR u.phone LIKE " + n + ")"
	}
	rows, err := q.Query(ctx, "SELECT "+userColumns+" FROM users u WHERE "+where+" ORDER BY u.id LIMIT "+arg(f.Limit), args...)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.User, error) { return scanUser(row) })
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	return users, nil
}

// likeEscaper makes a search term match literally: what a person types is
// text, not a pattern.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

const grantSelect = `
	SELECT a.id, a.user_id, r.id, r.name, r.level, r.full_access, r.scope_type, a.scope_id,
	       a.sector_id, a.region_id, a.camp_id, a.tent_id, a.created_at
	FROM role_assignments a
	JOIN roles r ON r.id = a.role_id`

// ListGrants returns the roles the given users hold, grouped by user, most
// senior first.
func (r *UserRepository) ListGrants(ctx context.Context, userIDs ...uuid.UUID) ([]app.RoleGrant, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, grantSelect+`
		WHERE a.user_id = ANY($1)
		ORDER BY a.user_id, r.level, r.name, a.id`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("list role grants: %w", err)
	}
	grants, err := pgx.CollectRows(rows, scanGrant)
	if err != nil {
		return nil, fmt.Errorf("list role grants: %w", err)
	}
	return grants, nil
}

func scanGrant(row pgx.CollectableRow) (app.RoleGrant, error) {
	var (
		g                           app.RoleGrant
		kind                        string
		scopeID                     *uuid.UUID
		sector, region, camp, tent_ *uuid.UUID
	)
	err := row.Scan(&g.AssignmentID, &g.UserID, &g.RoleID, &g.RoleName, &g.Level, &g.FullAccess, &kind, &scopeID,
		&sector, &region, &camp, &tent_, &g.CreatedAt)
	if err != nil {
		return g, err
	}
	g.ScopeType = domain.ScopeType(kind)
	g.ScopeID = uuidOrNil(scopeID)
	g.Path = scope.Path{SectorID: uuidOrNil(sector), RegionID: uuidOrNil(region), CampID: uuidOrNil(camp), TentID: uuidOrNil(tent_)}
	g.CreatedAt = g.CreatedAt.UTC()
	return g, nil
}

// ListSuperiors walks up from the places the user holds. The administrator is
// left out: that is an account, not somebody of the operation.
func (r *UserRepository) ListSuperiors(ctx context.Context, userID uuid.UUID) ([]app.Superior, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, grantSelect+`
		JOIN users u ON u.id = a.user_id AND u.status <> 'disabled'
		WHERE a.user_id <> $1 AND NOT r.full_access AND r.scope_type <> 'contractor'
		  AND EXISTS (SELECT 1 FROM role_permissions p WHERE p.role_id = r.id AND p.permission = $2)
		  AND EXISTS (
		      SELECT 1 FROM role_assignments m JOIN roles mr ON mr.id = m.role_id
		      WHERE m.user_id = $1 AND NOT mr.full_access AND mr.scope_type <> 'contractor' AND r.level < mr.level
		        AND (a.sector_id IS NULL OR a.sector_id = m.sector_id)
		        AND (a.region_id IS NULL OR a.region_id = m.region_id)
		        AND (a.camp_id IS NULL OR a.camp_id = m.camp_id)
		        AND (a.tent_id IS NULL OR a.tent_id = m.tent_id))
		ORDER BY r.level DESC, a.id`, userID, string(authz.QMSIssueManage))
	if err != nil {
		return nil, fmt.Errorf("list superiors: %w", err)
	}
	grants, err := pgx.CollectRows(rows, scanGrant)
	if err != nil {
		return nil, fmt.Errorf("list superiors: %w", err)
	}
	found := make([]app.Superior, 0, len(grants))
	seen := map[uuid.UUID]bool{}
	for _, g := range grants {
		if seen[g.UserID] {
			continue
		}
		seen[g.UserID] = true
		user, err := r.FindByID(ctx, g.UserID)
		if err != nil {
			return nil, err
		}
		found = append(found, app.Superior{User: user.Snapshot(), Role: g})
	}
	return found, nil
}

// LoadPrincipal answers everything authentication needs to know about a
// token's bearer: the account, the session, and the roles with the places
// they are held on.
func (r *UserRepository) LoadPrincipal(ctx context.Context, userID, sessionID uuid.UUID, now time.Time) (app.PrincipalState, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return app.PrincipalState{}, err
	}
	var (
		state  app.PrincipalState
		status string
	)
	err = q.QueryRow(ctx, `
		SELECT u.status, u.scope_version, u.must_change_password,
		       EXISTS (SELECT 1 FROM sessions s
		               WHERE s.id = $2 AND s.user_id = u.id AND s.revoked_at IS NULL AND s.expires_at > $3)
		FROM users u
		WHERE u.id = $1`, userID, sessionID, now).
		Scan(&status, &state.ScopeVersion, &state.MustChangePassword, &state.SessionActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.PrincipalState{}, domain.ErrUserNotFound
	}
	if err != nil {
		return app.PrincipalState{}, fmt.Errorf("load principal: %w", err)
	}
	state.Status = domain.UserStatus(status)

	rows, err := q.Query(ctx, `
		SELECT r.id, r.level, r.full_access, r.scope_type, a.sector_id, a.region_id, a.camp_id, a.tent_id,
		       ARRAY(SELECT p.permission FROM role_permissions p WHERE p.role_id = r.id ORDER BY p.permission)
		FROM role_assignments a
		JOIN roles r ON r.id = a.role_id
		WHERE a.user_id = $1
		ORDER BY r.level, a.id`, userID)
	if err != nil {
		return app.PrincipalState{}, fmt.Errorf("load principal grants: %w", err)
	}
	state.Grants, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (authz.Grant, error) {
		var (
			g                           authz.Grant
			kind                        string
			sector, region, camp, tent_ *uuid.UUID
			perms                       []string
		)
		if err := row.Scan(&g.RoleID, &g.Level, &g.FullAccess, &kind, &sector, &region, &camp, &tent_, &perms); err != nil {
			return g, err
		}
		g.Kind = scope.Kind(kind)
		g.Path = scope.Path{SectorID: uuidOrNil(sector), RegionID: uuidOrNil(region), CampID: uuidOrNil(camp), TentID: uuidOrNil(tent_)}
		for _, p := range perms {
			g.Permissions = append(g.Permissions, authz.Permission(p))
		}
		return g, nil
	})
	if err != nil {
		return app.PrincipalState{}, fmt.Errorf("load principal grants: %w", err)
	}
	return state, nil
}

func (r *UserRepository) findOne(ctx context.Context, query string, arg any) (*domain.User, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	user, err := scanUser(q.QueryRow(ctx, query, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find user: %w", err)
	}
	return user, nil
}

func scanUser(row pgx.Row) (*domain.User, error) {
	var (
		s                                       domain.UserSnapshot
		status                                  string
		email, phone                            *string
		lockedUntil, passwordChangedAt, lastLog *time.Time
	)
	err := row.Scan(&s.ID, &s.TenantID, &email, &phone, &s.FullName, &status, &s.PasswordHash,
		&s.MustChangePassword, &s.FailedLogins, &lockedUntil, &s.ScopeVersion, &passwordChangedAt, &lastLog,
		&s.CreatedAt, &s.UpdatedAt, &s.PhotoKey)
	if err != nil {
		return nil, err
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

func uuidOrNil(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
