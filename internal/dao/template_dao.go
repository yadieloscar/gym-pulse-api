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

type TemplateDAO interface {
	List(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error)
	GetByID(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error)
	Create(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error
	Update(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error
	Delete(ctx context.Context, userID, templateID uuid.UUID) error
}

type templateDAO struct {
	pool *pgxpool.Pool
}

func NewTemplateDAO(pool *pgxpool.Pool) TemplateDAO {
	return &templateDAO{pool: pool}
}

func (r *templateDAO) List(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error) {
	query := `
		SELECT t.id, t.name, t.type_id, t.subtype_id, t.created_at, t.updated_at,
		       COUNT(e.id) AS exercise_count,
		       COALESCE(
		           ARRAY_AGG(e.name ORDER BY e.sort_order) FILTER (WHERE e.sort_order < 3),
		           '{}'
		       ) AS exercises_preview
		FROM workout_templates t
		LEFT JOIN exercises e ON e.template_id = t.id
		WHERE t.user_id = $1`

	args := []any{userID}
	argIdx := 2

	if typeFilter != "" {
		query += fmt.Sprintf(" AND t.type_id = $%d", argIdx)
		args = append(args, typeFilter)
		argIdx++
	}
	if subtypeFilter != "" {
		query += fmt.Sprintf(" AND t.subtype_id = $%d", argIdx)
		args = append(args, subtypeFilter)
	}

	query += ` GROUP BY t.id ORDER BY t.updated_at DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying templates: %w", err)
	}
	defer rows.Close()

	var summaries []model.TemplateSummary
	for rows.Next() {
		var s model.TemplateSummary
		if err := rows.Scan(
			&s.ID, &s.Name, &s.TypeID, &s.SubtypeID,
			&s.CreatedAt, &s.UpdatedAt,
			&s.ExerciseCount, &s.ExercisesPreview,
		); err != nil {
			return nil, fmt.Errorf("scanning template summary: %w", err)
		}
		summaries = append(summaries, s)
	}

	if summaries == nil {
		summaries = []model.TemplateSummary{}
	}
	return summaries, rows.Err()
}

func (r *templateDAO) GetByID(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error) {
	t := &model.WorkoutTemplate{}
	err := r.pool.QueryRow(ctx, `
		SELECT id, user_id, name, type_id, subtype_id, warmup_routine_id, cooldown_routine_id, created_at, updated_at
		FROM workout_templates
		WHERE id = $1 AND user_id = $2`,
		templateID, userID,
	).Scan(&t.ID, &t.UserID, &t.Name, &t.TypeID, &t.SubtypeID, &t.WarmupRoutineID, &t.CooldownRoutineID, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, &model.NotFoundError{Message: "template not found"}
		}
		return nil, fmt.Errorf("querying template: %w", err)
	}

	exercises, err := r.getExercises(ctx, templateID)
	if err != nil {
		return nil, err
	}
	t.Exercises = exercises
	return t, nil
}

func (r *templateDAO) getExercises(ctx context.Context, templateID uuid.UUID) ([]model.Exercise, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, template_id, catalog_id, name, sort_order, sets, reps, weight, rest_seconds, duration_minutes, duration_seconds, intensity, notes, superset_group
		FROM exercises
		WHERE template_id = $1
		ORDER BY sort_order`,
		templateID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying exercises: %w", err)
	}
	defer rows.Close()

	var exercises []model.Exercise
	for rows.Next() {
		var e model.Exercise
		if err := rows.Scan(
			&e.ID, &e.TemplateID, &e.CatalogID, &e.Name, &e.SortOrder,
			&e.Sets, &e.Reps, &e.Weight, &e.RestSeconds,
			&e.DurationMinutes, &e.DurationSeconds, &e.Intensity, &e.Notes, &e.SupersetGroup,
		); err != nil {
			return nil, fmt.Errorf("scanning exercise: %w", err)
		}
		exercises = append(exercises, e)
	}

	if exercises == nil {
		exercises = []model.Exercise{}
	}
	return exercises, rows.Err()
}

func (r *templateDAO) Create(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	err = tx.QueryRow(ctx, `
		INSERT INTO workout_templates (user_id, name, type_id, subtype_id, warmup_routine_id, cooldown_routine_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, created_at, updated_at`,
		userID, t.Name, t.TypeID, t.SubtypeID, t.WarmupRoutineID, t.CooldownRoutineID,
	).Scan(&t.ID, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return fmt.Errorf("inserting template: %w", err)
	}
	t.UserID = userID

	if err := insertTemplateExercises(ctx, tx, t); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

func (r *templateDAO) Update(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var exists bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM workout_templates WHERE id = $1 AND user_id = $2)`,
		t.ID, userID,
	).Scan(&exists)
	if err != nil {
		return fmt.Errorf("checking template ownership: %w", err)
	}
	if !exists {
		return &model.NotFoundError{Message: "template not found"}
	}

	err = tx.QueryRow(ctx, `
		UPDATE workout_templates
		SET name = $1, type_id = $2, subtype_id = $3, warmup_routine_id = $6, cooldown_routine_id = $7, updated_at = now()
		WHERE id = $4 AND user_id = $5
		RETURNING updated_at`,
		t.Name, t.TypeID, t.SubtypeID, t.ID, userID, t.WarmupRoutineID, t.CooldownRoutineID,
	).Scan(&t.UpdatedAt)
	if err != nil {
		return fmt.Errorf("updating template: %w", err)
	}

	_, err = tx.Exec(ctx, `DELETE FROM exercises WHERE template_id = $1`, t.ID)
	if err != nil {
		return fmt.Errorf("deleting exercises: %w", err)
	}

	if err := insertTemplateExercises(ctx, tx, t); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// insertTemplateExercises stores a saved workout's exercises in list order,
// in one round trip.
func insertTemplateExercises(ctx context.Context, tx pgx.Tx, t *model.WorkoutTemplate) error {
	if len(t.Exercises) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for i := range t.Exercises {
		e := &t.Exercises[i]
		e.TemplateID = t.ID
		e.SortOrder = i
		batch.Queue(`
			INSERT INTO exercises (template_id, catalog_id, name, sort_order, sets, reps, weight, rest_seconds, duration_minutes, duration_seconds, intensity, notes, superset_group)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
			RETURNING id`,
			e.TemplateID, e.CatalogID, e.Name, e.SortOrder,
			e.Sets, e.Reps, e.Weight, e.RestSeconds,
			e.DurationMinutes, e.DurationSeconds, e.Intensity, e.Notes, e.SupersetGroup)
	}
	results := tx.SendBatch(ctx, batch)
	for i := range t.Exercises {
		if err := results.QueryRow().Scan(&t.Exercises[i].ID); err != nil {
			_ = results.Close()
			return fmt.Errorf("inserting exercise: %w", err)
		}
	}
	if err := results.Close(); err != nil {
		return fmt.Errorf("inserting exercises: %w", err)
	}
	return nil
}

func (r *templateDAO) Delete(ctx context.Context, userID, templateID uuid.UUID) error {
	result, err := r.pool.Exec(ctx, `
		DELETE FROM workout_templates WHERE id = $1 AND user_id = $2`,
		templateID, userID,
	)
	if err != nil {
		return fmt.Errorf("deleting template: %w", err)
	}
	if result.RowsAffected() == 0 {
		return &model.NotFoundError{Message: "template not found"}
	}
	return nil
}
