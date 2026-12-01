package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// Audience separates pilgrim accommodation from shared facilities.
type Audience string

const (
	AudiencePrivate Audience = "private"
	AudiencePublic  Audience = "public"
)

// Category is what the tent is for.
type Category string

const (
	CategoryPilgrimAccommodation Category = "pilgrim_accommodation"
	CategoryFood                 Category = "food"
	CategoryPrayer               Category = "prayer"
	CategoryToilet               Category = "toilet"
	CategoryClinic               Category = "clinic"
	CategoryOther                Category = "other"
)

// ServiceClass is the commercial service level of a private tent.
type ServiceClass string

const (
	ServiceStandard ServiceClass = "standard"
	ServiceVIP      ServiceClass = "vip"
)

// QualityGrade is the quality band A–E of a private tent.
type QualityGrade string

// TentStatus is the operational state of the place itself.
type TentStatus string

const (
	TentPlanned      TentStatus = "planned"
	TentReady        TentStatus = "ready"
	TentOperational  TentStatus = "operational"
	TentMaintenance  TentStatus = "maintenance"
	TentClosedStatus TentStatus = "closed"
)

// PublicKind is what a public tent is for.
type PublicKind string

const (
	PublicFood   PublicKind = "food"
	PublicPrayer PublicKind = "prayer"
	PublicToilet PublicKind = "toilet"
	PublicClinic PublicKind = "clinic"
	PublicOther  PublicKind = "other"
)

// Minute is a time of day in minutes after midnight.
type Minute int

const minutesPerDay = 24 * 60

// ParseMinute reads a time of day written as HH:MM.
func ParseMinute(raw string) (Minute, error) {
	t, err := time.Parse("15:04", raw)
	if err != nil {
		return 0, fmt.Errorf("must be a time of day such as 06:30")
	}
	return Minute(t.Hour()*60 + t.Minute()), nil
}

func (m Minute) String() string { return fmt.Sprintf("%02d:%02d", int(m)/60, int(m)%60) }

// ServiceHours is when a public tent serves, in the company's local time.
type ServiceHours struct {
	OpensAt  Minute
	ClosesAt Minute
}

func (h ServiceHours) AroundTheClock() bool { return h.OpensAt == h.ClosesAt }
func (h ServiceHours) IsZero() bool         { return h == ServiceHours{} }

// Coordinates is where the tent sits on the ground.
type Coordinates struct {
	Lat        float64
	Lng        float64
	ElevationM float64
}

func (c Coordinates) IsZero() bool { return c == Coordinates{} }

// Dimensions is the tent's physical size as designed.
type Dimensions struct {
	LengthM     float64
	WidthM      float64
	AreaSqm     float64
	PeakHeightM float64
}

func (d Dimensions) IsZero() bool { return d == Dimensions{} }

// Scene3D places the tent in a digital twin. All zero means "not placed".
type Scene3D struct {
	ModelRef    string
	NodeID      string
	Position    [3]float64
	RotationY   float64
	Scale       [3]float64
	HasScale    bool
	HasPosition bool
}

func (s Scene3D) IsZero() bool {
	return s.ModelRef == "" && s.NodeID == "" && !s.HasPosition && !s.HasScale && s.RotationY == 0
}

// Structure is the fabric and insulation specification.
type Structure struct {
	FabricSpec              string
	DoubleRoofLayer         *bool
	ThermalInsulationRating string
	FireRetardantStandard   string
	FlooringType            string
	SeatingOrSleepingType   string
}

func (s Structure) IsZero() bool {
	return s.FabricSpec == "" && s.DoubleRoofLayer == nil && s.ThermalInsulationRating == "" &&
		s.FireRetardantStandard == "" && s.FlooringType == "" && s.SeatingOrSleepingType == ""
}

// Utilities is HVAC, electrical and water as designed — not live telemetry.
type Utilities struct {
	HVACSystemType            string
	HVACUnitCount             *int
	HVACTargetTempC           *float64
	ElectricalMainBreakerAmps *int
	ElectricalLightingZones   *int
	ElectricalOutletsCount    *int
	ElectricalUPSBacked       *bool
	DrinkingWaterDispense     *bool
	AdjacentRestroomBlockID   string
	GreywaterDrainageOK       *bool
}

func (u Utilities) IsZero() bool {
	return u.HVACSystemType == "" && u.HVACUnitCount == nil && u.HVACTargetTempC == nil &&
		u.ElectricalMainBreakerAmps == nil && u.ElectricalLightingZones == nil &&
		u.ElectricalOutletsCount == nil && u.ElectricalUPSBacked == nil &&
		u.DrinkingWaterDispense == nil && u.AdjacentRestroomBlockID == "" && u.GreywaterDrainageOK == nil
}

// SafetyEquipment is what was installed for fire and evacuation.
type SafetyEquipment struct {
	SmokeDetectors    *int
	FireExtinguishers *int
	EmergencyExits    *int
}

func (s SafetyEquipment) IsZero() bool {
	return s.SmokeDetectors == nil && s.FireExtinguishers == nil && s.EmergencyExits == nil
}

// QRTokens holds entry and sofa tokens once issued. Scan history is elsewhere.
type QRTokens struct {
	EntryToken string
	SofaToken  string
}

func (q QRTokens) IsZero() bool { return q == QRTokens{} }

// Component is one technical part of a tent a contractor can be responsible for.
type Component string

const (
	ComponentStructure  Component = "tent_structure_and_insulation"
	ComponentHVAC       Component = "hvac"
	ComponentElectrical Component = "electrical_and_lighting"
	ComponentWater      Component = "water_and_sanitation"
	ComponentCleaning   Component = "cleaning_and_catering_support"
	ComponentFurniture  Component = "furniture_and_fitout"
	ComponentFireSafety Component = "fire_and_safety"
	ComponentOther      Component = "other"
)

// HandoverStatus is how far the component handover has progressed.
type HandoverStatus string

const (
	HandoverPending    HandoverStatus = "pending"
	HandoverInProgress HandoverStatus = "in_progress"
	HandoverApproved   HandoverStatus = "approved"
	HandoverRejected   HandoverStatus = "rejected"
)

// TentComponent is who is responsible for one component of a tent.
type TentComponent struct {
	ID             uuid.UUID
	TenantID       uuid.UUID
	TentID         uuid.UUID
	Component      Component
	ContractorID   uuid.UUID
	ContractorName string
	HandoverStatus HandoverStatus
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// TentPlace is the coded address of the camp a tent is added to. The domain
// builds the resolvable tent code from it; the tree itself is not walked.
type TentPlace struct {
	SectorCode string
	RegionCode string
	CampNumber int
}

// ComposeTentCode builds the canonical resolvable code of a tent.
// Example: ARF-IRQ-C01-T010.
func ComposeTentCode(place TentPlace, tentNumber int) string {
	return fmt.Sprintf("%s-%s-C%02d-T%03d",
		strings.ToUpper(place.SectorCode), strings.ToUpper(place.RegionCode),
		place.CampNumber, tentNumber)
}

// TentAttributes are the editable properties of a tent, as received from a
// client. Which of them are required depends on the audience.
type TentAttributes struct {
	Number   int
	Name     string
	Audience string
	Category string
	Status   string

	ServiceClass string
	QualityGrade string
	PublicKind   string

	MaxCapacity     *int
	AccessibleSlots *int
	OpensAt         string
	ClosesAt        string

	Coordinates *Coordinates
	Dimensions  *Dimensions
	Scene3D     *Scene3D
	Structure   *Structure
	Utilities   *Utilities
	Safety      *SafetyEquipment
	QR          *QRTokens

	// Components replaces the full set of component responsibilities when
	// creating or updating. Nil means "leave as they are" on update; on
	// create it means none.
	Components []ComponentAssignment
}

// ComponentAssignment is the input form of a tent component responsibility.
type ComponentAssignment struct {
	Component      string
	ContractorID   uuid.UUID
	ContractorName string
	HandoverStatus string
}

// Tent is the smallest place in the tree and the master record of that place.
type Tent struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	SectorID uuid.UUID
	RegionID uuid.UUID
	CampID   uuid.UUID

	Code   string
	Number int
	Name   string

	Audience     Audience
	Category     Category
	ServiceClass ServiceClass // private only
	QualityGrade QualityGrade // private only
	PublicKind   PublicKind   // public only
	Status       TentStatus

	MaxCapacity     int // 0 = unknown (private may omit)
	AccessibleSlots *int
	Hours           ServiceHours // public only

	Coordinates Coordinates
	Dimensions  Dimensions
	Scene       Scene3D
	Structure   Structure
	Utilities   Utilities
	Safety      SafetyEquipment
	QR          QRTokens

	Components []TentComponent

	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewTent validates attrs against the rules of the tent's audience and
// returns a tent of the given camp. All invalid fields are reported together.
func NewTent(id uuid.UUID, camp *Camp, place TentPlace, attrs TentAttributes, now time.Time) (*Tent, error) {
	if id == uuid.Nil || camp == nil {
		return nil, errNodeIDs
	}
	// Whether the season is still open is checked by the use case that
	// loads the camp: the tent only knows its place in the tree.
	tent := &Tent{
		ID: id, TenantID: camp.TenantID, SectorID: camp.SectorID, RegionID: camp.RegionID, CampID: camp.ID,
		CreatedAt: storable(now),
	}
	if err := tent.apply(place, attrs, now, true); err != nil {
		return nil, err
	}
	return tent, nil
}

// Update replaces the editable properties of the tent.
func (t *Tent) Update(place TentPlace, attrs TentAttributes, now time.Time) error {
	return t.apply(place, attrs, now, false)
}

func (t *Tent) Path() scope.Path {
	return scope.Path{SectorID: t.SectorID, RegionID: t.RegionID, CampID: t.CampID, TentID: t.ID}
}

func (t *Tent) apply(place TentPlace, attrs TentAttributes, now time.Time, creating bool) error {
	fields := map[string]string{}

	name, problem := cleanName(attrs.Name)
	if problem != "" {
		fields["name"] = problem
	}
	if attrs.Number < 1 || attrs.Number > 9999 {
		fields["number"] = "must be between 1 and 9999"
	}
	if place.SectorCode == "" || place.RegionCode == "" || place.CampNumber < 1 {
		fields["code"] = "the camp's place codes are incomplete"
	}

	audience, ok := parseAudience(attrs.Audience)
	if !ok {
		fields["audience"] = "must be private or public"
	}
	category, ok := parseCategory(attrs.Category)
	if !ok {
		fields["category"] = "must be a known category"
	}
	status, ok := parseTentStatus(attrs.Status)
	if !ok {
		fields["status"] = "must be planned, ready, operational, maintenance or closed"
	}

	var (
		serviceClass ServiceClass
		qualityGrade QualityGrade
		publicKind   PublicKind
		hours        ServiceHours
		maxCapacity  int
	)
	switch audience {
	case AudiencePrivate:
		if category != CategoryPilgrimAccommodation {
			fields["category"] = "a private tent must be pilgrim_accommodation"
		}
		serviceClass, ok = parseServiceClass(attrs.ServiceClass)
		if !ok {
			fields["service_class"] = "must be standard or vip"
		}
		qualityGrade, ok = parseQualityGrade(attrs.QualityGrade)
		if !ok {
			fields["quality_grade"] = "must be A, B, C, D or E"
		}
		if attrs.PublicKind != "" {
			fields["public_kind"] = "must be empty for a private tent"
		}
		if attrs.OpensAt != "" || attrs.ClosesAt != "" {
			fields["service_hours"] = "must be empty for a private tent"
		}
		if attrs.MaxCapacity != nil {
			if *attrs.MaxCapacity < 1 {
				fields["max_capacity"] = "must be at least 1"
			} else {
				maxCapacity = *attrs.MaxCapacity
			}
		}
	case AudiencePublic:
		if attrs.ServiceClass != "" || attrs.QualityGrade != "" {
			fields["service_class"] = "must be empty for a public tent"
			fields["quality_grade"] = "must be empty for a public tent"
		}
		publicKind, ok = parsePublicKind(attrs.PublicKind)
		if !ok {
			fields["public_kind"] = "must be a known public kind"
		}
		if attrs.MaxCapacity == nil || *attrs.MaxCapacity < 1 {
			fields["max_capacity"] = "must be at least 1"
		} else {
			maxCapacity = *attrs.MaxCapacity
		}
		opens, err := ParseMinute(attrs.OpensAt)
		if err != nil {
			fields["service_hours.opens_at"] = err.Error()
		}
		closes, err := ParseMinute(attrs.ClosesAt)
		if err != nil {
			fields["service_hours.closes_at"] = err.Error()
		}
		if fields["service_hours.opens_at"] == "" && fields["service_hours.closes_at"] == "" {
			hours = ServiceHours{OpensAt: opens, ClosesAt: closes}
		}
		if category == CategoryPilgrimAccommodation {
			fields["category"] = "a public tent cannot be pilgrim_accommodation"
		}
	}

	var accessible *int
	if attrs.AccessibleSlots != nil {
		if *attrs.AccessibleSlots < 0 {
			fields["accessible_slots"] = "must be zero or more"
		} else if maxCapacity > 0 && *attrs.AccessibleSlots > maxCapacity {
			fields["accessible_slots"] = "must not exceed max_capacity"
		} else {
			accessible = attrs.AccessibleSlots
		}
	}

	coords, dims, scene := optionalCoords(attrs.Coordinates), optionalDims(attrs.Dimensions), optionalScene(attrs.Scene3D)
	structure, utilities, safety := optionalStructure(attrs.Structure), optionalUtilities(attrs.Utilities), optionalSafety(attrs.Safety)
	qr := optionalQR(attrs.QR)

	components, componentFields := parseComponents(t.TenantID, t.ID, attrs.Components, now)
	for k, v := range componentFields {
		fields[k] = v
	}

	if len(fields) > 0 {
		return ErrTentInvalid.WithFields(fields)
	}

	code := ComposeTentCode(place, attrs.Number)
	t.Code, t.Number, t.Name = code, attrs.Number, name
	t.Audience, t.Category, t.Status = audience, category, status
	t.ServiceClass, t.QualityGrade, t.PublicKind = serviceClass, qualityGrade, publicKind
	t.MaxCapacity, t.AccessibleSlots, t.Hours = maxCapacity, accessible, hours
	t.Coordinates, t.Dimensions, t.Scene = coords, dims, scene
	t.Structure, t.Utilities, t.Safety, t.QR = structure, utilities, safety, qr
	if creating || attrs.Components != nil {
		t.Components = components
	}
	t.UpdatedAt = storable(now)
	return nil
}

// MaxImportSize is how many tents one import may carry. Large enough for a
// camp, small enough that a single request stays bounded.
const MaxImportSize = 2000

// NewTents builds many tents for one camp, or reports every bad row.
func NewTents(camp *Camp, place TentPlace, rows []TentAttributes, newID func() (uuid.UUID, error), now time.Time) ([]*Tent, error) {
	if len(rows) == 0 {
		return nil, ErrTentImportInvalid.WithFields(map[string]string{"tents": "must not be empty"})
	}
	if len(rows) > MaxImportSize {
		return nil, ErrTentImportInvalid.WithFields(map[string]string{"tents": fmt.Sprintf("at most %d tents per import", MaxImportSize)})
	}
	tents := make([]*Tent, 0, len(rows))
	fields := map[string]string{}
	seenNumbers, seenNames := map[int]int{}, map[string]int{}
	for i, row := range rows {
		id, err := newID()
		if err != nil {
			return nil, err
		}
		tent, err := NewTent(id, camp, place, row, now)
		if err != nil {
			if e, ok := asInvalid(err); ok {
				for k, v := range e {
					fields[fmt.Sprintf("tents[%d].%s", i, k)] = v
				}
			} else {
				return nil, err
			}
			continue
		}
		if prev, ok := seenNumbers[tent.Number]; ok {
			fields[fmt.Sprintf("tents[%d].number", i)] = fmt.Sprintf("duplicates tents[%d]", prev)
		} else {
			seenNumbers[tent.Number] = i
		}
		key := strings.ToLower(tent.Name)
		if prev, ok := seenNames[key]; ok {
			fields[fmt.Sprintf("tents[%d].name", i)] = fmt.Sprintf("duplicates tents[%d]", prev)
		} else {
			seenNames[key] = i
		}
		tents = append(tents, tent)
	}
	if len(fields) > 0 {
		return nil, ErrTentImportInvalid.WithFields(fields)
	}
	return tents, nil
}

func parseAudience(raw string) (Audience, bool) {
	switch Audience(raw) {
	case AudiencePrivate, AudiencePublic:
		return Audience(raw), true
	}
	return "", false
}

func parseCategory(raw string) (Category, bool) {
	switch Category(raw) {
	case CategoryPilgrimAccommodation, CategoryFood, CategoryPrayer, CategoryToilet, CategoryClinic, CategoryOther:
		return Category(raw), true
	}
	return "", false
}

func parseServiceClass(raw string) (ServiceClass, bool) {
	switch ServiceClass(raw) {
	case ServiceStandard, ServiceVIP:
		return ServiceClass(raw), true
	}
	return "", false
}

func parseQualityGrade(raw string) (QualityGrade, bool) {
	switch QualityGrade(raw) {
	case "A", "B", "C", "D", "E":
		return QualityGrade(raw), true
	}
	return "", false
}

func parsePublicKind(raw string) (PublicKind, bool) {
	switch PublicKind(raw) {
	case PublicFood, PublicPrayer, PublicToilet, PublicClinic, PublicOther:
		return PublicKind(raw), true
	}
	return "", false
}

func parseTentStatus(raw string) (TentStatus, bool) {
	switch TentStatus(raw) {
	case TentPlanned, TentReady, TentOperational, TentMaintenance, TentClosedStatus:
		return TentStatus(raw), true
	}
	return "", false
}

func parseComponents(tenantID, tentID uuid.UUID, in []ComponentAssignment, now time.Time) ([]TentComponent, map[string]string) {
	if in == nil {
		return nil, nil
	}
	fields := map[string]string{}
	out := make([]TentComponent, 0, len(in))
	seen := map[Component]int{}
	for i, row := range in {
		prefix := fmt.Sprintf("components[%d]", i)
		comp, ok := parseComponent(row.Component)
		if !ok {
			fields[prefix+".component"] = "must be a known component"
		}
		if row.ContractorID == uuid.Nil {
			fields[prefix+".contractor_id"] = "is required"
		}
		name := strings.TrimSpace(row.ContractorName)
		if name == "" {
			fields[prefix+".contractor_name"] = "is required"
		}
		status, ok := parseHandover(row.HandoverStatus)
		if !ok {
			fields[prefix+".handover_status"] = "must be pending, in_progress, approved or rejected"
		}
		if ok && fields[prefix+".component"] == "" {
			if prev, dup := seen[comp]; dup {
				fields[prefix+".component"] = fmt.Sprintf("duplicates components[%d]", prev)
			} else {
				seen[comp] = i
			}
		}
		id, err := uuid.NewV7()
		if err != nil {
			fields[prefix] = "could not assign an id"
			continue
		}
		out = append(out, TentComponent{
			ID: id, TenantID: tenantID, TentID: tentID, Component: comp,
			ContractorID: row.ContractorID, ContractorName: name, HandoverStatus: status,
			CreatedAt: storable(now), UpdatedAt: storable(now),
		})
	}
	return out, fields
}

func parseComponent(raw string) (Component, bool) {
	switch Component(raw) {
	case ComponentStructure, ComponentHVAC, ComponentElectrical, ComponentWater,
		ComponentCleaning, ComponentFurniture, ComponentFireSafety, ComponentOther:
		return Component(raw), true
	}
	return "", false
}

func parseHandover(raw string) (HandoverStatus, bool) {
	switch HandoverStatus(raw) {
	case HandoverPending, HandoverInProgress, HandoverApproved, HandoverRejected:
		return HandoverStatus(raw), true
	}
	return "", false
}

func optionalCoords(c *Coordinates) Coordinates {
	if c == nil {
		return Coordinates{}
	}
	return *c
}
func optionalDims(d *Dimensions) Dimensions {
	if d == nil {
		return Dimensions{}
	}
	return *d
}
func optionalScene(s *Scene3D) Scene3D {
	if s == nil {
		return Scene3D{}
	}
	return *s
}
func optionalStructure(s *Structure) Structure {
	if s == nil {
		return Structure{}
	}
	return *s
}
func optionalUtilities(u *Utilities) Utilities {
	if u == nil {
		return Utilities{}
	}
	return *u
}
func optionalSafety(s *SafetyEquipment) SafetyEquipment {
	if s == nil {
		return SafetyEquipment{}
	}
	return *s
}
func optionalQR(q *QRTokens) QRTokens {
	if q == nil {
		return QRTokens{}
	}
	return *q
}
