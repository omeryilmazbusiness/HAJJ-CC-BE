-- Which part of a tent a reported thing belongs to, in the words of
-- tent_components.component. Whoever holds that part has to solve the issue.
-- Empty for a report that names no thing.
CREATE FUNCTION tent_component_of(item text) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
AS $$
    SELECT CASE
        WHEN item IN ('ac_unit', 'fan') THEN 'hvac'
        WHEN item IN ('power_socket', 'electrical_panel', 'ceiling_light', 'screen', 'speaker') THEN 'electrical_and_lighting'
        WHEN item IN ('water_point', 'restroom_fixture', 'toilet', 'shower', 'basin') THEN 'water_and_sanitation'
        WHEN item IN ('fire_extinguisher', 'smoke_detector') THEN 'fire_and_safety'
        WHEN item IN ('bunk_bed', 'sofa_bed', 'bedding', 'carpet', 'shoe_shelf', 'furniture_unit') THEN 'furniture_and_fitout'
        WHEN item IN ('door', 'tent_cover') THEN 'tent_structure_and_insulation'
        WHEN item IN ('cooker', 'fridge', 'small_bin', 'large_bin', 'mosquito_trap') THEN 'cleaning_and_catering_support'
        ELSE ''
    END
$$;
