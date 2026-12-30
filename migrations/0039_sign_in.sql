-- Signing in with the account of the company (OpenID Connect), and room to
-- count how often a password reset was asked for.

-- One identity provider per company.
CREATE TABLE sso_settings (
    tenant_id     uuid        PRIMARY KEY REFERENCES tenants (id),
    provider      text        NOT NULL CHECK (provider IN ('microsoft', 'google', 'oidc')),
    issuer        text        NOT NULL CHECK (issuer <> ''),
    client_id     text        NOT NULL CHECK (client_id <> ''),
    -- Encrypted by the API; the key is not in the database.
    client_secret bytea       NOT NULL,
    -- Only addresses of these domains may sign in this way.
    domains       text[]      NOT NULL CHECK (cardinality(domains) > 0),
    enabled       boolean     NOT NULL,
    updated_by    uuid        NOT NULL,
    updated_at    timestamptz NOT NULL,

    CONSTRAINT sso_settings_user_fkey FOREIGN KEY (tenant_id, updated_by) REFERENCES users (tenant_id, id)
);

SELECT app_enable_tenant_rls('sso_settings');
GRANT SELECT, INSERT, UPDATE ON sso_settings TO hajjcc_app;

-- Which account at the provider belongs to which user. The first sign-in
-- finds the user by e-mail address; from then on only the subject counts,
-- because an address can be given to somebody else.
CREATE TABLE sso_identities (
    tenant_id  uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    issuer     text        NOT NULL,
    subject    text        NOT NULL,
    created_at timestamptz NOT NULL,

    PRIMARY KEY (tenant_id, issuer, subject),
    CONSTRAINT sso_identities_user_key UNIQUE (tenant_id, user_id, issuer),
    CONSTRAINT sso_identities_user_fkey FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id)
);

SELECT app_enable_tenant_rls('sso_identities');
GRANT SELECT, INSERT, DELETE ON sso_identities TO hajjcc_app;

-- Sign-ins that are on their way to the provider and back.
CREATE TABLE sso_flows (
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    -- Hash of the secret that only the browser which started it holds.
    token_hash bytea       PRIMARY KEY,
    issuer     text        NOT NULL,
    state      text        NOT NULL,
    nonce      text        NOT NULL,
    verifier   text        NOT NULL,
    remember   boolean     NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX sso_flows_expiry_idx ON sso_flows (tenant_id, expires_at);

SELECT app_enable_tenant_rls('sso_flows');
GRANT SELECT, INSERT, DELETE ON sso_flows TO hajjcc_app;
