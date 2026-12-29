package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/topology/domain"
)

const (
	tentColumns = `id, tenant_id, sector_id, region_id, camp_id, code, number, name,
		audience, category, service_class, quality_grade, public_kind, status,
		max_capacity, accessible_slots, opens_minute, closes_minute,
		lat, lng, elevation_m, length_m, width_m, area_sqm, peak_height_m,
		scene_model_ref, scene_node_id, scene_position, scene_rotation_y, scene_scale,
		fabric_spec, double_roof_layer, thermal_insulation_rating, fire_retardant_standard,
		flooring_type, seating_or_sleeping_type,
		hvac_system_type, hvac_unit_count, hvac_target_temp_c,
		electrical_main_breaker_amps, electrical_lighting_zones, electrical_outlets_count,
		electrical_ups_backed, drinking_water_dispense, adjacent_restroom_block_id, greywater_drainage_ok,
		smoke_detectors_count, fire_extinguishers_count, emergency_exits_count,
		qr_entry_token, qr_sofa_token, created_at, updated_at`
	tentNameConstraint   = "tents_name_key"
	tentCodeConstraint   = "tents_code_key"
	tentNumberConstraint = "tents_number_key"
	componentColumns     = "id, tenant_id, tent_id, component, contractor_id, contractor_name, handover_status, created_at, updated_at"
)

// TentRepository implements the topology ports on the tents table.
type TentRepository struct {
	db *pg.DB
}

func NewTentRepository(db *pg.DB) *TentRepository { return &TentRepository{db: db} }

type tentStored struct {
	serviceClass, qualityGrade, publicKind                       *string
	maxCapacity, accessible, hvacUnits                           *int32
	opens, closes                                                *int16
	lat, lng, elev, length, width, area, peak, rotY, targetTemp  *float64
	sceneModel, sceneNode, fabric, thermal, fire, floor, seating *string
	hvacType, restroom, qrEntry, qrSofa                          *string
	doubleRoof, ups, water, grey                                 *bool
	breaker, lighting, outlets, smoke, extinguishers, exits      *int32
	scenePos, sceneScale                                         []float64
}

func storeOf(t *domain.Tent) tentStored {
	var s tentStored
	if t.ServiceClass != "" {
		v := string(t.ServiceClass)
		s.serviceClass = &v
	}
	if t.QualityGrade != "" {
		v := string(t.QualityGrade)
		s.qualityGrade = &v
	}
	if t.PublicKind != "" {
		v := string(t.PublicKind)
		s.publicKind = &v
	}
	if t.MaxCapacity > 0 {
		v := int32(t.MaxCapacity)
		s.maxCapacity = &v
	}
	if t.AccessibleSlots != nil {
		v := int32(*t.AccessibleSlots)
		s.accessible = &v
	}
	if !t.Hours.IsZero() || t.Audience == domain.AudiencePublic {
		o, c := int16(t.Hours.OpensAt), int16(t.Hours.ClosesAt)
		s.opens, s.closes = &o, &c
	}
	if !t.Coordinates.IsZero() {
		s.lat, s.lng, s.elev = &t.Coordinates.Lat, &t.Coordinates.Lng, &t.Coordinates.ElevationM
	}
	if !t.Dimensions.IsZero() {
		s.length, s.width, s.area, s.peak = &t.Dimensions.LengthM, &t.Dimensions.WidthM, &t.Dimensions.AreaSqm, &t.Dimensions.PeakHeightM
	}
	if !t.Scene.IsZero() {
		if t.Scene.ModelRef != "" {
			s.sceneModel = &t.Scene.ModelRef
		}
		if t.Scene.NodeID != "" {
			s.sceneNode = &t.Scene.NodeID
		}
		if t.Scene.HasPosition {
			s.scenePos = t.Scene.Position[:]
		}
		if t.Scene.RotationY != 0 {
			s.rotY = &t.Scene.RotationY
		}
		if t.Scene.HasScale {
			s.sceneScale = t.Scene.Scale[:]
		}
	}
	st := t.Structure
	if st.FabricSpec != "" {
		s.fabric = &st.FabricSpec
	}
	s.doubleRoof = st.DoubleRoofLayer
	if st.ThermalInsulationRating != "" {
		s.thermal = &st.ThermalInsulationRating
	}
	if st.FireRetardantStandard != "" {
		s.fire = &st.FireRetardantStandard
	}
	if st.FlooringType != "" {
		s.floor = &st.FlooringType
	}
	if st.SeatingOrSleepingType != "" {
		s.seating = &st.SeatingOrSleepingType
	}
	u := t.Utilities
	if u.HVACSystemType != "" {
		s.hvacType = &u.HVACSystemType
	}
	if u.HVACUnitCount != nil {
		v := int32(*u.HVACUnitCount)
		s.hvacUnits = &v
	}
	s.targetTemp = u.HVACTargetTempC
	if u.ElectricalMainBreakerAmps != nil {
		v := int32(*u.ElectricalMainBreakerAmps)
		s.breaker = &v
	}
	if u.ElectricalLightingZones != nil {
		v := int32(*u.ElectricalLightingZones)
		s.lighting = &v
	}
	if u.ElectricalOutletsCount != nil {
		v := int32(*u.ElectricalOutletsCount)
		s.outlets = &v
	}
	s.ups, s.water, s.grey = u.ElectricalUPSBacked, u.DrinkingWaterDispense, u.GreywaterDrainageOK
	if u.AdjacentRestroomBlockID != "" {
		s.restroom = &u.AdjacentRestroomBlockID
	}
	if t.Safety.SmokeDetectors != nil {
		v := int32(*t.Safety.SmokeDetectors)
		s.smoke = &v
	}
	if t.Safety.FireExtinguishers != nil {
		v := int32(*t.Safety.FireExtinguishers)
		s.extinguishers = &v
	}
	if t.Safety.EmergencyExits != nil {
		v := int32(*t.Safety.EmergencyExits)
		s.exits = &v
	}
	if t.QR.EntryToken != "" {
		s.qrEntry = &t.QR.EntryToken
	}
	if t.QR.SofaToken != "" {
		s.qrSofa = &t.QR.SofaToken
	}
	return s
}

func (r *TentRepository) Insert(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := storeOf(t)
	_, err = q.Exec(ctx, `INSERT INTO tents (`+tentColumns+`) VALUES (
		$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,
		$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,
		$37,$38,$39,$40,$41,$42,$43,$44,$45,$46,$47,$48,$49,$50,$51,$52,$53)`,
		t.ID, t.TenantID, t.SectorID, t.RegionID, t.CampID, t.Code, t.Number, t.Name,
		string(t.Audience), string(t.Category), s.serviceClass, s.qualityGrade, s.publicKind, string(t.Status),
		s.maxCapacity, s.accessible, s.opens, s.closes,
		s.lat, s.lng, s.elev, s.length, s.width, s.area, s.peak,
		s.sceneModel, s.sceneNode, s.scenePos, s.rotY, s.sceneScale,
		s.fabric, s.doubleRoof, s.thermal, s.fire, s.floor, s.seating,
		s.hvacType, s.hvacUnits, s.targetTemp, s.breaker, s.lighting, s.outlets,
		s.ups, s.water, s.restroom, s.grey, s.smoke, s.extinguishers, s.exits,
		s.qrEntry, s.qrSofa, t.CreatedAt, t.UpdatedAt)
	if err := tentInsertError(err); err != nil {
		return err
	}
	return r.replaceComponents(ctx, t)
}

func (r *TentRepository) InsertAll(ctx context.Context, tents []*domain.Tent) error {
	for _, t := range tents {
		if err := r.Insert(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

func tentInsertError(err error) error {
	switch {
	case pg.IsUniqueViolation(err, tentNameConstraint):
		return domain.ErrTentNameTaken
	case pg.IsUniqueViolation(err, tentCodeConstraint):
		return domain.ErrTentCodeTaken
	case pg.IsUniqueViolation(err, tentNumberConstraint):
		return domain.ErrTentNumberTaken
	case pg.IsForeignKeyViolation(err):
		return domain.ErrCampNotFound
	case err != nil:
		return fmt.Errorf("insert tent: %w", err)
	}
	return nil
}

func (r *TentRepository) NamesTaken(ctx context.Context, campID uuid.UUID, names []string) ([]string, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT name FROM tents
		WHERE camp_id = $1 AND lower(name) IN (SELECT lower(n) FROM unnest($2::text[]) AS n)`, campID, names)
	if err != nil {
		return nil, fmt.Errorf("find taken tent names: %w", err)
	}
	taken, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("find taken tent names: %w", err)
	}
	return taken, nil
}

func (r *TentRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	return r.findOne(ctx, "SELECT "+tentColumns+" FROM tents WHERE id = $1", id)
}

func (r *TentRepository) LockByID(ctx context.Context, id uuid.UUID) (*domain.Tent, error) {
	return r.findOne(ctx, "SELECT "+tentColumns+" FROM tents WHERE id = $1 FOR UPDATE", id)
}

func (r *TentRepository) Update(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	s := storeOf(t)
	tag, err := q.Exec(ctx, `
		UPDATE tents SET code=$2, number=$3, name=$4, audience=$5, category=$6,
		       service_class=$7, quality_grade=$8, public_kind=$9, status=$10,
		       max_capacity=$11, accessible_slots=$12, opens_minute=$13, closes_minute=$14,
		       lat=$15, lng=$16, elevation_m=$17, length_m=$18, width_m=$19, area_sqm=$20, peak_height_m=$21,
		       scene_model_ref=$22, scene_node_id=$23, scene_position=$24, scene_rotation_y=$25, scene_scale=$26,
		       fabric_spec=$27, double_roof_layer=$28, thermal_insulation_rating=$29, fire_retardant_standard=$30,
		       flooring_type=$31, seating_or_sleeping_type=$32,
		       hvac_system_type=$33, hvac_unit_count=$34, hvac_target_temp_c=$35,
		       electrical_main_breaker_amps=$36, electrical_lighting_zones=$37, electrical_outlets_count=$38,
		       electrical_ups_backed=$39, drinking_water_dispense=$40, adjacent_restroom_block_id=$41, greywater_drainage_ok=$42,
		       smoke_detectors_count=$43, fire_extinguishers_count=$44, emergency_exits_count=$45,
		       qr_entry_token=$46, qr_sofa_token=$47, updated_at=$48
		WHERE id = $1`,
		t.ID, t.Code, t.Number, t.Name, string(t.Audience), string(t.Category),
		s.serviceClass, s.qualityGrade, s.publicKind, string(t.Status),
		s.maxCapacity, s.accessible, s.opens, s.closes,
		s.lat, s.lng, s.elev, s.length, s.width, s.area, s.peak,
		s.sceneModel, s.sceneNode, s.scenePos, s.rotY, s.sceneScale,
		s.fabric, s.doubleRoof, s.thermal, s.fire, s.floor, s.seating,
		s.hvacType, s.hvacUnits, s.targetTemp, s.breaker, s.lighting, s.outlets,
		s.ups, s.water, s.restroom, s.grey, s.smoke, s.extinguishers, s.exits,
		s.qrEntry, s.qrSofa, t.UpdatedAt)
	switch {
	case pg.IsUniqueViolation(err, tentNameConstraint):
		return domain.ErrTentNameTaken
	case pg.IsUniqueViolation(err, tentCodeConstraint):
		return domain.ErrTentCodeTaken
	case pg.IsUniqueViolation(err, tentNumberConstraint):
		return domain.ErrTentNumberTaken
	case err != nil:
		return fmt.Errorf("update tent: %w", err)
	case tag.RowsAffected() == 0:
		return domain.ErrTentNotFound
	}
	return r.replaceComponents(ctx, t)
}

func (r *TentRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return deleteNode(ctx, r.db, "tents", id, domain.ErrTentNotFound, domain.ErrTentInUse)
}

// RewriteCodesUnderSector recomposes every tent code under the sector after
// its place code changed. Format matches domain.ComposeTentCode.
func (r *TentRepository) RewriteCodesUnderSector(ctx context.Context, sectorID uuid.UUID, sectorCode string, at time.Time) error {
	return r.rewriteCodes(ctx, `
		UPDATE tents AS t
		SET code = $2 || '-' || r.code || '-C' || lpad(c.number::text, 2, '0') || '-T' || lpad(t.number::text, 3, '0'),
		    updated_at = $3
		FROM camps AS c, regions AS r
		WHERE t.sector_id = $1 AND t.camp_id = c.id AND t.region_id = r.id`,
		sectorID, sectorCode, at)
}

// RewriteCodesUnderRegion recomposes every tent code under the region after
// its place code changed.
func (r *TentRepository) RewriteCodesUnderRegion(ctx context.Context, regionID uuid.UUID, regionCode string, at time.Time) error {
	return r.rewriteCodes(ctx, `
		UPDATE tents AS t
		SET code = s.code || '-' || $2 || '-C' || lpad(c.number::text, 2, '0') || '-T' || lpad(t.number::text, 3, '0'),
		    updated_at = $3
		FROM camps AS c, sectors AS s
		WHERE t.region_id = $1 AND t.camp_id = c.id AND t.sector_id = s.id`,
		regionID, regionCode, at)
}

func (r *TentRepository) rewriteCodes(ctx context.Context, query string, nodeID uuid.UUID, placeCode string, at time.Time) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, query, nodeID, placeCode, at.UTC().Truncate(time.Microsecond))
	if pg.IsUniqueViolation(err, tentCodeConstraint) {
		return domain.ErrTentCodeTaken
	}
	if err != nil {
		return fmt.Errorf("rewrite tent codes: %w", err)
	}
	return nil
}

func (r *TentRepository) List(ctx context.Context, in app.TentFilter) ([]*domain.Tent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.after("id", in.After)
	f.equal("sector_id", in.SectorID)
	f.equal("region_id", in.RegionID)
	f.equal("camp_id", in.CampID)
	f.text("audience", string(in.Audience))
	f.conditions = append(f.conditions, pg.Covered(in.Visible, tentPath, &f.args))
	query, args := f.query("SELECT "+tentColumns+" FROM tents", in.Limit)
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tents: %w", err)
	}
	tents, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*domain.Tent, error) { return scanTent(row) })
	if err != nil {
		return nil, fmt.Errorf("list tents: %w", err)
	}
	for _, t := range tents {
		if err := r.loadComponents(ctx, t); err != nil {
			return nil, err
		}
	}
	return tents, nil
}

func (r *TentRepository) ListBrief(ctx context.Context, visible scope.Set) ([]app.TentBrief, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	var args []any
	where := pg.Covered(visible, tentPath, &args)
	rows, err := q.Query(ctx, `
		SELECT id, camp_id, number, name, category, status, COALESCE(max_capacity, 0),
		       COALESCE(width_m, 0), COALESCE(length_m, 0), COALESCE(scene_model_ref, ''), COALESCE(seating_or_sleeping_type, '')
		FROM tents WHERE `+where+` ORDER BY camp_id, number`, args...)
	if err != nil {
		return nil, fmt.Errorf("list tents in short: %w", err)
	}
	tents, err := pgx.CollectRows(rows, pgx.RowToStructByPos[app.TentBrief])
	if err != nil {
		return nil, fmt.Errorf("list tents in short: %w", err)
	}
	return tents, nil
}

func (r *TentRepository) findOne(ctx context.Context, query string, id uuid.UUID) (*domain.Tent, error) {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return nil, err
	}
	tent, err := scanTent(q.QueryRow(ctx, query, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.ErrTentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find tent: %w", err)
	}
	if err := r.loadComponents(ctx, tent); err != nil {
		return nil, err
	}
	return tent, nil
}

func (r *TentRepository) replaceComponents(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	if _, err := q.Exec(ctx, "DELETE FROM tent_components WHERE tent_id = $1", t.ID); err != nil {
		return fmt.Errorf("clear tent components: %w", err)
	}
	for i := range t.Components {
		c := &t.Components[i]
		c.TenantID, c.TentID = t.TenantID, t.ID
		if c.ID == uuid.Nil {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			c.ID = id
		}
		if c.CreatedAt.IsZero() {
			c.CreatedAt = t.UpdatedAt
		}
		if c.UpdatedAt.IsZero() {
			c.UpdatedAt = t.UpdatedAt
		}
		_, err := q.Exec(ctx, "INSERT INTO tent_components ("+componentColumns+") VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)",
			c.ID, c.TenantID, c.TentID, string(c.Component), c.ContractorID, c.ContractorName,
			string(c.HandoverStatus), c.CreatedAt, c.UpdatedAt)
		if err != nil {
			if pg.IsForeignKeyViolation(err) {
				return domain.ErrContractorNotFound
			}
			return fmt.Errorf("insert tent component: %w", err)
		}
	}
	return nil
}

func (r *TentRepository) loadComponents(ctx context.Context, t *domain.Tent) error {
	q, err := r.db.TenantQuerier(ctx)
	if err != nil {
		return err
	}
	rows, err := q.Query(ctx, "SELECT "+componentColumns+" FROM tent_components WHERE tent_id = $1 ORDER BY component", t.ID)
	if err != nil {
		return fmt.Errorf("load tent components: %w", err)
	}
	comps, err := pgx.CollectRows(rows, scanComponent)
	if err != nil {
		return fmt.Errorf("load tent components: %w", err)
	}
	t.Components = comps
	return nil
}

func scanComponent(row pgx.CollectableRow) (domain.TentComponent, error) {
	var c domain.TentComponent
	var component, handover string
	err := row.Scan(&c.ID, &c.TenantID, &c.TentID, &component, &c.ContractorID, &c.ContractorName,
		&handover, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return c, err
	}
	c.Component = domain.Component(component)
	c.HandoverStatus = domain.HandoverStatus(handover)
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return c, nil
}

func scanTent(row pgx.Row) (*domain.Tent, error) {
	var (
		t                          domain.Tent
		audience, category, status string
		s                          tentStored
		created, updated           time.Time
	)
	err := row.Scan(
		&t.ID, &t.TenantID, &t.SectorID, &t.RegionID, &t.CampID, &t.Code, &t.Number, &t.Name,
		&audience, &category, &s.serviceClass, &s.qualityGrade, &s.publicKind, &status,
		&s.maxCapacity, &s.accessible, &s.opens, &s.closes,
		&s.lat, &s.lng, &s.elev, &s.length, &s.width, &s.area, &s.peak,
		&s.sceneModel, &s.sceneNode, &s.scenePos, &s.rotY, &s.sceneScale,
		&s.fabric, &s.doubleRoof, &s.thermal, &s.fire, &s.floor, &s.seating,
		&s.hvacType, &s.hvacUnits, &s.targetTemp, &s.breaker, &s.lighting, &s.outlets,
		&s.ups, &s.water, &s.restroom, &s.grey, &s.smoke, &s.extinguishers, &s.exits,
		&s.qrEntry, &s.qrSofa, &created, &updated,
	)
	if err != nil {
		return nil, err
	}
	t.Audience, t.Category, t.Status = domain.Audience(audience), domain.Category(category), domain.TentStatus(status)
	if s.serviceClass != nil {
		t.ServiceClass = domain.ServiceClass(*s.serviceClass)
	}
	if s.qualityGrade != nil {
		t.QualityGrade = domain.QualityGrade(*s.qualityGrade)
	}
	if s.publicKind != nil {
		t.PublicKind = domain.PublicKind(*s.publicKind)
	}
	if s.maxCapacity != nil {
		t.MaxCapacity = int(*s.maxCapacity)
	}
	if s.accessible != nil {
		v := int(*s.accessible)
		t.AccessibleSlots = &v
	}
	if s.opens != nil && s.closes != nil {
		t.Hours = domain.ServiceHours{OpensAt: domain.Minute(*s.opens), ClosesAt: domain.Minute(*s.closes)}
	}
	if s.lat != nil {
		t.Coordinates = domain.Coordinates{Lat: *s.lat, Lng: deref(s.lng), ElevationM: deref(s.elev)}
	}
	if s.length != nil {
		t.Dimensions = domain.Dimensions{LengthM: *s.length, WidthM: deref(s.width), AreaSqm: deref(s.area), PeakHeightM: deref(s.peak)}
	}
	if s.sceneModel != nil || s.sceneNode != nil || len(s.scenePos) > 0 || s.rotY != nil || len(s.sceneScale) > 0 {
		t.Scene.ModelRef = derefStr(s.sceneModel)
		t.Scene.NodeID = derefStr(s.sceneNode)
		if len(s.scenePos) == 3 {
			copy(t.Scene.Position[:], s.scenePos)
			t.Scene.HasPosition = true
		}
		if s.rotY != nil {
			t.Scene.RotationY = *s.rotY
		}
		if len(s.sceneScale) == 3 {
			copy(t.Scene.Scale[:], s.sceneScale)
			t.Scene.HasScale = true
		}
	}
	t.Structure = domain.Structure{
		FabricSpec: derefStr(s.fabric), DoubleRoofLayer: s.doubleRoof,
		ThermalInsulationRating: derefStr(s.thermal), FireRetardantStandard: derefStr(s.fire),
		FlooringType: derefStr(s.floor), SeatingOrSleepingType: derefStr(s.seating),
	}
	t.Utilities = domain.Utilities{
		HVACSystemType: derefStr(s.hvacType), HVACTargetTempC: s.targetTemp,
		ElectricalUPSBacked: s.ups, DrinkingWaterDispense: s.water,
		AdjacentRestroomBlockID: derefStr(s.restroom), GreywaterDrainageOK: s.grey,
	}
	if s.hvacUnits != nil {
		v := int(*s.hvacUnits)
		t.Utilities.HVACUnitCount = &v
	}
	if s.breaker != nil {
		v := int(*s.breaker)
		t.Utilities.ElectricalMainBreakerAmps = &v
	}
	if s.lighting != nil {
		v := int(*s.lighting)
		t.Utilities.ElectricalLightingZones = &v
	}
	if s.outlets != nil {
		v := int(*s.outlets)
		t.Utilities.ElectricalOutletsCount = &v
	}
	if s.smoke != nil {
		v := int(*s.smoke)
		t.Safety.SmokeDetectors = &v
	}
	if s.extinguishers != nil {
		v := int(*s.extinguishers)
		t.Safety.FireExtinguishers = &v
	}
	if s.exits != nil {
		v := int(*s.exits)
		t.Safety.EmergencyExits = &v
	}
	t.QR = domain.QRTokens{EntryToken: derefStr(s.qrEntry), SofaToken: derefStr(s.qrSofa)}
	t.CreatedAt, t.UpdatedAt = created.UTC(), updated.UTC()
	return &t, nil
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
