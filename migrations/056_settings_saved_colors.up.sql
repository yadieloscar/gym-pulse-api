-- Saved colours (spec 043, gympulse-saved-colours).
--
-- Additive only. A list of up to 24 colours the athlete saved to reuse while
-- building their own colour set, in the order they saved them. Each is "#"
-- and six upper-case hex digits; the API normalises and validates them, and
-- the check here is the backstop. Existing rows get an empty list.
ALTER TABLE user_settings
    ADD COLUMN IF NOT EXISTS saved_colors TEXT[] NOT NULL DEFAULT '{}';

ALTER TABLE user_settings
    DROP CONSTRAINT IF EXISTS user_settings_saved_colors_check;
ALTER TABLE user_settings
    ADD CONSTRAINT user_settings_saved_colors_check
        CHECK (
            cardinality(saved_colors) <= 24
            AND array_to_string(saved_colors, ',') ~ '^(#[0-9A-F]{6}(,|$))*$'
        );
