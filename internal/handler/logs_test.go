package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

func TestLogHandler_ListByWeek(t *testing.T) {
	uid := uuid.New()

	t.Run("missing week -> 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		NewLogHandler(&MockLogService{}).ListByWeek(rec, newReq(t, "GET", "/", nil, uid))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{
			ListByWeekFunc: func(ctx context.Context, u uuid.UUID, w string) ([]model.DayLogSummary, error) {
				return []model.DayLogSummary{{Date: "2024-01-01"}}, nil
			},
		}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ListByWeek(rec, newReq(t, "GET", "/?week=2024-01-01", nil, uid))
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("svc validation -> 422", func(t *testing.T) {
		svc := &MockLogService{
			ListByWeekFunc: func(ctx context.Context, u uuid.UUID, w string) ([]model.DayLogSummary, error) {
				return nil, &model.ValidationError{Message: "bad", Field: "week"}
			},
		}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ListByWeek(rec, newReq(t, "GET", "/?week=bad", nil, uid))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("expected 422, got %d", rec.Code)
		}
	})
}

func TestLogHandler_GetByDate(t *testing.T) {
	uid := uuid.New()

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{
			GetByDateFunc: func(ctx context.Context, u uuid.UUID, d string) (*model.DayLog, error) {
				return &model.DayLog{Date: d}, nil
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "GET", "/", nil, uid), "date", "2024-01-01")
		NewLogHandler(svc).GetByDate(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("not found -> 404", func(t *testing.T) {
		svc := &MockLogService{
			GetByDateFunc: func(ctx context.Context, u uuid.UUID, d string) (*model.DayLog, error) {
				return nil, &model.NotFoundError{Message: "nope"}
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "GET", "/", nil, uid), "date", "2024-01-01")
		NewLogHandler(svc).GetByDate(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404, got %d", rec.Code)
		}
	})
}

func TestLogHandler_Create(t *testing.T) {
	uid := uuid.New()
	body := model.CreateDayLogRequest{Date: "2024-01-01", TypeID: "push", SubtypeID: "hypertrophy"}

	t.Run("success -> 201", func(t *testing.T) {
		svc := &MockLogService{
			CreateFunc: func(ctx context.Context, u uuid.UUID, r model.CreateDayLogRequest) (*model.DayLog, error) {
				return &model.DayLog{Date: r.Date}, nil
			},
		}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).Create(rec, newReq(t, "POST", "/", body, uid))
		if rec.Code != http.StatusCreated {
			t.Errorf("expected 201, got %d", rec.Code)
		}
	})

	t.Run("bad json -> 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		NewLogHandler(&MockLogService{}).Create(rec, newReq(t, "POST", "/", "x", uid))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("operation key in header and body reaches the service", func(t *testing.T) {
		keyed := body
		keyed.OperationKey = "finish-1"
		var got string
		svc := &MockLogService{
			CreateFunc: func(ctx context.Context, u uuid.UUID, r model.CreateDayLogRequest) (*model.DayLog, error) {
				got = r.OperationKey
				return &model.DayLog{Date: r.Date}, nil
			},
		}
		req := newReq(t, "POST", "/", keyed, uid)
		req.Header.Set("Idempotency-Key", "finish-1")
		rec := httptest.NewRecorder()
		NewLogHandler(svc).Create(rec, req)
		if rec.Code != http.StatusCreated || got != "finish-1" {
			t.Errorf("expected 201 with key finish-1, got %d and %q", rec.Code, got)
		}
	})

	t.Run("operation key in only one location -> 422", func(t *testing.T) {
		keyed := body
		keyed.OperationKey = "finish-1"
		for name, req := range map[string]*http.Request{
			"body only":   newReq(t, "POST", "/", keyed, uid),
			"header only": newReq(t, "POST", "/", body, uid),
			"mismatch":    newReq(t, "POST", "/", keyed, uid),
		} {
			switch name {
			case "header only":
				req.Header.Set("Idempotency-Key", "finish-1")
			case "mismatch":
				req.Header.Set("Idempotency-Key", "finish-2")
			}
			rec := httptest.NewRecorder()
			NewLogHandler(&MockLogService{}).Create(rec, req)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s: expected 422, got %d", name, rec.Code)
			}
		}
	})

	t.Run("reused key with a different payload -> 409 IDEMPOTENCY_CONFLICT", func(t *testing.T) {
		svc := &MockLogService{
			CreateFunc: func(ctx context.Context, u uuid.UUID, r model.CreateDayLogRequest) (*model.DayLog, error) {
				return nil, &model.ConflictError{Message: "idempotency key was already used with a different payload"}
			},
		}
		keyed := body
		keyed.OperationKey = "finish-1"
		req := newReq(t, "POST", "/", keyed, uid)
		req.Header.Set("Idempotency-Key", "finish-1")
		rec := httptest.NewRecorder()
		NewLogHandler(svc).Create(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "IDEMPOTENCY_CONFLICT") {
			t.Errorf("expected 409 IDEMPOTENCY_CONFLICT, got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("conflict -> 409", func(t *testing.T) {
		svc := &MockLogService{
			CreateFunc: func(ctx context.Context, u uuid.UUID, r model.CreateDayLogRequest) (*model.DayLog, error) {
				return nil, &model.ConflictError{Message: "dupe"}
			},
		}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).Create(rec, newReq(t, "POST", "/", body, uid))
		if rec.Code != http.StatusConflict {
			t.Errorf("expected 409, got %d", rec.Code)
		}
	})
}

func TestLogHandler_Update(t *testing.T) {
	uid := uuid.New()
	body := model.UpdateDayLogRequest{}

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{
			UpdateFunc: func(ctx context.Context, u uuid.UUID, d string, r model.UpdateDayLogRequest) (*model.DayLog, error) {
				return &model.DayLog{Date: d}, nil
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "PUT", "/", body, uid), "date", "2024-01-01")
		NewLogHandler(svc).Update(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("decodes partial-update field presence", func(t *testing.T) {
		svc := &MockLogService{
			UpdateFunc: func(_ context.Context, _ uuid.UUID, _ string, req model.UpdateDayLogRequest) (*model.DayLog, error) {
				if !req.OverridesSet || req.SetLogsSet || !req.SessionNotesSet {
					t.Fatalf("presence flags = overrides:%v set_logs:%v notes:%v", req.OverridesSet, req.SetLogsSet, req.SessionNotesSet)
				}
				if req.Overrides == nil || len(req.Overrides) != 0 {
					t.Fatalf("overrides = %#v, want explicit empty array", req.Overrides)
				}
				return &model.DayLog{Date: "2024-01-01"}, nil
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "PUT", "/", `{"overrides":[],"session_notes":null}`, uid), "date", "2024-01-01")
		NewLogHandler(svc).Update(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("bad json -> 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "PUT", "/", "junk", uid), "date", "2024-01-01")
		NewLogHandler(&MockLogService{}).Update(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("svc error -> 500", func(t *testing.T) {
		svc := &MockLogService{
			UpdateFunc: func(ctx context.Context, u uuid.UUID, d string, r model.UpdateDayLogRequest) (*model.DayLog, error) {
				return nil, errors.New("db")
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "PUT", "/", body, uid), "date", "2024-01-01")
		NewLogHandler(svc).Update(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("expected 500, got %d", rec.Code)
		}
	})
}

func TestLogHandler_Delete(t *testing.T) {
	uid := uuid.New()

	t.Run("success -> 204", func(t *testing.T) {
		svc := &MockLogService{
			DeleteFunc: func(ctx context.Context, u uuid.UUID, d string) error {
				return nil
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "DELETE", "/", nil, uid), "date", "2024-01-01")
		NewLogHandler(svc).Delete(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Errorf("expected 204, got %d", rec.Code)
		}
	})

	t.Run("not found -> 404", func(t *testing.T) {
		svc := &MockLogService{
			DeleteFunc: func(ctx context.Context, u uuid.UUID, d string) error {
				return &model.NotFoundError{Message: "nope"}
			},
		}
		rec := httptest.NewRecorder()
		req := withURLParam(newReq(t, "DELETE", "/", nil, uid), "date", "2024-01-01")
		NewLogHandler(svc).Delete(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("expected 404, got %d", rec.Code)
		}
	})
}

func TestLogHandler_ExerciseHistory(t *testing.T) {
	uid := uuid.New()

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{ExerciseHistoryFunc: func(_ context.Context, userID uuid.UUID, ids string) ([]model.ExerciseHistory, error) {
			if userID != uid || ids != "squat,bench" {
				t.Fatalf("unexpected history request: user=%s ids=%q", userID, ids)
			}
			return []model.ExerciseHistory{}, nil
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseHistory(rec, newReq(t, http.MethodGet, "/?ids=squat,bench", nil, uid))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("service validation error", func(t *testing.T) {
		svc := &MockLogService{ExerciseHistoryFunc: func(context.Context, uuid.UUID, string) ([]model.ExerciseHistory, error) {
			return nil, &model.ValidationError{Message: "ids are required", Field: "ids"}
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseHistory(rec, newReq(t, http.MethodGet, "/", nil, uid))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestLogHandler_ExerciseRecords(t *testing.T) {
	uid := uuid.New()

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{ExerciseRecordsFunc: func(_ context.Context, userID uuid.UUID, ids string) ([]model.ExerciseRecord, error) {
			if userID != uid || ids != "deadlift" {
				t.Fatalf("unexpected records request: user=%s ids=%q", userID, ids)
			}
			return []model.ExerciseRecord{}, nil
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseRecords(rec, newReq(t, http.MethodGet, "/?ids=deadlift", nil, uid))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("service failure", func(t *testing.T) {
		svc := &MockLogService{ExerciseRecordsFunc: func(context.Context, uuid.UUID, string) ([]model.ExerciseRecord, error) {
			return nil, errors.New("database unavailable")
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseRecords(rec, newReq(t, http.MethodGet, "/?ids=deadlift", nil, uid))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestLogHandler_ExerciseProgression(t *testing.T) {
	uid := uuid.New()
	exerciseID := uuid.MustParse("11111111-1111-4111-8111-111111111111")

	t.Run("success", func(t *testing.T) {
		svc := &MockLogService{ExerciseProgressionFunc: func(_ context.Context, userID uuid.UUID, ids, weeks string) ([]model.ExerciseProgression, error) {
			if userID != uid || ids != exerciseID.String() || weeks != "12" {
				t.Fatalf("unexpected progression request: user=%s ids=%q weeks=%q", userID, ids, weeks)
			}
			return []model.ExerciseProgression{{ExerciseID: exerciseID, Weeks: []model.ProgressionWeek{
				{WeekStart: "2026-08-31", MaxWeight: 205, MaxWeightReps: 5, Date: "2026-09-02"},
			}}}, nil
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseProgression(rec, newReq(t, http.MethodGet, "/?ids="+exerciseID.String()+"&weeks=12", nil, uid))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		want := `[{"exercise_id":"11111111-1111-4111-8111-111111111111","weeks":[{"week_start":"2026-08-31","max_weight":205,"max_weight_reps":5,"date":"2026-09-02"}]}]`
		if got := strings.TrimSpace(rec.Body.String()); got != want {
			t.Errorf("body = %s, want %s", got, want)
		}
	})

	t.Run("empty result is a JSON array", func(t *testing.T) {
		rec := httptest.NewRecorder()
		NewLogHandler(&MockLogService{}).ExerciseProgression(rec, newReq(t, http.MethodGet, "/", nil, uid))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != "[]" {
			t.Fatalf("status=%d body=%s, want 200 []", rec.Code, got)
		}
	})

	t.Run("validation failure names the field", func(t *testing.T) {
		svc := &MockLogService{ExerciseProgressionFunc: func(context.Context, uuid.UUID, string, string) ([]model.ExerciseProgression, error) {
			return nil, &model.ValidationError{Message: "weeks must be an integer from 1 to 52", Field: "weeks"}
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseProgression(rec, newReq(t, http.MethodGet, "/?weeks=99", nil, uid))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); !strings.Contains(body, `"VALIDATION_ERROR"`) || !strings.Contains(body, `"field":"weeks"`) {
			t.Errorf("body = %s, want VALIDATION_ERROR with field weeks", body)
		}
	})

	t.Run("service failure", func(t *testing.T) {
		svc := &MockLogService{ExerciseProgressionFunc: func(context.Context, uuid.UUID, string, string) ([]model.ExerciseProgression, error) {
			return nil, errors.New("database unavailable")
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseProgression(rec, newReq(t, http.MethodGet, "/?ids="+exerciseID.String(), nil, uid))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}

func TestLogHandler_LiftRecords(t *testing.T) {
	uid := uuid.New()

	t.Run("success passes weeks and writes every key", func(t *testing.T) {
		workoutID := uuid.MustParse("11111111-1111-4111-8111-111111111111")
		svc := &MockLogService{LiftRecordsFunc: func(_ context.Context, userID uuid.UUID, weeks string) ([]model.LiftRecord, error) {
			if userID != uid || weeks != "8" {
				t.Fatalf("unexpected request: user=%s weeks=%q", userID, weeks)
			}
			reps := 13
			return []model.LiftRecord{{
				Name: "Pull-up", Names: []string{"pull-up"}, Kind: model.RecordReps,
				Record: model.RecordSet{Reps: &reps, Date: "2026-12-08", ScheduledWorkoutID: &workoutID},
				Weeks:  []model.ProgressionWeek{},
			}}, nil
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).LiftRecords(rec, newReq(t, http.MethodGet, "/?weeks=8", nil, uid))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		want := `[{"name":"Pull-up","catalog_id":null,"names":["pull-up"],"kind":"reps","record":{"weight":null,"reps":13,"duration_seconds":null,"date":"2026-12-08","scheduled_workout_id":"11111111-1111-4111-8111-111111111111"},"previous":null,"other_best":null,"weeks":[]}]`
		if got := strings.TrimSpace(rec.Body.String()); got != want {
			t.Errorf("body = %s, want %s", got, want)
		}
	})

	t.Run("no lifts is an empty list", func(t *testing.T) {
		rec := httptest.NewRecorder()
		NewLogHandler(&MockLogService{}).LiftRecords(rec, newReq(t, http.MethodGet, "/", nil, uid))
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != "[]" {
			t.Errorf("status=%d body=%s, want 200 []", rec.Code, got)
		}
	})

	t.Run("a validation error names its field", func(t *testing.T) {
		svc := &MockLogService{LiftRecordsFunc: func(context.Context, uuid.UUID, string) ([]model.LiftRecord, error) {
			return nil, &model.ValidationError{Message: "weeks must be an integer from 1 to 52", Field: "weeks"}
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).LiftRecords(rec, newReq(t, http.MethodGet, "/?weeks=99", nil, uid))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"weeks"`) {
			t.Errorf("status=%d body=%s, want 422 naming weeks", rec.Code, rec.Body.String())
		}
	})
}

func TestLogHandler_ExerciseSessions(t *testing.T) {
	uid := uuid.New()
	exerciseID := "11111111-1111-4111-8111-111111111111"

	t.Run("success passes every query value and writes the page", func(t *testing.T) {
		svc := &MockLogService{ExerciseSessionsFunc: func(_ context.Context, userID uuid.UUID, params service.ExerciseSessionsParams) (*model.ExerciseSessionsPage, error) {
			want := service.ExerciseSessionsParams{ExerciseID: exerciseID, CatalogID: "c", Names: []string{"Back Squat", "High bar squat"}, Before: "2026-10-01", Limit: "2"}
			if userID != uid || !reflect.DeepEqual(params, want) {
				t.Fatalf("unexpected request: user=%s params=%+v", userID, params)
			}
			reps, weight, next := 5, 205.0, "2026-09-02"
			return &model.ExerciseSessionsPage{
				Sessions:   []model.ExerciseSession{{Date: "2026-09-02", Sets: []model.ExerciseSessionSet{{ActualReps: &reps, ActualWeight: &weight}}}},
				NextBefore: &next,
				Heaviest:   &model.HeaviestSet{Date: "2026-09-02", Weight: 205, Reps: 5},
			}, nil
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseSessions(rec, newReq(t, http.MethodGet, "/?exercise_id="+exerciseID+"&catalog_id=c&name=Back%20Squat&name=High%20bar%20squat&before=2026-10-01&limit=2", nil, uid))
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		want := `{"sessions":[{"date":"2026-09-02","sets":[{"actual_reps":5,"actual_weight":205,"duration_seconds":null}]}],"next_before":"2026-09-02","heaviest":{"date":"2026-09-02","weight":205,"reps":5}}`
		if got := strings.TrimSpace(rec.Body.String()); got != want {
			t.Errorf("body = %s, want %s", got, want)
		}
	})

	t.Run("empty history is an empty list with nulls", func(t *testing.T) {
		rec := httptest.NewRecorder()
		NewLogHandler(&MockLogService{}).ExerciseSessions(rec, newReq(t, http.MethodGet, "/?name=squat", nil, uid))
		want := `{"sessions":[],"next_before":null,"heaviest":null}`
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want {
			t.Fatalf("status=%d body=%s, want 200 %s", rec.Code, got, want)
		}
	})

	t.Run("validation failure names the field", func(t *testing.T) {
		svc := &MockLogService{ExerciseSessionsFunc: func(context.Context, uuid.UUID, service.ExerciseSessionsParams) (*model.ExerciseSessionsPage, error) {
			return nil, &model.ValidationError{Message: "limit must be an integer from 1 to 50", Field: "limit"}
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseSessions(rec, newReq(t, http.MethodGet, "/?name=squat&limit=99", nil, uid))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if body := rec.Body.String(); !strings.Contains(body, `"VALIDATION_ERROR"`) || !strings.Contains(body, `"field":"limit"`) {
			t.Errorf("body = %s, want VALIDATION_ERROR with field limit", body)
		}
	})

	t.Run("service failure", func(t *testing.T) {
		svc := &MockLogService{ExerciseSessionsFunc: func(context.Context, uuid.UUID, service.ExerciseSessionsParams) (*model.ExerciseSessionsPage, error) {
			return nil, errors.New("database unavailable")
		}}
		rec := httptest.NewRecorder()
		NewLogHandler(svc).ExerciseSessions(rec, newReq(t, http.MethodGet, "/?name=squat", nil, uid))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
	})
}
