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
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error)
	}
	sectors interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error)
	}
	regions interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error)
	}
	contractors interface {
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error)
	}
	seasons seasonGate
	tents   tentStore
}

func NewTents(tx Transactor, camps campStore, sectors sectorStore, regions regionStore,
	contractors contractorStore, seasons seasonGate, tents tentStore, log audit.Recorder, now func() time.Time) *Tents {
	return &Tents{
		base:  base{tx: tx, log: log, now: now},
		camps: camps, sectors: sectors, regions: regions, contractors: contractors,
		seasons: seasons, tents: tents,
	}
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
		camp, place, err := s.campToAddTo(ctx, actor, campID)
		if err != nil {
			return err
		}
		if err := s.ensureContractors(ctx, attrs.Components); err != nil {
			return err
		}
		if tent, err = domain.NewTent(id, camp, place, attrs, s.now()); err != nil {
			return err
		}
		if err := s.ensureStanding(ctx, camp, tent); err != nil {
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

// Import adds many tents to one camp at once, or none of them.
func (s *Tents) Import(ctx context.Context, campID uuid.UUID, rows []domain.TentAttributes) (int, error) {
	actor, err := caller(ctx)
	if err != nil {
		return 0, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		camp, place, err := s.campToAddTo(ctx, actor, campID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := s.ensureContractors(ctx, row.Components); err != nil {
				return err
			}
		}
		tents, err := domain.NewTents(camp, place, rows, newID, s.now())
		if err != nil {
			return err
		}
		if err := s.ensureNamesFree(ctx, camp.ID, tents); err != nil {
			return err
		}
		if err := s.ensureStanding(ctx, camp, tents...); err != nil {
			return err
		}
		if err := s.tents.InsertAll(ctx, tents); err != nil {
			return err
		}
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

// ensureStanding refuses tents that would stand outside the camp or on other
// tents. It says nothing about a tent without a place, or about a camp whose
// boundary nobody has given.
func (s *Tents) ensureStanding(ctx context.Context, camp *domain.Camp, tents ...*domain.Tent) error {
	placed := map[uuid.UUID]domain.StandingTent{}
	for _, tent := range tents {
		if t, ok := tent.Standing(); ok {
			t.Moved = true
			placed[t.ID] = t
		}
	}
	if len(placed) == 0 || camp.Place == nil {
		return nil
	}
	// Held, so that nobody moves the boundary or adds tents meanwhile.
	camp, err := s.camps.LockByID(ctx, camp.ID)
	if err != nil {
		return err
	}
	all, err := s.tents.LockStanding(ctx, camp.ID)
	if err != nil {
		return err
	}
	for i, t := range all {
		if now, ok := placed[t.ID]; ok {
			all[i] = now
			delete(placed, t.ID)
		}
	}
	for _, t := range placed {
		all = append(all, t)
	}
	return camp.CheckTents(all)
}

// ensureContractors checks every assigned firm exists and is active, and
// replaces the client-supplied name with the directory's so a tent cannot
// carry a forged or stale contractor name.
func (s *Tents) ensureContractors(ctx context.Context, assignments []domain.ComponentAssignment) error {
	for i := range assignments {
		a := &assignments[i]
		if a.ContractorID == uuid.Nil {
			continue
		}
		contractor, err := s.contractors.FindByID(ctx, a.ContractorID)
		if err != nil {
			return err
		}
		if contractor.Status != domain.ContractorActive {
			return domain.ErrContractorInactive
		}
		a.ContractorName = contractor.Name
	}
	return nil
}

// campToAddTo loads the camp for adding tents to it and the place codes used
// to compose the tent's resolvable address.
func (s *Tents) campToAddTo(ctx context.Context, actor authz.Principal, campID uuid.UUID) (*domain.Camp, domain.TentPlace, error) {
	camp, err := s.camps.FindByID(ctx, campID)
	if err != nil {
		return nil, domain.TentPlace{}, err
	}
	if err := ensureManageable(actor, camp.Path(), domain.ErrCampNotFound); err != nil {
		return nil, domain.TentPlace{}, err
	}
	if err := ensureSeasonOpen(ctx, s.seasons, camp.SeasonID); err != nil {
		return nil, domain.TentPlace{}, err
	}
	place, err := s.placeOf(ctx, camp)
	if err != nil {
		return nil, domain.TentPlace{}, err
	}
	return camp, place, nil
}

func (s *Tents) placeOf(ctx context.Context, camp *domain.Camp) (domain.TentPlace, error) {
	sector, err := s.sectors.FindByID(ctx, camp.SectorID)
	if err != nil {
		return domain.TentPlace{}, err
	}
	region, err := s.regions.FindByID(ctx, camp.RegionID)
	if err != nil {
		return domain.TentPlace{}, err
	}
	return domain.TentPlace{SectorCode: sector.Code, RegionCode: region.Code, CampNumber: camp.Number}, nil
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
		camp, err := s.camps.FindByID(ctx, tent.CampID)
		if err != nil {
			return err
		}
		place, err := s.placeOf(ctx, camp)
		if err != nil {
			return err
		}
		if err := s.ensureContractors(ctx, attrs.Components); err != nil {
			return err
		}
		before := tentRecord(tent)
		stood, _ := tent.Standing()
		if err := tent.Update(place, attrs, s.now()); err != nil {
			return err
		}
		if now, _ := tent.Standing(); !now.StaysAs(stood) {
			if err := s.ensureStanding(ctx, camp, tent); err != nil {
				return err
			}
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
	Audience domain.Audience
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
			Visible: actor.Scope(), SectorID: in.SectorID, RegionID: in.RegionID, CampID: in.CampID,
			Audience: in.Audience, After: in.After, Limit: limit + 1,
		})
		return err
	})
	if err != nil {
		return none, err
	}
	return page(actor, tents, limit,
		func(t *domain.Tent) uuid.UUID { return t.ID }, func(t *domain.Tent) scope.Path { return t.Path() }), nil
}

// ListBrief returns every tent the caller may see at once, in short.
func (s *Tents) ListBrief(ctx context.Context) ([]TentBrief, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var tents []TentBrief
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		tents, err = s.tents.ListBrief(ctx, actor.Scope())
		return err
	})
	return tents, err
}

func tentRecord(t *domain.Tent) map[string]any {
	record := map[string]any{
		"camp_id": t.CampID, "code": t.Code, "number": t.Number, "name": t.Name,
		"audience": string(t.Audience), "category": string(t.Category), "status": string(t.Status),
	}
	if t.ServiceClass != "" {
		record["service_class"] = string(t.ServiceClass)
	}
	if t.QualityGrade != "" {
		record["quality_grade"] = string(t.QualityGrade)
	}
	if t.PublicKind != "" {
		record["public_kind"] = string(t.PublicKind)
	}
	if t.MaxCapacity > 0 {
		record["max_capacity"] = t.MaxCapacity
	}
	if len(t.Components) > 0 {
		comps := make([]map[string]any, 0, len(t.Components))
		for _, c := range t.Components {
			comps = append(comps, map[string]any{
				"component": string(c.Component), "contractor_id": c.ContractorID,
				"handover_status": string(c.HandoverStatus),
			})
		}
		record["components"] = comps
	}
	return record
}
