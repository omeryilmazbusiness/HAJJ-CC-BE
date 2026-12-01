-- M5 operational programs on the work engine: Cahiziye, Imtithal, Quality & Quantity.
--
-- One task table, three program policies. Batches group imported or spawned
-- work; evidence holds photo/object references until Media (M6) owns storage.

CREATE TABLE work_batches (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id),
    program     text        NOT NULL,
    name        text        NOT NULL,
    season_id   uuid,
    source      text        NOT NULL,
    item_count  integer     NOT NULL,
    created_by  uuid        NOT NULL,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,

    CONSTRAINT work_batches_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT work_batches_program_check CHECK (program IN ('cahiziye', 'imtithal', 'quality_quantity')),
    CONSTRAINT work_batches_source_check CHECK (source IN ('excel', 'checklist', 'manual')),
    CONSTRAINT work_batches_name_check CHECK (char_length(btrim(name)) BETWEEN 1 AND 120),
    CONSTRAINT work_batches_item_count_check CHECK (item_count >= 0),
    CONSTRAINT work_batches_season_fkey FOREIGN KEY (tenant_id, season_id)
        REFERENCES seasons (tenant_id, id),
    CONSTRAINT work_batches_created_by_fkey FOREIGN KEY (tenant_id, created_by)
        REFERENCES users (tenant_id, id)
);

CREATE INDEX work_batches_program_idx ON work_batches (tenant_id, program, created_at DESC);

SELECT app_enable_tenant_rls('work_batches');
GRANT SELECT, INSERT, UPDATE ON work_batches TO hajjcc_app;

ALTER TABLE tasks
    ADD COLUMN program       text NOT NULL DEFAULT 'quality_quantity',
    ADD COLUMN batch_id      uuid,
    ADD COLUMN external_code text NOT NULL DEFAULT '';

ALTER TABLE tasks DROP CONSTRAINT tasks_status_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_status_check
    CHECK (status IN ('open', 'in_progress', 'ready_to_test', 'done', 'cancelled'));

ALTER TABLE tasks ADD CONSTRAINT tasks_program_check
    CHECK (program IN ('cahiziye', 'imtithal', 'quality_quantity'));

ALTER TABLE tasks ADD CONSTRAINT tasks_external_code_check
    CHECK (char_length(external_code) <= 80);

ALTER TABLE tasks ADD CONSTRAINT tasks_batch_fkey
    FOREIGN KEY (tenant_id, batch_id) REFERENCES work_batches (tenant_id, id);

CREATE INDEX tasks_program_idx ON tasks (tenant_id, program, status);
CREATE INDEX tasks_batch_idx ON tasks (tenant_id, batch_id) WHERE batch_id IS NOT NULL;

DROP INDEX IF EXISTS tasks_sla_poll_idx;
CREATE INDEX tasks_sla_poll_idx ON tasks (tenant_id, status, warn_at, breach_at)
    WHERE status IN ('open', 'in_progress', 'ready_to_test');

CREATE TABLE task_evidence (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants (id),
    task_id      uuid        NOT NULL,
    kind         text        NOT NULL,
    object_key   text        NOT NULL,
    content_type text        NOT NULL DEFAULT '',
    uploaded_by  uuid        NOT NULL,
    created_at   timestamptz NOT NULL,

    CONSTRAINT task_evidence_tenant_id_id_key UNIQUE (tenant_id, id),
    CONSTRAINT task_evidence_kind_check CHECK (kind IN ('photo', 'document')),
    CONSTRAINT task_evidence_object_key_check CHECK (char_length(btrim(object_key)) BETWEEN 1 AND 512),
    CONSTRAINT task_evidence_content_type_check CHECK (char_length(content_type) <= 120),
    CONSTRAINT task_evidence_task_fkey FOREIGN KEY (tenant_id, task_id)
        REFERENCES tasks (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT task_evidence_uploaded_by_fkey FOREIGN KEY (tenant_id, uploaded_by)
        REFERENCES users (tenant_id, id)
);

CREATE INDEX task_evidence_task_idx ON task_evidence (tenant_id, task_id, created_at);

SELECT app_enable_tenant_rls('task_evidence');
GRANT SELECT, INSERT, DELETE ON task_evidence TO hajjcc_app;
