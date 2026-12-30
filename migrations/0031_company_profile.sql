-- What a company says about itself, and how fast it wants its issues solved.
-- The name stands with the tenant.

CREATE TABLE company_profiles (
    tenant_id       uuid        PRIMARY KEY REFERENCES tenants (id),
    name_ar         text        NOT NULL DEFAULT '' CHECK (char_length(name_ar) <= 120),
    registration_no text        NOT NULL DEFAULT '' CHECK (registration_no ~ '^([0-9]{10})?$'),
    vat_no          text        NOT NULL DEFAULT '' CHECK (vat_no ~ '^(3[0-9]{13}3)?$'),
    city            text        NOT NULL DEFAULT '' CHECK (char_length(city) <= 120),
    phone_country   text        NOT NULL DEFAULT 'SA' CHECK (phone_country ~ '^[A-Z]{2}$'),
    phone           text        NOT NULL DEFAULT '' CHECK (phone ~ '^[0-9 ]{0,20}$'),
    -- A small picture as a data URL, so that it needs no signed link.
    logo            text        NOT NULL DEFAULT '' CHECK (char_length(logo) <= 400000),
    -- Hours in which an issue has to be solved, by its severity.
    critical_hours  integer     NOT NULL DEFAULT 24 CHECK (critical_hours BETWEEN 1 AND 720),
    high_hours      integer     NOT NULL DEFAULT 48 CHECK (high_hours BETWEEN 1 AND 720),
    medium_hours    integer     NOT NULL DEFAULT 72 CHECK (medium_hours BETWEEN 1 AND 720),
    low_hours       integer     NOT NULL DEFAULT 72 CHECK (low_hours BETWEEN 1 AND 720),
    -- Share of that time in percent after which a warning is due.
    warn_percent    integer     NOT NULL DEFAULT 75 CHECK (warn_percent BETWEEN 1 AND 99),
    updated_by      uuid        NOT NULL,
    updated_at      timestamptz NOT NULL,

    CONSTRAINT company_profiles_user_fkey FOREIGN KEY (tenant_id, updated_by) REFERENCES users (tenant_id, id)
);

SELECT app_enable_tenant_rls('company_profiles');
GRANT SELECT, INSERT, UPDATE ON company_profiles TO hajjcc_app;
