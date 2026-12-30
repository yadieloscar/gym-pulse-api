//go:build integration

package dao

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// loggedSets prints a day's sets as "name index saved|added".
func loggedSets(log *model.DayLog) []string {
	var out []string
	for _, set := range log.SetLogs {
		kind := "saved"
		if set.ExerciseID == nil {
			kind = "added"
		}
		out = append(out, fmt.Sprintf("%s %d %s", set.ExerciseName, set.SetIndex, kind))
	}
	return out
}

// Spec 050: a workout from a saved workout also stores the sets of exercises
// the athlete added while training. They are read back after the saved
// workout's sets in the order sent, they count for the lift's history and
// records, and the saved workout itself does not change.
func TestOffPlanLogStoresExercisesAddedDuringTheWorkout(t *testing.T) {
	ctx, pool, logs, userID := newLogOnceFixture(t)
	templates := &templateDAO{pool: pool}
	intp := func(v int) *int { return &v }
	weight := func(v float64) *float64 { return &v }

	saved := &model.WorkoutTemplate{Name: "Arms", TypeID: "pull", SubtypeID: "general", Exercises: []model.Exercise{
		{Name: "Barbell Curl", Sets: intp(3), Reps: intp(10)},
	}}
	if err := templates.Create(ctx, userID, saved); err != nil {
		t.Fatal(err)
	}
	curl := saved.Exercises[0].ID
	added := func(name string, index, reps int, kg float64) model.SetLog {
		return model.SetLog{
			ExerciseName: name, ExerciseCategory: "pull", ExerciseModality: "strength",
			SetIndex: index, ActualReps: intp(reps), ActualWeight: weight(kg), Completed: true,
		}
	}
	// Sent out of name order on purpose: the order sent is the order read.
	log := &model.DayLog{Date: "2026-12-02", TypeID: "pull", SubtypeID: "general", TemplateID: &saved.ID, SetLogs: []model.SetLog{
		{ExerciseID: &curl, SetIndex: 1, ActualReps: intp(10), ActualWeight: weight(45), Completed: true},
		added("Lat Pulldown", 1, 10, 120),
		added("Lat Pulldown", 2, 8, 130),
		added("Face Pull", 1, 15, 40),
		{ExerciseName: "Rowing Machine", ExerciseCategory: "pull", ExerciseModality: "cardio", SetIndex: 1, DurationSeconds: intp(600), Completed: true},
	}}
	if replayed, err := logs.CreateOnce(ctx, userID, log, "finish-added", "hash-a"); err != nil || replayed {
		t.Fatalf("first create: replayed=%v err=%v", replayed, err)
	}
	for index, set := range log.SetLogs {
		if set.ID == uuid.Nil {
			t.Fatalf("set %d has no id after the save", index)
		}
	}

	want := []string{"Barbell Curl 1 saved", "Lat Pulldown 1 added", "Lat Pulldown 2 added", "Face Pull 1 added", "Rowing Machine 1 added"}
	read, err := logs.GetByDate(ctx, userID, "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if got := loggedSets(read); !slices.Equal(got, want) {
		t.Fatalf("logged sets = %v, want %v", got, want)
	}
	pulldown := read.SetLogs[2]
	if pulldown.ExerciseCategory != "pull" || pulldown.ExerciseModality != "strength" || pulldown.ActualWeight == nil || *pulldown.ActualWeight != 130 {
		t.Fatalf("stored added set = %+v", pulldown)
	}
	if rower := read.SetLogs[4]; rower.ExerciseModality != "cardio" || rower.DurationSeconds == nil || *rower.DurationSeconds != 600 {
		t.Fatalf("stored cardio set = %+v", rower)
	}

	// The same finish delivered twice stores each set once.
	again := &model.DayLog{Date: log.Date, TypeID: log.TypeID, SubtypeID: log.SubtypeID, TemplateID: log.TemplateID, SetLogs: slices.Clone(log.SetLogs)}
	if replayed, err := logs.CreateOnce(ctx, userID, again, "finish-added", "hash-a"); err != nil || !replayed {
		t.Fatalf("replay: replayed=%v err=%v", replayed, err)
	}
	var stored int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM set_logs sl JOIN day_logs dl ON dl.id = sl.day_log_id WHERE dl.user_id = $1`, userID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != len(want) {
		t.Fatalf("stored sets after a repeated finish = %d, want %d", stored, len(want))
	}

	// The saved workout still holds only its own exercise.
	after, err := templates.GetByID(ctx, userID, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Exercises) != 1 || after.Exercises[0].Name != "Barbell Curl" {
		t.Fatalf("saved workout exercises = %+v", after.Exercises)
	}

	// The added lift has a history and a best set under its name.
	page, err := logs.ExerciseSessions(ctx, userID, model.ExerciseSessionsFilter{Names: []string{"lat pulldown"}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || len(page.Sessions[0].Sets) != 2 {
		t.Fatalf("lat pulldown sessions = %+v", page.Sessions)
	}
	bests, err := logs.LiftBests(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	var best *model.LiftWorkoutBest
	for index := range bests {
		if bests[index].NameKey == "lat pulldown" {
			best = &bests[index]
		}
		if bests[index].NameKey == "rowing machine" {
			t.Fatalf("cardio counted as a lift: %+v", bests[index])
		}
	}
	if best == nil || best.Weight == nil || *best.Weight != 130 || best.WeightReps == nil || *best.WeightReps != 8 {
		t.Fatalf("lat pulldown best = %+v", best)
	}

	// An update replaces the day's sets, added ones included.
	update := model.DayLogUpdate{ReplaceSetLogs: true, SetLogs: []model.SetLog{
		added("Face Pull", 1, 12, 45),
		{ExerciseID: &curl, SetIndex: 1, ActualReps: intp(9), Completed: true},
	}}
	if err := logs.Update(ctx, userID, "2026-12-02", update); err != nil {
		t.Fatal(err)
	}
	read, err = logs.GetByDate(ctx, userID, "2026-12-02")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := loggedSets(read), []string{"Barbell Curl 1 saved", "Face Pull 1 added"}; !slices.Equal(got, want) {
		t.Fatalf("sets after the update = %v, want %v", got, want)
	}

	// An exercise id of another saved workout is still refused, whole.
	other := &model.WorkoutTemplate{Name: "Legs", TypeID: "legs", SubtypeID: "general", Exercises: []model.Exercise{{Name: "Squat", Sets: intp(3), Reps: intp(5)}}}
	if err := templates.Create(ctx, userID, other); err != nil {
		t.Fatal(err)
	}
	foreign := other.Exercises[0].ID
	refused := &model.DayLog{Date: "2026-12-03", TypeID: "pull", SubtypeID: "general", TemplateID: &saved.ID, SetLogs: []model.SetLog{
		added("Face Pull", 1, 12, 45),
		{ExerciseID: &foreign, SetIndex: 1, ActualReps: intp(5), Completed: true},
	}}
	var invalid *model.ValidationError
	if _, err := logs.CreateOnce(ctx, userID, refused, "finish-refused", "hash-b"); !errors.As(err, &invalid) || invalid.Field != "set_logs" {
		t.Fatalf("a set of another saved workout: err=%v", err)
	}
	if n := countDayLogs(t, ctx, pool, userID); n != 1 {
		t.Fatalf("day logs after the refused finish = %d, want 1", n)
	}
}
