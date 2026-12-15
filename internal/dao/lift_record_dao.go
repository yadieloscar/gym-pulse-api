package dao

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// LiftBests reads every strength lift the athlete has done, one row per lift
// name and workout: its heaviest weighted set (then more reps), its most
// reps, and its longest set. Only completed sets with reps or a duration
// count, and discarded sessions never do. Rows arrive oldest first. Reducing
// to one row per workout here keeps a long history to one small answer.
func (r *logDAO) LiftBests(ctx context.Context, userID uuid.UUID) ([]model.LiftWorkoutBest, error) {
	rows, err := r.pool.Query(ctx, `
		WITH performed AS (
			SELECT sl.day_log_id AS workout_id, NULL::uuid AS scheduled_workout_id, dl.date, btrim(sl.exercise_name) AS name,
			       e.catalog_id, sl.actual_weight AS weight, sl.actual_reps AS reps, sl.duration_seconds AS seconds
			FROM set_logs sl
			JOIN day_logs dl ON dl.id = sl.day_log_id
			LEFT JOIN exercises e ON e.id = sl.exercise_id
			WHERE dl.user_id = $1 AND sl.completed AND sl.exercise_modality = 'strength'
			UNION ALL
			SELECT sl.workout_session_id, ws.scheduled_workout_id, ws.date, btrim(sl.exercise_name),
			       COALESCE(ss.catalog_id, e.catalog_id), sl.actual_weight, sl.actual_reps, sl.duration_seconds
			FROM set_logs sl
			JOIN workout_sessions ws ON ws.id = sl.workout_session_id
			LEFT JOIN exercises e ON e.id = sl.exercise_id
			LEFT JOIN scheduled_sets ss ON ss.id = sl.scheduled_set_id
			WHERE ws.user_id = $1 AND ws.status <> 'discarded' AND sl.completed AND sl.exercise_modality = 'strength'
		)
		SELECT workout_id, scheduled_workout_id, to_char(date, 'YYYY-MM-DD'), min(name), lower(name), catalog_id,
		       (array_agg(weight ORDER BY weight DESC, reps DESC) FILTER (WHERE weight > 0 AND reps > 0))[1],
		       (array_agg(reps ORDER BY weight DESC, reps DESC) FILTER (WHERE weight > 0 AND reps > 0))[1],
		       max(reps) FILTER (WHERE reps > 0),
		       max(seconds) FILTER (WHERE seconds > 0)
		FROM performed
		WHERE name <> '' AND (reps > 0 OR seconds > 0)
		GROUP BY workout_id, scheduled_workout_id, date, lower(name), catalog_id
		ORDER BY date, workout_id, lower(name), catalog_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying lift bests: %w", err)
	}
	defer rows.Close()

	bests := []model.LiftWorkoutBest{}
	for rows.Next() {
		var b model.LiftWorkoutBest
		if err := rows.Scan(&b.WorkoutID, &b.ScheduledWorkoutID, &b.Date, &b.Name, &b.NameKey, &b.CatalogID,
			&b.Weight, &b.WeightReps, &b.Reps, &b.Seconds); err != nil {
			return nil, fmt.Errorf("scanning lift best: %w", err)
		}
		bests = append(bests, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating lift bests: %w", err)
	}
	return bests, nil
}
