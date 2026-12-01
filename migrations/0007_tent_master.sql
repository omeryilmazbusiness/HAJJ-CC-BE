-- Tent master data and resolvable place codes.
--
-- The organization tree stays sector > region > camp > tent. Seasons still
-- bound camps to a year; they are not a level of the tree. Sectors, regions
-- and camps gain short codes so a tent can be addressed as ARF-IRQ-C01-T010
-- without looking anything up.
--
-- A tent's row holds what is true of the place itself: classification,
-- design capacity, structure, utilities as designed, safety equipment and
-- where it sits in space. Live occupancy, measured temperatures, QR scans
-- and QMS scores belong to other modules and are not stored here.
--
-- Component responsibilities (who installs AC, lighting, …) are their own
-- rows so a contractor can be replaced without rewriting the tent. The
-- contractors table is the thin directory those rows point at; full
-- contractor profiles arrive with a later module.

-- --- place codes -------------------------------------------------------------

ALTER TABLE sectors ADD COLUMN code text;
UPDATE sectors SET code = 'S' || upper(substr(replace(id::text, '-', ''), 1, 7)) WHERE code IS NULL;
ALTER TABLE sectors
    ALTER COLUMN code SET NOT NULL,
    ADD CONSTRAINT sectors_code_check CHECK (code ~ '^[A-Z][A-Z0-9]{1,7}$');
CREATE UNIQUE INDEX sectors_code_key ON sectors (tenant_id, code);

ALTER TABLE regions ADD COLUMN code text;
UPDATE regions SET code = 'R' || upper(substr(replace(id::text, '-', ''), 1, 7)) WHERE code IS NULL;
ALTER TABLE regions
    ALTER COLUMN code SET NOT NULL,
    ADD CONSTRAINT regions_code_check CHECK (code ~ '^[A-Z][A-Z0-9]{1,7}$');
CREATE UNIQUE INDEX regions_code_key ON regions (tenant_id, sector_id, code);

ALTER TABLE camps ADD COLUMN number integer;
-- Distinct per (season, region) for any leftover rows from earlier tests.
UPDATE camps c SET number = sub.n
FROM (
    SELECT id, row_number() OVER (PARTITION BY season_id, region_id ORDER BY created_at, id) AS n
    FROM camps
) sub
WHERE c.id = sub.id AND c.number IS NULL;
ALTER TABLE camps
    ALTER COLUMN number SET NOT NULL,
    ADD CONSTRAINT camps_number_check CHECK (number BETWEEN 1 AND 9999);
CREATE UNIQUE INDEX camps_number_key ON camps (tenant_id, season_id, region_id, number);

-- --- contractors (thin directory) --------------------------------------------

CREATE TABLE contractors (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    name       text        NOT NULL,
    status     text        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT contractors_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT contractors_status_check CHECK (status IN ('active', 'inactive'))
);

CREATE UNIQUE INDEX contractors_name_key ON contractors (tenant_id, lower(name));

SELECT app_enable_tenant_rls('contractors');
GRANT SELECT, INSERT, UPDATE, DELETE ON contractors TO hajjcc_app;

-- --- rebuild tents with master data ------------------------------------------
-- The previous shape only knew package class and public hours. Assignments
-- that pointed at tents must be detached before the table is replaced.

ALTER TABLE role_assignments DROP CONSTRAINT role_assignments_tent_fkey;
-- No tent has production history yet; drop leftover test rows with the table.
DROP TABLE tents;

CREATE TABLE tents (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    sector_id  uuid        NOT NULL,
    region_id  uuid        NOT NULL,
    camp_id    uuid        NOT NULL,

    -- Resolvable address: ARF-IRQ-C01-T010. Unique within the tenant so a
    -- scan or a spoken code finds exactly one tent.
    code       text        NOT NULL,
    number     integer     NOT NULL,
    name       text        NOT NULL,

    -- private = pilgrim accommodation; public = shared facility.
    audience   text        NOT NULL,
    category   text        NOT NULL,
    -- Service sold to occupants (private tents). Null on public tents.
    service_class text,
    quality_grade text,
    -- Purpose of a public tent. Null on private tents.
    public_kind text,
    status     text        NOT NULL,

    -- Design capacity, not live occupancy.
    max_capacity     integer,
    accessible_slots integer,

    -- Service hours for public tents (minutes after midnight).
    opens_minute  smallint,
    closes_minute smallint,

    -- Location and size.
    lat           double precision,
    lng           double precision,
    elevation_m   double precision,
    length_m      double precision,
    width_m       double precision,
    area_sqm      double precision,
    peak_height_m double precision,

    -- Optional 3D scene placement (planning / twin).
    scene_model_ref  text,
    scene_node_id    text,
    scene_position   double precision[3],
    scene_rotation_y double precision,
    scene_scale      double precision[3],

    -- Structure and insulation (design).
    fabric_spec               text,
    double_roof_layer         boolean,
    thermal_insulation_rating text,
    fire_retardant_standard   text,
    flooring_type             text,
    seating_or_sleeping_type  text,

    -- HVAC / electrical / water as designed (not live telemetry).
    hvac_system_type               text,
    hvac_unit_count                integer,
    hvac_target_temp_c             double precision,
    electrical_main_breaker_amps   integer,
    electrical_lighting_zones      integer,
    electrical_outlets_count       integer,
    electrical_ups_backed          boolean,
    drinking_water_dispense        boolean,
    adjacent_restroom_block_id     text,
    greywater_drainage_ok          boolean,

    -- Safety equipment installed.
    smoke_detectors_count    integer,
    fire_extinguishers_count integer,
    emergency_exits_count    integer,

    -- QR tokens are issued later; last-scan events are not stored here.
    qr_entry_token text,
    qr_sofa_token  text,

    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT tents_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT tents_path_key UNIQUE (tenant_id, sector_id, region_id, camp_id, id),
    CONSTRAINT tents_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT tents_code_check CHECK (code ~ '^[A-Z][A-Z0-9]*(-[A-Z0-9]+)+$'),
    CONSTRAINT tents_number_check CHECK (number BETWEEN 1 AND 9999),
    CONSTRAINT tents_audience_check CHECK (audience IN ('private', 'public')),
    CONSTRAINT tents_category_check CHECK (category IN (
        'pilgrim_accommodation', 'food', 'prayer', 'toilet', 'clinic', 'other')),
    CONSTRAINT tents_service_class_check CHECK (service_class IN ('standard', 'vip')),
    CONSTRAINT tents_quality_grade_check CHECK (quality_grade IN ('A', 'B', 'C', 'D', 'E')),
    CONSTRAINT tents_public_kind_check CHECK (public_kind IN ('food', 'prayer', 'toilet', 'clinic', 'other')),
    CONSTRAINT tents_status_check CHECK (status IN (
        'planned', 'ready', 'operational', 'maintenance', 'closed')),
    CONSTRAINT tents_capacity_check CHECK (max_capacity IS NULL OR max_capacity > 0),
    CONSTRAINT tents_accessible_check CHECK (
        accessible_slots IS NULL OR (accessible_slots >= 0 AND (max_capacity IS NULL OR accessible_slots <= max_capacity))),
    CONSTRAINT tents_hours_check CHECK (
        opens_minute IS NULL OR (opens_minute BETWEEN 0 AND 1439 AND closes_minute BETWEEN 0 AND 1439)),
    CONSTRAINT tents_shape_check CHECK (
        (audience = 'private'
            AND category = 'pilgrim_accommodation'
            AND service_class IS NOT NULL AND quality_grade IS NOT NULL
            AND public_kind IS NULL AND opens_minute IS NULL AND closes_minute IS NULL)
        OR
        (audience = 'public'
            AND public_kind IS NOT NULL AND max_capacity IS NOT NULL
            AND opens_minute IS NOT NULL AND closes_minute IS NOT NULL
            AND service_class IS NULL AND quality_grade IS NULL))
);

CREATE UNIQUE INDEX tents_code_key ON tents (tenant_id, code);
CREATE UNIQUE INDEX tents_number_key ON tents (tenant_id, camp_id, number);
CREATE UNIQUE INDEX tents_name_key ON tents (tenant_id, camp_id, lower(name));
CREATE INDEX tents_camp_idx ON tents (camp_id, id);

SELECT app_enable_tenant_rls('tents');
GRANT SELECT, INSERT, UPDATE, DELETE ON tents TO hajjcc_app;

ALTER TABLE role_assignments
    ADD CONSTRAINT role_assignments_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id);

-- Who is responsible for which component of a tent.
CREATE TABLE tent_components (
    id              uuid        PRIMARY KEY,
    tenant_id       uuid        NOT NULL,
    tent_id         uuid        NOT NULL,
    component       text        NOT NULL,
    contractor_id   uuid        NOT NULL,
    -- Name is stored with the assignment so a past handover keeps its label
    -- if the contractor is later renamed.
    contractor_name text        NOT NULL,
    handover_status text        NOT NULL,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,

    CONSTRAINT tent_components_tent_fkey FOREIGN KEY (tenant_id, tent_id)
        REFERENCES tents (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT tent_components_contractor_fkey FOREIGN KEY (tenant_id, contractor_id)
        REFERENCES contractors (tenant_id, id),
    CONSTRAINT tent_components_component_check CHECK (component IN (
        'tent_structure_and_insulation',
        'hvac',
        'electrical_and_lighting',
        'water_and_sanitation',
        'cleaning_and_catering_support',
        'furniture_and_fitout',
        'fire_and_safety',
        'other')),
    CONSTRAINT tent_components_handover_check CHECK (handover_status IN (
        'pending', 'in_progress', 'approved', 'rejected')),
    CONSTRAINT tent_components_key UNIQUE (tent_id, component)
);

CREATE INDEX tent_components_contractor_idx ON tent_components (contractor_id);
CREATE INDEX tent_components_tent_idx ON tent_components (tent_id);

SELECT app_enable_tenant_rls('tent_components');
GRANT SELECT, INSERT, UPDATE, DELETE ON tent_components TO hajjcc_app;
