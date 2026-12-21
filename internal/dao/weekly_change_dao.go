package dao

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// WeeklyChangeDAO owns the weekly_changes table and the targets an accepted
// change writes: the week's unstarted workouts and the program.
type WeeklyChangeDAO interface {
	// Timezone returns the athlete's saved training timezone, or "" when
	// they have no training profile.
	Timezone(ctx context.Context, userID uuid.UUID) (string, error)
	// List returns the athlete's changes of the given kinds for weeks that
	// start within from..to, oldest first. The result is never nil.
	List(ctx context.Context, userID uuid.UUID, from, to string, kinds []string) ([]model.WeeklyChange, error)
	// Answer stores every answer of the request and applies the accepted
	// ones, all or nothing, in one transaction.
	Answer(ctx context.Context, userID uuid.UUID, request model.AnswerWeeklyChangesRequest, now time.Time, record model.IdempotencyRecord) (*model.WeeklyChangesResponse, error)
	// Undo takes one answer back. For an accepted lift it restores the earlier
	// target wherever the value is still the one the change wrote; for an
	// accepted lighter week it puts the removed sets back into the workouts
	// that have not started.
	Undo(ctx context.Context, userID, changeID uuid.UUID, expectedRevision int64, now time.Time, record model.IdempotencyRecord) (*model.WeeklyChange, error)
}

type weeklyChangeDAO struct{ pool *pgxpool.Pool }

// NewWeeklyChangeDAO returns a WeeklyChangeDAO.
func NewWeeklyChangeDAO(pool *pgxpool.Pool) WeeklyChangeDAO {
	return &weeklyChangeDAO{pool: pool}
}

const weeklyChangeColumns = `wc.id, to_char(wc.week_start, 'YYYY-MM-DD'), wc.kind, wc.status,
	wc.program_workout_id, wc.program_exercise_id, wc.catalog_id, wc.exercise_name,
	COALESCE(wc.from_reps, 0), wc.from_weight, COALESCE(wc.to_reps, 0), wc.to_weight,
	wc.workouts, wc.revision, wc.created_at, wc.updated_at`

func scanWeeklyChange(row pgx.CollectableRow) (model.WeeklyChange, error) {
	var c model.WeeklyChange
	err := row.Scan(&c.ID, &c.WeekStart, &c.Kind, &c.Status,
		&c.ProgramWorkoutID, &c.ProgramExerciseID, &c.CatalogID, &c.ExerciseName,
		&c.From.TargetReps, &c.From.TargetWeight, &c.To.TargetReps, &c.To.TargetWeight,
		&c.Workouts, &c.Revision, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func (r *weeklyChangeDAO) Timezone(ctx context.Context, userID uuid.UUID) (string, error) {
	return trainingTimezone(ctx, r.pool, userID)
}

func (r *weeklyChangeDAO) List(ctx context.Context, userID uuid.UUID, from, to string, kinds []string) ([]model.WeeklyChange, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+weeklyChangeColumns+`
		FROM weekly_changes wc
		WHERE wc.user_id=$1 AND wc.week_start BETWEEN $2::date AND $3::date AND wc.kind = ANY($4)
		ORDER BY wc.week_start, wc.created_at, wc.exercise_name, wc.id`, userID, from, to, kinds)
	if err != nil {
		return nil, fmt.Errorf("querying weekly changes: %w", err)
	}
	changes, err := pgx.CollectRows(rows, scanWeeklyChange)
	if err != nil {
		return nil, fmt.Errorf("reading weekly changes: %w", err)
	}
	if changes == nil {
		changes = []model.WeeklyChange{}
	}
	return changes, nil
}

// begin opens a transaction holding the locks a program save holds, in the
// same order, because a change writes both the program and its schedule.
func (r *weeklyChangeDAO) begin(ctx context.Context, userID uuid.UUID) (pgx.Tx, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("beginning weekly change: %w", err)
	}
	for _, namespace := range []string{programLockNamespace, scheduleLockNamespace} {
		if err := lockUserDomain(ctx, tx, namespace, userID); err != nil {
			return nil, errors.Join(err, tx.Rollback(ctx))
		}
	}
	return tx, nil
}

func (r *weeklyChangeDAO) Answer(ctx context.Context, userID uuid.UUID, request model.AnswerWeeklyChangesRequest, now time.Time, record model.IdempotencyRecord) (*model.WeeklyChangesResponse, error) {
	tx, err := r.begin(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var replay model.WeeklyChangesResponse
	if found, err := findIdempotency(ctx, tx, userID, record.Scope, record.OperationKey, record.RequestHash, &replay); err != nil {
		return nil, err
	} else if found {
		return &replay, nil
	}

	liftAnswers := request.Lifts()
	exerciseIDs := make([]uuid.UUID, len(liftAnswers))
	for i := range liftAnswers {
		exerciseIDs[i] = liftAnswers[i].ProgramExerciseID
	}
	weekEnd, err := shiftDate(request.WeekStart, 6)
	if err != nil {
		return nil, err
	}
	// The lighter week first: it is checked against the revisions the app read,
	// and a lift change in the same request moves those on. The sets it removes
	// take their target from the kept ones when they come back, so nothing is
	// lost by removing them before the lifts are written.
	lighter, err := applyLighterWeek(ctx, tx, userID, request, weekEnd, now)
	if err != nil {
		return nil, err
	}
	// A request that only answers a lighter week reads nothing about lifts.
	var lifts map[uuid.UUID]model.ProgramLift
	if len(exerciseIDs) > 0 {
		if lifts, err = applyLiftTargets(ctx, tx, userID, request.WeekStart, weekEnd, liftAnswers, exerciseIDs, now); err != nil {
			return nil, err
		}
	}
	changes, err := insertWeeklyChanges(ctx, tx, userID, request, lifts, lighter)
	if err != nil {
		return nil, err
	}
	response := &model.WeeklyChangesResponse{WeeklyChanges: changes}
	if err := insertIdempotency(ctx, tx, userID, record, response); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("committing weekly changes: %w", err)
	}
	return response, nil
}

// applyLiftTargets writes the targets of the accepted lift answers and returns
// the program exercises every answer names.
func applyLiftTargets(ctx context.Context, tx pgx.Tx, userID uuid.UUID, weekStart, weekEnd string, answers []model.WeeklyChangeAnswer, exerciseIDs []uuid.UUID, now time.Time) (map[uuid.UUID]model.ProgramLift, error) {
	if err := refuseAnsweredLifts(ctx, tx, userID, weekStart, exerciseIDs); err != nil {
		return nil, err
	}
	lifts, err := loadProgramLifts(ctx, tx, userID, exerciseIDs)
	if err != nil {
		return nil, err
	}
	for _, id := range exerciseIDs {
		if _, ok := lifts[id]; !ok {
			return nil, &model.NotFoundError{Message: "program exercise not found"}
		}
	}
	sets, err := loadPlannedLiftSets(ctx, tx, userID, exerciseIDs, weekStart, now)
	if err != nil {
		return nil, err
	}
	writes, err := model.PlanLiftTargets(answers, lifts, sets, weekEnd)
	if err != nil {
		return nil, err
	}
	return lifts, storeLiftTargets(ctx, tx, userID, writes)
}

func (r *weeklyChangeDAO) Undo(ctx context.Context, userID, changeID uuid.UUID, expectedRevision int64, now time.Time, record model.IdempotencyRecord) (*model.WeeklyChange, error) {
	tx, err := r.begin(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var replay model.WeeklyChange
	if found, err := findIdempotency(ctx, tx, userID, record.Scope, record.OperationKey, record.RequestHash, &replay); err != nil {
		return nil, err
	} else if found {
		return &replay, nil
	}
	rows, err := tx.Query(ctx, `SELECT `+weeklyChangeColumns+` FROM weekly_changes wc WHERE wc.id=$1 AND wc.user_id=$2`, changeID, userID)
	if err != nil {
		return nil, fmt.Errorf("querying weekly change: %w", err)
	}
	change, err := pgx.CollectExactlyOneRow(rows, scanWeeklyChange)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &model.NotFoundError{Message: "weekly change not found"}
	}
	if err != nil {
		return nil, fmt.Errorf("reading weekly change: %w", err)
	}
	if change.Revision != expectedRevision {
		return nil, &model.ConflictError{Message: "weekly change revision conflict", Expected: expectedRevision, Actual: change.Revision, Authoritative: change}
	}
	weekEnd, err := shiftDate(change.WeekStart, 6)
	if err != nil {
		return nil, err
	}
	today, _, err := athleteToday(ctx, tx, userID, now)
	if err != nil {
		return nil, err
	}
	if today > weekEnd {
		return nil, &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonWeekOver, Message: "that week is over", ProgramExerciseID: change.ProgramExerciseID}
	}
	if change.Status == model.WeeklyChangeAccepted {
		undo := undoLiftTarget
		if change.Kind == model.WeeklyChangeKindLighterWeek {
			undo = undoLighterWeek
		}
		if err := undo(ctx, tx, userID, change, weekEnd, now); err != nil {
			return nil, err
		}
	}
	if err := tx.QueryRow(ctx, `
		UPDATE weekly_changes SET status=$3, revision=revision+1, updated_at=now()
		WHERE id=$1 AND user_id=$2
		RETURNING status, revision, updated_at`, changeID, userID, model.WeeklyChangeUndone,
	).Scan(&change.Status, &change.Revision, &change.UpdatedAt); err != nil {
		return nil, fmt.Errorf("undoing weekly change: %w", err)
	}
	record.ResourceID, record.ResourceRevision = &change.ID, &change.Revision
	if err := insertIdempotency(ctx, tx, userID, record, change); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("committing weekly change undo: %w", err)
	}
	return &change, nil
}

func undoLiftTarget(ctx context.Context, tx pgx.Tx, userID uuid.UUID, change model.WeeklyChange, weekEnd string, now time.Time) error {
	gone := &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonNotPlanned, Message: "the exercise is no longer in the program", ProgramExerciseID: change.ProgramExerciseID}
	if change.ProgramExerciseID == nil {
		return gone
	}
	ids := []uuid.UUID{*change.ProgramExerciseID}
	lifts, err := loadProgramLifts(ctx, tx, userID, ids)
	if err != nil {
		return err
	}
	lift, ok := lifts[ids[0]]
	if !ok {
		return gone
	}
	sets, err := loadPlannedLiftSets(ctx, tx, userID, ids, change.WeekStart, now)
	if err != nil {
		return err
	}
	writes, err := model.PlanLiftUndo(change, lift, sets, weekEnd)
	if err != nil {
		return err
	}
	return storeLiftTargets(ctx, tx, userID, writes)
}

// refuseAnsweredLifts answers with a conflict when one of the exercises
// already has an answer for the week that was not undone.
func refuseAnsweredLifts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, weekStart string, exerciseIDs []uuid.UUID) error {
	var answered uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT program_exercise_id FROM weekly_changes
		WHERE user_id=$1 AND week_start=$2::date AND program_exercise_id = ANY($3) AND status <> 'undone'
		ORDER BY program_exercise_id LIMIT 1`, userID, weekStart, exerciseIDs).Scan(&answered)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking answered weekly changes: %w", err)
	}
	return &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonAlreadyAnswered, Message: "this change was already answered", ProgramExerciseID: &answered}
}

func loadProgramLifts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, exerciseIDs []uuid.UUID) (map[uuid.UUID]model.ProgramLift, error) {
	// A timed exercise has no reps; it reads as zero and matches no change.
	rows, err := tx.Query(ctx, `
		SELECT p.id, pw.id, pe.id, pe.catalog_id, pe.name, COALESCE(pe.target_reps, 0), pe.target_weight
		FROM program_exercises pe
		JOIN program_workouts pw ON pw.id=pe.program_workout_id
		JOIN programs p ON p.id=pw.program_id
		WHERE p.user_id=$1 AND pe.id = ANY($2)`, userID, exerciseIDs)
	if err != nil {
		return nil, fmt.Errorf("querying program lifts: %w", err)
	}
	lifts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.ProgramLift, error) {
		var lift model.ProgramLift
		err := row.Scan(&lift.ProgramID, &lift.ProgramWorkoutID, &lift.ExerciseID, &lift.CatalogID, &lift.Name, &lift.Target.TargetReps, &lift.Target.TargetWeight)
		return lift, err
	})
	if err != nil {
		return nil, fmt.Errorf("reading program lifts: %w", err)
	}
	byID := make(map[uuid.UUID]model.ProgramLift, len(lifts))
	for _, lift := range lifts {
		byID[lift.ExerciseID] = lift
	}
	return byID, nil
}

// startedWorkout selects a workout (alias sw) the athlete has begun: an
// active or completed session, or any logged set. A missed or skipped one has
// not started.
const startedWorkout = `(EXISTS (SELECT 1 FROM workout_sessions begun WHERE begun.scheduled_workout_id=sw.id AND begun.status IN ('active','completed')) OR ` + hasLoggedSets + `)`

func loadPlannedLiftSets(ctx context.Context, tx pgx.Tx, userID uuid.UUID, exerciseIDs []uuid.UUID, weekStart string, now time.Time) ([]model.PlannedLiftSet, error) {
	today, _, err := athleteToday(ctx, tx, userID, now)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT ss.id, sw.id, ss.program_exercise_id, to_char(sw.date, 'YYYY-MM-DD'),
		       sw.date >= $4::date AND `+unstartedPlanned+` AND NOT `+startedWorkout+`,
		       `+startedWorkout+`,
		       COALESCE(ss.target_reps, 0), ss.target_weight
		FROM scheduled_workouts sw
		JOIN scheduled_sets ss ON ss.scheduled_workout_id=sw.id
		WHERE sw.user_id=$1 AND sw.date >= $3::date AND ss.program_exercise_id = ANY($2)
		ORDER BY sw.date, ss.exercise_order, ss.set_index`, userID, exerciseIDs, weekStart, today)
	if err != nil {
		return nil, fmt.Errorf("querying planned lift sets: %w", err)
	}
	sets, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.PlannedLiftSet, error) {
		var set model.PlannedLiftSet
		err := row.Scan(&set.SetID, &set.WorkoutID, &set.ExerciseID, &set.Date, &set.Open, &set.Started, &set.Target.TargetReps, &set.Target.TargetWeight)
		return set, err
	})
	if err != nil {
		return nil, fmt.Errorf("reading planned lift sets: %w", err)
	}
	return sets, nil
}

// storeLiftTargets writes each table in one statement and advances the
// revision of every workout and program it changed.
func storeLiftTargets(ctx context.Context, tx pgx.Tx, userID uuid.UUID, writes *model.LiftTargetWrites) error {
	if len(writes.Sets) > 0 {
		ids, reps, weights := liftTargetColumns(writes.Sets)
		if _, err := tx.Exec(ctx, `
			UPDATE scheduled_sets ss SET target_reps=new.reps, target_weight=new.weight
			FROM unnest($2::uuid[], $3::int[], $4::float8[]) AS new(id, reps, weight), scheduled_workouts sw
			WHERE ss.id=new.id AND sw.id=ss.scheduled_workout_id AND sw.user_id=$1`, userID, ids, reps, weights); err != nil {
			return fmt.Errorf("writing planned lift targets: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE scheduled_workouts SET revision=revision+1, updated_at=now()
			WHERE user_id=$1 AND id = ANY($2)`, userID, keysOf(writes.Workouts)); err != nil {
			return fmt.Errorf("advancing changed workouts: %w", err)
		}
	}
	if len(writes.Exercises) > 0 {
		ids, reps, weights := liftTargetColumns(writes.Exercises)
		if _, err := tx.Exec(ctx, `
			UPDATE program_exercises pe SET target_reps=new.reps, target_weight=new.weight
			FROM unnest($2::uuid[], $3::int[], $4::float8[]) AS new(id, reps, weight), program_workouts pw, programs p
			WHERE pe.id=new.id AND pw.id=pe.program_workout_id AND p.id=pw.program_id AND p.user_id=$1`, userID, ids, reps, weights); err != nil {
			return fmt.Errorf("writing program lift targets: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE programs SET revision=revision+1, updated_at=now()
			WHERE user_id=$1 AND id = ANY($2)`, userID, keysOf(writes.Programs)); err != nil {
			return fmt.Errorf("advancing changed programs: %w", err)
		}
	}
	return nil
}

func liftTargetColumns(targets map[uuid.UUID]model.LiftTarget) (ids []uuid.UUID, reps []int32, weights []*float64) {
	for id, target := range targets {
		ids = append(ids, id)
		reps = append(reps, int32(target.TargetReps)) //nolint:gosec // validated to 1..100
		weights = append(weights, target.TargetWeight)
	}
	return ids, reps, weights
}

func keysOf(set map[uuid.UUID]bool) []uuid.UUID {
	keys := make([]uuid.UUID, 0, len(set))
	for id := range set {
		keys = append(keys, id)
	}
	return keys
}

// insertWeeklyChanges stores one row per answer and returns them in the order
// of the request.
func insertWeeklyChanges(ctx context.Context, tx pgx.Tx, userID uuid.UUID, request model.AnswerWeeklyChangesRequest, lifts map[uuid.UUID]model.ProgramLift, lighter lighterWeekRow) ([]model.WeeklyChange, error) {
	batch := &pgx.Batch{}
	for _, answer := range request.Changes {
		if answer.Kind == model.WeeklyChangeKindLighterWeek {
			batch.Queue(`
				INSERT INTO weekly_changes AS wc (user_id, week_start, kind, status, exercise_name, workouts, removed_sets)
				VALUES ($1,$2::date,$3,$4,'',$5::jsonb,$6::jsonb)
				RETURNING `+weeklyChangeColumns, userID, request.WeekStart, answer.Kind, answer.Answer, lighter.workouts, lighter.removedSets)
			continue
		}
		lift := lifts[answer.ProgramExerciseID]
		batch.Queue(`
			INSERT INTO weekly_changes AS wc (user_id, week_start, kind, status, program_workout_id,
			       program_exercise_id, catalog_id, exercise_name, from_reps, from_weight, to_reps, to_weight)
			VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			RETURNING `+weeklyChangeColumns, userID, request.WeekStart, answer.Kind, answer.Answer, lift.ProgramWorkoutID,
			lift.ExerciseID, lift.CatalogID, lift.Name, answer.From.TargetReps, answer.From.TargetWeight, answer.To.TargetReps, answer.To.TargetWeight)
	}
	results := tx.SendBatch(ctx, batch)
	changes := make([]model.WeeklyChange, 0, len(request.Changes))
	for range request.Changes {
		rows, err := results.Query()
		if err == nil {
			var change model.WeeklyChange
			if change, err = pgx.CollectExactlyOneRow(rows, scanWeeklyChange); err == nil {
				changes = append(changes, change)
				continue
			}
		}
		return nil, errors.Join(fmt.Errorf("storing weekly change: %w", err), results.Close())
	}
	if err := results.Close(); err != nil {
		return nil, fmt.Errorf("storing weekly changes: %w", err)
	}
	return changes, nil
}

// followProgramSave keeps the week's answers with their exercises after a
// save rewrote a unit, which deletes its exercise rows and so clears the
// answers' reference to them. It also gives an accepted weight the program
// does not hold back to the week's open workouts, which the save laid out
// again from the program. `from` is the first date the save may change.
func followProgramSave(ctx context.Context, tx pgx.Tx, userID uuid.UUID, program *model.Program, from string) error {
	unitIDs := make([]uuid.UUID, len(program.Workouts))
	for i := range program.Workouts {
		unitIDs[i] = program.Workouts[i].ID
	}
	rows, err := tx.Query(ctx, `
		SELECT `+weeklyChangeColumns+`
		FROM weekly_changes wc
		WHERE wc.user_id=$1 AND wc.program_exercise_id IS NULL AND wc.status <> 'undone'
		  AND wc.program_workout_id = ANY($2) AND wc.week_start + 6 >= $3::date
		ORDER BY wc.week_start, wc.created_at, wc.id`, userID, unitIDs, from)
	if err != nil {
		return fmt.Errorf("querying weekly changes to keep: %w", err)
	}
	changes, err := pgx.CollectRows(rows, scanWeeklyChange)
	if err != nil {
		return fmt.Errorf("reading weekly changes to keep: %w", err)
	}
	matched := model.MatchWeeklyChanges(changes, program.Workouts)
	if len(matched) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, change := range changes {
		exercise, ok := matched[change.ID]
		if !ok {
			continue
		}
		batch.Queue(`UPDATE weekly_changes SET program_exercise_id=$3 WHERE id=$1 AND user_id=$2`, change.ID, userID, exercise.ID)
		if change.Status != model.WeeklyChangeAccepted || change.To.TargetWeight == nil || exercise.TargetWeight != nil {
			continue
		}
		batch.Queue(`
			UPDATE scheduled_sets ss SET target_weight=$5
			FROM scheduled_workouts sw
			WHERE sw.id=ss.scheduled_workout_id AND sw.user_id=$1 AND ss.program_exercise_id=$2
			  AND sw.date BETWEEN GREATEST($3::date, $6::date) AND $3::date + 6
			  AND ss.target_reps=$4 AND ss.target_weight IS NULL
			  AND `+unstartedPlanned+` AND NOT `+startedWorkout,
			userID, exercise.ID, change.WeekStart, change.To.TargetReps, *change.To.TargetWeight, from)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("keeping weekly changes after a program save: %w", err)
	}
	return nil
}
