//go:build integration

package dao

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// The scenarios below follow specs/048-weekly-changes/spec.md. fillToday
// (2026-11-16) is a Monday. The squat day is planned on Monday and Thursday,
// so one week holds the lift twice.

const thursdayThisWeek, mondayNextWeek = "2026-11-19", "2026-11-23"

func lift(reps int, weight ...float64) model.LiftTarget {
	target := model.LiftTarget{TargetReps: reps}
	if len(weight) == 1 {
		target.TargetWeight = &weight[0]
	}
	return target
}

// startSquatWeek starts a program with a squat at the given target and a row
// that names no weight, and returns it as stored.
func (f *releaseFixture) startSquatWeek(t *testing.T, squat model.LiftTarget) *model.Program {
	t.Helper()
	rowReps := 10
	unit := model.ProgramWorkout{Name: "Lower", SequencePosition: 1, Weekdays: []int{1, 4}, Exercises: []model.ProgramExercise{
		{Name: "Back squat", Category: "legs", Modality: "strength", ExerciseOrder: 1, TargetSets: 3, TargetReps: &squat.TargetReps, TargetWeight: squat.TargetWeight},
		{Name: "Row", Category: "back", Modality: "strength", ExerciseOrder: 2, TargetSets: 2, TargetReps: &rowReps},
	}}
	saved := f.saveProgram(t, "Squat week", []model.ProgramWorkout{unit})
	f.start(t, saved, fillToday, nil, 0)
	return f.storedProgram(t, saved.ID)
}

func (f *releaseFixture) storedProgram(t *testing.T, id uuid.UUID) *model.Program {
	t.Helper()
	program, err := (&programDAO{pool: f.pool}).Get(f.ctx, f.userID, id)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func answerLift(answer string, exercise model.ProgramExercise, from, to model.LiftTarget) model.WeeklyChangeAnswer {
	return model.WeeklyChangeAnswer{Kind: model.WeeklyChangeKindLiftTarget, Answer: answer, ProgramExerciseID: exercise.ID, From: from, To: to}
}

func (f *releaseFixture) answer(t *testing.T, changes ...model.WeeklyChangeAnswer) (*model.WeeklyChangesResponse, error) {
	t.Helper()
	record := releaseRecord("weekly-changes/answer")
	return NewWeeklyChangeDAO(f.pool).Answer(f.ctx, f.userID, model.AnswerWeeklyChangesRequest{OperationKey: record.OperationKey, WeekStart: fillToday, Changes: changes}, saveNoon, record)
}

func (f *releaseFixture) mustAnswer(t *testing.T, changes ...model.WeeklyChangeAnswer) []model.WeeklyChange {
	t.Helper()
	response, err := f.answer(t, changes...)
	if err != nil {
		t.Fatal(err)
	}
	return response.WeeklyChanges
}

func (f *releaseFixture) undo(change model.WeeklyChange, now time.Time) (*model.WeeklyChange, error) {
	return NewWeeklyChangeDAO(f.pool).Undo(f.ctx, f.userID, change.ID, change.Revision, now, releaseRecord("weekly-changes/undo"))
}

// expectTargets checks every set of the named exercise on a date.
func (f *releaseFixture) expectTargets(t *testing.T, programID uuid.UUID, date, exercise string, want model.LiftTarget) {
	t.Helper()
	found := 0
	for _, set := range f.sessionOn(t, programID, date, "Lower").RequiredSets {
		if set.ExerciseName != exercise {
			continue
		}
		found++
		got := model.LiftTarget{TargetReps: *set.TargetReps, TargetWeight: set.TargetWeight}
		if !got.Equal(want) {
			t.Errorf("%s on %s set %d = %d reps at %v, want %d at %v", exercise, date, set.SetIndex, got.TargetReps, value(got.TargetWeight), want.TargetReps, value(want.TargetWeight))
		}
	}
	if found == 0 {
		t.Errorf("no %s sets on %s", exercise, date)
	}
}

func value(weight *float64) any {
	if weight == nil {
		return nil
	}
	return *weight
}

func expectWeeklyConflict(t *testing.T, err error, reason string) {
	t.Helper()
	var conflict *model.WeeklyChangeConflictError
	if !errors.As(err, &conflict) || conflict.Reason != reason {
		t.Fatalf("err = %v, want a %s conflict", err, reason)
	}
}

// FR-003, FR-006: a program that names a weight takes the new one in every
// week; one that names none changes this week only.
func TestWeeklyChangeAcceptWritesWeekAndProgram(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	squat, row := program.Workouts[0].Exercises[0], program.Workouts[0].Exercises[1]
	before := f.sessionOn(t, program.ID, fillToday, "Lower")

	stored := f.mustAnswer(t,
		answerLift("accepted", squat, lift(5, 185), lift(5, 190)),
		answerLift("accepted", row, lift(10), lift(8, 55)))
	if len(stored) != 2 || stored[0].ExerciseName != "Back squat" || stored[0].Status != "accepted" || stored[0].WeekStart != fillToday ||
		stored[0].ProgramExerciseID == nil || *stored[0].ProgramExerciseID != squat.ID || stored[0].Revision != 1 || stored[1].From.TargetWeight != nil {
		t.Fatalf("stored = %+v", stored)
	}

	for _, date := range []string{fillToday, thursdayThisWeek} {
		f.expectTargets(t, program.ID, date, "Back squat", lift(5, 190))
		f.expectTargets(t, program.ID, date, "Row", lift(8, 55))
	}
	f.expectTargets(t, program.ID, mondayNextWeek, "Back squat", lift(5, 190))
	f.expectTargets(t, program.ID, mondayNextWeek, "Row", lift(8))
	after := f.storedProgram(t, program.ID)
	if got := after.Workouts[0].Exercises; *got[0].TargetWeight != 190 || got[1].TargetWeight != nil || *got[1].TargetReps != 8 {
		t.Fatalf("program = %+v", got)
	}
	if after.Revision != program.Revision+1 {
		t.Errorf("program revision = %d, want %d", after.Revision, program.Revision+1)
	}
	if got := f.sessionOn(t, program.ID, fillToday, "Lower").Revision; got != before.Revision+1 {
		t.Errorf("workout revision = %d, want %d", got, before.Revision+1)
	}
}

// FR-004, FR-005: one change that no longer fits stops the whole request.
func TestWeeklyChangeConflictsWriteNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*testing.T, *releaseFixture, *model.Program)
		reason  string
	}{
		"a date edited by hand": {func(t *testing.T, f *releaseFixture, p *model.Program) {
			f.exec(t, `UPDATE scheduled_sets SET target_weight=175 WHERE scheduled_workout_id=$1 AND exercise_order=1 AND set_index=2`, f.sessionOn(t, p.ID, thursdayThisWeek, "Lower").ID)
		}, model.WeeklyChangeReasonTargetChanged},
		"the program edited": {func(t *testing.T, f *releaseFixture, p *model.Program) {
			f.exec(t, `UPDATE program_exercises SET target_weight=200 WHERE id=$1`, p.Workouts[0].Exercises[0].ID)
		}, model.WeeklyChangeReasonTargetChanged},
		"a workout under way": {func(t *testing.T, f *releaseFixture, p *model.Program) {
			f.exec(t, `INSERT INTO workout_sessions (user_id,date,name,status,scheduled_workout_id) VALUES ($1,$2,'Lower','active',$3)`, f.userID, fillToday, f.sessionOn(t, p.ID, fillToday, "Lower").ID)
		}, model.WeeklyChangeReasonAlreadyStarted},
		"no workout left": {func(t *testing.T, f *releaseFixture, p *model.Program) {
			f.exec(t, `UPDATE scheduled_workouts SET status='missed', finalized_at=now() WHERE user_id=$1 AND date BETWEEN $2 AND $3`, f.userID, fillToday, "2026-11-22")
		}, model.WeeklyChangeReasonNotPlanned},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReleaseFixture(t)
			program := f.startSquatWeek(t, lift(5, 185))
			tc.prepare(t, f, program)
			before := f.snapshot(t)
			_, err := f.answer(t, answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190)))
			expectWeeklyConflict(t, err, tc.reason)
			if after := f.snapshot(t); after != before {
				t.Fatal("a refused change wrote something")
			}
			if n := f.count(t, `SELECT count(*) FROM weekly_changes WHERE user_id=$1`, f.userID); n != 0 {
				t.Fatalf("%d answers stored, want none", n)
			}
		})
	}
}

// FR-006: a later date the athlete edited keeps its target.
func TestWeeklyChangeKeepsEditedLaterDate(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	f.exec(t, `UPDATE scheduled_sets SET target_weight=135 WHERE scheduled_workout_id=$1 AND exercise_order=1`, f.sessionOn(t, program.ID, mondayNextWeek, "Lower").ID)
	f.mustAnswer(t, answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190)))
	f.expectTargets(t, program.ID, mondayNextWeek, "Back squat", lift(5, 135))
	f.expectTargets(t, program.ID, "2026-11-26", "Back squat", lift(5, 190))
}

// FR-008, FR-009: undo restores everything, the lift may be answered again,
// and a second answer without an undo is refused.
func TestWeeklyChangeUndoAndAnswerAgain(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	squat, row := program.Workouts[0].Exercises[0], program.Workouts[0].Exercises[1]
	squatUp, rowUp := answerLift("accepted", squat, lift(5, 185), lift(5, 190)), answerLift("accepted", row, lift(10), lift(8, 55))
	stored := f.mustAnswer(t, squatUp, rowUp)
	_, err := f.answer(t, squatUp)
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonAlreadyAnswered)

	for _, change := range stored {
		undone, err := f.undo(change, saveNoon)
		if err != nil {
			t.Fatal(err)
		}
		if undone.Status != model.WeeklyChangeUndone || undone.Revision != 2 {
			t.Fatalf("undone = %+v", undone)
		}
	}
	for _, date := range []string{fillToday, thursdayThisWeek, mondayNextWeek} {
		f.expectTargets(t, program.ID, date, "Back squat", lift(5, 185))
		f.expectTargets(t, program.ID, date, "Row", lift(10))
	}
	if got := f.storedProgram(t, program.ID).Workouts[0].Exercises; *got[0].TargetWeight != 185 || *got[1].TargetReps != 10 || got[1].TargetWeight != nil {
		t.Fatalf("program = %+v", got)
	}
	var conflict *model.ConflictError
	if _, err := f.undo(stored[0], saveNoon); !errors.As(err, &conflict) || conflict.Actual != 2 {
		t.Fatalf("a second undo = %v, want a revision conflict", err)
	}
	f.mustAnswer(t, squatUp)
	f.expectTargets(t, program.ID, fillToday, "Back squat", lift(5, 190))
}

func TestWeeklyChangeUndoRefusals(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	change := f.mustAnswer(t, answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190)))[0]
	_, err := f.undo(change, saveNoon.AddDate(0, 0, 7))
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonWeekOver)

	f.exec(t, `INSERT INTO workout_sessions (user_id,date,name,status,scheduled_workout_id) VALUES ($1,$2,'Lower','completed',$3)`, f.userID, fillToday, f.sessionOn(t, program.ID, fillToday, "Lower").ID)
	_, err = f.undo(change, saveNoon)
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonAlreadyStarted)
	f.expectTargets(t, program.ID, thursdayThisWeek, "Back squat", lift(5, 190))

	// The exercise leaves the program: the answer stays as history.
	f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) {
		unit.Exercises = unit.Exercises[1:]
		unit.Exercises[0].ExerciseOrder = 1
	})
	_, err = f.undo(change, saveNoon)
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonNotPlanned)
}

// FR-007: a program save rewrites the unit's exercises under new ids. The
// answers follow them, and a weight only the week holds is applied again.
func TestWeeklyChangeSurvivesProgramSave(t *testing.T) {
	for name, edit := range map[string]func(*model.ProgramWorkout){
		"another set on the row": func(unit *model.ProgramWorkout) { unit.Exercises[1].TargetSets = 4 },
		"new weekdays":           func(unit *model.ProgramWorkout) { unit.Weekdays = []int{2, 4} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReleaseFixture(t)
			program := f.startSquatWeek(t, lift(5))
			squat, row := program.Workouts[0].Exercises[0], program.Workouts[0].Exercises[1]
			f.mustAnswer(t, answerLift("accepted", squat, lift(5), lift(5, 190)), answerLift("skipped", row, lift(10), lift(8, 55)))

			saved := f.saveUnits(t, program.ID, edit)
			f.expectTargets(t, program.ID, thursdayThisWeek, "Back squat", lift(5, 190))
			f.expectTargets(t, program.ID, thursdayThisWeek, "Row", lift(10))
			f.expectTargets(t, program.ID, "2026-11-26", "Back squat", lift(5))

			changes, err := NewWeeklyChangeDAO(f.pool).List(f.ctx, f.userID, fillToday, fillToday, model.WeeklyChangeKinds)
			if err != nil || len(changes) != 2 {
				t.Fatalf("changes = %+v, err = %v", changes, err)
			}
			for i, want := range saved.Workouts[0].Exercises {
				if changes[i].ProgramExerciseID == nil || *changes[i].ProgramExerciseID != want.ID {
					t.Errorf("%s points at %v, want %s", changes[i].ExerciseName, changes[i].ProgramExerciseID, want.ID)
				}
			}
			if _, err := f.undo(changes[0], saveNoon); err != nil {
				t.Fatal(err)
			}
			f.expectTargets(t, program.ID, thursdayThisWeek, "Back squat", lift(5))
		})
	}

	t.Run("the athlete set other reps", func(t *testing.T) {
		f := newReleaseFixture(t)
		program := f.startSquatWeek(t, lift(5))
		f.mustAnswer(t, answerLift("accepted", program.Workouts[0].Exercises[0], lift(5), lift(5, 190)))
		f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) { *unit.Exercises[0].TargetReps = 3 })
		f.expectTargets(t, program.ID, thursdayThisWeek, "Back squat", lift(3))
	})
}

// FR-001: another athlete's exercise and change read as missing.
func TestWeeklyChangesArePrivateToTheirOwner(t *testing.T) {
	f, other := newReleaseFixture(t), newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	squat := answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190))
	var missing *model.NotFoundError
	if _, err := other.answer(t, squat); !errors.As(err, &missing) {
		t.Fatalf("foreign exercise: err = %v, want not found", err)
	}
	change := f.mustAnswer(t, squat)[0]
	if _, err := other.undo(change, saveNoon); !errors.As(err, &missing) {
		t.Fatalf("foreign change: err = %v, want not found", err)
	}
	listed, err := NewWeeklyChangeDAO(f.pool).List(f.ctx, other.userID, "2026-01-01", "2026-12-31", model.WeeklyChangeKinds)
	if err != nil || listed == nil || len(listed) != 0 {
		t.Fatalf("foreign list = %#v, err = %v", listed, err)
	}
}

// FR-012 and the one-answer rule under two requests at once.
func TestWeeklyChangeConcurrentAnswers(t *testing.T) {
	for _, sameKey := range []bool{true, false} {
		f := newReleaseFixture(t)
		program := f.startSquatWeek(t, lift(5, 185))
		request := model.AnswerWeeklyChangesRequest{WeekStart: fillToday, Changes: []model.WeeklyChangeAnswer{
			answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190))}}
		records := []model.IdempotencyRecord{releaseRecord("weekly-changes/answer"), releaseRecord("weekly-changes/answer")}
		if sameKey {
			records[1] = records[0]
		}
		blocker := f.blockDomain(t, programLockNamespace)
		results := make(chan releaseResult, 2)
		for _, record := range records {
			go func() {
				response, err := NewWeeklyChangeDAO(f.pool).Answer(f.ctx, f.userID, request, saveNoon, record)
				results <- releaseResult{value: response, err: err}
			}()
		}
		f.waitForAdvisoryWaiters(t, 2)
		if err := blocker.Commit(f.ctx); err != nil {
			t.Fatal(err)
		}
		a, b := <-results, <-results
		if sameKey {
			if a.err != nil || b.err != nil {
				t.Fatalf("errors = %v, %v", a.err, b.err)
			}
			assertSameResult(t, a.value, b.value)
		} else {
			if a.err == nil {
				a, b = b, a
			}
			expectWeeklyConflict(t, a.err, model.WeeklyChangeReasonAlreadyAnswered)
			if b.err != nil {
				t.Fatal(b.err)
			}
		}
		if n := f.count(t, `SELECT count(*) FROM weekly_changes WHERE user_id=$1`, f.userID); n != 1 {
			t.Fatalf("%d answers stored, want 1", n)
		}
		f.expectTargets(t, program.ID, fillToday, "Back squat", lift(5, 190))
	}
}

func TestWeeklyChangeAnswerRollsBack(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	f.injectFailure(t, "idempotency_records")
	assertInjectedRollback(t, f, func() error {
		_, err := f.answer(t, answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 190)))
		return err
	})
}
