-- Week-by-week sport targets (spec 044, gympulse-training-plan-weeks).
--
-- Additive only: four nullable columns, no default, no backfill, no row
-- rewritten. NULL keeps every existing row reading exactly as before.
--
-- program_workouts.week_targets: the planned minutes of a sport unit for named
-- weeks, [{ "week_start": "YYYY-MM-DD" (a Monday), "target_duration_minutes",
-- "recovery" }]. A week without an entry uses target_duration_minutes. The API
-- validates each entry; the check here is the backstop that keeps the value a
-- small array on a sport unit.
ALTER TABLE program_workouts
    ADD COLUMN IF NOT EXISTS week_targets JSONB,
    ADD COLUMN IF NOT EXISTS sport_intensity TEXT;

ALTER TABLE program_workouts
    DROP CONSTRAINT IF EXISTS program_workouts_week_targets_check;
ALTER TABLE program_workouts
    ADD CONSTRAINT program_workouts_week_targets_check
        CHECK (
            week_targets IS NULL
            OR (kind = 'sport' AND jsonb_typeof(week_targets) = 'array'
                AND octet_length(week_targets::text) <= 16384)
        );

-- sport_intensity: how a sport unit is meant to feel. Only 'easy' today. A
-- scheduled sport session snapshots it, so history stays true when the unit
-- changes.
ALTER TABLE program_workouts
    DROP CONSTRAINT IF EXISTS program_workouts_sport_intensity_check;
ALTER TABLE program_workouts
    ADD CONSTRAINT program_workouts_sport_intensity_check
        CHECK (sport_intensity IS NULL OR (kind = 'sport' AND sport_intensity IN ('easy')));

ALTER TABLE scheduled_workouts
    ADD COLUMN IF NOT EXISTS sport_intensity TEXT;

ALTER TABLE scheduled_workouts
    DROP CONSTRAINT IF EXISTS scheduled_workouts_sport_intensity_check;
ALTER TABLE scheduled_workouts
    ADD CONSTRAINT scheduled_workouts_sport_intensity_check
        CHECK (sport_intensity IS NULL OR (kind = 'sport' AND sport_intensity IN ('easy')));

-- sport_activities.setting: where the athlete did it. A display fact, like
-- perceived_effort: nothing computes from it.
ALTER TABLE sport_activities
    ADD COLUMN IF NOT EXISTS setting TEXT;

ALTER TABLE sport_activities
    DROP CONSTRAINT IF EXISTS sport_activities_setting_check;
ALTER TABLE sport_activities
    ADD CONSTRAINT sport_activities_setting_check
        CHECK (setting IS NULL OR setting IN ('indoor', 'outdoor'));
