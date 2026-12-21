package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

// weeklyChangeHandlerStore lets the handler tests run the real service.
type weeklyChangeHandlerStore struct {
	answered model.AnswerWeeklyChangesRequest
	err      error
}

var storedWeeklyChange = model.WeeklyChange{ID: uuid.MustParse("6f1f0a0e-0000-4000-8000-000000000001"), WeekStart: "2026-12-21", Kind: "lift_target",
	Status: "accepted", ExerciseName: "Back squat", From: model.LiftTarget{TargetReps: 5}, To: model.LiftTarget{TargetReps: 6}, Revision: 1,
	CreatedAt: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)}

var storedLighterWeek = model.WeeklyChange{ID: uuid.MustParse("6f1f0a0e-0000-4000-8000-000000000002"), WeekStart: "2026-12-21", Kind: "lighter_week",
	Status: "accepted", Revision: 1, CreatedAt: storedWeeklyChange.CreatedAt, UpdatedAt: storedWeeklyChange.UpdatedAt,
	Workouts: []model.LighterWorkout{{ScheduledWorkoutID: uuid.MustParse("6f1f0a0e-0000-4000-8000-00000000000a"), Date: "2026-12-23",
		Exercises: []model.LighterExercise{{ExerciseOrder: 1, ExerciseName: "Back squat", Sets: 3, Keep: 2}}}}}

func (s *weeklyChangeHandlerStore) Timezone(context.Context, uuid.UUID) (string, error) {
	return "", nil
}

func (s *weeklyChangeHandlerStore) List(_ context.Context, _ uuid.UUID, _, _ string, kinds []string) ([]model.WeeklyChange, error) {
	if len(kinds) == 2 {
		return []model.WeeklyChange{storedWeeklyChange, storedLighterWeek}, s.err
	}
	return []model.WeeklyChange{storedWeeklyChange}, s.err
}

func (s *weeklyChangeHandlerStore) Answer(_ context.Context, _ uuid.UUID, request model.AnswerWeeklyChangesRequest, _ time.Time, _ model.IdempotencyRecord) (*model.WeeklyChangesResponse, error) {
	s.answered = request
	if s.err != nil {
		return nil, s.err
	}
	return &model.WeeklyChangesResponse{WeeklyChanges: []model.WeeklyChange{storedWeeklyChange}}, nil
}

func (s *weeklyChangeHandlerStore) Undo(context.Context, uuid.UUID, uuid.UUID, int64, time.Time, model.IdempotencyRecord) (*model.WeeklyChange, error) {
	if s.err != nil {
		return nil, s.err
	}
	undone := storedWeeklyChange
	undone.Status, undone.Revision = "undone", 2
	return &undone, nil
}

func weeklyAnswerBody(t *testing.T) map[string]any {
	t.Helper()
	return map[string]any{"operation_key": "k1", "week_start": thisMonday(0), "reason": "readiness 41", "changes": []map[string]any{{
		// A fixed id: the shape test looks for "41" in what reached the service, and a random id can hold it.
		"kind": "lift_target", "answer": "accepted", "program_exercise_id": "6f1f0a0e-0000-4000-8000-000000000002", "readiness": 41,
		"from": map[string]any{"target_reps": 5, "target_weight": nil}, "to": map[string]any{"target_reps": 5, "target_weight": 190},
	}}}
}

func TestWeeklyChangeHandlerShapes(t *testing.T) {
	store := &weeklyChangeHandlerStore{}
	h := NewWeeklyChangeHandler(service.NewWeeklyChangeService(store, validator.New()))
	const item = `{"id":"6f1f0a0e-0000-4000-8000-000000000001","week_start":"2026-12-21","kind":"lift_target","status":"accepted",` +
		`"program_workout_id":null,"program_exercise_id":null,"catalog_id":null,"exercise_name":"Back squat",` +
		`"from":{"target_reps":5,"target_weight":null},"to":{"target_reps":6,"target_weight":null},"revision":1,` +
		`"created_at":"2026-12-21T08:00:00Z","updated_at":"2026-12-21T08:00:00Z"}`

	listed := httptest.NewRecorder()
	h.List(listed, guidedHandlerRequest(t, http.MethodGet, "/?from=2026-12-01&to=2026-12-31", nil, uuid.New(), "", nil))
	const kinds = `,"kinds":["lift_target","lighter_week"]}`
	if got := strings.TrimSpace(listed.Body.String()); listed.Code != http.StatusOK || got != `{"weekly_changes":[`+item+`]`+kinds {
		t.Fatalf("list = %d %s", listed.Code, got)
	}
	// A lighter week is read only when asked for, and names no lift.
	const lighter = `{"id":"6f1f0a0e-0000-4000-8000-000000000002","week_start":"2026-12-21","kind":"lighter_week","status":"accepted",` +
		`"program_workout_id":null,"program_exercise_id":null,"catalog_id":null,"exercise_name":"",` +
		`"from":{"target_reps":0,"target_weight":null},"to":{"target_reps":0,"target_weight":null},` +
		`"workouts":[{"scheduled_workout_id":"6f1f0a0e-0000-4000-8000-00000000000a","date":"2026-12-23","exercises":[{"exercise_order":1,"exercise_name":"Back squat","sets":3,"keep":2}]}],` +
		`"revision":1,"created_at":"2026-12-21T08:00:00Z","updated_at":"2026-12-21T08:00:00Z"}`
	both := httptest.NewRecorder()
	h.List(both, guidedHandlerRequest(t, http.MethodGet, "/?from=2026-12-01&to=2026-12-31&kinds=lift_target,lighter_week", nil, uuid.New(), "", nil))
	if got := strings.TrimSpace(both.Body.String()); both.Code != http.StatusOK || got != `{"weekly_changes":[`+item+`,`+lighter+`]`+kinds {
		t.Fatalf("list with kinds = %d %s", both.Code, got)
	}

	answered := httptest.NewRecorder()
	h.Answer(answered, guidedHandlerRequest(t, http.MethodPost, "/", weeklyAnswerBody(t), uuid.New(), "k1", nil))
	if got := strings.TrimSpace(answered.Body.String()); answered.Code != http.StatusCreated || got != `{"weekly_changes":[`+item+`]}` {
		t.Fatalf("answer = %d %s", answered.Code, got)
	}
	if body, err := json.Marshal(store.answered); err != nil || strings.Contains(string(body), "41") || strings.Contains(string(body), "readiness") {
		t.Fatalf("a field the contract does not name reached the service: %s (%v)", body, err)
	}

	undone := httptest.NewRecorder()
	params := map[string]string{"id": storedWeeklyChange.ID.String()}
	h.Undo(undone, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"operation_key": "k2", "expected_revision": 1}, uuid.New(), "k2", params))
	if undone.Code != http.StatusOK || !strings.Contains(undone.Body.String(), `"status":"undone"`) || !strings.Contains(undone.Body.String(), `"revision":2`) {
		t.Fatalf("undo = %d %s", undone.Code, undone.Body.String())
	}
}

func TestWeeklyChangeHandlerErrors(t *testing.T) {
	exercise := uuid.New()
	conflict := &model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonTargetChanged, Message: "this week's target changed", ProgramExerciseID: &exercise}
	newHandler := func(err error) *WeeklyChangeHandler {
		return NewWeeklyChangeHandler(service.NewWeeklyChangeService(&weeklyChangeHandlerStore{err: err}, validator.New()))
	}
	assertGuidedStatus(t, http.StatusUnprocessableEntity, func(w http.ResponseWriter) {
		newHandler(nil).Answer(w, guidedHandlerRequest(t, http.MethodPost, "/", weeklyAnswerBody(t), uuid.New(), "another", nil))
	})
	assertGuidedStatus(t, http.StatusUnprocessableEntity, func(w http.ResponseWriter) {
		newHandler(nil).List(w, guidedHandlerRequest(t, http.MethodGet, "/", nil, uuid.New(), "", nil))
	})
	assertGuidedStatus(t, http.StatusBadRequest, func(w http.ResponseWriter) {
		newHandler(nil).Undo(w, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{}, uuid.New(), "k", map[string]string{"id": "x"}))
	})
	params := map[string]string{"id": uuid.NewString()}
	assertGuidedStatus(t, http.StatusUnprocessableEntity, func(w http.ResponseWriter) {
		newHandler(nil).Undo(w, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"operation_key": "k"}, uuid.New(), "other", params))
	})
	assertGuidedStatus(t, http.StatusNotFound, func(w http.ResponseWriter) {
		newHandler(&model.NotFoundError{Message: "weekly change not found"}).Undo(w, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"operation_key": "k", "expected_revision": 1}, uuid.New(), "k", params))
	})
	assertGuidedStatus(t, http.StatusUnprocessableEntity, func(w http.ResponseWriter) {
		newHandler(nil).List(w, guidedHandlerRequest(t, http.MethodGet, "/?from=2026-12-01&to=2026-12-31&kinds=move", nil, uuid.New(), "", nil))
	})
	workout := uuid.New()
	started := httptest.NewRecorder()
	newHandler(&model.WeeklyChangeConflictError{Reason: model.WeeklyChangeReasonAlreadyStarted, Message: "the workout has already started", ScheduledWorkoutID: &workout}).
		Answer(started, guidedHandlerRequest(t, http.MethodPost, "/", weeklyAnswerBody(t), uuid.New(), "k1", nil))
	wantStarted := `{"error":"the workout has already started","code":"WEEKLY_CHANGE_CONFLICT","details":{"program_exercise_id":null,"reason":"already_started","scheduled_workout_id":"` + workout.String() + `"}}`
	if got := strings.TrimSpace(started.Body.String()); started.Code != http.StatusConflict || got != wantStarted {
		t.Fatalf("conflict = %d %s, want %s", started.Code, got, wantStarted)
	}
	rec := httptest.NewRecorder()
	newHandler(conflict).Answer(rec, guidedHandlerRequest(t, http.MethodPost, "/", weeklyAnswerBody(t), uuid.New(), "k1", nil))
	want := `{"error":"this week's target changed","code":"WEEKLY_CHANGE_CONFLICT","details":{"program_exercise_id":"` + exercise.String() + `","reason":"target_changed"}}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusConflict || got != want {
		t.Fatalf("conflict = %d %s, want %s", rec.Code, got, want)
	}
}
