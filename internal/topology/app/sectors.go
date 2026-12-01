package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Sectors manages the top level of the tree.
type Sectors struct {
	base
	sectors sectorStore
	tents   placeCodeRewriter
}

func NewSectors(tx Transactor, sectors sectorStore, tents placeCodeRewriter, log audit.Recorder, now func() time.Time) *Sectors {
	return &Sectors{base: base{tx: tx, log: log, now: now}, sectors: sectors, tents: tents}
}

// Create adds a sector. A sector hangs off the company itself, so only
// someone who manages the whole tree may add one.
func (s *Sectors) Create(ctx context.Context, code, name string) (Seen[*domain.Sector], error) {
	var none Seen[*domain.Sector]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	if err := ensureManageable(actor, scope.Path{}, scope.ErrOutOfScope); err != nil {
		return none, err
	}
	id, err := newID()
	if err != nil {
		return none, err
	}
	sector, err := domain.NewSector(id, actor.TenantID, code, name, s.now())
	if err != nil {
		return none, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.sectors.Insert(ctx, sector); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySector, didCreate, id, nil, sectorRecord(sector), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, sector, sector.Path()), nil
}

// Update replaces the place code and display name of a sector.
func (s *Sectors) Update(ctx context.Context, id uuid.UUID, code, name string) (Seen[*domain.Sector], error) {
	var none Seen[*domain.Sector]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var sector *domain.Sector
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if sector, err = s.sectors.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureManageable(actor, sector.Path(), domain.ErrSectorNotFound); err != nil {
			return err
		}
		before := sectorRecord(sector)
		beforeCode := sector.Code
		if err := sector.Update(code, name, s.now()); err != nil {
			return err
		}
		if err := s.sectors.Update(ctx, sector); err != nil {
			return err
		}
		if sector.Code != beforeCode {
			if err := s.tents.RewriteCodesUnderSector(ctx, sector.ID, sector.Code, s.now()); err != nil {
				return err
			}
		}
		return s.record(ctx, actor, entitySector, didUpdate, id, before, sectorRecord(sector), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, sector, sector.Path()), nil
}

// Rename keeps the place code and changes only the display name.
func (s *Sectors) Rename(ctx context.Context, id uuid.UUID, name string) (Seen[*domain.Sector], error) {
	var none Seen[*domain.Sector]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var sector *domain.Sector
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if sector, err = s.sectors.LockByID(ctx, id); err != nil {
			return err
		}
		if err := ensureManageable(actor, sector.Path(), domain.ErrSectorNotFound); err != nil {
			return err
		}
		before := sectorRecord(sector)
		if err := sector.Rename(name, s.now()); err != nil {
			return err
		}
		if err := s.sectors.Update(ctx, sector); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySector, didUpdate, id, before, sectorRecord(sector), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, sector, sector.Path()), nil
}

// Delete removes an empty sector nobody is assigned to.
func (s *Sectors) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		sector, err := s.sectors.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := ensureManageable(actor, sector.Path(), domain.ErrSectorNotFound); err != nil {
			return err
		}
		if err := s.sectors.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySector, didDelete, id, sectorRecord(sector), nil, nil)
	})
}

func (s *Sectors) Get(ctx context.Context, id uuid.UUID) (Seen[*domain.Sector], error) {
	var none Seen[*domain.Sector]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var sector *domain.Sector
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if sector, err = s.sectors.FindByID(ctx, id); err != nil {
			return err
		}
		return ensureVisible(actor, sector.Path(), domain.ErrSectorNotFound)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, sector, sector.Path()), nil
}

// List returns the sectors the caller manages or works in.
func (s *Sectors) List(ctx context.Context, in PageRequest) (Page[Seen[*domain.Sector]], error) {
	var none Page[Seen[*domain.Sector]]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	limit := in.size()
	var sectors []*domain.Sector
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		sectors, err = s.sectors.List(ctx, SectorFilter{Visible: actor.Scope(), After: in.After, Limit: limit + 1})
		return err
	})
	if err != nil {
		return none, err
	}
	return page(actor, sectors, limit,
		func(s *domain.Sector) uuid.UUID { return s.ID }, func(s *domain.Sector) scope.Path { return s.Path() }), nil
}

func sectorRecord(s *domain.Sector) map[string]any {
	return map[string]any{"code": s.Code, "name": s.Name}
}
