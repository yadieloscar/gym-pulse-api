package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func rideUnit(mutate func(*model.ProgramWorkout)) []model.ProgramWorkout {
	unit := model.ProgramWorkout{
		Kind: model.UnitKindSport, Name: "Long ride", SequencePosition: 1,
		Sport: &model.SportTarget{SportID: "cycling", SportName: "Cycling", TargetDurationMinutes: 180},
	}
	mutate(&unit)
	return []model.ProgramWorkout{unit}
}

func TestProgramCreateRejectsBadWeekTargets(t *testing.T) {
	exercise := model.ProgramExercise{Name: "Back Squat", Category: "legs", Modality: "strength", ExerciseOrder: 1, TargetSets: 3}
	for _, tc := range []struct {
		name     string
		workouts []model.ProgramWorkout
	}{
		{"a week that is not a Monday", rideUnit(func(w *model.ProgramWorkout) {
			w.WeekTargets = model.WeekTargetList{{WeekStart: "2026-12-09", TargetDurationMinutes: 75}}
		})},
		{"a repeated week", rideUnit(func(w *model.ProgramWorkout) {
			w.WeekTargets = model.WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}, {WeekStart: "2026-12-07", TargetDurationMinutes: 90}}
		})},
		{"minutes out of range", rideUnit(func(w *model.ProgramWorkout) {
			w.WeekTargets = model.WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 1441}}
		})},
		{"entries on an exercise workout", []model.ProgramWorkout{{
			Name: "Push", SequencePosition: 1, Exercises: []model.ProgramExercise{exercise},
			WeekTargets: model.WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ve *model.ValidationError
			if err := validateProgramShape(model.GoalConditioning, tc.workouts); !errors.As(err, &ve) || ve.Field != "workouts" {
				t.Fatalf("want a workouts validation error, got %v", err)
			}
		})
	}

	sorted := rideUnit(func(w *model.ProgramWorkout) {
		w.WeekTargets = model.WeekTargetList{
			{WeekStart: "2026-12-28", TargetDurationMinutes: 60, Recovery: true},
			{WeekStart: "2026-12-07", TargetDurationMinutes: 75},
		}
	})
	if err := validateProgramShape(model.GoalConditioning, sorted); err != nil {
		t.Fatal(err)
	}
	if got := sorted[0].WeekTargets; got[0].WeekStart != "2026-12-07" || !got[1].Recovery {
		t.Fatalf("entries must be stored oldest week first: %+v", got)
	}

	// A sport unit that leaves the key out stays nil, so a program save can
	// tell it from a cleared list and keep the stored entries.
	omitted := rideUnit(func(*model.ProgramWorkout) {})
	if err := validateProgramShape(model.GoalConditioning, omitted); err != nil || omitted[0].WeekTargets != nil {
		t.Fatalf("an omitted key must stay absent: %#v, %v", omitted[0].WeekTargets, err)
	}
	// An exercise workout drops any entries it stored as a sport session.
	lift := []model.ProgramWorkout{{Name: "Push", SequencePosition: 1, Exercises: []model.ProgramExercise{exercise}}}
	if err := validateProgramShape(model.GoalStrength, lift); err != nil || lift[0].WeekTargets == nil || len(lift[0].WeekTargets) != 0 {
		t.Fatalf("an exercise workout clears week entries: %#v, %v", lift[0].WeekTargets, err)
	}
}

func TestValidateSportIntensity(t *testing.T) {
	easy, hard, empty := model.IntensityEasy, "hard", ""

	unit := rideUnit(func(w *model.ProgramWorkout) { w.Sport.Intensity = &easy })
	if err := validateProgramShape(model.GoalConditioning, unit); err != nil || unit[0].Sport.Intensity == nil || *unit[0].Sport.Intensity != model.IntensityEasy {
		t.Fatalf("easy is accepted and kept: %+v, %v", unit[0].Sport, err)
	}

	var ve *model.ValidationError
	if err := validateProgramShape(model.GoalConditioning, rideUnit(func(w *model.ProgramWorkout) { w.Sport.Intensity = &hard })); !errors.As(err, &ve) || ve.Field != "workouts" {
		t.Fatalf("any other intensity is a workouts validation error, got %v", err)
	}

	blank := rideUnit(func(w *model.ProgramWorkout) { w.Sport.Intensity = &empty })
	if err := validateProgramShape(model.GoalConditioning, blank); err != nil || blank[0].Sport.Intensity != nil {
		t.Fatalf("an empty intensity means none: %+v, %v", blank[0].Sport, err)
	}
}

func TestSportActivitySetting(t *testing.T) {
	for _, tc := range []struct {
		setting string
		wantErr bool
	}{{model.SettingIndoor, false}, {model.SettingOutdoor, false}, {"", true}, {"gym", true}, {"Indoor", true}} {
		repo := &sportActivityRepo{}
		svc := newSportServiceForTest(repo, "UTC")
		setting := tc.setting
		_, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
			SportID: "cycling", SportName: "Cycling", DurationMinutes: 60, OperationKey: "op", Setting: &setting,
		})
		var ve *model.ValidationError
		if tc.wantErr {
			if !errors.As(err, &ve) || ve.Field != "setting" {
				t.Fatalf("setting %q: want a setting validation error, got %v", tc.setting, err)
			}
			continue
		}
		if err != nil || repo.created.Setting == nil || *repo.created.Setting != tc.setting {
			t.Fatalf("setting %q must reach the DAO: %+v err=%v", tc.setting, repo.created, err)
		}
	}

	// It is optional, and allowed for an imported workout too.
	repo := &sportActivityRepo{}
	svc := newSportServiceForTest(repo, "UTC")
	if _, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
		SportID: "cycling", SportName: "Cycling", DurationMinutes: 60, OperationKey: "op",
	}); err != nil || repo.created.Setting != nil {
		t.Fatalf("an activity without a setting stores none: %+v err=%v", repo.created, err)
	}
	indoor, external := model.SettingIndoor, "hk-1"
	if _, _, err := svc.Create(context.Background(), uuid.New(), model.CreateSportActivityRequest{
		SportID: "cycling", SportName: "Cycling", DurationMinutes: 60, OperationKey: "hk:hk-1",
		Source: model.ActivitySourceAppleHealth, ExternalID: &external, Setting: &indoor,
	}); err != nil || repo.created.Setting == nil {
		t.Fatalf("an imported activity may carry a setting: %+v err=%v", repo.created, err)
	}
}
