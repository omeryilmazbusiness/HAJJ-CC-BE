package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// TentType separates the tents pilgrims live in from shared facilities.
type TentType string

const (
	TentHajj   TentType = "hajj"
	TentPublic TentType = "public"
)

// PublicKind is what a public tent is for.
type PublicKind string

const (
	PublicFood   PublicKind = "food"
	PublicPrayer PublicKind = "prayer"
	PublicToilet PublicKind = "toilet"
	PublicClinic PublicKind = "clinic"
)

// PackageTier and PackageGrade together are the package class of the
// pilgrims a hajj tent houses: Standard or VIP, each graded A to E.
type (
	PackageTier  string
	PackageGrade string
)

const (
	TierStandard PackageTier = "standard"
	TierVIP      PackageTier = "vip"
)

// PackageClass is the service level sold to the pilgrims of a hajj tent.
// The zero value means "none", which only a public tent may have.
type PackageClass struct {
	Tier  PackageTier
	Grade PackageGrade
}

func (p PackageClass) IsZero() bool { return p == PackageClass{} }

// Minute is a time of day in minutes after midnight.
type Minute int

const minutesPerDay = 24 * 60

// ParseMinute reads a time of day written as HH:MM.
func ParseMinute(raw string) (Minute, error) {
	t, err := time.Parse("15:04", raw)
	if err != nil {
		return 0, errors.New("must be a time of day such as 06:30")
	}
	return Minute(t.Hour()*60 + t.Minute()), nil
}

func (m Minute) String() string { return fmt.Sprintf("%02d:%02d", int(m)/60, int(m)%60) }

// ServiceHours is when a public tent serves, in the company's local time.
// Closing before opening means it serves past midnight; equal times mean it
// never closes.
type ServiceHours struct {
	OpensAt  Minute
	ClosesAt Minute
}

// AroundTheClock reports whether the tent never closes.
func (h ServiceHours) AroundTheClock() bool { return h.OpensAt == h.ClosesAt }

// TentAttributes are the editable properties of a tent, as received from a
// client. Which of them are required, and which must be absent, depends on
// the type.
type TentAttributes struct {
	Name         string
	Type         string
	PackageTier  string
	PackageGrade string
	PublicKind   string
	// Capacity is nil when not given.
	Capacity *int
	// OpensAt and ClosesAt are times of day written as HH:MM, or empty.
	OpensAt  string
	ClosesAt string
}

// Tent is the smallest place in the tree.
type Tent struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	SectorID uuid.UUID
	RegionID uuid.UUID
	CampID   uuid.UUID
	Name     string
	Type     TentType
	// Package is set for hajj tents only.
	Package PackageClass
	// PublicKind is set for public tents only.
	PublicKind PublicKind
	// Capacity is how many people the tent holds or serves at once; zero
	// when unknown, which only a hajj tent may be.
	Capacity int
	// Hours is set for public tents only.
	Hours     ServiceHours
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewTent validates attrs against the rules of the tent's type and returns a
// tent of the given camp. All invalid fields are reported together.
func NewTent(id uuid.UUID, camp *Camp, attrs TentAttributes, now time.Time) (*Tent, error) {
	if id == uuid.Nil || camp == nil {
		return nil, errNodeIDs
	}
	tent := &Tent{
		ID: id, TenantID: camp.TenantID, SectorID: camp.SectorID, RegionID: camp.RegionID, CampID: camp.ID,
		CreatedAt: storable(now),
	}
	if fields := tent.apply(attrs); len(fields) > 0 {
		return nil, ErrTentInvalid.WithFields(fields)
	}
	tent.UpdatedAt = tent.CreatedAt
	return tent, nil
}

// Update replaces the editable attributes. The type stays what it is: a
// tent pilgrims were housed in does not turn into a kitchen, it is replaced
// by one.
func (t *Tent) Update(attrs TentAttributes, now time.Time) error {
	if attrs.Type != string(t.Type) {
		return ErrTentInvalid.WithFields(map[string]string{"type": "cannot be changed"})
	}
	changed := *t
	if fields := changed.apply(attrs); len(fields) > 0 {
		return ErrTentInvalid.WithFields(fields)
	}
	changed.UpdatedAt = storable(now)
	*t = changed
	return nil
}

func (t *Tent) Path() scope.Path {
	return scope.Path{SectorID: t.SectorID, RegionID: t.RegionID, CampID: t.CampID, TentID: t.ID}
}

// Field names of the tent API, shared by validation and the import.
const (
	fieldName         = "name"
	fieldType         = "type"
	fieldPackage      = "package"
	fieldPackageTier  = "package.tier"
	fieldPackageGrade = "package.grade"
	fieldPublicKind   = "public_kind"
	fieldCapacity     = "capacity"
	fieldHours        = "service_hours"
	fieldOpensAt      = "service_hours.opens_at"
	fieldClosesAt     = "service_hours.closes_at"
)

// apply validates attrs and, if they are valid, stores them. It returns the
// invalid fields keyed by their API name.
func (t *Tent) apply(attrs TentAttributes) map[string]string {
	fields := map[string]string{}
	parsed := *t

	name, problem := cleanName(attrs.Name)
	if problem != "" {
		fields[fieldName] = problem
	}
	parsed.Name = name

	parsed.Capacity = 0
	if attrs.Capacity != nil {
		if *attrs.Capacity < 1 || *attrs.Capacity > 100000 {
			fields[fieldCapacity] = "must be between 1 and 100000"
		}
		parsed.Capacity = *attrs.Capacity
	}

	switch parsed.Type = TentType(attrs.Type); parsed.Type {
	case TentHajj:
		parsed.PublicKind, parsed.Hours = "", ServiceHours{}
		parsed.Package = parsePackage(attrs, fields)
		if attrs.PublicKind != "" {
			fields[fieldPublicKind] = "is for public tents only"
		}
		if attrs.OpensAt != "" || attrs.ClosesAt != "" {
			fields[fieldHours] = "is for public tents only"
		}
	case TentPublic:
		parsed.Package = PackageClass{}
		parsed.PublicKind = parsePublicKind(attrs.PublicKind, fields)
		parsed.Hours = parseHours(attrs, fields)
		if attrs.Capacity == nil {
			fields[fieldCapacity] = "is required for a public tent"
		}
		if attrs.PackageTier != "" || attrs.PackageGrade != "" {
			fields[fieldPackage] = "is for hajj tents only"
		}
	default:
		fields[fieldType] = "must be one of hajj, public"
	}

	if len(fields) == 0 {
		*t = parsed
	}
	return fields
}

func parsePackage(attrs TentAttributes, fields map[string]string) PackageClass {
	class := PackageClass{Tier: PackageTier(strings.ToLower(attrs.PackageTier)), Grade: PackageGrade(strings.ToUpper(attrs.PackageGrade))}
	if class.Tier != TierStandard && class.Tier != TierVIP {
		fields[fieldPackageTier] = "must be one of standard, vip"
	}
	if len(class.Grade) != 1 || class.Grade < "A" || class.Grade > "E" {
		fields[fieldPackageGrade] = "must be one of A, B, C, D, E"
	}
	return class
}

func parsePublicKind(raw string, fields map[string]string) PublicKind {
	switch kind := PublicKind(raw); kind {
	case PublicFood, PublicPrayer, PublicToilet, PublicClinic:
		return kind
	}
	fields[fieldPublicKind] = "must be one of food, prayer, toilet, clinic"
	return ""
}

func parseHours(attrs TentAttributes, fields map[string]string) ServiceHours {
	var (
		hours ServiceHours
		err   error
	)
	if hours.OpensAt, err = ParseMinute(attrs.OpensAt); err != nil {
		fields[fieldOpensAt] = err.Error()
	}
	if hours.ClosesAt, err = ParseMinute(attrs.ClosesAt); err != nil {
		fields[fieldClosesAt] = err.Error()
	}
	return hours
}

// MaxImportSize caps one import. Larger camps are imported in several
// requests; each is still all or nothing.
const MaxImportSize = 5000

// NewTents validates a whole import for one camp: every row by the rules of
// a single tent, and the rows against each other. It returns either all the
// tents or every problem found, keyed like "tents[3].name". newID supplies
// the ids.
func NewTents(camp *Camp, rows []TentAttributes, newID func() (uuid.UUID, error), now time.Time) ([]*Tent, error) {
	if len(rows) == 0 || len(rows) > MaxImportSize {
		return nil, ErrTentImportInvalid.WithFields(map[string]string{
			"tents": fmt.Sprintf("must contain between 1 and %d tents", MaxImportSize),
		})
	}
	fields := map[string]string{}
	seen := make(map[string]int, len(rows))
	tents := make([]*Tent, 0, len(rows))
	for i, row := range rows {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		tent, err := NewTent(id, camp, row, now)
		if err != nil {
			invalid, ok := asInvalid(err)
			if !ok {
				return nil, err
			}
			for field, problem := range invalid {
				fields[fmt.Sprintf("tents[%d].%s", i, field)] = problem
			}
			continue
		}
		key := strings.ToLower(tent.Name)
		if first, dup := seen[key]; dup {
			fields[fmt.Sprintf("tents[%d].name", i)] = fmt.Sprintf("repeats the name of tents[%d]", first)
			continue
		}
		seen[key] = i
		tents = append(tents, tent)
	}
	if len(fields) > 0 {
		return nil, ErrTentImportInvalid.WithFields(fields)
	}
	return tents, nil
}
