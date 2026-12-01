// Package placedir adapts topology place records into media PlaceRef snapshots.
package placedir

import (
	"context"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/media/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	topology "github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

type (
	tentFinder interface {
		FindByID(ctx context.Context, id uuid.UUID) (*topology.Tent, error)
	}
	campFinder interface {
		FindByID(ctx context.Context, id uuid.UUID) (*topology.Camp, error)
	}
	regionFinder interface {
		FindByID(ctx context.Context, id uuid.UUID) (*topology.Region, error)
	}
	sectorFinder interface {
		FindByID(ctx context.Context, id uuid.UUID) (*topology.Sector, error)
	}
)

// Directory loads coded place snapshots for QR issuance.
type Directory struct {
	tents   tentFinder
	camps   campFinder
	regions regionFinder
	sectors sectorFinder
}

// New wires topology finders.
func New(tents tentFinder, camps campFinder, regions regionFinder, sectors sectorFinder) *Directory {
	return &Directory{tents: tents, camps: camps, regions: regions, sectors: sectors}
}

func (d *Directory) TentPlace(ctx context.Context, tentID uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	tent, err := d.tents.FindByID(ctx, tentID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	camp, err := d.camps.FindByID(ctx, tent.CampID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	region, err := d.regions.FindByID(ctx, tent.RegionID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	sector, err := d.sectors.FindByID(ctx, tent.SectorID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	ref := domain.PlaceRef{
		SectorID: sector.ID, RegionID: region.ID, CampID: camp.ID, TentID: tent.ID,
		SectorCode: sector.Code, RegionCode: region.Code, CampNumber: camp.Number,
		TentCode: tent.Code, CampCode: domain.ComposeCampCode(sector.Code, region.Code, camp.Number),
		Name: tent.Name, Audience: string(tent.Audience), Category: string(tent.Category),
	}
	return ref, tent.Path(), nil
}

func (d *Directory) CampPlace(ctx context.Context, campID uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	camp, err := d.camps.FindByID(ctx, campID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	region, err := d.regions.FindByID(ctx, camp.RegionID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	sector, err := d.sectors.FindByID(ctx, camp.SectorID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	ref := domain.PlaceRef{
		SectorID: sector.ID, RegionID: region.ID, CampID: camp.ID,
		SectorCode: sector.Code, RegionCode: region.Code, CampNumber: camp.Number,
		CampCode: domain.ComposeCampCode(sector.Code, region.Code, camp.Number),
		Name:     camp.Name,
	}
	return ref, camp.Path(), nil
}

func (d *Directory) RegionPlace(ctx context.Context, regionID uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	region, err := d.regions.FindByID(ctx, regionID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	sector, err := d.sectors.FindByID(ctx, region.SectorID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	ref := domain.PlaceRef{
		SectorID: sector.ID, RegionID: region.ID,
		SectorCode: sector.Code, RegionCode: region.Code,
		Name: region.Name,
	}
	return ref, region.Path(), nil
}

func (d *Directory) SectorPlace(ctx context.Context, sectorID uuid.UUID) (domain.PlaceRef, scope.Path, error) {
	sector, err := d.sectors.FindByID(ctx, sectorID)
	if err != nil {
		return domain.PlaceRef{}, scope.Path{}, err
	}
	ref := domain.PlaceRef{
		SectorID: sector.ID, SectorCode: sector.Code, Name: sector.Name,
	}
	return ref, sector.Path(), nil
}
