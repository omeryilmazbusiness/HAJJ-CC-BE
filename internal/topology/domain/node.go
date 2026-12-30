package domain

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// The nodes of the tree are plain records. What makes one valid is checked
// where it is made and where it is changed; a node cannot move: its place in
// the tree is fixed when it is created, because everything that belongs to
// it stores that place.

var errNodeIDs = errors.New("topology: node id and tenant id are required")

// Sector is the top level of a company's organization (typically Arafat or Mina).
type Sector struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	Code      string // short place code, e.g. ARF
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewSector(id, tenantID uuid.UUID, code, name string, now time.Time) (*Sector, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
		return nil, errNodeIDs
	}
	fields := map[string]string{}
	cleanCode, problem := cleanPlaceCode(code)
	if problem != "" {
		fields["code"] = problem
	}
	clean, problem := cleanName(name)
	if problem != "" {
		fields["name"] = problem
	}
	if len(fields) > 0 {
		return nil, ErrSectorInvalid.WithFields(fields)
	}
	now = storable(now)
	return &Sector{ID: id, TenantID: tenantID, Code: cleanCode, Name: clean, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Sector) Update(code, name string, now time.Time) error {
	fields := map[string]string{}
	cleanCode, problem := cleanPlaceCode(code)
	if problem != "" {
		fields["code"] = problem
	}
	clean, problem := cleanName(name)
	if problem != "" {
		fields["name"] = problem
	}
	if len(fields) > 0 {
		return ErrSectorInvalid.WithFields(fields)
	}
	s.Code, s.Name, s.UpdatedAt = cleanCode, clean, storable(now)
	return nil
}

// Rename keeps the place code and changes only the display name.
func (s *Sector) Rename(name string, now time.Time) error {
	return s.Update(s.Code, name, now)
}

func (s *Sector) Path() scope.Path { return scope.Path{SectorID: s.ID} }

// RegionAttributes are the editable properties of a region.
type RegionAttributes struct {
	Code string
	Name string
	// CountryCode is the ISO 3166-1 alpha-2 code of the country whose
	// pilgrims the region serves.
	CountryCode string
}

// Region groups the camps of one country's pilgrims within a sector.
// How many regions a sector has is unbounded.
type Region struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	SectorID    uuid.UUID
	Code        string // short place code, e.g. IRQ
	Name        string
	CountryCode string
	Center      *GeoPoint // nil: nobody has said where it lies
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func NewRegion(id uuid.UUID, sector *Sector, attrs RegionAttributes, now time.Time) (*Region, error) {
	if id == uuid.Nil || sector == nil {
		return nil, errNodeIDs
	}
	region := &Region{ID: id, TenantID: sector.TenantID, SectorID: sector.ID, CreatedAt: storable(now)}
	if err := region.Update(attrs, now); err != nil {
		return nil, err
	}
	return region, nil
}

func (r *Region) Update(attrs RegionAttributes, now time.Time) error {
	fields := map[string]string{}
	code, problem := cleanPlaceCode(attrs.Code)
	if problem != "" {
		fields["code"] = problem
	}
	name, problem := cleanName(attrs.Name)
	if problem != "" {
		fields["name"] = problem
	}
	country := strings.ToUpper(strings.TrimSpace(attrs.CountryCode))
	if !isCountryCode(country) {
		fields["country_code"] = "must be a two-letter ISO 3166-1 country code such as TR"
	}
	if len(fields) > 0 {
		return ErrRegionInvalid.WithFields(fields)
	}
	r.Code, r.Name, r.CountryCode, r.UpdatedAt = code, name, country, storable(now)
	return nil
}

func (r *Region) Path() scope.Path { return scope.Path{SectorID: r.SectorID, RegionID: r.ID} }

// isCountryCode checks the form only. Which codes are assigned changes over
// time, and a company knows the countries it serves better than a table
// compiled into the binary would.
func isCountryCode(code string) bool {
	if len(code) != 2 {
		return false
	}
	for _, c := range []byte(code) {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}

// maxCampNumber leaves room for 12/204, which is stored as 12204.
const maxCampNumber = 99999

// Camp is a site allocated to the company for one season. How many camps a
// region has, and how many tents a camp has, is unbounded.
type Camp struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	SeasonID  uuid.UUID
	SectorID  uuid.UUID
	RegionID  uuid.UUID
	Number    int // place number within the region for the season, e.g. 1 → C01, 12/204 → C12204
	Name      string
	Plan      CampPlan
	Place     *CampPlace // nil: nobody has said where it lies
	CreatedAt time.Time
	UpdatedAt time.Time
}

func NewCamp(id uuid.UUID, region *Region, season *Season, number int, name string, now time.Time) (*Camp, error) {
	if id == uuid.Nil || region == nil || season == nil {
		return nil, errNodeIDs
	}
	if err := season.EnsureOpen(); err != nil {
		return nil, err
	}
	fields := map[string]string{}
	if number < 1 || number > maxCampNumber {
		fields["number"] = "must be between 1 and 99999"
	}
	clean, problem := cleanName(name)
	if problem != "" {
		fields["name"] = problem
	}
	if len(fields) > 0 {
		return nil, ErrCampInvalid.WithFields(fields)
	}
	now = storable(now)
	return &Camp{
		ID: id, TenantID: region.TenantID, SeasonID: season.ID(), SectorID: region.SectorID, RegionID: region.ID,
		Number: number, Name: clean, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (c *Camp) Rename(name string, now time.Time) error {
	clean, problem := cleanName(name)
	if problem != "" {
		return ErrCampInvalid.WithFields(map[string]string{"name": problem})
	}
	c.Name, c.UpdatedAt = clean, storable(now)
	return nil
}

func (c *Camp) Path() scope.Path {
	return scope.Path{SectorID: c.SectorID, RegionID: c.RegionID, CampID: c.ID}
}
