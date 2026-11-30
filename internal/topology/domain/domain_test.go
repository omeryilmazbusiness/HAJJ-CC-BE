package domain_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

var t0 = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	e, ok := apperr.As(err)
	if !ok {
		t.Fatalf("not an application error: %v", err)
	}
	return e.Fields
}

func wantFields(t *testing.T, err, kind error, names ...string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("got %v, want %v", err, kind)
	}
	fields := fieldsOf(t, err)
	if len(fields) != len(names) {
		t.Errorf("invalid fields = %v, want exactly %v", fields, names)
	}
	for _, name := range names {
		if fields[name] == "" {
			t.Errorf("field %q is not reported: %v", name, fields)
		}
	}
}

func season2026() domain.SeasonAttributes {
	return domain.SeasonAttributes{Name: "Hajj 1447", StartsOn: "2026-05-01", EndsOn: "2026-06-30"}
}

func newSeason(t *testing.T) *domain.Season {
	t.Helper()
	season, err := domain.NewSeason(uuid.New(), uuid.New(), 2026, season2026(), t0)
	if err != nil {
		t.Fatalf("new season: %v", err)
	}
	return season
}

// --- seasons ------------------------------------------------------------------

func TestNewSeason(t *testing.T) {
	id, tenantID := uuid.New(), uuid.New()
	attrs := season2026()
	attrs.Name = "  Hajj 1447 "
	season, err := domain.NewSeason(id, tenantID, 2026, attrs, t0)
	if err != nil {
		t.Fatalf("new season: %v", err)
	}
	s := season.Snapshot()
	if s.ID != id || s.TenantID != tenantID || s.Year != 2026 || s.Name != "Hajj 1447" {
		t.Errorf("unexpected season: %+v", s)
	}
	// A season is planned before it is run, and begins with its preparation.
	if s.Status != domain.SeasonPlanned || s.Phase != domain.PhasePre || !s.ClosedAt.IsZero() {
		t.Errorf("status = %s, phase = %s, closed at %v", s.Status, s.Phase, s.ClosedAt)
	}
	if got := s.StartsOn.Format(domain.DateLayout) + ".." + s.EndsOn.Format(domain.DateLayout); got != "2026-05-01..2026-06-30" {
		t.Errorf("dates = %s", got)
	}
	if !s.CreatedAt.Equal(t0) || !s.UpdatedAt.Equal(t0) {
		t.Errorf("timestamps = %v, %v", s.CreatedAt, s.UpdatedAt)
	}

	// A season of a single day is a season.
	oneDay := domain.SeasonAttributes{Name: "Drill", StartsOn: "2026-05-01", EndsOn: "2026-05-01", Phase: "pro"}
	if _, err := domain.NewSeason(uuid.New(), tenantID, 2026, oneDay, t0); err != nil {
		t.Errorf("a one-day season: %v", err)
	}
	if _, err := domain.NewSeason(uuid.Nil, tenantID, 2026, season2026(), t0); err == nil {
		t.Error("a season without an id was accepted")
	}
}

func TestNewSeasonReportsEveryInvalidField(t *testing.T) {
	_, err := domain.NewSeason(uuid.New(), uuid.New(), 1447,
		domain.SeasonAttributes{Name: " ", StartsOn: "01.05.2026", EndsOn: "soon", Phase: "during"}, t0)
	wantFields(t, err, domain.ErrSeasonInvalid, "year", "name", "starts_on", "ends_on", "phase")

	backwards := season2026()
	backwards.StartsOn, backwards.EndsOn = backwards.EndsOn, backwards.StartsOn
	_, err = domain.NewSeason(uuid.New(), uuid.New(), 2026, backwards, t0)
	wantFields(t, err, domain.ErrSeasonInvalid, "ends_on")

	long := season2026()
	long.Name = strings.Repeat("x", 81)
	_, err = domain.NewSeason(uuid.New(), uuid.New(), 2026, long, t0)
	wantFields(t, err, domain.ErrSeasonInvalid, "name")
}

func TestSeasonLifecycle(t *testing.T) {
	season := newSeason(t)

	if err := season.Close(t0); !errors.Is(err, domain.ErrSeasonTransition) {
		t.Errorf("closing a planned season: %v", err)
	}
	if err := season.Activate(t0.Add(time.Hour)); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if err := season.Activate(t0.Add(time.Hour)); !errors.Is(err, domain.ErrSeasonTransition) {
		t.Errorf("activating twice: %v", err)
	}
	if err := season.EnsureOpen(); err != nil {
		t.Errorf("the active season is open: %v", err)
	}

	// The phase moves on while the season runs.
	running := season2026()
	running.Phase = "pro"
	if err := season.Update(running, t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("update: %v", err)
	}
	if s := season.Snapshot(); s.Phase != domain.PhasePro || s.Status != domain.SeasonActive || !s.UpdatedAt.Equal(t0.Add(2*time.Hour)) {
		t.Errorf("after update: %+v", s)
	}

	closedAt := t0.Add(3 * time.Hour)
	if err := season.Close(closedAt); err != nil {
		t.Fatalf("close: %v", err)
	}
	if s := season.Snapshot(); s.Status != domain.SeasonClosed || !s.ClosedAt.Equal(closedAt) {
		t.Errorf("after close: %+v", s)
	}

	// Closed is final.
	before := season.Snapshot()
	for name, change := range map[string]func() error{
		"update":   func() error { return season.Update(season2026(), closedAt.Add(time.Hour)) },
		"activate": func() error { return season.Activate(closedAt.Add(time.Hour)) },
		"close":    func() error { return season.Close(closedAt.Add(time.Hour)) },
	} {
		if err := change(); err == nil {
			t.Errorf("%s of a closed season was accepted", name)
		}
	}
	if !errors.Is(season.Update(season2026(), closedAt), domain.ErrSeasonClosed) || !errors.Is(season.EnsureOpen(), domain.ErrSeasonClosed) {
		t.Error("a closed season must refuse changes as closed")
	}
	if season.Snapshot() != before {
		t.Errorf("a refused change altered the season: %+v", season.Snapshot())
	}
}

func TestRefusedSeasonUpdateChangesNothing(t *testing.T) {
	season := newSeason(t)
	before := season.Snapshot()
	err := season.Update(domain.SeasonAttributes{Name: "Renamed", StartsOn: "2026-05-01", EndsOn: "2026-04-01", Phase: "pre"}, t0.Add(time.Hour))
	wantFields(t, err, domain.ErrSeasonInvalid, "ends_on")
	if season.Snapshot() != before {
		t.Errorf("a refused update was half applied: %+v", season.Snapshot())
	}
	// An update must say which phase the season is in: leaving it out is
	// not a way of keeping it.
	wantFields(t, season.Update(season2026(), t0), domain.ErrSeasonInvalid, "phase")
}

func TestSeasonRoundTrip(t *testing.T) {
	season := newSeason(t)
	_ = season.Activate(t0.Add(time.Hour))
	_ = season.Close(t0.Add(2 * time.Hour))
	if got, want := domain.RehydrateSeason(season.Snapshot()).Snapshot(), season.Snapshot(); got != want {
		t.Errorf("round trip changed the season:\n got %+v\nwant %+v", got, want)
	}
}

// --- sectors, regions, camps ------------------------------------------------------

func TestTreeNodesCarryTheirPath(t *testing.T) {
	tenantID := uuid.New()
	sector, err := domain.NewSector(uuid.New(), tenantID, "  Mina ", t0)
	if err != nil {
		t.Fatalf("sector: %v", err)
	}
	region, err := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Name: "Türkiye", CountryCode: " tr "}, t0)
	if err != nil {
		t.Fatalf("region: %v", err)
	}
	season := newSeason(t)
	camp, err := domain.NewCamp(uuid.New(), region, season, "Camp 12", t0)
	if err != nil {
		t.Fatalf("camp: %v", err)
	}
	capacity := 40
	tent, err := domain.NewTent(uuid.New(), camp, domain.TentAttributes{
		Name: "A-1", Type: "hajj", PackageTier: "VIP", PackageGrade: "b", Capacity: &capacity,
	}, t0)
	if err != nil {
		t.Fatalf("tent: %v", err)
	}

	if sector.Name != "Mina" || region.CountryCode != "TR" || region.TenantID != tenantID || camp.TenantID != tenantID || tent.TenantID != tenantID {
		t.Errorf("unexpected nodes: %+v %+v %+v %+v", sector, region, camp, tent)
	}
	if camp.SeasonID != season.ID() {
		t.Errorf("the camp is of season %s, want %s", camp.SeasonID, season.ID())
	}
	// Each node knows everything above it; that is what scope is checked on.
	paths := []struct {
		name string
		got  scope.Path
		want scope.Path
		kind scope.Kind
	}{
		{"sector", sector.Path(), scope.Path{SectorID: sector.ID}, scope.Sector},
		{"region", region.Path(), scope.Path{SectorID: sector.ID, RegionID: region.ID}, scope.Region},
		{"camp", camp.Path(), scope.Path{SectorID: sector.ID, RegionID: region.ID, CampID: camp.ID}, scope.Camp},
		{"tent", tent.Path(), scope.Path{SectorID: sector.ID, RegionID: region.ID, CampID: camp.ID, TentID: tent.ID}, scope.Tent},
	}
	for _, p := range paths {
		if p.got != p.want || p.got.Kind() != p.kind || !p.got.Valid() {
			t.Errorf("%s path = %+v (%s), want %+v", p.name, p.got, p.got.Kind(), p.want)
		}
	}
}

func TestNodeValidation(t *testing.T) {
	tenantID := uuid.New()
	sector, _ := domain.NewSector(uuid.New(), tenantID, "Mina", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Name: "Türkiye", CountryCode: "TR"}, t0)
	season := newSeason(t)
	camp, _ := domain.NewCamp(uuid.New(), region, season, "Camp 12", t0)

	_, err := domain.NewSector(uuid.New(), tenantID, "   ", t0)
	wantFields(t, err, domain.ErrSectorInvalid, "name")
	wantFields(t, sector.Rename(strings.Repeat("x", 81), t0), domain.ErrSectorInvalid, "name")
	if sector.Name != "Mina" {
		t.Errorf("a refused rename changed the sector: %q", sector.Name)
	}
	if err := sector.Rename("Arafat", t0.Add(time.Hour)); err != nil || sector.Name != "Arafat" || !sector.UpdatedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("rename: %v, %+v", err, sector)
	}

	_, err = domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Name: "", CountryCode: "Turkey"}, t0)
	wantFields(t, err, domain.ErrRegionInvalid, "name", "country_code")
	for _, code := range []string{"", "T", "TUR", "T1", "t-"} {
		if err := region.Update(domain.RegionAttributes{Name: "Türkiye", CountryCode: code}, t0); !errors.Is(err, domain.ErrRegionInvalid) {
			t.Errorf("country code %q was accepted", code)
		}
	}
	if region.CountryCode != "TR" {
		t.Errorf("a refused update changed the region: %+v", region)
	}

	_, err = domain.NewCamp(uuid.New(), region, season, "", t0)
	wantFields(t, err, domain.ErrCampInvalid, "name")
	wantFields(t, camp.Rename(" ", t0), domain.ErrCampInvalid, "name")

	if _, err := domain.NewRegion(uuid.New(), nil, domain.RegionAttributes{Name: "x", CountryCode: "TR"}, t0); err == nil {
		t.Error("a region without a sector was accepted")
	}
	if _, err := domain.NewCamp(uuid.New(), region, nil, "x", t0); err == nil {
		t.Error("a camp without a season was accepted")
	}
	if _, err := domain.NewTent(uuid.New(), nil, domain.TentAttributes{}, t0); err == nil {
		t.Error("a tent without a camp was accepted")
	}
}

func TestNoCampInAClosedSeason(t *testing.T) {
	sector, _ := domain.NewSector(uuid.New(), uuid.New(), "Mina", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Name: "Türkiye", CountryCode: "TR"}, t0)
	season := newSeason(t)
	_ = season.Activate(t0)
	_ = season.Close(t0)
	if _, err := domain.NewCamp(uuid.New(), region, season, "Camp 12", t0); !errors.Is(err, domain.ErrSeasonClosed) {
		t.Errorf("got %v, want ErrSeasonClosed", err)
	}
}

// --- tents --------------------------------------------------------------------

func someCamp(t *testing.T) *domain.Camp {
	t.Helper()
	sector, _ := domain.NewSector(uuid.New(), uuid.New(), "Mina", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Name: "Türkiye", CountryCode: "TR"}, t0)
	camp, err := domain.NewCamp(uuid.New(), region, newSeason(t), "Camp 12", t0)
	if err != nil {
		t.Fatal(err)
	}
	return camp
}

func ptr(n int) *int { return &n }

func hajjTent(name string) domain.TentAttributes {
	return domain.TentAttributes{Name: name, Type: "hajj", PackageTier: "standard", PackageGrade: "C"}
}

func publicTent(name, kind string) domain.TentAttributes {
	return domain.TentAttributes{Name: name, Type: "public", PublicKind: kind, Capacity: ptr(200), OpensAt: "05:00", ClosesAt: "23:30"}
}

func TestHajjTent(t *testing.T) {
	camp := someCamp(t)
	tent, err := domain.NewTent(uuid.New(), camp, hajjTent(" 14 "), t0)
	if err != nil {
		t.Fatalf("new tent: %v", err)
	}
	if tent.Name != "14" || tent.Type != domain.TentHajj || tent.Capacity != 0 ||
		tent.Package != (domain.PackageClass{Tier: domain.TierStandard, Grade: "C"}) ||
		tent.PublicKind != "" || tent.Hours != (domain.ServiceHours{}) {
		t.Errorf("unexpected tent: %+v", tent)
	}

	// Every package the roadmap names: Standard and VIP, each A to E.
	for _, tier := range []string{"standard", "vip"} {
		for _, grade := range []string{"A", "B", "C", "D", "E"} {
			attrs := hajjTent("t")
			attrs.PackageTier, attrs.PackageGrade = tier, grade
			if _, err := domain.NewTent(uuid.New(), camp, attrs, t0); err != nil {
				t.Errorf("package %s %s: %v", tier, grade, err)
			}
		}
	}

	noPackage := domain.TentAttributes{Name: "14", Type: "hajj"}
	_, err = domain.NewTent(uuid.New(), camp, noPackage, t0)
	wantFields(t, err, domain.ErrTentInvalid, "package.tier", "package.grade")

	for _, grade := range []string{"F", "AB", "1", ""} {
		attrs := hajjTent("14")
		attrs.PackageGrade = grade
		_, err := domain.NewTent(uuid.New(), camp, attrs, t0)
		wantFields(t, err, domain.ErrTentInvalid, "package.grade")
	}
	premium := hajjTent("14")
	premium.PackageTier = "premium"
	_, err = domain.NewTent(uuid.New(), camp, premium, t0)
	wantFields(t, err, domain.ErrTentInvalid, "package.tier")

	// What only a public tent has must not be smuggled into a hajj tent.
	mixed := hajjTent("14")
	mixed.PublicKind, mixed.OpensAt, mixed.Capacity = "food", "06:00", ptr(0)
	_, err = domain.NewTent(uuid.New(), camp, mixed, t0)
	wantFields(t, err, domain.ErrTentInvalid, "public_kind", "service_hours", "capacity")
}

func TestPublicTent(t *testing.T) {
	camp := someCamp(t)
	for _, kind := range []string{"food", "prayer", "toilet", "clinic"} {
		tent, err := domain.NewTent(uuid.New(), camp, publicTent("P-"+kind, kind), t0)
		if err != nil {
			t.Errorf("%s tent: %v", kind, err)
			continue
		}
		if tent.Type != domain.TentPublic || string(tent.PublicKind) != kind || tent.Capacity != 200 || !tent.Package.IsZero() ||
			tent.Hours != (domain.ServiceHours{OpensAt: 300, ClosesAt: 1410}) {
			t.Errorf("unexpected %s tent: %+v", kind, tent)
		}
	}

	// Capacity and service hours are what a public tent is planned by.
	bare := domain.TentAttributes{Name: "Kitchen", Type: "public"}
	_, err := domain.NewTent(uuid.New(), camp, bare, t0)
	wantFields(t, err, domain.ErrTentInvalid, "public_kind", "capacity", "service_hours.opens_at", "service_hours.closes_at")

	wrong := publicTent("Kitchen", "bakery")
	wrong.OpensAt, wrong.ClosesAt, wrong.Capacity = "25:00", "6pm", ptr(100001)
	wrong.PackageTier = "vip"
	_, err = domain.NewTent(uuid.New(), camp, wrong, t0)
	wantFields(t, err, domain.ErrTentInvalid, "public_kind", "capacity", "service_hours.opens_at", "service_hours.closes_at", "package")

	_, err = domain.NewTent(uuid.New(), camp, domain.TentAttributes{Name: "x", Type: "storage"}, t0)
	wantFields(t, err, domain.ErrTentInvalid, "type")
}

func TestServiceHours(t *testing.T) {
	camp := someCamp(t)
	clinic := publicTent("Clinic", "clinic")
	clinic.OpensAt, clinic.ClosesAt = "00:00", "00:00"
	tent, err := domain.NewTent(uuid.New(), camp, clinic, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !tent.Hours.AroundTheClock() {
		t.Error("equal opening and closing times mean the tent never closes")
	}
	// Past midnight: closing before opening is a night service, not an error.
	night := publicTent("Night kitchen", "food")
	night.OpensAt, night.ClosesAt = "20:00", "03:00"
	if tent, err = domain.NewTent(uuid.New(), camp, night, t0); err != nil || tent.Hours.AroundTheClock() {
		t.Errorf("a service past midnight: %v, %+v", err, tent)
	}

	for raw, want := range map[string]domain.Minute{"00:00": 0, "06:30": 390, "23:59": 1439} {
		got, err := domain.ParseMinute(raw)
		if err != nil || got != want || got.String() != raw {
			t.Errorf("ParseMinute(%q) = %d (%s), %v; want %d", raw, got, got, err, want)
		}
	}
	for _, raw := range []string{"", "24:00", "6:5", "06.30", "0630", "noon", "06:30:00"} {
		if _, err := domain.ParseMinute(raw); err == nil {
			t.Errorf("ParseMinute(%q) was accepted", raw)
		}
	}
}

func TestTentUpdate(t *testing.T) {
	camp := someCamp(t)
	tent, _ := domain.NewTent(uuid.New(), camp, hajjTent("14"), t0)
	path := tent.Path()

	upgraded := hajjTent("14-VIP")
	upgraded.PackageTier, upgraded.PackageGrade, upgraded.Capacity = "vip", "A", ptr(12)
	if err := tent.Update(upgraded, t0.Add(time.Hour)); err != nil {
		t.Fatalf("update: %v", err)
	}
	if tent.Name != "14-VIP" || tent.Package != (domain.PackageClass{Tier: domain.TierVIP, Grade: "A"}) || tent.Capacity != 12 ||
		!tent.UpdatedAt.Equal(t0.Add(time.Hour)) || !tent.CreatedAt.Equal(t0) || tent.Path() != path {
		t.Errorf("after update: %+v", tent)
	}
	// Leaving the capacity out clears it: an update replaces, it does not merge.
	if err := tent.Update(hajjTent("14-VIP"), t0.Add(time.Hour)); err != nil || tent.Capacity != 0 {
		t.Errorf("capacity = %d, %v; want it cleared", tent.Capacity, err)
	}

	before := *tent
	err := tent.Update(publicTent("Kitchen", "food"), t0.Add(2*time.Hour))
	wantFields(t, err, domain.ErrTentInvalid, "type")
	bad := hajjTent("")
	bad.PackageGrade = "Z"
	wantFields(t, tent.Update(bad, t0.Add(2*time.Hour)), domain.ErrTentInvalid, "name", "package.grade")
	if *tent != before {
		t.Errorf("a refused update changed the tent: %+v", tent)
	}
}

// --- import -------------------------------------------------------------------

func sequentialIDs() func() (uuid.UUID, error) {
	return func() (uuid.UUID, error) { return uuid.NewV7() }
}

func TestImportBuildsEveryTent(t *testing.T) {
	camp := someCamp(t)
	rows := []domain.TentAttributes{hajjTent("1"), hajjTent("2"), publicTent("Kitchen", "food")}
	tents, err := domain.NewTents(camp, rows, sequentialIDs(), t0)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(tents) != 3 {
		t.Fatalf("got %d tents, want 3", len(tents))
	}
	ids := map[uuid.UUID]bool{}
	for i, tent := range tents {
		if tent.CampID != camp.ID || tent.RegionID != camp.RegionID || tent.SectorID != camp.SectorID || tent.TenantID != camp.TenantID {
			t.Errorf("tent %d is not in the camp: %+v", i, tent)
		}
		if tent.Name != rows[i].Name {
			t.Errorf("tent %d is %q: the order of the rows must be kept", i, tent.Name)
		}
		ids[tent.ID] = true
	}
	if len(ids) != 3 {
		t.Error("imported tents share an id")
	}
}

func TestImportReportsEveryBadRowAndBuildsNothing(t *testing.T) {
	camp := someCamp(t)
	noGrade := hajjTent("3")
	noGrade.PackageGrade = ""
	rows := []domain.TentAttributes{
		hajjTent("1"),
		noGrade,                                    // 1: no grade
		hajjTent(" 1 "),                            // 2: repeats row 0 once trimmed
		{Name: "Kitchen", Type: "public"},          // 3: public tent without anything
		hajjTent("KITCHEN"),                        // 4: fine; row 3 is invalid, so the name is free
		publicTent("kitchen", "food"),              // 5: repeats row 4, compared without case
		{Name: "", Type: "tent", Capacity: ptr(1)}, // 6
	}
	tents, err := domain.NewTents(camp, rows, sequentialIDs(), t0)
	if tents != nil {
		t.Errorf("a refused import built %d tents", len(tents))
	}
	wantFields(t, err, domain.ErrTentImportInvalid,
		"tents[1].package.grade",
		"tents[2].name",
		"tents[3].public_kind", "tents[3].capacity", "tents[3].service_hours.opens_at", "tents[3].service_hours.closes_at",
		"tents[5].name",
		"tents[6].name", "tents[6].type",
	)
	if got := fieldsOf(t, err)["tents[2].name"]; !strings.Contains(got, "tents[0]") {
		t.Errorf("a repeated name must point at the first use: %q", got)
	}
}

func TestImportSize(t *testing.T) {
	camp := someCamp(t)
	_, err := domain.NewTents(camp, nil, sequentialIDs(), t0)
	wantFields(t, err, domain.ErrTentImportInvalid, "tents")

	rows := make([]domain.TentAttributes, domain.MaxImportSize+1)
	for i := range rows {
		rows[i] = hajjTent(fmt.Sprint(i))
	}
	_, err = domain.NewTents(camp, rows, sequentialIDs(), t0)
	wantFields(t, err, domain.ErrTentImportInvalid, "tents")

	tents, err := domain.NewTents(camp, rows[:domain.MaxImportSize], sequentialIDs(), t0)
	if err != nil || len(tents) != domain.MaxImportSize {
		t.Errorf("an import of the maximum size: %d tents, %v", len(tents), err)
	}

	failing := errors.New("no entropy")
	_, err = domain.NewTents(camp, rows[:2], func() (uuid.UUID, error) { return uuid.Nil, failing }, t0)
	if !errors.Is(err, failing) {
		t.Errorf("got %v, want the id generator's error", err)
	}
}
