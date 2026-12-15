-- Weekly changes (spec 048, gympulse-weekly-changes, contract 1.28.0).
--
-- Additive only. No row is rewritten and no athlete has a change until they
-- answer one. A row is one answer to a change the app proposed for a week:
-- the lift, the target before, the target after, and whether the athlete
-- accepted it, skipped it, or undid it. It holds no reason and no health
-- value. The program references are cleared when the program drops the
-- exercise, so the answer stays as history.
CREATE TABLE IF NOT EXISTS weekly_changes (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id             UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    week_start          DATE NOT NULL CHECK (EXTRACT(ISODOW FROM week_start) = 1),
    kind                TEXT NOT NULL CHECK (kind = 'lift_target'),
    status              TEXT NOT NULL CHECK (status IN ('accepted', 'skipped', 'undone')),
    program_workout_id  UUID REFERENCES program_workouts(id) ON DELETE SET NULL,
    program_exercise_id UUID REFERENCES program_exercises(id) ON DELETE SET NULL,
    catalog_id          UUID REFERENCES exercise_catalog(id) ON DELETE SET NULL,
    exercise_name       TEXT NOT NULL,
    from_reps           INTEGER NOT NULL CHECK (from_reps BETWEEN 1 AND 100),
    from_weight         NUMERIC(9,2) CHECK (from_weight > 0),
    to_reps             INTEGER NOT NULL CHECK (to_reps BETWEEN 1 AND 100),
    to_weight           NUMERIC(9,2) CHECK (to_weight > 0),
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One answer per exercise and week. An undone answer may be given again.
CREATE UNIQUE INDEX IF NOT EXISTS idx_weekly_changes_one_answer
    ON weekly_changes (user_id, week_start, program_exercise_id)
    WHERE status <> 'undone';

CREATE INDEX IF NOT EXISTS idx_weekly_changes_user_week
    ON weekly_changes (user_id, week_start, created_at);

-- Deleting a program row looks these up to clear them.
CREATE INDEX IF NOT EXISTS idx_weekly_changes_program_workout
    ON weekly_changes (program_workout_id);
CREATE INDEX IF NOT EXISTS idx_weekly_changes_program_exercise
    ON weekly_changes (program_exercise_id);

SELECT gym_pulse_private.secure_table('public.weekly_changes');
