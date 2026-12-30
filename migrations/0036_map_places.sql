-- Where a region and a camp lie on the ground, in degrees (WGS 84 / KSA-GRF17).
-- A region has a point; a camp has the outline of each of its parcels, with the
-- corners in order, and its gate on that outline. NULL means "nobody has said it".
ALTER TABLE regions
    ADD COLUMN center_lat double precision CHECK (center_lat BETWEEN -90 AND 90),
    ADD COLUMN center_lng double precision CHECK (center_lng BETWEEN -180 AND 180),
    ADD CONSTRAINT regions_center_whole CHECK ((center_lat IS NULL) = (center_lng IS NULL));

-- parcels, gate and source, checked by the application (topology/domain/place.go).
ALTER TABLE camps
    ADD COLUMN place jsonb CHECK (place IS NULL OR jsonb_typeof(place -> 'parcels') = 'array');
