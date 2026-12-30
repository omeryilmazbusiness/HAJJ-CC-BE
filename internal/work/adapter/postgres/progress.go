package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

var unitPath = pg.ScopeColumns{Sector: "u.sector_id", Region: "u.region_id", Camp: "u.camp_id", Tent: "u.tent_id"}

const programmes = "('cahiziye', 'imtithal', 'quality_quantity')"

// Progress adds up the places of work that the caller may see, down to the
// camps or, with byTent, to the tents.
func (r *TaskRepository) Progress(ctx context.Context, visible scope.Set, now time.Time, byTent bool) (*domain.Progress, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var out domain.Progress

	tent := "NULL::uuid"
	if byTent {
		tent = "u.tent_id"
	}
	var args []any
	// A task that was finished as a whole counts with all its places.
	work := `WITH w AS (
		SELECT u.sector_id, u.region_id, u.camp_id, ` + tent + ` AS tent_id, t.program, u.created_at,
			CASE WHEN u.status = 'done' THEN coalesce(u.completed_at, t.completed_at, u.updated_at)
			     WHEN t.status = 'done' THEN coalesce(t.completed_at, t.updated_at) END AS done_at
		FROM task_units u JOIN tasks t ON t.tenant_id = u.tenant_id AND t.id = u.task_id
		WHERE t.program IN ` + programmes + ` AND t.status <> 'cancelled' AND u.status <> 'cancelled'
		  AND ` + pg.Covered(visible, unitPath, &args) + `)`
	rows, err := q.Query(ctx, work+`
		SELECT sector_id, region_id, camp_id, tent_id, program, count(*), count(done_at)
		FROM w GROUP BY 1, 2, 3, 4, 5 ORDER BY 1, 2, 3, 4, 5`, args...)
	if err != nil {
		return nil, fmt.Errorf("progress by place: %w", err)
	}
	out.Places, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.PlaceProgress, error) {
		var p domain.PlaceProgress
		var sector, region, camp, tent *uuid.UUID
		err := row.Scan(&sector, &region, &camp, &tent, &p.Program, &p.Total, &p.Done)
		p.SectorID, p.RegionID, p.CampID, p.TentID = derefID(sector), derefID(region), derefID(camp), derefID(tent)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("progress by place: %w", err)
	}

	// Every place appears on the day it was added and on the day it was done.
	args = append(args, now.UTC(), domain.HistoryDays-1)
	ago := func(column string) string {
		return fmt.Sprintf("greatest(0, least($%d::int, floor(extract(epoch FROM $%d::timestamptz - %s) / 86400)::int))", len(args), len(args)-1, column)
	}
	rows, err = q.Query(ctx, work+`
		SELECT sector_id, program, ago, sum(added)::int, sum(done)::int FROM (
			SELECT sector_id, program, `+ago("created_at")+` AS ago, 1 AS added, 0 AS done FROM w
			UNION ALL
			SELECT sector_id, program, `+ago("done_at")+`, 0, 1 FROM w WHERE done_at IS NOT NULL
		) e GROUP BY 1, 2, 3 ORDER BY 1, 2, 3 DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("progress by day: %w", err)
	}
	var sector *uuid.UUID
	var program string
	var back, added, done int
	_, err = pgx.ForEachRow(rows, []any{&sector, &program, &back, &added, &done}, func() error {
		id := derefID(sector)
		if n := len(out.History); n == 0 || out.History[n-1].SectorID != id || out.History[n-1].Program != program {
			out.History = append(out.History, domain.SectorHistory{SectorID: id, Program: program})
		}
		h := &out.History[len(out.History)-1]
		for day := domain.HistoryDays - 1 - back; day < domain.HistoryDays; day++ {
			h.Total[day] += added
			h.Done[day] += done
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("progress by day: %w", err)
	}

	args = []any{now.UTC()}
	rows, err = q.Query(ctx, `
		SELECT sector_id, count(*), count(*) FILTER (WHERE completed_at <= breach_at) FROM tasks
		WHERE program IN `+programmes+` AND status <> 'cancelled' AND breach_at IS NOT NULL
		  AND (completed_at IS NOT NULL OR breach_at <= $1) AND `+pg.Covered(visible, taskPath, &args)+`
		GROUP BY 1 ORDER BY 1`, args...)
	if err != nil {
		return nil, fmt.Errorf("tasks in time: %w", err)
	}
	out.Limits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.SectorLimits, error) {
		var l domain.SectorLimits
		var id *uuid.UUID
		err := row.Scan(&id, &l.Due, &l.InTime)
		l.SectorID = derefID(id)
		return l, err
	})
	if err != nil {
		return nil, fmt.Errorf("tasks in time: %w", err)
	}
	return &out, nil
}
