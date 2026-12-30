package domain_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// at is a point in Mina, so many metres east and south of a fixed one.
func at(x, z float64) domain.GeoPoint {
	return domain.GeoPoint{Lat: 21.418 - z/110722.3, Lng: 39.8915 + x/103681.6}
}

func box(x0, z0, x1, z1 float64) []domain.GeoPoint {
	return []domain.GeoPoint{at(x0, z0), at(x1, z0), at(x1, z1), at(x0, z1)}
}

func campPlace(gate domain.GeoPoint, parcels ...[]domain.GeoPoint) domain.CampPlace {
	return domain.CampPlace{Parcels: parcels, Gate: gate, Source: "survey"}
}

func TestWhereACampCanLie(t *testing.T) {
	good := box(0, 0, 100, 60)
	for name, c := range map[string]struct {
		place domain.CampPlace
		field string // "" is a good one
	}{
		"a rectangle":          {campPlace(at(50, 0), good), ""},
		"two parcels":          {campPlace(at(50, 0), good, box(100, 0, 150, 60)), ""},
		"gate just off":        {campPlace(at(50, -.8), good), ""},
		"no parcel":            {campPlace(at(50, 0)), "parcels"},
		"two corners":          {campPlace(at(50, 0), good[:2]), "parcels[0]"},
		"crossed":              {campPlace(at(50, 0), []domain.GeoPoint{good[0], good[2], good[1], good[3]}), "parcels[0]"},
		"too small":            {campPlace(at(5, 0), box(0, 0, 9, 9)), "parcels[0]"},
		"parcels on another":   {campPlace(at(50, 0), good, box(90, 0, 150, 60)), "parcels[1]"},
		"another town":         {campPlace(at(50, 0), good, box(9000, 0, 9100, 60)), "parcels[1]"},
		"gate inside":          {campPlace(at(50, 30), good), "gate"},
		"no gate":              {campPlace(domain.GeoPoint{}, good), "gate"},
		"a corner not a place": {campPlace(at(50, 0), append(box(0, 0, 100, 60), domain.GeoPoint{Lat: 121, Lng: 39})), "parcels[0][4]"},
		"not a number":         {campPlace(at(50, 0), append(box(0, 0, 100, 60), domain.GeoPoint{Lat: math.NaN(), Lng: 39})), "parcels[0][4]"},
		"unknown source":       {domain.CampPlace{Parcels: [][]domain.GeoPoint{good}, Gate: at(50, 0), Source: "guess"}, "source"},
	} {
		camp := &domain.Camp{ID: uuid.New()}
		err := camp.SetPlace(c.place, time.Now())
		if c.field == "" {
			if err != nil || camp.Place == nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		e, ok := apperr.As(err)
		if !ok || !errors.Is(err, domain.ErrCampPlaceInvalid) || e.Fields[c.field] == "" || camp.Place != nil {
			t.Errorf("%s: %v %v, want a message for %s", name, err, e, c.field)
		}
	}
}

func campAt(t *testing.T, name string, place domain.CampPlace) *domain.Camp {
	t.Helper()
	camp := &domain.Camp{ID: uuid.New(), Name: name}
	if err := camp.SetPlace(place, time.Now()); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return camp
}

func TestCampsDoNotLieOverOneAnother(t *testing.T) {
	first := campAt(t, "7/56", campPlace(at(50, 0), box(0, 0, 100, 60)))
	for name, c := range map[string]struct {
		parcel []domain.GeoPoint
		taken  bool
	}{
		"beside it":         {box(100, 0, 200, 60), false},
		"rounding":          {box(99.4, 0, 200, 60), false},
		"the same ground":   {box(0, 0, 100, 60), true},
		"on the same lines": {box(0, 0, 50, 60), true},
		"over its edge":     {box(97, 0, 200, 60), true},
		"inside it":         {box(20, 20, 60, 40), true},
		"around it":         {box(-50, -50, 200, 200), true},
		"across its middle": {box(40, -50, 60, 200), true},
	} {
		second := campAt(t, "8/56", campPlace(c.parcel[0], c.parcel))
		err := second.ClearOf([]*domain.Camp{second, first, {ID: uuid.New(), Name: "nowhere"}})
		if e, _ := apperr.As(err); c.taken != errors.Is(err, domain.ErrCampPlaceTaken) || (c.taken && e.Fields["camp"] != "7/56") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTentsStandInsideTheirCamp(t *testing.T) {
	camp := campAt(t, "7/56", campPlace(at(50, 0), box(0, 0, 100, 60)))
	tent := func(n int, x, z, turn float64, moved bool) domain.StandingTent {
		return domain.StandingTent{ID: uuid.New(), Number: n, At: at(x, z), WidthM: 8, LengthM: 8, RotationY: turn, Moved: moved}
	}
	for name, c := range map[string]struct {
		tents []domain.StandingTent
		want  error
		which string
	}{
		"side by side":        {[]domain.StandingTent{tent(1, 4, 4, 0, true), tent(2, 12, 4, 0, true)}, nil, ""},
		"half a metre out":    {[]domain.StandingTent{tent(1, 3.5, 4, 0, true)}, nil, ""},
		"two metres out":      {[]domain.StandingTent{tent(1, 2, 4, 0, false), tent(2, 50, 30, 0, true)}, domain.ErrTentOutsideCamp, "1"},
		"turned over an edge": {[]domain.StandingTent{tent(4, 4, 30, 45, true)}, domain.ErrTentOutsideCamp, "4"},
		"on one another":      {[]domain.StandingTent{tent(9, 30, 30, 0, true), tent(3, 36, 30, 0, false)}, domain.ErrTentsOverlap, "3, 9"},
		"already so":          {[]domain.StandingTent{tent(9, 30, 30, 0, false), tent(3, 36, 30, 0, false)}, nil, ""},
		"corner to corner":    {[]domain.StandingTent{tent(1, 30, 30, 45, true), tent(2, 41.4, 30, 45, true)}, nil, ""},
		"without a place":     {[]domain.StandingTent{{ID: uuid.New(), Number: 1, WidthM: 8, LengthM: 8}}, nil, ""},
	} {
		err := camp.CheckTents(c.tents)
		if e, _ := apperr.As(err); !errors.Is(err, c.want) || (c.want != nil && e.Fields["tents"] != c.which) {
			t.Errorf("%s: %v %v", name, err, e)
		}
	}
	if err := (&domain.Camp{}).CheckTents([]domain.StandingTent{tent(1, 900, 900, 0, true)}); err != nil {
		t.Errorf("a camp without a boundary: %v", err)
	}
}

func TestATentThatStays(t *testing.T) {
	before := domain.StandingTent{WidthM: 8, LengthM: 8, RotationY: 359.99, ScenePosition: [3]float64{10, 0, 20}, OnScene: true}
	degrees := before
	degrees.At, degrees.RotationY = at(10, 20), 0
	if !degrees.StaysAs(before) {
		t.Error("a tent that only got its degrees counts as moved")
	}
	for name, change := range map[string]func(*domain.StandingTent){
		"moved":  func(s *domain.StandingTent) { s.At = at(10.2, 20) },
		"turned": func(s *domain.StandingTent) { s.RotationY = 1 },
		"larger": func(s *domain.StandingTent) { s.WidthM = 9 },
	} {
		after := degrees
		change(&after)
		if after.StaysAs(degrees) {
			t.Errorf("%s: counts as staying", name)
		}
	}
}
