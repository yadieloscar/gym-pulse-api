package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type prepDraftHandlerService struct {
	err      error
	drafted  *model.PrepDraftRequest
	accepted *model.AcceptPrepDraftRequest
}

func (s *prepDraftHandlerService) Offer(context.Context, uuid.UUID) (model.PrepDraftsOffer, error) {
	return model.PrepDraftsOffer{Enabled: true}, s.err
}

func (s *prepDraftHandlerService) Draft(_ context.Context, _ uuid.UUID, req model.PrepDraftRequest) (*model.PrepDraft, error) {
	s.drafted = &req
	if s.err != nil {
		return nil, s.err
	}
	reason := model.PrepDraftNotConfigured
	return &model.PrepDraft{
		WrittenBy: model.PrepDraftByEngine, FallbackReason: &reason, Days: req.Days,
		SizedTo:  model.PrepDraftSizedTo{EnergyKcal: 2640, ProteinG: 180, CarbsG: 300, FatG: 80, Derived: []string{}},
		Meals:    []model.PrepDraftMeal{{Section: model.MealSectionLunch, Name: "Chicken breast and potatoes", Portions: req.Days, Items: []model.SavedMealItem{}}},
		Unfilled: []model.MealSection{}, Shopping: []model.ShoppingLine{}, Drafts: model.PrepDraftsOffer{Enabled: true},
	}, nil
}

func (s *prepDraftHandlerService) Accept(_ context.Context, _ uuid.UUID, req model.AcceptPrepDraftRequest) (*model.AcceptedPrepDraft, error) {
	s.accepted = &req
	if s.err != nil {
		return nil, s.err
	}
	return &model.AcceptedPrepDraft{Meals: []model.SavedMeal{{ID: uuid.New(), Name: req.Meals[0].Name}}, Batches: []model.PrepBatch{{ID: uuid.New(), Portions: req.Meals[0].Portions}}}, nil
}

func draftHandler(svc *prepDraftHandlerService) *PrepHandler {
	return NewPrepHandler(&prepHandlerService{}).WithDrafts(svc, 30*time.Second)
}

func acceptBody(key string) map[string]any {
	return map[string]any{
		"operation_key": key,
		"meals": []map[string]any{{
			"name": "Chicken bowl", "section": "lunch", "portions": 5, "note": "Keeps 4 days.",
			"items": []map[string]any{{"food": map[string]any{"id": uuid.New().String()}, "serving": map[string]any{"label": "1 oz", "grams": 28.35}, "amount": 5.5}},
		}},
	}
}

func TestPrepDraftHandlerBuildsADraft(t *testing.T) {
	svc := &prepDraftHandlerService{}
	h := draftHandler(svc)
	body := map[string]any{"days": 5, "sections": []string{"lunch", "dinner"}, "preferred_proteins": []string{"chicken_breast"}, "exclusions": []string{"dairy"}, "request": "spicy", "variant": 2}
	rec := httptest.NewRecorder()
	// A draft stores nothing, so it needs no Idempotency-Key.
	h.Draft(rec, guidedHandlerRequest(t, http.MethodPost, "/", body, uuid.New(), "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft → 200: %d %s", rec.Code, rec.Body.String())
	}
	if svc.drafted.Days != 5 || len(svc.drafted.Sections) != 2 || svc.drafted.Sections[1] != model.MealSectionDinner || svc.drafted.Request != "spicy" || svc.drafted.Variant != 2 || svc.drafted.Exclusions[0] != "dairy" || svc.drafted.PreferredProteins[0] != "chicken_breast" {
		t.Fatalf("request reached the service as %+v", svc.drafted)
	}
	got := prepBody(t, rec)
	for _, key := range []string{"written_by", "fallback_reason", "request_used", "days", "reason", "sized_to", "day", "meals", "unfilled", "shopping", "drafts"} {
		if _, present := got[key]; !present {
			t.Errorf("the draft lacks %s: %s", key, rec.Body.String())
		}
	}
	if got["written_by"] != "engine" || got["fallback_reason"] != "not_configured" || got["reason"] != nil || got["request_used"] != false {
		t.Errorf("draft = %s", rec.Body.String())
	}
	for _, key := range []string{"unfilled", "shopping"} {
		if list, ok := got[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s is an empty array: %v", key, got[key])
		}
	}
	meal, _ := got["meals"].([]any)[0].(map[string]any)
	if value, present := meal["note"]; !present || value != nil || meal["portions"] != float64(5) {
		t.Errorf("meal = %v", meal)
	}
	sized, _ := got["sized_to"].(map[string]any)
	if derived, ok := sized["derived"].([]any); !ok || len(derived) != 0 {
		t.Errorf("sized_to = %v", sized)
	}
}

func TestPrepDraftHandlerAcceptsADraft(t *testing.T) {
	svc := &prepDraftHandlerService{}
	h := draftHandler(svc)
	rec := httptest.NewRecorder()
	h.AcceptDraft(rec, guidedHandlerRequest(t, http.MethodPost, "/", acceptBody("accept-1"), uuid.New(), "accept-1", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("accept → 201: %d %s", rec.Code, rec.Body.String())
	}
	if svc.accepted.OperationKey != "accept-1" || len(svc.accepted.Meals) != 1 || svc.accepted.Meals[0].Portions != 5 || *svc.accepted.Meals[0].Section != model.MealSectionLunch || svc.accepted.Meals[0].Items[0].Amount != 5.5 {
		t.Fatalf("request reached the service as %+v", svc.accepted)
	}
	got := prepBody(t, rec)
	if meals, ok := got["meals"].([]any); !ok || len(meals) != 1 {
		t.Errorf("meals = %v", got["meals"])
	}
	if batches, ok := got["batches"].([]any); !ok || len(batches) != 1 {
		t.Errorf("batches = %v", got["batches"])
	}

	// The key in the header must be the key in the body.
	for name, header := range map[string]string{"missing": "", "different": "accept-2"} {
		svc.accepted = nil
		rec = httptest.NewRecorder()
		h.AcceptDraft(rec, guidedHandlerRequest(t, http.MethodPost, "/", acceptBody("accept-1"), uuid.New(), header, nil))
		details, _ := prepBody(t, rec)["details"].(map[string]any)
		if rec.Code != http.StatusUnprocessableEntity || details["field"] != "Idempotency-Key" || svc.accepted != nil {
			t.Errorf("%s key → 422 on Idempotency-Key before the service: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestPrepDraftHandlerRefusesBodiesItCannotRead(t *testing.T) {
	svc := &prepDraftHandlerService{}
	h := draftHandler(svc)
	for name, call := range map[string]http.HandlerFunc{"draft": h.Draft, "accept": h.AcceptDraft} {
		for kind, body := range map[string]string{"not JSON": "{", "a wrong type": `{"days":"five","meals":"none","operation_key":"k"}`, "nothing": ""} {
			req := guidedHandlerRequest(t, http.MethodPost, "/", nil, uuid.New(), "k", nil)
			req.Body = io.NopCloser(strings.NewReader(body))
			rec := httptest.NewRecorder()
			call(rec, req)
			if rec.Code < 400 || rec.Code >= 500 || svc.drafted != nil || svc.accepted != nil {
				t.Errorf("%s with %s → a 4xx before the service: %d %s", name, kind, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestPrepDraftHandlerErrors(t *testing.T) {
	meal, index := 1, 2
	for _, test := range []struct {
		name   string
		err    error
		status int
		code   string
		check  func(t *testing.T, details map[string]any)
	}{
		{"no daily target", &model.ValidationError{Message: "a draft needs a daily target with calories", Field: "target"}, http.StatusUnprocessableEntity, "VALIDATION_ERROR", func(t *testing.T, details map[string]any) {
			if _, present := details["meal"]; details["field"] != "target" || present {
				t.Errorf("details = %v", details)
			}
		}},
		{"an item of a meal", &model.ValidationError{Message: "food not available", Field: "meals", Meal: &meal, Index: &index}, http.StatusUnprocessableEntity, "VALIDATION_ERROR", func(t *testing.T, details map[string]any) {
			if details["field"] != "meals" || details["meal"] != float64(1) || details["index"] != float64(2) {
				t.Errorf("details = %v", details)
			}
		}},
		{"a meal as a whole", &model.ValidationError{Message: "name must be between 1 and 60 characters", Field: "meals", Meal: &meal}, http.StatusUnprocessableEntity, "VALIDATION_ERROR", func(t *testing.T, details map[string]any) {
			if _, present := details["index"]; details["meal"] != float64(1) || present {
				t.Errorf("details = %v", details)
			}
		}},
		{"too many saved meals", &model.SavedMealLimitError{Limit: model.MaxSavedMeals}, http.StatusConflict, "SAVED_MEAL_LIMIT_REACHED", func(t *testing.T, details map[string]any) {
			if details["limit"] != float64(50) {
				t.Errorf("details = %v", details)
			}
		}},
		{"too many batches", &model.PrepBatchLimitError{Limit: model.MaxOpenPrepBatches}, http.StatusConflict, "PREP_BATCH_LIMIT_REACHED", func(t *testing.T, details map[string]any) {
			if details["limit"] != float64(20) {
				t.Errorf("details = %v", details)
			}
		}},
		{"a key reused for another draft", &model.ConflictError{Message: "idempotency key was already used with a different payload"}, http.StatusConflict, "IDEMPOTENCY_CONFLICT", nil},
	} {
		h := draftHandler(&prepDraftHandlerService{err: test.err})
		calls := map[string]func() *httptest.ResponseRecorder{
			"draft": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.Draft(rec, guidedHandlerRequest(t, http.MethodPost, "/", map[string]any{"days": 5, "sections": []string{"lunch"}}, uuid.New(), "", nil))
				return rec
			},
			"accept": func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				h.AcceptDraft(rec, guidedHandlerRequest(t, http.MethodPost, "/", acceptBody("k"), uuid.New(), "k", nil))
				return rec
			},
		}
		for route, call := range calls {
			rec := call()
			body := prepBody(t, rec)
			if rec.Code != test.status || body["code"] != test.code {
				t.Errorf("%s, %s → %d %s: %d %s", test.name, route, test.status, test.code, rec.Code, rec.Body.String())
			}
			if test.check != nil {
				details, _ := body["details"].(map[string]any)
				test.check(t, details)
			}
		}
	}
}

// A handler built without the draft service answers as a server without the
// routes would.
func TestPrepDraftHandlerWithoutTheService(t *testing.T) {
	h := NewPrepHandler(&prepHandlerService{})
	for name, call := range map[string]http.HandlerFunc{"draft": h.Draft, "accept": h.AcceptDraft} {
		rec := httptest.NewRecorder()
		call(rec, guidedHandlerRequest(t, http.MethodPost, "/", acceptBody("k"), uuid.New(), "k", nil))
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "NOT_FOUND") {
			t.Errorf("%s → 404: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}
