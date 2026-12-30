package app_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

func spot(x, z float64) domain.GeoPoint {
	return domain.GeoPoint{Lat: 21.418 - z/110722.3, Lng: 39.8915 + x/103681.6}
}

func ground(x0, z0, x1, z1 float64) domain.CampPlace {
	return domain.CampPlace{Parcels: [][]domain.GeoPoint{{spot(x0, z0), spot(x1, z0), spot(x1, z1), spot(x0, z1)}}, Gate: spot(x0, z0), Source: "survey"}
}

func standingAt(attrs domain.TentAttributes, x, z float64) domain.TentAttributes {
	p := spot(x, z)
	attrs.Coordinates = &domain.Coordinates{Lat: p.Lat, Lng: p.Lng}
	attrs.Dimensions = &domain.Dimensions{WidthM: 8, LengthM: 8}
	attrs.Scene3D = &domain.Scene3D{Position: [3]float64{x, 0, z}, HasPosition: true}
	return attrs
}

func TestTheCentreOfARegion(t *testing.T) {
	w := newWorld(t)
	centre := spot(0, 0)
	got, err := w.regions.SetCenter(w.minaGM, w.turkey.ID, centre)
	if err != nil || got.Node.Center == nil || *got.Node.Center != centre {
		t.Fatalf("centre = %v, %v", got.Node, err)
	}
	// Renaming keeps it.
	if got, err = w.regions.Update(w.minaGM, w.turkey.ID, domain.RegionAttributes{Code: "TUR", Name: "Turkey", CountryCode: "TR"}); err != nil || got.Node.Center == nil {
		t.Errorf("after renaming: %v, %v", got.Node, err)
	}
	if _, err := w.regions.SetCenter(w.minaGM, w.turkey.ID, domain.GeoPoint{Lat: 100, Lng: 39}); !errors.Is(err, domain.ErrRegionInvalid) {
		t.Errorf("a place that is none: %v", err)
	}
	if _, err := w.regions.SetCenter(w.managerA, w.turkey.ID, centre); !errors.Is(err, scope.ErrOutOfScope) {
		t.Errorf("by a camp manager: %v", err)
	}
	made, err := w.regions.Create(w.admin, w.mina.ID, domain.RegionAttributes{Code: "IRQ", Name: "Iraq", CountryCode: "IQ"}, &centre)
	if err != nil || made.Node.Center == nil {
		t.Errorf("a new region with its centre: %v, %v", made.Node, err)
	}
}

func TestACampGetsItsPlace(t *testing.T) {
	w := newWorld(t)
	if _, err := w.camps.SetPlace(w.minaGM, w.campA.ID, ground(0, 0, 100, 60), nil); err != nil {
		t.Fatalf("place: %v", err)
	}
	// The place of another camp of the sector, whatever its region, is taken.
	if _, err := w.camps.SetPlace(w.minaGM, w.campC.ID, ground(50, 0, 150, 60), nil); !errors.Is(err, domain.ErrCampPlaceTaken) {
		t.Errorf("over camp A: %v", err)
	}
	over := ground(50, 0, 150, 60)
	if _, err := w.camps.Create(w.minaGM, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "9", Place: &over}); !errors.Is(err, domain.ErrCampPlaceTaken) {
		t.Errorf("a new camp over camp A: %v", err)
	}
	beside := ground(100, 0, 200, 60)
	made, err := w.camps.Create(w.minaGM, app.NewCamp{RegionID: w.turkey.ID, SeasonID: w.season.ID(), Number: 9, Name: "9", Place: &beside})
	if err != nil || made.Node.Place == nil {
		t.Fatalf("a new camp beside it: %v", err)
	}
	// Its own old place does not stand in its way.
	if _, err := w.camps.SetPlace(w.minaGM, made.Node.ID, ground(100, 0, 190, 60), nil); err != nil {
		t.Errorf("a smaller place: %v", err)
	}
	if _, err := w.camps.SetPlace(w.arafatGM, w.campA.ID, ground(0, 0, 90, 60), nil); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("by another sector: %v", err)
	}
	w.closeSeason()
	if _, err := w.camps.SetPlace(w.minaGM, w.campA.ID, ground(0, 0, 90, 60), nil); !errors.Is(err, domain.ErrSeasonClosed) {
		t.Errorf("in a closed season: %v", err)
	}
}

func TestTentsKeepToTheirCamp(t *testing.T) {
	w := newWorld(t)
	if _, err := w.camps.SetPlace(w.admin, w.campA.ID, ground(0, 0, 100, 60), nil); err != nil {
		t.Fatalf("place: %v", err)
	}
	tent := w.tent(w.campA, standingAt(privateTent(10, "10"), 20, 20))
	for name, c := range map[string]struct {
		n    int
		x, z float64
		want error
	}{"free": {11, 40, 20, nil}, "on tent 10": {12, 22, 20, domain.ErrTentsOverlap}, "outside": {13, 120, 20, domain.ErrTentOutsideCamp}} {
		_, err := w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{standingAt(privateTent(c.n, fmt.Sprint(c.n)), c.x, c.z)})
		if !errors.Is(err, c.want) {
			t.Errorf("a tent %s: %v", name, err)
		}
	}
	if _, err := w.tents.Import(w.admin, w.campA.ID, []domain.TentAttributes{standingAt(privateTent(20, "20"), 60, 30), standingAt(privateTent(21, "21"), 62, 30)}); !errors.Is(err, domain.ErrTentsOverlap) {
		t.Errorf("two new tents on one another: %v", err)
	}
	if _, err := w.tents.Update(w.admin, tent.ID, standingAt(privateTent(10, "10"), 38, 20)); !errors.Is(err, domain.ErrTentsOverlap) {
		t.Errorf("moved onto tent 11: %v", err)
	}
	if _, err := w.tents.Update(w.admin, tent.ID, standingAt(privateTent(10, "ten"), 20, 20)); err != nil {
		t.Errorf("renamed: %v", err)
	}

	// The boundary cannot leave a tent outside, but both may move together.
	smaller := ground(30, 0, 100, 60)
	if _, err := w.camps.SetPlace(w.admin, w.campA.ID, smaller, nil); !errors.Is(err, domain.ErrTentOutsideCamp) {
		t.Errorf("a boundary without tent 10: %v", err)
	}
	move := app.MovedTent{ID: tent.ID, At: spot(80, 20), Position: [3]float64{80, 0, 20}, RotationY: 5}
	if _, err := w.camps.SetPlace(w.admin, w.campA.ID, smaller, []app.MovedTent{move}); err != nil {
		t.Fatalf("boundary and tent together: %v", err)
	}
	got, err := w.tents.Get(w.admin, tent.ID)
	if err != nil || got.Node.Scene.Position != move.Position || got.Node.Scene.RotationY != 5 || got.Node.Coordinates.Lat != move.At.Lat || got.Node.Name != "ten" {
		t.Errorf("after the move: %+v, %v", got.Node, err)
	}
	// A tent of another camp is not found here.
	if _, err := w.camps.SetPlace(w.admin, w.campA.ID, smaller, []app.MovedTent{{ID: w.b1.ID, At: spot(50, 50)}}); !errors.Is(err, domain.ErrTentNotFound) {
		t.Errorf("a tent of camp B: %v", err)
	}
	if _, err := w.camps.SetPlace(w.admin, uuid.New(), smaller, nil); !errors.Is(err, domain.ErrCampNotFound) {
		t.Errorf("no such camp: %v", err)
	}
}
