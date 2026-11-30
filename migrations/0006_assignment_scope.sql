-- Scope assignment: a role is held on a node of the organization tree.
--
-- Until now role_assignments only had scope_id, and nothing to point it at.
-- It now carries the node's whole path, like every row that belongs to a
-- place, so that "what may this user reach?" is answered from the user's
-- assignments alone, without joining the tree.

-- Amirs lead tents, so a role can be held on a single tent.
ALTER TABLE roles DROP CONSTRAINT roles_scope_type_check;
ALTER TABLE roles ADD CONSTRAINT roles_scope_type_check
    CHECK (scope_type IN ('company', 'sector', 'region', 'camp', 'tent', 'contractor'));

ALTER TABLE role_assignments
    ADD COLUMN sector_id uuid,
    ADD COLUMN region_id uuid,
    ADD COLUMN camp_id   uuid,
    ADD COLUMN tent_id   uuid,

    -- A path has no gaps: a tent needs its camp, a camp its region, a region
    -- its sector.
    ADD CONSTRAINT role_assignments_path_check CHECK (
        (region_id IS NULL OR sector_id IS NOT NULL)
        AND (camp_id IS NULL OR region_id IS NOT NULL)
        AND (tent_id IS NULL OR camp_id IS NOT NULL)),
    -- With a path, scope_id is the node the path ends at. Without one it is
    -- NULL (the whole company) or names something outside the tree. The
    -- comparison is spelled out for NULL: a CHECK passes on "unknown", and a
    -- path without a scope_id must not.
    ADD CONSTRAINT role_assignments_scope_check CHECK (
        sector_id IS NULL
        OR (scope_id IS NOT NULL AND scope_id = COALESCE(tent_id, camp_id, region_id, sector_id))),

    -- The path must exist, as a path: these keys are only checked as deep as
    -- the assignment goes, because a key with a NULL column is not checked.
    -- They also keep a node that people are assigned to from being deleted.
    ADD CONSTRAINT role_assignments_sector_fkey FOREIGN KEY (tenant_id, sector_id)
        REFERENCES sectors (tenant_id, id),
    ADD CONSTRAINT role_assignments_region_fkey FOREIGN KEY (tenant_id, sector_id, region_id)
        REFERENCES regions (tenant_id, sector_id, id),
    ADD CONSTRAINT role_assignments_camp_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id)
        REFERENCES camps (tenant_id, sector_id, region_id, id),
    ADD CONSTRAINT role_assignments_tent_fkey FOREIGN KEY (tenant_id, sector_id, region_id, camp_id, tent_id)
        REFERENCES tents (tenant_id, sector_id, region_id, camp_id, id);

-- "Who works here?" and the foreign-key checks when a node is deleted.
CREATE INDEX role_assignments_sector_idx ON role_assignments (sector_id) WHERE sector_id IS NOT NULL;
CREATE INDEX role_assignments_region_idx ON role_assignments (region_id) WHERE region_id IS NOT NULL;
CREATE INDEX role_assignments_camp_idx ON role_assignments (camp_id) WHERE camp_id IS NOT NULL;
CREATE INDEX role_assignments_tent_idx ON role_assignments (tent_id) WHERE tent_id IS NOT NULL;
