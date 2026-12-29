package postgres

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/domain"
)

// StaffRouter finds camp managers and region supervisors by role level/scope.
// Whoever has not signed in yet counts too: the issue waits for them.
type StaffRouter struct{ db *pg.DB }

func NewStaffRouter(db *pg.DB) *StaffRouter { return &StaffRouter{db: db} }

func (r *StaffRouter) ListCampManagers(ctx context.Context, campID uuid.UUID) ([]uuid.UUID, error) {
	return r.list(ctx, `
		SELECT DISTINCT a.user_id
		FROM role_assignments a
		JOIN roles ro ON ro.id = a.role_id
		JOIN users u ON u.id = a.user_id AND u.status <> 'disabled'
		WHERE a.camp_id = $1 AND a.tent_id IS NULL
		  AND ro.scope_type = 'camp' AND ro.level = $2
		ORDER BY a.user_id`, campID, domain.LevelCampManager)
}

func (r *StaffRouter) ListRegionSupervisors(ctx context.Context, regionID uuid.UUID) ([]uuid.UUID, error) {
	return r.list(ctx, `
		SELECT DISTINCT a.user_id
		FROM role_assignments a
		JOIN roles ro ON ro.id = a.role_id
		JOIN users u ON u.id = a.user_id AND u.status <> 'disabled'
		WHERE a.region_id = $1 AND a.camp_id IS NULL
		  AND ro.scope_type = 'region' AND ro.level = $2
		ORDER BY a.user_id`, regionID, domain.LevelRegionSupervisor)
}

func (r *StaffRouter) list(ctx context.Context, query string, args ...any) ([]uuid.UUID, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list qms staff: %w", err)
	}
	ids, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (uuid.UUID, error) {
		var id uuid.UUID
		return id, row.Scan(&id)
	})
	if err != nil {
		return nil, fmt.Errorf("list qms staff: %w", err)
	}
	return ids, nil
}
