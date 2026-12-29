-- A sticker goes on everything in a tent that can break down. These things had
-- no kind of their own and could only be stored as 'other'.

ALTER TABLE site_assets DROP CONSTRAINT site_assets_kind_check;
ALTER TABLE site_assets ADD CONSTRAINT site_assets_kind_check CHECK (kind IN (
    'ac_unit',
    'electrical_panel',
    'fire_extinguisher',
    'water_point',
    'restroom_fixture',
    'furniture_unit',
    'power_socket',
    'ceiling_light',
    'smoke_detector',
    'screen',
    'speaker',
    'fan',
    'mosquito_trap',
    'fridge',
    'cooker',
    'other'
));
