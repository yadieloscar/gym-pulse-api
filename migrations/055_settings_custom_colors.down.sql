ALTER TABLE user_settings
    DROP CONSTRAINT IF EXISTS user_settings_custom_colors_check;
ALTER TABLE user_settings
    DROP COLUMN IF EXISTS custom_colors;
