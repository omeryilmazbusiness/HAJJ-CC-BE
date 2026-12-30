package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

func (r *TentRepository) LockStanding(ctx context.Context, campID uuid.UUID) ([]domain.StandingTent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT id, number, COALESCE(lat, 0), COALESCE(lng, 0), COALESCE(width_m, 0), COALESCE(length_m, 0), COALESCE(scene_rotation_y, 0), scene_position
		FROM tents WHERE camp_id = $1 ORDER BY id FOR UPDATE`, campID)
	if err != nil {
		return nil, fmt.Errorf("lock where the tents stand: %w", err)
	}
	tents, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.StandingTent, error) {
		var t domain.StandingTent
		var scene []float64
		err := row.Scan(&t.ID, &t.Number, &t.At.Lat, &t.At.Lng, &t.WidthM, &t.LengthM, &t.RotationY, &scene)
		if len(scene) == 3 {
			t.ScenePosition, t.OnScene = [3]float64(scene), true
		}
		return t, err
	})
	if err != nil {
		return nil, fmt.Errorf("lock where the tents stand: %w", err)
	}
	return tents, nil
}

func (r *TentRepository) Move(ctx context.Context, tents []domain.StandingTent, at time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	n := len(tents)
	ids := make([]uuid.UUID, n)
	lat, lng, turn := make([]float64, n), make([]float64, n), make([]float64, n)
	x, y, z := make([]float64, n), make([]float64, n), make([]float64, n)
	for i, t := range tents {
		ids[i], lat[i], lng[i], turn[i] = t.ID, t.At.Lat, t.At.Lng, t.RotationY
		x[i], y[i], z[i] = t.ScenePosition[0], t.ScenePosition[1], t.ScenePosition[2]
	}
	tag, err := q.Exec(ctx, `
		UPDATE tents SET lat = n.lat, lng = n.lng, scene_position = ARRAY[n.x, n.y, n.z], scene_rotation_y = n.turn, updated_at = $8
		FROM unnest($1::uuid[], $2::float8[], $3::float8[], $4::float8[], $5::float8[], $6::float8[], $7::float8[]) AS n (id, lat, lng, turn, x, y, z)
		WHERE tents.id = n.id`, ids, lat, lng, turn, x, y, z, at)
	if err != nil {
		return fmt.Errorf("move tents: %w", err)
	}
	if tag.RowsAffected() != int64(n) {
		return domain.ErrTentNotFound
	}
	return nil
}
