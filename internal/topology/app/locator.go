package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Locator tells other modules where a node is in the tree. It is how a
// module that receives a bare id (a role is to be held "on camp X") gets
// the path it has to store and to check against the caller's scope.
//
// It does not check anyone's scope itself: it answers "where is it", the
// asking use case decides "may they".
type Locator struct {
	sectors interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error)
	}
	regions interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error)
	}
	camps interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error)
	}
	tents interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error)
	}
}

func NewLocator(sectors sectorStore, regions regionStore, camps campStore, tents tentStore) *Locator {
	return &Locator{sectors: sectors, regions: regions, camps: camps, tents: tents}
}

// Locate returns the path of the node of the given kind. It must run inside
// the caller's tenant transaction. A node that does not exist yields the
// kind's not-found error.
func (l *Locator) Locate(ctx context.Context, kind scope.Kind, id uuid.UUID) (scope.Path, error) {
	switch kind {
	case scope.Sector:
		sector, err := l.sectors.FindByID(ctx, id)
		if err != nil {
			return scope.Path{}, err
		}
		return sector.Path(), nil
	case scope.Region:
		region, err := l.regions.FindByID(ctx, id)
		if err != nil {
			return scope.Path{}, err
		}
		return region.Path(), nil
	case scope.Camp:
		camp, err := l.camps.FindByID(ctx, id)
		if err != nil {
			return scope.Path{}, err
		}
		return camp.Path(), nil
	case scope.Tent:
		tent, err := l.tents.FindByID(ctx, id)
		if err != nil {
			return scope.Path{}, err
		}
		return tent.Path(), nil
	}
	return scope.Path{}, fmt.Errorf("topology: a %s is not a node of the tree", kind)
}
