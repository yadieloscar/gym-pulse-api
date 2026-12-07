ALTER TABLE sport_activities
    DROP CONSTRAINT IF EXISTS sport_activities_setting_check;
ALTER TABLE sport_activities
    DROP COLUMN IF EXISTS setting;

ALTER TABLE scheduled_workouts
    DROP CONSTRAINT IF EXISTS scheduled_workouts_sport_intensity_check;
ALTER TABLE scheduled_workouts
    DROP COLUMN IF EXISTS sport_intensity;

ALTER TABLE program_workouts
    DROP CONSTRAINT IF EXISTS program_workouts_sport_intensity_check;
ALTER TABLE program_workouts
    DROP CONSTRAINT IF EXISTS program_workouts_week_targets_check;
ALTER TABLE program_workouts
    DROP COLUMN IF EXISTS sport_intensity,
    DROP COLUMN IF EXISTS week_targets;
