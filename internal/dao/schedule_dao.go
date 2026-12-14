package dao

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type ScheduleDAO interface {
	List(ctx context.Context, userID uuid.UUID, from, to string) ([]model.ScheduledWorkout, error)
	Get(ctx context.Context, userID, workoutID uuid.UUID) (*model.ScheduledWorkout, error)
	Create(ctx context.Context, userID uuid.UUID, workouts []model.ScheduledWorkout) error
	ReplaceSnapshot(ctx context.Context, userID uuid.UUID, workout *model.ScheduledWorkout, expectedRevision int64) error
	UpdateOutcome(ctx context.Context, userID uuid.UUID, workout *model.ScheduledWorkout, expectedRevision int64) error
	UpdateSetTarget(ctx context.Context, userID, workoutID, setID uuid.UUID, target model.PatchScheduledSetTargetRequest) error
	DeleteUnstartedRange(ctx context.Context, userID uuid.UUID, from, to string) ([]uuid.UUID, error)
	Delete(ctx context.Context, userID, workoutID uuid.UUID) error
}

type IdempotentScheduleDAO interface {
	// MaterializeIdempotent and RegenerateIdempotent receive the program's
	// layout sessions. placement is non-nil when the program had no weekdays
	// and must be stored as placed in the same transaction.
	MaterializeIdempotent(ctx context.Context, userID, programID uuid.UUID, expectedRevision int64, through string, placement []model.ProgramWorkout, workouts []model.ScheduledWorkout, record model.IdempotencyRecord) ([]model.ScheduledWorkout, bool, error)
	RegenerateIdempotent(ctx context.Context, userID, programID uuid.UUID, expectedRevision int64, from, to string, placement []model.ProgramWorkout, workouts []model.ScheduledWorkout, response *model.RegenerateScheduleResponse, record model.IdempotencyRecord) (*model.RegenerateScheduleResponse, bool, error)
	RecoverIdempotent(ctx context.Context, userID uuid.UUID, date string, record model.IdempotencyRecord) (*model.ScheduledWorkout, bool, error)
}

func (r *scheduleDAO) UpdateOutcome(ctx context.Context, userID uuid.UUID, w *model.ScheduledWorkout, expectedRevision int64) error {
	err := r.pool.QueryRow(ctx, `
		UPDATE scheduled_workouts SET status=$3, finalized_at=$4,
		       resolution=CASE WHEN $3='missed' THEN resolution END,
		       resolved_at=CASE WHEN $3='missed' THEN resolved_at END,
		       revision=revision+1, updated_at=now()
		WHERE id=$1 AND user_id=$2 AND revision=$5
		RETURNING revision, updated_at`, w.ID, userID, w.Status, w.FinalizedAt,
		expectedRevision).Scan(&w.Revision, &w.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		current, getErr := r.Get(ctx, userID, w.ID)
		if getErr != nil {
			return getErr
		}
		return &model.ConflictError{Message: "scheduled workout revision conflict", Expected: expectedRevision, Actual: current.Revision, Authoritative: current}
	}
	if err != nil {
		return fmt.Errorf("updating scheduled workout outcome: %w", err)
	}
	return nil
}

type scheduleDAO struct {
	pool *pgxpool.Pool
}

func NewScheduleDAO(pool *pgxpool.Pool) ScheduleDAO {
	return &scheduleDAO{pool: pool}
}

// scheduledWorkoutColumns reads a scheduled unit with its sport snapshot and,
// for a sport session, the activity that completed it. Queries alias the
// table as sw and append scheduledWorkoutJoin.
const scheduledWorkoutColumns = `sw.id, sw.program_id, sw.program_workout_id, to_char(sw.date, 'YYYY-MM-DD'),
		       sw.name, sw.sequence_position, sw.status, sw.finalized_at, sw.resolution, sw.resolved_at, sw.revision, sw.created_at, sw.updated_at,
		       sw.kind, sw.sport_id, sw.sport_name, sw.target_duration_minutes, sw.target_distance_meters, sw.sport_notes, sw.sport_intensity,
		       sa.id, to_char(sa.date, 'YYYY-MM-DD')`

const scheduledWorkoutJoin = `LEFT JOIN sport_activities sa ON sa.scheduled_workout_id = sw.id`

// scanScheduledWorkout scans scheduledWorkoutColumns into w.
func scanScheduledWorkout(row rowScanner, w *model.ScheduledWorkout) error {
	var (
		sport      scannedSport
		activityID *uuid.UUID
		performed  *string
	)
	if err := row.Scan(&w.ID, &w.ProgramID, &w.ProgramWorkoutID, &w.Date,
		&w.Name, &w.SequencePosition, &w.Status, &w.FinalizedAt, &w.Resolution, &w.ResolvedAt, &w.Revision,
		&w.CreatedAt, &w.UpdatedAt,
		&w.Kind, &sport.ID, &sport.Name, &sport.DurationMinutes, &sport.DistanceMeters, &sport.Notes, &sport.Intensity,
		&activityID, &performed); err != nil {
		return err
	}
	w.Kind = model.NormalizeUnitKind(w.Kind)
	if target := sport.target(); target != nil && w.Kind == model.UnitKindSport {
		w.Sport = &model.ScheduledSport{SportTarget: *target, SportActivityID: activityID, PerformedDate: performed}
	}
	return nil
}

func (r *scheduleDAO) List(ctx context.Context, userID uuid.UUID, from, to string) ([]model.ScheduledWorkout, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+scheduledWorkoutColumns+`
		FROM scheduled_workouts sw
		`+scheduledWorkoutJoin+`
		WHERE sw.user_id=$1 AND sw.date BETWEEN $2 AND $3
		ORDER BY sw.date, sw.created_at`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("querying scheduled workouts: %w", err)
	}
	defer rows.Close()

	workouts := []model.ScheduledWorkout{}
	for rows.Next() {
		var w model.ScheduledWorkout
		if err := scanScheduledWorkout(rows, &w); err != nil {
			return nil, fmt.Errorf("scanning scheduled workout: %w", err)
		}
		workouts = append(workouts, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating scheduled workouts: %w", err)
	}
	if err := r.loadListSets(ctx, userID, workouts); err != nil {
		return nil, err
	}
	return workouts, nil
}

// The list's set reads. $1 is the user; the caller adds a WHERE clause that
// picks the workouts, then the order.
const (
	listRequiredSetsSelect = `
		SELECT ss.scheduled_workout_id, ss.id, ss.program_exercise_id, ss.catalog_id,
		       ss.exercise_name, ss.exercise_category, ss.exercise_modality,
		       ss.exercise_order, ss.set_index, ss.target_reps, ss.target_weight,
		       ss.target_duration_seconds, ss.rest_seconds, ss.notes, ss.superset_group,
		       (sl.id IS NOT NULL), sl.id, sl.actual_reps, sl.actual_weight, sl.duration_seconds
		FROM scheduled_sets ss
		JOIN scheduled_workouts sw ON sw.id=ss.scheduled_workout_id AND sw.user_id=$1
		LEFT JOIN LATERAL (
			SELECT candidate.id, candidate.actual_reps, candidate.actual_weight, candidate.duration_seconds
			FROM set_logs candidate
			JOIN workout_sessions ws ON ws.id=candidate.workout_session_id AND ws.user_id=$1
			WHERE ws.scheduled_workout_id=sw.id AND candidate.scheduled_set_id=ss.id AND candidate.completed=true
			ORDER BY candidate.logged_at DESC, candidate.id DESC
			LIMIT 1
		) sl ON true`
	listRequiredSetsOrder = `ORDER BY sw.date, sw.created_at, ss.exercise_order, ss.set_index`
	listExtraSetsSelect   = `
		SELECT ws.scheduled_workout_id, sl.id, sl.scheduled_set_id, sl.exercise_id,
		       sl.is_extra, sl.exercise_name, sl.exercise_category, sl.exercise_modality,
		       sl.set_index, sl.target_reps, sl.target_weight, sl.actual_reps,
		       sl.actual_weight, sl.duration_seconds, sl.completed, sl.operation_key, sl.revision
		FROM set_logs sl
		JOIN workout_sessions ws ON ws.id=sl.workout_session_id AND ws.user_id=$1`
	listExtraSetsOrder = `ORDER BY ws.date, ws.created_at, sl.logged_at`
)

func (r *scheduleDAO) loadListSets(ctx context.Context, userID uuid.UUID, workouts []model.ScheduledWorkout) error {
	ids := make([]uuid.UUID, len(workouts))
	index := make(map[uuid.UUID]int, len(workouts))
	for i := range workouts {
		ids[i] = workouts[i].ID
		index[workouts[i].ID] = i
		workouts[i].RequiredSets = []model.ScheduledSet{}
		workouts[i].ExtraSets = []model.PerformedSet{}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := r.pool.Query(ctx, listRequiredSetsSelect+`
		WHERE ss.scheduled_workout_id = ANY($2::uuid[])
		`+listRequiredSetsOrder, userID, ids)
	if err != nil {
		return fmt.Errorf("querying scheduled sets: %w", err)
	}
	if err := scanListRequiredSets(rows, workouts, index); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	extraRows, err := r.pool.Query(ctx, listExtraSetsSelect+`
		WHERE ws.scheduled_workout_id = ANY($2::uuid[]) AND sl.is_extra=true
		`+listExtraSetsOrder, userID, ids)
	if err != nil {
		return fmt.Errorf("querying extra sets: %w", err)
	}
	defer extraRows.Close()
	return scanListExtraSets(extraRows, workouts, index)
}

// scanListRequiredSets appends each row's set to its workout. A row for a
// workout outside index is skipped: a read that selects sets by date range
// can see a session created after the workouts were read.
func scanListRequiredSets(rows pgx.Rows, workouts []model.ScheduledWorkout, index map[uuid.UUID]int) error {
	for rows.Next() {
		var workoutID uuid.UUID
		var set model.ScheduledSet
		if err := rows.Scan(&workoutID, &set.ID, &set.ProgramExerciseID, &set.CatalogID, &set.ExerciseName, &set.ExerciseCategory, &set.ExerciseModality, &set.ExerciseOrder, &set.SetIndex, &set.TargetReps, &set.TargetWeight, &set.TargetDurationSeconds, &set.RestSeconds, &set.Notes, &set.SupersetGroup, &set.Checked, &set.PerformedSetID, &set.ActualReps, &set.ActualWeight, &set.ActualDurationSeconds); err != nil {
			return fmt.Errorf("scanning scheduled set: %w", err)
		}
		if i, ok := index[workoutID]; ok {
			workouts[i].RequiredSets = append(workouts[i].RequiredSets, set)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating scheduled sets: %w", err)
	}
	return nil
}

// scanListExtraSets is scanListRequiredSets for extra sets.
func scanListExtraSets(rows pgx.Rows, workouts []model.ScheduledWorkout, index map[uuid.UUID]int) error {
	for rows.Next() {
		var workoutID uuid.UUID
		var set model.PerformedSet
		if err := rows.Scan(&workoutID, &set.ID, &set.ScheduledSetID, &set.ExerciseID, &set.IsExtra, &set.ExerciseName, &set.ExerciseCategory, &set.ExerciseModality, &set.SetIndex, &set.TargetReps, &set.TargetWeight, &set.ActualReps, &set.ActualWeight, &set.DurationSeconds, &set.Completed, &set.OperationKey, &set.Revision); err != nil {
			return fmt.Errorf("scanning extra set: %w", err)
		}
		if i, ok := index[workoutID]; ok {
			workouts[i].ExtraSets = append(workouts[i].ExtraSets, set)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating extra sets: %w", err)
	}
	return nil
}

func (r *scheduleDAO) Get(ctx context.Context, userID, workoutID uuid.UUID) (*model.ScheduledWorkout, error) {
	w := &model.ScheduledWorkout{}
	err := scanScheduledWorkout(r.pool.QueryRow(ctx, `
		SELECT `+scheduledWorkoutColumns+`
		FROM scheduled_workouts sw
		`+scheduledWorkoutJoin+`
		WHERE sw.id=$1 AND sw.user_id=$2`, workoutID, userID), w)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &model.NotFoundError{Message: "scheduled workout not found"}
	}
	if err != nil {
		return nil, fmt.Errorf("querying scheduled workout: %w", err)
	}
	if err := r.loadSets(ctx, userID, w); err != nil {
		return nil, err
	}
	return w, nil
}

func (r *scheduleDAO) loadSets(ctx context.Context, userID uuid.UUID, w *model.ScheduledWorkout) error {
	rows, err := r.pool.Query(ctx, `
		SELECT ss.id, ss.program_exercise_id, ss.catalog_id, ss.exercise_name,
		       ss.exercise_category, ss.exercise_modality, ss.exercise_order,
		       ss.set_index, ss.target_reps, ss.target_weight,
		       ss.target_duration_seconds, ss.rest_seconds, ss.notes, ss.superset_group,
		       (sl.id IS NOT NULL) AS checked, sl.id,
		       sl.actual_reps, sl.actual_weight, sl.duration_seconds
		FROM scheduled_sets ss
		JOIN scheduled_workouts sw ON sw.id=ss.scheduled_workout_id AND sw.user_id=$1
		LEFT JOIN LATERAL (
			SELECT candidate.id, candidate.actual_reps, candidate.actual_weight, candidate.duration_seconds
			FROM set_logs candidate
			JOIN workout_sessions ws ON ws.id=candidate.workout_session_id AND ws.user_id=$1
			WHERE ws.scheduled_workout_id=sw.id AND candidate.scheduled_set_id=ss.id AND candidate.completed=true
			ORDER BY candidate.logged_at DESC, candidate.id DESC
			LIMIT 1
		) sl ON true
		WHERE ss.scheduled_workout_id=$2
		ORDER BY ss.exercise_order, ss.set_index`, userID, w.ID)
	if err != nil {
		return fmt.Errorf("querying scheduled sets: %w", err)
	}
	defer rows.Close()
	w.RequiredSets = []model.ScheduledSet{}
	for rows.Next() {
		var s model.ScheduledSet
		if err := rows.Scan(
			&s.ID, &s.ProgramExerciseID, &s.CatalogID, &s.ExerciseName,
			&s.ExerciseCategory, &s.ExerciseModality, &s.ExerciseOrder, &s.SetIndex,
			&s.TargetReps, &s.TargetWeight, &s.TargetDurationSeconds, &s.RestSeconds,
			&s.Notes, &s.SupersetGroup, &s.Checked, &s.PerformedSetID, &s.ActualReps,
			&s.ActualWeight, &s.ActualDurationSeconds,
		); err != nil {
			return fmt.Errorf("scanning scheduled set: %w", err)
		}
		w.RequiredSets = append(w.RequiredSets, s)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating scheduled sets: %w", err)
	}

	extraRows, err := r.pool.Query(ctx, `
		SELECT sl.id, sl.scheduled_set_id, sl.exercise_id, sl.is_extra,
		       sl.exercise_name, sl.exercise_category, sl.exercise_modality,
		       sl.set_index, sl.target_reps, sl.target_weight, sl.actual_reps,
		       sl.actual_weight, sl.duration_seconds, sl.completed,
		       sl.operation_key, sl.revision
		FROM set_logs sl
		JOIN workout_sessions ws ON ws.id=sl.workout_session_id AND ws.user_id=$1
		WHERE ws.scheduled_workout_id=$2 AND sl.is_extra=true
		ORDER BY ws.created_at, sl.logged_at`, userID, w.ID)
	if err != nil {
		return fmt.Errorf("querying extra sets: %w", err)
	}
	defer extraRows.Close()
	w.ExtraSets = []model.PerformedSet{}
	for extraRows.Next() {
		var s model.PerformedSet
		if err := scanPerformedSet(extraRows, &s); err != nil {
			return fmt.Errorf("scanning extra set: %w", err)
		}
		w.ExtraSets = append(w.ExtraSets, s)
	}
	return extraRows.Err()
}

func (r *scheduleDAO) UpdateSetTarget(ctx context.Context, userID, workoutID, setID uuid.UUID, target model.PatchScheduledSetTargetRequest) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning scheduled set target update: %w", err)
	}
	defer tx.Rollback(ctx)
	var revision int64
	err = tx.QueryRow(ctx, `SELECT revision FROM scheduled_workouts WHERE id=$1 AND user_id=$2 FOR UPDATE`, workoutID, userID).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return &model.NotFoundError{Message: "scheduled workout not found"}
	}
	if err != nil {
		return fmt.Errorf("locking scheduled workout: %w", err)
	}
	if revision != target.ExpectedRevision {
		return &model.ConflictError{Message: "scheduled workout revision conflict", Expected: target.ExpectedRevision, Actual: revision}
	}
	result, err := tx.Exec(ctx, `
		UPDATE scheduled_sets ss SET target_reps=$4, target_weight=$5,
		       target_duration_seconds=$6, rest_seconds=$7, notes=$8
		FROM scheduled_workouts sw
		WHERE ss.id=$1 AND ss.scheduled_workout_id=$2 AND sw.id=$2 AND sw.user_id=$3`,
		setID, workoutID, userID, target.TargetReps, target.TargetWeight,
		target.TargetDurationSeconds, target.RestSeconds, target.Notes)
	if err != nil {
		return fmt.Errorf("updating scheduled set target: %w", err)
	}
	if result.RowsAffected() == 0 {
		return &model.NotFoundError{Message: "scheduled set not found"}
	}
	if _, err := tx.Exec(ctx, `UPDATE scheduled_workouts SET revision=revision+1, updated_at=now() WHERE id=$1 AND user_id=$2`, workoutID, userID); err != nil {
		return fmt.Errorf("advancing scheduled workout revision: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing scheduled set target update: %w", err)
	}
	return nil
}

func (r *scheduleDAO) Create(ctx context.Context, userID uuid.UUID, workouts []model.ScheduledWorkout) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning schedule create: %w", err)
	}
	defer tx.Rollback(ctx)
	for i := range workouts {
		w := &workouts[i]
		err := tx.QueryRow(ctx, `
			INSERT INTO scheduled_workouts (
				user_id, program_id, program_workout_id, date, name,
				sequence_position, status, finalized_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			RETURNING id, revision, created_at, updated_at`,
			userID, w.ProgramID, w.ProgramWorkoutID, w.Date, w.Name,
			w.SequencePosition, w.Status, w.FinalizedAt,
		).Scan(&w.ID, &w.Revision, &w.CreatedAt, &w.UpdatedAt)
		if err != nil {
			return fmt.Errorf("inserting scheduled workout: %w", err)
		}
		if err := insertScheduledSets(ctx, tx, w.ID, w.RequiredSets); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing schedule create: %w", err)
	}
	return nil
}

func insertScheduledWorkouts(ctx context.Context, tx pgx.Tx, userID uuid.UUID, workouts []model.ScheduledWorkout) error {
	for i := range workouts {
		w := &workouts[i]
		w.Kind = model.NormalizeUnitKind(w.Kind)
		var sport scannedSport
		if w.Sport != nil {
			sport = sportColumns(&w.Sport.SportTarget)
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO scheduled_workouts (user_id, program_id, program_workout_id, date, name, sequence_position, status, finalized_at,
				kind, sport_id, sport_name, target_duration_minutes, target_distance_meters, sport_notes, sport_intensity)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
			RETURNING id, revision, created_at, updated_at`, userID, w.ProgramID, w.ProgramWorkoutID,
			w.Date, w.Name, w.SequencePosition, w.Status, w.FinalizedAt,
			w.Kind, sport.ID, sport.Name, sport.DurationMinutes, sport.DistanceMeters, sport.Notes, sport.Intensity).Scan(&w.ID, &w.Revision, &w.CreatedAt, &w.UpdatedAt)
		if err != nil {
			return fmt.Errorf("inserting scheduled workout: %w", err)
		}
		if err := insertScheduledSets(ctx, tx, w.ID, w.RequiredSets); err != nil {
			return err
		}
	}
	return nil
}

func lockProgramRevision(ctx context.Context, tx pgx.Tx, userID, programID uuid.UUID, expected int64) error {
	var actual int64
	err := tx.QueryRow(ctx, `SELECT revision FROM programs WHERE id=$1 AND user_id=$2 FOR UPDATE`, programID, userID).Scan(&actual)
	if errors.Is(err, pgx.ErrNoRows) {
		return &model.NotFoundError{Message: "program not found"}
	}
	if err != nil {
		return fmt.Errorf("locking program: %w", err)
	}
	if actual != expected {
		return &model.ConflictError{Message: "program revision conflict", Expected: expected, Actual: actual}
	}
	return nil
}

func (r *scheduleDAO) MaterializeIdempotent(ctx context.Context, userID, programID uuid.UUID, expected int64, through string, placement []model.ProgramWorkout, workouts []model.ScheduledWorkout, record model.IdempotencyRecord) ([]model.ScheduledWorkout, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("beginning materialization: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, programLockNamespace, userID); err != nil {
		return nil, false, err
	}
	if err := lockUserDomain(ctx, tx, scheduleLockNamespace, userID); err != nil {
		return nil, false, err
	}
	var replay []model.ScheduledWorkout
	if found, err := findIdempotency(ctx, tx, userID, record.Scope, record.OperationKey, record.RequestHash, &replay); err != nil {
		return nil, false, err
	} else if found {
		return replay, true, nil
	}
	if err := lockProgramRevision(ctx, tx, userID, programID, expected); err != nil {
		return nil, false, err
	}
	if err := insertPlacedSessions(ctx, tx, userID, programID, through, placement, workouts); err != nil {
		return nil, false, err
	}
	if err := insertIdempotency(ctx, tx, userID, record, workouts); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("committing materialization: %w", err)
	}
	return workouts, false, nil
}

func (r *scheduleDAO) RegenerateIdempotent(ctx context.Context, userID, programID uuid.UUID, expected int64, from, to string, placement []model.ProgramWorkout, workouts []model.ScheduledWorkout, response *model.RegenerateScheduleResponse, record model.IdempotencyRecord) (*model.RegenerateScheduleResponse, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("beginning regeneration: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, programLockNamespace, userID); err != nil {
		return nil, false, err
	}
	if err := lockUserDomain(ctx, tx, scheduleLockNamespace, userID); err != nil {
		return nil, false, err
	}
	var replay model.RegenerateScheduleResponse
	if found, err := findIdempotency(ctx, tx, userID, record.Scope, record.OperationKey, record.RequestHash, &replay); err != nil {
		return nil, false, err
	} else if found {
		return &replay, true, nil
	}
	if err := lockProgramRevision(ctx, tx, userID, programID, expected); err != nil {
		return nil, false, err
	}
	var active model.WorkoutSession
	err = tx.QueryRow(ctx, `SELECT id, scheduled_workout_id, to_char(date,'YYYY-MM-DD'), name, status, notes, started_at, completed_at, revision, created_at, updated_at FROM workout_sessions WHERE user_id=$1 AND date BETWEEN $2 AND $3 AND status='active' ORDER BY date, created_at LIMIT 1 FOR UPDATE`, userID, from, to).Scan(&active.ID, &active.ScheduledWorkoutID, &active.Date, &active.Name, &active.Status, &active.Notes, &active.StartedAt, &active.CompletedAt, &active.Revision, &active.CreatedAt, &active.UpdatedAt)
	if err == nil {
		return nil, false, &model.ConflictError{Message: "active session prevents regeneration", Authoritative: &active}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("checking active sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM scheduled_workouts sw WHERE sw.user_id=$1 AND sw.date BETWEEN $2 AND $3 AND sw.status='planned' AND sw.finalized_at IS NULL AND NOT EXISTS (SELECT 1 FROM workout_sessions ws WHERE ws.scheduled_workout_id=sw.id AND ws.status IN ('active','completed'))`, userID, from, to); err != nil {
		return nil, false, fmt.Errorf("deleting unstarted scheduled workouts: %w", err)
	}
	if err := insertPlacedSessions(ctx, tx, userID, programID, to, placement, workouts); err != nil {
		return nil, false, err
	}
	response.ScheduledWorkouts = workouts
	if err := insertIdempotency(ctx, tx, userID, record, response); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("committing regeneration: %w", err)
	}
	return response, false, nil
}

func (r *scheduleDAO) RecoverIdempotent(ctx context.Context, userID uuid.UUID, date string, record model.IdempotencyRecord) (*model.ScheduledWorkout, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("beginning recovery: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, scheduleLockNamespace, userID); err != nil {
		return nil, false, err
	}
	var replay model.ScheduledWorkout
	if found, err := findIdempotency(ctx, tx, userID, record.Scope, record.OperationKey, record.RequestHash, &replay); err != nil {
		return nil, false, err
	} else if found {
		return &replay, true, nil
	}
	var source model.ScheduledWorkout
	err = tx.QueryRow(ctx, `SELECT id, program_id, program_workout_id, to_char(date,'YYYY-MM-DD'), name, sequence_position, status, finalized_at, resolution, resolved_at, revision, created_at, updated_at FROM scheduled_workouts WHERE user_id=$1 AND date <= $2 AND status='missed' AND resolution IS NULL AND kind='exercises' ORDER BY sequence_position NULLS LAST, date LIMIT 1 FOR UPDATE`, userID, date).Scan(&source.ID, &source.ProgramID, &source.ProgramWorkoutID, &source.Date, &source.Name, &source.SequencePosition, &source.Status, &source.FinalizedAt, &source.Resolution, &source.ResolvedAt, &source.Revision, &source.CreatedAt, &source.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, &model.NotFoundError{Message: "no missed workout to recover"}
	}
	if err != nil {
		return nil, false, fmt.Errorf("querying missed workout: %w", err)
	}
	source.RequiredSets = []model.ScheduledSet{}
	source.ExtraSets = []model.PerformedSet{}
	rows, err := tx.Query(ctx, `SELECT program_exercise_id, catalog_id, exercise_name, exercise_category, exercise_modality, exercise_order, set_index, target_reps, target_weight, target_duration_seconds, rest_seconds, notes, superset_group FROM scheduled_sets WHERE scheduled_workout_id=$1 ORDER BY exercise_order,set_index`, source.ID)
	if err != nil {
		return nil, false, fmt.Errorf("querying recovery sets: %w", err)
	}
	for rows.Next() {
		var set model.ScheduledSet
		if err := rows.Scan(&set.ProgramExerciseID, &set.CatalogID, &set.ExerciseName, &set.ExerciseCategory, &set.ExerciseModality, &set.ExerciseOrder, &set.SetIndex, &set.TargetReps, &set.TargetWeight, &set.TargetDurationSeconds, &set.RestSeconds, &set.Notes, &set.SupersetGroup); err != nil {
			rows.Close()
			return nil, false, fmt.Errorf("scanning recovery set: %w", err)
		}
		source.RequiredSets = append(source.RequiredSets, set)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, false, fmt.Errorf("iterating recovery sets: %w", err)
	}
	rows.Close()
	recovered := source
	recovered.ID = uuid.Nil
	recovered.Date = date
	recovered.Status = model.WorkoutStatusPlanned
	recovered.FinalizedAt = nil
	recovered.Resolution = nil
	recovered.ResolvedAt = nil
	recovered.Revision = 0
	// insertScheduledWorkouts mutates its slice, so insert through a named slice.
	created := []model.ScheduledWorkout{recovered}
	if err := insertScheduledWorkouts(ctx, tx, userID, created); err != nil {
		return nil, false, err
	}
	recovered = created[0]
	// Resolve the source in the same transaction so it is never copied again.
	if _, err := tx.Exec(ctx, `
		UPDATE scheduled_workouts
		SET resolution=$3, resolved_at=now(), revision=revision+1, updated_at=now()
		WHERE id=$1 AND user_id=$2`, source.ID, userID, model.ResolutionRecovered); err != nil {
		return nil, false, fmt.Errorf("resolving recovered workout: %w", err)
	}
	record.ResourceID = &recovered.ID
	record.ResourceRevision = &recovered.Revision
	if err := insertIdempotency(ctx, tx, userID, record, &recovered); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("committing recovery: %w", err)
	}
	return &recovered, false, nil
}

func (r *scheduleDAO) ReplaceSnapshot(ctx context.Context, userID uuid.UUID, w *model.ScheduledWorkout, expectedRevision int64) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning scheduled workout update: %w", err)
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `
		UPDATE scheduled_workouts SET name=$3, status=$4, finalized_at=$5,
		       resolution=CASE WHEN $4='missed' THEN resolution END,
		       resolved_at=CASE WHEN $4='missed' THEN resolved_at END,
		       revision=revision+1, updated_at=now()
		WHERE id=$1 AND user_id=$2 AND revision=$6
		RETURNING revision, updated_at`, w.ID, userID, w.Name, w.Status,
		w.FinalizedAt, expectedRevision).Scan(&w.Revision, &w.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		current, getErr := r.Get(ctx, userID, w.ID)
		if getErr != nil {
			return getErr
		}
		return &model.ConflictError{Message: "scheduled workout revision conflict", Expected: expectedRevision, Actual: current.Revision, Authoritative: current}
	}
	if err != nil {
		return fmt.Errorf("updating scheduled workout: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM scheduled_sets WHERE scheduled_workout_id=$1`, w.ID); err != nil {
		return fmt.Errorf("replacing scheduled sets: %w", err)
	}
	if err := insertScheduledSets(ctx, tx, w.ID, w.RequiredSets); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing scheduled workout update: %w", err)
	}
	return nil
}

func insertScheduledSets(ctx context.Context, tx pgx.Tx, workoutID uuid.UUID, sets []model.ScheduledSet) error {
	return insertScheduledSetGroups(ctx, tx, []scheduledSetGroup{{workoutID: workoutID, sets: sets}})
}

// scheduledSetGroup is the required sets of one scheduled workout.
type scheduledSetGroup struct {
	workoutID uuid.UUID
	sets      []model.ScheduledSet
}

// insertScheduledSetGroups stores the required sets of many scheduled
// workouts in one round trip. Laying a program out writes hundreds of sets,
// and one statement per set made a save outlast the client's timeout when the
// database is in another region.
func insertScheduledSetGroups(ctx context.Context, tx pgx.Tx, groups []scheduledSetGroup) error {
	batch := &pgx.Batch{}
	for _, group := range groups {
		for i := range group.sets {
			s := &group.sets[i]
			batch.Queue(`
				INSERT INTO scheduled_sets (
					scheduled_workout_id, program_exercise_id, catalog_id, exercise_name,
					exercise_category, exercise_modality, exercise_order, set_index,
					target_reps, target_weight, target_duration_seconds, rest_seconds, notes, superset_group)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
				group.workoutID, s.ProgramExerciseID, s.CatalogID, s.ExerciseName,
				s.ExerciseCategory, s.ExerciseModality, s.ExerciseOrder, s.SetIndex,
				s.TargetReps, s.TargetWeight, s.TargetDurationSeconds, s.RestSeconds, s.Notes, s.SupersetGroup)
		}
	}
	if batch.Len() == 0 {
		return nil
	}
	results := tx.SendBatch(ctx, batch)
	for _, group := range groups {
		for i := range group.sets {
			if err := results.QueryRow().Scan(&group.sets[i].ID); err != nil {
				_ = results.Close()
				return fmt.Errorf("inserting scheduled set: %w", err)
			}
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("inserting scheduled sets: %w", err)
	}
	return nil
}

func (r *scheduleDAO) DeleteUnstartedRange(ctx context.Context, userID uuid.UUID, from, to string) ([]uuid.UUID, error) {
	rows, err := r.pool.Query(ctx, `
		DELETE FROM scheduled_workouts sw
		WHERE sw.user_id=$1 AND sw.date BETWEEN $2 AND $3
		  AND sw.status='planned' AND sw.finalized_at IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM workout_sessions ws
			WHERE ws.scheduled_workout_id=sw.id AND ws.status IN ('active','completed'))
		RETURNING sw.id`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("deleting unstarted scheduled workouts: %w", err)
	}
	defer rows.Close()
	ids := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning deleted scheduled workout: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Delete removes an owned scheduled workout and everything performed against
// it: linked workout sessions (and, by cascade, their set logs), required sets,
// and the Apple Health export record. A linked sport activity stays in history
// unlinked. The day's participation is recomputed from what remains, so stats
// and the streak no longer count the deleted workout. The caller decides which
// workouts are eligible; an active linked session still blocks deletion here.
func (r *scheduleDAO) Delete(ctx context.Context, userID, workoutID uuid.UUID) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning scheduled workout delete: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, scheduleLockNamespace, userID); err != nil {
		return err
	}
	var date string
	err = tx.QueryRow(ctx, `SELECT to_char(date,'YYYY-MM-DD') FROM scheduled_workouts WHERE id=$1 AND user_id=$2 FOR UPDATE`, workoutID, userID).Scan(&date)
	if errors.Is(err, pgx.ErrNoRows) {
		return &model.NotFoundError{Message: "scheduled workout not found"}
	}
	if err != nil {
		return fmt.Errorf("locking scheduled workout: %w", err)
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workout_sessions WHERE user_id=$1 AND scheduled_workout_id=$2 AND status='active')`, userID, workoutID).Scan(&active); err != nil {
		return fmt.Errorf("checking active session: %w", err)
	}
	if active {
		return &model.ConflictError{Message: "active session prevents deletion"}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM workout_sessions WHERE user_id=$1 AND scheduled_workout_id=$2`, userID, workoutID); err != nil {
		return fmt.Errorf("deleting scheduled workout sessions: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM health_exports WHERE user_id=$1 AND workout_kind='scheduled_workout' AND workout_id=$2`, userID, workoutID); err != nil {
		return fmt.Errorf("deleting scheduled workout health export: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM scheduled_workouts WHERE id=$1 AND user_id=$2`, workoutID, userID); err != nil {
		return fmt.Errorf("deleting scheduled workout: %w", err)
	}
	if err := recomputeParticipation(ctx, tx, userID, date); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("committing scheduled workout delete: %w", err)
	}
	return nil
}

// recomputeParticipation rewrites a day's stored participation from the
// evidence that still exists after a deletion, and drops the row when the day
// has neither a scheduled opportunity nor any participation left.
func recomputeParticipation(ctx context.Context, tx pgx.Tx, userID uuid.UUID, date string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE day_participation dp SET
		  scheduled_opportunity = EXISTS (
		    SELECT 1 FROM scheduled_workouts sw WHERE sw.user_id=$1 AND sw.date=$2),
		  participated = EXISTS (
		    SELECT 1 FROM scheduled_workouts sw
		    WHERE sw.user_id=$1 AND sw.date=$2 AND sw.status IN ('completed','incomplete'))
		    OR EXISTS (
		    SELECT 1 FROM workout_sessions ws
		    WHERE ws.user_id=$1 AND ws.date=$2 AND ws.status='completed')
		    OR EXISTS (
		    SELECT 1 FROM sport_activities WHERE user_id=$1 AND date=$2
		      AND NOT `+uncreditedActivitySQL+`),
		  revision = dp.revision + 1
		WHERE dp.user_id=$1 AND dp.date=$2`, userID, date); err != nil {
		return fmt.Errorf("recomputing participation: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM day_participation
		WHERE user_id=$1 AND date=$2 AND NOT scheduled_opportunity AND NOT participated`, userID, date); err != nil {
		return fmt.Errorf("dropping empty participation: %w", err)
	}
	return nil
}
