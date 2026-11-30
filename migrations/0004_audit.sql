-- Audit log: who did what to which record, and when. Append-only for the
-- API: its role may insert and read, and is granted neither UPDATE nor
-- DELETE. Retention, when a policy exists, is a job for the schema owner.

CREATE TABLE audit_log (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id),
    occurred_at timestamptz NOT NULL,
    actor_type  text        NOT NULL,
    -- Not a foreign key: the log must outlive whatever it refers to.
    actor_id    uuid,
    action      text        NOT NULL,
    entity_type text        NOT NULL,
    entity_id   uuid,
    before      jsonb,
    after       jsonb,
    details     jsonb,
    request_id  text        NOT NULL,
    ip          text        NOT NULL,
    user_agent  text        NOT NULL,

    CONSTRAINT audit_log_actor_type_check CHECK (actor_type IN ('user', 'platform', 'system')),
    CONSTRAINT audit_log_actor_check CHECK ((actor_type = 'user') = (actor_id IS NOT NULL))
);

-- ids are UUIDv7, so (tenant_id, id) is also "oldest first" for a tenant.
CREATE INDEX audit_log_tenant_idx ON audit_log (tenant_id, id);
CREATE INDEX audit_log_entity_idx ON audit_log (tenant_id, entity_type, entity_id);
CREATE INDEX audit_log_actor_idx ON audit_log (tenant_id, actor_id) WHERE actor_id IS NOT NULL;

SELECT app_enable_tenant_rls('audit_log');
GRANT SELECT, INSERT ON audit_log TO hajjcc_app;
