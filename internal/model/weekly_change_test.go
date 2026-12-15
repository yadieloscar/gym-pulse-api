package model

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func target(reps int, weight ...float64) LiftTarget {
	t := LiftTarget{TargetReps: reps}
	if len(weight) == 1 {
		t.TargetWeight = &weight[0]
	}
	return t
}

func accepted(id uuid.UUID, from, to LiftTarget) WeeklyChangeAnswer {
	return WeeklyChangeAnswer{Kind: WeeklyChangeKindLiftTarget, Answer: WeeklyChangeAccepted, ProgramExerciseID: id, From: from, To: to}
}

func TestAnswerWeeklyChangesRequestValidate(t *testing.T) {
	id := uuid.New()
	ok := accepted(id, target(5, 185), target(5, 190))
	with := func(change func(*WeeklyChangeAnswer)) []WeeklyChangeAnswer {
		answer := ok
		change(&answer)
		return []WeeklyChangeAnswer{answer}
	}
	for name, tc := range map[string]struct {
		changes []WeeklyChangeAnswer
		field   string
	}{
		"a step up":                    {changes: []WeeklyChangeAnswer{ok}},
		"a first weight":               {changes: with(func(a *WeeklyChangeAnswer) { a.From = target(5) })},
		"a rep up without a weight":    {changes: with(func(a *WeeklyChangeAnswer) { a.From, a.To = target(8), target(9) })},
		"a small weight may double":    {changes: with(func(a *WeeklyChangeAnswer) { a.From, a.To = target(8, 5), target(8, 10) })},
		"a skip":                       {changes: with(func(a *WeeklyChangeAnswer) { a.Answer = WeeklyChangeSkipped })},
		"nothing":                      {changes: nil, field: "changes"},
		"the same exercise twice":      {changes: []WeeklyChangeAnswer{ok, ok}, field: "program_exercise_id"},
		"another kind":                 {changes: with(func(a *WeeklyChangeAnswer) { a.Kind = "move" }), field: "kind"},
		"an answer the server sets":    {changes: with(func(a *WeeklyChangeAnswer) { a.Answer = WeeklyChangeUndone }), field: "answer"},
		"no exercise":                  {changes: with(func(a *WeeklyChangeAnswer) { a.ProgramExerciseID = uuid.Nil }), field: "program_exercise_id"},
		"no earlier reps":              {changes: with(func(a *WeeklyChangeAnswer) { a.From = target(0, 185) }), field: "from"},
		"a weight of zero":             {changes: with(func(a *WeeklyChangeAnswer) { a.To = target(5, 0) }), field: "to"},
		"too many reps":                {changes: with(func(a *WeeklyChangeAnswer) { a.To = target(101, 185) }), field: "to"},
		"no change":                    {changes: with(func(a *WeeklyChangeAnswer) { a.To = target(5, 185.001) }), field: "to"},
		"a removed weight":             {changes: with(func(a *WeeklyChangeAnswer) { a.To = target(5) }), field: "to"},
		"a weight far above the first": {changes: with(func(a *WeeklyChangeAnswer) { a.To = target(5, 240) }), field: "to"},
	} {
		t.Run(name, func(t *testing.T) {
			err := AnswerWeeklyChangesRequest{OperationKey: "k", Changes: tc.changes}.Validate()
			if tc.field == "" {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			var validation *ValidationError
			if !errors.As(err, &validation) || validation.Field != tc.field {
				t.Fatalf("err = %#v, want field %q", err, tc.field)
			}
		})
	}
	if err := (AnswerWeeklyChangesRequest{Changes: []WeeklyChangeAnswer{ok}}).Validate(); err == nil {
		t.Fatal("a request without an operation key was accepted")
	}
}

// liftWeek is one program lift with two open sets this week and one open set
// in a later week.
type liftWeek struct {
	lift ProgramLift
	sets []PlannedLiftSet
}

func newLiftWeek(program LiftTarget) liftWeek {
	lift := ProgramLift{ProgramID: uuid.New(), ProgramWorkoutID: uuid.New(), ExerciseID: uuid.New(), Name: "Back squat", Target: program}
	monday := uuid.New()
	set := func(workout uuid.UUID, date string) PlannedLiftSet {
		return PlannedLiftSet{SetID: uuid.New(), WorkoutID: workout, ExerciseID: lift.ExerciseID, Date: date, Open: true, Target: program}
	}
	return liftWeek{lift: lift, sets: []PlannedLiftSet{set(monday, "2026-12-14"), set(monday, "2026-12-14"), set(uuid.New(), "2026-12-21")}}
}

const liftWeekEnd = "2026-12-20"

func (w liftWeek) accept(to LiftTarget) (*LiftTargetWrites, error) {
	return PlanLiftTargets([]WeeklyChangeAnswer{accepted(w.lift.ExerciseID, w.lift.Target, to)},
		map[uuid.UUID]ProgramLift{w.lift.ExerciseID: w.lift}, w.sets, liftWeekEnd)
}

func conflictReason(t *testing.T, err error) string {
	t.Helper()
	var conflict *WeeklyChangeConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want a weekly change conflict", err)
	}
	return conflict.Reason
}

func TestPlanLiftTargetsProgramWithWeight(t *testing.T) {
	w := newLiftWeek(target(5, 185))
	writes, err := w.accept(target(5, 190))
	if err != nil {
		t.Fatal(err)
	}
	for _, set := range w.sets {
		if got := writes.Sets[set.SetID]; !got.Equal(target(5, 190)) {
			t.Errorf("set on %s = %+v, want 5 at 190", set.Date, got)
		}
	}
	if got := writes.Exercises[w.lift.ExerciseID]; !got.Equal(target(5, 190)) {
		t.Errorf("program = %+v, want 5 at 190", got)
	}
	if len(writes.Workouts) != 2 || !writes.Programs[w.lift.ProgramID] {
		t.Errorf("workouts = %v, programs = %v", writes.Workouts, writes.Programs)
	}
}

// A program that names no weight keeps naming none: only this week's sets
// carry the number, and later weeks open at what was last lifted.
func TestPlanLiftTargetsProgramWithoutWeight(t *testing.T) {
	w := newLiftWeek(target(8))
	writes, err := w.accept(target(8, 55))
	if err != nil {
		t.Fatal(err)
	}
	if len(writes.Sets) != 2 || len(writes.Exercises) != 0 || len(writes.Programs) != 0 {
		t.Fatalf("writes = %+v, want this week's two sets only", writes)
	}

	// Reps belong to the program either way.
	writes, err = w.accept(target(6, 55))
	if err != nil {
		t.Fatal(err)
	}
	if got := writes.Exercises[w.lift.ExerciseID]; !got.Equal(target(6)) {
		t.Errorf("program = %+v, want 6 reps and no weight", got)
	}
	if got := writes.Sets[w.sets[2].SetID]; !got.Equal(target(6)) {
		t.Errorf("later week = %+v, want 6 reps and no weight", got)
	}
}

func TestPlanLiftTargetsKeepsEditedLaterWeek(t *testing.T) {
	w := newLiftWeek(target(5, 185))
	w.sets[2].Target = target(5, 135)
	writes, err := w.accept(target(5, 190))
	if err != nil {
		t.Fatal(err)
	}
	if _, changed := writes.Sets[w.sets[2].SetID]; changed {
		t.Error("a later date the athlete edited was overwritten")
	}
}

func TestPlanLiftTargetsConflicts(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*liftWeek)
		reason string
	}{
		"one date edited":              {func(w *liftWeek) { w.sets[1].Target = target(5, 180) }, WeeklyChangeReasonTargetChanged},
		"a workout under way":          {func(w *liftWeek) { w.sets[0].Open, w.sets[0].Started = false, true }, WeeklyChangeReasonAlreadyStarted},
		"the week's workout is missed": {func(w *liftWeek) { w.sets[0].Open, w.sets[1].Open = false, false }, WeeklyChangeReasonNotPlanned},
		"nothing left this week":       {func(w *liftWeek) { w.sets = w.sets[2:] }, WeeklyChangeReasonNotPlanned},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLiftWeek(target(5, 185))
			tc.change(&w)
			writes, err := w.accept(target(5, 190))
			if got := conflictReason(t, err); got != tc.reason || writes != nil {
				t.Fatalf("reason = %s, writes = %v; want %s and none", got, writes, tc.reason)
			}
		})
	}
	w := newLiftWeek(target(5, 185))
	_, err := PlanLiftTargets([]WeeklyChangeAnswer{accepted(w.lift.ExerciseID, target(5, 180), target(5, 185))},
		map[uuid.UUID]ProgramLift{w.lift.ExerciseID: w.lift}, w.sets, liftWeekEnd)
	if got := conflictReason(t, err); got != WeeklyChangeReasonTargetChanged {
		t.Fatalf("reason = %s, want the program's change noticed", got)
	}
}

func TestPlanLiftTargetsSkipWritesNothing(t *testing.T) {
	w := newLiftWeek(target(5, 185))
	answer := accepted(w.lift.ExerciseID, w.lift.Target, target(5, 190))
	answer.Answer = WeeklyChangeSkipped
	w.sets = nil
	writes, err := PlanLiftTargets([]WeeklyChangeAnswer{answer}, map[uuid.UUID]ProgramLift{w.lift.ExerciseID: w.lift}, w.sets, liftWeekEnd)
	if err != nil || len(writes.Sets)+len(writes.Exercises) != 0 {
		t.Fatalf("writes = %+v, err = %v; want none", writes, err)
	}
}

func TestPlanLiftUndo(t *testing.T) {
	for name, tc := range map[string]struct{ from, to LiftTarget }{
		"a named weight":                  {target(5, 185), target(5, 190)},
		"no named weight":                 {target(8), target(8, 55)},
		"reps back to the range's bottom": {target(10), target(8, 55)},
	} {
		t.Run(name, func(t *testing.T) {
			w := newLiftWeek(tc.from)
			change := WeeklyChange{From: tc.from, To: tc.to}
			w.lift.Target = change.ProgramTarget()
			w.sets[0].Target, w.sets[1].Target, w.sets[2].Target = tc.to, tc.to, change.ProgramTarget()
			writes, err := PlanLiftUndo(change, w.lift, w.sets, liftWeekEnd)
			if err != nil {
				t.Fatal(err)
			}
			for _, set := range w.sets {
				got, changed := writes.Sets[set.SetID]
				if !changed {
					got = set.Target
				}
				if !got.Equal(tc.from) {
					t.Errorf("set on %s = %+v, want %+v", set.Date, got, tc.from)
				}
			}
			got, changed := writes.Exercises[w.lift.ExerciseID]
			if !changed {
				got = w.lift.Target
			}
			if !got.Equal(tc.from) {
				t.Errorf("program = %+v, want %+v", got, tc.from)
			}
		})
	}
}

func TestPlanLiftUndoLeavesLaterEditsAndStartedWeeks(t *testing.T) {
	change := WeeklyChange{From: target(5, 185), To: target(5, 190)}
	w := newLiftWeek(target(5, 200)) // the athlete set 200 after accepting
	writes, err := PlanLiftUndo(change, w.lift, w.sets, liftWeekEnd)
	if err != nil || len(writes.Sets)+len(writes.Exercises) != 0 {
		t.Fatalf("writes = %+v, err = %v; want the athlete's edit kept", writes, err)
	}
	w.sets[0].Started = true
	_, err = PlanLiftUndo(change, w.lift, w.sets, liftWeekEnd)
	if got := conflictReason(t, err); got != WeeklyChangeReasonAlreadyStarted {
		t.Fatalf("reason = %s, want already_started", got)
	}
}

func TestMatchWeeklyChanges(t *testing.T) {
	unitID, catalogID := uuid.New(), uuid.New()
	five, eight, ten := 5, 8, 10
	heavy := ProgramExercise{ID: uuid.New(), Name: "Back squat", TargetReps: &five}
	light := ProgramExercise{ID: uuid.New(), Name: " back  SQUAT", TargetReps: &eight}
	row := ProgramExercise{ID: uuid.New(), CatalogID: &catalogID, Name: "Renamed row", TargetReps: &ten}
	units := []ProgramWorkout{{ID: unitID, Exercises: []ProgramExercise{heavy, light, row}}}
	change := func(name string, reps int, catalog *uuid.UUID) WeeklyChange {
		return WeeklyChange{ID: uuid.New(), WeekStart: "2026-12-14", Status: WeeklyChangeAccepted, ProgramWorkoutID: &unitID,
			CatalogID: catalog, ExerciseName: name, From: target(reps), To: target(reps, 50)}
	}
	lightChange, heavyChange := change("Back squat", 8, nil), change("Back squat", 5, nil)
	rowChange := change("Row", 12, &catalogID) // its reps were edited in the same save
	goneChange, unitless := change("Bench press", 5, nil), change("Back squat", 5, nil)
	unitless.ProgramWorkoutID = nil

	matched := MatchWeeklyChanges([]WeeklyChange{lightChange, heavyChange, rowChange, goneChange, unitless}, units)
	if len(matched) != 3 || matched[lightChange.ID].ID != light.ID || matched[heavyChange.ID].ID != heavy.ID || matched[rowChange.ID].ID != row.ID {
		t.Fatalf("matched = %+v", matched)
	}

	// A skipped answer is known by the target it left alone, and one exercise
	// never takes two answers.
	skipped := change("Back squat", 5, nil)
	skipped.Status, skipped.To = WeeklyChangeSkipped, target(6, 50)
	again := change("Back squat", 5, nil)
	one := []ProgramWorkout{{ID: unitID, Exercises: []ProgramExercise{heavy}}}
	if matched := MatchWeeklyChanges([]WeeklyChange{skipped, again}, one); len(matched) != 1 || matched[skipped.ID].ID != heavy.ID {
		t.Fatalf("matched = %+v, want only the first", matched)
	}
}

func TestWeeklyChangeConflictErrorMessage(t *testing.T) {
	if got := (&WeeklyChangeConflictError{Message: "that week is over"}).Error(); got != "that week is over" {
		t.Fatalf("Error() = %q", got)
	}
}
