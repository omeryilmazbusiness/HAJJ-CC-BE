-- What a firm does: its group in the contractor directory, its work in words,
-- and its licence. Empty while unknown.

ALTER TABLE contractor_profiles
    ADD COLUMN trade_group text NOT NULL DEFAULT '',
    ADD COLUMN work        text NOT NULL DEFAULT '',
    ADD COLUMN licence_no  text NOT NULL DEFAULT '',
    ADD CONSTRAINT contractor_profiles_trade_group_check CHECK (trade_group IN (
        '',
        'structures_hvac',
        'textiles_interiors',
        'catering_disposables',
        'safety_hygiene'
    ));
