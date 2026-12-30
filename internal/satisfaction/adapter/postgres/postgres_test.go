package postgres_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/satisfaction/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

func TestRatings(t *testing.T) {
	db, ctx := pg.NewDB(pgtest.App(t)), context.Background()
	repo, tenant, elsewhere := postgres.NewRepository(db), pgtest.NewTenant(t), pgtest.NewTenant(t)
	in := func(tenant uuid.UUID, fn func(ctx context.Context) error) {
		t.Helper()
		if err := db.WithinTenantTx(ctx, tenant, fn); err != nil {
			t.Fatal(err)
		}
	}
	// The clock of the company is three hours ahead: its 1 May begins at 21:00.
	begins, ends := time.Date(2027, 4, 30, 21, 0, 0, 0, time.UTC), time.Date(2027, 5, 20, 21, 0, 0, 0, time.UTC)
	season, sector, region := uuid.New(), uuid.New(), uuid.New()
	one, two := scope.Path{SectorID: sector, RegionID: region, CampID: uuid.New()}, scope.Path{SectorID: sector, RegionID: region, CampID: uuid.New()}
	exec := func(ctx context.Context, sql string, args ...any) error {
		q, err := db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, sql, args...)
		return err
	}
	in(tenant, func(ctx context.Context) error {
		for _, x := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO seasons (id, tenant_id, year, name, starts_on, ends_on, phase, status, created_at, updated_at) VALUES ($1,$2,2027,'Hajj','2027-05-01','2027-05-20','pre','planned',now(),now())`, []any{season, tenant}},
			{`INSERT INTO sectors (id, tenant_id, code, name, created_at, updated_at) VALUES ($1,$2,'ARF','Arafat',now(),now())`, []any{sector, tenant}},
			{`INSERT INTO regions (id, tenant_id, sector_id, code, name, country_code, created_at, updated_at) VALUES ($1,$2,$3,'IRQ','Iraq','IQ',now(),now())`, []any{region, tenant, sector}},
			{`INSERT INTO camps (id, tenant_id, season_id, sector_id, region_id, number, name, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,1,'1',now(),now()), ($6,$2,$3,$4,$5,2,'2',now(),now())`, []any{one.CampID, tenant, season, sector, region, two.CampID}},
		} {
			if err := exec(ctx, x.sql, x.args...); err != nil {
				return err
			}
		}
		return nil
	})

	for at, want := range map[time.Time]bool{begins.Add(-time.Second): false, begins: true, ends.Add(-time.Second): true, ends: false} {
		in(tenant, func(ctx context.Context) error {
			open, err := repo.Open(ctx, one.CampID, at)
			if open != want {
				t.Errorf("at %s: %v", at, open)
			}
			return err
		})
	}
	in(elsewhere, func(ctx context.Context) error {
		if open, err := repo.Open(ctx, one.CampID, begins); open || err != nil {
			t.Errorf("another company: %v %v", open, err)
		}
		return nil
	})

	rate := func(id uuid.UUID, at scope.Path, score int, when time.Time, reasons ...string) {
		t.Helper()
		r, err := domain.NewRating(id, tenant, at, score, reasons, when)
		if err != nil {
			t.Fatal(err)
		}
		in(tenant, func(ctx context.Context) error { return repo.Save(ctx, r) })
	}
	first := uuid.New()
	rate(first, one, 5, begins)
	rate(first, one, 2, begins.Add(time.Minute), "water", "food") // changed, not a second one
	rate(uuid.New(), one, 4, begins.Add(25*time.Hour))
	rate(uuid.New(), two, 1, begins.Add(26*time.Hour), "water")

	summary := func(tenant uuid.UUID, visible scope.Set, at time.Time) (s *domain.Summary) {
		t.Helper()
		in(tenant, func(ctx context.Context) (err error) { s, err = repo.Summary(ctx, visible, at); return err })
		return s
	}
	camps := map[uuid.UUID]domain.Camp{}
	all := summary(tenant, scope.All(), begins)
	for _, c := range all.Camps {
		camps[c.CampID] = c
	}
	if want := map[uuid.UUID]domain.Camp{
		one.CampID: {SectorID: sector, RegionID: region, CampID: one.CampID, Scores: [5]int{0, 1, 0, 1, 0}, Reasons: map[string]int{"water": 1, "food": 1}},
		two.CampID: {SectorID: sector, RegionID: region, CampID: two.CampID, Scores: [5]int{1, 0, 0, 0, 0}, Reasons: map[string]int{"water": 1}},
	}; !reflect.DeepEqual(camps, want) {
		t.Errorf("camps\n got %+v\nwant %+v", camps, want)
	}
	day := func(d int) time.Time { return time.Date(2027, 5, d, 0, 0, 0, 0, time.UTC) }
	if want := []domain.Day{{On: day(1), SectorID: sector, Ratings: 1}, {On: day(2), SectorID: sector, Ratings: 2, Satisfied: 1}}; !reflect.DeepEqual(all.Days, want) {
		t.Errorf("days\n got %+v\nwant %+v", all.Days, want)
	}
	if all.Season == nil || all.Season.Year != 2027 || !all.Season.Open {
		t.Errorf("season %+v", all.Season)
	}
	if s := summary(tenant, scope.Of(two), begins); len(s.Camps) != 1 || s.Camps[0].CampID != two.CampID || s.Days[0].Ratings != 1 {
		t.Errorf("a camp manager sees %+v", s)
	}
	if s := summary(tenant, scope.Set{}, begins); len(s.Camps)+len(s.Days) != 0 {
		t.Errorf("somebody without a place sees %+v", s)
	}
	if s := summary(elsewhere, scope.All(), begins); s.Season != nil || len(s.Camps) != 0 {
		t.Errorf("another company sees %+v", s)
	}

	// A closed season keeps its figures but takes no ratings.
	in(tenant, func(ctx context.Context) error {
		return exec(ctx, `UPDATE seasons SET status = 'closed', closed_at = now() WHERE id = $1`, season)
	})
	if s := summary(tenant, scope.All(), begins); s.Season.Open || len(s.Camps) != 2 {
		t.Errorf("after closing: %+v", s)
	}
}
