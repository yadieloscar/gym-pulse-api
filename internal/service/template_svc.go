package service

import (
	"context"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type TemplateService interface {
	List(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error)
	GetByID(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error)
	Create(ctx context.Context, userID uuid.UUID, req model.CreateTemplateRequest) (*model.WorkoutTemplate, error)
	Update(ctx context.Context, userID, templateID uuid.UUID, req model.CreateTemplateRequest) (*model.WorkoutTemplate, error)
	Delete(ctx context.Context, userID, templateID uuid.UUID) error
}

type templateService struct {
	repo      dao.TemplateDAO
	validator *validator.Validate
}

func NewTemplateService(repo dao.TemplateDAO, v *validator.Validate) TemplateService {
	return &templateService{repo: repo, validator: v}
}

func (s *templateService) List(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error) {
	if typeFilter != "" && !model.IsValidTypeID(typeFilter) {
		return nil, &model.ValidationError{Message: "invalid type: " + typeFilter, Field: "type"}
	}
	if subtypeFilter != "" && !model.IsValidSubtypeID(subtypeFilter) {
		return nil, &model.ValidationError{Message: "invalid subtype: " + subtypeFilter, Field: "subtype"}
	}
	return s.repo.List(ctx, userID, typeFilter, subtypeFilter)
}

func (s *templateService) GetByID(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error) {
	return s.repo.GetByID(ctx, userID, templateID)
}

func (s *templateService) Create(ctx context.Context, userID uuid.UUID, req model.CreateTemplateRequest) (*model.WorkoutTemplate, error) {
	if err := s.validateRequest(req); err != nil {
		return nil, err
	}

	t := &model.WorkoutTemplate{
		Name:              req.Name,
		TypeID:            req.TypeID,
		SubtypeID:         req.SubtypeID,
		WarmupRoutineID:   req.WarmupRoutineID.Value,
		CooldownRoutineID: req.CooldownRoutineID.Value,
		Exercises:         toExercises(req.Exercises),
	}

	if err := s.repo.Create(ctx, userID, t); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *templateService) Update(ctx context.Context, userID, templateID uuid.UUID, req model.CreateTemplateRequest) (*model.WorkoutTemplate, error) {
	if err := s.validateRequest(req); err != nil {
		return nil, err
	}

	// Fetch existing to preserve created_at.
	existing, err := s.repo.GetByID(ctx, userID, templateID)
	if err != nil {
		return nil, err
	}

	existing.Name = req.Name
	existing.TypeID = req.TypeID
	existing.SubtypeID = req.SubtypeID
	// An absent routine field keeps the stored choice (older clients).
	if req.WarmupRoutineID.Present {
		existing.WarmupRoutineID = req.WarmupRoutineID.Value
	}
	if req.CooldownRoutineID.Present {
		existing.CooldownRoutineID = req.CooldownRoutineID.Value
	}
	existing.Exercises = toExercises(req.Exercises)

	if err := s.repo.Update(ctx, userID, existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (s *templateService) Delete(ctx context.Context, userID, templateID uuid.UUID) error {
	return s.repo.Delete(ctx, userID, templateID)
}

func (s *templateService) validateRequest(req model.CreateTemplateRequest) error {
	if err := s.validator.Struct(req); err != nil {
		return &model.ValidationError{Message: "invalid template data", Field: "body"}
	}
	if !model.IsValidTypeID(req.TypeID) {
		return &model.ValidationError{Message: "invalid workout type: " + req.TypeID, Field: "type_id"}
	}
	if !model.IsValidSubtypeID(req.SubtypeID) {
		return &model.ValidationError{Message: "invalid workout subtype: " + req.SubtypeID, Field: "subtype_id"}
	}
	for field, routine := range map[string]*string{"warmup_routine_id": req.WarmupRoutineID.Value, "cooldown_routine_id": req.CooldownRoutineID.Value} {
		if routine != nil && (len(*routine) > maxRoutineIDLength || !sportIDPattern.MatchString(*routine)) {
			return &model.ValidationError{Message: "invalid stretching routine id", Field: field}
		}
	}
	for _, e := range req.Exercises {
		if err := s.validator.Struct(e); err != nil {
			return &model.ValidationError{Message: "invalid exercise data", Field: "exercises"}
		}
		if err := validateExerciseShape(e); err != nil {
			return err
		}
	}
	// Normalized in place: a group of one is saved as not grouped.
	groups := make([]*int, len(req.Exercises))
	for i := range req.Exercises {
		groups[i] = req.Exercises[i].SupersetGroup
	}
	if err := model.NormalizeSupersetGroups(groups, "exercises"); err != nil {
		return err
	}
	for i := range req.Exercises {
		req.Exercises[i].SupersetGroup = groups[i]
	}
	return nil
}

// maxRoutineIDLength matches the mobility session routine_id limit.
const maxRoutineIDLength = 64

// validateExerciseShape enforces that an exercise is exactly one of: strength
// (sets+reps), timed (sets+duration_seconds, a hold or stretch), or cardio
// (duration_minutes). Intensity is only meaningful for cardio exercises.
func validateExerciseShape(e model.CreateExerciseRequest) error {
	strength := e.Sets != nil && e.Reps != nil
	timed := e.Sets != nil && e.DurationSeconds != nil
	cardio := e.DurationMinutes != nil

	switch {
	case !strength && !timed && !cardio:
		return &model.ValidationError{
			Message: "exercise requires sets and reps, sets and duration_seconds, or duration_minutes",
			Field:   "exercises",
		}
	case strength && cardio:
		return &model.ValidationError{
			Message: "exercise cannot have both sets/reps and duration_minutes",
			Field:   "exercises",
		}
	case e.DurationSeconds != nil && (e.Reps != nil || cardio):
		return &model.ValidationError{
			Message: "duration_seconds cannot be combined with reps or duration_minutes",
			Field:   "exercises",
		}
	case e.Intensity != nil && !cardio:
		return &model.ValidationError{
			Message: "intensity is only valid with duration_minutes",
			Field:   "exercises",
		}
	}
	return nil
}

func toExercises(reqs []model.CreateExerciseRequest) []model.Exercise {
	exercises := make([]model.Exercise, len(reqs))
	for i, r := range reqs {
		exercises[i] = model.Exercise{
			CatalogID:       r.CatalogID,
			Name:            r.Name,
			SortOrder:       i,
			Sets:            r.Sets,
			Reps:            r.Reps,
			Weight:          r.Weight,
			RestSeconds:     r.RestSeconds,
			DurationMinutes: r.DurationMinutes,
			DurationSeconds: r.DurationSeconds,
			Intensity:       r.Intensity,
			Notes:           r.Notes,
			SupersetGroup:   r.SupersetGroup,
		}
	}
	return exercises
}
