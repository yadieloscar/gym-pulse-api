//go:build integration

package dao

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// TestLiftBests covers the records query against PostgreSQL: both set
// sources, the sets it must leave out, the best of each measure, and the
// disagreement spec 047 fixes between the records and the lift's history.
func TestLiftBests(t *testing.T) {
	f := newImportFixture(t)
	athlete := progressionSeed{f: f, userID: f.userID}
	other := progressionSeed{f: f, userID: f.newUser(t)}
	for _, userID := range []uuid.UUID{athlete.userID, other.userID} {
		t.Cleanup(func() {
			if err := NewAccountDAO(f.pool).DeleteUserData(context.WithoutCancel(f.ctx), userID); err != nil {
				t.Errorf("cleaning fixture data: %v", err)
			}
		})
	}
	var catalogID uuid.UUID
	if err := f.pool.QueryRow(f.ctx, `SELECT id FROM exercise_catalog WHERE modality = 'strength' ORDER BY name LIMIT 1`).Scan(&catalogID); err != nil {
		t.Fatal(err)
	}
	squat := athlete.exercise(t, "Back Squat")

	athlete.liftDayLog(t, "2026-09-01",
		liftSet{name: " Back Squat ", exerciseID: &squat, weight: 185, reps: 5},
		liftSet{name: "back squat", exerciseID: &squat, weight: 185, reps: 8},
		liftSet{name: "Back Squat", exerciseID: &squat, weight: 135, reps: 12},
		liftSet{name: "Back Squat", exerciseID: &squat, weight: 300, reps: 1, incomplete: true},
		liftSet{name: "Plank", seconds: 45}, liftSet{name: "Plank", seconds: 75})
	planned := athlete.plannedSet(t, "2026-09-05", catalogID, "Back Squat", 1)
	athlete.liftSession(t, "2026-09-05", "completed", liftSet{name: "Back Squat", scheduledSet: &planned, weight: 205, reps: 5})
	athlete.liftSession(t, "2026-09-08", "discarded", liftSet{name: "Back Squat", weight: 500, reps: 1})
	other.liftDayLog(t, "2026-09-04", liftSet{name: "Back Squat", weight: 900, reps: 1})
	// Cardio with a duration is never a lift.
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO set_logs (day_log_id, set_index, duration_seconds, completed, exercise_name, exercise_category, exercise_modality)
		SELECT id, 1, 1800, true, 'Treadmill run', 'legs', 'cardio' FROM day_logs WHERE user_id = $1`, athlete.userID); err != nil {
		t.Fatal(err)
	}
	var scheduledID, sessionID uuid.UUID
	if err := f.pool.QueryRow(f.ctx, `UPDATE workout_sessions ws SET scheduled_workout_id = ss.scheduled_workout_id
		FROM scheduled_sets ss WHERE ss.id = $1 AND ws.user_id = $2 AND ws.date = '2026-09-05' RETURNING ws.scheduled_workout_id, ws.id`,
		planned, athlete.userID).Scan(&scheduledID, &sessionID); err != nil {
		t.Fatal(err)
	}

	heavy, plannedHeavy := 185.0, 205.0
	eight, twelve, five, seconds := 8, 12, 5, 75
	want := []model.LiftWorkoutBest{
		{Date: "2026-09-01", NameKey: "back squat", Weight: &heavy, WeightReps: &eight, Reps: &twelve},
		{Date: "2026-09-01", NameKey: "plank", Seconds: &seconds},
		{Date: "2026-09-05", NameKey: "back squat", CatalogID: &catalogID, ScheduledWorkoutID: &scheduledID, Weight: &plannedHeavy, WeightReps: &five, Reps: &five},
	}
	comparable := func(bests []model.LiftWorkoutBest) []model.LiftWorkoutBest {
		got := []model.LiftWorkoutBest{}
		for _, b := range bests {
			if b.WorkoutID == uuid.Nil || b.Name == "" {
				t.Errorf("row %+v has no workout or name", b)
			}
			b.WorkoutID, b.Name = uuid.Nil, ""
			got = append(got, b)
		}
		return got
	}

	bests, err := f.logs.LiftBests(f.ctx, athlete.userID)
	if err != nil {
		t.Fatal(err)
	}
	if got := comparable(bests); !reflect.DeepEqual(got, want) {
		t.Errorf("LiftBests = %+v, want %+v", got, want)
	}
	if bests[2].WorkoutID != sessionID {
		t.Errorf("planned row workout = %s, want %s", bests[2].WorkoutID, sessionID)
	}

	t.Run("editing a saved workout, which replaces its exercises, keeps every lift", func(t *testing.T) {
		if _, err := f.pool.Exec(f.ctx, `DELETE FROM exercises WHERE id = $1`, squat); err != nil {
			t.Fatal(err)
		}
		bests, err := f.logs.LiftBests(f.ctx, athlete.userID)
		if err != nil {
			t.Fatal(err)
		}
		if got := comparable(bests); !reflect.DeepEqual(got, want) {
			t.Errorf("LiftBests = %+v, want %+v", got, want)
		}
	})

	t.Run("the lift's history names the same heaviest set", func(t *testing.T) {
		page, err := f.logs.ExerciseSessions(f.ctx, athlete.userID, model.ExerciseSessionsFilter{CatalogID: &catalogID, Names: []string{"nothing", "back squat"}, Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if want := (&model.HeaviestSet{Date: "2026-09-05", Weight: 205, Reps: 5}); !reflect.DeepEqual(page.Heaviest, want) {
			t.Errorf("heaviest = %+v, want %+v", page.Heaviest, want)
		}
	})

	t.Run("the runtime role reads the same rows, and another athlete only their own", func(t *testing.T) {
		_, _, runtime := newRuntimeRoleFixture(t)
		bests, err := NewLogDAO(runtime).LiftBests(f.ctx, athlete.userID)
		if err != nil {
			t.Fatal(err)
		}
		if got := comparable(bests); !reflect.DeepEqual(got, want) {
			t.Errorf("LiftBests = %+v, want %+v", got, want)
		}
		theirs, err := NewLogDAO(runtime).LiftBests(f.ctx, other.userID)
		if err != nil {
			t.Fatal(err)
		}
		if len(theirs) != 1 || *theirs[0].Weight != 900 {
			t.Errorf("other athlete = %+v, want only their 900", theirs)
		}
	})
}
