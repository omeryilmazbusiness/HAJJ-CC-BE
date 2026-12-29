-- Ready issues: what can go wrong with each kind of thing in a tent. The GPM
-- enters them; whoever scans a sticker picks one instead of writing.

CREATE TABLE qms_ready_issues (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    -- What a person calls the thing, finer than site_assets.kind: a toilet, a
    -- shower and a basin are all restroom fixtures but fail in different ways.
    item       text        NOT NULL,
    name       text        NOT NULL,
    name_ar    text        NOT NULL,
    icon       text        NOT NULL,
    severity   text        NOT NULL,
    created_by uuid        NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT qms_ready_issues_severity_check CHECK (severity IN ('low', 'normal', 'high', 'critical')),
    CONSTRAINT qms_ready_issues_name_check CHECK (name <> '' AND name_ar <> ''),
    CONSTRAINT qms_ready_issues_created_by_fkey
        FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id)
);

CREATE UNIQUE INDEX qms_ready_issues_name_key ON qms_ready_issues (tenant_id, item, lower(name));

SELECT app_enable_tenant_rls('qms_ready_issues');
GRANT SELECT, INSERT, UPDATE, DELETE ON qms_ready_issues TO hajjcc_app;
