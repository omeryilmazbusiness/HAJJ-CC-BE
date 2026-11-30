-- Tenancy: one row per customer company. This is a control-plane table, not a
-- tenant-owned one: it is read before any tenant is bound to a transaction,
-- so it carries no row-level security.

CREATE TABLE tenants (
    id             uuid        PRIMARY KEY,
    slug           text        NOT NULL,
    name           text        NOT NULL,
    status         text        NOT NULL,
    default_locale text        NOT NULL,
    timezone       text        NOT NULL,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,

    CONSTRAINT tenants_status_check CHECK (status IN ('active', 'suspended', 'archived')),
    -- The slug is a DNS label: it becomes the tenant's subdomain.
    CONSTRAINT tenants_slug_check CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$')
);

-- Archived tenants keep their slug, so a former customer's subdomain can
-- never be claimed by someone else.
CREATE UNIQUE INDEX tenants_slug_key ON tenants (slug);

-- No DELETE: tenants are archived, never removed.
GRANT SELECT, INSERT, UPDATE ON tenants TO hajjcc_app;
