-- Custom colours (spec 042, gympulse-custom-colours).
--
-- Additive only. One nullable JSONB column holds the athlete's own colour set:
-- { "active": bool, "dark": {accent, background, surface, text} | null,
--   "light": {...} | null }. NULL means the athlete never made one. No row is
-- rewritten and the palette column, its check, and its default are unchanged.
-- The API validates the shape and each colour; the check here is the backstop
-- that keeps the value a small object.
ALTER TABLE user_settings
    ADD COLUMN IF NOT EXISTS custom_colors JSONB;

ALTER TABLE user_settings
    DROP CONSTRAINT IF EXISTS user_settings_custom_colors_check;
ALTER TABLE user_settings
    ADD CONSTRAINT user_settings_custom_colors_check
        CHECK (
            custom_colors IS NULL
            OR (jsonb_typeof(custom_colors) = 'object' AND octet_length(custom_colors::text) <= 1024)
        );
