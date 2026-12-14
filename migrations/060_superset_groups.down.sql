ALTER TABLE set_logs DROP CONSTRAINT IF EXISTS set_logs_superset_group_check;
ALTER TABLE set_logs DROP COLUMN IF EXISTS superset_group;

ALTER TABLE scheduled_sets DROP CONSTRAINT IF EXISTS scheduled_sets_superset_group_check;
ALTER TABLE scheduled_sets DROP COLUMN IF EXISTS superset_group;

ALTER TABLE program_exercises DROP CONSTRAINT IF EXISTS program_exercises_superset_group_check;
ALTER TABLE program_exercises DROP COLUMN IF EXISTS superset_group;

ALTER TABLE exercises DROP CONSTRAINT IF EXISTS exercises_superset_group_check;
ALTER TABLE exercises DROP COLUMN IF EXISTS superset_group;
