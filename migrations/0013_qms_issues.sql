-- M7 QMS Issues: field-reported quality issues (photo + place).
-- QMS report and Issue are the same entity. Recipients are the camp manager
-- and the region supervisor for the place.

CREATE TABLE qms_issues (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id),

    title       text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    status      text        NOT NULL,
    severity    text        NOT NULL,

    sector_id   uuid,
    region_id   uuid,
    camp_id     uuid,
    tent_id     uuid,
    asset_id    uuid,
    place_code  text        NOT NULL DEFAULT '',

    reported_by uuid        NOT NULL,
    task_id     uuid, -- optional link when promoted to a work task later

    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    acknowledged_at  timestamptz,
    resolved_at      timestamptz,
    closed_at        timestamptz,

    CONSTRAINT qms_issues_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT qms_issues_title_check CHECK (char_length(btrim(title)) BETWEEN 1 AND 200),
    CONSTRAINT qms_issues_status_check CHECK (status IN (
        'open', 'acknowledged', 'in_progress', 'resolved', 'closed', 'rejected')),
    CONSTRAINT qms_issues_severity_check CHECK (severity IN (
        'low', 'normal', 'high', 'critical')),
    CONSTRAINT qms_issues_path_check CHECK (
        (region_id IS NULL OR sector_id IS NOT NULL)
        AND (camp_id IS NULL OR region_id IS NOT NULL)
        AND (tent_id IS NULL OR camp_id IS NOT NULL)
        AND (camp_id IS NOT NULL OR region_id IS NOT NULL)),
    CONSTRAINT qms_issues_sector_fkey FOREIGN KEY (tenant_id, sector_id)
        REFERENCES sectors (tenant_id, id),
    CONSTRAINT qms_issues_region_fkey FOREIGN KEY (tenant_id, sector_id, region_id)
        REFERENCES regions (tenant_id, sector_id, id),
    CONSTRAINT qms_issues_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT qms_issues_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id),
    CONSTRAINT qms_issues_reported_by_fkey FOREIGN KEY (tenant_id, reported_by)
        REFERENCES users (tenant_id, id)
);

CREATE INDEX qms_issues_place_idx ON qms_issues (tenant_id, sector_id, region_id, camp_id, tent_id);
CREATE INDEX qms_issues_status_idx ON qms_issues (tenant_id, status, created_at DESC);
CREATE INDEX qms_issues_reporter_idx ON qms_issues (tenant_id, reported_by, created_at DESC);

SELECT app_enable_tenant_rls('qms_issues');
GRANT SELECT, INSERT, UPDATE, DELETE ON qms_issues TO hajjcc_app;

CREATE TABLE qms_issue_attachments (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL,
    issue_id     uuid        NOT NULL,
    object_key   text        NOT NULL,
    content_type text        NOT NULL DEFAULT '',
    uploaded_by  uuid        NOT NULL,
    created_at   timestamptz NOT NULL,

    CONSTRAINT qms_issue_attachments_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT qms_issue_attachments_key_check CHECK (char_length(btrim(object_key)) BETWEEN 1 AND 512)
);

CREATE INDEX qms_issue_attachments_issue_idx ON qms_issue_attachments (issue_id);

SELECT app_enable_tenant_rls('qms_issue_attachments');
GRANT SELECT, INSERT, UPDATE, DELETE ON qms_issue_attachments TO hajjcc_app;

CREATE TABLE qms_issue_recipients (
    issue_id   uuid        NOT NULL,
    tenant_id  uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    kind       text        NOT NULL,
    created_at timestamptz NOT NULL,

    PRIMARY KEY (issue_id, user_id, kind),
    CONSTRAINT qms_issue_recipients_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT qms_issue_recipients_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT qms_issue_recipients_kind_check CHECK (kind IN ('manager', 'region_supervisor'))
);

CREATE INDEX qms_issue_recipients_user_idx ON qms_issue_recipients (tenant_id, user_id);

SELECT app_enable_tenant_rls('qms_issue_recipients');
GRANT SELECT, INSERT, UPDATE, DELETE ON qms_issue_recipients TO hajjcc_app;
