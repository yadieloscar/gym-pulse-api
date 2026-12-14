package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

var errTrainingMutationsUnavailable = errors.New("training mutation repository is unavailable")

type TrainingProfileService interface {
	Get(ctx context.Context, userID uuid.UUID) (*model.TrainingProfile, error)
	Update(ctx context.Context, userID uuid.UUID, req model.UpdateTrainingProfileRequest) (*model.TrainingProfile, error)
}

type ProgramService interface {
	ListStarters(ctx context.Context, filter model.StarterProgramFilter) ([]model.StarterProgram, error)
	List(ctx context.Context, userID uuid.UUID) ([]model.Program, error)
	Get(ctx context.Context, userID, programID uuid.UUID) (*model.Program, error)
	Create(ctx context.Context, userID uuid.UUID, req model.CreateProgramRequest) (*model.Program, error)
	CloneStarter(ctx context.Context, userID uuid.UUID, req model.CloneStarterProgramRequest) (*model.Program, error)
	AdoptLegacy(ctx context.Context, userID uuid.UUID, req model.AdoptLegacyProgramRequest) (*model.AdoptLegacyProgramResponse, error)
	Update(ctx context.Context, userID, programID uuid.UUID, req model.UpdateProgramRequest) (*model.Program, error)
	Delete(ctx context.Context, userID, programID uuid.UUID) error
}

type trainingProfileService struct {
	repo      dao.TrainingProfileDAO
	mutations dao.TrainingMutationDAO
	validator *validator.Validate
}

type programService struct {
	starters    dao.StarterProgramDAO
	programs    dao.ProgramDAO
	mutations   dao.TrainingMutationDAO
	idempotency dao.IdempotencyDAO
	validator   *validator.Validate
	now         func() time.Time
}

func NewTrainingProfileService(repo dao.TrainingProfileDAO, mutations dao.TrainingMutationDAO, v *validator.Validate) TrainingProfileService {
	return &trainingProfileService{repo: repo, mutations: mutations, validator: v}
}

func NewProgramService(starters dao.StarterProgramDAO, programs dao.ProgramDAO, mutations dao.TrainingMutationDAO, idempotency dao.IdempotencyDAO, v *validator.Validate) ProgramService {
	return &programService{starters: starters, programs: programs, mutations: mutations, idempotency: idempotency, validator: v, now: time.Now}
}

func (s *trainingProfileService) Get(ctx context.Context, userID uuid.UUID) (*model.TrainingProfile, error) {
	return s.repo.Get(ctx, userID)
}

func (s *trainingProfileService) Update(ctx context.Context, userID uuid.UUID, req model.UpdateTrainingProfileRequest) (*model.TrainingProfile, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid training profile update", Field: "body"}
	}
	var profile model.TrainingProfile
	if req.ExpectedRevision == 0 {
		profile = model.TrainingProfile{Preferences: map[string]any{}}
	} else {
		current, err := s.repo.Get(ctx, userID)
		if err != nil {
			return nil, err
		}
		profile = *current
	}
	if req.PrimaryGoal != nil {
		profile.PrimaryGoal = *req.PrimaryGoal
	}
	if req.AvailableDays != nil {
		profile.AvailableDays = slices.Clone(*req.AvailableDays)
	}
	if req.UsualActivity != nil {
		profile.UsualActivity = *req.UsualActivity
	}
	if req.Experience != nil {
		profile.Experience = *req.Experience
	}
	if req.Equipment != nil {
		profile.Equipment = slices.Clone(*req.Equipment)
	}
	if req.SessionDurationMinutes != nil {
		profile.SessionDurationMinutes = *req.SessionDurationMinutes
	}
	if req.Timezone != nil {
		profile.Timezone = *req.Timezone
	}
	if req.Preferences != nil {
		profile.Preferences = *req.Preferences
	}
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	if s.mutations == nil {
		if err := s.repo.Put(ctx, userID, &profile, req.ExpectedRevision); err != nil {
			return nil, err
		}
		return &profile, nil
	}
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	result, _, err := s.mutations.PutTrainingProfile(ctx, userID, &profile, req.ExpectedRevision, model.IdempotencyRecord{
		Scope: "training-profile/put", OperationKey: req.OperationKey, RequestHash: hash,
		ResponseStatus: 200, ResourceType: "training_profile",
	})
	return result, err
}

func (s *programService) ListStarters(ctx context.Context, filter model.StarterProgramFilter) ([]model.StarterProgram, error) {
	if filter.PrimaryGoal != "" && !model.IsValidTrainingGoal(filter.PrimaryGoal) {
		return nil, &model.ValidationError{Message: "unknown training goal", Field: "primary_goal"}
	}
	if filter.AvailableDays < 0 || filter.AvailableDays > 7 {
		return nil, &model.ValidationError{Message: "available_days must be between 1 and 7", Field: "available_days"}
	}
	if filter.UsualActivity != "" && !slices.Contains(model.ValidActivityLevels, filter.UsualActivity) {
		return nil, &model.ValidationError{Message: "unknown activity level", Field: "usual_activity"}
	}
	seen := map[int]bool{}
	for _, day := range filter.AvailableWeekdays {
		if day < 1 || day > 7 || seen[day] {
			return nil, &model.ValidationError{Message: "available_weekdays must contain unique ISO weekdays", Field: "available_weekdays"}
		}
		seen[day] = true
	}
	programs, err := s.starters.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	activityTarget := map[string]int{"sedentary": 35, "light": 45, "moderate": 60, "high": 75}[filter.UsualActivity]
	sort.SliceStable(programs, func(i, j int) bool {
		score := func(p model.StarterProgram) int {
			value := 0
			if filter.PrimaryGoal != "" && p.PrimaryGoal == filter.PrimaryGoal {
				value += 100
			}
			if filter.AvailableDays > 0 && filter.AvailableDays >= p.MinDays && filter.AvailableDays <= p.MaxDays {
				value += 30
			}
			if filter.Experience != "" && slices.Contains(p.Experience, filter.Experience) {
				value += 20
			}
			if len(filter.Equipment) == 0 || len(p.Equipment) == 0 || allEquipmentAvailable(p.Equipment, filter.Equipment) {
				value += 15
			}
			if filter.SessionDurationMinutes == 0 || p.DurationMinutes <= filter.SessionDurationMinutes {
				value += 10
			}
			if activityTarget > 0 {
				difference := p.DurationMinutes - activityTarget
				if difference < 0 {
					difference = -difference
				}
				value += max(0, 10-difference/5)
			}
			if len(filter.AvailableWeekdays) > 0 {
				value += 5
			}
			return value
		}
		return score(programs[i]) > score(programs[j])
	})
	return programs, nil
}

func allEquipmentAvailable(required, available []string) bool {
	for _, item := range required {
		if !slices.Contains(available, item) && !slices.Contains(available, "full_gym") {
			return false
		}
	}
	return true
}

func (s *programService) List(ctx context.Context, userID uuid.UUID) ([]model.Program, error) {
	return s.programs.List(ctx, userID)
}

func (s *programService) Get(ctx context.Context, userID, programID uuid.UUID) (*model.Program, error) {
	return s.programs.Get(ctx, userID, programID)
}

func (s *programService) Create(ctx context.Context, userID uuid.UUID, req model.CreateProgramRequest) (*model.Program, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid program", Field: "body"}
	}
	if err := validateProgramShape(req.PrimaryGoal, req.Workouts); err != nil {
		return nil, err
	}
	if err := model.ValidateUnitWeekdays(req.Workouts); err != nil {
		return nil, err
	}
	if err := validateRoadmap(req.Roadmap); err != nil {
		return nil, err
	}
	if req.Roadmap == nil {
		// The roadmap is optional on the wire and NOT NULL in storage.
		req.Roadmap = map[string]any{}
	}
	// Saving starts the program only for clients that do not say otherwise;
	// active false saves it beside the program the athlete follows.
	active := req.Active == nil || *req.Active
	p := &model.Program{Name: req.Name, PrimaryGoal: req.PrimaryGoal, Roadmap: req.Roadmap, Active: active, Workouts: req.Workouts}
	if s.mutations != nil {
		hash, err := hashPayload(req)
		if err != nil {
			return nil, err
		}
		result, _, err := s.mutations.CreateProgram(ctx, userID, p, s.now(), model.IdempotencyRecord{
			Scope: "programs/create", OperationKey: req.OperationKey, RequestHash: hash,
			ResponseStatus: 201, ResourceType: "program",
		})
		return result, err
	}
	if err := s.programs.Create(ctx, userID, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *programService) CloneStarter(ctx context.Context, userID uuid.UUID, req model.CloneStarterProgramRequest) (*model.Program, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid starter selection", Field: "body"}
	}
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	if _, atomic := s.programs.(dao.IdempotentProgramDAO); !atomic {
		if replay, err := s.idempotency.Get(ctx, userID, "programs/from-starter", req.OperationKey); err == nil {
			if replay.RequestHash != hash {
				return nil, &model.ConflictError{Message: "idempotency key was already used with a different payload"}
			}
			if replay.ResourceID == nil {
				return nil, &model.ConflictError{Message: "idempotency record has no program"}
			}
			return s.programs.Get(ctx, userID, *replay.ResourceID)
		} else if !isNotFound(err) {
			return nil, err
		}
	}

	starter, err := s.starters.Get(ctx, req.StarterProgramID, req.StarterVersion)
	if err != nil {
		return nil, err
	}
	name := starter.Name
	if req.Name != nil {
		name = *req.Name
	}
	starterID, version := starter.ID, starter.Version
	p := &model.Program{
		StarterProgramID: &starterID, StarterVersion: &version, Name: name,
		PrimaryGoal: starter.PrimaryGoal, Roadmap: starter.Roadmap, Active: true,
		Workouts: cloneStarterWorkouts(starter.Workouts),
	}
	if repo, ok := s.programs.(dao.IdempotentProgramDAO); ok {
		result, _, err := repo.CreateIdempotent(ctx, userID, p, model.IdempotencyRecord{
			Scope: "programs/from-starter", OperationKey: req.OperationKey,
			RequestHash: hash, ResponseStatus: 201, ResourceType: "program",
		})
		return result, err
	}
	if err := s.programs.Create(ctx, userID, p); err != nil {
		return nil, err
	}
	if err := recordResource(ctx, s.idempotency, userID, "programs/from-starter", req.OperationKey, hash, "program", p.ID, p.Revision); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *programService) AdoptLegacy(ctx context.Context, userID uuid.UUID, req model.AdoptLegacyProgramRequest) (*model.AdoptLegacyProgramResponse, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid legacy adoption request", Field: "body"}
	}
	if s.mutations == nil {
		return nil, errTrainingMutationsUnavailable
	}
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	response, _, err := s.mutations.AdoptLegacy(ctx, userID, s.now(), model.IdempotencyRecord{
		Scope:          "programs/adopt-legacy",
		OperationKey:   req.OperationKey,
		RequestHash:    hash,
		ResponseStatus: 200,
		ResourceType:   "program",
	})
	return response, err
}

func (s *programService) Update(ctx context.Context, userID, programID uuid.UUID, req model.UpdateProgramRequest) (*model.Program, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid program", Field: "body"}
	}
	if err := validateProgramShape(req.PrimaryGoal, req.Workouts); err != nil {
		return nil, err
	}
	if err := model.ValidateUnitWeekdays(req.Workouts); err != nil {
		return nil, err
	}
	if err := validateRoadmap(req.Roadmap); err != nil {
		return nil, err
	}
	if req.Roadmap == nil {
		// The roadmap is optional on the wire and NOT NULL in storage.
		req.Roadmap = map[string]any{}
	}
	p := &model.Program{ID: programID, Name: req.Name, PrimaryGoal: req.PrimaryGoal, Roadmap: req.Roadmap, Active: req.Active, Workouts: req.Workouts}
	if s.mutations != nil {
		hash, err := hashPayload(struct {
			ProgramID uuid.UUID
			Request   model.UpdateProgramRequest
		}{ProgramID: programID, Request: req})
		if err != nil {
			return nil, err
		}
		result, _, err := s.mutations.ReplaceProgram(ctx, userID, p, req.ExpectedRevision, s.now(), model.IdempotencyRecord{
			Scope: "programs/update", OperationKey: req.OperationKey, RequestHash: hash,
			ResponseStatus: 200, ResourceType: "program", ResourceID: &programID,
		})
		return result, err
	}
	if err := s.programs.Replace(ctx, userID, p, req.ExpectedRevision); err != nil {
		return nil, err
	}
	return p, nil
}

// Delete removes a saved program the athlete is not following, together with
// its planned unstarted sessions. Finished workouts stay in history.
func (s *programService) Delete(ctx context.Context, userID, programID uuid.UUID) error {
	if s.mutations == nil {
		return errTrainingMutationsUnavailable
	}
	return s.mutations.DeleteProgram(ctx, userID, programID, s.now())
}

func cloneStarterWorkouts(src []model.ProgramWorkout) []model.ProgramWorkout {
	out := make([]model.ProgramWorkout, len(src))
	for i := range src {
		out[i] = src[i]
		out[i].ID = uuid.Nil
		out[i].Exercises = make([]model.ProgramExercise, len(src[i].Exercises))
		for j := range src[i].Exercises {
			out[i].Exercises[j] = src[i].Exercises[j]
			sourceID := src[i].Exercises[j].ID
			out[i].Exercises[j].ID = uuid.Nil
			out[i].Exercises[j].SourceStarterExerciseID = &sourceID
		}
	}
	return out
}

// validateRoadmap bounds the free-form roadmap so one request cannot store
// close to the 1 MiB body limit in a single JSONB value.
func validateRoadmap(roadmap map[string]any) error {
	encoded, err := json.Marshal(roadmap)
	if err != nil || len(encoded) > model.MaxProgramRoadmapBytes {
		return &model.ValidationError{Message: fmt.Sprintf("roadmap is limited to %d bytes", model.MaxProgramRoadmapBytes), Field: "roadmap"}
	}
	return nil
}

// validateProgramShape normalizes unit kinds in place and checks each unit.
// An exercises unit needs at least one exercise; a sport unit needs a sport
// target and no exercises.
func validateProgramShape(goal string, workouts []model.ProgramWorkout) error {
	if !model.IsValidTrainingGoal(goal) {
		return &model.ValidationError{Message: "unknown training goal", Field: "primary_goal"}
	}
	if len(workouts) > model.MaxProgramWorkouts {
		return &model.ValidationError{Message: fmt.Sprintf("a program has at most %d workouts", model.MaxProgramWorkouts), Field: "workouts"}
	}
	for i := range workouts {
		workout := &workouts[i]
		workout.Kind = model.NormalizeUnitKind(workout.Kind)
		if workout.Name == "" || workout.SequencePosition < 1 {
			return &model.ValidationError{Message: "invalid program workout", Field: "workouts"}
		}
		switch workout.Kind {
		case model.UnitKindSport:
			if err := validateSportUnit(workout); err != nil {
				return err
			}
		case model.UnitKindExercises:
			if workout.Sport != nil {
				return &model.ValidationError{Message: "exercise workouts cannot carry a sport target", Field: "workouts"}
			}
			if len(workout.WeekTargets) > 0 {
				return &model.ValidationError{Message: "week_targets are only allowed on a sport session", Field: "workouts"}
			}
			// A unit saved as an exercise workout drops the entries it stored
			// as a sport session.
			workout.WeekTargets = model.WeekTargetList{}
			if len(workout.Exercises) == 0 {
				return &model.ValidationError{Message: "invalid program workout", Field: "workouts"}
			}
			if len(workout.Exercises) > model.MaxProgramWorkoutExercises {
				return &model.ValidationError{Message: fmt.Sprintf("a workout has at most %d exercises", model.MaxProgramWorkoutExercises), Field: "workouts"}
			}
		default:
			return &model.ValidationError{Message: "kind must be exercises or sport", Field: "workouts"}
		}
		if err := validateUnitRoutines(workout); err != nil {
			return err
		}
		for _, exercise := range workout.Exercises {
			if exercise.Name == "" || exercise.ExerciseOrder < 1 || exercise.TargetSets < 1 || (exercise.Modality != "strength" && exercise.Modality != "cardio") {
				return &model.ValidationError{Message: "invalid program exercise", Field: "workouts"}
			}
			if exercise.TargetSets > model.MaxProgramTargetSets {
				return &model.ValidationError{Message: fmt.Sprintf("target_sets must be between 1 and %d", model.MaxProgramTargetSets), Field: "workouts"}
			}
		}
		// Normalized in place: a group of one is saved as not grouped.
		if err := model.NormalizeProgramSupersets(workout.Exercises); err != nil {
			return err
		}
	}
	return nil
}

// validateUnitRoutines checks the stretching routines a unit chose. They are
// slugs the app owns, so only their shape is checked. A sport unit has no
// warm-up or cool-down: naming one is refused, and a unit saved as sport
// drops any choice it stored as an exercises unit.
func validateUnitRoutines(workout *model.ProgramWorkout) error {
	for _, routine := range []*model.OptionalText{&workout.WarmupRoutineID, &workout.CooldownRoutineID} {
		if routine.Value != nil {
			if workout.IsSport() {
				return &model.ValidationError{Message: "sport sessions cannot carry a stretching routine", Field: "workouts"}
			}
			if len(*routine.Value) > maxRoutineIDLength || !sportIDPattern.MatchString(*routine.Value) {
				return &model.ValidationError{Message: "invalid stretching routine id", Field: "workouts"}
			}
		}
		if workout.IsSport() {
			*routine = model.OptionalText{Present: true}
		}
	}
	return nil
}

func validateSportUnit(workout *model.ProgramWorkout) error {
	if workout.Sport == nil {
		return &model.ValidationError{Message: "sport sessions require a sport target", Field: "workouts"}
	}
	if len(workout.Exercises) > 0 {
		return &model.ValidationError{Message: "sport sessions cannot carry exercises", Field: "workouts"}
	}
	workout.Exercises = []model.ProgramExercise{}
	sport := workout.Sport
	sport.SportID = strings.TrimSpace(sport.SportID)
	sport.SportName = strings.TrimSpace(sport.SportName)
	if !sportIDPattern.MatchString(sport.SportID) || len(sport.SportID) > 64 {
		return &model.ValidationError{Message: "invalid sport identifier", Field: "workouts"}
	}
	nameLength := utf8.RuneCountInString(sport.SportName)
	if nameLength < 1 || nameLength > 80 || (sport.SportID == "other" && strings.EqualFold(sport.SportName, "other")) {
		return &model.ValidationError{Message: "sport name must be between 1 and 80 characters", Field: "workouts"}
	}
	if sport.TargetDurationMinutes < 1 || sport.TargetDurationMinutes > 1440 {
		return &model.ValidationError{Message: "target_duration_minutes must be between 1 and 1440", Field: "workouts"}
	}
	if sport.TargetDistanceMeters != nil {
		if !model.DistanceSports[sport.SportID] {
			return &model.ValidationError{Message: "target_distance_meters is only allowed for distance sports", Field: "workouts"}
		}
		if *sport.TargetDistanceMeters < 1 || *sport.TargetDistanceMeters > 1000000 {
			return &model.ValidationError{Message: "target_distance_meters must be between 1 and 1000000", Field: "workouts"}
		}
	}
	if sport.Intensity != nil {
		switch *sport.Intensity {
		case "":
			sport.Intensity = nil
		case model.IntensityEasy:
		default:
			return &model.ValidationError{Message: "intensity must be easy", Field: "workouts"}
		}
	}
	if err := model.ValidateWeekTargets(workout.WeekTargets); err != nil {
		return err
	}
	if sport.Notes != nil {
		trimmed := strings.TrimSpace(*sport.Notes)
		if trimmed == "" {
			sport.Notes = nil
		} else {
			if utf8.RuneCountInString(trimmed) > 2000 {
				return &model.ValidationError{Message: "notes must not exceed 2000 characters", Field: "workouts"}
			}
			sport.Notes = &trimmed
		}
	}
	return nil
}

func isNotFound(err error) bool {
	var notFound *model.NotFoundError
	return errors.As(err, &notFound)
}
