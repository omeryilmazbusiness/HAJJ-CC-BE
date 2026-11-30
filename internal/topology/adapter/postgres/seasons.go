// Package postgres stores seasons and the organization tree in PostgreSQL.
// Every table is tenant-owned: the repositories work only inside a
// tenant-scoped transaction.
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

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

const (
	seasonColumns          = "id, tenant_id, year, name, starts_on, ends_on, phase, status, closed_at, created_at, updated_at"
	seasonYearConstraint   = "seasons_tenant_year_key"
	seasonActiveConstraint = "seasons_tenant_active_key"
)

// SeasonRepository implements the topology ports on the seasons table.
type SeasonRepository struct {
	db *pg.DB
}

func NewSeasonRepository(db *pg.DB) *SeasonRepository { return &SeasonRepository{db: db} }

func (r *SeasonRepository) Insert(ctx context.Context, season *domain.Season) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := season.Snapshot()
	_, err = q.Exec(ctx,
		"INSERT INTO seasons ("+seasonColumns+") VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)",
		s.ID, s.TenantID, s.Year, s.Name, s.StartsOn, s.EndsOn, string(s.Phase), string(s.Status),
		nullTime(s.ClosedAt), s.CreatedAt, s.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, seasonYearConstraint):
		return domain.ErrSeasonYearTaken
	case err != nil:
		return fmt.Errorf("insert season: %w", err)
	}
	return nil
}

func (r *SeasonRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return r.findOne(ctx, "SELECT "+seasonColumns+" FROM seasons WHERE id = $1", id)
}

// LockByID must run inside a transaction: the row lock lasts until it ends.
func (r *SeasonRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return r.findOne(ctx, "SELECT "+seasonColumns+" FROM seasons WHERE id = $1 FOR UPDATE", id)
}

// LockShared lets any number of changes to a season's camps and tents run
// side by side, while a transaction that wants to close the season waits
// for all of them.
func (r *SeasonRepository) LockShared(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return r.findOne(ctx, "SELECT "+seasonColumns+" FROM seasons WHERE id = $1 FOR SHARE", id)
}

// Update persists the mutable attributes. The year never changes.
func (r *SeasonRepository) Update(ctx context.Context, season *domain.Season) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := season.Snapshot()
	tag, err := q.Exec(ctx, `
		UPDATE seasons SET name = $2, starts_on = $3, ends_on = $4, phase = $5, status = $6, closed_at = $7, updated_at = $8
		WHERE id = $1`,
		s.ID, s.Name, s.StartsOn, s.EndsOn, string(s.Phase), string(s.Status), nullTime(s.ClosedAt), s.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, seasonActiveConstraint):
		return domain.ErrSeasonAlreadyActive
	case err != nil:
		return fmt.Errorf("update season: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrSeasonNotFound
	}
	return nil
}

func (r *SeasonRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "seasons", id, domain.ErrSeasonNotFound, domain.ErrSeasonInUse)
}

func (r *SeasonRepository) List(ctx context.Context) ([]*domain.Season, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT "+seasonColumns+" FROM seasons ORDER BY year DESC")
	if err != nil {
		return nil, fmt.Errorf("list seasons: %w", err)
	}
	seasons, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Season, error) { return scanSeason(row) })
	if err != nil {
		return nil, fmt.Errorf("list seasons: %w", err)
	}
	return seasons, nil
}

func (r *SeasonRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Season, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	season, err := scanSeason(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrSeasonNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find season: %w", err)
	}
	return season, nil
}

func scanSeason(row pgx.Row) (*domain.Season, error) {
	var (
		s             domain.SeasonSnapshot
		phase, status string
		closedAt      *time.Time
	)
	err := row.Scan(&s.ID, &s.TenantID, &s.Year, &s.Name, &s.StartsOn, &s.EndsOn, &phase, &status,
		&closedAt, &s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		return nil, err
	}
	s.Phase, s.Status = domain.Phase(phase), domain.SeasonStatus(status)
	if closedAt != nil {
		s.ClosedAt = *closedAt
	}
	return domain.RehydrateSeason(s), nil
}

// --- shared by the repositories of this package -------------------------------

// deleteNode deletes one row by id. Nothing in the tree cascades: a row
// that others still refer to stays, and inUse says so.
func deleteNode(ctx context.Context, db *pg.DB, table string, id uuid.UUID, notFound, inUse error) error {
	q, err := db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	tag, err := q.Exec(ctx, "DELETE FROM "+table+" WHERE id = $1", id)
	switch {
	case pg.IsForeignKeyViolation(err):
		return inUse
	case err != nil:
		return fmt.Errorf("delete from %s: %w", table, err)
	case tag.RowsAffected() == 0:
		return notFound
	}
	return nil
}

// filter collects the conditions and arguments of a list query.
type filter struct {
	conditions []string
	args       []any
}

// after starts the page behind the cursor; uuid.Nil sorts before every id.
func (f *filter) after(column string, cursor uuid.UUID) {
	f.args = append(f.args, cursor)
	f.conditions = append(f.conditions, column+" > $"+strconv.Itoa(len(f.args)))
}

// equal narrows to one value, unless the value means "any".
func (f *filter) equal(column string, id uuid.UUID) {
	if id == uuid.Nil {
		return
	}
	f.args = append(f.args, id)
	f.conditions = append(f.conditions, column+" = $"+strconv.Itoa(len(f.args)))
}

func (f *filter) text(column, value string) {
	if value == "" {
		return
	}
	f.args = append(f.args, value)
	f.conditions = append(f.conditions, column+" = $"+strconv.Itoa(len(f.args)))
}

// query completes "SELECT ... FROM table" with the conditions, id order and
// the limit.
func (f *filter) query(selectFrom string, limit int) (string, []any) {
	f.args = append(f.args, limit)
	return selectFrom + " WHERE " + strings.Join(f.conditions, " AND ") +
		" ORDER BY id LIMIT $" + strconv.Itoa(len(f.args)), f.args
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
