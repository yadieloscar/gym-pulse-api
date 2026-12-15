-- Log a sport from Apple Health (spec 046, gympulse-log-sport-from-health,
-- contract 1.26.0).
--
-- Additive only. No row is rewritten, so no date's training credit changes.
-- started_at is when the sport began; NULL means unknown, which is every
-- activity that existed before this migration.
ALTER TABLE sport_activities
    ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ;

-- A row says that a session recorded in Apple Health is the same game as an
-- activity the athlete logged. The session may or may not also have been
-- imported as its own sport_activities row. While it is attached, that import
-- is left out of lists and exports. The primary key lets one athlete's session
-- belong to at most one log.
CREATE TABLE IF NOT EXISTS sport_activity_health_sessions (
    user_id            UUID NOT NULL REFERENCES auth.users(id) ON DELETE CASCADE,
    source             TEXT NOT NULL CHECK (source = 'apple_health'),
    external_id        TEXT NOT NULL CHECK (char_length(external_id) BETWEEN 1 AND 128),
    sport_activity_id  UUID NOT NULL REFERENCES sport_activities(id) ON DELETE CASCADE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, source, external_id)
);

CREATE INDEX IF NOT EXISTS idx_sport_activity_health_sessions_activity
    ON sport_activity_health_sessions (sport_activity_id);

SELECT gym_pulse_private.secure_table('public.sport_activity_health_sessions');
