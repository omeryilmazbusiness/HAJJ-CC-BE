-- Organization topology: seasons and the tree sector > region > camp > tent.
-- Every table is tenant-owned. Nothing here knows Mina or Arafat: the tree is
-- each company's own data.
--
-- A node stores the ids of all its ancestors, not just its parent. "Is this
-- tent inside that sector?" is then a comparison on the row itself, which is
-- what lets every later module filter by scope without walking the tree.
-- The composite foreign keys make a wrong ancestor impossible: a camp can
-- only name the sector its region really is in.

-- A season is one year's operation. Closing it is final and makes everything
-- that belongs to it read-only.
CREATE TABLE seasons (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    year       integer     NOT NULL,
    name       text        NOT NULL,
    starts_on  date        NOT NULL,
    ends_on    date        NOT NULL,
    phase      text        NOT NULL,
    status     text        NOT NULL,
    closed_at  timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT seasons_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT seasons_tenant_year_key UNIQUE (tenant_id, year),
    CONSTRAINT seasons_year_check CHECK (year BETWEEN 2000 AND 2999),
    CONSTRAINT seasons_dates_check CHECK (ends_on >= starts_on),
    CONSTRAINT seasons_phase_check CHECK (phase IN ('pre', 'pro', 'post')),
    CONSTRAINT seasons_status_check CHECK (status IN ('planned', 'active', 'closed')),
    CONSTRAINT seasons_closed_check CHECK ((status = 'closed') = (closed_at IS NOT NULL))
);

-- A company runs one season at a time.
CREATE UNIQUE INDEX seasons_tenant_active_key ON seasons (tenant_id) WHERE status = 'active';

SELECT app_enable_tenant_rls('seasons');
GRANT SELECT, INSERT, UPDATE, DELETE ON seasons TO hajjcc_app;

-- Sectors and regions outlive seasons: they are how the company is organized.
CREATE TABLE sectors (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    name       text        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT sectors_tenant_id_id_key UNIQUE (tenant_id, id)
);

CREATE UNIQUE INDEX sectors_name_key ON sectors (tenant_id, lower(name));

SELECT app_enable_tenant_rls('sectors');
GRANT SELECT, INSERT, UPDATE, DELETE ON sectors TO hajjcc_app;

CREATE TABLE regions (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL,
    sector_id    uuid        NOT NULL,
    name         text        NOT NULL,
    -- ISO 3166-1 alpha-2: the country whose pilgrims the region serves.
    country_code text        NOT NULL,
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,

    CONSTRAINT regions_path_key UNIQUE (tenant_id, sector_id, id),
    CONSTRAINT regions_country_code_check CHECK (country_code ~ '^[A-Z]{2}$'),
    -- No cascade anywhere in the tree: a node that still has children, or
    -- anything else pointing at it, cannot be deleted.
    CONSTRAINT regions_sector_fkey FOREIGN KEY (tenant_id, sector_id)
        REFERENCES sectors (tenant_id, id)
);

CREATE UNIQUE INDEX regions_name_key ON regions (tenant_id, sector_id, lower(name));

SELECT app_enable_tenant_rls('regions');
GRANT SELECT, INSERT, UPDATE, DELETE ON regions TO hajjcc_app;

-- Camps are allocated per season, so a camp belongs to exactly one.
CREATE TABLE camps (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    season_id  uuid        NOT NULL,
    sector_id  uuid        NOT NULL,
    region_id  uuid        NOT NULL,
    name       text        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT camps_path_key UNIQUE (tenant_id, sector_id, region_id, id),
    CONSTRAINT camps_season_fkey FOREIGN KEY (tenant_id, season_id)
        REFERENCES seasons (tenant_id, id),
    CONSTRAINT camps_region_fkey FOREIGN KEY (tenant_id, sector_id, region_id)
        REFERENCES regions (tenant_id, sector_id, id)
);

CREATE UNIQUE INDEX camps_name_key ON camps (tenant_id, season_id, region_id, lower(name));
CREATE INDEX camps_season_idx ON camps (season_id);
CREATE INDEX camps_region_idx ON camps (region_id);

SELECT app_enable_tenant_rls('camps');
GRANT SELECT, INSERT, UPDATE, DELETE ON camps TO hajjcc_app;

-- A tent either houses pilgrims of one package class (hajj) or is a shared
-- facility with a capacity and service hours (public).
CREATE TABLE tents (
    id            uuid        PRIMARY KEY,
    tenant_id     uuid        NOT NULL,
    sector_id     uuid        NOT NULL,
    region_id     uuid        NOT NULL,
    camp_id       uuid        NOT NULL,
    name          text        NOT NULL,
    type          text        NOT NULL,
    package_tier  text,
    package_grade text,
    public_kind   text,
    capacity      integer,
    -- Service hours in minutes after midnight, local time. Equal values mean
    -- around the clock; closing before opening means past midnight.
    opens_minute  smallint,
    closes_minute smallint,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,

    CONSTRAINT tents_path_key UNIQUE (tenant_id, sector_id, region_id, camp_id, id),
    CONSTRAINT tents_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT tents_type_check CHECK (type IN ('hajj', 'public')),
    CONSTRAINT tents_package_tier_check CHECK (package_tier IN ('standard', 'vip')),
    CONSTRAINT tents_package_grade_check CHECK (package_grade IN ('A', 'B', 'C', 'D', 'E')),
    CONSTRAINT tents_public_kind_check CHECK (public_kind IN ('food', 'prayer', 'toilet', 'clinic')),
    CONSTRAINT tents_capacity_check CHECK (capacity > 0),
    CONSTRAINT tents_hours_check CHECK (opens_minute BETWEEN 0 AND 1439 AND closes_minute BETWEEN 0 AND 1439),
    CONSTRAINT tents_shape_check CHECK (
        (type = 'hajj'
            AND package_tier IS NOT NULL AND package_grade IS NOT NULL
            AND public_kind IS NULL AND opens_minute IS NULL AND closes_minute IS NULL)
        OR
        (type = 'public'
            AND public_kind IS NOT NULL AND capacity IS NOT NULL
            AND opens_minute IS NOT NULL AND closes_minute IS NOT NULL
            AND package_tier IS NULL AND package_grade IS NULL))
);

CREATE UNIQUE INDEX tents_name_key ON tents (tenant_id, camp_id, lower(name));
CREATE INDEX tents_camp_idx ON tents (camp_id, id);

SELECT app_enable_tenant_rls('tents');
GRANT SELECT, INSERT, UPDATE, DELETE ON tents TO hajjcc_app;
