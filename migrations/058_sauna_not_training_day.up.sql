-- A sauna earns no training day (app spec 064 D9, API spec 004 Amendment A1).
--
-- Data only, no schema change. The app saves a sauna the athlete timed as an
-- unlinked "Other" sport activity named "Sauna". Until now every sport
-- activity credited its date's participation, so a sauna on a day with no
-- training made that day count. From this release the API no longer credits
-- one; this corrects the days already credited.
--
-- A day loses its credit only when a sauna is on it and nothing else is:
-- no other sport activity, no workout session that was not discarded, no
-- completed or incomplete scheduled workout, and no legacy day log other than
-- rest. A day left with neither a scheduled opportunity nor participation is
-- removed, as the delete route does. Re-running changes nothing.
UPDATE day_participation dp SET participated = false, revision = dp.revision + 1
WHERE dp.participated
  AND EXISTS (
    SELECT 1 FROM sport_activities sa
    WHERE sa.user_id = dp.user_id AND sa.date = dp.date
      AND sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'
      AND sa.scheduled_workout_id IS NULL)
  AND NOT EXISTS (
    SELECT 1 FROM sport_activities sa
    WHERE sa.user_id = dp.user_id AND sa.date = dp.date
      AND NOT (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'
               AND sa.scheduled_workout_id IS NULL))
  AND NOT EXISTS (
    SELECT 1 FROM workout_sessions ws
    WHERE ws.user_id = dp.user_id AND ws.date = dp.date AND ws.status <> 'discarded')
  AND NOT EXISTS (
    SELECT 1 FROM scheduled_workouts sw
    WHERE sw.user_id = dp.user_id AND sw.date = dp.date
      AND sw.status IN ('completed', 'incomplete'))
  AND NOT EXISTS (
    SELECT 1 FROM day_logs dl
    WHERE dl.user_id = dp.user_id AND dl.date = dp.date AND dl.type_id <> 'rest');

DELETE FROM day_participation dp
WHERE NOT dp.scheduled_opportunity AND NOT dp.participated
  AND EXISTS (
    SELECT 1 FROM sport_activities sa
    WHERE sa.user_id = dp.user_id AND sa.date = dp.date
      AND sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'
      AND sa.scheduled_workout_id IS NULL);

DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM day_participation dp
    WHERE dp.participated
      AND EXISTS (
        SELECT 1 FROM sport_activities sa
        WHERE sa.user_id = dp.user_id AND sa.date = dp.date
          AND sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'
          AND sa.scheduled_workout_id IS NULL)
      AND NOT EXISTS (
        SELECT 1 FROM sport_activities sa
        WHERE sa.user_id = dp.user_id AND sa.date = dp.date
          AND NOT (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'
                   AND sa.scheduled_workout_id IS NULL))
      AND NOT EXISTS (
        SELECT 1 FROM workout_sessions ws
        WHERE ws.user_id = dp.user_id AND ws.date = dp.date AND ws.status <> 'discarded')
      AND NOT EXISTS (
        SELECT 1 FROM scheduled_workouts sw
        WHERE sw.user_id = dp.user_id AND sw.date = dp.date
          AND sw.status IN ('completed', 'incomplete'))
      AND NOT EXISTS (
        SELECT 1 FROM day_logs dl
        WHERE dl.user_id = dp.user_id AND dl.date = dp.date AND dl.type_id <> 'rest')
  ) THEN
    RAISE EXCEPTION 'a day with only a sauna is still credited as participated';
  END IF;
END
$$;
