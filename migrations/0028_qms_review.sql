-- The way of an issue after its report: the camp manager sends the finished
-- work in with a photo, the GPM completes it or sends it back; what cannot be
-- solved is blocked and goes one level up. Every step stays in a log.

-- A short number that people can say on the phone, counted per company.
ALTER TABLE qms_issues ADD COLUMN number bigint;
UPDATE qms_issues i SET number = n.number
FROM (SELECT id, row_number() OVER (PARTITION BY tenant_id ORDER BY created_at, id) AS number FROM qms_issues) n
WHERE n.id = i.id;
ALTER TABLE qms_issues
    ALTER COLUMN number SET NOT NULL,
    ADD CONSTRAINT qms_issues_number_key UNIQUE (tenant_id, number),
    -- Level of the role that a blocked issue waits for; 0 while it is not blocked.
    ADD COLUMN held_by_level integer NOT NULL DEFAULT 0;

ALTER TABLE qms_issues DROP CONSTRAINT qms_issues_status_check;
ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_status_check CHECK (status IN (
        'pending_verification', 'open', 'acknowledged', 'in_progress', 'blocked', 'resolved', 'closed', 'rejected')),
    ADD CONSTRAINT qms_issues_held_check CHECK ((status = 'blocked') = (held_by_level > 0));

-- 0 for the pictures of the report, else the submission that they belong to.
ALTER TABLE qms_issue_attachments ADD COLUMN round integer NOT NULL DEFAULT 0;

ALTER TABLE qms_issue_recipients DROP CONSTRAINT qms_issue_recipients_kind_check;
ALTER TABLE qms_issue_recipients
    ADD CONSTRAINT qms_issue_recipients_kind_check CHECK (kind IN ('manager', 'region_supervisor', 'sector_gm', 'gpm'));

CREATE TABLE qms_issue_log (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL,
    issue_id    uuid        NOT NULL,
    action      text        NOT NULL,
    actor_id    uuid        NOT NULL,
    actor_level integer     NOT NULL,
    round       integer     NOT NULL DEFAULT 0,
    note        text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,

    CONSTRAINT qms_issue_log_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT qms_issue_log_actor_fkey FOREIGN KEY (tenant_id, actor_id)
        REFERENCES users (tenant_id, id),
    CONSTRAINT qms_issue_log_action_check CHECK (action IN (
        'acknowledged', 'started', 'submitted', 'returned', 'approved', 'blocked', 'rejected')),
    CONSTRAINT qms_issue_log_note_check CHECK (char_length(note) <= 1000)
);

CREATE INDEX qms_issue_log_issue_idx ON qms_issue_log (tenant_id, issue_id, created_at, id);

SELECT app_enable_tenant_rls('qms_issue_log');
-- Append only.
GRANT SELECT, INSERT ON qms_issue_log TO hajjcc_app;
