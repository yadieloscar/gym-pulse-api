-- Supersets and circuits (spec 045, contract 1.25.0). Exercises of one workout
-- that share a superset_group are done in alternation. NULL means not grouped,
-- which is every exercise that existed before this migration.
ALTER TABLE exercises
    ADD COLUMN IF NOT EXISTS superset_group SMALLINT;
ALTER TABLE exercises DROP CONSTRAINT IF EXISTS exercises_superset_group_check;
ALTER TABLE exercises ADD CONSTRAINT exercises_superset_group_check
    CHECK (superset_group IS NULL OR superset_group BETWEEN 1 AND 20);

ALTER TABLE program_exercises
    ADD COLUMN IF NOT EXISTS superset_group SMALLINT;
ALTER TABLE program_exercises DROP CONSTRAINT IF EXISTS program_exercises_superset_group_check;
ALTER TABLE program_exercises ADD CONSTRAINT program_exercises_superset_group_check
    CHECK (superset_group IS NULL OR superset_group BETWEEN 1 AND 20);

ALTER TABLE scheduled_sets
    ADD COLUMN IF NOT EXISTS superset_group SMALLINT;
ALTER TABLE scheduled_sets DROP CONSTRAINT IF EXISTS scheduled_sets_superset_group_check;
ALTER TABLE scheduled_sets ADD CONSTRAINT scheduled_sets_superset_group_check
    CHECK (superset_group IS NULL OR superset_group BETWEEN 1 AND 20);

ALTER TABLE set_logs
    ADD COLUMN IF NOT EXISTS superset_group SMALLINT;
ALTER TABLE set_logs DROP CONSTRAINT IF EXISTS set_logs_superset_group_check;
ALTER TABLE set_logs ADD CONSTRAINT set_logs_superset_group_check
    CHECK (superset_group IS NULL OR superset_group BETWEEN 1 AND 20);
