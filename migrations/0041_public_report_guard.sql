-- Many reports of one problem become one issue that counts them, and reports
-- above the hourly cap of a camp or company wait apart as "suspicious".

ALTER TABLE qms_issues DROP CONSTRAINT qms_issues_status_check;
ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_status_check CHECK (status IN (
        'pending_verification', 'suspicious', 'open', 'acknowledged', 'in_progress', 'blocked',
        'resolved', 'closed', 'rejected')),
    ADD COLUMN report_count integer NOT NULL DEFAULT 1 CHECK (report_count > 0);

ALTER TABLE qms_issue_log DROP CONSTRAINT qms_issue_log_action_check;
ALTER TABLE qms_issue_log
    ADD CONSTRAINT qms_issue_log_action_check CHECK (action IN (
        'acknowledged', 'started', 'submitted', 'returned', 'approved', 'blocked', 'rejected', 'accepted'));

-- One row for each time that somebody reported it. Nothing about the person.
CREATE TABLE qms_issue_reports (
    -- Made on the phone, so that sending again after a lost answer counts once.
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id),
    issue_id    uuid        NOT NULL,
    qr_label_id uuid        NOT NULL,
    created_at  timestamptz NOT NULL,

    CONSTRAINT qms_issue_reports_issue_fkey FOREIGN KEY (tenant_id, issue_id)
        REFERENCES qms_issues (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX qms_issue_reports_issue_idx ON qms_issue_reports (tenant_id, issue_id);
CREATE INDEX qms_issue_reports_recent_idx ON qms_issue_reports (tenant_id, created_at);

-- Reports from before, so that each can still be taken back.
ALTER TABLE qms_issues NO FORCE ROW LEVEL SECURITY;
INSERT INTO qms_issue_reports (id, tenant_id, issue_id, qr_label_id, created_at)
SELECT id, tenant_id, id, qr_label_id, created_at FROM qms_issues
WHERE source = 'qr_public' AND qr_label_id IS NOT NULL;
ALTER TABLE qms_issues FORCE ROW LEVEL SECURITY;

SELECT app_enable_tenant_rls('qms_issue_reports');
GRANT SELECT, INSERT, DELETE ON qms_issue_reports TO hajjcc_app;

-- What the cap counts, for each new report.
CREATE INDEX qms_issues_public_recent_idx ON qms_issues (tenant_id, created_at)
    WHERE source = 'qr_public' AND severity <> 'critical' AND status NOT IN ('pending_verification', 'suspicious');
CREATE INDEX qms_issues_suspicious_idx ON qms_issues (tenant_id, created_at) WHERE status = 'suspicious';
