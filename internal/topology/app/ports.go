// Package app holds the topology use cases, one service per kind of record.
//
// Every use case answers two questions before it touches anything, always in
// this order and always through scope.Set, never by comparing ids itself:
//
//   - may the caller see the node? If not, it does not exist for them: the
//     answer is "not found", whatever they wanted to do with it.
//   - may the caller change it? Seeing is not managing: a camp manager sees
//     the region the camp is in, and is refused when trying to rename it.
package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Transactor runs fn atomically, able to see and write only the given
// tenant's rows. Stores called with the context passed to fn take part in
// the same transaction.
type Transactor interface {
	WithinTenantTx(ctx context.Context, tenantID uuid.UUID, fn func(ctx context.Context) error) error
}

const (
	DefaultPageSize = 50
	MaxPageSize     = 200
)

// PageRequest selects one page of a list. Lists are in creation order.
type PageRequest struct {
	// After is the cursor returned by the previous page; uuid.Nil for the first.
	After uuid.UUID
	// Limit is clamped to 1..MaxPageSize; zero means DefaultPageSize.
	Limit int
}

func (p PageRequest) size() int {
	switch {
	case p.Limit <= 0:
		return DefaultPageSize
	case p.Limit > MaxPageSize:
		return MaxPageSize
	}
	return p.Limit
}

// Page is one page of a list.
type Page[T any] struct {
	Items []T
	// Next is the cursor for the following page, or uuid.Nil on the last page.
	Next uuid.UUID
}

// Seen is a node as one caller sees it.
type Seen[T any] struct {
	Node T
	// InScope is false for a node the caller only sees as context: it lies
	// above what they are responsible for, and they have no say in it.
	InScope bool
}

// The filters name what a list is narrowed to. Visible is always set by the
// use case, from the caller; the rest is what the caller asked for, with
// uuid.Nil and "" meaning "any". Stores return up to Limit rows with an id
// greater than After, in id order.
type (
	SectorFilter struct {
		Visible scope.Set
		After   uuid.UUID
		Limit   int
	}
	RegionFilter struct {
		Visible  scope.Set
		SectorID uuid.UUID
		After    uuid.UUID
		Limit    int
	}
	CampFilter struct {
		Visible  scope.Set
		SeasonID uuid.UUID
		SectorID uuid.UUID
		RegionID uuid.UUID
		After    uuid.UUID
		Limit    int
	}
	TentFilter struct {
		Visible  scope.Set
		SectorID uuid.UUID
		RegionID uuid.UUID
		CampID   uuid.UUID
		Audience domain.Audience
		After    uuid.UUID
		Limit    int
	}
	// TentBrief is what lists and maps need of a tent.
	TentBrief struct {
		ID, CampID      uuid.UUID
		Number          int
		Name            string
		Category        string
		Status          string
		MaxCapacity     int
		WidthM, LengthM float64
		ModelRef        string
		Seating         string
	}
	// TentOnSite is a tent with its place on the 3D map of its sector.
	TentOnSite struct {
		TentBrief
		Position  []float64 // x, height and z in metres; empty when it has no place on the map
		RotationY float64   // degrees
		Set       int       // index into TentSite.Sets
	}
	// TentSite is all tents and every different list of things in them.
	TentSite struct {
		Sets  []domain.Items
		Tents []TentOnSite
	}
	ContractorFilter struct {
		Visible scope.Set // unused; contractors are tenant-wide
		After   uuid.UUID
		Limit   int
	}
)

type (
	seasonStore interface {
		// Insert stores a new season, or returns domain.ErrSeasonYearTaken.
		Insert(ctx context.Context, s *domain.Season) error
		// FindByID returns the season, or domain.ErrSeasonNotFound.
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Season, error)
		// LockByID loads the season and holds it against every concurrent
		// use until the transaction ends.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Season, error)
		// Update persists the season. It returns
		// domain.ErrSeasonAlreadyActive when another season is active.
		Update(ctx context.Context, s *domain.Season) error
		// Delete removes the season, or returns domain.ErrSeasonInUse.
		Delete(ctx context.Context, id uuid.UUID) error
		// List returns the tenant's seasons, latest year first.
		List(ctx context.Context) ([]*domain.Season, error)
	}
	// seasonGate is what changes to camps and tents need of seasons.
	seasonGate interface {
		// LockShared loads the season and keeps it from being closed until
		// the transaction ends, without holding up other changes to what
		// belongs to it.
		LockShared(ctx context.Context, id uuid.UUID) (*domain.Season, error)
	}
	sectorStore interface {
		// Insert stores a new sector, or returns domain.ErrSectorNameTaken.
		Insert(ctx context.Context, s *domain.Sector) error
		// FindByID returns the sector, or domain.ErrSectorNotFound.
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error)
		// LockByID is FindByID holding the row until the transaction ends.
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Sector, error)
		Update(ctx context.Context, s *domain.Sector) error
		// Delete removes the sector, or returns domain.ErrSectorInUse.
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, f SectorFilter) ([]*domain.Sector, error)
	}
	regionStore interface {
		Insert(ctx context.Context, r *domain.Region) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Region, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Region, error)
		Update(ctx context.Context, r *domain.Region) error
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, f RegionFilter) ([]*domain.Region, error)
	}
	campStore interface {
		Insert(ctx context.Context, c *domain.Camp) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Camp, error)
		Update(ctx context.Context, c *domain.Camp) error
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, f CampFilter) ([]*domain.Camp, error)
		// LockPlaces returns the camps of the season in the sector that have
		// a place. No other place can be stored there until the transaction
		// ends.
		LockPlaces(ctx context.Context, seasonID, sectorID uuid.UUID) ([]*domain.Camp, error)
	}
	tentStore interface {
		Insert(ctx context.Context, t *domain.Tent) error
		// InsertAll stores every tent or none. It returns
		// domain.ErrTentNameTaken when one of the names is already used in
		// the camp.
		InsertAll(ctx context.Context, tents []*domain.Tent) error
		// NamesTaken returns which of the names, compared without regard to
		// case, tents of the camp already use.
		NamesTaken(ctx context.Context, campID uuid.UUID, names []string) ([]string, error)
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error)
		Update(ctx context.Context, t *domain.Tent) error
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, f TentFilter) ([]*domain.Tent, error)
		ListBrief(ctx context.Context, visible scope.Set) ([]TentBrief, error)
		Site(ctx context.Context, visible scope.Set) (TentSite, error)
		Items(ctx context.Context, tentID uuid.UUID) (domain.Items, error)
		// ReplaceItems puts the lists in place of what the tents held.
		ReplaceItems(ctx context.Context, tents map[uuid.UUID]domain.Items) error
		// LockNumbers locks the tents of a camp and returns them by number.
		LockNumbers(ctx context.Context, campID uuid.UUID) (map[int]uuid.UUID, error)
		// LockStanding locks the tents of a camp and returns where they stand.
		LockStanding(ctx context.Context, campID uuid.UUID) ([]domain.StandingTent, error)
		// Move stores where the tents stand, and nothing else of them.
		Move(ctx context.Context, tents []domain.StandingTent, at time.Time) error
	}
	// placeCodeRewriter keeps resolvable tent codes in step when a sector or
	// region place code changes. Codes are denormalized onto each tent.
	placeCodeRewriter interface {
		RewriteCodesUnderSector(ctx context.Context, sectorID uuid.UUID, sectorCode string, at time.Time) error
		RewriteCodesUnderRegion(ctx context.Context, regionID uuid.UUID, regionCode string, at time.Time) error
	}
	contractorStore interface {
		Insert(ctx context.Context, c *domain.Contractor) error
		FindByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error)
		LockByID(ctx context.Context, id uuid.UUID) (*domain.Contractor, error)
		// Update persists the name and the status.
		Update(ctx context.Context, c *domain.Contractor) error
		// UpdateLogo persists where the logo stands.
		UpdateLogo(ctx context.Context, c *domain.Contractor) error
		Delete(ctx context.Context, id uuid.UUID) error
		List(ctx context.Context, f ContractorFilter) ([]*domain.Contractor, error)
	}
)

// Names of the records audited actions are about. An action's name is the
// record's name and what happened to it: "camp.created".
const (
	entitySeason     = "season"
	entitySector     = "sector"
	entityRegion     = "region"
	entityCamp       = "camp"
	entityTent       = "tent"
	entityContractor = "contractor"

	didCreate   = ".created"
	didUpdate   = ".updated"
	didDelete   = ".deleted"
	didActivate = ".activated"
	didClose    = ".closed"
	didSetLogo  = ".logo_changed"
	didDropLogo = ".logo_removed"
	didPlace    = ".placed"
	didImport   = ".tents_imported"
)

// base is what every service shares.
type base struct {
	tx  Transactor
	log audit.Recorder
	now func() time.Time
}

// record appends an audit entry for the caller.
func (b base) record(ctx context.Context, actor authz.Principal, entity, did string, id uuid.UUID, before, after any, details map[string]any) error {
	return b.log.Record(ctx, audit.Entry{
		At: b.now(), Actor: audit.User(actor.UserID), Action: entity + did,
		EntityType: entity, EntityID: id, Before: before, After: after, Details: details,
	})
}

var errNoPrincipal = errors.New("topology: the request is not authenticated")

// caller returns the authenticated user of the request. Every topology
// route sits behind authentication, so its absence is a wiring bug, not
// something a client can cause.
func caller(ctx context.Context) (authz.Principal, error) {
	principal, ok := authz.From(ctx)
	if !ok {
		return authz.Principal{}, errNoPrincipal
	}
	return principal, nil
}

// ensureVisible hides what lies outside the caller's part of the tree.
func ensureVisible(actor authz.Principal, path scope.Path, notFound error) error {
	if !actor.Scope().Touches(path) {
		return notFound
	}
	return nil
}

// ensureManageable admits a change to the node at path, or to what is being
// created right below it. notFound is the answer for a node the caller
// cannot even see.
func ensureManageable(actor authz.Principal, path scope.Path, notFound error) error {
	if err := ensureVisible(actor, path, notFound); err != nil {
		return err
	}
	if !actor.CanIn(authz.TopologyManage, path) {
		return scope.ErrOutOfScope
	}
	return nil
}

// seen wraps a node the caller may see.
func seen[T any](actor authz.Principal, node T, path scope.Path) Seen[T] {
	return Seen[T]{Node: node, InScope: actor.Scope().Covers(path)}
}

// page turns the rows a store returned for limit+1 into a page: the extra
// row says whether another page exists without a COUNT.
func page[T any](actor authz.Principal, rows []T, limit int, id func(T) uuid.UUID, path func(T) scope.Path) Page[Seen[T]] {
	var out Page[Seen[T]]
	if len(rows) > limit {
		rows = rows[:limit]
		out.Next = id(rows[limit-1])
	}
	out.Items = make([]Seen[T], 0, len(rows))
	for _, row := range rows {
		out.Items = append(out.Items, seen(actor, row, path(row)))
	}
	return out
}

// newID returns a UUIDv7: time-ordered, so it indexes well and lists in
// creation order.
func newID() (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, fmt.Errorf("generate id: %w", err)
	}
	return id, nil
}
