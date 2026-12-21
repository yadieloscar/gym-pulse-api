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

func (s *weeklyChangeHandlerStore) Timezone(context.Context, uuid.UUID) (string, error) {
	return "", nil
}

func (s *weeklyChangeHandlerStore) List(context.Context, uuid.UUID, string, string) ([]model.WeeklyChange, error) {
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
	if got := strings.TrimSpace(listed.Body.String()); listed.Code != http.StatusOK || got != `{"weekly_changes":[`+item+`]}` {
		t.Fatalf("list = %d %s", listed.Code, got)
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
	rec := httptest.NewRecorder()
	newHandler(conflict).Answer(rec, guidedHandlerRequest(t, http.MethodPost, "/", weeklyAnswerBody(t), uuid.New(), "k1", nil))
	want := `{"error":"this week's target changed","code":"WEEKLY_CHANGE_CONFLICT","details":{"program_exercise_id":"` + exercise.String() + `","reason":"target_changed"}}`
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusConflict || got != want {
		t.Fatalf("conflict = %d %s, want %s", rec.Code, got, want)
	}
}
