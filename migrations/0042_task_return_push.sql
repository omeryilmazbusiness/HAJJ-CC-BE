-- Work that was sent in can go back with a word why, and phones can be told
-- what has happened.

ALTER TABLE task_units
    ADD COLUMN return_note text NOT NULL DEFAULT '' CHECK (char_length(return_note) <= 1000),
    -- What was sent in before this moment does not count as proof any more.
    ADD COLUMN returned_at timestamptz;

-- How many places of a task wait to be checked, kept like the other numbers.
ALTER TABLE tasks ADD COLUMN units_ready integer NOT NULL DEFAULT 0 CHECK (units_ready >= 0);
ALTER TABLE tasks NO FORCE ROW LEVEL SECURITY;
ALTER TABLE task_units NO FORCE ROW LEVEL SECURITY;
UPDATE tasks t SET units_ready = n.ready
  FROM (SELECT tenant_id, task_id, count(*) AS ready FROM task_units WHERE status = 'ready_to_test' GROUP BY 1, 2) n
 WHERE n.tenant_id = t.tenant_id AND n.task_id = t.id;
ALTER TABLE tasks FORCE ROW LEVEL SECURITY;
ALTER TABLE task_units FORCE ROW LEVEL SECURITY;

ALTER TABLE task_log DROP CONSTRAINT task_log_action_check;
ALTER TABLE task_log
    ADD CONSTRAINT task_log_action_check CHECK (action IN (
        'created', 'assigned', 'changed', 'started', 'blocked', 'submitted', 'verified', 'returned', 'completed',
        'cancelled', 'commented'));

-- A phone with the app on it. It hears of news as long as the session that it
-- was named in lasts.
CREATE TABLE push_devices (
    -- Made by the app when it is installed.
    id         uuid        NOT NULL,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    user_id    uuid        NOT NULL,
    session_id uuid        NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    -- Where the browser maker takes messages for it, and the keys that only the
    -- phone can read them with (RFC 8291).
    endpoint   text        NOT NULL CHECK (char_length(endpoint) BETWEEN 1 AND 2048),
    p256dh     bytea       NOT NULL CHECK (octet_length(p256dh) = 65),
    auth       bytea       NOT NULL CHECK (octet_length(auth) = 16),
    -- The language of the phone, such as "tr" or "ar-SA".
    language   text        NOT NULL CHECK (char_length(language) BETWEEN 2 AND 35),
    updated_at timestamptz NOT NULL,

    PRIMARY KEY (tenant_id, id),
    CONSTRAINT push_devices_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES users (tenant_id, id)
);
CREATE UNIQUE INDEX push_devices_endpoint_idx ON push_devices (tenant_id, endpoint);
CREATE INDEX push_devices_user_idx ON push_devices (tenant_id, user_id);
SELECT app_enable_tenant_rls('push_devices');
GRANT SELECT, INSERT, UPDATE, DELETE ON push_devices TO hajjcc_app;

-- What is still to be delivered. A row goes once it was handed over.
CREATE TABLE push_messages (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    device_id  uuid        NOT NULL,
    title      text        NOT NULL,
    body       text        NOT NULL,
    -- What to open: issue, task or announcement.
    kind       text        NOT NULL,
    subject_id uuid        NOT NULL,
    urgent     boolean     NOT NULL,
    attempts   integer     NOT NULL DEFAULT 0,
    next_at    timestamptz NOT NULL,
    created_at timestamptz NOT NULL,

    CONSTRAINT push_messages_device_fkey FOREIGN KEY (tenant_id, device_id)
        REFERENCES push_devices (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX push_messages_due_idx ON push_messages (tenant_id, next_at);
CREATE INDEX push_messages_device_idx ON push_messages (tenant_id, device_id);
SELECT app_enable_tenant_rls('push_messages');
GRANT SELECT, INSERT, UPDATE, DELETE ON push_messages TO hajjcc_app;
