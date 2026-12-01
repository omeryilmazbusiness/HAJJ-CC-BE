-- Work management: SLA profiles, tasks, transactional outbox.
--
-- Tasks hang on a place in the tree (or the company). SLA deadlines and the
-- three worker flags (warn_sent, breached_handled, last_escalation_at) live
-- on the row so an escalation worker can poll without joining elsewhere.
-- Outbox rows are written in the same transaction as the change they describe.

CREATE TABLE sla_profiles (
    id                   uuid        PRIMARY KEY,
    tenant_id            uuid        NOT NULL REFERENCES tenants (id),
    name                 text        NOT NULL,
    warn_after_minutes   integer     NOT NULL,
    breach_after_minutes integer     NOT NULL,
    -- Ordered steps after breach: [{ "after_minutes": 60, "label": "sector_gm" }, ...]
    escalation_ladder    jsonb       NOT NULL DEFAULT '[]'::jsonb,
    created_at           timestamptz NOT NULL,
    updated_at           timestamptz NOT NULL,

    CONSTRAINT sla_profiles_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT sla_profiles_warn_check CHECK (warn_after_minutes > 0),
    CONSTRAINT sla_profiles_breach_check CHECK (breach_after_minutes > warn_after_minutes),
    CONSTRAINT sla_profiles_ladder_check CHECK (jsonb_typeof(escalation_ladder) = 'array')
);

CREATE UNIQUE INDEX sla_profiles_name_key ON sla_profiles (tenant_id, lower(name));

SELECT app_enable_tenant_rls('sla_profiles');
GRANT SELECT, INSERT, UPDATE, DELETE ON sla_profiles TO hajjcc_app;

CREATE TABLE tasks (
    id                  uuid        PRIMARY KEY,
    tenant_id           uuid        NOT NULL REFERENCES tenants (id),
    title               text        NOT NULL,
    description         text        NOT NULL DEFAULT '',
    status              text        NOT NULL,
    priority            text        NOT NULL,

    sector_id           uuid,
    region_id           uuid,
    camp_id             uuid,
    tent_id             uuid,

    assignee_id         uuid,
    created_by          uuid        NOT NULL,
    sla_profile_id      uuid,

    due_at              timestamptz,
    warn_at             timestamptz,
    breach_at           timestamptz,
    warn_sent           boolean     NOT NULL DEFAULT false,
    breached_handled    boolean     NOT NULL DEFAULT false,
    last_escalation_at  timestamptz,
    started_at          timestamptz,
    completed_at        timestamptz,
    created_at          timestamptz NOT NULL,
    updated_at          timestamptz NOT NULL,

    CONSTRAINT tasks_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT tasks_status_check CHECK (status IN ('open', 'in_progress', 'done', 'cancelled')),
    CONSTRAINT tasks_priority_check CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    CONSTRAINT tasks_path_check CHECK (
        (region_id IS NULL OR sector_id IS NOT NULL)
        AND (camp_id IS NULL OR region_id IS NOT NULL)
        AND (tent_id IS NULL OR camp_id IS NOT NULL)),
    CONSTRAINT tasks_title_check CHECK (char_length(btrim(title)) BETWEEN 1 AND 200),
    CONSTRAINT tasks_sector_fkey FOREIGN KEY (tenant_id, sector_id)
        REFERENCES sectors (tenant_id, id),
    CONSTRAINT tasks_region_fkey FOREIGN KEY (tenant_id, sector_id, region_id)
        REFERENCES regions (tenant_id, sector_id, id),
    CONSTRAINT tasks_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT tasks_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id),
    CONSTRAINT tasks_assignee_fkey FOREIGN KEY (tenant_id, assignee_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT tasks_created_by_fkey FOREIGN KEY (tenant_id, created_by)
        REFERENCES users (tenant_id, id),
    CONSTRAINT tasks_sla_profile_fkey FOREIGN KEY (tenant_id, sla_profile_id)
        REFERENCES sla_profiles (tenant_id, id)
);

CREATE INDEX tasks_scope_idx ON tasks (tenant_id, sector_id, region_id, camp_id, tent_id);
CREATE INDEX tasks_assignee_idx ON tasks (tenant_id, assignee_id) WHERE assignee_id IS NOT NULL;
CREATE INDEX tasks_status_idx ON tasks (tenant_id, status);
CREATE INDEX tasks_sla_poll_idx ON tasks (tenant_id, status, warn_at, breach_at)
    WHERE status IN ('open', 'in_progress');

SELECT app_enable_tenant_rls('tasks');
GRANT SELECT, INSERT, UPDATE, DELETE ON tasks TO hajjcc_app;

-- Transactional outbox: the row is committed with the business change; a
-- worker delivers it and marks it processed. Failures retry until success.
CREATE TABLE outbox_events (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants (id),
    event_type   text        NOT NULL,
    payload      jsonb       NOT NULL,
    created_at   timestamptz NOT NULL,
    processed_at timestamptz,

    CONSTRAINT outbox_events_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT outbox_events_type_check CHECK (char_length(event_type) BETWEEN 1 AND 120)
);

CREATE INDEX outbox_events_pending_idx ON outbox_events (created_at)
    WHERE processed_at IS NULL;

SELECT app_enable_tenant_rls('outbox_events');
GRANT SELECT, INSERT, UPDATE ON outbox_events TO hajjcc_app;

-- Client write dedupe: the same Idempotency-Key on the same route within a
-- tenant returns the stored response instead of creating a second record.
CREATE TABLE idempotency_keys (
    tenant_id    uuid        NOT NULL REFERENCES tenants (id),
    key          text        NOT NULL,
    method       text        NOT NULL,
    path         text        NOT NULL,
    status_code  integer     NOT NULL,
    body         jsonb       NOT NULL,
    created_at   timestamptz NOT NULL,

    PRIMARY KEY (tenant_id, key),
    CONSTRAINT idempotency_keys_key_check CHECK (char_length(key) BETWEEN 1 AND 128)
);

SELECT app_enable_tenant_rls('idempotency_keys');
GRANT SELECT, INSERT ON idempotency_keys TO hajjcc_app;
