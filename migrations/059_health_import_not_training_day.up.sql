-- An Apple Health import earns no training day unless it is tied to a planned
-- sport session (API spec 004 Amendment A2).
--
-- Data only, no schema change. Until now every sport activity except a sauna
-- credited its date's participation, so a walk the watch recorded by itself
-- made that day count toward the weekly goal and the week streak. From this
-- release an activity with source 'apple_health' and no scheduled_workout_id
-- credits nothing; this corrects the days already credited.
--
-- A day loses its credit only when every sport activity on it is uncredited
-- (an unlinked Apple Health import or a sauna) and nothing else is on it: no
-- workout session that was not discarded, no completed or incomplete scheduled
-- workout, and no legacy day log other than rest. A day left with neither a
-- scheduled opportunity nor participation is removed, as the delete route
-- does. Re-running changes nothing.
UPDATE day_participation dp SET participated = false, revision = dp.revision + 1
WHERE dp.participated
  AND EXISTS (
    SELECT 1 FROM sport_activities sa
    WHERE sa.user_id = dp.user_id AND sa.date = dp.date
      AND sa.scheduled_workout_id IS NULL
      AND (sa.source = 'apple_health' OR (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna')))
  AND NOT EXISTS (
    SELECT 1 FROM sport_activities sa
    WHERE sa.user_id = dp.user_id AND sa.date = dp.date
      AND NOT (sa.scheduled_workout_id IS NULL
      AND (sa.source = 'apple_health' OR (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'))))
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
      AND sa.scheduled_workout_id IS NULL
      AND (sa.source = 'apple_health' OR (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna')));

DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM day_participation dp
    WHERE dp.participated
      AND EXISTS (
        SELECT 1 FROM sport_activities sa
        WHERE sa.user_id = dp.user_id AND sa.date = dp.date
          AND sa.scheduled_workout_id IS NULL
      AND (sa.source = 'apple_health' OR (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna')))
      AND NOT EXISTS (
        SELECT 1 FROM sport_activities sa
        WHERE sa.user_id = dp.user_id AND sa.date = dp.date
          AND NOT (sa.scheduled_workout_id IS NULL
      AND (sa.source = 'apple_health' OR (sa.sport_id = 'other' AND lower(btrim(sa.sport_name)) = 'sauna'))))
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
    RAISE EXCEPTION 'a day with only an unlinked Apple Health import is still credited as participated';
  END IF;
END
$$;
