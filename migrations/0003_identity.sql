-- Identity & Access: users, sessions, tenant-defined roles and their
-- assignments. Every table is tenant-owned.
--
-- Child tables reference their parents through (tenant_id, id). Row-level
-- security hides other tenants' rows from queries, but foreign-key checks
-- bypass it; the composite keys make a cross-tenant reference impossible even
-- for buggy code.

-- A user belongs to exactly one tenant and signs in with an e-mail address or
-- a phone number, each unique within the tenant. Users are disabled, never
-- deleted: tasks, audit entries and history keep pointing at them.
CREATE TABLE users (
    id                   uuid        PRIMARY KEY,
    tenant_id            uuid        NOT NULL REFERENCES tenants (id),
    email                text,
    phone                text,
    full_name            text        NOT NULL,
    status               text        NOT NULL,
    password_hash        text        NOT NULL,
    must_change_password boolean     NOT NULL,
    failed_login_count   integer     NOT NULL DEFAULT 0,
    locked_until         timestamptz,
    -- Bumped whenever the user's roles, their permissions or the user's scope
    -- change. Access tokens carry it; a token with an old value is refused.
    scope_version        bigint      NOT NULL DEFAULT 1,
    password_changed_at  timestamptz,
    last_login_at        timestamptz,
    created_at           timestamptz NOT NULL,
    updated_at           timestamptz NOT NULL,

    CONSTRAINT users_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT users_status_check CHECK (status IN ('invited', 'active', 'disabled')),
    CONSTRAINT users_identifier_check CHECK (email IS NOT NULL OR phone IS NOT NULL),
    CONSTRAINT users_email_check CHECK (email = lower(email) AND email LIKE '%_@_%'),
    CONSTRAINT users_phone_check CHECK (phone ~ '^\+[1-9][0-9]{6,14}$'),
    CONSTRAINT users_failed_login_count_check CHECK (failed_login_count >= 0)
);

CREATE UNIQUE INDEX users_tenant_email_key ON users (tenant_id, email) WHERE email IS NOT NULL;
CREATE UNIQUE INDEX users_tenant_phone_key ON users (tenant_id, phone) WHERE phone IS NOT NULL;

SELECT app_enable_tenant_rls('users');
GRANT SELECT, INSERT, UPDATE ON users TO hajjcc_app;

-- Roles are the tenant's data: the code knows permissions and levels, never
-- role names. Levels grow downwards (0 is the most senior).
CREATE TABLE roles (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id),
    name        text        NOT NULL,
    description text        NOT NULL,
    level       integer     NOT NULL,
    scope_type  text        NOT NULL,
    -- The administrator role: grants every permission, including those
    -- added by later releases, so a tenant can never lock itself out of a
    -- new feature.
    full_access boolean     NOT NULL,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,

    CONSTRAINT roles_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT roles_level_check CHECK (level BETWEEN 0 AND 999),
    CONSTRAINT roles_scope_type_check CHECK (scope_type IN ('company', 'sector', 'region', 'camp', 'contractor')),
    CONSTRAINT roles_full_access_check CHECK (
        (full_access AND level = 0 AND scope_type = 'company') OR (NOT full_access AND level > 0))
);

CREATE UNIQUE INDEX roles_tenant_name_key ON roles (tenant_id, lower(name));
CREATE UNIQUE INDEX roles_tenant_full_access_key ON roles (tenant_id) WHERE full_access;

SELECT app_enable_tenant_rls('roles');
GRANT SELECT, INSERT, UPDATE, DELETE ON roles TO hajjcc_app;

CREATE TABLE role_permissions (
    tenant_id  uuid NOT NULL,
    role_id    uuid NOT NULL,
    permission text NOT NULL,

    PRIMARY KEY (role_id, permission),
    CONSTRAINT role_permissions_role_fkey FOREIGN KEY (tenant_id, role_id)
        REFERENCES roles (tenant_id, id) ON DELETE CASCADE
);

SELECT app_enable_tenant_rls('role_permissions');
GRANT SELECT, INSERT, DELETE ON role_permissions TO hajjcc_app;

-- Who holds which role, and where. scope_id names the node of the
-- organization tree the role applies to; NULL means the whole company.
CREATE TABLE role_assignments (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    role_id    uuid        NOT NULL,
    scope_id   uuid,
    created_at timestamptz NOT NULL,
    created_by uuid,

    CONSTRAINT role_assignments_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id),
    -- No cascade: a role that is still assigned cannot be deleted.
    CONSTRAINT role_assignments_role_fkey FOREIGN KEY (tenant_id, role_id)
        REFERENCES roles (tenant_id, id),
    CONSTRAINT role_assignments_key UNIQUE NULLS NOT DISTINCT (user_id, role_id, scope_id)
);

CREATE INDEX role_assignments_role_idx ON role_assignments (role_id);

SELECT app_enable_tenant_rls('role_assignments');
GRANT SELECT, INSERT, DELETE ON role_assignments TO hajjcc_app;

-- One row per signed-in device. Only hashes of refresh tokens are stored: a
-- copy of this table does not let anyone sign in.
CREATE TABLE sessions (
    id                uuid        PRIMARY KEY,
    tenant_id         uuid        NOT NULL,
    user_id           uuid        NOT NULL,
    refresh_hash      bytea       NOT NULL,
    -- The token that was current before the last rotation. Presenting it
    -- again is either a retry after a lost response or a stolen token.
    prev_refresh_hash bytea,
    rotated_at        timestamptz,
    remember          boolean     NOT NULL,
    device_name       text        NOT NULL,
    user_agent        text        NOT NULL,
    ip                text        NOT NULL,
    created_at        timestamptz NOT NULL,
    last_used_at      timestamptz NOT NULL,
    expires_at        timestamptz NOT NULL,
    revoked_at        timestamptz,
    revoke_reason     text,

    CONSTRAINT sessions_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT sessions_revoked_check CHECK ((revoked_at IS NULL) = (revoke_reason IS NULL))
);

CREATE INDEX sessions_user_idx ON sessions (user_id);

SELECT app_enable_tenant_rls('sessions');
GRANT SELECT, INSERT, UPDATE, DELETE ON sessions TO hajjcc_app;

-- Single-use, short-lived password reset tokens, stored hashed.
CREATE TABLE password_resets (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    token_hash bytea       NOT NULL,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,

    CONSTRAINT password_resets_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id)
);

CREATE UNIQUE INDEX password_resets_token_hash_key ON password_resets (token_hash);
CREATE INDEX password_resets_user_idx ON password_resets (user_id);

SELECT app_enable_tenant_rls('password_resets');
GRANT SELECT, INSERT, UPDATE, DELETE ON password_resets TO hajjcc_app;
