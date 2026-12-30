package app_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/topologytest"
)

// world is the topology module wired to in-memory stores, with one company
// whose tree is set up the way most tests need it:
//
//	Mina ── Türkiye ── Camp A ── A-1, A-2, A-Kitchen
//	     │          └─ Camp B ── B-1
//	     └─ Indonesia ── Camp C
//	Arafat
type world struct {
	t       *testing.T
	store   *topologytest.Store
	now     time.Time
	seasons *app.Seasons
	sectors *app.Sectors
	regions *app.Regions
	camps   *app.Camps
	tents   *app.Tents
	locator *app.Locator

	tenant uuid.UUID
	season *domain.Season

	mina, arafat            *domain.Sector
	turkey, indonesia       *domain.Region
	campA, campB, campC     *domain.Camp
	a1, a2, kitchen, b1     *domain.Tent
	admin, gpm              context.Context
	minaGM, arafatGM        context.Context
	managerA, watcherA      context.Context
	amirA1, nobody, outside context.Context
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, store: topologytest.NewStore(), now: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC), tenant: uuid.New()}
	clock := func() time.Time { return w.now }
	s := w.store
	w.seasons = app.NewSeasons(s, s.Seasons(), s.Audit(), clock)
	w.sectors = app.NewSectors(s, s.Sectors(), s.Tents(), s.Audit(), clock)
	w.regions = app.NewRegions(s, s.Sectors(), s.Regions(), s.Tents(), s.Audit(), clock)
	w.camps = app.NewCamps(s, s.Regions(), s.Seasons(), s.Camps(), s.Tents(), s.Audit(), clock)
	w.tents = app.NewTents(s, s.Camps(), s.Sectors(), s.Regions(), s.Contractors(), s.Seasons(), s.Tents(), s.Audit(), clock)
	w.locator = app.NewLocator(s.Sectors(), s.Regions(), s.Camps(), s.Tents())

	w.admin = w.as(w.tenant, authz.Grant{Level: 0, FullAccess: true, Kind: scope.Company})
	w.gpm = w.as(w.tenant, authz.Grant{Level: 10, Kind: scope.Company, Permissions: []authz.Permission{authz.TopologyManage, authz.SeasonManage}})

	var err error
	if w.season, err = w.seasons.Create(w.admin, 2026, season2026()); err != nil {
		t.Fatalf("season: %v", err)
	}
	w.mina, w.arafat = w.sector("MNA", "Mina"), w.sector("ARF", "Arafat")
	w.turkey, w.indonesia = w.region(w.mina, "TUR", "Türkiye", "TR"), w.region(w.mina, "IDN", "Indonesia", "ID")
	w.campA, w.campB, w.campC = w.camp(w.turkey, 1, "Camp A"), w.camp(w.turkey, 2, "Camp B"), w.camp(w.indonesia, 1, "Camp C")
	w.a1, w.a2 = w.tent(w.campA, privateTent(1, "A-1")), w.tent(w.campA, privateTent(2, "A-2"))
	w.kitchen = w.tent(w.campA, publicTent(3, "A-Kitchen", "food"))
	w.b1 = w.tent(w.campB, privateTent(1, "B-1"))

	manage := []authz.Permission{authz.TopologyManage, authz.SeasonManage}
	w.minaGM = w.as(w.tenant, authz.Grant{Level: 20, Kind: scope.Sector, Path: w.mina.Path(), Permissions: manage})
	w.arafatGM = w.as(w.tenant, authz.Grant{Level: 20, Kind: scope.Sector, Path: w.arafat.Path(), Permissions: manage})
	w.managerA = w.as(w.tenant, authz.Grant{Level: 40, Kind: scope.Camp, Path: w.campA.Path(), Permissions: manage})
	w.watcherA = w.as(w.tenant, authz.Grant{Level: 45, Kind: scope.Camp, Path: w.campA.Path(), Permissions: []authz.Permission{authz.QMSIssueCreate}})
	w.amirA1 = w.as(w.tenant, authz.Grant{Level: 50, Kind: scope.Tent, Path: w.a1.Path(), Permissions: []authz.Permission{authz.ChecklistSubmit}})
	w.nobody = w.as(w.tenant)
	// The administrator of another company, who knows every id of this one.
	w.outside = w.as(uuid.New(), authz.Grant{Level: 0, FullAccess: true, Kind: scope.Company})
	return w
}

// as returns the context of a request by a user of the tenant holding the grants.
func (w *world) as(tenantID uuid.UUID, grants ...authz.Grant) context.Context {
	for i := range grants {
		grants[i].RoleID = uuid.New()
	}
	return authz.With(context.Background(), authz.NewPrincipal(uuid.New(), tenantID, uuid.New(), grants))
}

func (w *world) sector(code, name string) *domain.Sector {
	w.t.Helper()
	got, err := w.sectors.Create(w.admin, code, name)
	if err != nil {
		w.t.Fatalf("sector %s: %v", name, err)
	}
	return got.Node
}

func (w *world) region(sector *domain.Sector, code, name, country string) *domain.Region {
	w.t.Helper()
	got, err := w.regions.Create(w.admin, sector.ID, domain.RegionAttributes{Code: code, Name: name, CountryCode: country}, nil)
	if err != nil {
		w.t.Fatalf("region %s: %v", name, err)
	}
	return got.Node
}

func (w *world) camp(region *domain.Region, number int, name string) *domain.Camp {
	w.t.Helper()
	got, err := w.camps.Create(w.admin, app.NewCamp{RegionID: region.ID, SeasonID: w.season.ID(), Number: number, Name: name})
	if err != nil {
		w.t.Fatalf("camp %s: %v", name, err)
	}
	return got.Node
}

func (w *world) tent(camp *domain.Camp, attrs domain.TentAttributes) *domain.Tent {
	w.t.Helper()
	got, err := w.tents.Create(w.admin, camp.ID, attrs)
	if err != nil {
		w.t.Fatalf("tent %s: %v", attrs.Name, err)
	}
	return got.Node
}

// closeSeason runs the season to its end.
func (w *world) closeSeason() {
	w.t.Helper()
	if _, err := w.seasons.Activate(w.admin, w.season.ID()); err != nil {
		w.t.Fatalf("activate: %v", err)
	}
	if _, err := w.seasons.Close(w.admin, w.season.ID()); err != nil {
		w.t.Fatalf("close: %v", err)
	}
}

// audited returns the actions recorded since mark.
func (w *world) audited(mark int) []string {
	return w.store.Audit().Actions(w.tenant)[mark:]
}

func (w *world) mark() int { return len(w.store.Audit().Actions(w.tenant)) }

func season2026() domain.SeasonAttributes {
	return domain.SeasonAttributes{Name: "Hajj 1447", StartsOn: "2026-05-01", EndsOn: "2026-06-30", Phase: "pre"}
}

func ptr(n int) *int { return &n }

func privateTent(number int, name string) domain.TentAttributes {
	return domain.TentAttributes{
		Number: number, Name: name, Audience: "private", Category: "pilgrim_accommodation",
		Status: "planned", ServiceClass: "standard", QualityGrade: "C",
	}
}

func publicTent(number int, name, kind string) domain.TentAttributes {
	return domain.TentAttributes{
		Number: number, Name: name, Audience: "public", Category: kind, Status: "planned",
		PublicKind: kind, MaxCapacity: ptr(200), OpensAt: "05:00", ClosesAt: "23:30",
	}
}

var nextTentNumber = 100

// hajjTent builds a private tent with a fresh number for call sites that only
// care about the name.
func hajjTent(name string) domain.TentAttributes {
	nextTentNumber++
	return privateTent(nextTentNumber, name)
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	e, ok := apperr.As(err)
	if !ok {
		t.Fatalf("not an application error: %v", err)
	}
	return e.Fields
}

func names[T any](page app.Page[app.Seen[T]], name func(T) string) []string {
	out := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		label := name(item.Node)
		if !item.InScope {
			label += " (context)"
		}
		out = append(out, label)
	}
	slices.Sort(out)
	return out
}

func sectorName(s *domain.Sector) string { return s.Name }
func regionName(r *domain.Region) string { return r.Name }
func campName(c *domain.Camp) string     { return c.Name }
func tentName(t *domain.Tent) string     { return t.Name }

func wantNames(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// --- seasons ------------------------------------------------------------------

func TestSeasonsAreManagedCompanyWide(t *testing.T) {
	w := newWorld(t)
	attrs := domain.SeasonAttributes{Name: "Hajj 1448", StartsOn: "2027-04-20", EndsOn: "2027-06-15"}

	// A sector's general manager holds season.manage, but on a sector: a
	// season is not theirs alone to change.
	for name, ctx := range map[string]context.Context{"a sector GM": w.minaGM, "a camp manager": w.managerA, "a user without roles": w.nobody} {
		if _, err := w.seasons.Create(ctx, 2027, attrs); !errors.Is(err, scope.ErrOutOfScope) {
			t.Errorf("%s created a season: %v", name, err)
		}
		if _, err := w.seasons.Update(ctx, w.season.ID(), season2026()); !errors.Is(err, scope.ErrOutOfScope) {
			t.Errorf("%s changed a season: %v", name, err)
		}
		if _, err := w.seasons.Activate(ctx, w.season.ID()); !errors.Is(err, scope.ErrOutOfScope) {
			t.Errorf("%s activated a season: %v", name, err)
		}
		if err := w.seasons.Delete(ctx, w.season.ID()); !errors.Is(err, scope.ErrOutOfScope) {
			t.Errorf("%s deleted a season: %v", name, err)
		}
		// Everyone reads them: everything else is read per season.
		if got, err := w.seasons.List(ctx); err != nil || len(got) != 1 {
			t.Errorf("%s lists %d seasons, %v", name, len(got), err)
		}
		if _, err := w.seasons.Get(ctx, w.season.ID()); err != nil {
			t.Errorf("%s cannot read the season: %v", name, err)
		}
	}

	mark := w.mark()
	next, err := w.seasons.Create(w.gpm, 2027, attrs)
	if err != nil {
		t.Fatalf("the GPM could not plan a season: %v", err)
	}
	if s := next.Snapshot(); s.TenantID != w.tenant || s.Status != domain.SeasonPlanned || s.Phase != domain.PhasePre {
		t.Errorf("unexpected season: %+v", s)
	}
	_, err = w.seasons.Create(w.gpm, 2027, attrs)
	wantErr(t, err, domain.ErrSeasonYearTaken)
	_, err = w.seasons.Create(w.gpm, 2028, domain.SeasonAttributes{Name: "x"})
	wantErr(t, err, domain.ErrSeasonInvalid)

	listed, err := w.seasons.List(w.nobody)
	if err != nil || len(listed) != 2 || listed[0].Snapshot().Year != 2027 {
		t.Errorf("seasons must be listed latest first: %v, %v", listed, err)
	}
	if got := w.audited(mark); !slices.Equal(got, []string{"season.created"}) {
		t.Errorf("audited %v: refused attempts must leave no entry", got)
	}
}

func TestOneSeasonIsActiveAtATime(t *testing.T) {
	w := newWorld(t)
	next, err := w.seasons.Create(w.admin, 2027, domain.SeasonAttributes{Name: "Hajj 1448", StartsOn: "2027-04-20", EndsOn: "2027-06-15"})
	if err != nil {
		t.Fatal(err)
	}
	mark := w.mark()

	active, err := w.seasons.Activate(w.admin, w.season.ID())
	if err != nil || active.Status() != domain.SeasonActive {
		t.Fatalf("activate: %v", err)
	}
	_, err = w.seasons.Activate(w.admin, next.ID())
	wantErr(t, err, domain.ErrSeasonAlreadyActive)
	if got, _ := w.seasons.Get(w.admin, next.ID()); got.Status() != domain.SeasonPlanned {
		t.Errorf("a refused activation left the season %s", got.Status())
	}
	_, err = w.seasons.Close(w.admin, next.ID())
	wantErr(t, err, domain.ErrSeasonTransition)

	running := season2026()
	running.Phase = "pro"
	if got, err := w.seasons.Update(w.admin, w.season.ID(), running); err != nil || got.Snapshot().Phase != domain.PhasePro {
		t.Errorf("moving the season on to the pilgrimage: %v", err)
	}
	if _, err := w.seasons.Close(w.admin, w.season.ID()); err != nil {
		t.Fatalf("close: %v", err)
	}
	// Now the next one can start.
	if _, err := w.seasons.Activate(w.admin, next.ID()); err != nil {
		t.Errorf("activating the next season after the close: %v", err)
	}
	// Closed is final.
	_, err = w.seasons.Update(w.admin, w.season.ID(), season2026())
	wantErr(t, err, domain.ErrSeasonClosed)
	_, err = w.seasons.Activate(w.admin, w.season.ID())
	wantErr(t, err, domain.ErrSeasonTransition)
	wantErr(t, w.seasons.Delete(w.admin, w.season.ID()), domain.ErrSeasonClosed)

	want := []string{"season.activated", "season.updated", "season.closed", "season.activated"}
	if got := w.audited(mark); !slices.Equal(got, want) {
		t.Errorf("audited %v, want %v", got, want)
	}
}

func TestDeleteSeason(t *testing.T) {
	w := newWorld(t)
	// It has camps.
	wantErr(t, w.seasons.Delete(w.admin, w.season.ID()), domain.ErrSeasonInUse)

	empty, err := w.seasons.Create(w.admin, 2027, domain.SeasonAttributes{Name: "Hajj 1448", StartsOn: "2027-04-20", EndsOn: "2027-06-15"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.seasons.Delete(w.admin, empty.ID()); err != nil {
		t.Fatalf("deleting a season nothing was set up for: %v", err)
	}
	_, err = w.seasons.Get(w.admin, empty.ID())
	wantErr(t, err, domain.ErrSeasonNotFound)
	wantErr(t, w.seasons.Delete(w.admin, uuid.New()), domain.ErrSeasonNotFound)
}

// --- building the tree --------------------------------------------------------

func TestBuildingTheTreeIsAudited(t *testing.T) {
	w := newWorld(t)
	got := w.store.Audit().Actions(w.tenant)
	want := []string{
		"season.created", "sector.created", "sector.created", "region.created", "region.created",
		"camp.created", "camp.created", "camp.created", "tent.created", "tent.created", "tent.created", "tent.created",
	}
	if !slices.Equal(got, want) {
		t.Errorf("audited %v\nwant %v", got, want)
	}
	for _, record := range w.store.Audit().Records(w.tenant) {
		if record.EntityID == uuid.Nil || record.After == nil || record.Actor.ID == uuid.Nil || !record.At.Equal(w.now) {
			t.Errorf("incomplete audit entry: %+v", record)
		}
	}
	if w.a1.Path() != (scope.Path{SectorID: w.mina.ID, RegionID: w.turkey.ID, CampID: w.campA.ID, TentID: w.a1.ID}) {
		t.Errorf("the tent does not know its place: %+v", w.a1.Path())
	}
}

func TestNamesAreUniqueAmongSiblings(t *testing.T) {
	w := newWorld(t)

	_, err := w.sectors.Create(w.admin, "MIN", "MINA")
	wantErr(t, err, domain.ErrSectorNameTaken)
	_, err = w.sectors.Rename(w.admin, w.arafat.ID, " mina ")
	wantErr(t, err, domain.ErrSectorNameTaken)

	_, err = w.regions.Create(w.admin, w.mina.ID, domain.RegionAttributes{Code: "TUR", Name: "türkiye", CountryCode: "TR"}, nil)
	wantErr(t, err, domain.ErrRegionNameTaken)
	// The same name in another sector is another region.
	if _, err := w.regions.Create(w.admin, w.arafat.ID, domain.RegionAttributes{Code: "TUR2", Name: "Türkiye", CountryCode: "TR"}, nil); err != nil {
		t.Errorf("a region of the same name in another sector: %v", err)
	}

	_, err = w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "camp a"})
	wantErr(t, err, domain.ErrCampNameTaken)
	_, err = w.camps.Rename(w.admin, w.campB.ID, "Camp A")
	wantErr(t, err, domain.ErrCampNameTaken)
	// Next year's camp may carry this year's name.
	next, err := w.seasons.Create(w.admin, 2027, domain.SeasonAttributes{Name: "Hajj 1448", StartsOn: "2027-04-20", EndsOn: "2027-06-15"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: next.ID(), Number: 99, Name: "Camp A"}); err != nil {
		t.Errorf("a camp of the same name in another season: %v", err)
	}

	_, err = w.tents.Create(w.admin, w.campA.ID, hajjTent("a-1"))
	wantErr(t, err, domain.ErrTentNameTaken)
	_, err = w.tents.Update(w.admin, w.a2.ID, hajjTent("A-1"))
	wantErr(t, err, domain.ErrTentNameTaken)
	if _, err := w.tents.Create(w.admin, w.campB.ID, hajjTent("A-1")); err != nil {
		t.Errorf("a tent of the same name in another camp: %v", err)
	}
	// Keeping one's own name is not a clash.
	if _, err := w.tents.Update(w.admin, w.a1.ID, hajjTent("A-1")); err != nil {
		t.Errorf("updating a tent without renaming it: %v", err)
	}
}

func TestValidationReachesTheCaller(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()

	_, err := w.sectors.Create(w.admin, "XX", " ")
	wantErr(t, err, domain.ErrSectorInvalid)
	_, err = w.regions.Create(w.admin, w.mina.ID, domain.RegionAttributes{Code: "BAD", Name: "Pakistan", CountryCode: "PAK"}, nil)
	wantErr(t, err, domain.ErrRegionInvalid)
	_, err = w.regions.Update(w.admin, w.turkey.ID, domain.RegionAttributes{Code: "TUR", Name: "", CountryCode: "TR"})
	wantErr(t, err, domain.ErrRegionInvalid)
	_, err = w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: ""})
	wantErr(t, err, domain.ErrCampInvalid)
	_, err = w.tents.Create(w.admin, w.campA.ID, domain.TentAttributes{Number: 9, Name: "x", Audience: "private", Category: "pilgrim_accommodation", Status: "planned"})
	wantErr(t, err, domain.ErrTentInvalid)
	_, err = w.tents.Update(w.admin, w.a1.ID, domain.TentAttributes{Number: 1, Name: "A-1", Audience: "private", Category: "pilgrim_accommodation", Status: "planned"})
	wantErr(t, err, domain.ErrTentInvalid)

	// What a camp hangs on must exist.
	_, err = w.camps.Create(w.admin, app.NewCamp{RegionID: uuid.New(), SeasonID: w.season.ID(), Number: 99, Name: "x"})
	wantErr(t, err, domain.ErrRegionNotFound)
	_, err = w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: uuid.New(), Number: 99, Name: "x"})
	wantErr(t, err, domain.ErrSeasonNotFound)
	_, err = w.regions.Create(w.admin, uuid.New(), domain.RegionAttributes{Code: "XX", Name: "x", CountryCode: "TR"}, nil)
	wantErr(t, err, domain.ErrSectorNotFound)
	_, err = w.tents.Create(w.admin, uuid.New(), hajjTent("x"))
	wantErr(t, err, domain.ErrCampNotFound)

	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("refused changes were audited: %v", got)
	}
}

// --- scope: who may change what -------------------------------------------------

func TestOnlyTheWholeCompanyGetsNewSectors(t *testing.T) {
	w := newWorld(t)
	for name, ctx := range map[string]context.Context{
		"a sector GM": w.minaGM, "a camp manager": w.managerA, "an amir": w.amirA1, "a user without roles": w.nobody,
	} {
		if _, err := w.sectors.Create(ctx, "MUZ", "Muzdalifah"); !errors.Is(err, scope.ErrOutOfScope) {
			t.Errorf("%s created a sector: %v", name, err)
		}
	}
	if _, err := w.sectors.Create(w.gpm, "MUZ", "Muzdalifah"); err != nil {
		t.Errorf("the GPM could not create a sector: %v", err)
	}
}

func TestChangesStayInsideTheCallersSubtree(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()
	indonesia := domain.RegionAttributes{Code: "IDN", Name: "Endonezya", CountryCode: "ID"}

	// The general manager of Mina runs everything below Mina.
	if _, err := w.sectors.Rename(w.minaGM, w.mina.ID, "Mina 1"); err != nil {
		t.Errorf("renaming one's own sector: %v", err)
	}
	if _, err := w.regions.Create(w.minaGM, w.mina.ID, domain.RegionAttributes{Code: "PAK", Name: "Pakistan", CountryCode: "PK"}, nil); err != nil {
		t.Errorf("a region in one's own sector: %v", err)
	}
	if _, err := w.regions.Update(w.minaGM, w.indonesia.ID, indonesia); err != nil {
		t.Errorf("a region of one's own sector: %v", err)
	}
	if _, err := w.camps.Create(w.minaGM, app.NewCamp{RegionID: w.indonesia.ID, SeasonID: w.season.ID(), Number: 99, Name: "Camp D"}); err != nil {
		t.Errorf("a camp below one's own sector: %v", err)
	}
	if _, err := w.tents.Update(w.minaGM, w.b1.ID, hajjTent("B-01")); err != nil {
		t.Errorf("a tent below one's own sector: %v", err)
	}
	want := []string{"sector.updated", "region.created", "region.updated", "camp.created", "tent.updated"}
	if got := w.audited(mark); !slices.Equal(got, want) {
		t.Errorf("audited %v, want %v", got, want)
	}
	mark = w.mark()

	// Arafat is another sector. To the manager of Mina it does not exist,
	// and neither does it to anyone below.
	type attempt struct {
		name string
		do   func(ctx context.Context) error
		want error
	}
	sideways := []attempt{
		{"rename the other sector", func(ctx context.Context) error { _, err := w.sectors.Rename(ctx, w.arafat.ID, "Mine"); return err }, domain.ErrSectorNotFound},
		{"delete the other sector", func(ctx context.Context) error { return w.sectors.Delete(ctx, w.arafat.ID) }, domain.ErrSectorNotFound},
		{"add a region to the other sector", func(ctx context.Context) error {
			_, err := w.regions.Create(ctx, w.arafat.ID, domain.RegionAttributes{Code: "MIN", Name: "Mine", CountryCode: "TR"}, nil)
			return err
		}, domain.ErrSectorNotFound},
	}
	for _, a := range sideways {
		for who, ctx := range map[string]context.Context{"the GM of Mina": w.minaGM, "the manager of camp A": w.managerA} {
			if err := a.do(ctx); !errors.Is(err, a.want) {
				t.Errorf("%s tried to %s: got %v, want %v", who, a.name, err, a.want)
			}
		}
	}

	// The manager of camp A: camp A and its tents, nothing else.
	if _, err := w.camps.Rename(w.managerA, w.campA.ID, "Camp Alpha"); err != nil {
		t.Errorf("renaming one's own camp: %v", err)
	}
	if _, err := w.tents.Create(w.managerA, w.campA.ID, hajjTent("A-3")); err != nil {
		t.Errorf("a tent in one's own camp: %v", err)
	}
	if _, err := w.tents.Update(w.managerA, w.a1.ID, hajjTent("A-01")); err != nil {
		t.Errorf("a tent of one's own camp: %v", err)
	}
	mark = w.mark()

	denied := []attempt{
		// With a sibling camp's id, which a manager may well know.
		{"rename camp B", func(ctx context.Context) error { _, err := w.camps.Rename(ctx, w.campB.ID, "Mine"); return err }, domain.ErrCampNotFound},
		{"delete camp B", func(ctx context.Context) error { return w.camps.Delete(ctx, w.campB.ID) }, domain.ErrCampNotFound},
		{"add a tent to camp B", func(ctx context.Context) error { _, err := w.tents.Create(ctx, w.campB.ID, hajjTent("x")); return err }, domain.ErrCampNotFound},
		{"import tents into camp B", func(ctx context.Context) error {
			_, err := w.tents.Import(ctx, w.campB.ID, []domain.TentAttributes{hajjTent("x")})
			return err
		}, domain.ErrCampNotFound},
		{"change a tent of camp B", func(ctx context.Context) error { _, err := w.tents.Update(ctx, w.b1.ID, hajjTent("x")); return err }, domain.ErrTentNotFound},
		{"delete a tent of camp B", func(ctx context.Context) error { return w.tents.Delete(ctx, w.b1.ID) }, domain.ErrTentNotFound},
		{"change the other region", func(ctx context.Context) error {
			_, err := w.regions.Update(ctx, w.indonesia.ID, indonesia)
			return err
		}, domain.ErrRegionNotFound},
		{"add a camp to the other region", func(ctx context.Context) error {
			_, err := w.camps.Create(ctx, app.NewCamp{RegionID: w.indonesia.ID, SeasonID: w.season.ID(), Number: 99, Name: "Mine"})
			return err
		}, domain.ErrRegionNotFound},

		// Upwards: the camp's own region and sector are visible, as
		// context. Seeing is not managing.
		{"rename the sector above", func(ctx context.Context) error { _, err := w.sectors.Rename(ctx, w.mina.ID, "Mine"); return err }, scope.ErrOutOfScope},
		{"delete the sector above", func(ctx context.Context) error { return w.sectors.Delete(ctx, w.mina.ID) }, scope.ErrOutOfScope},
		{"change the region above", func(ctx context.Context) error {
			_, err := w.regions.Update(ctx, w.turkey.ID, domain.RegionAttributes{Code: "MIN", Name: "Mine", CountryCode: "TR"})
			return err
		}, scope.ErrOutOfScope},
		{"delete the region above", func(ctx context.Context) error { return w.regions.Delete(ctx, w.turkey.ID) }, scope.ErrOutOfScope},
		{"add a region to the sector above", func(ctx context.Context) error {
			_, err := w.regions.Create(ctx, w.mina.ID, domain.RegionAttributes{Code: "MIN", Name: "Mine", CountryCode: "TR"}, nil)
			return err
		}, scope.ErrOutOfScope},
		{"add a camp to the region above", func(ctx context.Context) error {
			_, err := w.camps.Create(ctx, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "Mine"})
			return err
		}, scope.ErrOutOfScope},
	}
	for _, a := range denied {
		if err := a.do(w.managerA); !errors.Is(err, a.want) {
			t.Errorf("the manager of camp A tried to %s: got %v, want %v", a.name, err, a.want)
		}
	}

	// In scope without the permission: an inspector of camp A sees it all
	// and changes none of it; an amir does not even manage their own tent.
	for who, ctx := range map[string]context.Context{"an inspector of camp A": w.watcherA, "the amir of A-1": w.amirA1} {
		for name, do := range map[string]func() error{
			"rename camp A": func() error { _, err := w.camps.Rename(ctx, w.campA.ID, "Mine"); return err },
			"add a tent":    func() error { _, err := w.tents.Create(ctx, w.campA.ID, hajjTent("x")); return err },
			"import tents": func() error {
				_, err := w.tents.Import(ctx, w.campA.ID, []domain.TentAttributes{hajjTent("x")})
				return err
			},
			"change tent A-1": func() error { _, err := w.tents.Update(ctx, w.a1.ID, hajjTent("x")); return err },
			"delete tent A-1": func() error { return w.tents.Delete(ctx, w.a1.ID) },
			"delete camp A":   func() error { return w.camps.Delete(ctx, w.campA.ID) },
		} {
			if err := do(); !errors.Is(err, scope.ErrOutOfScope) {
				t.Errorf("%s tried to %s: got %v, want out of scope", who, name, err)
			}
		}
	}
	// The amir's tent is A-1; A-2 stands next to it and is not theirs to see.
	_, err := w.tents.Update(w.amirA1, w.a2.ID, hajjTent("x"))
	wantErr(t, err, domain.ErrTentNotFound)

	// A user without any role is refused everything, as if nothing existed.
	for name, do := range map[string]func() error{
		"rename a sector": func() error { _, err := w.sectors.Rename(w.nobody, w.mina.ID, "Mine"); return err },
		"change a region": func() error { _, err := w.regions.Update(w.nobody, w.turkey.ID, indonesia); return err },
		"rename a camp":   func() error { _, err := w.camps.Rename(w.nobody, w.campA.ID, "Mine"); return err },
		"change a tent":   func() error { _, err := w.tents.Update(w.nobody, w.a1.ID, hajjTent("x")); return err },
	} {
		if err := do(); apperr.KindOf(err) != apperr.KindNotFound {
			t.Errorf("a user without roles tried to %s: got %v, want not found", name, err)
		}
	}

	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("refused changes were audited: %v", got)
	}
	if got, _ := w.sectors.Get(w.admin, w.arafat.ID); got.Node.Name != "Arafat" {
		t.Errorf("a refused rename went through: %q", got.Node.Name)
	}
	if got, _ := w.camps.Get(w.admin, w.campB.ID); got.Node.Name != "Camp B" {
		t.Errorf("a refused rename went through: %q", got.Node.Name)
	}
}

// --- scope: who sees what -------------------------------------------------------

func TestListsShowTheCallersPartOfTheTree(t *testing.T) {
	w := newWorld(t)
	all := app.PageRequest{}

	type view struct {
		who                            string
		ctx                            context.Context
		sectors, regions, camps, tents []string
	}
	views := []view{
		{"an administrator", w.admin,
			[]string{"Mina", "Arafat"}, []string{"Türkiye", "Indonesia"}, []string{"Camp A", "Camp B", "Camp C"},
			[]string{"A-1", "A-2", "A-Kitchen", "B-1"}},
		{"the GM of Mina", w.minaGM,
			[]string{"Mina"}, []string{"Türkiye", "Indonesia"}, []string{"Camp A", "Camp B", "Camp C"},
			[]string{"A-1", "A-2", "A-Kitchen", "B-1"}},
		{"the GM of Arafat", w.arafatGM, []string{"Arafat"}, nil, nil, nil},
		// What lies above is shown as context, so the camp can be placed.
		{"the manager of camp A", w.managerA,
			[]string{"Mina (context)"}, []string{"Türkiye (context)"}, []string{"Camp A"}, []string{"A-1", "A-2", "A-Kitchen"}},
		{"an inspector of camp A", w.watcherA,
			[]string{"Mina (context)"}, []string{"Türkiye (context)"}, []string{"Camp A"}, []string{"A-1", "A-2", "A-Kitchen"}},
		{"the amir of A-1", w.amirA1,
			[]string{"Mina (context)"}, []string{"Türkiye (context)"}, []string{"Camp A (context)"}, []string{"A-1"}},
		{"a user without roles", w.nobody, nil, nil, nil, nil},
		{"another company's administrator", w.outside, nil, nil, nil, nil},
	}
	for _, v := range views {
		sectors, err := w.sectors.List(v.ctx, all)
		if err != nil {
			t.Fatalf("%s: sectors: %v", v.who, err)
		}
		regions, err := w.regions.List(v.ctx, app.ListRegions{})
		if err != nil {
			t.Fatalf("%s: regions: %v", v.who, err)
		}
		camps, err := w.camps.List(v.ctx, app.ListCamps{})
		if err != nil {
			t.Fatalf("%s: camps: %v", v.who, err)
		}
		tents, err := w.tents.List(v.ctx, app.ListTents{})
		if err != nil {
			t.Fatalf("%s: tents: %v", v.who, err)
		}
		wantNames(t, v.who+": sectors", names(sectors, sectorName), v.sectors...)
		wantNames(t, v.who+": regions", names(regions, regionName), v.regions...)
		wantNames(t, v.who+": camps", names(camps, campName), v.camps...)
		wantNames(t, v.who+": tents", names(tents, tentName), v.tents...)
	}
}

// A filter narrows what the caller sees; it never widens it. Naming another
// camp's id in a filter yields nothing, not that camp's tents.
func TestFiltersCannotReachOutsideTheScope(t *testing.T) {
	w := newWorld(t)

	theirs, err := w.tents.List(w.managerA, app.ListTents{CampID: w.campB.ID})
	if err != nil || len(theirs.Items) != 0 {
		t.Errorf("the manager of camp A listed %v of camp B, %v", names(theirs, tentName), err)
	}
	theirs, err = w.tents.List(w.managerA, app.ListTents{RegionID: w.turkey.ID})
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, "tents of the region, for the manager of camp A", names(theirs, tentName), "A-1", "A-2", "A-Kitchen")

	camps, err := w.camps.List(w.managerA, app.ListCamps{RegionID: w.indonesia.ID})
	if err != nil || len(camps.Items) != 0 {
		t.Errorf("the manager of camp A listed %v of another region, %v", names(camps, campName), err)
	}
	regions, err := w.regions.List(w.arafatGM, app.ListRegions{SectorID: w.mina.ID})
	if err != nil || len(regions.Items) != 0 {
		t.Errorf("the GM of Arafat listed %v of Mina, %v", names(regions, regionName), err)
	}
	amirs, err := w.tents.List(w.amirA1, app.ListTents{CampID: w.campA.ID})
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, "tents of camp A, for the amir of A-1", names(amirs, tentName), "A-1")

	// Filters do narrow.
	public, err := w.tents.List(w.admin, app.ListTents{Audience: domain.AudiencePublic})
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, "public tents", names(public, tentName), "A-Kitchen")
	ofB, _ := w.tents.List(w.admin, app.ListTents{CampID: w.campB.ID})
	wantNames(t, "tents of camp B", names(ofB, tentName), "B-1")
	ofTurkey, _ := w.camps.List(w.admin, app.ListCamps{RegionID: w.turkey.ID})
	wantNames(t, "camps of Türkiye", names(ofTurkey, campName), "Camp A", "Camp B")
	ofMina, _ := w.regions.List(w.admin, app.ListRegions{SectorID: w.arafat.ID})
	wantNames(t, "regions of Arafat", names(ofMina, regionName))
	otherSeason, _ := w.camps.List(w.admin, app.ListCamps{SeasonID: uuid.New()})
	wantNames(t, "camps of an unknown season", names(otherSeason, campName))
}

func TestReadingOneNode(t *testing.T) {
	w := newWorld(t)

	// In scope.
	if got, err := w.tents.Get(w.amirA1, w.a1.ID); err != nil || !got.InScope || got.Node.Name != "A-1" {
		t.Errorf("the amir reads their tent: %+v, %v", got, err)
	}
	if got, err := w.camps.Get(w.managerA, w.campA.ID); err != nil || !got.InScope {
		t.Errorf("the manager reads their camp: %+v, %v", got, err)
	}
	// Above: readable, flagged as context.
	if got, err := w.camps.Get(w.amirA1, w.campA.ID); err != nil || got.InScope {
		t.Errorf("the amir reads the camp of their tent: %+v, %v", got, err)
	}
	if got, err := w.regions.Get(w.managerA, w.turkey.ID); err != nil || got.InScope {
		t.Errorf("the manager reads the region of their camp: %+v, %v", got, err)
	}
	if got, err := w.sectors.Get(w.amirA1, w.mina.ID); err != nil || got.InScope {
		t.Errorf("the amir reads the sector of their tent: %+v, %v", got, err)
	}

	// Beside or elsewhere: not found, exactly as an id that does not exist.
	type read func(ctx context.Context) error
	sector := func(id uuid.UUID) read {
		return func(ctx context.Context) error { _, err := w.sectors.Get(ctx, id); return err }
	}
	region := func(id uuid.UUID) read {
		return func(ctx context.Context) error { _, err := w.regions.Get(ctx, id); return err }
	}
	camp := func(id uuid.UUID) read {
		return func(ctx context.Context) error { _, err := w.camps.Get(ctx, id); return err }
	}
	tent := func(id uuid.UUID) read {
		return func(ctx context.Context) error { _, err := w.tents.Get(ctx, id); return err }
	}
	hidden := []struct {
		who  string
		ctx  context.Context
		what string
		read read
		want error
	}{
		{"the manager of camp A", w.managerA, "camp B", camp(w.campB.ID), domain.ErrCampNotFound},
		{"the manager of camp A", w.managerA, "a tent of camp B", tent(w.b1.ID), domain.ErrTentNotFound},
		{"the manager of camp A", w.managerA, "the other region", region(w.indonesia.ID), domain.ErrRegionNotFound},
		{"the manager of camp A", w.managerA, "the other sector", sector(w.arafat.ID), domain.ErrSectorNotFound},
		{"the amir of A-1", w.amirA1, "the tent next door", tent(w.a2.ID), domain.ErrTentNotFound},
		{"the amir of A-1", w.amirA1, "camp B", camp(w.campB.ID), domain.ErrCampNotFound},
		{"the GM of Arafat", w.arafatGM, "Mina", sector(w.mina.ID), domain.ErrSectorNotFound},
		{"the GM of Arafat", w.arafatGM, "a region of Mina", region(w.turkey.ID), domain.ErrRegionNotFound},
		{"the GM of Arafat", w.arafatGM, "a camp of Mina", camp(w.campA.ID), domain.ErrCampNotFound},
		{"the GM of Arafat", w.arafatGM, "a tent of Mina", tent(w.a1.ID), domain.ErrTentNotFound},
		{"a user without roles", w.nobody, "a sector", sector(w.mina.ID), domain.ErrSectorNotFound},
		{"a user without roles", w.nobody, "a tent", tent(w.a1.ID), domain.ErrTentNotFound},
		{"anyone", w.admin, "a sector that does not exist", sector(uuid.New()), domain.ErrSectorNotFound},
		{"anyone", w.admin, "a tent that does not exist", tent(uuid.New()), domain.ErrTentNotFound},
	}
	for _, h := range hidden {
		if err := h.read(h.ctx); !errors.Is(err, h.want) {
			t.Errorf("%s read %s: got %v, want %v", h.who, h.what, err, h.want)
		}
	}
}

func TestAnotherCompanySeesAndChangesNothing(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()
	before := fmt.Sprint(w.store.Counts())

	for name, do := range map[string]func() error{
		"read the season":   func() error { _, err := w.seasons.Get(w.outside, w.season.ID()); return err },
		"close the season":  func() error { _, err := w.seasons.Close(w.outside, w.season.ID()); return err },
		"delete the season": func() error { return w.seasons.Delete(w.outside, w.season.ID()) },
		"read a sector":     func() error { _, err := w.sectors.Get(w.outside, w.mina.ID); return err },
		"rename a sector":   func() error { _, err := w.sectors.Rename(w.outside, w.mina.ID, "Ours"); return err },
		"delete a sector":   func() error { return w.sectors.Delete(w.outside, w.arafat.ID) },
		"add a region": func() error {
			_, err := w.regions.Create(w.outside, w.mina.ID, domain.RegionAttributes{Code: "OUR", Name: "Ours", CountryCode: "TR"}, nil)
			return err
		},
		"read a region":   func() error { _, err := w.regions.Get(w.outside, w.turkey.ID); return err },
		"delete a region": func() error { return w.regions.Delete(w.outside, w.turkey.ID) },
		"read a camp":     func() error { _, err := w.camps.Get(w.outside, w.campA.ID); return err },
		"rename a camp":   func() error { _, err := w.camps.Rename(w.outside, w.campA.ID, "Ours"); return err },
		"add a tent":      func() error { _, err := w.tents.Create(w.outside, w.campA.ID, hajjTent("Ours")); return err },
		"import tents": func() error {
			_, err := w.tents.Import(w.outside, w.campA.ID, []domain.TentAttributes{hajjTent("Ours")})
			return err
		},
		"read a tent":   func() error { _, err := w.tents.Get(w.outside, w.a1.ID); return err },
		"change a tent": func() error { _, err := w.tents.Update(w.outside, w.a1.ID, hajjTent("Ours")); return err },
		"delete a tent": func() error { return w.tents.Delete(w.outside, w.a1.ID) },
		"locate a camp": func() error { return w.locate(w.outside, scope.Camp, w.campA.ID) },
		"add a camp to a region": func() error {
			_, err := w.camps.Create(w.outside, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "Ours"})
			return err
		},
	} {
		if err := do(); apperr.KindOf(err) != apperr.KindNotFound {
			t.Errorf("another company could %s: got %v, want not found", name, err)
		}
	}
	if seasons, err := w.seasons.List(w.outside); err != nil || len(seasons) != 0 {
		t.Errorf("another company lists %d seasons, %v", len(seasons), err)
	}
	if after := fmt.Sprint(w.store.Counts()); after != before {
		t.Errorf("the tree changed: %s, was %s", after, before)
	}
	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("audited in the wrong company: %v", got)
	}
}

func TestPaging(t *testing.T) {
	w := newWorld(t)
	for i := range 5 {
		w.tent(w.campB, hajjTent(fmt.Sprintf("B-1%d", i)))
	}
	// Camp B now has six tents.
	var got []string
	query := app.ListTents{CampID: w.campB.ID, PageRequest: app.PageRequest{Limit: 4}}
	first, err := w.tents.List(w.admin, query)
	if err != nil || len(first.Items) != 4 || first.Next == uuid.Nil {
		t.Fatalf("first page: %d items, next %s, %v", len(first.Items), first.Next, err)
	}
	if first.Next != first.Items[3].Node.ID {
		t.Error("the cursor must be the last row of the page")
	}
	query.After = first.Next
	second, err := w.tents.List(w.admin, query)
	if err != nil || len(second.Items) != 2 || second.Next != uuid.Nil {
		t.Fatalf("second page: %d items, next %s, %v", len(second.Items), second.Next, err)
	}
	for _, item := range append(first.Items, second.Items...) {
		got = append(got, item.Node.Name)
	}
	// Creation order, nothing twice, nothing missing.
	if want := []string{"B-1", "B-10", "B-11", "B-12", "B-13", "B-14"}; !slices.Equal(got, want) {
		t.Errorf("pages = %v, want %v", got, want)
	}

	// A page that is exactly full has no next.
	exact, _ := w.tents.List(w.admin, app.ListTents{CampID: w.campB.ID, PageRequest: app.PageRequest{Limit: 6}})
	if len(exact.Items) != 6 || exact.Next != uuid.Nil {
		t.Errorf("an exactly full page: %d items, next %s", len(exact.Items), exact.Next)
	}
	// The limit is clamped.
	huge, _ := w.tents.List(w.admin, app.ListTents{PageRequest: app.PageRequest{Limit: 1 << 20}})
	if len(huge.Items) != 9 {
		t.Errorf("a huge limit returned %d tents, want all 9", len(huge.Items))
	}
	sectors, _ := w.sectors.List(w.admin, app.PageRequest{Limit: 1})
	if len(sectors.Items) != 1 || sectors.Next == uuid.Nil {
		t.Errorf("sectors, one per page: %d items, next %s", len(sectors.Items), sectors.Next)
	}
}

// --- closed seasons -----------------------------------------------------------

func TestAClosedSeasonIsReadOnly(t *testing.T) {
	w := newWorld(t)
	w.closeSeason()
	mark := w.mark()

	for name, do := range map[string]func() error{
		"add a camp": func() error {
			_, err := w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "Late"})
			return err
		},
		"rename a camp": func() error { _, err := w.camps.Rename(w.admin, w.campA.ID, "Renamed"); return err },
		"delete a camp": func() error { return w.camps.Delete(w.admin, w.campC.ID) },
		"add a tent":    func() error { _, err := w.tents.Create(w.admin, w.campA.ID, hajjTent("Late")); return err },
		"import tents": func() error {
			_, err := w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{hajjTent("Late")})
			return err
		},
		"change a tent": func() error { _, err := w.tents.Update(w.admin, w.a1.ID, hajjTent("Renamed")); return err },
		"delete a tent": func() error { return w.tents.Delete(w.admin, w.a1.ID) },
		"the camp's own manager changes a tent": func() error {
			_, err := w.tents.Update(w.managerA, w.a1.ID, hajjTent("Renamed"))
			return err
		},
	} {
		if err := do(); !errors.Is(err, domain.ErrSeasonClosed) {
			t.Errorf("%s in a closed season: got %v, want ErrSeasonClosed", name, err)
		}
	}
	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("refused changes were audited: %v", got)
	}

	// Scope is judged before the season: a stranger learns nothing about
	// either.
	_, err := w.tents.Update(w.managerA, w.b1.ID, hajjTent("x"))
	wantErr(t, err, domain.ErrTentNotFound)

	// History stays readable.
	tents, err := w.tents.List(w.managerA, app.ListTents{})
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, "tents of the closed season", names(tents, tentName), "A-1", "A-2", "A-Kitchen")
	if _, err := w.camps.Get(w.managerA, w.campA.ID); err != nil {
		t.Errorf("reading a camp of a closed season: %v", err)
	}

	// Sectors and regions outlive seasons, and next year is set up in them.
	if _, err := w.sectors.Rename(w.admin, w.mina.ID, "Mina 2"); err != nil {
		t.Errorf("renaming a sector after the close: %v", err)
	}
	next, err := w.seasons.Create(w.admin, 2027, domain.SeasonAttributes{Name: "Hajj 1448", StartsOn: "2027-04-20", EndsOn: "2027-06-15"})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: next.ID(), Number: 99, Name: "Camp A"})
	if err != nil {
		t.Fatalf("a camp for the next season: %v", err)
	}
	if _, err := w.tents.Create(w.admin, camp.Node.ID, hajjTent("A-1")); err != nil {
		t.Errorf("a tent for the next season: %v", err)
	}
	byseason, _ := w.camps.List(w.admin, app.ListCamps{SeasonID: next.ID()})
	wantNames(t, "camps of the next season", names(byseason, campName), "Camp A")
}

// --- deleting -----------------------------------------------------------------

func TestOnlyEmptyUnstaffedNodesAreDeleted(t *testing.T) {
	w := newWorld(t)

	wantErr(t, w.sectors.Delete(w.admin, w.mina.ID), domain.ErrSectorInUse)
	wantErr(t, w.regions.Delete(w.admin, w.turkey.ID), domain.ErrRegionInUse)
	wantErr(t, w.camps.Delete(w.admin, w.campA.ID), domain.ErrCampInUse)

	// Someone is assigned to the tent: it is their whole responsibility.
	w.store.Staff(w.b1.ID)
	wantErr(t, w.tents.Delete(w.admin, w.b1.ID), domain.ErrTentInUse)
	w.store.Staff(w.campC.ID)
	wantErr(t, w.camps.Delete(w.admin, w.campC.ID), domain.ErrCampInUse)
	w.store.Staff(w.arafat.ID)
	wantErr(t, w.sectors.Delete(w.admin, w.arafat.ID), domain.ErrSectorInUse)

	mark := w.mark()
	// Bottom up, camp A goes; its own manager may do it.
	for _, tent := range []*domain.Tent{w.a1, w.a2, w.kitchen} {
		if err := w.tents.Delete(w.managerA, tent.ID); err != nil {
			t.Fatalf("delete tent %s: %v", tent.Name, err)
		}
	}
	if err := w.camps.Delete(w.managerA, w.campA.ID); err != nil {
		t.Fatalf("delete the emptied camp: %v", err)
	}
	_, err := w.camps.Get(w.admin, w.campA.ID)
	wantErr(t, err, domain.ErrCampNotFound)
	wantErr(t, w.tents.Delete(w.admin, w.a1.ID), domain.ErrTentNotFound)

	want := []string{"tent.deleted", "tent.deleted", "tent.deleted", "camp.deleted"}
	if got := w.audited(mark); !slices.Equal(got, want) {
		t.Errorf("audited %v, want %v", got, want)
	}
	records := w.store.Audit().Records(w.tenant)
	if last := records[len(records)-1]; last.Before == nil || last.After != nil || last.EntityID != w.campA.ID {
		t.Errorf("a deletion must record what was deleted: %+v", last)
	}
}

// --- import -------------------------------------------------------------------

func TestImportAddsAllTentsAtOnce(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()
	rows := []domain.TentAttributes{hajjTent("C-1"), hajjTent("C-2"), publicTent(90, "C-Clinic", "clinic"), hajjTent("C-3")}

	n, err := w.tents.Import(w.minaGM, w.campC.ID, rows)
	if err != nil || n != 4 {
		t.Fatalf("import: %d, %v", n, err)
	}
	tents, _ := w.tents.List(w.admin, app.ListTents{CampID: w.campC.ID})
	wantNames(t, "tents of camp C", names(tents, tentName), "C-1", "C-2", "C-3", "C-Clinic")
	for _, item := range tents.Items {
		if item.Node.Path().CampID != w.campC.ID || item.Node.RegionID != w.indonesia.ID || item.Node.SectorID != w.mina.ID {
			t.Errorf("tent %s is not where it was imported: %+v", item.Node.Name, item.Node.Path())
		}
	}

	// One entry says who set the camp up; the tents say what was added.
	if got := w.audited(mark); !slices.Equal(got, []string{"camp.tents_imported"}) {
		t.Fatalf("audited %v, want a single entry for the import", got)
	}
	records := w.store.Audit().Records(w.tenant)
	if last := records[len(records)-1]; last.EntityID != w.campC.ID || last.Details["tents"] != 4 {
		t.Errorf("unexpected audit entry: %+v", last)
	}
}

func TestImportIsAllOrNothing(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()
	_, _, _, before := w.store.Counts()

	// One bad row among good ones.
	bad := hajjTent("A-12")
	bad.QualityGrade = "Z"
	_, err := w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{hajjTent("A-10"), hajjTent("A-11"), bad})
	wantErr(t, err, domain.ErrTentImportInvalid)
	if fields := fieldsOf(t, err); len(fields) != 1 || fields["tents[2].quality_grade"] == "" {
		t.Errorf("fields = %v, want the bad row named by its position", fields)
	}

	// Names the camp already uses, however they are written.
	_, err = w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{hajjTent("A-10"), hajjTent("a-1"), hajjTent("A-11"), publicTent(99, "A-KITCHEN", "food")})
	wantErr(t, err, domain.ErrTentImportInvalid)
	fields := fieldsOf(t, err)
	if len(fields) != 2 || fields["tents[1].name"] == "" || fields["tents[3].name"] == "" {
		t.Errorf("fields = %v, want exactly the two rows whose names are taken", fields)
	}

	// The same name twice within the import.
	_, err = w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{hajjTent("A-10"), hajjTent("A-10")})
	wantErr(t, err, domain.ErrTentImportInvalid)

	_, err = w.tents.Import(w.admin, w.campA.ID, nil)
	wantErr(t, err, domain.ErrTentImportInvalid)
	_, err = w.tents.Import(w.admin, uuid.New(), []domain.TentAttributes{hajjTent("x")})
	wantErr(t, err, domain.ErrCampNotFound)

	if _, _, _, after := w.store.Counts(); after != before {
		t.Errorf("a refused import stored %d tents", after-before)
	}
	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("refused imports were audited: %v", got)
	}

	// The same name is free in another camp.
	if n, err := w.tents.Import(w.admin, w.campB.ID, []domain.TentAttributes{hajjTent("A-1"), hajjTent("A-2")}); err != nil || n != 2 {
		t.Errorf("importing names another camp uses: %d, %v", n, err)
	}
}

func TestImportOfAWholeCamp(t *testing.T) {
	w := newWorld(t)
	rows := make([]domain.TentAttributes, domain.MaxImportSize)
	for i := range rows {
		rows[i] = hajjTent(fmt.Sprintf("T-%04d", i))
	}
	n, err := w.tents.Import(w.admin, w.campC.ID, rows)
	if err != nil || n != domain.MaxImportSize {
		t.Fatalf("import of %d tents: %d, %v", len(rows), n, err)
	}
	_, err = w.tents.Import(w.admin, w.campB.ID, append(rows, hajjTent("one too many")))
	wantErr(t, err, domain.ErrTentImportInvalid)
	if !strings.Contains(fieldsOf(t, err)["tents"], "2000") {
		t.Errorf("the limit must be named: %v", fieldsOf(t, err))
	}
}

func TestThingsInTents(t *testing.T) {
	w := newWorld(t)
	mark := w.mark()
	if err := w.tents.SetItems(w.minaGM, w.a1.ID, domain.Items{"sofa_beds": 20, "door": 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.tents.SetItems(w.minaGM, w.a1.ID, domain.Items{"sofa_beds": 18}); err != nil {
		t.Fatal(err)
	}
	site, err := w.tents.Site(w.minaGM)
	if err != nil {
		t.Fatal(err)
	}
	for _, tent := range site.Tents {
		want := domain.Items(nil)
		if tent.ID == w.a1.ID {
			want = domain.Items{"sofa_beds": 18}
		}
		if got := site.Sets[tent.Set]; !maps.Equal(got, want) {
			t.Errorf("tent %s holds %v, want %v", tent.Name, got, want)
		}
	}
	if n, err := w.tents.SetCampItems(w.admin, w.campA.ID, map[int]domain.Items{w.a1.Number: {"door": 2}}); err != nil || n != 1 {
		t.Errorf("things of a camp: %d, %v", n, err)
	}
	if got := w.audited(mark); !slices.Equal(got, []string{"tent.items_updated", "tent.items_updated", "camp.items_updated"}) {
		t.Errorf("audited %v", got)
	}
	mark = w.mark()

	bad := w.tents.SetItems(w.admin, w.a1.ID, domain.Items{"Sofa Beds": 1, "door": 0, "carpet_m2": 10_000_001})
	wantErr(t, bad, domain.ErrTentItemsInvalid)
	if fields := fieldsOf(t, bad); fields["items"] == "" || fields["items.door"] == "" || fields["items.carpet_m2"] == "" {
		t.Errorf("fields = %v", fields)
	}
	many := domain.Items{}
	for i := range domain.MaxTentItems + 1 {
		many[fmt.Sprintf("thing_%d", i)] = 1
	}
	wantErr(t, w.tents.SetItems(w.admin, w.a1.ID, many), domain.ErrTentItemsInvalid)
	wantErr(t, w.tents.SetItems(w.admin, uuid.New(), domain.Items{}), domain.ErrTentNotFound)
	_, err = w.tents.SetCampItems(w.admin, w.campA.ID, nil)
	wantErr(t, err, domain.ErrTentItemsInvalid)
	_, err = w.tents.SetCampItems(w.admin, w.campA.ID, map[int]domain.Items{w.a1.Number: {}, 987654: {"door": 1}})
	wantErr(t, err, domain.ErrTentItemsInvalid)
	if fields := fieldsOf(t, err); len(fields) != 1 || fields["tents[number=987654]"] == "" {
		t.Errorf("fields = %v", fields)
	}
	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("refused changes were audited: %v", got)
	}
}

// --- locator ------------------------------------------------------------------

func (w *world) locate(ctx context.Context, kind scope.Kind, id uuid.UUID) error {
	_, err := w.located(ctx, kind, id)
	return err
}

func (w *world) located(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	principal, _ := authz.From(ctx)
	var path scope.Path
	err := w.store.WithinTenantTx(ctx, principal.TenantID, func(ctx context.Context) (err error) {
		path, err = w.locator.Locate(ctx, kind, id)
		return err
	})
	return path, err
}

func TestLocator(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		kind scope.Kind
		id   uuid.UUID
		want scope.Path
	}{
		{scope.Sector, w.mina.ID, w.mina.Path()},
		{scope.Region, w.turkey.ID, w.turkey.Path()},
		{scope.Camp, w.campB.ID, w.campB.Path()},
		{scope.Tent, w.a2.ID, w.a2.Path()},
	} {
		// It says where a node is, to anyone of the company: whether the
		// caller may use the answer is the asking use case's decision.
		got, err := w.located(w.nobody, c.kind, c.id)
		if err != nil || got != c.want {
			t.Errorf("locate %s: %+v, %v; want %+v", c.kind, got, err, c.want)
		}
	}
	// An id of one kind is not a node of another.
	for _, kind := range []scope.Kind{scope.Sector, scope.Region, scope.Tent} {
		if err := w.locate(w.admin, kind, w.campA.ID); apperr.KindOf(err) != apperr.KindNotFound {
			t.Errorf("a camp id located as a %s: %v", kind, err)
		}
	}
	// What is not in the tree has no place in it. That is a caller's bug,
	// not a missing record.
	for _, kind := range []scope.Kind{scope.Company, scope.Contractor, "galaxy"} {
		err := w.locate(w.admin, kind, w.campA.ID)
		if _, isAppErr := apperr.As(err); err == nil || isAppErr {
			t.Errorf("locate a %s: %v", kind, err)
		}
	}
}

// --- wiring -------------------------------------------------------------------

// Every route sits behind authentication. If one ever does not, the use case
// fails instead of acting for nobody.
func TestNoPrincipalNoAction(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	mark := w.mark()
	for name, do := range map[string]func() error{
		"list seasons":  func() error { _, err := w.seasons.List(ctx); return err },
		"create season": func() error { _, err := w.seasons.Create(ctx, 2027, season2026()); return err },
		"list sectors":  func() error { _, err := w.sectors.List(ctx, app.PageRequest{}); return err },
		"create sector": func() error { _, err := w.sectors.Create(ctx, "XX", "x"); return err },
		"get region":    func() error { _, err := w.regions.Get(ctx, w.turkey.ID); return err },
		"rename camp":   func() error { _, err := w.camps.Rename(ctx, w.campA.ID, "x"); return err },
		"list tents":    func() error { _, err := w.tents.List(ctx, app.ListTents{}); return err },
		"import tents": func() error {
			_, err := w.tents.Import(ctx, w.campA.ID, []domain.TentAttributes{hajjTent("x")})
			return err
		},
		"tents on the map": func() error { _, err := w.tents.Site(ctx); return err },
		"things in a tent": func() error { return w.tents.SetItems(ctx, w.a1.ID, domain.Items{}) },
		"delete tent":      func() error { return w.tents.Delete(ctx, w.a1.ID) },
	} {
		err := do()
		if _, isAppErr := apperr.As(err); err == nil || isAppErr {
			t.Errorf("%s without a principal: %v, want an internal error", name, err)
		}
	}
	if got := w.audited(mark); len(got) != 0 {
		t.Errorf("audited %v", got)
	}
}

func TestPlaceCodeChangeRewritesTentCodes(t *testing.T) {
	w := newWorld(t)
	before := w.a1.Code
	if !strings.HasPrefix(before, "MNA-TUR-") {
		t.Fatalf("setup tent code %q", before)
	}

	got, err := w.sectors.Update(w.admin, w.mina.ID, "MN2", "Mina")
	if err != nil {
		t.Fatal(err)
	}
	if got.Node.Code != "MN2" {
		t.Fatalf("sector code = %q", got.Node.Code)
	}
	a1, err := w.tents.Get(w.admin, w.a1.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.ComposeTentCode(domain.TentPlace{SectorCode: "MN2", RegionCode: "TUR", CampNumber: 1}, 1)
	if a1.Node.Code != want {
		t.Fatalf("after sector rename: code = %q, want %q", a1.Node.Code, want)
	}

	_, err = w.regions.Update(w.admin, w.turkey.ID, domain.RegionAttributes{Code: "TRK", Name: "Türkiye", CountryCode: "TR"})
	if err != nil {
		t.Fatal(err)
	}
	a1, err = w.tents.Get(w.admin, w.a1.ID)
	if err != nil {
		t.Fatal(err)
	}
	want = domain.ComposeTentCode(domain.TentPlace{SectorCode: "MN2", RegionCode: "TRK", CampNumber: 1}, 1)
	if a1.Node.Code != want {
		t.Fatalf("after region rename: code = %q, want %q", a1.Node.Code, want)
	}
}

func TestInactiveContractorCannotBeAssigned(t *testing.T) {
	w := newWorld(t)
	contractors := app.NewContractors(w.store, w.store.Contractors(), w.store.Audit(), func() time.Time { return w.now })
	active, err := contractors.Create(w.admin, "CoolAir", "active")
	if err != nil {
		t.Fatal(err)
	}
	inactive, err := contractors.Create(w.admin, "OldFirm", "inactive")
	if err != nil {
		t.Fatal(err)
	}

	attrs := privateTent(50, "With-HVAC")
	attrs.Components = []domain.ComponentAssignment{{
		Component: "hvac", ContractorID: active.ID, ContractorName: "ignored", HandoverStatus: "pending",
	}}
	tent, err := w.tents.Create(w.admin, w.campA.ID, attrs)
	if err != nil {
		t.Fatal(err)
	}
	if len(tent.Node.Components) != 1 || tent.Node.Components[0].ContractorName != "CoolAir" {
		t.Fatalf("directory name was not applied: %+v", tent.Node.Components)
	}

	attrs = privateTent(51, "With-Dead-Firm")
	attrs.Components = []domain.ComponentAssignment{{
		Component: "hvac", ContractorID: inactive.ID, ContractorName: "OldFirm", HandoverStatus: "pending",
	}}
	_, err = w.tents.Create(w.admin, w.campA.ID, attrs)
	wantErr(t, err, domain.ErrContractorInactive)
}

func TestThePlanOfACamp(t *testing.T) {
	w := newWorld(t)
	plan := domain.CampPlan{Pilgrims: 3903, OfficialPlaces: 3976, PackageClass: 3, GroundM2: 4968, Square: " 117C ", Transport: "shuttle", BuiltBy: "kidana", HandoverPaper: true}
	got, err := w.camps.SetPlan(w.admin, w.campA.ID, plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.Square = "117C"
	if got.Node.Plan != plan || got.Node.Name != w.campA.Name {
		t.Errorf("stored %+v", got.Node)
	}
	if again, err := w.camps.Rename(w.admin, w.campA.ID, "Camp A2"); err != nil || again.Node.Plan != plan {
		t.Errorf("a new name must keep the plan: %+v, %v", again.Node, err)
	}
	for name, bad := range map[string]domain.CampPlan{
		"pilgrims": {Pilgrims: -1}, "official_places": {OfficialPlaces: 1_000_001}, "package_class": {PackageClass: 4},
		"square": {Square: "1\n2"}, "transport": {Transport: "Klasik"}, "built_by": {BuiltBy: "x"},
	} {
		if _, err := w.camps.SetPlan(w.admin, w.campA.ID, bad); !errors.Is(err, domain.ErrCampInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	made, err := w.camps.Create(w.admin, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 77, Name: "Planned", Plan: plan})
	if err != nil || made.Node.Plan != plan {
		t.Errorf("a new camp with its plan: %+v, %v", made.Node, err)
	}
	if _, err := w.camps.SetPlan(w.minaGM, uuid.New(), plan); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("a camp that is not there: %v", err)
	}
}
