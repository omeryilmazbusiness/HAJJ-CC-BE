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
	sector, err := domain.NewSector(uuid.New(), tenantID, "MNA", "  Mina ", t0)
	if err != nil {
		t.Fatalf("sector: %v", err)
	}
	region, err := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "TUR", Name: "Türkiye", CountryCode: " tr "}, t0)
	if err != nil {
		t.Fatalf("region: %v", err)
	}
	season := newSeason(t)
	camp, err := domain.NewCamp(uuid.New(), region, season, 12, "Camp 12", t0)
	if err != nil {
		t.Fatalf("camp: %v", err)
	}
	capacity := 40
	tent, err := domain.NewTent(uuid.New(), camp, placeOf(sector, region, camp), domain.TentAttributes{
		Number: 1, Name: "A-1", Audience: "private", Category: "pilgrim_accommodation", Status: "planned",
		ServiceClass: "vip", QualityGrade: "B", MaxCapacity: &capacity,
	}, t0)
	if err != nil {
		t.Fatalf("tent: %v", err)
	}

	if sector.Code != "MNA" || sector.Name != "Mina" || region.Code != "TUR" || region.CountryCode != "TR" ||
		camp.Number != 12 || tent.Code != "MNA-TUR-C12-T001" || tent.TenantID != tenantID {
		t.Errorf("unexpected nodes: %+v %+v %+v %+v", sector, region, camp, tent)
	}
	if camp.SeasonID != season.ID() {
		t.Errorf("the camp is of season %s, want %s", camp.SeasonID, season.ID())
	}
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
	sector, _ := domain.NewSector(uuid.New(), tenantID, "MNA", "Mina", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "TUR", Name: "Türkiye", CountryCode: "TR"}, t0)
	season := newSeason(t)
	camp, _ := domain.NewCamp(uuid.New(), region, season, 1, "Camp 12", t0)
	place := placeOf(sector, region, camp)

	_, err := domain.NewSector(uuid.New(), tenantID, "MNA", "   ", t0)
	wantFields(t, err, domain.ErrSectorInvalid, "name")
	_, err = domain.NewSector(uuid.New(), tenantID, "1X", "Mina", t0)
	wantFields(t, err, domain.ErrSectorInvalid, "code")
	wantFields(t, sector.Rename(strings.Repeat("x", 81), t0), domain.ErrSectorInvalid, "name")
	if sector.Name != "Mina" {
		t.Errorf("a refused rename changed the sector: %q", sector.Name)
	}
	if err := sector.Rename("Arafat", t0.Add(time.Hour)); err != nil || sector.Name != "Arafat" || sector.Code != "MNA" {
		t.Errorf("rename: %v, %+v", err, sector)
	}

	_, err = domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "", Name: "", CountryCode: "Turkey"}, t0)
	wantFields(t, err, domain.ErrRegionInvalid, "code", "name", "country_code")
	for _, code := range []string{"", "T", "TUR", "T1", "t-"} {
		if err := region.Update(domain.RegionAttributes{Code: "TUR", Name: "Türkiye", CountryCode: code}, t0); !errors.Is(err, domain.ErrRegionInvalid) {
			t.Errorf("country code %q was accepted", code)
		}
	}

	_, err = domain.NewCamp(uuid.New(), region, season, 0, "", t0)
	wantFields(t, err, domain.ErrCampInvalid, "number", "name")
	wantFields(t, camp.Rename(" ", t0), domain.ErrCampInvalid, "name")

	if _, err := domain.NewRegion(uuid.New(), nil, domain.RegionAttributes{Code: "X", Name: "x", CountryCode: "TR"}, t0); err == nil {
		t.Error("a region without a sector was accepted")
	}
	if _, err := domain.NewCamp(uuid.New(), region, nil, 1, "x", t0); err == nil {
		t.Error("a camp without a season was accepted")
	}
	if _, err := domain.NewTent(uuid.New(), nil, place, domain.TentAttributes{}, t0); err == nil {
		t.Error("a tent without a camp was accepted")
	}
}

func TestNoCampInAClosedSeason(t *testing.T) {
	sector, _ := domain.NewSector(uuid.New(), uuid.New(), "MNA", "Mina", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "TUR", Name: "Türkiye", CountryCode: "TR"}, t0)
	season := newSeason(t)
	_ = season.Activate(t0)
	_ = season.Close(t0)
	if _, err := domain.NewCamp(uuid.New(), region, season, 1, "Camp 12", t0); !errors.Is(err, domain.ErrSeasonClosed) {
		t.Errorf("got %v, want ErrSeasonClosed", err)
	}
}

func TestCampNumberRange(t *testing.T) {
	sector, _ := domain.NewSector(uuid.New(), uuid.New(), "ARF", "Arafat", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "EGY", Name: "Egypt", CountryCode: "EG"}, t0)
	season := newSeason(t)
	for number, ok := range map[int]bool{0: false, 1: true, 12204: true, 99999: true, 100000: false} {
		_, err := domain.NewCamp(uuid.New(), region, season, number, "12/204", t0)
		if ok != (err == nil) || (!ok && !errors.Is(err, domain.ErrCampInvalid)) {
			t.Errorf("number %d: got %v", number, err)
		}
	}
}

// --- tents --------------------------------------------------------------------

type campFixture struct {
	sector *domain.Sector
	region *domain.Region
	camp   *domain.Camp
	place  domain.TentPlace
}

func someCamp(t *testing.T) campFixture {
	t.Helper()
	sector, _ := domain.NewSector(uuid.New(), uuid.New(), "ARF", "Arafat", t0)
	region, _ := domain.NewRegion(uuid.New(), sector, domain.RegionAttributes{Code: "IRQ", Name: "Iraq", CountryCode: "IQ"}, t0)
	camp, err := domain.NewCamp(uuid.New(), region, newSeason(t), 1, "Camp 1", t0)
	if err != nil {
		t.Fatal(err)
	}
	return campFixture{sector: sector, region: region, camp: camp, place: placeOf(sector, region, camp)}
}

func placeOf(sector *domain.Sector, region *domain.Region, camp *domain.Camp) domain.TentPlace {
	return domain.TentPlace{SectorCode: sector.Code, RegionCode: region.Code, CampNumber: camp.Number}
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

func TestComposeTentCode(t *testing.T) {
	got := domain.ComposeTentCode(domain.TentPlace{SectorCode: "arf", RegionCode: "irq", CampNumber: 1}, 10)
	if got != "ARF-IRQ-C01-T010" {
		t.Errorf("ComposeTentCode = %q", got)
	}
}

func TestPrivateTent(t *testing.T) {
	fx := someCamp(t)
	tent, err := domain.NewTent(uuid.New(), fx.camp, fx.place, privateTent(14, " 14 "), t0)
	if err != nil {
		t.Fatalf("new tent: %v", err)
	}
	if tent.Name != "14" || tent.Code != "ARF-IRQ-C01-T014" || tent.Audience != domain.AudiencePrivate ||
		tent.ServiceClass != domain.ServiceStandard || tent.QualityGrade != "C" ||
		tent.PublicKind != "" || tent.Hours != (domain.ServiceHours{}) {
		t.Errorf("unexpected tent: %+v", tent)
	}

	for _, tier := range []string{"standard", "vip"} {
		for _, grade := range []string{"A", "B", "C", "D", "E"} {
			attrs := privateTent(1, "t")
			attrs.ServiceClass, attrs.QualityGrade = tier, grade
			if _, err := domain.NewTent(uuid.New(), fx.camp, fx.place, attrs, t0); err != nil {
				t.Errorf("service %s %s: %v", tier, grade, err)
			}
		}
	}

	noClass := domain.TentAttributes{Number: 1, Name: "14", Audience: "private", Category: "pilgrim_accommodation", Status: "planned"}
	_, err = domain.NewTent(uuid.New(), fx.camp, fx.place, noClass, t0)
	wantFields(t, err, domain.ErrTentInvalid, "service_class", "quality_grade")

	for _, grade := range []string{"F", "AB", "1", ""} {
		attrs := privateTent(14, "14")
		attrs.QualityGrade = grade
		_, err := domain.NewTent(uuid.New(), fx.camp, fx.place, attrs, t0)
		wantFields(t, err, domain.ErrTentInvalid, "quality_grade")
	}

	mixed := privateTent(14, "14")
	mixed.PublicKind, mixed.OpensAt = "food", "06:00"
	_, err = domain.NewTent(uuid.New(), fx.camp, fx.place, mixed, t0)
	wantFields(t, err, domain.ErrTentInvalid, "public_kind", "service_hours")
}

func TestPublicTent(t *testing.T) {
	fx := someCamp(t)
	for i, kind := range []string{"food", "prayer", "toilet", "clinic"} {
		tent, err := domain.NewTent(uuid.New(), fx.camp, fx.place, publicTent(i+1, "P-"+kind, kind), t0)
		if err != nil {
			t.Errorf("%s tent: %v", kind, err)
			continue
		}
		if tent.Audience != domain.AudiencePublic || string(tent.PublicKind) != kind || tent.MaxCapacity != 200 ||
			tent.ServiceClass != "" || tent.Hours != (domain.ServiceHours{OpensAt: 300, ClosesAt: 1410}) {
			t.Errorf("unexpected %s tent: %+v", kind, tent)
		}
	}

	bare := domain.TentAttributes{Number: 1, Name: "Kitchen", Audience: "public", Category: "food", Status: "planned"}
	_, err := domain.NewTent(uuid.New(), fx.camp, fx.place, bare, t0)
	wantFields(t, err, domain.ErrTentInvalid, "public_kind", "max_capacity", "service_hours.opens_at", "service_hours.closes_at")

	wrong := publicTent(1, "Kitchen", "bakery")
	wrong.OpensAt, wrong.ClosesAt = "25:00", "6pm"
	wrong.ServiceClass = "vip"
	_, err = domain.NewTent(uuid.New(), fx.camp, fx.place, wrong, t0)
	wantFields(t, err, domain.ErrTentInvalid, "category", "public_kind", "service_hours.opens_at", "service_hours.closes_at", "service_class", "quality_grade")

	_, err = domain.NewTent(uuid.New(), fx.camp, fx.place, domain.TentAttributes{Number: 1, Name: "x", Audience: "storage", Category: "other", Status: "planned"}, t0)
	wantFields(t, err, domain.ErrTentInvalid, "audience")
}

func TestServiceHours(t *testing.T) {
	fx := someCamp(t)
	clinic := publicTent(1, "Clinic", "clinic")
	clinic.OpensAt, clinic.ClosesAt = "00:00", "00:00"
	tent, err := domain.NewTent(uuid.New(), fx.camp, fx.place, clinic, t0)
	if err != nil {
		t.Fatal(err)
	}
	if !tent.Hours.AroundTheClock() {
		t.Error("equal opening and closing times mean the tent never closes")
	}
	night := publicTent(2, "Night kitchen", "food")
	night.OpensAt, night.ClosesAt = "20:00", "03:00"
	if tent, err = domain.NewTent(uuid.New(), fx.camp, fx.place, night, t0); err != nil || tent.Hours.AroundTheClock() {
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
	fx := someCamp(t)
	tent, _ := domain.NewTent(uuid.New(), fx.camp, fx.place, privateTent(14, "14"), t0)
	path := tent.Path()

	upgraded := privateTent(14, "14-VIP")
	upgraded.ServiceClass, upgraded.QualityGrade, upgraded.MaxCapacity = "vip", "A", ptr(12)
	upgraded.Status = "ready"
	if err := tent.Update(fx.place, upgraded, t0.Add(time.Hour)); err != nil {
		t.Fatalf("update: %v", err)
	}
	if tent.Name != "14-VIP" || tent.ServiceClass != domain.ServiceVIP || tent.QualityGrade != "A" || tent.MaxCapacity != 12 ||
		!tent.UpdatedAt.Equal(t0.Add(time.Hour)) || !tent.CreatedAt.Equal(t0) || tent.Path() != path {
		t.Errorf("after update: %+v", tent)
	}
	if err := tent.Update(fx.place, privateTent(14, "14-VIP"), t0.Add(time.Hour)); err != nil || tent.MaxCapacity != 0 {
		t.Errorf("capacity = %d, %v; want it cleared", tent.MaxCapacity, err)
	}

	before := *tent
	bad := privateTent(0, "")
	bad.QualityGrade = "Z"
	wantFields(t, tent.Update(fx.place, bad, t0.Add(2*time.Hour)), domain.ErrTentInvalid, "number", "name", "quality_grade")
	if tent.Name != before.Name || tent.MaxCapacity != before.MaxCapacity {
		t.Errorf("a refused update changed the tent: %+v", tent)
	}
}

func TestTentComponents(t *testing.T) {
	fx := someCamp(t)
	contractorID := uuid.New()
	attrs := privateTent(10, "T10")
	attrs.Components = []domain.ComponentAssignment{{
		Component: "hvac", ContractorID: contractorID, ContractorName: "Cool Co", HandoverStatus: "approved",
	}}
	tent, err := domain.NewTent(uuid.New(), fx.camp, fx.place, attrs, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tent.Components) != 1 || tent.Components[0].Component != domain.ComponentHVAC ||
		tent.Components[0].ContractorID != contractorID || tent.Components[0].HandoverStatus != domain.HandoverApproved {
		t.Errorf("components: %+v", tent.Components)
	}
	attrs.Components = []domain.ComponentAssignment{{
		Component: "unknown", ContractorID: contractorID, ContractorName: "Cool Co", HandoverStatus: "pending",
	}}
	_, err = domain.NewTent(uuid.New(), fx.camp, fx.place, attrs, t0)
	wantFields(t, err, domain.ErrTentInvalid, "components[0].component")
}

// --- import -------------------------------------------------------------------

func sequentialIDs() func() (uuid.UUID, error) {
	return func() (uuid.UUID, error) { return uuid.NewV7() }
}

func TestImportBuildsEveryTent(t *testing.T) {
	fx := someCamp(t)
	rows := []domain.TentAttributes{privateTent(1, "1"), privateTent(2, "2"), publicTent(3, "Kitchen", "food")}
	tents, err := domain.NewTents(fx.camp, fx.place, rows, sequentialIDs(), t0)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(tents) != 3 {
		t.Fatalf("got %d tents, want 3", len(tents))
	}
	ids := map[uuid.UUID]bool{}
	for i, tent := range tents {
		if tent.CampID != fx.camp.ID || tent.Code == "" {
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
	fx := someCamp(t)
	noGrade := privateTent(3, "3")
	noGrade.QualityGrade = ""
	rows := []domain.TentAttributes{
		privateTent(1, "1"),
		noGrade,
		privateTent(2, " 1 "),
		{Number: 4, Name: "Kitchen", Audience: "public", Category: "food", Status: "planned"},
		privateTent(5, "KITCHEN"),
		publicTent(6, "kitchen", "food"),
		{Number: 7, Name: "", Audience: "tent", Category: "other", Status: "planned"},
	}
	tents, err := domain.NewTents(fx.camp, fx.place, rows, sequentialIDs(), t0)
	if tents != nil {
		t.Errorf("a refused import built %d tents", len(tents))
	}
	wantFields(t, err, domain.ErrTentImportInvalid,
		"tents[1].quality_grade",
		"tents[2].name",
		"tents[3].public_kind", "tents[3].max_capacity", "tents[3].service_hours.opens_at", "tents[3].service_hours.closes_at",
		"tents[5].name",
		"tents[6].name", "tents[6].audience",
	)
	if got := fieldsOf(t, err)["tents[2].name"]; !strings.Contains(got, "tents[0]") {
		t.Errorf("a repeated name must point at the first use: %q", got)
	}
}

func TestImportSize(t *testing.T) {
	fx := someCamp(t)
	_, err := domain.NewTents(fx.camp, fx.place, nil, sequentialIDs(), t0)
	wantFields(t, err, domain.ErrTentImportInvalid, "tents")

	rows := make([]domain.TentAttributes, domain.MaxImportSize+1)
	for i := range rows {
		rows[i] = privateTent(i+1, fmt.Sprint(i))
	}
	_, err = domain.NewTents(fx.camp, fx.place, rows, sequentialIDs(), t0)
	wantFields(t, err, domain.ErrTentImportInvalid, "tents")

	tents, err := domain.NewTents(fx.camp, fx.place, rows[:domain.MaxImportSize], sequentialIDs(), t0)
	if err != nil || len(tents) != domain.MaxImportSize {
		t.Errorf("an import of the maximum size: %d tents, %v", len(tents), err)
	}

	failing := errors.New("no entropy")
	_, err = domain.NewTents(fx.camp, fx.place, rows[:2], func() (uuid.UUID, error) { return uuid.Nil, failing }, t0)
	if !errors.Is(err, failing) {
		t.Errorf("got %v, want the id generator's error", err)
	}
}

func TestContractor(t *testing.T) {
	c, err := domain.NewContractor(uuid.New(), uuid.New(), "  Cool Co ", "active", t0)
	if err != nil || c.Name != "Cool Co" || c.Status != domain.ContractorActive {
		t.Fatalf("%+v, %v", c, err)
	}
	wantFields(t, c.Update(" ", "maybe", t0), domain.ErrContractorInvalid, "name", "status")
}
