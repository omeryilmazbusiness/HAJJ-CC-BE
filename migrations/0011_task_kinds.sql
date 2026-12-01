-- Task kinds: operational programs + GPM custom work + announcement acks.
-- Announcement units are people (recipient_id), not places.

ALTER TABLE tasks DROP CONSTRAINT tasks_program_check;
ALTER TABLE tasks ADD CONSTRAINT tasks_program_check
    CHECK (program IN (
        'cahiziye', 'imtithal', 'quality_quantity', 'custom', 'announcement'
    ));

ALTER TABLE task_units
    ADD COLUMN recipient_id uuid;

ALTER TABLE task_units
    ADD CONSTRAINT task_units_recipient_fkey
        FOREIGN KEY (tenant_id, recipient_id) REFERENCES users (tenant_id, id);

-- Place uniqueness must include recipient so many company-scoped ack units can coexist.
DROP INDEX IF EXISTS task_units_task_place_key;
CREATE UNIQUE INDEX task_units_task_place_key ON task_units (
    task_id,
    COALESCE(sector_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(region_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(camp_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(tent_id, '00000000-0000-0000-0000-000000000000'::uuid),
    COALESCE(recipient_id, '00000000-0000-0000-0000-000000000000'::uuid)
);

CREATE UNIQUE INDEX task_units_task_recipient_key
    ON task_units (task_id, recipient_id)
    WHERE recipient_id IS NOT NULL;

CREATE INDEX task_units_recipient_idx
    ON task_units (tenant_id, recipient_id, status)
    WHERE recipient_id IS NOT NULL;
