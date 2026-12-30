// Package postgres stores the pilgrims' ratings in PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

type Repository struct {
	db *pg.DB
}

func NewRepository(db *pg.DB) *Repository { return &Repository{db: db} }

var ratingPath = pg.ScopeColumns{Sector: "r.sector_id", Region: "r.region_id", Camp: "r.camp_id", Tent: "r.tent_id"}

// openAt holds while the season s of the tenant t takes ratings; both of its
// days count, on the clock of the company.
func openAt(now string) string {
	return "(s.status <> 'closed' AND (" + now + "::timestamptz AT TIME ZONE t.timezone)::date BETWEEN s.starts_on AND s.ends_on)"
}

func (r *Repository) Open(ctx context.Context, campID uuid.UUID, now time.Time) (bool, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return false, err
	}
	var open bool
	err = q.QueryRow(ctx, `
		SELECT `+openAt("$2")+`
		  FROM camps c JOIN seasons s ON s.tenant_id = c.tenant_id AND s.id = c.season_id JOIN tenants t ON t.id = c.tenant_id
		 WHERE c.id = $1`, campID, now).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("season of a camp: %w", err)
	}
	return open, nil
}

func (r *Repository) Save(ctx context.Context, x *domain.Rating) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	var tent *uuid.UUID
	if x.Path.TentID != uuid.Nil {
		tent = &x.Path.TentID
	}
	_, err = q.Exec(ctx, `
		INSERT INTO satisfaction_ratings (id, tenant_id, sector_id, region_id, camp_id, tent_id, score, reasons, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9)
		ON CONFLICT (id) DO UPDATE SET score = EXCLUDED.score, reasons = EXCLUDED.reasons, updated_at = EXCLUDED.updated_at`,
		x.ID, x.TenantID, x.Path.SectorID, x.Path.RegionID, x.Path.CampID, tent, x.Score, x.Reasons, x.At)
	if err != nil {
		return fmt.Errorf("save rating: %w", err)
	}
	return nil
}

// Summary is about the active season, before it starts the first planned one,
// and after the last one is closed still that one.
func (r *Repository) Summary(ctx context.Context, visible scope.Set, now time.Time) (*domain.Summary, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var out domain.Summary
	var season domain.Season
	var id uuid.UUID
	err = q.QueryRow(ctx, `
		SELECT s.id, s.year, s.starts_on, s.ends_on, `+openAt("$1")+`
		  FROM seasons s JOIN tenants t ON t.id = s.tenant_id
		 ORDER BY CASE s.status WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END,
		          CASE s.status WHEN 'closed' THEN -s.year ELSE s.year END
		 LIMIT 1`, now).Scan(&id, &season.Year, &season.StartsOn, &season.EndsOn, &season.Open)
	if errors.Is(err, pgx.ErrNoRows) {
		return &out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("season of the ratings: %w", err)
	}
	out.Season = &season

	args := []any{id}
	from := ` FROM satisfaction_ratings r JOIN camps c ON c.tenant_id = r.tenant_id AND c.id = r.camp_id WHERE c.season_id = $1 AND ` + pg.Covered(visible, ratingPath, &args)
	rows, err := q.Query(ctx, `
		SELECT r.sector_id, r.region_id, r.camp_id,
		       count(*) FILTER (WHERE score = 1), count(*) FILTER (WHERE score = 2), count(*) FILTER (WHERE score = 3),
		       count(*) FILTER (WHERE score = 4), count(*) FILTER (WHERE score = 5)`+from+`
		 GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`, args...)
	if err != nil {
		return nil, fmt.Errorf("ratings by camp: %w", err)
	}
	out.Camps, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Camp, error) {
		c := domain.Camp{Reasons: map[string]int{}}
		err := row.Scan(&c.SectorID, &c.RegionID, &c.CampID, &c.Scores[0], &c.Scores[1], &c.Scores[2], &c.Scores[3], &c.Scores[4])
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("ratings by camp: %w", err)
	}
	at := make(map[uuid.UUID]map[string]int, len(out.Camps))
	for _, c := range out.Camps {
		at[c.CampID] = c.Reasons
	}

	rows, err = q.Query(ctx, `SELECT x.camp_id, x.reason, count(*) FROM (SELECT r.camp_id, unnest(r.reasons) AS reason`+from+`) x GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, fmt.Errorf("reasons by camp: %w", err)
	}
	var camp uuid.UUID
	var reason string
	var n int
	if _, err = pgx.ForEachRow(rows, []any{&camp, &reason, &n}, func() error { at[camp][reason] = n; return nil }); err != nil {
		return nil, fmt.Errorf("reasons by camp: %w", err)
	}

	args = append(args, domain.Satisfied)
	rows, err = q.Query(ctx, fmt.Sprintf(`
		SELECT (r.created_at AT TIME ZONE (SELECT timezone FROM tenants WHERE id = r.tenant_id))::date, r.sector_id,
		       count(*), count(*) FILTER (WHERE score >= $%d)`, len(args))+from+`
		 GROUP BY 1, 2 ORDER BY 1, 2`, args...)
	if err != nil {
		return nil, fmt.Errorf("ratings by day: %w", err)
	}
	out.Days, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Day, error) {
		var d domain.Day
		err := row.Scan(&d.On, &d.SectorID, &d.Ratings, &d.Satisfied)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("ratings by day: %w", err)
	}
	return &out, nil
}
