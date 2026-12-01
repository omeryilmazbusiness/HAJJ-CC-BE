-- M6 QR labels and site assets (individual equipment inside a tent).
--
-- tent_components remain contractor packages (one HVAC trade per tent).
-- site_assets are the physical units that get stickers (AC-01, AC-02, …).
-- qr_labels hold opaque scan tokens and the PNG object key in the media bucket.

CREATE TABLE site_assets (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    sector_id  uuid        NOT NULL,
    region_id  uuid        NOT NULL,
    camp_id    uuid        NOT NULL,
    tent_id    uuid        NOT NULL,

    kind       text        NOT NULL,
    local_code text        NOT NULL,
    name       text        NOT NULL,
    -- Full resolvable address: ARF-IRQ-C01-T010/AC-01
    place_code text        NOT NULL,
    status     text        NOT NULL,
    notes      text        NOT NULL DEFAULT '',

    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT site_assets_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT site_assets_tent_fkey FOREIGN KEY (tenant_id, tent_id)
        REFERENCES tents (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT site_assets_kind_check CHECK (kind IN (
        'ac_unit',
        'electrical_panel',
        'fire_extinguisher',
        'water_point',
        'restroom_fixture',
        'furniture_unit',
        'other'
    )),
    CONSTRAINT site_assets_status_check CHECK (status IN ('active', 'retired')),
    CONSTRAINT site_assets_local_code_check CHECK (local_code ~ '^[A-Z][A-Z0-9]{0,7}-[0-9]{1,3}$'),
    CONSTRAINT site_assets_place_code_check CHECK (place_code ~ '^[A-Z0-9]+(-[A-Z0-9]+)+/[A-Z][A-Z0-9]{0,7}-[0-9]{1,3}$'),
    CONSTRAINT site_assets_local_key UNIQUE (tent_id, local_code),
    CONSTRAINT site_assets_place_key UNIQUE (tenant_id, place_code)
);

CREATE INDEX site_assets_tent_idx ON site_assets (tent_id, id);
CREATE INDEX site_assets_camp_idx ON site_assets (camp_id, id);

SELECT app_enable_tenant_rls('site_assets');
GRANT SELECT, INSERT, UPDATE, DELETE ON site_assets TO hajjcc_app;

CREATE TABLE qr_labels (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL,

    purpose      text        NOT NULL,
    subject_kind text        NOT NULL,
    subject_id   uuid        NOT NULL,

    -- Globally unique opaque scan token (capability URL).
    token        text        NOT NULL,
    place_code   text        NOT NULL,
    label_text   text        NOT NULL,
    payload_url  text        NOT NULL,
    object_key   text        NOT NULL,

    sector_id    uuid,
    region_id    uuid,
    camp_id      uuid,
    tent_id      uuid,
    asset_id     uuid,

    created_by   uuid        NOT NULL,
    created_at   timestamptz NOT NULL,
    revoked_at   timestamptz,

    CONSTRAINT qr_labels_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT qr_labels_purpose_check CHECK (purpose IN (
        'tent_entry', 'tent_sofa', 'camp_ops', 'region_ops', 'sector_ops', 'asset'
    )),
    CONSTRAINT qr_labels_subject_kind_check CHECK (subject_kind IN (
        'sector', 'region', 'camp', 'tent', 'asset'
    )),
    CONSTRAINT qr_labels_token_check CHECK (char_length(token) BETWEEN 20 AND 64),
    CONSTRAINT qr_labels_asset_fkey FOREIGN KEY (tenant_id, asset_id)
        REFERENCES site_assets (tenant_id, id) ON DELETE CASCADE
);

-- One active label per (purpose, subject) inside a tenant.
CREATE UNIQUE INDEX qr_labels_active_subject_key
    ON qr_labels (tenant_id, purpose, subject_id)
    WHERE revoked_at IS NULL;

CREATE UNIQUE INDEX qr_labels_token_key ON qr_labels (token);
CREATE INDEX qr_labels_tent_idx ON qr_labels (tent_id) WHERE tent_id IS NOT NULL;
CREATE INDEX qr_labels_subject_idx ON qr_labels (tenant_id, subject_kind, subject_id);

SELECT app_enable_tenant_rls('qr_labels');
GRANT SELECT, INSERT, UPDATE, DELETE ON qr_labels TO hajjcc_app;

-- Public scan: find a label by token without a bound tenant, then the API
-- re-enters the tenant scope for any follow-up reads.
CREATE FUNCTION app_peek_qr_label(p_token text)
RETURNS TABLE (
    id           uuid,
    tenant_id    uuid,
    purpose      text,
    subject_kind text,
    subject_id   uuid,
    place_code   text,
    label_text   text,
    payload_url  text,
    object_key   text,
    sector_id    uuid,
    region_id    uuid,
    camp_id      uuid,
    tent_id      uuid,
    asset_id     uuid,
    created_at   timestamptz,
    revoked_at   timestamptz
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT id, tenant_id, purpose, subject_kind, subject_id, place_code, label_text,
           payload_url, object_key, sector_id, region_id, camp_id, tent_id, asset_id,
           created_at, revoked_at
    FROM qr_labels
    WHERE token = p_token
    LIMIT 1;
$$;

REVOKE ALL ON FUNCTION app_peek_qr_label(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_peek_qr_label(text) TO hajjcc_app;
