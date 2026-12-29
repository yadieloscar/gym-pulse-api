package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// An exercise added during an off-plan workout has no saved-workout exercise:
// its sets carry a name, a category, and a modality instead (contract 1.30.0).
func TestLogServiceAddedExerciseSets(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	saved := uuid.New()
	var captured []model.SetLog
	svc := newLogSvcWith(&MockLogDAO{
		CreateFunc: func(_ context.Context, _ uuid.UUID, log *model.DayLog) error {
			captured = log.SetLogs
			return nil
		},
		UpdateFunc: func(_ context.Context, _ uuid.UUID, _ string, update model.DayLogUpdate) error {
			captured = update.SetLogs
			return nil
		},
		GetByDateFunc: func(context.Context, uuid.UUID, string) (*model.DayLog, error) {
			return &model.DayLog{}, nil
		},
	}, &MockTemplateDAO{})
	request := func(sets ...model.CreateSetLogRequest) model.CreateDayLogRequest {
		return model.CreateDayLogRequest{Date: "2024-01-15", TypeID: "pull", SubtypeID: "hypertrophy", SetLogs: sets}
	}
	added := func(name string, index int) model.CreateSetLogRequest {
		return model.CreateSetLogRequest{
			ExerciseName: name, ExerciseCategory: "pull", ExerciseModality: "strength",
			SetIndex: index, ActualReps: intPtr(12), Completed: true,
		}
	}

	t.Run("stored beside the saved workout's sets with a cleaned name", func(t *testing.T) {
		planned := model.CreateSetLogRequest{ExerciseID: &saved, SetIndex: 1, ActualReps: intPtr(8), Completed: true}
		if _, err := svc.Create(ctx, userID, request(planned, added("  Cable   Curl ", 1), added("Cable Curl", 2))); err != nil {
			t.Fatal(err)
		}
		if len(captured) != 3 {
			t.Fatalf("stored %d sets, want 3", len(captured))
		}
		if captured[0].ExerciseID == nil || *captured[0].ExerciseID != saved || captured[0].ExerciseName != "" {
			t.Errorf("saved exercise set = %+v", captured[0])
		}
		for _, set := range captured[1:] {
			if set.ExerciseID != nil || set.ExerciseName != "Cable Curl" || set.ExerciseCategory != "pull" || set.ExerciseModality != "strength" {
				t.Errorf("added exercise set = %+v", set)
			}
		}
	})

	t.Run("a saved exercise's set ignores a snapshot sent with it", func(t *testing.T) {
		echoed := model.CreateSetLogRequest{
			ExerciseID: &saved, ExerciseName: "Whatever", ExerciseCategory: "not-a-type", ExerciseModality: "nope",
			SetIndex: 1, ActualReps: intPtr(8), Completed: true,
		}
		if _, err := svc.Create(ctx, userID, request(echoed)); err != nil {
			t.Fatal(err)
		}
		if captured[0].ExerciseName != "" || captured[0].ExerciseCategory != "" || captured[0].ExerciseModality != "" {
			t.Errorf("snapshot was not left to the saved exercise: %+v", captured[0])
		}
	})

	t.Run("an update takes them too", func(t *testing.T) {
		if _, err := svc.Update(ctx, userID, "2024-01-15", model.UpdateDayLogRequest{SetLogs: []model.CreateSetLogRequest{added("Face Pull", 1)}}); err != nil {
			t.Fatal(err)
		}
		if len(captured) != 1 || captured[0].ExerciseName != "Face Pull" {
			t.Fatalf("updated sets = %+v", captured)
		}
	})

	t.Run("a timed or cardio set is accepted", func(t *testing.T) {
		row := model.CreateSetLogRequest{
			ExerciseName: "Rowing Machine", ExerciseCategory: "cardio", ExerciseModality: "cardio",
			SetIndex: 1, DurationSeconds: intPtr(600), Completed: true,
		}
		if _, err := svc.Create(ctx, userID, request(row)); err != nil {
			t.Fatal(err)
		}
	})

	refused := map[string]model.CreateSetLogRequest{
		"neither an id nor a name": {SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"a blank name":             {ExerciseName: "   ", ExerciseCategory: "pull", ExerciseModality: "strength", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"a name past 120":          {ExerciseName: strings.Repeat("a", 121), ExerciseCategory: "pull", ExerciseModality: "strength", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"no category":              {ExerciseName: "Cable Curl", ExerciseModality: "strength", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"an unknown category":      {ExerciseName: "Cable Curl", ExerciseCategory: "arms", ExerciseModality: "strength", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"the rest category":        {ExerciseName: "Cable Curl", ExerciseCategory: "rest", ExerciseModality: "strength", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"no modality":              {ExerciseName: "Cable Curl", ExerciseCategory: "pull", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"an unknown modality":      {ExerciseName: "Cable Curl", ExerciseCategory: "pull", ExerciseModality: "mobility", SetIndex: 1, ActualReps: intPtr(12), Completed: true},
		"done with nothing":        {ExerciseName: "Cable Curl", ExerciseCategory: "pull", ExerciseModality: "strength", SetIndex: 1, Completed: true},
	}
	for name, row := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			_, err := svc.Create(ctx, userID, request(row))
			wantField(t, err, "set_logs")
		})
	}

	t.Run("refuses the same set of one added exercise twice, whatever the case", func(t *testing.T) {
		_, err := svc.Create(ctx, userID, request(added("Cable Curl", 1), added("cable curl", 1)))
		wantField(t, err, "set_logs")
	})

	t.Run("a name of exactly 120 characters is accepted", func(t *testing.T) {
		if _, err := svc.Create(ctx, userID, request(added(strings.Repeat("a", 120), 1))); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("sets of one added exercise must share a group", func(t *testing.T) {
		grouped := added("Cable Curl", 1)
		grouped.SupersetGroup = intPtr(1)
		_, err := svc.Create(ctx, userID, request(grouped, added("cable curl", 2)))
		wantField(t, err, "set_logs")
	})

	t.Run("refused on a rest day", func(t *testing.T) {
		_, err := svc.Create(ctx, userID, model.CreateDayLogRequest{
			Date: "2024-01-15", TypeID: "rest", SubtypeID: "general", SetLogs: []model.CreateSetLogRequest{added("Cable Curl", 1)},
		})
		wantField(t, err, "set_logs")
	})
}

// A finish queued by a released app is replayed against this server. The
// request it sends must hash as it did before the added-exercise fields
// existed, or the replay would read as a different payload.
func TestCreateSetLogRequestKeepsItsReleasedShape(t *testing.T) {
	id := uuid.MustParse("7c1f5a52-98a7-4c1e-9d55-0a4e7a3d9b10")
	got, err := json.Marshal(model.CreateSetLogRequest{
		ExerciseID: &id, SetIndex: 2, TargetReps: intPtr(8), ActualReps: intPtr(8), Completed: true, SupersetGroup: intPtr(1),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"exercise_id":"7c1f5a52-98a7-4c1e-9d55-0a4e7a3d9b10","set_index":2,"target_reps":8,"actual_reps":8,"completed":true,"superset_group":1}`
	if string(got) != want {
		t.Errorf("released request shape changed:\n got %s\nwant %s", got, want)
	}
}

// Two deliveries of one finish that differ only in spacing of an added
// exercise's name are the same request.
func TestLogServiceAddedExerciseReplayHash(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()
	var hashes []string
	svc := newLogSvcWith(&MockLogDAO{
		CreateOnceFunc: func(_ context.Context, _ uuid.UUID, _ *model.DayLog, _, hash string) (bool, error) {
			hashes = append(hashes, hash)
			return false, nil
		},
	}, &MockTemplateDAO{})
	for _, name := range []string{"Cable Curl", " Cable  Curl "} {
		_, err := svc.Create(ctx, userID, model.CreateDayLogRequest{
			Date: "2024-01-15", TypeID: "pull", SubtypeID: "hypertrophy", OperationKey: "finish-1",
			SetLogs: []model.CreateSetLogRequest{{
				ExerciseName: name, ExerciseCategory: "pull", ExerciseModality: "strength",
				SetIndex: 1, ActualReps: intPtr(12), Completed: true,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(hashes) != 2 || hashes[0] != hashes[1] {
		t.Errorf("hashes = %v, want two equal", hashes)
	}
}
