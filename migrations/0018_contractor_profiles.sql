-- M9 Contractor Profiles: full profile, contracts, compliance documents,
-- and portal member bindings. All tables are tenant-owned with forced RLS.

CREATE TABLE contractor_profiles (
    tenant_id       uuid        NOT NULL REFERENCES tenants (id),
    contractor_id   uuid        NOT NULL,
    legal_name      text        NOT NULL DEFAULT '',
    registration_no text        NOT NULL DEFAULT '',
    tax_id          text        NOT NULL DEFAULT '',
    contact_name    text        NOT NULL DEFAULT '',
    contact_email   text        NOT NULL DEFAULT '',
    contact_phone   text        NOT NULL DEFAULT '',
    address         text        NOT NULL DEFAULT '',
    notes           text        NOT NULL DEFAULT '',
    updated_at      timestamptz NOT NULL,

    PRIMARY KEY (tenant_id, contractor_id),
    CONSTRAINT contractor_profiles_contractor_fkey FOREIGN KEY (tenant_id, contractor_id)
        REFERENCES contractors (tenant_id, id) ON DELETE CASCADE
);

SELECT app_enable_tenant_rls('contractor_profiles');
GRANT SELECT, INSERT, UPDATE, DELETE ON contractor_profiles TO hajjcc_app;

CREATE TABLE contractor_contracts (
    id            uuid        PRIMARY KEY,
    tenant_id     uuid        NOT NULL REFERENCES tenants (id),
    contractor_id uuid        NOT NULL,
    season_id     uuid,
    contract_no   text        NOT NULL,
    title         text        NOT NULL,
    status        text        NOT NULL,
    starts_on     date        NOT NULL,
    ends_on       date        NOT NULL,
    value_amount  bigint      NOT NULL DEFAULT 0,
    currency      text        NOT NULL DEFAULT 'SAR',
    scope_summary text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,

    CONSTRAINT contractor_contracts_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT contractor_contracts_contractor_fkey FOREIGN KEY (tenant_id, contractor_id)
        REFERENCES contractors (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT contractor_contracts_season_fkey FOREIGN KEY (tenant_id, season_id)
        REFERENCES seasons (tenant_id, id) ON DELETE RESTRICT,
    CONSTRAINT contractor_contracts_status_check CHECK (status IN ('draft', 'active', 'expired', 'terminated')),
    CONSTRAINT contractor_contracts_dates_check CHECK (ends_on >= starts_on),
    CONSTRAINT contractor_contracts_value_check CHECK (value_amount >= 0)
);

CREATE UNIQUE INDEX contractor_contracts_no_key
    ON contractor_contracts (tenant_id, contractor_id, lower(contract_no));
CREATE INDEX contractor_contracts_contractor_idx
    ON contractor_contracts (tenant_id, contractor_id, starts_on DESC);

SELECT app_enable_tenant_rls('contractor_contracts');
GRANT SELECT, INSERT, UPDATE, DELETE ON contractor_contracts TO hajjcc_app;

CREATE TABLE contractor_documents (
    id            uuid        PRIMARY KEY,
    tenant_id     uuid        NOT NULL REFERENCES tenants (id),
    contractor_id uuid        NOT NULL,
    kind          text        NOT NULL,
    title         text        NOT NULL,
    object_key    text        NOT NULL,
    content_type  text        NOT NULL DEFAULT '',
    expires_on    date,
    uploaded_by   uuid        NOT NULL,
    created_at    timestamptz NOT NULL,

    CONSTRAINT contractor_documents_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT contractor_documents_contractor_fkey FOREIGN KEY (tenant_id, contractor_id)
        REFERENCES contractors (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT contractor_documents_uploader_fkey FOREIGN KEY (tenant_id, uploaded_by)
        REFERENCES users (tenant_id, id) ON DELETE RESTRICT,
    CONSTRAINT contractor_documents_kind_check CHECK (kind IN (
        'commercial_registration', 'insurance', 'license', 'contract_pdf', 'safety_cert', 'other'))
);

CREATE INDEX contractor_documents_contractor_idx
    ON contractor_documents (tenant_id, contractor_id, created_at DESC);

SELECT app_enable_tenant_rls('contractor_documents');
GRANT SELECT, INSERT, UPDATE, DELETE ON contractor_documents TO hajjcc_app;

-- Binds a portal user (e.g. Contractor Admin) to one or more contractors.
CREATE TABLE contractor_members (
    tenant_id     uuid        NOT NULL REFERENCES tenants (id),
    contractor_id uuid        NOT NULL,
    user_id       uuid        NOT NULL,
    created_at    timestamptz NOT NULL,

    PRIMARY KEY (tenant_id, contractor_id, user_id),
    CONSTRAINT contractor_members_contractor_fkey FOREIGN KEY (tenant_id, contractor_id)
        REFERENCES contractors (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT contractor_members_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX contractor_members_user_idx ON contractor_members (tenant_id, user_id);

SELECT app_enable_tenant_rls('contractor_members');
GRANT SELECT, INSERT, UPDATE, DELETE ON contractor_members TO hajjcc_app;
