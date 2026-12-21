-- A lighter week (spec 048 amendment A1, gympulse-weekly-changes, contract
-- 1.29.0).
--
-- Additive only. No row is rewritten. A weekly change may now be a lighter
-- week: the athlete accepted fewer sets for the week's unstarted program
-- workouts, or skipped that. Such a row names no lift. `workouts` is what was
-- accepted, by workout and exercise; `removed_sets` is the removed
-- scheduled_sets rows, kept so an undo can put them back. Neither holds a
-- reason or a health value.
ALTER TABLE weekly_changes
    ADD COLUMN IF NOT EXISTS workouts JSONB,
    ADD COLUMN IF NOT EXISTS removed_sets JSONB;

ALTER TABLE weekly_changes ALTER COLUMN from_reps DROP NOT NULL;
ALTER TABLE weekly_changes ALTER COLUMN to_reps DROP NOT NULL;

ALTER TABLE weekly_changes DROP CONSTRAINT IF EXISTS weekly_changes_kind_check;
ALTER TABLE weekly_changes ADD CONSTRAINT weekly_changes_kind_check
    CHECK (kind IN ('lift_target', 'lighter_week'));

-- A lift names its reps and nothing of a lighter week; a lighter week names
-- no lift.
ALTER TABLE weekly_changes DROP CONSTRAINT IF EXISTS weekly_changes_kind_shape_check;
ALTER TABLE weekly_changes ADD CONSTRAINT weekly_changes_kind_shape_check CHECK (
    (kind = 'lift_target' AND from_reps IS NOT NULL AND to_reps IS NOT NULL
        AND workouts IS NULL AND removed_sets IS NULL)
    OR (kind = 'lighter_week' AND from_reps IS NULL AND to_reps IS NULL
        AND from_weight IS NULL AND to_weight IS NULL
        AND program_workout_id IS NULL AND program_exercise_id IS NULL AND catalog_id IS NULL
        AND workouts IS NOT NULL AND jsonb_typeof(workouts) = 'array'
        AND removed_sets IS NOT NULL AND jsonb_typeof(removed_sets) = 'array'));

-- One lighter week answer per week. An undone answer may be given again.
CREATE UNIQUE INDEX IF NOT EXISTS idx_weekly_changes_one_lighter_week
    ON weekly_changes (user_id, week_start)
    WHERE kind = 'lighter_week' AND status <> 'undone';
