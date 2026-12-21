package model

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func lighterAnswer(workouts ...LighterWorkoutAnswer) WeeklyChangeAnswer {
	return WeeklyChangeAnswer{Kind: WeeklyChangeKindLighterWeek, Answer: WeeklyChangeAccepted, Workouts: workouts}
}

func lighterWorkout(id uuid.UUID, exercises ...LighterExerciseAnswer) LighterWorkoutAnswer {
	return LighterWorkoutAnswer{ScheduledWorkoutID: id, ExpectedRevision: 1, Exercises: exercises}
}

func TestLighterWeekValidate(t *testing.T) {
	id := uuid.New()
	cut := LighterExerciseAnswer{ExerciseOrder: 1, Sets: 3, Keep: 2}
	ok := lighterAnswer(lighterWorkout(id, cut, LighterExerciseAnswer{ExerciseOrder: 2, Sets: 4, Keep: 2}))
	skipped := WeeklyChangeAnswer{Kind: WeeklyChangeKindLighterWeek, Answer: WeeklyChangeSkipped}
	lift := accepted(uuid.New(), target(5, 185), target(5, 180))
	for name, tc := range map[string]struct {
		changes []WeeklyChangeAnswer
		field   string
	}{
		"accepted":                    {changes: []WeeklyChangeAnswer{ok}},
		"skipped":                     {changes: []WeeklyChangeAnswer{skipped}},
		"beside a step down":          {changes: []WeeklyChangeAnswer{lift, ok}},
		"half of two sets":            {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 2, Keep: 1}))}},
		"twice in one request":        {changes: []WeeklyChangeAnswer{ok, skipped}, field: "kind"},
		"a lift named":                {changes: []WeeklyChangeAnswer{{Kind: WeeklyChangeKindLighterWeek, Answer: WeeklyChangeSkipped, ProgramExerciseID: id}}, field: "program_exercise_id"},
		"an answer the server sets":   {changes: []WeeklyChangeAnswer{{Kind: WeeklyChangeKindLighterWeek, Answer: WeeklyChangeUndone}}, field: "answer"},
		"accepted with no workout":    {changes: []WeeklyChangeAnswer{lighterAnswer()}, field: "workouts"},
		"skipped with a workout":      {changes: []WeeklyChangeAnswer{{Kind: WeeklyChangeKindLighterWeek, Answer: WeeklyChangeSkipped, Workouts: ok.Workouts}}, field: "workouts"},
		"a workout without an id":     {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(uuid.Nil, cut))}, field: "scheduled_workout_id"},
		"a workout named twice":       {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, cut), lighterWorkout(id, cut))}, field: "scheduled_workout_id"},
		"no revision":                 {changes: []WeeklyChangeAnswer{lighterAnswer(LighterWorkoutAnswer{ScheduledWorkoutID: id, Exercises: []LighterExerciseAnswer{cut}})}, field: "expected_revision"},
		"a workout with no exercise":  {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id))}, field: "exercises"},
		"an exercise named twice":     {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, cut, cut))}, field: "exercise_order"},
		"one set cannot lose one":     {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 1, Keep: 1}))}, field: "sets"},
		"nothing kept":                {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 3, Keep: 0}))}, field: "keep"},
		"nothing removed":             {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 3, Keep: 3}))}, field: "keep"},
		"more than half removed":      {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 6, Keep: 1}))}, field: "keep"},
		"more sets than a plan holds": {changes: []WeeklyChangeAnswer{lighterAnswer(lighterWorkout(id, LighterExerciseAnswer{ExerciseOrder: 1, Sets: 21, Keep: 12}))}, field: "sets"},
	} {
		t.Run(name, func(t *testing.T) {
			err := AnswerWeeklyChangesRequest{OperationKey: "k", Changes: tc.changes}.Validate()
			var validation *ValidationError
			switch {
			case tc.field == "" && err != nil:
				t.Fatalf("err = %v, want none", err)
			case tc.field != "" && (!errors.As(err, &validation) || validation.Field != tc.field):
				t.Fatalf("err = %v, want field %s", err, tc.field)
			}
		})
	}
	request := AnswerWeeklyChangesRequest{Changes: []WeeklyChangeAnswer{lift, ok}}
	if request.LighterWeek() == nil || len(request.Lifts()) != 1 || (AnswerWeeklyChangesRequest{Changes: []WeeklyChangeAnswer{lift}}).LighterWeek() != nil {
		t.Fatalf("lighter week = %+v, lifts = %+v", request.LighterWeek(), request.Lifts())
	}
}

const lighterMonday, lighterSunday = "2026-12-21", "2026-12-27"

// lighterState is an open program workout on Wednesday: three squats, then a
// superset of two exercises with three rounds.
func lighterState(id uuid.UUID) (LighterWorkoutState, map[string]uuid.UUID) {
	group := 1
	ids := map[string]uuid.UUID{}
	state := LighterWorkoutState{ID: id, Date: "2026-12-23", Revision: 1, FromProgram: true, Open: true}
	add := func(order int, name string, group *int) {
		for index := 1; index <= 3; index++ {
			setID := uuid.New()
			ids[name+string(rune('0'+index))] = setID
			state.Sets = append(state.Sets, LighterSet{ID: setID, ExerciseOrder: order, SetIndex: index, ExerciseName: name, SupersetGroup: group})
		}
	}
	add(1, "Back squat", nil)
	add(2, "Row", &group)
	add(3, "Press", &group)
	return state, ids
}

func TestPlanLighterWeekRemovesTheLastSets(t *testing.T) {
	id := uuid.New()
	state, ids := lighterState(id)
	answers := []LighterWorkoutAnswer{lighterWorkout(id,
		LighterExerciseAnswer{ExerciseOrder: 3, Sets: 3, Keep: 2},
		LighterExerciseAnswer{ExerciseOrder: 1, Sets: 3, Keep: 2},
		LighterExerciseAnswer{ExerciseOrder: 2, Sets: 3, Keep: 2})}
	writes, err := PlanLighterWeek(answers, map[uuid.UUID]LighterWorkoutState{id: state}, lighterMonday, lighterSunday)
	if err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{ids["Back squat3"], ids["Row3"], ids["Press3"]}
	if len(writes.RemoveSets) != 3 {
		t.Fatalf("removes %d sets, want 3", len(writes.RemoveSets))
	}
	for _, setID := range want {
		if !slices.Contains(writes.RemoveSets, setID) {
			t.Errorf("a last set stays: %v", setID)
		}
	}
	stored := writes.Workouts
	if len(stored) != 1 || stored[0].Date != "2026-12-23" || len(stored[0].Exercises) != 3 ||
		stored[0].Exercises[0] != (LighterExercise{ExerciseOrder: 1, ExerciseName: "Back squat", Sets: 3, Keep: 2}) || stored[0].Exercises[2].ExerciseName != "Press" {
		t.Fatalf("stored = %+v", stored)
	}
}

func TestPlanLighterWeekRefusals(t *testing.T) {
	id := uuid.New()
	squat := LighterExerciseAnswer{ExerciseOrder: 1, Sets: 3, Keep: 2}
	for name, tc := range map[string]struct {
		change    func(*LighterWorkoutState)
		exercises []LighterExerciseAnswer
		reason    string
		field     string
	}{
		"started":                 {change: func(s *LighterWorkoutState) { s.Started, s.Open = true, false }, reason: WeeklyChangeReasonAlreadyStarted},
		"skipped or in the past":  {change: func(s *LighterWorkoutState) { s.Open = false }, reason: WeeklyChangeReasonNotPlanned},
		"not from the program":    {change: func(s *LighterWorkoutState) { s.FromProgram = false }, reason: WeeklyChangeReasonNotPlanned},
		"next week":               {change: func(s *LighterWorkoutState) { s.Date = "2026-12-28" }, reason: WeeklyChangeReasonNotPlanned},
		"last week":               {change: func(s *LighterWorkoutState) { s.Date = "2026-12-20" }, reason: WeeklyChangeReasonNotPlanned},
		"edited on another phone": {change: func(s *LighterWorkoutState) { s.Revision = 2 }, reason: WeeklyChangeReasonTargetChanged},
		"another number of sets":  {exercises: []LighterExerciseAnswer{{ExerciseOrder: 1, Sets: 4, Keep: 2}}, reason: WeeklyChangeReasonTargetChanged},
		"an exercise not there":   {exercises: []LighterExerciseAnswer{{ExerciseOrder: 9, Sets: 3, Keep: 2}}, reason: WeeklyChangeReasonTargetChanged},
		"a group kept unevenly":   {exercises: []LighterExerciseAnswer{{ExerciseOrder: 2, Sets: 3, Keep: 2}, {ExerciseOrder: 3, Sets: 3, Keep: 1}}, field: "keep"},
		"half a group":            {exercises: []LighterExerciseAnswer{{ExerciseOrder: 2, Sets: 3, Keep: 2}}, field: "exercises"},
	} {
		t.Run(name, func(t *testing.T) {
			state, _ := lighterState(id)
			if tc.change != nil {
				tc.change(&state)
			}
			exercises := tc.exercises
			if exercises == nil {
				exercises = []LighterExerciseAnswer{squat}
			}
			writes, err := PlanLighterWeek([]LighterWorkoutAnswer{lighterWorkout(id, exercises...)}, map[uuid.UUID]LighterWorkoutState{id: state}, lighterMonday, lighterSunday)
			var conflict *WeeklyChangeConflictError
			var validation *ValidationError
			switch {
			case writes != nil:
				t.Fatalf("writes = %+v, want none", writes)
			case tc.reason != "" && (!errors.As(err, &conflict) || conflict.Reason != tc.reason || conflict.ScheduledWorkoutID == nil || *conflict.ScheduledWorkoutID != id):
				t.Fatalf("err = %v, want a %s conflict that names the workout", err, tc.reason)
			case tc.field != "" && (!errors.As(err, &validation) || validation.Field != tc.field):
				t.Fatalf("err = %v, want field %s", err, tc.field)
			}
		})
	}
	// A workout of another athlete is not loaded, and reads as missing.
	var missing *NotFoundError
	if _, err := PlanLighterWeek([]LighterWorkoutAnswer{lighterWorkout(id, squat)}, map[uuid.UUID]LighterWorkoutState{}, lighterMonday, lighterSunday); !errors.As(err, &missing) {
		t.Fatalf("err = %v, want not found", err)
	}
}
