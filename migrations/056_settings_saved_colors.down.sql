ALTER TABLE user_settings
    DROP CONSTRAINT IF EXISTS user_settings_saved_colors_check;
ALTER TABLE user_settings
    DROP COLUMN IF EXISTS saved_colors;
