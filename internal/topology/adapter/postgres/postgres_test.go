package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/adapter/postgres"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 3, 1, 9, 0, 0, 123456000, time.UTC)
)

type fixture struct {
	t       *testing.T
	db      *pg.DB
	seasons *postgres.SeasonRepository
	sectors *postgres.SectorRepository
	regions *postgres.RegionRepository
	camps   *postgres.CampRepository
	tents   *postgres.TentRepository
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db := pg.NewDB(pgtest.App(t))
	return &fixture{
		t: t, db: db,
		seasons: postgres.NewSeasonRepository(db),
		sectors: postgres.NewSectorRepository(db),
		regions: postgres.NewRegionRepository(db),
		camps:   postgres.NewCampRepository(db),
		tents:   postgres.NewTentRepository(db),
	}
}

// in runs fn in a transaction scoped to the tenant and fails the test if it
// returns an error.
func (f *fixture) in(tenantID uuid.UUID, fn func(ctx context.Context) error) {
	f.t.Helper()
	if err := f.db.WithinTenantTx(ctx, tenantID, fn); err != nil {
		f.t.Fatalf("transaction: %v", err)
	}
}

// try runs fn in a transaction scoped to the tenant and returns its error.
func (f *fixture) try(tenantID uuid.UUID, fn func(ctx context.Context) error) error {
	return f.db.WithinTenantTx(ctx, tenantID, fn)
}

func id() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func ptr(n int) *int { return &n }

var nextTentNumber = 100

func privateTent(number int, name string) domain.TentAttributes {
	return domain.TentAttributes{
		Number: number, Name: name, Audience: "private", Category: "pilgrim_accommodation",
		Status: "planned", ServiceClass: "vip", QualityGrade: "B", MaxCapacity: ptr(12),
	}
}

func hajjTent(name string) domain.TentAttributes {
	nextTentNumber++
	return privateTent(nextTentNumber, name)
}

func publicTent(number int, name, kind string) domain.TentAttributes {
	return domain.TentAttributes{
		Number: number, Name: name, Audience: "public", Category: kind, Status: "planned",
		PublicKind: kind, MaxCapacity: ptr(200), OpensAt: "05:00", ClosesAt: "23:30",
	}
}

func placeOf(sector *domain.Sector, region *domain.Region, camp *domain.Camp) domain.TentPlace {
	return domain.TentPlace{SectorCode: sector.Code, RegionCode: region.Code, CampNumber: camp.Number}
}

func (f *fixture) season(tenantID uuid.UUID, year int) *domain.Season {
	f.t.Helper()
	season, err := domain.NewSeason(id(), tenantID, year,
		domain.SeasonAttributes{Name: fmt.Sprintf("Hajj %d", year), StartsOn: fmt.Sprintf("%d-05-01", year), EndsOn: fmt.Sprintf("%d-06-30", year)}, t0)
	if err != nil {
		f.t.Fatalf("season: %v", err)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.seasons.Insert(ctx, season) })
	return season
}

func (f *fixture) sector(tenantID uuid.UUID, code, name string) *domain.Sector {
	f.t.Helper()
	sector, err := domain.NewSector(id(), tenantID, code, name, t0)
	if err != nil {
		f.t.Fatalf("sector: %v", err)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.sectors.Insert(ctx, sector) })
	return sector
}

func (f *fixture) region(sector *domain.Sector, code, name, country string) *domain.Region {
	f.t.Helper()
	region, err := domain.NewRegion(id(), sector, domain.RegionAttributes{Code: code, Name: name, CountryCode: country}, t0)
	if err != nil {
		f.t.Fatalf("region: %v", err)
	}
	f.in(sector.TenantID, func(ctx context.Context) error { return f.regions.Insert(ctx, region) })
	return region
}

func (f *fixture) camp(region *domain.Region, season *domain.Season, number int, name string) *domain.Camp {
	f.t.Helper()
	camp, err := domain.NewCamp(id(), region, season, number, name, t0)
	if err != nil {
		f.t.Fatalf("camp: %v", err)
	}
	f.in(region.TenantID, func(ctx context.Context) error { return f.camps.Insert(ctx, camp) })
	return camp
}

func (f *fixture) tent(camp *domain.Camp, place domain.TentPlace, attrs domain.TentAttributes) *domain.Tent {
	f.t.Helper()
	tent, err := domain.NewTent(id(), camp, place, attrs, t0)
	if err != nil {
		f.t.Fatalf("tent: %v", err)
	}
	f.in(camp.TenantID, func(ctx context.Context) error { return f.tents.Insert(ctx, tent) })
	return tent
}

// tree is a small organization stored in one tenant:
//
//	Mina ── Türkiye ── Camp A ── A-1, A-2, A-Kitchen
//	     │          └─ Camp B ── B-1
//	     └─ Indonesia ── Camp C
//	Arafat
type tree struct {
	tenant              uuid.UUID
	season              *domain.Season
	mina, arafat        *domain.Sector
	turkey, indonesia   *domain.Region
	campA, campB, campC *domain.Camp
	a1, a2, kitchen, b1 *domain.Tent
}

func (f *fixture) tree() tree {
	f.t.Helper()
	tr := tree{tenant: pgtest.NewTenant(f.t)}
	tr.season = f.season(tr.tenant, 2026)
	tr.mina, tr.arafat = f.sector(tr.tenant, "MNA", "Mina"), f.sector(tr.tenant, "ARF", "Arafat")
	tr.turkey, tr.indonesia = f.region(tr.mina, "TUR", "Türkiye", "TR"), f.region(tr.mina, "IDN", "Indonesia", "ID")
	tr.campA, tr.campB = f.camp(tr.turkey, tr.season, 1, "Camp A"), f.camp(tr.turkey, tr.season, 2, "Camp B")
	tr.campC = f.camp(tr.indonesia, tr.season, 1, "Camp C")
	placeA, placeB := placeOf(tr.mina, tr.turkey, tr.campA), placeOf(tr.mina, tr.turkey, tr.campB)
	tr.a1, tr.a2 = f.tent(tr.campA, placeA, privateTent(1, "A-1")), f.tent(tr.campA, placeA, privateTent(2, "A-2"))
	tr.kitchen = f.tent(tr.campA, placeA, publicTent(3, "A-Kitchen", "food"))
	tr.b1 = f.tent(tr.campB, placeB, privateTent(1, "B-1"))
	return tr
}

// --- seasons ------------------------------------------------------------------

func TestSeasonRoundTrip(t *testing.T) {
	f := setup(t)
	tenantID := pgtest.NewTenant(t)
	season := f.season(tenantID, 2026)

	f.in(tenantID, func(ctx context.Context) error {
		got, err := f.seasons.FindByID(ctx, season.ID())
		if err != nil {
			return err
		}
		if got.Snapshot() != season.Snapshot() {
			t.Errorf("round trip changed the season:\n got %+v\nwant %+v", got.Snapshot(), season.Snapshot())
		}
		return nil
	})

	// Every state survives the trip, the close timestamp included.
	later := t0.Add(time.Hour)
	f.in(tenantID, func(ctx context.Context) error {
		locked, err := f.seasons.LockByID(ctx, season.ID())
		if err != nil {
			return err
		}
		if err := locked.Update(domain.SeasonAttributes{Name: "Hajj 1447", StartsOn: "2026-05-10", EndsOn: "2026-07-01", Phase: "post"}, later); err != nil {
			return err
		}
		if err := locked.Activate(later); err != nil {
			return err
		}
		if err := locked.Close(later.Add(time.Hour)); err != nil {
			return err
		}
		if err := f.seasons.Update(ctx, locked); err != nil {
			return err
		}
		shared, err := f.seasons.LockShared(ctx, season.ID())
		if err != nil {
			return err
		}
		if shared.Snapshot() != locked.Snapshot() {
			t.Errorf("after update:\n got %+v\nwant %+v", shared.Snapshot(), locked.Snapshot())
		}
		if s := shared.Snapshot(); s.Status != domain.SeasonClosed || s.ClosedAt.IsZero() || s.Phase != domain.PhasePost || s.Year != 2026 {
			t.Errorf("unexpected stored season: %+v", s)
		}
		return nil
	})

	err := f.try(tenantID, func(ctx context.Context) error { _, err := f.seasons.FindByID(ctx, id()); return err })
	if !errors.Is(err, domain.ErrSeasonNotFound) {
		t.Errorf("an unknown season: %v", err)
	}
	ghost, _ := domain.NewSeason(id(), tenantID, 2030, domain.SeasonAttributes{Name: "x", StartsOn: "2030-01-01", EndsOn: "2030-01-02"}, t0)
	if err := f.try(tenantID, func(ctx context.Context) error { return f.seasons.Update(ctx, ghost) }); !errors.Is(err, domain.ErrSeasonNotFound) {
		t.Errorf("updating a season that was never stored: %v", err)
	}
}

func TestSeasonConstraints(t *testing.T) {
	f := setup(t)
	tenantID, other := pgtest.NewTenant(t), pgtest.NewTenant(t)
	first, second := f.season(tenantID, 2026), f.season(tenantID, 2027)

	// One season a year, per company.
	twin, _ := domain.NewSeason(id(), tenantID, 2026, domain.SeasonAttributes{Name: "Twin", StartsOn: "2026-05-01", EndsOn: "2026-06-30"}, t0)
	if err := f.try(tenantID, func(ctx context.Context) error { return f.seasons.Insert(ctx, twin) }); !errors.Is(err, domain.ErrSeasonYearTaken) {
		t.Errorf("a second season for 2026: %v", err)
	}
	f.season(other, 2026)

	// One active season, per company.
	activate := func(tenantID uuid.UUID, season *domain.Season) error {
		return f.try(tenantID, func(ctx context.Context) error {
			locked, err := f.seasons.LockByID(ctx, season.ID())
			if err != nil {
				return err
			}
			if err := locked.Activate(t0); err != nil {
				return err
			}
			return f.seasons.Update(ctx, locked)
		})
	}
	if err := activate(tenantID, first); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := activate(tenantID, second); !errors.Is(err, domain.ErrSeasonAlreadyActive) {
		t.Errorf("a second active season: %v", err)
	}

	f.in(tenantID, func(ctx context.Context) error {
		seasons, err := f.seasons.List(ctx)
		if err != nil {
			return err
		}
		if len(seasons) != 2 || seasons[0].ID() != second.ID() || seasons[1].ID() != first.ID() {
			t.Errorf("seasons must be listed latest first, and only the tenant's: %d", len(seasons))
		}
		if seasons[1].Status() != domain.SeasonActive || seasons[0].Status() != domain.SeasonPlanned {
			t.Errorf("statuses = %s, %s", seasons[1].Status(), seasons[0].Status())
		}
		return nil
	})
}

// A change to a camp holds the season shared; closing the season wants it
// exclusively and waits. So nothing can land in a season while it closes.
func TestClosingASeasonWaitsForChangesUnderWay(t *testing.T) {
	f := setup(t)
	tenantID := pgtest.NewTenant(t)
	season := f.season(tenantID, 2026)

	holding, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = f.try(tenantID, func(ctx context.Context) error {
			if _, err := f.seasons.LockShared(ctx, season.ID()); err != nil {
				t.Errorf("shared lock: %v", err)
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding

	// Any number of changes share the season.
	f.in(tenantID, func(ctx context.Context) error { _, err := f.seasons.LockShared(ctx, season.ID()); return err })

	closed := make(chan error, 1)
	go func() {
		closed <- f.try(tenantID, func(ctx context.Context) error {
			_, err := f.seasons.LockByID(ctx, season.ID())
			return err
		})
	}()
	select {
	case err := <-closed:
		t.Fatalf("the exclusive lock did not wait for the change under way: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	select {
	case err := <-closed:
		if err != nil {
			t.Errorf("the exclusive lock after the change finished: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the exclusive lock never came through")
	}
}

// --- the tree -----------------------------------------------------------------

func TestTreeRoundTrip(t *testing.T) {
	f := setup(t)
	tr := f.tree()

	f.in(tr.tenant, func(ctx context.Context) error {
		sector, err := f.sectors.FindByID(ctx, tr.mina.ID)
		if err != nil {
			return err
		}
		region, err := f.regions.FindByID(ctx, tr.turkey.ID)
		if err != nil {
			return err
		}
		camp, err := f.camps.LockByID(ctx, tr.campA.ID)
		if err != nil {
			return err
		}
		hajj, err := f.tents.FindByID(ctx, tr.a1.ID)
		if err != nil {
			return err
		}
		public, err := f.tents.LockByID(ctx, tr.kitchen.ID)
		if err != nil {
			return err
		}
		if *sector != *tr.mina {
			t.Errorf("sector:\n got %+v\nwant %+v", sector, tr.mina)
		}
		if *region != *tr.turkey {
			t.Errorf("region:\n got %+v\nwant %+v", region, tr.turkey)
		}
		if *camp != *tr.campA {
			t.Errorf("camp:\n got %+v\nwant %+v", camp, tr.campA)
		}
		if hajj.ID != tr.a1.ID || hajj.Code != tr.a1.Code || hajj.Name != tr.a1.Name || hajj.Audience != tr.a1.Audience {
			t.Errorf("hajj tent:\n got %+v\nwant %+v", hajj, tr.a1)
		}
		if public.ID != tr.kitchen.ID || public.Name != tr.kitchen.Name || public.Audience != tr.kitchen.Audience {
			t.Errorf("public tent:\n got %+v\nwant %+v", public, tr.kitchen)
		}
		return nil
	})

	// Updates.
	later := t0.Add(time.Hour)
	f.in(tr.tenant, func(ctx context.Context) error {
		if err := tr.mina.Rename("Mina 1", later); err != nil {
			return err
		}
		if err := tr.turkey.Update(domain.RegionAttributes{Code: "TUR", Name: "Turkey", CountryCode: "TR"}, later); err != nil {
			return err
		}
		if err := tr.campA.Rename("Camp Alpha", later); err != nil {
			return err
		}
		// A hajj tent whose capacity is not known yet; a clinic that never closes.
		if err := tr.a1.Update(placeOf(tr.mina, tr.turkey, tr.campA), domain.TentAttributes{Number: 1, Name: "A-01", Audience: "private", Category: "pilgrim_accommodation", Status: "planned", ServiceClass: "standard", QualityGrade: "E"}, later); err != nil {
			return err
		}
		clinic := publicTent(3, "A-Clinic", "clinic")
		clinic.OpensAt, clinic.ClosesAt = "00:00", "00:00"
		if err := tr.kitchen.Update(placeOf(tr.mina, tr.turkey, tr.campA), clinic, later); err != nil {
			return err
		}
		for _, update := range []func() error{
			func() error { return f.sectors.Update(ctx, tr.mina) },
			func() error { return f.regions.Update(ctx, tr.turkey) },
			func() error { return f.camps.Update(ctx, tr.campA) },
			func() error { return f.tents.Update(ctx, tr.a1) },
			func() error { return f.tents.Update(ctx, tr.kitchen) },
		} {
			if err := update(); err != nil {
				return err
			}
		}
		return nil
	})
	f.in(tr.tenant, func(ctx context.Context) error {
		sector, _ := f.sectors.FindByID(ctx, tr.mina.ID)
		region, _ := f.regions.FindByID(ctx, tr.turkey.ID)
		camp, _ := f.camps.FindByID(ctx, tr.campA.ID)
		hajj, _ := f.tents.FindByID(ctx, tr.a1.ID)
		public, _ := f.tents.FindByID(ctx, tr.kitchen.ID)
		if sector == nil || region == nil || camp == nil || hajj == nil || public == nil {
			t.Fatal("a node went missing")
		}
		if *sector != *tr.mina || *region != *tr.turkey || *camp != *tr.campA {
			t.Errorf("after update: %+v %+v %+v", sector, region, camp)
		}
		if hajj.Name != "A-01" || hajj.MaxCapacity != 0 || hajj.QualityGrade != "E" {
			t.Errorf("hajj tent after update:\n got %+v\nwant %+v", hajj, tr.a1)
		}
		if public.Name != "A-Clinic" || !public.Hours.AroundTheClock() || public.PublicKind != domain.PublicClinic {
			t.Errorf("public tent after update:\n got %+v\nwant %+v", public, tr.kitchen)
		}
		return nil
	})

	// Unknown ids.
	for name, find := range map[string]struct {
		do   func(ctx context.Context) error
		want error
	}{
		"sector": {func(ctx context.Context) error { _, err := f.sectors.FindByID(ctx, id()); return err }, domain.ErrSectorNotFound},
		"region": {func(ctx context.Context) error { _, err := f.regions.LockByID(ctx, id()); return err }, domain.ErrRegionNotFound},
		"camp":   {func(ctx context.Context) error { _, err := f.camps.FindByID(ctx, id()); return err }, domain.ErrCampNotFound},
		"tent":   {func(ctx context.Context) error { _, err := f.tents.LockByID(ctx, id()); return err }, domain.ErrTentNotFound},
		// An id of one level is not a node of another.
		"a camp id as a tent":   {func(ctx context.Context) error { _, err := f.tents.FindByID(ctx, tr.campA.ID); return err }, domain.ErrTentNotFound},
		"a tent id as a sector": {func(ctx context.Context) error { _, err := f.sectors.FindByID(ctx, tr.a1.ID); return err }, domain.ErrSectorNotFound},
	} {
		if err := f.try(tr.tenant, find.do); !errors.Is(err, find.want) {
			t.Errorf("unknown %s: got %v, want %v", name, err, find.want)
		}
	}
}

func TestNamesAreUniqueAmongSiblings(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	next := f.season(tr.tenant, 2027)

	insert := func(fn func(ctx context.Context) error) error { return f.try(tr.tenant, fn) }

	sector, _ := domain.NewSector(id(), tr.tenant, "MIN", "MINA", t0)
	if err := insert(func(ctx context.Context) error { return f.sectors.Insert(ctx, sector) }); !errors.Is(err, domain.ErrSectorNameTaken) {
		t.Errorf("a second Mina: %v", err)
	}
	region, _ := domain.NewRegion(id(), tr.mina, domain.RegionAttributes{Code: "TUR", Name: "türkiye", CountryCode: "TR"}, t0)
	if err := insert(func(ctx context.Context) error { return f.regions.Insert(ctx, region) }); !errors.Is(err, domain.ErrRegionNameTaken) {
		t.Errorf("a second Türkiye in Mina: %v", err)
	}
	camp, _ := domain.NewCamp(id(), tr.turkey, tr.season, 9, "camp a", t0)
	if err := insert(func(ctx context.Context) error { return f.camps.Insert(ctx, camp) }); !errors.Is(err, domain.ErrCampNameTaken) {
		t.Errorf("a second Camp A in Türkiye this season: %v", err)
	}
	tent, _ := domain.NewTent(id(), tr.campA, placeOf(tr.mina, tr.turkey, tr.campA), privateTent(99, "a-1"), t0)
	if err := insert(func(ctx context.Context) error { return f.tents.Insert(ctx, tent) }); !errors.Is(err, domain.ErrTentNameTaken) {
		t.Errorf("a second A-1 in Camp A: %v", err)
	}

	// Renaming into a sibling's name.
	clash := *tr.arafat
	_ = clash.Rename("mina", t0)
	if err := insert(func(ctx context.Context) error { return f.sectors.Update(ctx, &clash) }); !errors.Is(err, domain.ErrSectorNameTaken) {
		t.Errorf("renaming Arafat to Mina: %v", err)
	}
	regionClash := *tr.indonesia
	_ = regionClash.Update(domain.RegionAttributes{Code: "IDN", Name: "TÜRKIYE", CountryCode: "ID"}, t0)
	if err := insert(func(ctx context.Context) error { return f.regions.Update(ctx, &regionClash) }); !errors.Is(err, domain.ErrRegionNameTaken) {
		t.Errorf("renaming Indonesia to Türkiye: %v", err)
	}
	campClash := *tr.campB
	_ = campClash.Rename("Camp A", t0)
	if err := insert(func(ctx context.Context) error { return f.camps.Update(ctx, &campClash) }); !errors.Is(err, domain.ErrCampNameTaken) {
		t.Errorf("renaming Camp B to Camp A: %v", err)
	}
	tentClash := *tr.a2
	_ = tentClash.Update(placeOf(tr.mina, tr.turkey, tr.campA), privateTent(2, "A-1"), t0)
	if err := insert(func(ctx context.Context) error { return f.tents.Update(ctx, &tentClash) }); !errors.Is(err, domain.ErrTentNameTaken) {
		t.Errorf("renaming A-2 to A-1: %v", err)
	}

	// The same names elsewhere are other nodes.
	f.region(tr.arafat, "TUR", "Türkiye", "TR")
	f.camp(tr.indonesia, tr.season, 9, "Camp A")
	f.camp(tr.turkey, next, 9, "Camp A")
	f.tent(tr.campB, placeOf(tr.mina, tr.turkey, tr.campB), privateTent(2, "A-1"))
	other := pgtest.NewTenant(t)
	f.sector(other, "MNA", "Mina")
}

func TestDeletesAreRefusedWhileSomethingRefersToTheNode(t *testing.T) {
	f := setup(t)
	tr := f.tree()

	type deletion struct {
		name string
		do   func(ctx context.Context) error
		want error
	}
	for _, d := range []deletion{
		{"a season with camps", func(ctx context.Context) error { return f.seasons.Delete(ctx, tr.season.ID()) }, domain.ErrSeasonInUse},
		{"a sector with regions", func(ctx context.Context) error { return f.sectors.Delete(ctx, tr.mina.ID) }, domain.ErrSectorInUse},
		{"a region with camps", func(ctx context.Context) error { return f.regions.Delete(ctx, tr.turkey.ID) }, domain.ErrRegionInUse},
		{"a camp with tents", func(ctx context.Context) error { return f.camps.Delete(ctx, tr.campA.ID) }, domain.ErrCampInUse},
		{"an unknown season", func(ctx context.Context) error { return f.seasons.Delete(ctx, id()) }, domain.ErrSeasonNotFound},
		{"an unknown sector", func(ctx context.Context) error { return f.sectors.Delete(ctx, id()) }, domain.ErrSectorNotFound},
		{"an unknown region", func(ctx context.Context) error { return f.regions.Delete(ctx, id()) }, domain.ErrRegionNotFound},
		{"an unknown camp", func(ctx context.Context) error { return f.camps.Delete(ctx, id()) }, domain.ErrCampNotFound},
		{"an unknown tent", func(ctx context.Context) error { return f.tents.Delete(ctx, id()) }, domain.ErrTentNotFound},
	} {
		if err := f.try(tr.tenant, d.do); !errors.Is(err, d.want) {
			t.Errorf("deleting %s: got %v, want %v", d.name, err, d.want)
		}
	}

	// Bottom up, everything goes.
	f.in(tr.tenant, func(ctx context.Context) error {
		for _, tent := range []*domain.Tent{tr.a1, tr.a2, tr.kitchen, tr.b1} {
			if err := f.tents.Delete(ctx, tent.ID); err != nil {
				return fmt.Errorf("tent %s: %w", tent.Name, err)
			}
		}
		for _, camp := range []*domain.Camp{tr.campA, tr.campB, tr.campC} {
			if err := f.camps.Delete(ctx, camp.ID); err != nil {
				return fmt.Errorf("camp %s: %w", camp.Name, err)
			}
		}
		for _, region := range []*domain.Region{tr.turkey, tr.indonesia} {
			if err := f.regions.Delete(ctx, region.ID); err != nil {
				return fmt.Errorf("region %s: %w", region.Name, err)
			}
		}
		for _, sector := range []*domain.Sector{tr.mina, tr.arafat} {
			if err := f.sectors.Delete(ctx, sector.ID); err != nil {
				return fmt.Errorf("sector %s: %w", sector.Name, err)
			}
		}
		return f.seasons.Delete(ctx, tr.season.ID())
	})
}

// The database itself keeps a node under the parents its path names: a row
// claiming to be somewhere it is not would be covered by the wrong scope.
func TestThePathCannotLie(t *testing.T) {
	f := setup(t)
	tr := f.tree()

	// The repositories report the refusal as the parent being gone, which
	// for the path the row names it is.

	// A camp of Türkiye that says it is in Arafat.
	camp, _ := domain.NewCamp(id(), tr.turkey, tr.season, 8, "Misplaced", t0)
	camp.SectorID = tr.arafat.ID
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.camps.Insert(ctx, camp) }); !errors.Is(err, domain.ErrRegionNotFound) {
		t.Errorf("a camp under a sector its region is not in: %v", err)
	}

	// A tent of camp A that says it is in Indonesia.
	tent, _ := domain.NewTent(id(), tr.campA, placeOf(tr.mina, tr.turkey, tr.campA), hajjTent("Misplaced"), t0)
	tent.RegionID = tr.indonesia.ID
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.tents.Insert(ctx, tent) }); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("a tent under a region its camp is not in: %v", err)
	}
	tent, _ = domain.NewTent(id(), tr.campA, placeOf(tr.mina, tr.turkey, tr.campA), hajjTent("Misplaced"), t0)
	tent.SectorID = tr.arafat.ID
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.tents.Insert(ctx, tent) }); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("a tent under a sector its camp is not in: %v", err)
	}

	// A region in a sector that does not exist; a camp in another company's region.
	orphan, _ := domain.NewRegion(id(), &domain.Sector{ID: id(), TenantID: tr.tenant}, domain.RegionAttributes{Code: "ORP", Name: "Orphan", CountryCode: "TR"}, t0)
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.regions.Insert(ctx, orphan) }); !errors.Is(err, domain.ErrSectorNotFound) {
		t.Errorf("a region without a sector: %v", err)
	}
	other := pgtest.NewTenant(t)
	foreign, _ := domain.NewCamp(id(), tr.turkey, f.season(other, 2026), 1, "Foreign", t0)
	foreign.TenantID = other
	if err := f.try(other, func(ctx context.Context) error { return f.camps.Insert(ctx, foreign) }); !errors.Is(err, domain.ErrRegionNotFound) {
		t.Errorf("a camp in another company's region: %v", err)
	}
	f.in(tr.tenant, func(ctx context.Context) error {
		camps, err := f.camps.List(ctx, app.CampFilter{Visible: scope.All(), Limit: 100})
		if err != nil {
			return err
		}
		tents, err := f.tents.List(ctx, app.TentFilter{Visible: scope.All(), Limit: 100})
		if err != nil {
			return err
		}
		if len(camps) != 3 || len(tents) != 4 {
			t.Errorf("a misplaced row was stored: %d camps, %d tents", len(camps), len(tents))
		}
		return nil
	})

	// The shape of a tent is the database's rule too.
	owner := pgtest.Owner(t)
	for name, statement := range map[string]string{
		"a private tent without service class": `UPDATE tents SET service_class = NULL WHERE id = $1`,
		"a private tent with a public kind":    `UPDATE tents SET public_kind = 'food' WHERE id = $1`,
		"a tent of a made-up audience":         `UPDATE tents SET audience = 'storage' WHERE id = $1`,
		"a grade that does not exist":          `UPDATE tents SET quality_grade = 'F' WHERE id = $1`,
	} {
		_, err := owner.Exec(ctx, "SELECT set_config('app.tenant_id', $1, false)", tr.tenant.String())
		if err != nil {
			t.Fatal(err)
		}
		_, err = owner.Exec(ctx, statement, tr.a1.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Errorf("%s: got %v, want a check violation", name, err)
		}
	}
}

// --- tenants ------------------------------------------------------------------

func TestTenantsAreIsolated(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	other := pgtest.NewTenant(t)

	f.in(other, func(ctx context.Context) error {
		for name, find := range map[string]struct {
			do   func() error
			want error
		}{
			"season": {func() error { _, err := f.seasons.FindByID(ctx, tr.season.ID()); return err }, domain.ErrSeasonNotFound},
			"sector": {func() error { _, err := f.sectors.LockByID(ctx, tr.mina.ID); return err }, domain.ErrSectorNotFound},
			"region": {func() error { _, err := f.regions.FindByID(ctx, tr.turkey.ID); return err }, domain.ErrRegionNotFound},
			"camp":   {func() error { _, err := f.camps.LockByID(ctx, tr.campA.ID); return err }, domain.ErrCampNotFound},
			"tent":   {func() error { _, err := f.tents.FindByID(ctx, tr.a1.ID); return err }, domain.ErrTentNotFound},
			// Writes find nothing to write to.
			"delete tent":   {func() error { return f.tents.Delete(ctx, tr.a1.ID) }, domain.ErrTentNotFound},
			"delete sector": {func() error { return f.sectors.Delete(ctx, tr.arafat.ID) }, domain.ErrSectorNotFound},
			"update camp":   {func() error { return f.camps.Update(ctx, tr.campA) }, domain.ErrCampNotFound},
			"update tent":   {func() error { return f.tents.Update(ctx, tr.a1) }, domain.ErrTentNotFound},
			"update season": {func() error { return f.seasons.Update(ctx, tr.season) }, domain.ErrSeasonNotFound},
		} {
			if err := find.do(); !errors.Is(err, find.want) {
				t.Errorf("another tenant's %s: got %v, want %v", name, err, find.want)
			}
		}

		// Even unrestricted within the tenant is restricted to the tenant.
		sectors, err := f.sectors.List(ctx, app.SectorFilter{Visible: scope.All(), Limit: 100})
		if err != nil {
			return err
		}
		tents, err := f.tents.List(ctx, app.TentFilter{Visible: scope.All(), CampID: tr.campA.ID, Limit: 100})
		if err != nil {
			return err
		}
		seasons, err := f.seasons.List(ctx)
		if err != nil {
			return err
		}
		taken, err := f.tents.NamesTaken(ctx, tr.campA.ID, []string{"A-1"})
		if err != nil {
			return err
		}
		if len(sectors) != 0 || len(tents) != 0 || len(seasons) != 0 || len(taken) != 0 {
			t.Errorf("another tenant sees %d sectors, %d tents, %d seasons, %d names", len(sectors), len(tents), len(seasons), len(taken))
		}
		return nil
	})

	// Storing a row for another tenant is refused by row-level security.
	intruder, _ := domain.NewSector(id(), tr.tenant, "INT", "Intruder", t0)
	err := f.try(other, func(ctx context.Context) error { return f.sectors.Insert(ctx, intruder) })
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("inserting into another tenant: got %v, want a row-level security violation", err)
	}

	// Outside a tenant transaction the repositories do not work at all.
	if _, err := f.sectors.FindByID(ctx, tr.mina.ID); err == nil {
		t.Error("a repository answered outside a tenant transaction")
	}
}

// --- lists and scope ------------------------------------------------------------

func sectorNames(rows []*domain.Sector) (out []string) {
	for _, row := range rows {
		out = append(out, row.Name)
	}
	return out
}

func regionNames(rows []*domain.Region) (out []string) {
	for _, row := range rows {
		out = append(out, row.Name)
	}
	return out
}

func campNames(rows []*domain.Camp) (out []string) {
	for _, row := range rows {
		out = append(out, row.Name)
	}
	return out
}

func tentNames(rows []*domain.Tent) (out []string) {
	for _, row := range rows {
		out = append(out, row.Name)
	}
	return out
}

func wantNames(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// The lists must show exactly what scope.Set.Touches says, for every shape
// of scope: the SQL condition and the in-memory rule are one rule.
//
// The SQL compares a row with the node a grant names, not with the whole
// path the grant carries. The two agree because a grant cannot carry a path
// that is not the node's: its foreign keys are over the whole path, and a
// node never moves.
func TestListsFollowTheScope(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	const all = 100

	scopes := []struct {
		name                           string
		set                            scope.Set
		sectors, regions, camps, tents []string
	}{
		{"the whole company", scope.All(),
			[]string{"Mina", "Arafat"}, []string{"Türkiye", "Indonesia"}, []string{"Camp A", "Camp B", "Camp C"},
			[]string{"A-1", "A-2", "A-Kitchen", "B-1"}},
		{"nothing", scope.Set{}, nil, nil, nil, nil},
		{"the sector Mina", scope.Of(tr.mina.Path()),
			[]string{"Mina"}, []string{"Türkiye", "Indonesia"}, []string{"Camp A", "Camp B", "Camp C"},
			[]string{"A-1", "A-2", "A-Kitchen", "B-1"}},
		{"the sector Arafat", scope.Of(tr.arafat.Path()), []string{"Arafat"}, nil, nil, nil},
		{"the region Türkiye", scope.Of(tr.turkey.Path()),
			[]string{"Mina"}, []string{"Türkiye"}, []string{"Camp A", "Camp B"}, []string{"A-1", "A-2", "A-Kitchen", "B-1"}},
		{"the region Indonesia", scope.Of(tr.indonesia.Path()),
			[]string{"Mina"}, []string{"Indonesia"}, []string{"Camp C"}, nil},
		{"camp A", scope.Of(tr.campA.Path()),
			[]string{"Mina"}, []string{"Türkiye"}, []string{"Camp A"}, []string{"A-1", "A-2", "A-Kitchen"}},
		{"camp C", scope.Of(tr.campC.Path()),
			[]string{"Mina"}, []string{"Indonesia"}, []string{"Camp C"}, nil},
		{"the tent A-2", scope.Of(tr.a2.Path()),
			[]string{"Mina"}, []string{"Türkiye"}, []string{"Camp A"}, []string{"A-2"}},
		{"two tents of different camps", scope.Of(tr.a1.Path(), tr.b1.Path()),
			[]string{"Mina"}, []string{"Türkiye"}, []string{"Camp A", "Camp B"}, []string{"A-1", "B-1"}},
		{"a camp and another sector", scope.Of(tr.campC.Path(), tr.arafat.Path()),
			[]string{"Mina", "Arafat"}, []string{"Indonesia"}, []string{"Camp C"}, nil},
		{"a tent and its own camp", scope.Of(tr.a1.Path(), tr.campA.Path()),
			[]string{"Mina"}, []string{"Türkiye"}, []string{"Camp A"}, []string{"A-1", "A-2", "A-Kitchen"}},
		// Ids that exist nowhere, as a forged or stale grant would carry.
		{"a camp that does not exist", scope.Of(scope.Path{SectorID: id(), RegionID: id(), CampID: id()}), nil, nil, nil, nil},
	}
	for _, s := range scopes {
		f.in(tr.tenant, func(ctx context.Context) error {
			sectors, err := f.sectors.List(ctx, app.SectorFilter{Visible: s.set, Limit: all})
			if err != nil {
				return fmt.Errorf("sectors: %w", err)
			}
			regions, err := f.regions.List(ctx, app.RegionFilter{Visible: s.set, Limit: all})
			if err != nil {
				return fmt.Errorf("regions: %w", err)
			}
			camps, err := f.camps.List(ctx, app.CampFilter{Visible: s.set, Limit: all})
			if err != nil {
				return fmt.Errorf("camps: %w", err)
			}
			tents, err := f.tents.List(ctx, app.TentFilter{Visible: s.set, Limit: all})
			if err != nil {
				return fmt.Errorf("tents: %w", err)
			}
			wantNames(t, s.name+": sectors", sectorNames(sectors), s.sectors...)
			wantNames(t, s.name+": regions", regionNames(regions), s.regions...)
			wantNames(t, s.name+": camps", campNames(camps), s.camps...)
			wantNames(t, s.name+": tents", tentNames(tents), s.tents...)
			brief, err := f.tents.ListBrief(ctx, s.set)
			if err != nil {
				return err
			}
			names := make([]string, len(brief))
			for i, b := range brief {
				names[i] = b.Name
			}
			wantNames(t, s.name+": tents in short", names, s.tents...)

			// The same answer, node by node, from the rule itself.
			for _, sector := range []*domain.Sector{tr.mina, tr.arafat} {
				if got, want := slices.Contains(sectorNames(sectors), sector.Name), s.set.Touches(sector.Path()); got != want {
					t.Errorf("%s: sector %s listed = %t, Touches = %t", s.name, sector.Name, got, want)
				}
			}
			for _, camp := range []*domain.Camp{tr.campA, tr.campB, tr.campC} {
				if got, want := slices.Contains(campNames(camps), camp.Name), s.set.Touches(camp.Path()); got != want {
					t.Errorf("%s: camp %s listed = %t, Touches = %t", s.name, camp.Name, got, want)
				}
			}
			for _, tent := range []*domain.Tent{tr.a1, tr.a2, tr.kitchen, tr.b1} {
				if got, want := slices.Contains(tentNames(tents), tent.Name), s.set.Covers(tent.Path()); got != want {
					t.Errorf("%s: tent %s listed = %t, Covers = %t", s.name, tent.Name, got, want)
				}
			}
			return nil
		})
	}
}

func TestListFiltersAndPaging(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	next := f.season(tr.tenant, 2027)
	f.camp(tr.turkey, next, 9, "Camp A 2027")
	const all = 100

	f.in(tr.tenant, func(ctx context.Context) error {
		everything := scope.All()
		regions, _ := f.regions.List(ctx, app.RegionFilter{Visible: everything, SectorID: tr.arafat.ID, Limit: all})
		wantNames(t, "regions of Arafat", regionNames(regions))
		regions, _ = f.regions.List(ctx, app.RegionFilter{Visible: everything, SectorID: tr.mina.ID, Limit: all})
		wantNames(t, "regions of Mina", regionNames(regions), "Türkiye", "Indonesia")

		camps, _ := f.camps.List(ctx, app.CampFilter{Visible: everything, SeasonID: next.ID(), Limit: all})
		wantNames(t, "camps of 2027", campNames(camps), "Camp A 2027")
		camps, _ = f.camps.List(ctx, app.CampFilter{Visible: everything, SeasonID: tr.season.ID(), RegionID: tr.turkey.ID, Limit: all})
		wantNames(t, "camps of Türkiye in 2026", campNames(camps), "Camp A", "Camp B")
		camps, _ = f.camps.List(ctx, app.CampFilter{Visible: everything, SectorID: tr.arafat.ID, Limit: all})
		wantNames(t, "camps of Arafat", campNames(camps))

		tents, _ := f.tents.List(ctx, app.TentFilter{Visible: everything, Audience: domain.AudiencePublic, Limit: all})
		wantNames(t, "public tents", tentNames(tents), "A-Kitchen")
		tents, _ = f.tents.List(ctx, app.TentFilter{Visible: everything, CampID: tr.campA.ID, Audience: domain.AudiencePrivate, Limit: all})
		wantNames(t, "hajj tents of camp A", tentNames(tents), "A-1", "A-2")
		tents, _ = f.tents.List(ctx, app.TentFilter{Visible: everything, RegionID: tr.indonesia.ID, Limit: all})
		wantNames(t, "tents of Indonesia", tentNames(tents))
		tents, _ = f.tents.List(ctx, app.TentFilter{Visible: everything, SectorID: tr.mina.ID, Limit: all})
		wantNames(t, "tents of Mina", tentNames(tents), "A-1", "A-2", "A-Kitchen", "B-1")

		// A filter and a scope are both conditions: naming camp B while
		// scoped to camp A yields nothing.
		tents, err := f.tents.List(ctx, app.TentFilter{Visible: scope.Of(tr.campA.Path()), CampID: tr.campB.ID, Limit: all})
		if err != nil {
			return err
		}
		wantNames(t, "tents of camp B for someone scoped to camp A", tentNames(tents))

		// Paging: creation order, the cursor excluded.
		first, _ := f.tents.List(ctx, app.TentFilter{Visible: everything, Limit: 3})
		wantNames(t, "first page", tentNames(first), "A-1", "A-2", "A-Kitchen")
		second, _ := f.tents.List(ctx, app.TentFilter{Visible: everything, After: first[2].ID, Limit: 3})
		wantNames(t, "second page", tentNames(second), "B-1")
		scoped, _ := f.tents.List(ctx, app.TentFilter{Visible: scope.Of(tr.campA.Path()), After: tr.a1.ID, Limit: 1})
		wantNames(t, "a scoped page", tentNames(scoped), "A-2")
		sectors, _ := f.sectors.List(ctx, app.SectorFilter{Visible: everything, After: tr.mina.ID, Limit: all})
		wantNames(t, "sectors after Mina", sectorNames(sectors), "Arafat")
		return nil
	})
}

// --- import -------------------------------------------------------------------

func TestInsertAll(t *testing.T) {
	f := setup(t)
	tr := f.tree()

	rows := []domain.TentAttributes{hajjTent("C-1"), publicTent(90, "C-Clinic", "clinic"), privateTent(2, "C-2")}
	tents, err := domain.NewTents(tr.campC, placeOf(tr.mina, tr.indonesia, tr.campC), rows, func() (uuid.UUID, error) { return uuid.NewV7() }, t0)
	if err != nil {
		t.Fatal(err)
	}
	f.in(tr.tenant, func(ctx context.Context) error { return f.tents.InsertAll(ctx, tents) })
	f.in(tr.tenant, func(ctx context.Context) error {
		for _, want := range tents {
			got, err := f.tents.FindByID(ctx, want.ID)
			if err != nil {
				return fmt.Errorf("tent %s: %w", want.Name, err)
			}
			if got.ID != want.ID || got.Code != want.Code || got.Name != want.Name || got.Audience != want.Audience {
				t.Errorf("imported tent:\n got %+v\nwant %+v", got, want)
			}
		}
		return nil
	})

	// One clash stores nothing, not even on its own outside a use case.
	more, _ := domain.NewTents(tr.campC, placeOf(tr.mina, tr.indonesia, tr.campC), []domain.TentAttributes{hajjTent("C-3"), hajjTent("c-1"), hajjTent("C-4")},
		func() (uuid.UUID, error) { return uuid.NewV7() }, t0)
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.tents.InsertAll(ctx, more) }); !errors.Is(err, domain.ErrTentNameTaken) {
		t.Errorf("an import with a taken name: %v", err)
	}
	f.in(tr.tenant, func(ctx context.Context) error {
		stored, err := f.tents.List(ctx, app.TentFilter{Visible: scope.All(), CampID: tr.campC.ID, Limit: 100})
		if err != nil {
			return err
		}
		wantNames(t, "tents of camp C after a refused import", tentNames(stored), "C-1", "C-Clinic", "C-2")

		taken, err := f.tents.NamesTaken(ctx, tr.campC.ID, []string{"c-1", "C-9", "C-CLINIC", "A-1"})
		if err != nil {
			return err
		}
		slices.Sort(taken)
		// As stored, and only this camp's: A-1 is a tent of camp A.
		wantNames(t, "names taken", taken, "C-1", "C-Clinic")
		none, err := f.tents.NamesTaken(ctx, tr.campC.ID, nil)
		if err != nil || len(none) != 0 {
			t.Errorf("no names asked: %v, %v", none, err)
		}
		return nil
	})

	// A camp deleted in the meantime.
	gone, _ := domain.NewTents(&domain.Camp{ID: id(), TenantID: tr.tenant, SectorID: tr.mina.ID, RegionID: tr.turkey.ID, Number: 1},
		domain.TentPlace{SectorCode: "MNA", RegionCode: "TUR", CampNumber: 1},
		[]domain.TentAttributes{hajjTent("x")}, func() (uuid.UUID, error) { return uuid.NewV7() }, t0)
	if err := f.try(tr.tenant, func(ctx context.Context) error { return f.tents.InsertAll(ctx, gone) }); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("an import into a camp that is gone: %v", err)
	}
}

func TestThingsInTents(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	rows := []domain.TentAttributes{privateTent(1, "C-1"), privateTent(2, "C-2"), privateTent(3, "C-3")}
	rows[0].Scene3D = &domain.Scene3D{ModelRef: "A1", Position: [3]float64{12.5, 0, -3}, HasPosition: true, RotationY: 90}
	tents, err := domain.NewTents(tr.campC, placeOf(tr.mina, tr.indonesia, tr.campC), rows, func() (uuid.UUID, error) { return uuid.NewV7() }, t0)
	if err != nil {
		t.Fatal(err)
	}
	same := domain.Items{"sofa_beds": 20, "carpet_m2": 64, "cooling_btu": 412500}
	var ids map[int]uuid.UUID
	f.in(tr.tenant, func(ctx context.Context) error {
		if err := f.tents.InsertAll(ctx, tents); err != nil {
			return err
		}
		if ids, err = f.tents.LockNumbers(ctx, tr.campC.ID); err != nil {
			return err
		}
		return f.tents.ReplaceItems(ctx, map[uuid.UUID]domain.Items{ids[1]: {"door": 9}, ids[2]: same})
	})
	f.in(tr.tenant, func(ctx context.Context) error {
		return f.tents.ReplaceItems(ctx, map[uuid.UUID]domain.Items{ids[1]: same})
	})
	f.in(tr.tenant, func(ctx context.Context) error {
		site, err := f.tents.Site(ctx, scope.All())
		if err != nil {
			return err
		}
		if len(site.Sets) != 2 {
			t.Errorf("%d different lists, want the shared one and the empty one: %v", len(site.Sets), site.Sets)
		}
		seen := 0
		for _, tent := range site.Tents {
			if tent.CampID != tr.campC.ID {
				continue
			}
			seen++
			want := same
			if tent.Number == 3 {
				want = domain.Items{}
			}
			if !maps.Equal(site.Sets[tent.Set], want) {
				t.Errorf("tent %d holds %v", tent.Number, site.Sets[tent.Set])
			}
			if tent.Number == 1 && (!slices.Equal(tent.Position, []float64{12.5, 0, -3}) || tent.RotationY != 90) || tent.Number == 2 && tent.Position != nil {
				t.Errorf("tent %d stands at %v, turned by %v", tent.Number, tent.Position, tent.RotationY)
			}
		}
		if seen != 3 {
			t.Errorf("%d tents of camp C", seen)
		}
		held, err := f.tents.Items(ctx, ids[1])
		if err != nil || !maps.Equal(held, same) {
			t.Errorf("held %v, %v", held, err)
		}
		return nil
	})
	// A removed tent takes the list with it, and another company reaches none.
	f.in(uuid.New(), func(ctx context.Context) error {
		if held, err := f.tents.Items(ctx, ids[1]); err != nil || len(held) != 0 {
			t.Errorf("another company sees %v, %v", held, err)
		}
		return f.tents.ReplaceItems(ctx, map[uuid.UUID]domain.Items{ids[1]: {"door": 1}})
	})
	f.in(tr.tenant, func(ctx context.Context) error {
		if held, _ := f.tents.Items(ctx, ids[1]); !maps.Equal(held, same) {
			t.Errorf("another company changed the list to %v", held)
		}
		if err := f.tents.Delete(ctx, ids[1]); err != nil {
			return err
		}
		if held, err := f.tents.Items(ctx, ids[1]); err != nil || len(held) != 0 {
			t.Errorf("a removed tent still holds %v, %v", held, err)
		}
		return nil
	})
}

func TestInsertAllOfAWholeCamp(t *testing.T) {
	f := setup(t)
	tr := f.tree()

	rows := make([]domain.TentAttributes, domain.MaxImportSize)
	for i := range rows {
		if i%10 == 0 {
			rows[i] = publicTent(i+1, fmt.Sprintf("T-%04d", i), "toilet")
		} else {
			rows[i] = privateTent(i+1, fmt.Sprintf("T-%04d", i))
		}
	}
	tents, err := domain.NewTents(tr.campC, placeOf(tr.mina, tr.indonesia, tr.campC), rows, func() (uuid.UUID, error) { return uuid.NewV7() }, t0)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	f.in(tr.tenant, func(ctx context.Context) error { return f.tents.InsertAll(ctx, tents) })
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("importing %d tents took %s", len(tents), took)
	}

	f.in(tr.tenant, func(ctx context.Context) error {
		// Walk every page: nothing lost, nothing twice, in order.
		var (
			seen   int
			cursor uuid.UUID
		)
		for {
			page, err := f.tents.List(ctx, app.TentFilter{Visible: scope.Of(tr.campC.Path()), After: cursor, Limit: 1000})
			if err != nil {
				return err
			}
			if len(page) == 0 {
				break
			}
			for i, tent := range page {
				if want := fmt.Sprintf("T-%04d", seen+i); tent.Name != want {
					t.Fatalf("tent %d is %s, want %s", seen+i, tent.Name, want)
				}
			}
			seen += len(page)
			cursor = page[len(page)-1].ID
		}
		if seen != domain.MaxImportSize {
			t.Errorf("listed %d tents, want %d", seen, domain.MaxImportSize)
		}
		return nil
	})
}

func TestThePlanOfACampIsKept(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	camp := *tr.campA
	want := domain.CampPlan{Pilgrims: 1, OfficialPlaces: 2, PackageClass: 3, GroundM2: 4, Square: "5", Transport: "regular", BuiltBy: "contractor", HandoverPaper: true}
	f.in(tr.tenant, func(ctx context.Context) error {
		if err := camp.SetPlan(want, t0); err != nil {
			return err
		}
		if err := f.camps.Update(ctx, &camp); err != nil {
			return err
		}
		got, err := f.camps.FindByID(ctx, camp.ID)
		if err == nil && got.Plan != want {
			t.Errorf("read back %+v", got.Plan)
		}
		return err
	})
}

func TestTheLogoOfAContractorStaysWhenItsDetailsChange(t *testing.T) {
	f := setup(t)
	tenant, other := pgtest.NewTenant(t), pgtest.NewTenant(t)
	repo := postgres.NewContractorRepository(f.db)
	c, err := domain.NewContractor(id(), tenant, "Al Baddad", "active", t0)
	if err != nil {
		t.Fatal(err)
	}
	f.in(tenant, func(ctx context.Context) error {
		if err := repo.Insert(ctx, c); err != nil {
			return err
		}
		withLogo := *c
		withLogo.ReplaceLogo("some/key.png", t0)
		if err := repo.UpdateLogo(ctx, &withLogo); err != nil {
			return err
		}
		// Read before the logo came: it must not take it away.
		if err := c.Update("Al Baddad Cooling", "active", t0); err != nil {
			return err
		}
		if err := repo.Update(ctx, c); err != nil {
			return err
		}
		got, err := repo.FindByID(ctx, c.ID)
		if err == nil && (got.LogoKey != "some/key.png" || got.Name != "Al Baddad Cooling") {
			t.Errorf("read back %+v", got)
		}
		return err
	})
	f.in(other, func(ctx context.Context) error {
		if err := repo.UpdateLogo(ctx, c); !errors.Is(err, domain.ErrContractorNotFound) {
			t.Errorf("another company changed the logo: %v", err)
		}
		return nil
	})
}
