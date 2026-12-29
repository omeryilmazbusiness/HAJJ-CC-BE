-- What a report from a sticker is about, in the words of qms_ready_issues.item
-- (empty when it is about a place, or opened by staff), and the Arabic title
-- that a ready issue brings along.

ALTER TABLE qms_issues
    ADD COLUMN item     text NOT NULL DEFAULT '',
    ADD COLUMN title_ar text NOT NULL DEFAULT '';
