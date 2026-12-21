package dao

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// lighterWeekRow is what a lighter week answer stores beside its status: the
// answer by workout and exercise, and the removed sets for undo. Both are JSON
// arrays, empty for a skipped answer.
type lighterWeekRow struct {
	workouts    []byte
	removedSets []byte
}

// applyLighterWeek removes the sets an accepted lighter week leaves out and
// returns what its row stores: two empty arrays for a skipped one, and for a
// request without a lighter week, which stores no such row.
func applyLighterWeek(ctx context.Context, tx pgx.Tx, userID uuid.UUID, request model.AnswerWeeklyChangesRequest, weekEnd string, now time.Time) (lighterWeekRow, error) {
	row := lighterWeekRow{workouts: []byte("[]"), removedSets: []byte("[]")}
	answer := request.LighterWeek()
	if answer == nil {
		return row, nil
	}
	var answered bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM weekly_changes
		WHERE user_id=$1 AND week_start=$2::date AND kind=$3 AND status <> 'undone')`,
		userID, request.WeekStart, model.WeeklyChangeKindLighterWeek).Scan(&answered); err != nil {
		return row, fmt.Errorf("checking the answered lighter week: %w", err)
	}
	if answered {
		return row, &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonAlreadyAnswered, Message: "a lighter week was already answered"}
	}
	if answer.Answer != model.WeeklyChangeAccepted {
		return row, nil
	}
	ids := make([]uuid.UUID, len(answer.Workouts))
	for i := range answer.Workouts {
		ids[i] = answer.Workouts[i].ScheduledWorkoutID
	}
	loaded, err := loadLighterWorkouts(ctx, tx, userID, ids, now)
	if err != nil {
		return row, err
	}
	writes, err := model.PlanLighterWeek(answer.Workouts, loaded, request.WeekStart, weekEnd)
	if err != nil {
		return row, err
	}
	// The rows go into the answer as they were, so an undo restores them.
	if err := tx.QueryRow(ctx, `
		WITH removed AS (
			DELETE FROM scheduled_sets ss USING scheduled_workouts sw
			WHERE ss.id = ANY($2) AND sw.id=ss.scheduled_workout_id AND sw.user_id=$1
			RETURNING to_jsonb(ss) AS set_row, ss.scheduled_workout_id, ss.exercise_order, ss.set_index
		)
		SELECT COALESCE(jsonb_agg(set_row ORDER BY scheduled_workout_id, exercise_order, set_index), '[]'::jsonb) FROM removed`,
		userID, writes.RemoveSets).Scan(&row.removedSets); err != nil {
		return row, fmt.Errorf("removing the sets of a lighter week: %w", err)
	}
	changed := make([]uuid.UUID, len(writes.Workouts))
	for i := range writes.Workouts {
		changed[i] = writes.Workouts[i].ScheduledWorkoutID
	}
	if err := advanceWorkouts(ctx, tx, userID, changed); err != nil {
		return row, err
	}
	if row.workouts, err = json.Marshal(writes.Workouts); err != nil {
		return row, fmt.Errorf("encoding the lighter week: %w", err)
	}
	return row, nil
}

func advanceWorkouts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE scheduled_workouts SET revision=revision+1, updated_at=now()
		WHERE user_id=$1 AND id = ANY($2)`, userID, ids); err != nil {
		return fmt.Errorf("advancing changed workouts: %w", err)
	}
	return nil
}

// loadLighterWorkouts reads the named workouts of the athlete with their
// planned sets, in one round trip. A workout that is not theirs is left out.
func loadLighterWorkouts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, ids []uuid.UUID, now time.Time) (map[uuid.UUID]model.LighterWorkoutState, error) {
	today, _, err := athleteToday(ctx, tx, userID, now)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT sw.id, to_char(sw.date, 'YYYY-MM-DD'), sw.revision, sw.program_id IS NOT NULL,
		       sw.date >= $3::date AND `+unstartedPlanned+` AND NOT `+startedWorkout+`,
		       `+startedWorkout+`,
		       ss.id, ss.exercise_order, ss.set_index, ss.exercise_name, ss.superset_group
		FROM scheduled_workouts sw
		LEFT JOIN scheduled_sets ss ON ss.scheduled_workout_id=sw.id
		WHERE sw.user_id=$1 AND sw.id = ANY($2)
		ORDER BY sw.id, ss.exercise_order, ss.set_index`, userID, ids, today)
	if err != nil {
		return nil, fmt.Errorf("querying the workouts of a lighter week: %w", err)
	}
	defer rows.Close()
	loaded := make(map[uuid.UUID]model.LighterWorkoutState, len(ids))
	for rows.Next() {
		var (
			workout model.LighterWorkoutState
			setID   *uuid.UUID
			order   *int
			index   *int
			name    *string
			group   *int
		)
		if err := rows.Scan(&workout.ID, &workout.Date, &workout.Revision, &workout.FromProgram, &workout.Open, &workout.Started,
			&setID, &order, &index, &name, &group); err != nil {
			return nil, fmt.Errorf("reading the workouts of a lighter week: %w", err)
		}
		if held, ok := loaded[workout.ID]; ok {
			workout = held
		}
		if setID != nil {
			workout.Sets = append(workout.Sets, model.LighterSet{ID: *setID, ExerciseOrder: *order, SetIndex: *index, ExerciseName: *name, SupersetGroup: group})
		}
		loaded[workout.ID] = workout
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the workouts of a lighter week: %w", err)
	}
	return loaded, nil
}

// restoreLighterSets puts the removed sets of one lighter week back into its
// workouts that are still planned and unstarted. A set returns only where its
// exercise is still at that place by name, never over a set that is there,
// and with the reps and weight the exercise's kept sets hold now, so a target
// accepted since is not lost. It reports how many of the workouts were open.
func restoreLighterSets(ctx context.Context, tx pgx.Tx, userID, changeID uuid.UUID) (open int, err error) {
	var restored []uuid.UUID
	if err := tx.QueryRow(ctx, `
		WITH removed AS (
			SELECT r.* FROM weekly_changes wc, jsonb_populate_recordset(NULL::scheduled_sets, wc.removed_sets) r
			WHERE wc.id=$2 AND wc.user_id=$1
		), open AS (
			SELECT sw.id FROM scheduled_workouts sw
			WHERE sw.user_id=$1 AND sw.id IN (SELECT scheduled_workout_id FROM removed)
			  AND `+unstartedPlanned+` AND NOT `+startedWorkout+`
		), restored AS (
			INSERT INTO scheduled_sets (id, scheduled_workout_id, program_exercise_id, catalog_id, exercise_name,
			       exercise_category, exercise_modality, exercise_order, set_index, target_reps, target_weight,
			       target_duration_seconds, rest_seconds, notes, superset_group, created_at)
			SELECT r.id, r.scheduled_workout_id, kept.program_exercise_id, kept.catalog_id, r.exercise_name,
			       r.exercise_category, r.exercise_modality, r.exercise_order, r.set_index, kept.target_reps, kept.target_weight,
			       r.target_duration_seconds, r.rest_seconds, r.notes, kept.superset_group, r.created_at
			FROM removed r
			JOIN open ON open.id=r.scheduled_workout_id
			JOIN LATERAL (
				SELECT ss.program_exercise_id, ss.catalog_id, ss.target_reps, ss.target_weight, ss.superset_group
				FROM scheduled_sets ss
				WHERE ss.scheduled_workout_id=r.scheduled_workout_id AND ss.exercise_order=r.exercise_order
				  AND ss.exercise_name=r.exercise_name
				ORDER BY ss.set_index DESC LIMIT 1
			) kept ON true
			ON CONFLICT DO NOTHING
			RETURNING scheduled_workout_id
		)
		SELECT (SELECT count(*) FROM open), COALESCE(array_agg(DISTINCT scheduled_workout_id), '{}') FROM restored`,
		userID, changeID).Scan(&open, &restored); err != nil {
		return 0, fmt.Errorf("restoring the sets of a lighter week: %w", err)
	}
	return open, advanceWorkouts(ctx, tx, userID, restored)
}

func undoLighterWeek(ctx context.Context, tx pgx.Tx, userID uuid.UUID, change model.WeeklyChange, _ string, _ time.Time) error {
	open, err := restoreLighterSets(ctx, tx, userID, change.ID)
	if err != nil {
		return err
	}
	if open == 0 {
		return &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonAlreadyStarted, Message: "every workout of the lighter week has started"}
	}
	return nil
}

// endBrokenLighterWeeks ends an accepted lighter week that a program save
// broke: a workout it changed was replaced, or a set it removed is back in a
// workout that has not started (a set the athlete added while training is
// theirs, and breaks nothing). The
// API holds no rule for how many sets to keep, so it cannot cut the new
// workout again; it puts the rest back and marks the answer undone, and the
// app may propose a lighter week again. `from` is the first date the save may
// have changed.
func endBrokenLighterWeeks(ctx context.Context, tx pgx.Tx, userID uuid.UUID, from string) error {
	rows, err := tx.Query(ctx, `
		SELECT wc.id FROM weekly_changes wc
		WHERE wc.user_id=$1 AND wc.kind=$2 AND wc.status='accepted' AND wc.week_start + 6 >= $3::date
		  AND EXISTS (
			SELECT 1 FROM jsonb_populate_recordset(NULL::scheduled_sets, wc.removed_sets) r
			LEFT JOIN scheduled_workouts sw ON sw.id=r.scheduled_workout_id AND sw.user_id=wc.user_id
			WHERE sw.id IS NULL OR (`+unstartedPlanned+` AND NOT `+startedWorkout+` AND EXISTS (
				SELECT 1 FROM scheduled_sets ss
				WHERE ss.scheduled_workout_id=r.scheduled_workout_id AND ss.exercise_order=r.exercise_order AND ss.set_index=r.set_index)))
		ORDER BY wc.week_start`, userID, model.WeeklyChangeKindLighterWeek, from)
	if err != nil {
		return fmt.Errorf("finding lighter weeks a program save broke: %w", err)
	}
	broken, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("reading lighter weeks a program save broke: %w", err)
	}
	for _, id := range broken {
		if _, err := restoreLighterSets(ctx, tx, userID, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE weekly_changes SET status=$3, revision=revision+1, updated_at=now()
			WHERE id=$1 AND user_id=$2`, id, userID, model.WeeklyChangeUndone); err != nil {
			return fmt.Errorf("ending a lighter week after a program save: %w", err)
		}
	}
	return nil
}
