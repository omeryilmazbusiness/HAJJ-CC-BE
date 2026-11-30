package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Phase is where a season stands relative to the pilgrimage itself.
type Phase string

const (
	// PhasePre is the preparation before the pilgrims arrive.
	PhasePre Phase = "pre"
	// PhasePro is the pilgrimage in progress.
	PhasePro Phase = "pro"
	// PhasePost is the wrap-up after the pilgrims left.
	PhasePost Phase = "post"
)

// SeasonStatus is the lifecycle state of a season.
type SeasonStatus string

const (
	// SeasonPlanned seasons are being set up and are not yet operated.
	SeasonPlanned SeasonStatus = "planned"
	// SeasonActive is the season the company currently operates. There is at
	// most one.
	SeasonActive SeasonStatus = "active"
	// SeasonClosed seasons are history: readable, never changed again.
	SeasonClosed SeasonStatus = "closed"
)

const (
	minSeasonYear = 2000
	maxSeasonYear = 2999
	// DateLayout is how dates without a time of day are exchanged.
	DateLayout = "2006-01-02"
)

// SeasonAttributes are the editable properties of a season, as received from
// a client.
type SeasonAttributes struct {
	Name string
	// StartsOn and EndsOn are dates in DateLayout; both days are part of the
	// season.
	StartsOn string
	EndsOn   string
	Phase    string
}

// Season is one year's operation of a company.
type Season struct {
	id        uuid.UUID
	tenantID  uuid.UUID
	year      int
	name      string
	startsOn  time.Time // midnight UTC of the first day
	endsOn    time.Time // midnight UTC of the last day
	phase     Phase
	status    SeasonStatus
	closedAt  time.Time // zero until the season is closed
	createdAt time.Time
	updatedAt time.Time
}

// NewSeason validates the input and returns a planned season, in the
// preparation phase unless attrs say otherwise. All invalid fields are
// reported together.
func NewSeason(id, tenantID uuid.UUID, year int, attrs SeasonAttributes, now time.Time) (*Season, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
		return nil, errors.New("topology: season id and tenant id are required")
	}
	if attrs.Phase == "" {
		attrs.Phase = string(PhasePre)
	}
	season := &Season{id: id, tenantID: tenantID, year: year, status: SeasonPlanned, createdAt: storable(now)}
	fields := season.apply(attrs)
	if year < minSeasonYear || year > maxSeasonYear {
		fields["year"] = "must be between 2000 and 2999"
	}
	if len(fields) > 0 {
		return nil, ErrSeasonInvalid.WithFields(fields)
	}
	season.updatedAt = season.createdAt
	return season, nil
}

func (s *Season) ID() uuid.UUID        { return s.id }
func (s *Season) Status() SeasonStatus { return s.status }

// EnsureOpen refuses changes to what belongs to a closed season.
func (s *Season) EnsureOpen() error {
	if s.status == SeasonClosed {
		return ErrSeasonClosed
	}
	return nil
}

// Update replaces the editable attributes. The year identifies the season
// and never changes.
func (s *Season) Update(attrs SeasonAttributes, now time.Time) error {
	if err := s.EnsureOpen(); err != nil {
		return err
	}
	changed := *s
	if fields := changed.apply(attrs); len(fields) > 0 {
		return ErrSeasonInvalid.WithFields(fields)
	}
	changed.updatedAt = storable(now)
	*s = changed
	return nil
}

// Activate makes a planned season the one the company operates. That no
// other season is active is the store's rule to enforce: it is a fact about
// all seasons, not about this one.
func (s *Season) Activate(now time.Time) error {
	if s.status != SeasonPlanned {
		return ErrSeasonTransition.WithMessage("Only a planned season can be activated.")
	}
	s.status = SeasonActive
	s.updatedAt = storable(now)
	return nil
}

// Close ends the active season for good.
func (s *Season) Close(now time.Time) error {
	if s.status != SeasonActive {
		return ErrSeasonTransition.WithMessage("Only the active season can be closed.")
	}
	s.status = SeasonClosed
	s.closedAt = storable(now)
	s.updatedAt = s.closedAt
	return nil
}

// apply validates attrs and, if they are valid, stores them. It returns the
// invalid fields keyed by their API name.
func (s *Season) apply(attrs SeasonAttributes) map[string]string {
	fields := map[string]string{}

	name, problem := cleanName(attrs.Name)
	if problem != "" {
		fields["name"] = problem
	}
	startsOn, err := time.Parse(DateLayout, attrs.StartsOn)
	if err != nil {
		fields["starts_on"] = "must be a date such as 2026-05-01"
	}
	endsOn, err := time.Parse(DateLayout, attrs.EndsOn)
	if err != nil {
		fields["ends_on"] = "must be a date such as 2026-06-30"
	} else if fields["starts_on"] == "" && endsOn.Before(startsOn) {
		fields["ends_on"] = "must not be before starts_on"
	}
	phase := Phase(attrs.Phase)
	switch phase {
	case PhasePre, PhasePro, PhasePost:
	default:
		fields["phase"] = "must be one of pre, pro, post"
	}
	if len(fields) == 0 {
		s.name, s.startsOn, s.endsOn, s.phase = name, startsOn, endsOn, phase
	}
	return fields
}

// SeasonSnapshot is the plain-data form of a Season.
type SeasonSnapshot struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Year      int
	Name      string
	StartsOn  time.Time
	EndsOn    time.Time
	Phase     Phase
	Status    SeasonStatus
	ClosedAt  time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (s *Season) Snapshot() SeasonSnapshot {
	return SeasonSnapshot{
		ID:        s.id,
		TenantID:  s.tenantID,
		Year:      s.year,
		Name:      s.name,
		StartsOn:  s.startsOn,
		EndsOn:    s.endsOn,
		Phase:     s.phase,
		Status:    s.status,
		ClosedAt:  s.closedAt,
		CreatedAt: s.createdAt,
		UpdatedAt: s.updatedAt,
	}
}

// RehydrateSeason rebuilds a Season from stored state. It does not validate.
func RehydrateSeason(s SeasonSnapshot) *Season {
	return &Season{
		id:        s.ID,
		tenantID:  s.TenantID,
		year:      s.Year,
		name:      s.Name,
		startsOn:  s.StartsOn.UTC(),
		endsOn:    s.EndsOn.UTC(),
		phase:     s.Phase,
		status:    s.Status,
		closedAt:  storable(s.ClosedAt),
		createdAt: storable(s.CreatedAt),
		updatedAt: storable(s.UpdatedAt),
	}
}
