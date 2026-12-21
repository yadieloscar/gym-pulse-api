-- Lighter week rows cannot be told as lifts, so they go with the kind.
DELETE FROM weekly_changes WHERE kind = 'lighter_week';
DROP INDEX IF EXISTS idx_weekly_changes_one_lighter_week;
ALTER TABLE weekly_changes DROP CONSTRAINT IF EXISTS weekly_changes_kind_shape_check;
ALTER TABLE weekly_changes DROP CONSTRAINT IF EXISTS weekly_changes_kind_check;
ALTER TABLE weekly_changes ADD CONSTRAINT weekly_changes_kind_check CHECK (kind = 'lift_target');
ALTER TABLE weekly_changes ALTER COLUMN to_reps SET NOT NULL;
ALTER TABLE weekly_changes ALTER COLUMN from_reps SET NOT NULL;
ALTER TABLE weekly_changes DROP COLUMN IF EXISTS removed_sets;
ALTER TABLE weekly_changes DROP COLUMN IF EXISTS workouts;
