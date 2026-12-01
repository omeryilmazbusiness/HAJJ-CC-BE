// Package places adapts topology location into QMS place codes.
package places

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	topology "github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

type (
	locator interface {
		Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error)
	}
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

// Directory resolves place paths and human codes for issues.
type Directory struct {
	nodes   locator
	tents   tentFinder
	camps   campFinder
	regions regionFinder
	sectors sectorFinder
}

func New(nodes locator, tents tentFinder, camps campFinder, regions regionFinder, sectors sectorFinder) *Directory {
	return &Directory{nodes: nodes, tents: tents, camps: camps, regions: regions, sectors: sectors}
}

func (d *Directory) Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	return d.nodes.Locate(ctx, kind, id)
}

func (d *Directory) PlaceCode(ctx context.Context, path scope.Path) (string, error) {
	switch {
	case path.TentID != uuid.Nil:
		tent, err := d.tents.FindByID(ctx, path.TentID)
		if err != nil {
			return "", err
		}
		return tent.Code, nil
	case path.CampID != uuid.Nil:
		camp, err := d.camps.FindByID(ctx, path.CampID)
		if err != nil {
			return "", err
		}
		region, err := d.regions.FindByID(ctx, camp.RegionID)
		if err != nil {
			return "", err
		}
		sector, err := d.sectors.FindByID(ctx, camp.SectorID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s-%s-C%02d", sector.Code, region.Code, camp.Number), nil
	case path.RegionID != uuid.Nil:
		region, err := d.regions.FindByID(ctx, path.RegionID)
		if err != nil {
			return "", err
		}
		sector, err := d.sectors.FindByID(ctx, region.SectorID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s-%s", sector.Code, region.Code), nil
	case path.SectorID != uuid.Nil:
		sector, err := d.sectors.FindByID(ctx, path.SectorID)
		if err != nil {
			return "", err
		}
		return sector.Code, nil
	default:
		return "", fmt.Errorf("qms: empty place path")
	}
}
