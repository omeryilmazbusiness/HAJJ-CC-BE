// Package topologytest provides in-memory stand-ins for the topology ports,
// for tests that do not need a database.
//
// The store imitates what the use cases rely on in the real one: a failed
// transaction leaves nothing behind, a transaction sees only its tenant's
// rows, names are unique among siblings, at most one season is active, and
// a node that still has something below it, or someone assigned to it,
// cannot be deleted.
package topologytest

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// ErrNoTenantScope is returned when a store is used outside a tenant
// transaction, which the real repositories refuse as well.
var ErrNoTenantScope = errors.New("topologytest: no tenant-scoped transaction")

var errTenantScopeMismatch = errors.New("topologytest: nested transaction for another tenant")

// AuditRecord is a recorded audit entry with the tenant it was recorded for.
type AuditRecord struct {
	audit.Entry
	TenantID uuid.UUID
}

type state struct {
	seasons     map[uuid.UUID]domain.SeasonSnapshot
	sectors     map[uuid.UUID]domain.Sector
	regions     map[uuid.UUID]domain.Region
	camps       map[uuid.UUID]domain.Camp
	tents       map[uuid.UUID]domain.Tent
	items       map[uuid.UUID]domain.Items
	contractors map[uuid.UUID]domain.Contractor
	staffed     map[uuid.UUID]bool
	audit       []AuditRecord
}

func (s state) clone() state {
	return state{
		seasons:     maps.Clone(s.seasons),
		sectors:     maps.Clone(s.sectors),
		regions:     maps.Clone(s.regions),
		camps:       maps.Clone(s.camps),
		tents:       maps.Clone(s.tents),
		items:       maps.Clone(s.items),
		contractors: maps.Clone(s.contractors),
		staffed:     maps.Clone(s.staffed),
		audit:       slices.Clone(s.audit),
	}
}

// Store holds every topology table in memory.
type Store struct {
	mu sync.Mutex
	state
}

func NewStore() *Store {
	return &Store{state: state{
		seasons:     map[uuid.UUID]domain.SeasonSnapshot{},
		sectors:     map[uuid.UUID]domain.Sector{},
		regions:     map[uuid.UUID]domain.Region{},
		camps:       map[uuid.UUID]domain.Camp{},
		tents:       map[uuid.UUID]domain.Tent{},
		items:       map[uuid.UUID]domain.Items{},
		contractors: map[uuid.UUID]domain.Contractor{},
		staffed:     map[uuid.UUID]bool{},
	}}
}

type tenantKey struct{}

// WithinTenantTx runs fn scoped to a tenant and undoes everything fn stored
// if it fails. A nested call for the same tenant joins the outer one.
func (s *Store) WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error {
	if tenantID == uuid.Nil {
		return ErrNoTenantScope
	}
	if outer, ok := ctx.Value(tenantKey{}).(uuid.UUID); ok {
		if outer != tenantID {
			return errTenantScopeMismatch
		}
		return fn(ctx)
	}
	s.mu.Lock()
	before := s.state.clone()
	s.mu.Unlock()

	err := fn(context.WithValue(ctx, tenantKey{}, tenantID))
	if err != nil {
		s.mu.Lock()
		s.state = before
		s.mu.Unlock()
	}
	return err
}

// begin returns the tenant the transaction is scoped to, holding the store.
// The caller must call the returned function when done.
func (s *Store) begin(ctx context.Context) (tenantID uuid.UUID, done func(), err error) {
	tenantID, ok := ctx.Value(tenantKey{}).(uuid.UUID)
	if !ok {
		return uuid.Nil, nil, ErrNoTenantScope
	}
	s.mu.Lock()
	return tenantID, s.mu.Unlock, nil
}

func (s *Store) Seasons() *Seasons         { return &Seasons{s} }
func (s *Store) Sectors() *Sectors         { return &Sectors{s} }
func (s *Store) Regions() *Regions         { return &Regions{s} }
func (s *Store) Camps() *Camps             { return &Camps{s} }
func (s *Store) Tents() *Tents             { return &Tents{s} }
func (s *Store) Contractors() *Contractors { return &Contractors{s} }
func (s *Store) Audit() *Audit             { return &Audit{s} }

// Staff marks a node as having someone assigned to it, which keeps it from
// being deleted the way the assignment's foreign key does.
func (s *Store) Staff(nodeID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.staffed[nodeID] = true
}

// Counts returns how many nodes of each level are stored, across tenants.
func (s *Store) Counts() (sectors, regions, camps, tents int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sectors), len(s.regions), len(s.camps), len(s.tents)
}

// sameName compares names the way the unique indexes do.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

// after reports whether id sorts after the cursor, in the order lists are
// returned in.
func after(id, cursor uuid.UUID) bool { return bytes.Compare(id[:], cursor[:]) > 0 }

func byID(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

func limited[T any](rows []T, limit int) []T {
	if limit > 0 && len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

// --- seasons ----------------------------------------------------------------

// Seasons stands in for the seasons table.
type Seasons struct{ s *Store }

func (r *Seasons) Insert(ctx context.Context, season *domain.Season) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	snap := season.Snapshot()
	if snap.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	for _, other := range r.s.seasons {
		if other.TenantID == tenantID && other.Year == snap.Year {
			return domain.ErrSeasonYearTaken
		}
	}
	r.s.seasons[snap.ID] = snap
	return nil
}

func (r *Seasons) FindByID(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	snap, ok := r.s.seasons[id]
	if !ok || snap.TenantID != tenantID {
		return nil, domain.ErrSeasonNotFound
	}
	return domain.RehydrateSeason(snap), nil
}

func (r *Seasons) LockByID(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return r.FindByID(ctx, id)
}

func (r *Seasons) LockShared(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return r.FindByID(ctx, id)
}

func (r *Seasons) Update(ctx context.Context, season *domain.Season) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	snap := season.Snapshot()
	if stored, ok := r.s.seasons[snap.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrSeasonNotFound
	}
	if snap.Status == domain.SeasonActive {
		for _, other := range r.s.seasons {
			if other.TenantID == tenantID && other.ID != snap.ID && other.Status == domain.SeasonActive {
				return domain.ErrSeasonAlreadyActive
			}
		}
	}
	r.s.seasons[snap.ID] = snap
	return nil
}

func (r *Seasons) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if snap, ok := r.s.seasons[id]; !ok || snap.TenantID != tenantID {
		return domain.ErrSeasonNotFound
	}
	for _, camp := range r.s.camps {
		if camp.SeasonID == id {
			return domain.ErrSeasonInUse
		}
	}
	delete(r.s.seasons, id)
	return nil
}

func (r *Seasons) List(ctx context.Context) ([]*domain.Season, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var snaps []domain.SeasonSnapshot
	for _, snap := range r.s.seasons {
		if snap.TenantID == tenantID {
			snaps = append(snaps, snap)
		}
	}
	slices.SortFunc(snaps, func(a, b domain.SeasonSnapshot) int { return b.Year - a.Year })
	seasons := make([]*domain.Season, len(snaps))
	for i, snap := range snaps {
		seasons[i] = domain.RehydrateSeason(snap)
	}
	return seasons, nil
}

// --- sectors ----------------------------------------------------------------

// Sectors stands in for the sectors table.
type Sectors struct{ s *Store }

func (r *Sectors) nameTaken(tenantID, except uuid.UUID, name string) bool {
	for _, other := range r.s.sectors {
		if other.TenantID == tenantID && other.ID != except && sameName(other.Name, name) {
			return true
		}
	}
	return false
}

func (r *Sectors) codeTaken(tenantID, except uuid.UUID, code string) bool {
	for _, other := range r.s.sectors {
		if other.TenantID == tenantID && other.ID != except && strings.EqualFold(other.Code, code) {
			return true
		}
	}
	return false
}

func (r *Sectors) Insert(ctx context.Context, sector *domain.Sector) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if sector.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	if r.nameTaken(tenantID, sector.ID, sector.Name) {
		return domain.ErrSectorNameTaken
	}
	if r.codeTaken(tenantID, sector.ID, sector.Code) {
		return domain.ErrSectorCodeTaken
	}
	r.s.sectors[sector.ID] = *sector
	return nil
}

func (r *Sectors) FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	sector, ok := r.s.sectors[id]
	if !ok || sector.TenantID != tenantID {
		return nil, domain.ErrSectorNotFound
	}
	return &sector, nil
}

func (r *Sectors) LockByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error) {
	return r.FindByID(ctx, id)
}

func (r *Sectors) Update(ctx context.Context, sector *domain.Sector) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.sectors[sector.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrSectorNotFound
	}
	if r.nameTaken(tenantID, sector.ID, sector.Name) {
		return domain.ErrSectorNameTaken
	}
	if r.codeTaken(tenantID, sector.ID, sector.Code) {
		return domain.ErrSectorCodeTaken
	}
	r.s.sectors[sector.ID] = *sector
	return nil
}

func (r *Sectors) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.sectors[id]; !ok || stored.TenantID != tenantID {
		return domain.ErrSectorNotFound
	}
	if r.s.staffed[id] {
		return domain.ErrSectorInUse
	}
	for _, region := range r.s.regions {
		if region.SectorID == id {
			return domain.ErrSectorInUse
		}
	}
	delete(r.s.sectors, id)
	return nil
}

func (r *Sectors) List(ctx context.Context, f app.SectorFilter) ([]*domain.Sector, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var out []*domain.Sector
	for _, sector := range r.s.sectors {
		if sector.TenantID == tenantID && f.Visible.Touches(sector.Path()) && after(sector.ID, f.After) {
			out = append(out, &sector)
		}
	}
	slices.SortFunc(out, func(a, b *domain.Sector) int { return byID(a.ID, b.ID) })
	return limited(out, f.Limit), nil
}

// --- regions ----------------------------------------------------------------

// Regions stands in for the regions table.
type Regions struct{ s *Store }

func (r *Regions) nameTaken(region *domain.Region) bool {
	for _, other := range r.s.regions {
		if other.TenantID == region.TenantID && other.SectorID == region.SectorID && other.ID != region.ID && sameName(other.Name, region.Name) {
			return true
		}
	}
	return false
}

func (r *Regions) codeTaken(region *domain.Region) bool {
	for _, other := range r.s.regions {
		if other.TenantID == region.TenantID && other.SectorID == region.SectorID && other.ID != region.ID && strings.EqualFold(other.Code, region.Code) {
			return true
		}
	}
	return false
}

func (r *Regions) Insert(ctx context.Context, region *domain.Region) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if region.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	if sector, ok := r.s.sectors[region.SectorID]; !ok || sector.TenantID != tenantID {
		return domain.ErrSectorNotFound
	}
	if r.nameTaken(region) {
		return domain.ErrRegionNameTaken
	}
	if r.codeTaken(region) {
		return domain.ErrRegionCodeTaken
	}
	r.s.regions[region.ID] = *region
	return nil
}

func (r *Regions) FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	region, ok := r.s.regions[id]
	if !ok || region.TenantID != tenantID {
		return nil, domain.ErrRegionNotFound
	}
	return &region, nil
}

func (r *Regions) LockByID(ctx context.Context, id uuid.UUID) (*domain.Region, error) {
	return r.FindByID(ctx, id)
}

func (r *Regions) Update(ctx context.Context, region *domain.Region) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.regions[region.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrRegionNotFound
	}
	if r.nameTaken(region) {
		return domain.ErrRegionNameTaken
	}
	if r.codeTaken(region) {
		return domain.ErrRegionCodeTaken
	}
	r.s.regions[region.ID] = *region
	return nil
}

func (r *Regions) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.regions[id]; !ok || stored.TenantID != tenantID {
		return domain.ErrRegionNotFound
	}
	if r.s.staffed[id] {
		return domain.ErrRegionInUse
	}
	for _, camp := range r.s.camps {
		if camp.RegionID == id {
			return domain.ErrRegionInUse
		}
	}
	delete(r.s.regions, id)
	return nil
}

func (r *Regions) List(ctx context.Context, f app.RegionFilter) ([]*domain.Region, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var out []*domain.Region
	for _, region := range r.s.regions {
		if region.TenantID != tenantID || !f.Visible.Touches(region.Path()) || !after(region.ID, f.After) {
			continue
		}
		if f.SectorID != uuid.Nil && region.SectorID != f.SectorID {
			continue
		}
		out = append(out, &region)
	}
	slices.SortFunc(out, func(a, b *domain.Region) int { return byID(a.ID, b.ID) })
	return limited(out, f.Limit), nil
}

// --- camps ------------------------------------------------------------------

// Camps stands in for the camps table.
type Camps struct{ s *Store }

func (r *Camps) nameTaken(camp *domain.Camp) bool {
	for _, other := range r.s.camps {
		if other.TenantID == camp.TenantID && other.SeasonID == camp.SeasonID && other.RegionID == camp.RegionID &&
			other.ID != camp.ID && sameName(other.Name, camp.Name) {
			return true
		}
	}
	return false
}

func (r *Camps) numberTaken(camp *domain.Camp) bool {
	for _, other := range r.s.camps {
		if other.TenantID == camp.TenantID && other.SeasonID == camp.SeasonID && other.RegionID == camp.RegionID &&
			other.ID != camp.ID && other.Number == camp.Number {
			return true
		}
	}
	return false
}

func (r *Camps) Insert(ctx context.Context, camp *domain.Camp) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if camp.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	if region, ok := r.s.regions[camp.RegionID]; !ok || region.TenantID != tenantID || region.SectorID != camp.SectorID {
		return domain.ErrRegionNotFound
	}
	if season, ok := r.s.seasons[camp.SeasonID]; !ok || season.TenantID != tenantID {
		return domain.ErrSeasonNotFound
	}
	if r.nameTaken(camp) {
		return domain.ErrCampNameTaken
	}
	if r.numberTaken(camp) {
		return domain.ErrCampNumberTaken
	}
	r.s.camps[camp.ID] = *camp
	return nil
}

func (r *Camps) FindByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	camp, ok := r.s.camps[id]
	if !ok || camp.TenantID != tenantID {
		return nil, domain.ErrCampNotFound
	}
	return &camp, nil
}

func (r *Camps) LockByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error) {
	return r.FindByID(ctx, id)
}

func (r *Camps) Update(ctx context.Context, camp *domain.Camp) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.camps[camp.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrCampNotFound
	}
	if r.nameTaken(camp) {
		return domain.ErrCampNameTaken
	}
	r.s.camps[camp.ID] = *camp
	return nil
}

func (r *Camps) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.camps[id]; !ok || stored.TenantID != tenantID {
		return domain.ErrCampNotFound
	}
	if r.s.staffed[id] {
		return domain.ErrCampInUse
	}
	for _, tent := range r.s.tents {
		if tent.CampID == id {
			return domain.ErrCampInUse
		}
	}
	delete(r.s.camps, id)
	return nil
}

func (r *Camps) List(ctx context.Context, f app.CampFilter) ([]*domain.Camp, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var out []*domain.Camp
	for _, camp := range r.s.camps {
		if camp.TenantID != tenantID || !f.Visible.Touches(camp.Path()) || !after(camp.ID, f.After) {
			continue
		}
		if (f.SeasonID != uuid.Nil && camp.SeasonID != f.SeasonID) ||
			(f.SectorID != uuid.Nil && camp.SectorID != f.SectorID) ||
			(f.RegionID != uuid.Nil && camp.RegionID != f.RegionID) {
			continue
		}
		out = append(out, &camp)
	}
	slices.SortFunc(out, func(a, b *domain.Camp) int { return byID(a.ID, b.ID) })
	return limited(out, f.Limit), nil
}

// --- tents ------------------------------------------------------------------

// Tents stands in for the tents table.
type Tents struct{ s *Store }

func (r *Tents) nameTaken(tent *domain.Tent) bool {
	for _, other := range r.s.tents {
		if other.TenantID == tent.TenantID && other.CampID == tent.CampID && other.ID != tent.ID && sameName(other.Name, tent.Name) {
			return true
		}
	}
	return false
}

func (r *Tents) codeTaken(tent *domain.Tent) bool {
	for _, other := range r.s.tents {
		if other.TenantID == tent.TenantID && other.ID != tent.ID && strings.EqualFold(other.Code, tent.Code) {
			return true
		}
	}
	return false
}

func (r *Tents) numberTaken(tent *domain.Tent) bool {
	for _, other := range r.s.tents {
		if other.TenantID == tent.TenantID && other.CampID == tent.CampID && other.ID != tent.ID && other.Number == tent.Number {
			return true
		}
	}
	return false
}

func (r *Tents) insert(tenantID uuid.UUID, tent *domain.Tent) error {
	if tent.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	if camp, ok := r.s.camps[tent.CampID]; !ok || camp.TenantID != tenantID || camp.RegionID != tent.RegionID || camp.SectorID != tent.SectorID {
		return domain.ErrCampNotFound
	}
	for _, c := range tent.Components {
		if _, ok := r.s.contractors[c.ContractorID]; !ok {
			return domain.ErrContractorNotFound
		}
	}
	if r.nameTaken(tent) {
		return domain.ErrTentNameTaken
	}
	if r.codeTaken(tent) {
		return domain.ErrTentCodeTaken
	}
	if r.numberTaken(tent) {
		return domain.ErrTentNumberTaken
	}
	r.s.tents[tent.ID] = *tent
	return nil
}

func (r *Tents) Insert(ctx context.Context, tent *domain.Tent) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	return r.insert(tenantID, tent)
}

func (r *Tents) InsertAll(ctx context.Context, tents []*domain.Tent) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	before := maps.Clone(r.s.tents)
	for _, tent := range tents {
		if err := r.insert(tenantID, tent); err != nil {
			r.s.tents = before
			return err
		}
	}
	return nil
}

func (r *Tents) NamesTaken(ctx context.Context, campID uuid.UUID, names []string) ([]string, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var taken []string
	for _, tent := range r.s.tents {
		if tent.TenantID != tenantID || tent.CampID != campID {
			continue
		}
		if slices.ContainsFunc(names, func(name string) bool { return sameName(name, tent.Name) }) {
			taken = append(taken, tent.Name)
		}
	}
	return taken, nil
}

func (r *Tents) FindByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	tent, ok := r.s.tents[id]
	if !ok || tent.TenantID != tenantID {
		return nil, domain.ErrTentNotFound
	}
	return &tent, nil
}

func (r *Tents) LockByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	return r.FindByID(ctx, id)
}

func (r *Tents) Update(ctx context.Context, tent *domain.Tent) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.tents[tent.ID]; !ok || stored.TenantID != tenantID {
		return domain.ErrTentNotFound
	}
	if r.nameTaken(tent) {
		return domain.ErrTentNameTaken
	}
	if r.codeTaken(tent) {
		return domain.ErrTentCodeTaken
	}
	if r.numberTaken(tent) {
		return domain.ErrTentNumberTaken
	}
	r.s.tents[tent.ID] = *tent
	return nil
}

func (r *Tents) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.tents[id]; !ok || stored.TenantID != tenantID {
		return domain.ErrTentNotFound
	}
	if r.s.staffed[id] {
		return domain.ErrTentInUse
	}
	delete(r.s.tents, id)
	delete(r.s.items, id)
	return nil
}

func (r *Tents) RewriteCodesUnderSector(ctx context.Context, sectorID uuid.UUID, sectorCode string, at time.Time) error {
	return r.rewriteCodes(ctx, at, func(tent domain.Tent) bool { return tent.SectorID == sectorID },
		func(tent domain.Tent, camp domain.Camp, region domain.Region) domain.TentPlace {
			return domain.TentPlace{SectorCode: sectorCode, RegionCode: region.Code, CampNumber: camp.Number}
		})
}

func (r *Tents) RewriteCodesUnderRegion(ctx context.Context, regionID uuid.UUID, regionCode string, at time.Time) error {
	return r.rewriteCodes(ctx, at, func(tent domain.Tent) bool { return tent.RegionID == regionID },
		func(tent domain.Tent, camp domain.Camp, region domain.Region) domain.TentPlace {
			sector := r.s.sectors[tent.SectorID]
			return domain.TentPlace{SectorCode: sector.Code, RegionCode: regionCode, CampNumber: camp.Number}
		})
}

func (r *Tents) rewriteCodes(ctx context.Context, at time.Time, match func(domain.Tent) bool, place func(domain.Tent, domain.Camp, domain.Region) domain.TentPlace) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	next := maps.Clone(r.s.tents)
	for id, tent := range r.s.tents {
		if tent.TenantID != tenantID || !match(tent) {
			continue
		}
		camp, ok := r.s.camps[tent.CampID]
		if !ok {
			return domain.ErrCampNotFound
		}
		region, ok := r.s.regions[tent.RegionID]
		if !ok {
			return domain.ErrRegionNotFound
		}
		tent.Code = domain.ComposeTentCode(place(tent, camp, region), tent.Number)
		tent.UpdatedAt = at.UTC().Truncate(time.Microsecond)
		next[id] = tent
	}
	for id, tent := range next {
		if tent.TenantID != tenantID {
			continue
		}
		for otherID, other := range next {
			if otherID == id || other.TenantID != tenantID {
				continue
			}
			if strings.EqualFold(other.Code, tent.Code) {
				return domain.ErrTentCodeTaken
			}
		}
	}
	r.s.tents = next
	return nil
}

func (r *Tents) List(ctx context.Context, f app.TentFilter) ([]*domain.Tent, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var out []*domain.Tent
	for _, tent := range r.s.tents {
		if tent.TenantID != tenantID || !f.Visible.Touches(tent.Path()) || !after(tent.ID, f.After) {
			continue
		}
		if (f.SectorID != uuid.Nil && tent.SectorID != f.SectorID) ||
			(f.RegionID != uuid.Nil && tent.RegionID != f.RegionID) ||
			(f.CampID != uuid.Nil && tent.CampID != f.CampID) ||
			(f.Audience != "" && tent.Audience != f.Audience) {
			continue
		}
		out = append(out, &tent)
	}
	slices.SortFunc(out, func(a, b *domain.Tent) int { return byID(a.ID, b.ID) })
	return limited(out, f.Limit), nil
}

// ListBrief returns all tents in short.
func (r *Tents) ListBrief(ctx context.Context, visible scope.Set) ([]app.TentBrief, error) {
	tents, err := r.List(ctx, app.TentFilter{Visible: visible, Limit: len(r.s.tents) + 1})
	out := make([]app.TentBrief, 0, len(tents))
	for _, t := range tents {
		out = append(out, app.TentBrief{
			ID: t.ID, CampID: t.CampID, Number: t.Number, Name: t.Name, Category: string(t.Category), Status: string(t.Status),
			MaxCapacity: t.MaxCapacity, WidthM: t.Dimensions.WidthM, LengthM: t.Dimensions.LengthM,
			ModelRef: t.Scene.ModelRef, Seating: t.Structure.SeatingOrSleepingType,
		})
	}
	return out, err
}

// Site returns all tents, each with its own list of things.
func (r *Tents) Site(ctx context.Context, visible scope.Set) (app.TentSite, error) {
	var site app.TentSite
	tents, err := r.ListBrief(ctx, visible)
	for i, t := range tents {
		stored := r.s.tents[t.ID]
		on := app.TentOnSite{TentBrief: t, RotationY: stored.Scene.RotationY, Set: i}
		if p := stored.Scene.Position; stored.Scene.HasPosition {
			on.Position = p[:]
		}
		site.Tents = append(site.Tents, on)
		site.Sets = append(site.Sets, r.s.items[t.ID])
	}
	return site, err
}

func (r *Tents) Items(ctx context.Context, tentID uuid.UUID) (domain.Items, error) {
	_, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return r.s.items[tentID], nil
}

func (r *Tents) ReplaceItems(ctx context.Context, tents map[uuid.UUID]domain.Items) error {
	_, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	maps.Copy(r.s.items, tents)
	return nil
}

func (r *Tents) LockNumbers(ctx context.Context, campID uuid.UUID) (map[int]uuid.UUID, error) {
	tents, err := r.List(ctx, app.TentFilter{Visible: scope.All(), CampID: campID, Limit: len(r.s.tents) + 1})
	ids := make(map[int]uuid.UUID, len(tents))
	for _, t := range tents {
		ids[t.Number] = t.ID
	}
	return ids, err
}

func (r *Camps) LockPlaces(ctx context.Context, seasonID, sectorID uuid.UUID) ([]*domain.Camp, error) {
	camps, err := r.List(ctx, app.CampFilter{Visible: scope.All(), SeasonID: seasonID, SectorID: sectorID, Limit: len(r.s.camps) + 1})
	return slices.DeleteFunc(camps, func(c *domain.Camp) bool { return c.Place == nil }), err
}

func (r *Tents) LockStanding(ctx context.Context, campID uuid.UUID) ([]domain.StandingTent, error) {
	tents, err := r.List(ctx, app.TentFilter{Visible: scope.All(), CampID: campID, Limit: len(r.s.tents) + 1})
	out := make([]domain.StandingTent, len(tents))
	for i, t := range tents {
		out[i], _ = t.Standing()
	}
	return out, err
}

func (r *Tents) Move(ctx context.Context, tents []domain.StandingTent, at time.Time) error {
	_, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	for _, m := range tents {
		t := r.s.tents[m.ID]
		t.Coordinates.Lat, t.Coordinates.Lng = m.At.Lat, m.At.Lng
		t.Scene.Position, t.Scene.HasPosition, t.Scene.RotationY, t.UpdatedAt = m.ScenePosition, true, m.RotationY, at
		r.s.tents[m.ID] = t
	}
	return nil
}

// --- contractors ------------------------------------------------------------

// Contractors stands in for the contractors table.
type Contractors struct{ s *Store }

func (r *Contractors) nameTaken(tenantID, except uuid.UUID, name string) bool {
	for _, other := range r.s.contractors {
		if other.TenantID == tenantID && other.ID != except && sameName(other.Name, name) {
			return true
		}
	}
	return false
}

func (r *Contractors) Insert(ctx context.Context, c *domain.Contractor) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if c.TenantID != tenantID {
		return errTenantScopeMismatch
	}
	if r.nameTaken(tenantID, c.ID, c.Name) {
		return domain.ErrContractorNameTaken
	}
	r.s.contractors[c.ID] = *c
	return nil
}

func (r *Contractors) FindByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	c, ok := r.s.contractors[id]
	if !ok || c.TenantID != tenantID {
		return nil, domain.ErrContractorNotFound
	}
	return &c, nil
}

func (r *Contractors) LockByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error) {
	return r.FindByID(ctx, id)
}

func (r *Contractors) Update(ctx context.Context, c *domain.Contractor) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	stored, ok := r.s.contractors[c.ID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrContractorNotFound
	}
	if r.nameTaken(tenantID, c.ID, c.Name) {
		return domain.ErrContractorNameTaken
	}
	stored.Name, stored.Status, stored.UpdatedAt = c.Name, c.Status, c.UpdatedAt
	r.s.contractors[c.ID] = stored
	return nil
}

func (r *Contractors) UpdateLogo(ctx context.Context, c *domain.Contractor) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	stored, ok := r.s.contractors[c.ID]
	if !ok || stored.TenantID != tenantID {
		return domain.ErrContractorNotFound
	}
	stored.LogoKey, stored.UpdatedAt = c.LogoKey, c.UpdatedAt
	r.s.contractors[c.ID] = stored
	return nil
}

func (r *Contractors) Delete(ctx context.Context, id uuid.UUID) error {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	if stored, ok := r.s.contractors[id]; !ok || stored.TenantID != tenantID {
		return domain.ErrContractorNotFound
	}
	for _, tent := range r.s.tents {
		for _, comp := range tent.Components {
			if comp.ContractorID == id {
				return domain.ErrContractorInUse
			}
		}
	}
	delete(r.s.contractors, id)
	return nil
}

func (r *Contractors) List(ctx context.Context, f app.ContractorFilter) ([]*domain.Contractor, error) {
	tenantID, done, err := r.s.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	var out []*domain.Contractor
	for _, c := range r.s.contractors {
		if c.TenantID == tenantID && after(c.ID, f.After) {
			out = append(out, &c)
		}
	}
	slices.SortFunc(out, func(a, b *domain.Contractor) int { return byID(a.ID, b.ID) })
	return limited(out, f.Limit), nil
}

// --- audit ------------------------------------------------------------------

// Audit stands in for the audit log. Like the real one it takes part in the
// transaction: entries of a failed transaction are gone.
type Audit struct{ s *Store }

func (a *Audit) Record(ctx context.Context, entry audit.Entry) error {
	tenantID, done, err := a.s.begin(ctx)
	if err != nil {
		return err
	}
	defer done()
	a.s.audit = append(a.s.audit, AuditRecord{Entry: entry, TenantID: tenantID})
	return nil
}

// Records returns the tenant's audit entries, oldest first.
func (a *Audit) Records(tenantID uuid.UUID) []AuditRecord {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	var records []AuditRecord
	for _, record := range a.s.audit {
		if record.TenantID == tenantID {
			records = append(records, record)
		}
	}
	return records
}

// Actions returns the names of the tenant's audited actions, oldest first.
func (a *Audit) Actions(tenantID uuid.UUID) []string {
	var actions []string
	for _, record := range a.Records(tenantID) {
		actions = append(actions, record.Action)
	}
	return actions
}
