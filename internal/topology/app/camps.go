package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Camps manages the camps of the regions. A camp belongs to one season;
// once that season is closed the camp can only be read.
type Camps struct {
	base
	regions interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error)
	}
	seasons seasonGate
	camps   campStore
}

func NewCamps(tx Transactor, regions regionStore, seasons seasonGate, camps campStore, log audit.Recorder, now func() time.Time) *Camps {
	return &Camps{base: base{tx: tx, log: log, now: now}, regions: regions, seasons: seasons, camps: camps}
}

// NewCamp is the input for creating a camp.
type NewCamp struct {
	RegionID uuid.UUID
	SeasonID uuid.UUID
	Number   int
	Name     string
	Plan     domain.CampPlan
}

// Create adds a camp to a region the caller manages, for a season that is
// not closed.
func (s *Camps) Create(ctx context.Context, in NewCamp) (Seen[*domain.Camp], error) {
	var none Seen[*domain.Camp]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	id, err := newID()
	if err != nil {
		return none, err
	}
	var camp *domain.Camp
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		region, err := s.regions.FindByID(ctx, in.RegionID)
		if err != nil {
			return err
		}
		if err := ensureManageable(actor, region.Path(), domain.ErrRegionNotFound); err != nil {
			return err
		}
		season, err := s.seasons.LockShared(ctx, in.SeasonID)
		if err != nil {
			return err
		}
		if camp, err = domain.NewCamp(id, region, season, in.Number, in.Name, s.now()); err != nil {
			return err
		}
		if err := camp.SetPlan(in.Plan, s.now()); err != nil {
			return err
		}
		if err := s.camps.Insert(ctx, camp); err != nil {
			return err
		}
		return s.record(ctx, actor, entityCamp, didCreate, id, nil, campRecord(camp), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, camp, camp.Path()), nil
}

func (s *Camps) Rename(ctx context.Context, id uuid.UUID, name string) (Seen[*domain.Camp], error) {
	return s.change(ctx, id, func(c *domain.Camp) error { return c.Rename(name, s.now()) })
}

// SetPlan replaces what the documents of the season say about the camp.
func (s *Camps) SetPlan(ctx context.Context, id uuid.UUID, plan domain.CampPlan) (Seen[*domain.Camp], error) {
	return s.change(ctx, id, func(c *domain.Camp) error { return c.SetPlan(plan, s.now()) })
}

func (s *Camps) change(ctx context.Context, id uuid.UUID, change func(*domain.Camp) error) (Seen[*domain.Camp], error) {
	var none Seen[*domain.Camp]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var camp *domain.Camp
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if camp, err = s.changeable(ctx, id); err != nil {
			return err
		}
		before := campRecord(camp)
		if err := change(camp); err != nil {
			return err
		}
		if err := s.camps.Update(ctx, camp); err != nil {
			return err
		}
		return s.record(ctx, actor, entityCamp, didUpdate, id, before, campRecord(camp), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, camp, camp.Path()), nil
}

// Delete removes an empty camp nobody is assigned to.
func (s *Camps) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camp, err := s.changeable(ctx, id)
		if err != nil {
			return err
		}
		if err := s.camps.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entityCamp, didDelete, id, campRecord(camp), nil, nil)
	})
}

// changeable locks the camp for a change by the caller: it must be theirs
// to manage, and its season must not be closed.
func (s *Camps) changeable(ctx context.Context, id uuid.UUID) (*domain.Camp, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	camp, err := s.camps.LockByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := ensureManageable(actor, camp.Path(), domain.ErrCampNotFound); err != nil {
		return nil, err
	}
	if err := ensureSeasonOpen(ctx, s.seasons, camp.SeasonID); err != nil {
		return nil, err
	}
	return camp, nil
}

// ensureSeasonOpen admits a change to something of the season, and keeps
// the season from being closed while the change is under way.
func ensureSeasonOpen(ctx context.Context, seasons seasonGate, seasonID uuid.UUID) error {
	season, err := seasons.LockShared(ctx, seasonID)
	if err != nil {
		return err
	}
	return season.EnsureOpen()
}

func (s *Camps) Get(ctx context.Context, id uuid.UUID) (Seen[*domain.Camp], error) {
	var none Seen[*domain.Camp]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var camp *domain.Camp
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if camp, err = s.camps.FindByID(ctx, id); err != nil {
			return err
		}
		return ensureVisible(actor, camp.Path(), domain.ErrCampNotFound)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, camp, camp.Path()), nil
}

// ListCamps selects one page of camps; uuid.Nil means "any".
type ListCamps struct {
	PageRequest
	SeasonID uuid.UUID
	SectorID uuid.UUID
	RegionID uuid.UUID
}

func (s *Camps) List(ctx context.Context, in ListCamps) (Page[Seen[*domain.Camp]], error) {
	var none Page[Seen[*domain.Camp]]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	limit := in.size()
	var camps []*domain.Camp
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camps, err = s.camps.List(ctx, CampFilter{
			Visible: actor.Scope(), SeasonID: in.SeasonID, SectorID: in.SectorID, RegionID: in.RegionID,
			After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return none, err
	}
	return page(actor, camps, limit,
		func(c *domain.Camp) uuid.UUID { return c.ID }, func(c *domain.Camp) scope.Path { return c.Path() }), nil
}

func campRecord(c *domain.Camp) map[string]any {
	return map[string]any{
		"season_id": c.SeasonID, "sector_id": c.SectorID, "region_id": c.RegionID,
		"number": c.Number, "name": c.Name, "plan": c.Plan,
	}
}
