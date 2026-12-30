-- How pilgrims rate their stay: one of five faces, tapped on the page behind
-- the sticker of a tent or camp, and what should be better. Anonymous on
-- purpose: no name, phone, address or free text, and nothing that links two
-- ratings of one person.

CREATE TABLE satisfaction_ratings (
    -- That of the scan session, so that a session holds one rating at most.
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id),
    sector_id  uuid        NOT NULL,
    region_id  uuid        NOT NULL,
    camp_id    uuid        NOT NULL,
    -- Empty when the sticker of the camp was scanned.
    tent_id    uuid,
    score      smallint    NOT NULL CHECK (score BETWEEN 1 AND 5),
    reasons    text[]      NOT NULL DEFAULT '{}' CHECK (
        reasons <@ ARRAY['cooling', 'cleanliness', 'water', 'food', 'space', 'staff'] AND cardinality(reasons) <= 6),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,

    CONSTRAINT satisfaction_ratings_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    CONSTRAINT satisfaction_ratings_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id)
);

CREATE INDEX satisfaction_ratings_camp_idx ON satisfaction_ratings (tenant_id, camp_id, tent_id);

SELECT app_enable_tenant_rls('satisfaction_ratings');
GRANT SELECT, INSERT, UPDATE ON satisfaction_ratings TO hajjcc_app;
