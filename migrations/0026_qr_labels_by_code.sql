-- Labels are looked up by what is printed on them, a sheet at a time.
CREATE INDEX qr_labels_place_code_idx ON qr_labels (tenant_id, place_code) WHERE revoked_at IS NULL;
