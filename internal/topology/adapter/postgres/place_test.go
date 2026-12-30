package postgres_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

func TestPlacesAreKept(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	region, camp := *tr.turkey, *tr.campA
	centre := domain.GeoPoint{Lat: 21.4180001, Lng: 39.8915001}
	want := domain.CampPlace{Parcels: [][]domain.GeoPoint{{{Lat: 21.418, Lng: 39.8915}, {Lat: 21.418, Lng: 39.8925}, {Lat: 21.417, Lng: 39.8925}}}, Gate: domain.GeoPoint{Lat: 21.418, Lng: 39.892}, Source: "plan"}
	f.in(camp.TenantID, func(ctx context.Context) error {
		if got, err := f.regions.FindByID(ctx, region.ID); err != nil || got.Center != nil {
			t.Errorf("before: %v, %v", got, err)
		}
		if places, err := f.camps.LockPlaces(ctx, camp.SeasonID, camp.SectorID); err != nil || len(places) != 0 {
			t.Errorf("places before: %v, %v", places, err)
		}
		if err := region.SetCenter(&centre, t0); err != nil {
			return err
		}
		if err := camp.SetPlace(want, t0); err != nil {
			return err
		}
		if err := f.regions.Update(ctx, &region); err != nil {
			return err
		}
		return f.camps.Update(ctx, &camp)
	})
	f.in(camp.TenantID, func(ctx context.Context) error {
		got, err := f.regions.FindByID(ctx, region.ID)
		if err != nil || got.Center == nil || *got.Center != centre {
			t.Errorf("centre = %v, %v", got, err)
		}
		places, err := f.camps.LockPlaces(ctx, camp.SeasonID, camp.SectorID)
		if err != nil || len(places) != 1 || !reflect.DeepEqual(*places[0].Place, want) {
			t.Errorf("places = %v, %v", places, err)
		}
		return nil
	})
}

func TestTentsAreMoved(t *testing.T) {
	f := setup(t)
	tr := f.tree()
	camp, tent := tr.campA, tr.a1
	f.in(camp.TenantID, func(ctx context.Context) error {
		all, err := f.tents.LockStanding(ctx, camp.ID)
		if err != nil || len(all) == 0 {
			t.Fatalf("standing = %v, %v", all, err)
		}
		moved := all[0]
		moved.At, moved.ScenePosition, moved.RotationY = domain.GeoPoint{Lat: 21.4, Lng: 39.9}, [3]float64{1.5, 0, -2.5}, 45
		if err := f.tents.Move(ctx, []domain.StandingTent{moved}, t0); err != nil {
			t.Fatalf("move: %v", err)
		}
		got, err := f.tents.FindByID(ctx, moved.ID)
		if err != nil || got.Coordinates.Lat != 21.4 || got.Scene.Position != moved.ScenePosition || got.Scene.RotationY != 45 || (got.ID == tent.ID && got.Name != tent.Name) {
			t.Errorf("after the move: %+v, %v", got, err)
		}
		if err := f.tents.Move(ctx, []domain.StandingTent{{ID: uuid.New()}}, t0); err != domain.ErrTentNotFound {
			t.Errorf("a tent that is not there: %v", err)
		}
		return nil
	})
}
