package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

// MaxImportBytes caps the body of a tent import. A row is larger than before,
// so the largest import (domain.MaxImportSize rows) still fits several times.
const MaxImportBytes = 16 << 20

type hoursBody struct {
	OpensAt  string `json:"opens_at"`
	ClosesAt string `json:"closes_at"`
}

type coordinatesBody struct {
	Lat        float64 `json:"lat"`
	Lng        float64 `json:"lng"`
	ElevationM float64 `json:"elevation_m"`
}

type dimensionsBody struct {
	LengthM     float64 `json:"length_m"`
	WidthM      float64 `json:"width_m"`
	AreaSqm     float64 `json:"area_sqm"`
	PeakHeightM float64 `json:"peak_height_m"`
}

type scene3DBody struct {
	ModelRef  string      `json:"model_ref"`
	NodeID    string      `json:"node_id"`
	Position  *[3]float64 `json:"position"`
	RotationY float64     `json:"rotation_y_deg"`
	Scale     *[3]float64 `json:"scale"`
}

type structureBody struct {
	FabricSpec              string `json:"fabric_spec"`
	DoubleRoofLayer         *bool  `json:"double_roof_layer"`
	ThermalInsulationRating string `json:"thermal_insulation_rating"`
	FireRetardantStandard   string `json:"fire_retardant_standard"`
	FlooringType            string `json:"flooring_type"`
	SeatingOrSleepingType   string `json:"seating_or_sleeping_type"`
}

type utilitiesBody struct {
	HVACSystemType            string   `json:"hvac_system_type"`
	HVACUnitCount             *int     `json:"hvac_unit_count"`
	HVACTargetTempC           *float64 `json:"hvac_target_temp_c"`
	ElectricalMainBreakerAmps *int     `json:"electrical_main_breaker_amps"`
	ElectricalLightingZones   *int     `json:"electrical_lighting_zones"`
	ElectricalOutletsCount    *int     `json:"electrical_outlets_count"`
	ElectricalUPSBacked       *bool    `json:"electrical_ups_backed"`
	DrinkingWaterDispense     *bool    `json:"drinking_water_dispense"`
	AdjacentRestroomBlockID   string   `json:"adjacent_restroom_block_id"`
	GreywaterDrainageOK       *bool    `json:"greywater_drainage_ok"`
}

type safetyBody struct {
	SmokeDetectors    *int `json:"smoke_detectors_count"`
	FireExtinguishers *int `json:"fire_extinguishers_count"`
	EmergencyExits    *int `json:"emergency_exits_count"`
}

type qrBody struct {
	EntryToken string `json:"entry_token"`
	SofaToken  string `json:"sofa_token"`
}

type componentBody struct {
	Component      string    `json:"component"`
	ContractorID   uuid.UUID `json:"contractor_id"`
	ContractorName string    `json:"contractor_name"`
	HandoverStatus string    `json:"handover_status"`
}

type tentRequest struct {
	Number          int              `json:"number"`
	Name            string           `json:"name"`
	Audience        string           `json:"audience"`
	Category        string           `json:"category"`
	Status          string           `json:"status"`
	ServiceClass    string           `json:"service_class"`
	QualityGrade    string           `json:"quality_grade"`
	PublicKind      string           `json:"public_kind"`
	MaxCapacity     *int             `json:"max_capacity"`
	AccessibleSlots *int             `json:"accessible_slots"`
	ServiceHours    *hoursBody       `json:"service_hours"`
	Coordinates     *coordinatesBody `json:"coordinates"`
	Dimensions      *dimensionsBody  `json:"dimensions"`
	Scene3D         *scene3DBody     `json:"scene_3d"`
	Structure       *structureBody   `json:"structure"`
	Utilities       *utilitiesBody   `json:"utilities"`
	Safety          *safetyBody      `json:"safety"`
	QR              *qrBody          `json:"qr"`
	Components      []componentBody  `json:"components"`
}

type createTentRequest struct {
	CampID uuid.UUID `json:"camp_id"`
	tentRequest
}

type importTentsRequest struct {
	Tents []tentRequest `json:"tents"`
}

func (r tentRequest) attributes() domain.TentAttributes {
	attrs := domain.TentAttributes{
		Number: r.Number, Name: r.Name, Audience: r.Audience, Category: r.Category, Status: r.Status,
		ServiceClass: r.ServiceClass, QualityGrade: r.QualityGrade, PublicKind: r.PublicKind,
		MaxCapacity: r.MaxCapacity, AccessibleSlots: r.AccessibleSlots,
	}
	if r.ServiceHours != nil {
		attrs.OpensAt, attrs.ClosesAt = r.ServiceHours.OpensAt, r.ServiceHours.ClosesAt
	}
	if r.Coordinates != nil {
		attrs.Coordinates = &domain.Coordinates{Lat: r.Coordinates.Lat, Lng: r.Coordinates.Lng, ElevationM: r.Coordinates.ElevationM}
	}
	if r.Dimensions != nil {
		attrs.Dimensions = &domain.Dimensions{
			LengthM: r.Dimensions.LengthM, WidthM: r.Dimensions.WidthM,
			AreaSqm: r.Dimensions.AreaSqm, PeakHeightM: r.Dimensions.PeakHeightM,
		}
	}
	if r.Scene3D != nil {
		scene := &domain.Scene3D{ModelRef: r.Scene3D.ModelRef, NodeID: r.Scene3D.NodeID, RotationY: r.Scene3D.RotationY}
		if r.Scene3D.Position != nil {
			scene.Position, scene.HasPosition = *r.Scene3D.Position, true
		}
		if r.Scene3D.Scale != nil {
			scene.Scale, scene.HasScale = *r.Scene3D.Scale, true
		}
		attrs.Scene3D = scene
	}
	if r.Structure != nil {
		attrs.Structure = &domain.Structure{
			FabricSpec: r.Structure.FabricSpec, DoubleRoofLayer: r.Structure.DoubleRoofLayer,
			ThermalInsulationRating: r.Structure.ThermalInsulationRating,
			FireRetardantStandard:   r.Structure.FireRetardantStandard,
			FlooringType:            r.Structure.FlooringType,
			SeatingOrSleepingType:   r.Structure.SeatingOrSleepingType,
		}
	}
	if r.Utilities != nil {
		attrs.Utilities = &domain.Utilities{
			HVACSystemType: r.Utilities.HVACSystemType, HVACUnitCount: r.Utilities.HVACUnitCount,
			HVACTargetTempC:           r.Utilities.HVACTargetTempC,
			ElectricalMainBreakerAmps: r.Utilities.ElectricalMainBreakerAmps,
			ElectricalLightingZones:   r.Utilities.ElectricalLightingZones,
			ElectricalOutletsCount:    r.Utilities.ElectricalOutletsCount,
			ElectricalUPSBacked:       r.Utilities.ElectricalUPSBacked,
			DrinkingWaterDispense:     r.Utilities.DrinkingWaterDispense,
			AdjacentRestroomBlockID:   r.Utilities.AdjacentRestroomBlockID,
			GreywaterDrainageOK:       r.Utilities.GreywaterDrainageOK,
		}
	}
	if r.Safety != nil {
		attrs.Safety = &domain.SafetyEquipment{
			SmokeDetectors: r.Safety.SmokeDetectors, FireExtinguishers: r.Safety.FireExtinguishers,
			EmergencyExits: r.Safety.EmergencyExits,
		}
	}
	if r.QR != nil {
		attrs.QR = &domain.QRTokens{EntryToken: r.QR.EntryToken, SofaToken: r.QR.SofaToken}
	}
	if r.Components != nil {
		attrs.Components = make([]domain.ComponentAssignment, 0, len(r.Components))
		for _, c := range r.Components {
			attrs.Components = append(attrs.Components, domain.ComponentAssignment{
				Component: c.Component, ContractorID: c.ContractorID,
				ContractorName: c.ContractorName, HandoverStatus: c.HandoverStatus,
			})
		}
	}
	return attrs
}

type hoursResponse struct {
	OpensAt        string `json:"opens_at"`
	ClosesAt       string `json:"closes_at"`
	AroundTheClock bool   `json:"around_the_clock"`
}

type componentResponse struct {
	ID             uuid.UUID `json:"id"`
	Component      string    `json:"component"`
	ContractorID   uuid.UUID `json:"contractor_id"`
	ContractorName string    `json:"contractor_name"`
	HandoverStatus string    `json:"handover_status"`
}

type tentResponse struct {
	ID              uuid.UUID           `json:"id"`
	SectorID        uuid.UUID           `json:"sector_id"`
	RegionID        uuid.UUID           `json:"region_id"`
	CampID          uuid.UUID           `json:"camp_id"`
	Code            string              `json:"code"`
	Number          int                 `json:"number"`
	Name            string              `json:"name"`
	Audience        string              `json:"audience"`
	Category        string              `json:"category"`
	Status          string              `json:"status"`
	ServiceClass    *string             `json:"service_class"`
	QualityGrade    *string             `json:"quality_grade"`
	PublicKind      *string             `json:"public_kind"`
	MaxCapacity     *int                `json:"max_capacity"`
	AccessibleSlots *int                `json:"accessible_slots"`
	ServiceHours    *hoursResponse      `json:"service_hours"`
	Coordinates     *coordinatesBody    `json:"coordinates"`
	Dimensions      *dimensionsBody     `json:"dimensions"`
	Scene3D         *scene3DBody        `json:"scene_3d"`
	Structure       *structureBody      `json:"structure"`
	Utilities       *utilitiesBody      `json:"utilities"`
	Safety          *safetyBody         `json:"safety"`
	QR              *qrBody             `json:"qr"`
	Components      []componentResponse `json:"components"`
	InScope         bool                `json:"in_scope"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

func toTentResponse(s app.Seen[*domain.Tent]) tentResponse {
	t := s.Node
	resp := tentResponse{
		ID: t.ID, SectorID: t.SectorID, RegionID: t.RegionID, CampID: t.CampID,
		Code: t.Code, Number: t.Number, Name: t.Name,
		Audience: string(t.Audience), Category: string(t.Category), Status: string(t.Status),
		AccessibleSlots: t.AccessibleSlots, InScope: s.InScope,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		Components: make([]componentResponse, 0, len(t.Components)),
	}
	if t.ServiceClass != "" {
		v := string(t.ServiceClass)
		resp.ServiceClass = &v
	}
	if t.QualityGrade != "" {
		v := string(t.QualityGrade)
		resp.QualityGrade = &v
	}
	if t.PublicKind != "" {
		v := string(t.PublicKind)
		resp.PublicKind = &v
	}
	if t.MaxCapacity > 0 {
		resp.MaxCapacity = &t.MaxCapacity
	}
	if t.Audience == domain.AudiencePublic {
		resp.ServiceHours = &hoursResponse{
			OpensAt: t.Hours.OpensAt.String(), ClosesAt: t.Hours.ClosesAt.String(),
			AroundTheClock: t.Hours.AroundTheClock(),
		}
	}
	if !t.Coordinates.IsZero() {
		resp.Coordinates = &coordinatesBody{Lat: t.Coordinates.Lat, Lng: t.Coordinates.Lng, ElevationM: t.Coordinates.ElevationM}
	}
	if !t.Dimensions.IsZero() {
		resp.Dimensions = &dimensionsBody{
			LengthM: t.Dimensions.LengthM, WidthM: t.Dimensions.WidthM,
			AreaSqm: t.Dimensions.AreaSqm, PeakHeightM: t.Dimensions.PeakHeightM,
		}
	}
	if !t.Scene.IsZero() {
		scene := &scene3DBody{ModelRef: t.Scene.ModelRef, NodeID: t.Scene.NodeID, RotationY: t.Scene.RotationY}
		if t.Scene.HasPosition {
			p := t.Scene.Position
			scene.Position = &p
		}
		if t.Scene.HasScale {
			sc := t.Scene.Scale
			scene.Scale = &sc
		}
		resp.Scene3D = scene
	}
	if !t.Structure.IsZero() {
		resp.Structure = &structureBody{
			FabricSpec: t.Structure.FabricSpec, DoubleRoofLayer: t.Structure.DoubleRoofLayer,
			ThermalInsulationRating: t.Structure.ThermalInsulationRating,
			FireRetardantStandard:   t.Structure.FireRetardantStandard,
			FlooringType:            t.Structure.FlooringType,
			SeatingOrSleepingType:   t.Structure.SeatingOrSleepingType,
		}
	}
	if !t.Utilities.IsZero() {
		resp.Utilities = &utilitiesBody{
			HVACSystemType: t.Utilities.HVACSystemType, HVACUnitCount: t.Utilities.HVACUnitCount,
			HVACTargetTempC:           t.Utilities.HVACTargetTempC,
			ElectricalMainBreakerAmps: t.Utilities.ElectricalMainBreakerAmps,
			ElectricalLightingZones:   t.Utilities.ElectricalLightingZones,
			ElectricalOutletsCount:    t.Utilities.ElectricalOutletsCount,
			ElectricalUPSBacked:       t.Utilities.ElectricalUPSBacked,
			DrinkingWaterDispense:     t.Utilities.DrinkingWaterDispense,
			AdjacentRestroomBlockID:   t.Utilities.AdjacentRestroomBlockID,
			GreywaterDrainageOK:       t.Utilities.GreywaterDrainageOK,
		}
	}
	if !t.Safety.IsZero() {
		resp.Safety = &safetyBody{
			SmokeDetectors: t.Safety.SmokeDetectors, FireExtinguishers: t.Safety.FireExtinguishers,
			EmergencyExits: t.Safety.EmergencyExits,
		}
	}
	if !t.QR.IsZero() {
		resp.QR = &qrBody{EntryToken: t.QR.EntryToken, SofaToken: t.QR.SofaToken}
	}
	for _, c := range t.Components {
		resp.Components = append(resp.Components, componentResponse{
			ID: c.ID, Component: string(c.Component), ContractorID: c.ContractorID,
			ContractorName: c.ContractorName, HandoverStatus: string(c.HandoverStatus),
		})
	}
	return resp
}

func (h *Handler) listTents(w http.ResponseWriter, r *http.Request) error {
	q := httpx.ParseQuery(r)
	in := app.ListTents{
		PageRequest: pageRequest(q),
		SectorID:    q.UUID("sector_id"), RegionID: q.UUID("region_id"), CampID: q.UUID("camp_id"),
		Audience: domain.Audience(q.OneOf("audience", string(domain.AudiencePrivate), string(domain.AudiencePublic))),
	}
	if err := q.Err(); err != nil {
		return err
	}
	page, err := h.tents.List(r.Context(), in)
	if err != nil {
		return err
	}
	return writePage(w, page, toTentResponse)
}

type tentBrief struct {
	ID          uuid.UUID `json:"id"`
	CampID      uuid.UUID `json:"camp_id"`
	Number      int       `json:"number"`
	Name        string    `json:"name"`
	Category    string    `json:"category"`
	Status      string    `json:"status"`
	MaxCapacity int       `json:"max_capacity"`
	WidthM      float64   `json:"width_m"`
	LengthM     float64   `json:"length_m"`
	ModelRef    string    `json:"model_ref"`
	Seating     string    `json:"seating_or_sleeping_type"`
}

func (h *Handler) listTentsBrief(w http.ResponseWriter, r *http.Request) error {
	tents, err := h.tents.ListBrief(r.Context())
	if err != nil {
		return err
	}
	items := make([]tentBrief, len(tents))
	for i, t := range tents {
		items[i] = tentBrief(t)
	}
	return httpx.JSONCompact(w, r, map[string]any{"items": items})
}

func (h *Handler) getTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	tent, err := h.tents.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTentResponse(tent))
}

func (h *Handler) createTent(w http.ResponseWriter, r *http.Request) error {
	var req createTentRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tent, err := h.tents.Create(r.Context(), req.CampID, req.attributes())
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tents/"+tent.Node.ID.String(), toTentResponse(tent))
}

func (h *Handler) updateTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	var req tentRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	tent, err := h.tents.Update(r.Context(), id, req.attributes())
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toTentResponse(tent))
}

func (h *Handler) deleteTent(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTentNotFound)
	if err != nil {
		return err
	}
	if err := h.tents.Delete(r.Context(), id); err != nil {
		return err
	}
	return noContent(w)
}

func (h *Handler) importTents(w http.ResponseWriter, r *http.Request) error {
	campID, err := pathID(r, domain.ErrCampNotFound)
	if err != nil {
		return err
	}
	var req importTentsRequest
	if err := httpx.DecodeLargeJSON(w, r, &req, MaxImportBytes); err != nil {
		return err
	}
	rows := make([]domain.TentAttributes, 0, len(req.Tents))
	for _, tent := range req.Tents {
		rows = append(rows, tent.attributes())
	}
	imported, err := h.tents.Import(r.Context(), campID, rows)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]int{"imported": imported})
}
