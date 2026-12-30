package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

const didChangeItems = ".items_updated"

// Site returns every tent the caller may see with its place on the map and
// what stands in it.
func (s *Tents) Site(ctx context.Context) (TentSite, error) {
	actor, err := caller(ctx)
	if err != nil {
		return TentSite{}, err
	}
	var site TentSite
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		site, err = s.tents.Site(ctx, actor.Scope())
		return err
	})
	return site, err
}

// SetItems replaces what stands in a tent.
func (s *Tents) SetItems(ctx context.Context, id uuid.UUID, items domain.Items) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	if err := items.Validate(); err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if _, err := s.changeable(ctx, actor, id); err != nil {
			return err
		}
		before, err := s.tents.Items(ctx, id)
		if err != nil {
			return err
		}
		if err := s.tents.ReplaceItems(ctx, map[uuid.UUID]domain.Items{id: items}); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTent, didChangeItems, id, before, items, nil)
	})
}

// SetCampItems replaces what stands in the named tents of a camp: in all of
// them, or in none.
func (s *Tents) SetCampItems(ctx context.Context, campID uuid.UUID, byNumber map[int]domain.Items) (int, error) {
	actor, err := caller(ctx)
	if err != nil {
		return 0, err
	}
	if err := domain.ValidateCampItems(byNumber); err != nil {
		return 0, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camp, _, err := s.campToAddTo(ctx, actor, campID)
		if err != nil {
			return err
		}
		ids, err := s.tents.LockNumbers(ctx, camp.ID)
		if err != nil {
			return err
		}
		items, unknown := make(map[uuid.UUID]domain.Items, len(byNumber)), map[string]string{}
		for number, list := range byNumber {
			id, ok := ids[number]
			if !ok {
				unknown[fmt.Sprintf("tents[number=%d]", number)] = "is not a tent of the camp"
				continue
			}
			items[id] = list
		}
		if len(unknown) > 0 {
			return domain.ErrTentItemsInvalid.WithFields(unknown)
		}
		if err := s.tents.ReplaceItems(ctx, items); err != nil {
			return err
		}
		return s.record(ctx, actor, entityCamp, didChangeItems, camp.ID, nil, nil, map[string]any{"tents": len(items)})
	})
	if err != nil {
		return 0, err
	}
	return len(byNumber), nil
}
