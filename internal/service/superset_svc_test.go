package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func wantField(t *testing.T, err error, field string) {
	t.Helper()
	var invalid *model.ValidationError
	if !errors.As(err, &invalid) || invalid.Field != field {
		t.Fatalf("error = %v, want a validation error on %q", err, field)
	}
}

// A saved workout stores the groups it is given, clears a group of one, and
// refuses members that are apart (spec 045 FR-001, FR-003).
func TestTemplateServiceSupersetGroups(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	request := func(groups ...*int) model.CreateTemplateRequest {
		req := validCreateReq()
		req.Exercises = nil
		for _, group := range groups {
			req.Exercises = append(req.Exercises, model.CreateExerciseRequest{Name: "Lift", Sets: intPtr(3), Reps: intPtr(8), SupersetGroup: group})
		}
		return req
	}
	var stored []model.Exercise
	repo := &MockTemplateDAO{
		CreateFunc: func(_ context.Context, _ uuid.UUID, tmpl *model.WorkoutTemplate) error {
			stored = tmpl.Exercises
			return nil
		},
		UpdateFunc: func(_ context.Context, _ uuid.UUID, tmpl *model.WorkoutTemplate) error {
			stored = tmpl.Exercises
			return nil
		},
		GetByIDFunc: func(_ context.Context, _, id uuid.UUID) (*model.WorkoutTemplate, error) {
			return &model.WorkoutTemplate{ID: id}, nil
		},
	}
	svc := NewTemplateService(repo, validator.New())

	if _, err := svc.Create(ctx, userID, request(intPtr(2), intPtr(2), intPtr(5))); err != nil {
		t.Fatal(err)
	}
	if len(stored) != 3 || stored[0].SupersetGroup == nil || *stored[0].SupersetGroup != 2 || stored[1].SupersetGroup == nil || stored[2].SupersetGroup != nil {
		t.Fatalf("stored groups = %+v", stored)
	}

	// An older client sends no key: the exercises are saved as not grouped.
	if _, err := svc.Update(ctx, userID, uuid.New(), request(nil, nil)); err != nil {
		t.Fatal(err)
	}
	if stored[0].SupersetGroup != nil || stored[1].SupersetGroup != nil {
		t.Fatalf("an update without the key kept groups: %+v", stored)
	}

	_, err := svc.Create(ctx, userID, request(intPtr(1), nil, intPtr(1)))
	wantField(t, err, "exercises")
	_, err = svc.Create(ctx, userID, request(intPtr(21), intPtr(21)))
	wantField(t, err, "exercises")
}

func TestProgramServiceSupersetGroups(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	svc := NewProgramService(&coverageStarterRepo{}, newCoverageProgramRepo(), nil, newCoverageIdempotencyRepo(), validator.New())
	unit := func(groups ...*int) []model.ProgramWorkout {
		reps := 8
		workout := model.ProgramWorkout{ID: uuid.New(), Kind: model.UnitKindExercises, Name: "Push", SequencePosition: 1, Weekdays: []int{1}}
		for index, group := range groups {
			workout.Exercises = append(workout.Exercises, model.ProgramExercise{ID: uuid.New(), Name: "Lift", Category: "push", Modality: "strength",
				ExerciseOrder: index + 1, TargetSets: 3, TargetReps: &reps, SupersetGroup: group})
		}
		return []model.ProgramWorkout{workout}
	}
	inactive := false

	saved, err := svc.Create(ctx, userID, model.CreateProgramRequest{Name: "Groups", PrimaryGoal: model.GoalStrength, Active: &inactive, OperationKey: "groups",
		Workouts: unit(intPtr(1), intPtr(1), intPtr(3))})
	if err != nil {
		t.Fatal(err)
	}
	exercises := saved.Workouts[0].Exercises
	if exercises[0].SupersetGroup == nil || exercises[1].SupersetGroup == nil || exercises[2].SupersetGroup != nil {
		t.Fatalf("saved groups = %v %v %v", exercises[0].SupersetGroup, exercises[1].SupersetGroup, exercises[2].SupersetGroup)
	}

	_, err = svc.Create(ctx, userID, model.CreateProgramRequest{Name: "Apart", PrimaryGoal: model.GoalStrength, Active: &inactive, OperationKey: "apart",
		Workouts: unit(intPtr(1), nil, intPtr(1))})
	wantField(t, err, "workouts")
	seven := []*int{intPtr(1), intPtr(1), intPtr(1), intPtr(1), intPtr(1), intPtr(1), intPtr(1)}
	_, err = svc.Create(ctx, userID, model.CreateProgramRequest{Name: "Seven", PrimaryGoal: model.GoalStrength, Active: &inactive, OperationKey: "seven",
		Workouts: unit(seven...)})
	wantField(t, err, "workouts")
}

func TestPatchWorkoutSupersetGroups(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	schedules := newCoverageScheduleRepo()
	sessions := newCoverageSessionRepo()
	mutations := newScheduleMutationCapture()
	profile := coverageProfileFixture()
	reps := 5
	set := func(order, index int, group *int) model.ScheduledSet {
		return model.ScheduledSet{ID: uuid.New(), ExerciseName: "Lift", ExerciseCategory: "legs", ExerciseModality: "strength",
			ExerciseOrder: order, SetIndex: index, TargetReps: &reps, SupersetGroup: group}
	}
	workout := model.ScheduledWorkout{ID: uuid.New(), Date: "2026-07-20", Name: "Full Body", Status: model.WorkoutStatusPlanned, Revision: 1,
		RequiredSets: []model.ScheduledSet{set(1, 1, nil)}, ExtraSets: []model.PerformedSet{}}
	schedules.workouts[workout.ID] = workout
	contract := NewScheduleService(
		schedules, newCoverageProgramRepo(coverageProgramFixture()), &trainingProfileRepoStub{profile: &profile},
		sessions, &coverageSetRepo{schedules: schedules, sessions: sessions},
		&coverageParticipationRepo{}, mutations, newCoverageIdempotencyRepo(), validator.New(),
	)
	svc, ok := contract.(*scheduleService)
	if !ok {
		t.Fatal("unexpected schedule service implementation")
	}
	svc.now = func() time.Time { return time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC) }
	patch := func(key string, sets ...model.ScheduledSet) error {
		_, err := svc.PatchWorkout(ctx, userID, workout.ID, model.PatchScheduledWorkoutRequest{RequiredSets: &sets, OperationKey: key, ExpectedRevision: 1})
		return err
	}

	if err := patch("grouped", set(1, 1, intPtr(1)), set(1, 2, intPtr(1)), set(2, 1, intPtr(1)), set(3, 1, intPtr(4))); err != nil {
		t.Fatal(err)
	}
	stored := mutations.workout.RequiredSets
	if stored[0].SupersetGroup == nil || stored[2].SupersetGroup == nil || stored[3].SupersetGroup != nil {
		t.Fatalf("stored groups = %v %v %v", stored[0].SupersetGroup, stored[2].SupersetGroup, stored[3].SupersetGroup)
	}
	wantField(t, patch("disagree", set(1, 1, intPtr(1)), set(1, 2, nil), set(2, 1, intPtr(1))), "required_sets")
	wantField(t, patch("apart", set(1, 1, intPtr(1)), set(2, 1, nil), set(3, 1, intPtr(1))), "required_sets")
}

func TestLogServiceSupersetGroups(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	first, second := uuid.New(), uuid.New()
	var captured []model.SetLog
	svc := newLogSvcWith(&MockLogDAO{CreateFunc: func(_ context.Context, _ uuid.UUID, log *model.DayLog) error {
		captured = log.SetLogs
		return nil
	}}, &MockTemplateDAO{})
	request := func(sets ...model.CreateSetLogRequest) model.CreateDayLogRequest {
		return model.CreateDayLogRequest{Date: "2024-01-15", TypeID: "push", SubtypeID: "hypertrophy", SetLogs: sets}
	}
	done := func(exercise uuid.UUID, index int, group *int) model.CreateSetLogRequest {
		return model.CreateSetLogRequest{ExerciseID: &exercise, SetIndex: index, ActualReps: intPtr(8), Completed: true, SupersetGroup: group}
	}

	if _, err := svc.Create(ctx, userID, request(done(first, 1, intPtr(1)), done(second, 1, intPtr(1)), done(first, 2, intPtr(1)))); err != nil {
		t.Fatal(err)
	}
	if len(captured) != 3 || captured[1].SupersetGroup == nil || *captured[1].SupersetGroup != 1 {
		t.Fatalf("stored set logs = %+v", captured)
	}
	_, err := svc.Create(ctx, userID, request(done(first, 1, intPtr(1)), done(first, 2, nil)))
	wantField(t, err, "set_logs")
	if _, err := svc.Create(ctx, userID, request(done(first, 1, intPtr(21)))); err == nil {
		t.Fatal("a group number above 20 was accepted")
	}
}
