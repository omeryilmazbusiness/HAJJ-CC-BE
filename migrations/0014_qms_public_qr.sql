-- Public QR reporting: anonymous field reports bound to a scan token.
-- Staff issues keep reported_by; QR-public issues may leave it null.

ALTER TABLE qms_issues
    ADD COLUMN source text NOT NULL DEFAULT 'staff',
    ADD COLUMN qr_label_id uuid;

ALTER TABLE qms_issues
    ALTER COLUMN reported_by DROP NOT NULL;

ALTER TABLE qms_issues
    DROP CONSTRAINT qms_issues_reported_by_fkey;

ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_reported_by_fkey
        FOREIGN KEY (tenant_id, reported_by) REFERENCES users (tenant_id, id);

ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_source_check CHECK (source IN ('staff', 'qr_public')),
    ADD CONSTRAINT qms_issues_source_reporter_check CHECK (
        (source = 'staff' AND reported_by IS NOT NULL)
        OR (source = 'qr_public')
    ),
    ADD CONSTRAINT qms_issues_qr_label_fkey
        FOREIGN KEY (tenant_id, qr_label_id) REFERENCES qr_labels (tenant_id, id);

CREATE INDEX qms_issues_source_idx ON qms_issues (tenant_id, source, created_at DESC);
CREATE INDEX qms_issues_qr_label_idx ON qms_issues (tenant_id, qr_label_id)
    WHERE qr_label_id IS NOT NULL;

ALTER TABLE qms_issue_attachments
    ALTER COLUMN uploaded_by DROP NOT NULL;
