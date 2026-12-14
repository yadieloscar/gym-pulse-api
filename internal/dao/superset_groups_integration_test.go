//go:build integration

package dao

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func groupOf(value int) *int { return &value }

// supersetUnit is a Monday workout of three exercises with the given groups.
func supersetUnit(groups ...*int) model.ProgramWorkout {
	reps := 8
	unit := model.ProgramWorkout{Name: "Push", SequencePosition: 1, Weekdays: []int{1}}
	for index, name := range []string{"Bench", "Row", "Curl"} {
		unit.Exercises = append(unit.Exercises, model.ProgramExercise{
			Name: name, Category: "push", Modality: "strength", ExerciseOrder: index + 1,
			TargetSets: 2, TargetReps: &reps, SupersetGroup: groups[index],
		})
	}
	return unit
}

// grouping prints a workout's sets as "order.index name group".
func grouping(workout *model.ScheduledWorkout) []string {
	var out []string
	for _, set := range workout.RequiredSets {
		group := "-"
		if set.SupersetGroup != nil {
			group = fmt.Sprint(*set.SupersetGroup)
		}
		out = append(out, fmt.Sprintf("%d.%d %s %s", set.ExerciseOrder, set.SetIndex, set.ExerciseName, group))
	}
	return out
}

func (f *releaseFixture) startSupersetWeek(t *testing.T, groups ...*int) (*model.Program, *model.ScheduledWorkout) {
	t.Helper()
	saved := f.saveProgram(t, "Supersets", []model.ProgramWorkout{supersetUnit(groups...)})
	f.start(t, saved, fillToday, nil, 0)
	program, err := (&programDAO{pool: f.pool}).Get(f.ctx, f.userID, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	return program, f.sessionOn(t, program.ID, fillToday, "Push")
}

// FR-001, FR-002, FR-004: a program's groups are stored, read back, copied to
// its dated workouts, and a change to them re-lays the untouched ones.
func TestSupersetGroupsTravelFromAProgramToItsSessions(t *testing.T) {
	f := newReleaseFixture(t)
	program, today := f.startSupersetWeek(t, groupOf(1), groupOf(1), nil)

	exercises := program.Workouts[0].Exercises
	if exercises[0].SupersetGroup == nil || *exercises[0].SupersetGroup != 1 || exercises[1].SupersetGroup == nil || exercises[2].SupersetGroup != nil {
		t.Fatalf("stored program groups = %v %v %v", exercises[0].SupersetGroup, exercises[1].SupersetGroup, exercises[2].SupersetGroup)
	}
	want := []string{"1.1 Bench 1", "1.2 Bench 1", "2.1 Row 1", "2.2 Row 1", "3.1 Curl -", "3.2 Curl -"}
	if got := grouping(today); !slices.Equal(got, want) {
		t.Fatalf("today's sets = %v, want %v", got, want)
	}
	listed, err := f.schedules.List(f.ctx, f.userID, fillToday, fillToday)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || !slices.Equal(grouping(&listed[0]), want) {
		t.Fatalf("listed sets = %+v, want %v", listed, want)
	}

	// The athlete logs one Bench set today, then moves the group in the program.
	logSet(t, f, today, today.RequiredSets[0])
	f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) {
		unit.Exercises[0].SupersetGroup = nil
		unit.Exercises[1].SupersetGroup = groupOf(2)
		unit.Exercises[2].SupersetGroup = groupOf(2)
	})
	moved := []string{"1.1 Bench -", "1.2 Bench -", "2.1 Row 2", "2.2 Row 2", "3.1 Curl 2", "3.2 Curl 2"}
	nextWeek, _ := shiftDate(fillToday, 7)
	if got := grouping(f.sessionOn(t, program.ID, nextWeek, "Push")); !slices.Equal(got, moved) {
		t.Fatalf("next week's sets after the edit = %v, want %v", got, moved)
	}
	// The started workout keeps its logged set and agrees with the edit.
	started := f.load(t, today.ID)
	if got := grouping(started); !slices.Equal(got, moved) {
		t.Fatalf("the started workout after the edit = %v, want %v", got, moved)
	}
	if started.RequiredSets[0].ID != today.RequiredSets[0].ID || !started.RequiredSets[0].Checked {
		t.Fatalf("the logged set changed: %+v", started.RequiredSets[0])
	}
}

// FR-005: a swap keeps the group, a skip clears it from a member left alone,
// and removing a set changes nothing about groups.
func TestSupersetGroupsSurviveSwapSkipAndRemoveSet(t *testing.T) {
	f := newReleaseFixture(t)
	_, workout := f.startSupersetWeek(t, groupOf(1), groupOf(1), groupOf(1))

	swapped, _, err := f.mutations.SwapScheduledExercise(f.ctx, f.userID, workout.ID, 2, swapTo("Seated row", workout.Revision), releaseRecord("scheduled-workouts/exercise-swap"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1.1 Bench 1", "1.2 Bench 1", "2.1 Seated row 1", "2.2 Seated row 1", "3.1 Curl 1", "3.2 Curl 1"}
	if got := grouping(swapped); !slices.Equal(got, want) {
		t.Fatalf("after the swap = %v, want %v", got, want)
	}

	removed, _, err := f.mutations.RemoveScheduledSet(f.ctx, f.userID, workout.ID, 3, swapped.Revision, releaseRecord("scheduled-workouts/exercise-remove-set"))
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"1.1 Bench 1", "1.2 Bench 1", "2.1 Seated row 1", "2.2 Seated row 1", "3.1 Curl 1"}
	if got := grouping(removed); !slices.Equal(got, want) {
		t.Fatalf("after removing a set = %v, want %v", got, want)
	}

	// Skipping one of three leaves a group of two.
	record := releaseRecord("scheduled-workouts/exercise-skip")
	skipped, _, err := f.mutations.SkipScheduledExercise(f.ctx, f.userID, workout.ID, 1, removed.Revision, record)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"1.1 Seated row 1", "1.2 Seated row 1", "2.1 Curl 1"}
	if got := grouping(skipped); !slices.Equal(got, want) {
		t.Fatalf("after skipping one of three = %v, want %v", got, want)
	}
	// The same request again answers with the recorded workout.
	replay, replayed, err := f.mutations.SkipScheduledExercise(f.ctx, f.userID, workout.ID, 1, removed.Revision, record)
	if err != nil || !replayed || !slices.Equal(grouping(replay), want) {
		t.Fatalf("replayed skip: replayed=%v err=%v sets=%v", replayed, err, grouping(replay))
	}

	// Skipping one of two leaves an ordinary exercise.
	alone, _, err := f.mutations.SkipScheduledExercise(f.ctx, f.userID, workout.ID, 2, skipped.Revision, releaseRecord("scheduled-workouts/exercise-skip"))
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"1.1 Seated row -", "1.2 Seated row -"}
	if got := grouping(alone); !slices.Equal(got, want) {
		t.Fatalf("after skipping one of two = %v, want %v", got, want)
	}
}

// A skipped member that already has a logged set stays in the record, and
// the group stays with it: no performed set is renamed, removed, or regrouped.
func TestSkippingAStartedSupersetMemberKeepsItsLoggedSet(t *testing.T) {
	f := newReleaseFixture(t)
	_, workout := f.startSupersetWeek(t, groupOf(1), groupOf(1), nil)
	logSet(t, f, workout, workout.RequiredSets[0])
	workout = f.load(t, workout.ID)

	after, _, err := f.mutations.SkipScheduledExercise(f.ctx, f.userID, workout.ID, 1, workout.Revision, releaseRecord("scheduled-workouts/exercise-skip"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1.1 Bench 1", "2.1 Row 1", "2.2 Row 1", "3.1 Curl -", "3.2 Curl -"}
	if got := grouping(after); !slices.Equal(got, want) {
		t.Fatalf("after the skip = %v, want %v", got, want)
	}
	if !after.RequiredSets[0].Checked || after.RequiredSets[0].ID != workout.RequiredSets[0].ID {
		t.Fatalf("the logged set changed: %+v", after.RequiredSets[0])
	}
}

// User Story 2, scenario 4: the one-date edit stores the groups it is given.
func TestReplacingADatedWorkoutStoresItsSupersetGroups(t *testing.T) {
	f := newReleaseFixture(t)
	_, workout := f.startSupersetWeek(t, nil, nil, nil)
	for index := range workout.RequiredSets {
		if workout.RequiredSets[index].ExerciseOrder >= 2 {
			workout.RequiredSets[index].SupersetGroup = groupOf(4)
		}
	}
	after, _, err := f.mutations.ReplaceScheduledWorkout(f.ctx, f.userID, workout, workout.Revision, releaseRecord("scheduled-workouts/patch"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1.1 Bench -", "1.2 Bench -", "2.1 Row 4", "2.2 Row 4", "3.1 Curl 4", "3.2 Curl 4"}
	if got := grouping(after); !slices.Equal(got, want) {
		t.Fatalf("after the edit = %v, want %v", got, want)
	}
}

// FR-001, FR-008, User Story 3: a saved workout, the off-plan log made from
// it, and the export keep the groups; the database refuses a number out of range.
func TestSavedWorkoutAndItsLogKeepSupersetGroups(t *testing.T) {
	ctx, pool, logs, userID := newLogOnceFixture(t)
	templates := &templateDAO{pool: pool}
	intp := func(v int) *int { return &v }

	saved := &model.WorkoutTemplate{Name: "Push pull", TypeID: "push", SubtypeID: "general", Exercises: []model.Exercise{
		{Name: "Bench press", Sets: intp(3), Reps: intp(8), SupersetGroup: groupOf(1)},
		{Name: "Bent-over row", Sets: intp(3), Reps: intp(10), SupersetGroup: groupOf(1)},
		{Name: "Curl", Sets: intp(2), Reps: intp(12)},
	}}
	if err := templates.Create(ctx, userID, saved); err != nil {
		t.Fatal(err)
	}
	got, err := templates.GetByID(ctx, userID, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Exercises[0].SupersetGroup == nil || *got.Exercises[0].SupersetGroup != 1 || got.Exercises[1].SupersetGroup == nil || got.Exercises[2].SupersetGroup != nil {
		t.Fatalf("saved workout groups = %v %v %v", got.Exercises[0].SupersetGroup, got.Exercises[1].SupersetGroup, got.Exercises[2].SupersetGroup)
	}

	log := &model.DayLog{Date: "2026-12-01", TypeID: "push", SubtypeID: "general", TemplateID: &saved.ID, SetLogs: []model.SetLog{
		{ExerciseID: &got.Exercises[0].ID, SetIndex: 1, ActualReps: intp(8), Completed: true, SupersetGroup: groupOf(1)},
		{ExerciseID: &got.Exercises[1].ID, SetIndex: 1, ActualReps: intp(10), Completed: true, SupersetGroup: groupOf(1)},
		{ExerciseID: &got.Exercises[2].ID, SetIndex: 1, ActualReps: intp(12), Completed: true},
	}}
	if replayed, err := logs.CreateOnce(ctx, userID, log, "finish-superset", "hash-a"); err != nil || replayed {
		t.Fatalf("first create: replayed=%v err=%v", replayed, err)
	}
	// The same finish delivered twice creates one log.
	again := &model.DayLog{Date: log.Date, TypeID: log.TypeID, SubtypeID: log.SubtypeID, TemplateID: log.TemplateID, SetLogs: log.SetLogs}
	if replayed, err := logs.CreateOnce(ctx, userID, again, "finish-superset", "hash-a"); err != nil || !replayed {
		t.Fatalf("replay: replayed=%v err=%v", replayed, err)
	}
	if n := countDayLogs(t, ctx, pool, userID); n != 1 {
		t.Fatalf("day logs after a repeated finish = %d, want 1", n)
	}

	// Changing the saved workout later does not change the past workout.
	got.Exercises[0].SupersetGroup, got.Exercises[1].SupersetGroup = nil, nil
	if err := templates.Update(ctx, userID, got); err != nil {
		t.Fatal(err)
	}
	read, err := logs.GetByDate(ctx, userID, "2026-12-01")
	if err != nil {
		t.Fatal(err)
	}
	grouped := 0
	for _, set := range read.SetLogs {
		if set.SupersetGroup != nil && *set.SupersetGroup == 1 {
			grouped++
		}
	}
	if len(read.SetLogs) != 3 || grouped != 2 {
		t.Fatalf("logged sets = %+v, want three with two in group 1", read.SetLogs)
	}

	got.Exercises[0].SupersetGroup, got.Exercises[1].SupersetGroup = groupOf(3), groupOf(3)
	if err := templates.Update(ctx, userID, got); err != nil {
		t.Fatal(err)
	}
	export, err := NewExportDAO(pool).Export(ctx, userID, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(export.Templates) != 1 || export.Templates[0].Exercises[0].SupersetGroup == nil || *export.Templates[0].Exercises[0].SupersetGroup != 3 || export.Templates[0].Exercises[2].SupersetGroup != nil {
		t.Fatalf("export exercises = %+v", export.Templates[0].Exercises)
	}

	for table, sql := range map[string]string{
		"exercises": `UPDATE exercises SET superset_group=21 WHERE template_id=$1`,
		"set_logs":  `UPDATE set_logs SET superset_group=0 WHERE day_log_id IN (SELECT id FROM day_logs WHERE template_id=$1)`,
	} {
		if _, err := pool.Exec(ctx, sql, saved.ID); err == nil {
			t.Fatalf("%s accepted a group number out of range", table)
		}
	}
}
