-- What the task board shows beside the tasks: a short number, work that cannot
-- go on and why, and a log of every step together with the comments.

-- A short number that people can say on the phone, counted per company.
ALTER TABLE tasks ADD COLUMN number bigint;
UPDATE tasks t SET number = n.number
FROM (SELECT id, row_number() OVER (PARTITION BY tenant_id ORDER BY created_at, id) AS number FROM tasks) n
WHERE n.id = t.id;
ALTER TABLE tasks
    ALTER COLUMN number SET NOT NULL,
    ADD CONSTRAINT tasks_number_key UNIQUE (tenant_id, number),
    ADD COLUMN units_blocked integer NOT NULL DEFAULT 0 CHECK (units_blocked >= 0);
CREATE INDEX tasks_updated_idx ON tasks (tenant_id, updated_at);

ALTER TABLE task_units DROP CONSTRAINT task_units_status_check;
ALTER TABLE task_units
    ADD COLUMN block_reason text NOT NULL DEFAULT '',
    ADD CONSTRAINT task_units_status_check CHECK (status IN ('open', 'in_progress', 'blocked', 'ready_to_test', 'done', 'cancelled')),
    ADD CONSTRAINT task_units_block_check CHECK ((status = 'blocked') = (block_reason <> '') AND char_length(block_reason) <= 1000);

CREATE TABLE task_log (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    task_id    uuid        NOT NULL,
    -- The place that the step was about; none for the task as a whole.
    unit_id    uuid,
    action     text        NOT NULL,
    actor_id   uuid        NOT NULL,
    -- Whom the task was given to.
    person_id  uuid,
    note       text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,

    CONSTRAINT task_log_task_fkey FOREIGN KEY (tenant_id, task_id)
        REFERENCES tasks (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT task_log_unit_fkey FOREIGN KEY (tenant_id, unit_id)
        REFERENCES task_units (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT task_log_actor_fkey FOREIGN KEY (tenant_id, actor_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT task_log_person_fkey FOREIGN KEY (tenant_id, person_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT task_log_action_check CHECK (action IN (
        'created', 'assigned', 'changed', 'started', 'blocked', 'submitted', 'verified', 'completed', 'cancelled', 'commented')),
    CONSTRAINT task_log_note_check CHECK (char_length(note) <= 1000)
);

CREATE INDEX task_log_task_idx ON task_log (tenant_id, task_id, created_at, id);

SELECT app_enable_tenant_rls('task_log');
-- Append only.
GRANT SELECT, INSERT ON task_log TO hajjcc_app;
