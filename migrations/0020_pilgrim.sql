-- 0020_pilgrim.sql
-- M11: Pilgrim sofa sessions, multilingual camp/company guides, and pilgrim service requests.

CREATE TABLE pilgrim_sessions (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    qr_label_id  uuid        NOT NULL REFERENCES qr_labels(id) ON DELETE CASCADE,
    sector_id    uuid,
    region_id    uuid,
    camp_id      uuid,
    tent_id      uuid        NOT NULL,
    place_code   text        NOT NULL,
    token_hash   text        NOT NULL UNIQUE,
    expires_at   timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX pilgrim_sessions_tenant_idx ON pilgrim_sessions (tenant_id, expires_at DESC);
SELECT app_enable_tenant_rls('pilgrim_sessions');
GRANT SELECT, INSERT, UPDATE ON pilgrim_sessions TO hajjcc_app;

-- Public lookup of an active pilgrim session by its SHA-256 token hash before
-- the tenant is known. Returns zero rows if unknown or expired.
CREATE OR REPLACE FUNCTION resolve_pilgrim_session(p_token_hash text)
RETURNS TABLE (
    id          uuid,
    tenant_id   uuid,
    qr_label_id uuid,
    sector_id   uuid,
    region_id   uuid,
    camp_id     uuid,
    tent_id     uuid,
    place_code  text,
    expires_at  timestamptz
)
LANGUAGE sql
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT s.id, s.tenant_id, s.qr_label_id, s.sector_id, s.region_id,
           s.camp_id, s.tent_id, s.place_code, s.expires_at
      FROM pilgrim_sessions s
     WHERE s.token_hash = p_token_hash
       AND s.expires_at > now()
     LIMIT 1;
$$;
GRANT EXECUTE ON FUNCTION resolve_pilgrim_session(text) TO hajjcc_app;

CREATE TABLE pilgrim_guides (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    camp_id    uuid        REFERENCES camps(id) ON DELETE CASCADE,
    category   text        NOT NULL CHECK (category IN ('schedule', 'emergency', 'amenities', 'directions', 'general')),
    locale     text        NOT NULL DEFAULT 'ar',
    title      text        NOT NULL,
    body       text        NOT NULL,
    sort_order int         NOT NULL DEFAULT 0,
    active     boolean     NOT NULL DEFAULT true,
    created_by uuid        NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX pilgrim_guides_lookup_idx ON pilgrim_guides (tenant_id, active, camp_id, locale, sort_order);
SELECT app_enable_tenant_rls('pilgrim_guides');
GRANT SELECT, INSERT, UPDATE, DELETE ON pilgrim_guides TO hajjcc_app;

CREATE TABLE pilgrim_requests (
    id              uuid        PRIMARY KEY,
    tenant_id       uuid        NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_id      uuid        NOT NULL REFERENCES pilgrim_sessions(id) ON DELETE CASCADE,
    sector_id       uuid,
    region_id       uuid,
    camp_id         uuid,
    tent_id         uuid        NOT NULL,
    place_code      text        NOT NULL,
    category        text        NOT NULL CHECK (category IN ('water', 'blanket', 'cleaning', 'medical', 'accessibility', 'maintenance', 'other')),
    note            text        NOT NULL DEFAULT '',
    status          text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'fulfilled', 'cancelled')),
    handled_by      uuid        REFERENCES users(id),
    resolution_note text        NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    resolved_at     timestamptz
);

CREATE INDEX pilgrim_requests_tenant_status_idx ON pilgrim_requests (tenant_id, status, created_at DESC);
CREATE INDEX pilgrim_requests_session_idx ON pilgrim_requests (session_id, created_at DESC);
SELECT app_enable_tenant_rls('pilgrim_requests');
GRANT SELECT, INSERT, UPDATE ON pilgrim_requests TO hajjcc_app;
