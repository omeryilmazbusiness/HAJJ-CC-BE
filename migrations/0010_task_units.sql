CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- Multi-site task progress: one task (assignee + SLA) covers many places.
-- Each unit is a tent/camp/... that needs its own photo → ready_to_test → STE verify.
-- Task progress_percent = units_done / units_total.

CREATE TABLE task_units (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants (id),
    task_id      uuid        NOT NULL,
    status       text        NOT NULL,
    sector_id    uuid,
    region_id    uuid,
    camp_id      uuid,
    tent_id      uuid,
    started_at   timestamptz,
    submitted_at timestamptz,
    completed_at timestamptz,
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,

    CONSTRAINT task_units_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT task_units_task_fkey FOREIGN KEY (tenant_id, task_id)
        REFERENCES tasks (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT task_units_status_check CHECK (status IN ('open', 'in_progress', 'ready_to_test', 'done', 'cancelled')),
    CONSTRAINT task_units_path_check CHECK (
        (region_id IS NULL OR sector_id IS NOT NULL)
        AND (camp_id IS NULL OR region_id IS NOT NULL)
        AND (tent_id IS NULL OR camp_id IS NOT NULL)),
    CONSTRAINT task_units_sector_fkey FOREIGN KEY (tenant_id, sector_id)
        REFERENCES sectors (tenant_id, id),
    CONSTRAINT task_units_region_fkey FOREIGN KEY (tenant_id, sector_id, region_id)
        REFERENCES regions (tenant_id, sector_id, id),
    CONSTRAINT task_units_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT task_units_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id)
);

-- One work site per task (a tent cannot appear twice on the same task).
CREATE UNIQUE INDEX task_units_task_place_key ON task_units (
    task_id,
    COALESCE(sector_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(region_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(camp_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(tent_id, '00000000-0000-0000-0000-000000000000'::uuid)
);

CREATE INDEX task_units_task_idx ON task_units (tenant_id, task_id, status);
CREATE INDEX task_units_place_idx ON task_units (tenant_id, tent_id) WHERE tent_id IS NOT NULL;

SELECT app_enable_tenant_rls('task_units');
GRANT SELECT, INSERT, UPDATE ON task_units TO hajjcc_app;

ALTER TABLE tasks
    ADD COLUMN units_total integer NOT NULL DEFAULT 0,
    ADD COLUMN units_done  integer NOT NULL DEFAULT 0;

ALTER TABLE tasks ADD CONSTRAINT tasks_units_check CHECK (units_done >= 0 AND units_total >= units_done);

-- Backfill: every existing task becomes a one-unit task on its own place.
INSERT INTO task_units (
    id, tenant_id, task_id, status,
    sector_id, region_id, camp_id, tent_id,
    started_at, submitted_at, completed_at, created_at, updated_at
)
SELECT
    gen_random_uuid(), t.tenant_id, t.id,
    CASE
        WHEN t.status = 'ready_to_test' THEN 'ready_to_test'
        WHEN t.status = 'done' THEN 'done'
        WHEN t.status = 'cancelled' THEN 'cancelled'
        WHEN t.status = 'in_progress' THEN 'in_progress'
        ELSE 'open'
    END,
    t.sector_id, t.region_id, t.camp_id, t.tent_id,
    t.started_at,
    CASE WHEN t.status IN ('ready_to_test', 'done') THEN COALESCE(t.updated_at, t.created_at) END,
    t.completed_at, t.created_at, t.updated_at
FROM tasks t;

UPDATE tasks SET
    units_total = 1,
    units_done = CASE WHEN status = 'done' THEN 1 ELSE 0 END;

ALTER TABLE task_evidence
    ADD COLUMN unit_id uuid;

UPDATE task_evidence e
SET unit_id = u.id
FROM task_units u
WHERE u.tenant_id = e.tenant_id AND u.task_id = e.task_id;

ALTER TABLE task_evidence
    ALTER COLUMN unit_id SET NOT NULL;

ALTER TABLE task_evidence
    ADD CONSTRAINT task_evidence_unit_fkey
        FOREIGN KEY (tenant_id, unit_id) REFERENCES task_units (tenant_id, id) ON DELETE CASCADE;

CREATE INDEX task_evidence_unit_idx ON task_evidence (tenant_id, unit_id, created_at);
