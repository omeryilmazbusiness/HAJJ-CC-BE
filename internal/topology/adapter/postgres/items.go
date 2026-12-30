package postgres

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Site reads all tents with their place on the map. Most tents hold the same
// things as others, so every different list comes once.
func (r *TentRepository) Site(ctx context.Context, visible scope.Set) (app.TentSite, error) {
	var site app.TentSite
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return site, err
	}
	var args []any
	where := pg.Covered(visible, tentPath, &args)
	rows, err := q.Query(ctx, `
		SELECT id, camp_id, number, name, category, status, COALESCE(max_capacity, 0),
		       COALESCE(width_m, 0), COALESCE(length_m, 0), COALESCE(scene_model_ref, ''), COALESCE(seating_or_sleeping_type, ''),
		       scene_position, COALESCE(scene_rotation_y, 0),
		       COALESCE((SELECT string_agg(i.item || ' ' || i.quantity, ',' ORDER BY i.item COLLATE "C") FROM tent_items i WHERE i.tent_id = tents.id), '')
		FROM tents WHERE `+where+` ORDER BY camp_id, number`, args...)
	if err != nil {
		return site, fmt.Errorf("list tents on the map: %w", err)
	}
	defer rows.Close()
	sets := map[string]int{}
	for rows.Next() {
		var t app.TentOnSite
		var held string
		if err := rows.Scan(&t.ID, &t.CampID, &t.Number, &t.Name, &t.Category, &t.Status, &t.MaxCapacity,
			&t.WidthM, &t.LengthM, &t.ModelRef, &t.Seating, &t.Position, &t.RotationY, &held); err != nil {
			return site, fmt.Errorf("list tents on the map: %w", err)
		}
		set, ok := sets[held]
		if !ok {
			set = len(site.Sets)
			sets[held] = set
			items, err := parseItems(held)
			if err != nil {
				return site, err
			}
			site.Sets = append(site.Sets, items)
		}
		t.Set = set
		site.Tents = append(site.Tents, t)
	}
	if err := rows.Err(); err != nil {
		return site, fmt.Errorf("list tents on the map: %w", err)
	}
	return site, nil
}

func parseItems(held string) (domain.Items, error) {
	items := domain.Items{}
	if held == "" {
		return items, nil
	}
	for part := range strings.SplitSeq(held, ",") {
		item, amount, _ := strings.Cut(part, " ")
		quantity, err := strconv.Atoi(amount)
		if err != nil {
			return nil, fmt.Errorf("read tent items: %w", err)
		}
		items[item] = quantity
	}
	return items, nil
}

func (r *TentRepository) Items(ctx context.Context, tentID uuid.UUID) (domain.Items, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT item, quantity FROM tent_items WHERE tent_id = $1", tentID)
	if err != nil {
		return nil, fmt.Errorf("list tent items: %w", err)
	}
	items, item, quantity := domain.Items{}, "", 0
	if _, err := pgx.ForEachRow(rows, []any{&item, &quantity}, func() error { items[item] = quantity; return nil }); err != nil {
		return nil, fmt.Errorf("list tent items: %w", err)
	}
	return items, nil
}

func (r *TentRepository) ReplaceItems(ctx context.Context, tents map[uuid.UUID]domain.Items) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	var all, ids []uuid.UUID
	var names []string
	var quantities []int32
	for id, items := range tents {
		all = append(all, id)
		for item, quantity := range items {
			ids, names, quantities = append(ids, id), append(names, item), append(quantities, int32(quantity))
		}
	}
	if _, err := q.Exec(ctx, "DELETE FROM tent_items WHERE tent_id = ANY($1)", all); err != nil {
		return fmt.Errorf("clear tent items: %w", err)
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO tent_items (tenant_id, tent_id, item, quantity)
		SELECT t.tenant_id, t.id, n.item, n.quantity
		FROM unnest($1::uuid[], $2::text[], $3::integer[]) AS n (tent_id, item, quantity) JOIN tents t ON t.id = n.tent_id`,
		ids, names, quantities); err != nil {
		return fmt.Errorf("insert tent items: %w", err)
	}
	return nil
}

func (r *TentRepository) LockNumbers(ctx context.Context, campID uuid.UUID) (map[int]uuid.UUID, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT number, id FROM tents WHERE camp_id = $1 ORDER BY id FOR UPDATE", campID)
	if err != nil {
		return nil, fmt.Errorf("lock the tents of a camp: %w", err)
	}
	ids, number, id := map[int]uuid.UUID{}, 0, uuid.UUID{}
	if _, err := pgx.ForEachRow(rows, []any{&number, &id}, func() error { ids[number] = id; return nil }); err != nil {
		return nil, fmt.Errorf("lock the tents of a camp: %w", err)
	}
	return ids, nil
}
