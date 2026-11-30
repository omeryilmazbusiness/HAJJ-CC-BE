package app

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/audit"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// Seasons manages the company's seasons. A season concerns the whole
// company, so changing one takes the permission company-wide; everyone
// signed in may read them, because everything else is read per season.
type Seasons struct {
	base
	seasons seasonStore
}

func NewSeasons(tx Transactor, seasons seasonStore, log audit.Recorder, now func() time.Time) *Seasons {
	return &Seasons{base: base{tx: tx, log: log, now: now}, seasons: seasons}
}

func seasonManager(ctx context.Context) (authz.Principal, error) {
	actor, err := caller(ctx)
	if err != nil {
		return authz.Principal{}, err
	}
	if !actor.CanIn(authz.SeasonManage, scope.Path{}) {
		return authz.Principal{}, scope.ErrOutOfScope
	}
	return actor, nil
}

// Create plans a season.
func (s *Seasons) Create(ctx context.Context, year int, attrs domain.SeasonAttributes) (*domain.Season, error) {
	actor, err := seasonManager(ctx)
	if err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	season, err := domain.NewSeason(id, actor.TenantID, year, attrs, s.now())
	if err != nil {
		return nil, err
	}
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		if err := s.seasons.Insert(ctx, season); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySeason, didCreate, id, nil, seasonRecord(season), nil)
	})
	if err != nil {
		return nil, err
	}
	return season, nil
}

// Update changes a season's name, dates and phase.
func (s *Seasons) Update(ctx context.Context, id uuid.UUID, attrs domain.SeasonAttributes) (*domain.Season, error) {
	return s.change(ctx, id, didUpdate, func(season *domain.Season) error { return season.Update(attrs, s.now()) })
}

// Activate makes a planned season the one the company operates.
func (s *Seasons) Activate(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return s.change(ctx, id, didActivate, func(season *domain.Season) error { return season.Activate(s.now()) })
}

// Close ends the active season. From then on its camps and tents, and
// everything recorded for them, can only be read.
func (s *Seasons) Close(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	return s.change(ctx, id, didClose, func(season *domain.Season) error { return season.Close(s.now()) })
}

func (s *Seasons) change(ctx context.Context, id uuid.UUID, did string, apply func(*domain.Season) error) (*domain.Season, error) {
	actor, err := seasonManager(ctx)
	if err != nil {
		return nil, err
	}
	var season *domain.Season
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		// The exclusive lock waits for the changes to camps and tents that
		// are under way, so none of them can land in a closed season.
		if season, err = s.seasons.LockByID(ctx, id); err != nil {
			return err
		}
		before := seasonRecord(season)
		if err := apply(season); err != nil {
			return err
		}
		if err := s.seasons.Update(ctx, season); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySeason, did, id, before, seasonRecord(season), nil)
	})
	if err != nil {
		return nil, err
	}
	return season, nil
}

// Delete removes a season nothing was ever set up for. A closed season is
// history and stays.
func (s *Seasons) Delete(ctx context.Context, id uuid.UUID) error {
	actor, err := seasonManager(ctx)
	if err != nil {
		return err
	}
	return s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		season, err := s.seasons.LockByID(ctx, id)
		if err != nil {
			return err
		}
		if err := season.EnsureOpen(); err != nil {
			return err
		}
		if err := s.seasons.Delete(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, actor, entitySeason, didDelete, id, seasonRecord(season), nil, nil)
	})
}

func (s *Seasons) Get(ctx context.Context, id uuid.UUID) (*domain.Season, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var season *domain.Season
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		season, err = s.seasons.FindByID(ctx, id)
		return err
	})
	return season, err
}

// List returns every season, latest year first. There are few: one a year.
func (s *Seasons) List(ctx context.Context) ([]*domain.Season, error) {
	actor, err := caller(ctx)
	if err != nil {
		return nil, err
	}
	var seasons []*domain.Season
	err = s.tx.WithinTenantTx(ctx, actor.TenantID, func(ctx context.Context) error {
		seasons, err = s.seasons.List(ctx)
		return err
	})
	return seasons, err
}

func seasonRecord(season *domain.Season) map[string]any {
	s := season.Snapshot()
	return map[string]any{
		"year": s.Year, "name": s.Name, "phase": string(s.Phase), "status": string(s.Status),
		"starts_on": s.StartsOn.Format(domain.DateLayout), "ends_on": s.EndsOn.Format(domain.DateLayout),
	}
}
