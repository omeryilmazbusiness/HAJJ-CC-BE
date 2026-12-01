-- Hardened anonymous QR reporting: ACTIVE/STRICT modes, pending_verification staging.
-- REVOKED remains represented by qr_labels.revoked_at IS NOT NULL.

ALTER TABLE qr_labels
    ADD COLUMN access_mode text NOT NULL DEFAULT 'active',
    ADD COLUMN strict_code text NOT NULL DEFAULT '';

ALTER TABLE qr_labels
    ADD CONSTRAINT qr_labels_access_mode_check CHECK (access_mode IN ('active', 'strict'));

-- Replace peek to include access_mode + strict_code for public capability checks.
-- Return type changed → must drop first.
DROP FUNCTION IF EXISTS app_peek_qr_label(text);
CREATE FUNCTION app_peek_qr_label(p_token text)
RETURNS TABLE (
    id           uuid,
    tenant_id    uuid,
    purpose      text,
    subject_kind text,
    subject_id   uuid,
    place_code   text,
    label_text   text,
    payload_url  text,
    object_key   text,
    sector_id    uuid,
    region_id    uuid,
    camp_id      uuid,
    tent_id      uuid,
    asset_id     uuid,
    created_at   timestamptz,
    revoked_at   timestamptz,
    access_mode  text,
    strict_code  text
)
LANGUAGE sql
STABLE
SECURITY DEFINER
SET search_path = public
AS $$
    SELECT id, tenant_id, purpose, subject_kind, subject_id, place_code, label_text,
           payload_url, object_key, sector_id, region_id, camp_id, tent_id, asset_id,
           created_at, revoked_at, access_mode, strict_code
    FROM qr_labels
    WHERE token = p_token
    LIMIT 1;
$$;

REVOKE ALL ON FUNCTION app_peek_qr_label(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION app_peek_qr_label(text) TO hajjcc_app;

-- Staging status before media quarantine promotion.
ALTER TABLE qms_issues DROP CONSTRAINT qms_issues_status_check;
ALTER TABLE qms_issues
    ADD CONSTRAINT qms_issues_status_check CHECK (status IN (
        'pending_verification', 'open', 'acknowledged', 'in_progress',
        'resolved', 'closed', 'rejected'));

CREATE INDEX qms_issues_pending_verification_idx
    ON qms_issues (tenant_id, created_at)
    WHERE status = 'pending_verification';
