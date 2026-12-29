-- The label of a sector, region, camp or tent holds only the id of its place,
-- so a removed place left a sticker behind that could still be scanned. It is
-- revoked now, together with the place. Things in a tent take their labels
-- with them (qr_labels_asset_fkey).

CREATE FUNCTION app_revoke_qr_labels_of_place() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, public
AS $$
BEGIN
    UPDATE qr_labels SET revoked_at = now()
    WHERE tenant_id = OLD.tenant_id AND subject_kind = TG_ARGV[0] AND subject_id = OLD.id AND revoked_at IS NULL;
    RETURN NULL;
END;
$$;

CREATE TRIGGER sectors_revoke_qr AFTER DELETE ON sectors FOR EACH ROW EXECUTE FUNCTION app_revoke_qr_labels_of_place('sector');
CREATE TRIGGER regions_revoke_qr AFTER DELETE ON regions FOR EACH ROW EXECUTE FUNCTION app_revoke_qr_labels_of_place('region');
CREATE TRIGGER camps_revoke_qr AFTER DELETE ON camps FOR EACH ROW EXECUTE FUNCTION app_revoke_qr_labels_of_place('camp');
CREATE TRIGGER tents_revoke_qr AFTER DELETE ON tents FOR EACH ROW EXECUTE FUNCTION app_revoke_qr_labels_of_place('tent');

-- Removing a tent looks for the labels of each of its things.
CREATE INDEX qr_labels_asset_idx ON qr_labels (asset_id) WHERE asset_id IS NOT NULL;
