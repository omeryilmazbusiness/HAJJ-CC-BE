package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Tents manages the tents of the camps. A tent shares its camp's season.
type Tents struct {
	base
	camps interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error)
	}
	seasons seasonGate
	tents   tentStore
}

func NewTents(tx Transactor, camps campStore, seasons seasonGate, tents tentStore, log audit.Recorder, now func() time.Time) *Tents {
	return &Tents{base: base{tx: tx, log: log, now: now}, camps: camps, seasons: seasons, tents: tents}
}

// Create adds a tent to a camp the caller manages.
func (s *Tents) Create(ctx context.Context, campID uuid.UUID, attrs domain.TentAttributes) (Seen[*domain.Tent], error) {
	var none Seen[*domain.Tent]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	id, err := newID()
	if err != nil {
		return none, err
	}
	var tent *domain.Tent
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camp, err := s.campToAddTo(ctx, actor, campID)
		if err != nil {
			return err
		}
		if tent, err = domain.NewTent(id, camp, attrs, s.now()); err != nil {
			return err
		}
		if err := s.tents.Insert(ctx, tent); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTent, didCreate, id, nil, tentRecord(tent), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, tent, tent.Path()), nil
}

// Import adds many tents to one camp at once, or none of them: a camp is
// set up from a list, and half a list is worse than none. Every problem is
// reported with the position of its row.
func (s *Tents) Import(ctx context.Context, campID uuid.UUID, rows []domain.TentAttributes) (int, error) {
	actor, err := caller(ctx)
	if err != nil {
		return 0, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camp, err := s.campToAddTo(ctx, actor, campID)
		if err != nil {
			return err
		}
		tents, err := domain.NewTents(camp, rows, newID, s.now())
		if err != nil {
			return err
		}
		if err := s.ensureNamesFree(ctx, camp.ID, tents); err != nil {
			return err
		}
		if err := s.tents.InsertAll(ctx, tents); err != nil {
			return err
		}
		// One entry for the import, not one per tent: the log says who set
		// the camp up and when, the tents themselves say what was added.
		return s.record(ctx, actor, entityCamp, didImport, camp.ID, nil, nil, map[string]any{"tents": len(tents)})
	})
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func (s *Tents) ensureNamesFree(ctx context.Context, campID uuid.UUID, tents []*domain.Tent) error {
	names := make([]string, len(tents))
	for i, tent := range tents {
		names[i] = tent.Name
	}
	taken, err := s.tents.NamesTaken(ctx, campID, names)
	if err != nil || len(taken) == 0 {
		return err
	}
	for i := range taken {
		taken[i] = strings.ToLower(taken[i])
	}
	fields := map[string]string{}
	for i, name := range names {
		if slices.Contains(taken, strings.ToLower(name)) {
			fields[fmt.Sprintf("tents[%d].name", i)] = "is already used by a tent of the camp"
		}
	}
	return domain.ErrTentImportInvalid.WithFields(fields)
}

// campToAddTo loads the camp for adding tents to it: the caller must manage
// it and its season must not be closed.
func (s *Tents) campToAddTo(ctx context.Context, actor authz.Principal, campID uuid.UUID) (*domain.Camp, error) {
	camp, err := s.camps.FindByID(ctx, campID)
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

func (s *Tents) Update(ctx context.Context, id uuid.UUID, attrs domain.TentAttributes) (Seen[*domain.Tent], error) {
	var none Seen[*domain.Tent]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var tent *domain.Tent
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if tent, err = s.changeable(ctx, actor, id); err != nil {
			return err
		}
		before := tentRecord(tent)
		if err := tent.Update(attrs, s.now()); err != nil {
			return err
		}
		if err := s.tents.Update(ctx, tent); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTent, didUpdate, id, before, tentRecord(tent), nil)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, tent, tent.Path()), nil
}

// Delete removes a tent nobody is assigned to.
func (s *Tents) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := caller(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		tent, err := s.changeable(ctx, actor, id)
		if err != nil {
			return err
		}
		if err := s.tents.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entityTent, didDelete, id, tentRecord(tent), nil, nil)
	})
}

// changeable locks the tent for a change by the caller: it must be theirs
// to manage, and its camp's season must not be closed.
func (s *Tents) changeable(ctx context.Context, actor authz.Principal, id uuid.UUID) (*domain.Tent, error) {
	tent, err := s.tents.LockByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := ensureManageable(actor, tent.Path(), domain.ErrTentNotFound); err != nil {
		return nil, err
	}
	camp, err := s.camps.FindByID(ctx, tent.CampID)
	if err != nil {
		return nil, err
	}
	if err := ensureSeasonOpen(ctx, s.seasons, camp.SeasonID); err != nil {
		return nil, err
	}
	return tent, nil
}

func (s *Tents) Get(ctx context.Context, id uuid.UUID) (Seen[*domain.Tent], error) {
	var none Seen[*domain.Tent]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	var tent *domain.Tent
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if tent, err = s.tents.FindByID(ctx, id); err != nil {
			return err
		}
		return ensureVisible(actor, tent.Path(), domain.ErrTentNotFound)
	})
	if err != nil {
		return none, err
	}
	return seen(actor, tent, tent.Path()), nil
}

// ListTents selects one page of tents; uuid.Nil and "" mean "any".
type ListTents struct {
	PageRequest
	SectorID uuid.UUID
	RegionID uuid.UUID
	CampID   uuid.UUID
	Type     domain.TentType
}

func (s *Tents) List(ctx context.Context, in ListTents) (Page[Seen[*domain.Tent]], error) {
	var none Page[Seen[*domain.Tent]]
	actor, err := caller(ctx)
	if err != nil {
		return none, err
	}
	limit := in.size()
	var tents []*domain.Tent
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		tents, err = s.tents.List(ctx, TentFilter{
			Visible: actor.Scope(), SectorID: in.SectorID, RegionID: in.RegionID, CampID: in.CampID, Type: in.Type,
			After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return none, err
	}
	return page(actor, tents, limit,
		func(t *domain.Tent) uuid.UUID { return t.ID }, func(t *domain.Tent) scope.Path { return t.Path() }), nil
}

func tentRecord(t *domain.Tent) map[string]any {
	record := map[string]any{"camp_id": t.CampID, "name": t.Name, "type": string(t.Type)}
	if t.Capacity > 0 {
		record["capacity"] = t.Capacity
	}
	switch t.Type {
	case domain.TentHajj:
		record["package_tier"], record["package_grade"] = string(t.Package.Tier), string(t.Package.Grade)
	case domain.TentPublic:
		record["public_kind"] = string(t.PublicKind)
		record["opens_at"], record["closes_at"] = t.Hours.OpensAt.String(), t.Hours.ClosesAt.String()
	}
	return record
}
