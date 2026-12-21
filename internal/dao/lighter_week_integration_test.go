//go:build integration

package dao

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// The scenarios below follow specs/048-weekly-changes/spec.md, amendment A1.
// The squat week (see weekly_change_integration_test.go) holds "Lower" on
// Monday 2026-11-16, which is today, and on Thursday: three squats and two
// rows each.

// lighterWorkout names every exercise of a workout that has two sets or
// more, keeping 2 of 3 and 1 of 2.
func lighterWorkout(workout *model.ScheduledWorkout) model.LighterWorkoutAnswer {
	answer := model.LighterWorkoutAnswer{ScheduledWorkoutID: workout.ID, ExpectedRevision: workout.Revision}
	counts := map[int]int{}
	var orders []int
	for _, set := range workout.RequiredSets {
		if counts[set.ExerciseOrder] == 0 {
			orders = append(orders, set.ExerciseOrder)
		}
		counts[set.ExerciseOrder]++
	}
	for _, order := range orders {
		if sets := counts[order]; sets >= 2 {
			answer.Exercises = append(answer.Exercises, model.LighterExerciseAnswer{ExerciseOrder: order, Sets: sets, Keep: (sets + 1) / 2})
		}
	}
	return answer
}

func lighterWeek(answer string, workouts ...*model.ScheduledWorkout) model.WeeklyChangeAnswer {
	change := model.WeeklyChangeAnswer{Kind: model.WeeklyChangeKindLighterWeek, Answer: answer}
	for _, workout := range workouts {
		change.Workouts = append(change.Workouts, lighterWorkout(workout))
	}
	return change
}

// setCounts returns how many sets each exercise of a workout holds.
func setCounts(workout *model.ScheduledWorkout) map[string]int {
	counts := map[string]int{}
	for _, set := range workout.RequiredSets {
		counts[set.ExerciseName]++
	}
	return counts
}

func (f *releaseFixture) expectSets(t *testing.T, programID uuid.UUID, date string, squats, rows int) {
	t.Helper()
	if got := setCounts(f.sessionOn(t, programID, date, "Lower")); got["Back squat"] != squats || got["Row"] != rows {
		t.Errorf("%s holds %d squats and %d rows, want %d and %d", date, got["Back squat"], got["Row"], squats, rows)
	}
}

// plannedSets is every planned set of the athlete, as stored.
func (f *releaseFixture) plannedSets(t *testing.T) string {
	t.Helper()
	var sets string
	if err := f.pool.QueryRow(f.ctx, `
		SELECT COALESCE(jsonb_agg(to_jsonb(s) ORDER BY s.id), '[]')::text
		FROM scheduled_sets s JOIN scheduled_workouts w ON w.id=s.scheduled_workout_id WHERE w.user_id=$1`, f.userID).Scan(&sets); err != nil {
		t.Fatal(err)
	}
	return sets
}

func (f *releaseFixture) lighterWeeks(t *testing.T) []model.WeeklyChange {
	t.Helper()
	changes, err := NewWeeklyChangeDAO(f.pool).List(f.ctx, f.userID, fillToday, fillToday, []string{model.WeeklyChangeKindLighterWeek})
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

// Scenarios 7 and 8, FR-015, FR-018: one row, the last sets gone from the
// named workouts only, the program untouched, and a retry changes nothing.
func TestLighterWeekAcceptRemovesTheLastSets(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
	request := model.AnswerWeeklyChangesRequest{WeekStart: fillToday, Changes: []model.WeeklyChangeAnswer{lighterWeek("accepted", thursday, monday)}}
	record := releaseRecord("weekly-changes/answer")
	request.OperationKey = record.OperationKey

	response, err := NewWeeklyChangeDAO(f.pool).Answer(f.ctx, f.userID, request, saveNoon, record)
	if err != nil {
		t.Fatal(err)
	}
	stored := response.WeeklyChanges
	if len(stored) != 1 || stored[0].Kind != model.WeeklyChangeKindLighterWeek || stored[0].Status != "accepted" || stored[0].ProgramExerciseID != nil ||
		len(stored[0].Workouts) != 2 || stored[0].Workouts[0].ScheduledWorkoutID != monday.ID || stored[0].Workouts[1].Date != thursdayThisWeek ||
		stored[0].Workouts[0].Exercises[0] != (model.LighterExercise{ExerciseOrder: 1, ExerciseName: "Back squat", Sets: 3, Keep: 2}) ||
		stored[0].Workouts[0].Exercises[1] != (model.LighterExercise{ExerciseOrder: 2, ExerciseName: "Row", Sets: 2, Keep: 1}) {
		t.Fatalf("stored = %+v", stored)
	}
	for _, date := range []string{fillToday, thursdayThisWeek} {
		f.expectSets(t, program.ID, date, 2, 1)
		f.expectTargets(t, program.ID, date, "Back squat", lift(5, 185))
	}
	f.expectSets(t, program.ID, mondayNextWeek, 3, 2)
	for _, set := range f.sessionOn(t, program.ID, thursdayThisWeek, "Lower").RequiredSets {
		if set.ExerciseName == "Back squat" && set.SetIndex > 2 {
			t.Errorf("squat set %d was not removed", set.SetIndex)
		}
	}
	if got := f.sessionOn(t, program.ID, fillToday, "Lower").Revision; got != monday.Revision+1 {
		t.Errorf("workout revision = %d, want %d", got, monday.Revision+1)
	}
	if after := f.storedProgram(t, program.ID); after.Revision != program.Revision || after.Workouts[0].Exercises[0].TargetSets != 3 {
		t.Errorf("the program changed: revision %d, squat sets %d", after.Revision, after.Workouts[0].Exercises[0].TargetSets)
	}

	// A lost answer is sent again with the same key.
	before := f.plannedSets(t)
	again, err := NewWeeklyChangeDAO(f.pool).Answer(f.ctx, f.userID, request, saveNoon, record)
	if err != nil {
		t.Fatal(err)
	}
	assertSameResult(t, response, again)
	if f.plannedSets(t) != before {
		t.Fatal("a retry removed sets again")
	}

	// Lifts only unless the kind is asked for.
	lifts, err := NewWeeklyChangeDAO(f.pool).List(f.ctx, f.userID, fillToday, fillToday, []string{model.WeeklyChangeKindLiftTarget})
	if err != nil || len(lifts) != 0 || len(f.lighterWeeks(t)) != 1 {
		t.Fatalf("lifts = %+v (%v), lighter weeks = %d", lifts, err, len(f.lighterWeeks(t)))
	}
	_, err = f.answer(t, lighterWeek("skipped"))
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonAlreadyAnswered)
}

// Scenario 9, FR-016: a workout that no longer fits stops the whole request.
func TestLighterWeekConflictsWriteNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*testing.T, *releaseFixture, *model.ScheduledWorkout)
		reason  string
	}{
		"edited on another phone": {func(t *testing.T, f *releaseFixture, thursday *model.ScheduledWorkout) {
			f.exec(t, `UPDATE scheduled_workouts SET revision=revision+1 WHERE id=$1`, thursday.ID)
		}, model.WeeklyChangeReasonTargetChanged},
		"a set added without a new revision": {func(t *testing.T, f *releaseFixture, thursday *model.ScheduledWorkout) {
			f.exec(t, `INSERT INTO scheduled_sets (scheduled_workout_id, exercise_name, exercise_category, exercise_modality, exercise_order, set_index, target_reps)
				VALUES ($1,'Back squat','legs','strength',1,4,5)`, thursday.ID)
		}, model.WeeklyChangeReasonTargetChanged},
		"under way": {func(t *testing.T, f *releaseFixture, thursday *model.ScheduledWorkout) {
			f.exec(t, `INSERT INTO workout_sessions (user_id,date,name,status,scheduled_workout_id) VALUES ($1,$2,'Lower','active',$3)`, f.userID, thursdayThisWeek, thursday.ID)
		}, model.WeeklyChangeReasonAlreadyStarted},
		"missed": {func(t *testing.T, f *releaseFixture, thursday *model.ScheduledWorkout) {
			f.exec(t, `UPDATE scheduled_workouts SET status='missed', finalized_at=now() WHERE id=$1`, thursday.ID)
		}, model.WeeklyChangeReasonNotPlanned},
		"moved to next week": {func(t *testing.T, f *releaseFixture, thursday *model.ScheduledWorkout) {
			f.exec(t, `UPDATE scheduled_workouts SET date='2026-11-24' WHERE id=$1`, thursday.ID)
		}, model.WeeklyChangeReasonNotPlanned},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReleaseFixture(t)
			program := f.startSquatWeek(t, lift(5, 185))
			monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
			change := lighterWeek("accepted", monday, thursday)
			tc.prepare(t, f, thursday)
			before := f.snapshot(t)
			_, err := f.answer(t, change)
			expectWeeklyConflict(t, err, tc.reason)
			var conflict *model.WeeklyChangeConflictError
			if errors.As(err, &conflict); conflict.ScheduledWorkoutID == nil || *conflict.ScheduledWorkoutID != thursday.ID {
				t.Errorf("the conflict names %v, want Thursday's workout", conflict.ScheduledWorkoutID)
			}
			if after := f.snapshot(t); after != before {
				t.Fatal("a refused lighter week wrote something")
			}
			if n := f.count(t, `SELECT count(*) FROM weekly_changes WHERE user_id=$1`, f.userID); n != 0 {
				t.Fatalf("%d answers stored, want none", n)
			}
		})
	}
}

// Scenario 10, FR-019, FR-020: undo before training puts every set back as it
// was, and the week may be answered again.
func TestLighterWeekUndoBeforeTraining(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	before := f.plannedSets(t)
	monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
	change := f.mustAnswer(t, lighterWeek("accepted", monday, thursday))[0]

	undone, err := f.undo(change, saveNoon)
	if err != nil {
		t.Fatal(err)
	}
	if undone.Status != model.WeeklyChangeUndone || undone.Revision != 2 || undone.Kind != model.WeeklyChangeKindLighterWeek {
		t.Fatalf("undone = %+v", undone)
	}
	if after := f.plannedSets(t); after != before {
		t.Fatalf("the sets are not as they were:\n%s\n%s", before, after)
	}
	if got := f.sessionOn(t, program.ID, thursdayThisWeek, "Lower").Revision; got != thursday.Revision+2 {
		t.Errorf("workout revision = %d, want %d", got, thursday.Revision+2)
	}
	f.mustAnswer(t, lighterWeek("accepted", f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")))
	f.expectSets(t, program.ID, thursdayThisWeek, 2, 1)
}

// Scenario 11, FR-019: a workout done lighter stays; the rest is full again.
// Once every workout has started there is nothing left to put back.
func TestLighterWeekUndoAfterTraining(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
	change := f.mustAnswer(t, lighterWeek("accepted", monday, thursday))[0]
	_, err := f.undo(change, saveNoon.AddDate(0, 0, 7))
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonWeekOver)

	f.exec(t, `INSERT INTO workout_sessions (user_id,date,name,status,scheduled_workout_id) VALUES ($1,$2,'Lower','completed',$3)`, f.userID, fillToday, monday.ID)
	if _, err := f.undo(change, saveNoon); err != nil {
		t.Fatal(err)
	}
	f.expectSets(t, program.ID, fillToday, 2, 1)
	f.expectSets(t, program.ID, thursdayThisWeek, 3, 2)

	t.Run("nothing left", func(t *testing.T) {
		f := newReleaseFixture(t)
		program := f.startSquatWeek(t, lift(5, 185))
		monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
		change := f.mustAnswer(t, lighterWeek("accepted", monday, thursday))[0]
		for _, workout := range []*model.ScheduledWorkout{monday, thursday} {
			f.exec(t, `INSERT INTO workout_sessions (user_id,date,name,status,scheduled_workout_id) VALUES ($1,$2,'Lower','completed',$3)`, f.userID, workout.Date, workout.ID)
		}
		_, err := f.undo(change, saveNoon)
		expectWeeklyConflict(t, err, model.WeeklyChangeReasonAlreadyStarted)
		f.expectSets(t, program.ID, thursdayThisWeek, 2, 1)
	})
}

// Scenario 12, FR-020: a skip is one row that changes nothing, read by the
// other phone, and it may be taken back.
func TestLighterWeekSkip(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	before := f.plannedSets(t)
	skipped := f.mustAnswer(t, lighterWeek("skipped"))[0]
	if skipped.Status != "skipped" || len(skipped.Workouts) != 0 || f.plannedSets(t) != before {
		t.Fatalf("skipped = %+v", skipped)
	}
	if listed := f.lighterWeeks(t); len(listed) != 1 || listed[0].Status != "skipped" {
		t.Fatalf("listed = %+v", listed)
	}
	monday := f.sessionOn(t, program.ID, fillToday, "Lower")
	_, err := f.answer(t, lighterWeek("accepted", monday))
	expectWeeklyConflict(t, err, model.WeeklyChangeReasonAlreadyAnswered)
	if _, err := f.undo(skipped, saveNoon); err != nil {
		t.Fatal(err)
	}
	f.mustAnswer(t, lighterWeek("accepted", monday))
	f.expectSets(t, program.ID, fillToday, 2, 1)
}

// FR-023: a step down accepted beside a lighter week is kept when the sets
// come back, in either order.
func TestLighterWeekBesideALiftChange(t *testing.T) {
	for _, together := range []bool{true, false} {
		f := newReleaseFixture(t)
		program := f.startSquatWeek(t, lift(5, 185))
		monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
		down := answerLift("accepted", program.Workouts[0].Exercises[0], lift(5, 185), lift(5, 175))
		var lighter model.WeeklyChange
		if together {
			lighter = f.mustAnswer(t, down, lighterWeek("accepted", monday, thursday))[1]
		} else {
			lighter = f.mustAnswer(t, lighterWeek("accepted", monday, thursday))[0]
			f.mustAnswer(t, down)
		}
		f.expectSets(t, program.ID, thursdayThisWeek, 2, 1)
		f.expectTargets(t, program.ID, thursdayThisWeek, "Back squat", lift(5, 175))
		if _, err := f.undo(lighter, saveNoon); err != nil {
			t.Fatal(err)
		}
		for _, date := range []string{fillToday, thursdayThisWeek} {
			f.expectSets(t, program.ID, date, 3, 2)
			f.expectTargets(t, program.ID, date, "Back squat", lift(5, 175))
		}
	}
}

// FR-021: a program save that lays a changed workout out again ends the
// lighter week; a save that leaves the workouts alone does not.
func TestLighterWeekAndProgramSaves(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	monday, thursday := f.sessionOn(t, program.ID, fillToday, "Lower"), f.sessionOn(t, program.ID, thursdayThisWeek, "Lower")
	f.mustAnswer(t, lighterWeek("accepted", monday, thursday))

	f.saveUnits(t, program.ID, func(*model.ProgramWorkout) {})
	if listed := f.lighterWeeks(t); len(listed) != 1 || listed[0].Status != "accepted" {
		t.Fatalf("after a save that changed nothing: %+v", listed)
	}
	f.expectSets(t, program.ID, thursdayThisWeek, 2, 1)

	f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) { unit.Exercises[1].TargetSets = 4 })
	if listed := f.lighterWeeks(t); len(listed) != 1 || listed[0].Status != "undone" || listed[0].Revision != 2 {
		t.Fatalf("after a save that laid the workouts out again: %+v", listed)
	}
	for _, date := range []string{fillToday, thursdayThisWeek} {
		f.expectSets(t, program.ID, date, 3, 4)
	}
}

// FR-001, FR-016: another athlete's workout reads as missing, and theirs is
// untouched.
func TestLighterWeekIsPrivateToItsOwner(t *testing.T) {
	f, other := newReleaseFixture(t), newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	monday := f.sessionOn(t, program.ID, fillToday, "Lower")
	var missing *model.NotFoundError
	if _, err := other.answer(t, lighterWeek("accepted", monday)); !errors.As(err, &missing) {
		t.Fatalf("foreign workout: err = %v, want not found", err)
	}
	f.expectSets(t, program.ID, fillToday, 3, 2)
	change := f.mustAnswer(t, lighterWeek("accepted", monday))[0]
	if _, err := other.undo(change, saveNoon); !errors.As(err, &missing) {
		t.Fatalf("foreign change: err = %v, want not found", err)
	}
	if listed := other.lighterWeeks(t); len(listed) != 0 {
		t.Fatalf("foreign list = %+v", listed)
	}
}

// FR-022: the export holds the answer and what it kept, and nothing else.
func TestLighterWeekInExport(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	f.mustAnswer(t, lighterWeek("accepted", f.sessionOn(t, program.ID, fillToday, "Lower")))
	export, err := NewExportDAO(f.pool).Export(f.ctx, f.userID, saveNoon)
	if err != nil {
		t.Fatal(err)
	}
	if len(export.WeeklyChanges) != 1 || export.WeeklyChanges[0].Kind != model.WeeklyChangeKindLighterWeek || len(export.WeeklyChanges[0].Workouts) != 1 ||
		export.WeeklyChanges[0].Workouts[0].Exercises[0].Keep != 2 {
		t.Fatalf("export = %+v", export.WeeklyChanges)
	}
	body, err := json.Marshal(export.WeeklyChanges)
	if err != nil || strings.Contains(string(body), "removed_sets") {
		t.Fatalf("export = %s (%v)", body, err)
	}
}

func TestLighterWeekAnswerRollsBack(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startSquatWeek(t, lift(5, 185))
	monday := f.sessionOn(t, program.ID, fillToday, "Lower")
	f.injectFailure(t, "idempotency_records")
	assertInjectedRollback(t, f, func() error {
		_, err := f.answer(t, lighterWeek("accepted", monday))
		return err
	})
}
