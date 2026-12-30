package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Regions manages the regions of the sectors.
type Regions struct {
	base
	sectors interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error)
	}
	regions regionStore
	tents   placeCodeRewriter
}

func NewRegions(tx Transactor, sectors sectorStore, regions regionStore, tents placeCodeRewriter, log audit.Recorder, now func() time.Time) *Regions {
	return &Regions{base: base{tx: tx, log: log, now: now}, sectors: sectors, regions: regions, tents: tents}
}

// Create adds a region to a sector the caller manages.
func (s *Regions) Create(ctx context.Context, sectorID uuid.UUID, attrs domain.RegionAttributes, center *domain.GeoPoint) (Seen[*domain.Region], error) {
	var none Seen[*domain.Region]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	id, err := newID()
	if err != nil {
		return none, err
	}
	var region *domain.Region
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		sector, err := s.sectors.FindByID(ctx, sectorID)
		if err != nil {
			return err
		}
		if err := ensureManageable(actor, sector.Path(), domain.ErrSectorNotFound); err != nil {
			return err
		}
		if region, err = domain.NewRegion(id, sector, attrs, s.now()); err != nil {
			return err
		}
		if center != nil {
			if err := region.SetCenter(center, s.now()); err != nil {
				return err
			}
		}
		if err := s.regions.Insert(ctx, region); err != nil {
			return err
		}
		return s.record(ctx, actor, entityRegion, didCreate, id, nil, regionRecord(region), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, region, region.Path()), nil
}

func (s *Regions) Update(ctx context.Context, id uuid.UUID, attrs domain.RegionAttributes) (Seen[*domain.Region], error) {
	return s.change(ctx, id, didUpdate, func(r *domain.Region) error { return r.Update(attrs, s.now()) })
}

// SetCenter says where the region lies on the map.
func (s *Regions) SetCenter(ctx context.Context, id uuid.UUID, center domain.GeoPoint) (Seen[*domain.Region], error) {
	return s.change(ctx, id, didPlace, func(r *domain.Region) error { return r.SetCenter(&center, s.now()) })
}

func (s *Regions) change(ctx context.Context, id uuid.UUID, did string, change func(*domain.Region) error) (Seen[*domain.Region], error) {
	var none Seen[*domain.Region]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var region *domain.Region
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if region, err = s.regions.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureManageable(actor, region.Path(), domain.ErrRegionNotFound); err != nil {
			return err
		}
		before := regionRecord(region)
		beforeCode := region.Code
		if err := change(region); err != nil {
			return err
		}
		if err := s.regions.Update(ctx, region); err != nil {
			return err
		}
		if region.Code != beforeCode {
			if err := s.tents.RewriteCodesUnderRegion(ctx, region.ID, region.Code, s.now()); err != nil {
				return err
			}
		}
		return s.record(ctx, actor, entityRegion, did, id, before, regionRecord(region), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, region, region.Path()), nil
}

// Delete removes an empty region nobody is assigned to.
func (s *Regions) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		region, err := s.regions.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := ensureManageable(actor, region.Path(), domain.ErrRegionNotFound); err != nil {
			return err
		}
		if err := s.regions.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entityRegion, didDelete, id, regionRecord(region), nil, nil)
	})
}

func (s *Regions) Get(ctx context.Context, id uuid.UUID) (Seen[*domain.Region], error) {
	var none Seen[*domain.Region]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var region *domain.Region
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if region, err = s.regions.FindByID(ctx, id); err != nil {
			return err
		}
		return ensureVisible(actor, region.Path(), domain.ErrRegionNotFound)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, region, region.Path()), nil
}

// ListRegions selects one page of regions; uuid.Nil means any sector.
type ListRegions struct {
	PageRequest
	SectorID uuid.UUID
}

func (s *Regions) List(ctx context.Context, in ListRegions) (Page[Seen[*domain.Region]], error) {
	var none Page[Seen[*domain.Region]]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	limit := in.size()
	var regions []*domain.Region
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		regions, err = s.regions.List(ctx, RegionFilter{
			Visible: actor.Scope(), SectorID: in.SectorID, After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return none, err
	}
	return page(actor, regions, limit,
		func(r *domain.Region) uuid.UUID { return r.ID }, func(r *domain.Region) scope.Path { return r.Path() }), nil
}

func regionRecord(r *domain.Region) map[string]any {
	return map[string]any{"sector_id": r.SectorID, "code": r.Code, "name": r.Name, "country_code": r.CountryCode, "center": r.Center}
}
