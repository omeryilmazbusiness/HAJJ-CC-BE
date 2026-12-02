-- 0019_announcements.sql
-- M10: Announcements with scope/direct targeting and read-acknowledgement tracking.

CREATE TABLE announcements (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    title        text        NOT NULL,
    body         text        NOT NULL,
    priority     text        NOT NULL DEFAULT 'normal'
                             CHECK (priority IN ('normal', 'urgent')),
    status       text        NOT NULL DEFAULT 'draft'
                             CHECK (status IN ('draft', 'published', 'archived')),
    scope_kind   text        NOT NULL
                             CHECK (scope_kind IN ('company', 'sector', 'region', 'camp', 'direct')),
    sector_id    uuid        REFERENCES sectors(id) ON DELETE SET NULL,
    region_id    uuid        REFERENCES regions(id) ON DELETE SET NULL,
    camp_id      uuid        REFERENCES camps(id) ON DELETE SET NULL,
    created_by   uuid        NOT NULL REFERENCES users(id),
    published_at timestamptz,
    archived_at  timestamptz,
    expires_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX announcements_tenant_status_idx
    ON announcements (tenant_id, status, published_at DESC, id DESC);
CREATE INDEX announcements_tenant_created_idx
    ON announcements (tenant_id, created_at DESC, id DESC);

SELECT app_enable_tenant_rls('announcements');
GRANT SELECT, INSERT, UPDATE, DELETE ON announcements TO hajjcc_app;

CREATE TABLE announcement_recipients (
    tenant_id       uuid        NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    announcement_id uuid        NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    acknowledged_at timestamptz,
    PRIMARY KEY (announcement_id, user_id)
);

CREATE INDEX announcement_recipients_user_idx
    ON announcement_recipients (tenant_id, user_id, announcement_id);
CREATE INDEX announcement_recipients_ack_idx
    ON announcement_recipients (announcement_id, acknowledged_at);

SELECT app_enable_tenant_rls('announcement_recipients');
GRANT SELECT, INSERT, UPDATE, DELETE ON announcement_recipients TO hajjcc_app;
