package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type prepHandlerService struct {
	err        error
	id         uuid.UUID
	date       string
	added      *model.AddPrepBatchRequest
	changed    *model.ChangePrepBatchRequest
	removedRev int64
	removedKey string
	logged     *model.LogPrepRequest
}

func (s *prepHandlerService) ListPrep(context.Context, uuid.UUID) (*model.PrepList, error) {
	if s.err != nil {
		return nil, s.err
	}
	return model.NewPrepList(nil, nil), nil
}
func (s *prepHandlerService) AddBatch(_ context.Context, _ uuid.UUID, req model.AddPrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error) {
	s.added = &req
	if s.err != nil {
		return nil, model.PrepBatchAdded, s.err
	}
	batch := &model.PrepBatch{ID: uuid.New(), Name: "Chicken and rice", Portions: req.Portions, PortionsLeft: req.Portions, Revision: 1}
	batch.SetItems(nil)
	return batch, model.PrepBatchAdded, nil
}
func (s *prepHandlerService) ChangeBatch(_ context.Context, _, id uuid.UUID, req model.ChangePrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error) {
	s.id, s.changed = id, &req
	if s.err != nil {
		return nil, model.PrepBatchChanged, s.err
	}
	batch := &model.PrepBatch{ID: id, Portions: 5, PortionsLeft: 5, Revision: 2}
	batch.SetItems(nil)
	return batch, model.PrepBatchChanged, nil
}
func (s *prepHandlerService) RemoveBatch(_ context.Context, _, id uuid.UUID, rev int64, key string) (model.PrepOutcome, error) {
	s.id, s.removedRev, s.removedKey = id, rev, key
	return model.PrepBatchRemoved, s.err
}
func (s *prepHandlerService) LogPortion(_ context.Context, _ uuid.UUID, date string, req model.LogPrepRequest) (*model.PrepLogged, model.PrepOutcome, error) {
	s.date, s.logged = date, &req
	if s.err != nil {
		return nil, model.PrepPortionLog, s.err
	}
	batch := &model.PrepBatch{ID: req.Batch.ID, Portions: 5, PortionsLeft: 4, Revision: 3}
	batch.SetItems(nil)
	return &model.PrepLogged{Entries: []model.FoodEntry{}, Converted: []model.FoodEntry{}, Batch: batch}, model.PrepPortionLog, nil
}

func prepBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %s", rec.Body.String())
	}
	return body
}

func TestPrepHandlerListIsEmptyListsNeverNull(t *testing.T) {
	h := NewPrepHandler(&prepHandlerService{})
	rec := httptest.NewRecorder()
	h.List(rec, guidedHandlerRequest(t, http.MethodGet, "/", nil, uuid.New(), "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list → 200: %d %s", rec.Code, rec.Body.String())
	}
	body := prepBody(t, rec)
	for _, key := range []string{"to_cook", "ready", "finished", "shopping"} {
		if list, ok := body[key].([]any); !ok || len(list) != 0 {
			t.Fatalf("%s is an empty array: %s", key, rec.Body.String())
		}
	}
	drafts, _ := body["drafts"].(map[string]any)
	if drafts["enabled"] != false || drafts["request"] != false || drafts["limit"] != float64(0) || drafts["remaining_today"] != float64(0) {
		t.Fatalf("drafts = %v", drafts)
	}
	if value, present := drafts["resets_at"]; !present || value != nil {
		t.Fatalf("resets_at is present and null: %v", drafts)
	}
}

func TestPrepHandlerStatuses(t *testing.T) {
	svc := &prepHandlerService{}
	h := NewPrepHandler(svc)
	meal := uuid.New()
	add := map[string]any{"meal": map[string]any{"id": meal.String()}, "portions": 5, "note": "Roast at 200 C", "operation_key": "prep-1"}

	rec := httptest.NewRecorder()
	h.Add(rec, guidedHandlerRequest(t, http.MethodPost, "/", add, uuid.New(), "prep-1", nil))
	if rec.Code != http.StatusCreated || svc.added.Meal.ID != meal || svc.added.Portions != 5 || *svc.added.Note != "Roast at 200 C" {
		t.Fatalf("add → 201 with the body's meal, portions, and note: %d %s", rec.Code, rec.Body.String())
	}
	body := prepBody(t, rec)
	if body["state"] != "to_cook" || body["portions_left"] != float64(5) {
		t.Fatalf("batch = %s", rec.Body.String())
	}
	if items, ok := body["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("items is an array, never null: %s", rec.Body.String())
	}
	for _, key := range []string{"section", "cooked_at", "finished_at", "note", "source_meal_id"} {
		if _, present := body[key]; !present {
			t.Fatalf("%s is always present: %s", key, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	h.Add(rec, guidedHandlerRequest(t, http.MethodPost, "/", add, uuid.New(), "other", nil))
	if rec.Code != http.StatusUnprocessableEntity || !containsField(rec, "Idempotency-Key") {
		t.Fatalf("header/body mismatch → 422: %d", rec.Code)
	}

	id := uuid.New()
	change := map[string]any{"cooked": true, "expected_revision": 1, "operation_key": "prep-2"}
	rec = httptest.NewRecorder()
	h.Change(rec, guidedHandlerRequest(t, http.MethodPut, "/", change, uuid.New(), "prep-2", map[string]string{"id": id.String()}))
	if rec.Code != http.StatusOK || svc.id != id || svc.changed.Cooked == nil || !*svc.changed.Cooked {
		t.Fatalf("change → 200 for the path id: %d %s", rec.Code, rec.Body.String())
	}
	if svc.changed.Note.Present || svc.changed.Portions != nil || svc.changed.PortionsLeft != nil {
		t.Fatal("fields the body did not carry stay absent")
	}
	// A note of null is present and empty: it clears the note.
	rec = httptest.NewRecorder()
	h.Change(rec, guidedHandlerRequest(t, http.MethodPut, "/", map[string]any{"note": nil, "portions_left": 0, "expected_revision": 2, "operation_key": "prep-3"}, uuid.New(), "prep-3", map[string]string{"id": id.String()}))
	if rec.Code != http.StatusOK || !svc.changed.Note.Present || svc.changed.Note.Value != nil || *svc.changed.PortionsLeft != 0 {
		t.Fatalf("a null note reaches the service as present: %d %+v", rec.Code, svc.changed)
	}
	rec = httptest.NewRecorder()
	h.Change(rec, guidedHandlerRequest(t, http.MethodPut, "/", change, uuid.New(), "prep-2", map[string]string{"id": "not-a-uuid"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("malformed id → shared 404: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.Change(rec, guidedHandlerRequest(t, http.MethodPut, "/", change, uuid.New(), "", map[string]string{"id": id.String()}))
	if rec.Code != http.StatusUnprocessableEntity || !containsField(rec, "Idempotency-Key") {
		t.Fatalf("missing header → 422: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.Remove(rec, guidedHandlerRequest(t, http.MethodDelete, "/?expected_revision=4", nil, uuid.New(), "del-1", map[string]string{"id": id.String()}))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || svc.removedRev != 4 || svc.removedKey != "del-1" {
		t.Fatalf("remove → 204 with the query revision and header key: %d %+v", rec.Code, svc)
	}
	rec = httptest.NewRecorder()
	h.Remove(rec, guidedHandlerRequest(t, http.MethodDelete, "/", nil, uuid.New(), "del-1", map[string]string{"id": id.String()}))
	if rec.Code != http.StatusUnprocessableEntity || !containsField(rec, "expected_revision") {
		t.Fatalf("missing expected_revision → 422: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.Remove(rec, guidedHandlerRequest(t, http.MethodDelete, "/?expected_revision=4", nil, uuid.New(), "del-1", map[string]string{"id": "nope"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("malformed id → shared 404: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.Log(rec, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"batch": map[string]any{"id": id.String()}, "section": "lunch", "operation_key": "log-1"}, uuid.New(), "log-1", map[string]string{"date": "2026-12-30"}))
	if rec.Code != http.StatusCreated || svc.date != "2026-12-30" || svc.logged.Batch.ID != id || *svc.logged.Section != model.MealSectionLunch {
		t.Fatalf("log → 201 for the path date: %d %s", rec.Code, rec.Body.String())
	}
	logged := prepBody(t, rec)
	if _, ok := logged["entries"].([]any); !ok {
		t.Fatalf("entries is an array: %s", rec.Body.String())
	}
	if _, ok := logged["converted"].([]any); !ok {
		t.Fatalf("converted is an array, never null: %s", rec.Body.String())
	}
	if batch, _ := logged["batch"].(map[string]any); batch["portions_left"] != float64(4) || batch["id"] != id.String() {
		t.Fatalf("the answer carries the batch after the log: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.Log(rec, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"batch": map[string]any{"id": id.String()}, "operation_key": "log-1"}, uuid.New(), "log-2", map[string]string{"date": "2026-12-30"}))
	if rec.Code != http.StatusUnprocessableEntity || !containsField(rec, "Idempotency-Key") {
		t.Fatalf("header/body mismatch → 422: %d", rec.Code)
	}
}

func TestPrepHandlerRejectsABodyThatIsNotJSON(t *testing.T) {
	h := NewPrepHandler(&prepHandlerService{})
	for label, call := range map[string]func(http.ResponseWriter, *http.Request){"add": h.Add, "change": h.Change, "log": h.Log} {
		rec := httptest.NewRecorder()
		req := guidedHandlerRequest(t, http.MethodPost, "/", "not an object", uuid.New(), "k", map[string]string{"id": uuid.NewString(), "date": "2026-12-30"})
		call(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: a body of the wrong shape → 400: %d %s", label, rec.Code, rec.Body.String())
		}
	}
}

func TestPrepHandlerErrorMapping(t *testing.T) {
	index := 1
	id := uuid.New()
	stale := &model.PrepBatch{ID: id, Name: "Chicken and rice", Portions: 5, PortionsLeft: 3, Revision: 4}
	stale.SetItems(nil)
	for _, test := range []struct {
		label  string
		err    error
		status int
		code   string
		check  func(t *testing.T, body map[string]any)
	}{
		{"limit", &model.PrepBatchLimitError{Limit: model.MaxOpenPrepBatches}, http.StatusConflict, "PREP_BATCH_LIMIT_REACHED", func(t *testing.T, body map[string]any) {
			details, _ := body["details"].(map[string]any)
			if details["limit"] != float64(20) {
				t.Fatalf("details = %v", details)
			}
		}},
		{"item fault names its index", &model.ValidationError{Message: "food facts are not available", Field: "items", Index: &index}, http.StatusUnprocessableEntity, "VALIDATION_ERROR", func(t *testing.T, body map[string]any) {
			details, _ := body["details"].(map[string]any)
			if details["field"] != "items" || details["index"] != float64(1) {
				t.Fatalf("details = %v", details)
			}
		}},
		{"a field that does not fit the batch's state", &model.ValidationError{Message: "portions can change only while the batch is still to cook", Field: "portions"}, http.StatusUnprocessableEntity, "VALIDATION_ERROR", func(t *testing.T, body map[string]any) {
			details, _ := body["details"].(map[string]any)
			if _, present := details["index"]; details["field"] != "portions" || present {
				t.Fatalf("details = %v", details)
			}
		}},
		{"stale revision carries the batch", &model.ConflictError{Message: "resource revision conflict", Expected: 1, Actual: 4, Authoritative: stale}, http.StatusConflict, "REVISION_CONFLICT", func(t *testing.T, body map[string]any) {
			resource, _ := body["resource"].(map[string]any)
			if resource["id"] != id.String() || resource["revision"] != float64(4) || resource["portions_left"] != float64(3) {
				t.Fatalf("resource = %v", resource)
			}
		}},
		{"payload mismatch", &model.ConflictError{Message: "idempotency key was already used with a different payload"}, http.StatusConflict, "IDEMPOTENCY_CONFLICT", nil},
		{"unknown or foreign batch", &model.NotFoundError{Message: "prep batch not found"}, http.StatusNotFound, "NOT_FOUND", nil},
	} {
		h := NewPrepHandler(&prepHandlerService{err: test.err})
		calls := map[string]func() *httptest.ResponseRecorder{
			"list": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.List(rec, guidedHandlerRequest(t, http.MethodGet, "/", nil, uuid.New(), "", nil))
				return rec
			},
			"add": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.Add(rec, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"meal": map[string]any{"id": id.String()}, "portions": 5, "operation_key": "k"}, uuid.New(), "k", nil))
				return rec
			},
			"change": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.Change(rec, guidedHandlerRequest(t, http.MethodPut, "/", map[string]any{"cooked": true, "expected_revision": 1, "operation_key": "k"}, uuid.New(), "k", map[string]string{"id": id.String()}))
				return rec
			},
			"remove": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.Remove(rec, guidedHandlerRequest(t, http.MethodDelete, "/?expected_revision=1", nil, uuid.New(), "k", map[string]string{"id": id.String()}))
				return rec
			},
			"log": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.Log(rec, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"batch": map[string]any{"id": id.String()}, "operation_key": "k"}, uuid.New(), "k", map[string]string{"date": "2026-12-30"}))
				return rec
			},
		}
		for route, call := range calls {
			rec := call()
			body := prepBody(t, rec)
			if rec.Code != test.status || body["code"] != test.code {
				t.Fatalf("%s on %s: %d %v, want %d %s", test.label, route, rec.Code, body["code"], test.status, test.code)
			}
			if test.check != nil {
				test.check(t, body)
			}
		}
	}
}
