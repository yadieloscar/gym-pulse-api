package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type fakePrepDAO struct {
	open, finished []model.PrepBatch
	err            error

	addedMeal     uuid.UUID
	addedPortions int
	addedNote     *string
	changedID     uuid.UUID
	changed       *model.ChangePrepBatchRequest
	removedID     uuid.UUID
	removedRev    int64
	loggedBatch   uuid.UUID
	loggedDate    string
	loggedSection *model.MealSection
	loggedAt      time.Time
	key, hash     string
	calls         int
}

func (d *fakePrepDAO) ListPrep(context.Context, uuid.UUID) ([]model.PrepBatch, []model.PrepBatch, error) {
	return d.open, d.finished, d.err
}
func (d *fakePrepDAO) AddBatch(_ context.Context, _, mealID uuid.UUID, portions int, note *string, key, hash string) (*model.PrepBatch, model.PrepOutcome, error) {
	d.calls++
	d.addedMeal, d.addedPortions, d.addedNote, d.key, d.hash = mealID, portions, note, key, hash
	return &model.PrepBatch{Portions: portions}, model.PrepBatchAdded, d.err
}
func (d *fakePrepDAO) ChangeBatch(_ context.Context, _, id uuid.UUID, req model.ChangePrepBatchRequest, key, hash string) (*model.PrepBatch, model.PrepOutcome, error) {
	d.calls++
	d.changedID, d.changed, d.key, d.hash = id, &req, key, hash
	return &model.PrepBatch{ID: id}, model.PrepBatchChanged, d.err
}
func (d *fakePrepDAO) RemoveBatch(_ context.Context, _, id uuid.UUID, revision int64, key, hash string) (model.PrepOutcome, error) {
	d.calls++
	d.removedID, d.removedRev, d.key, d.hash = id, revision, key, hash
	return model.PrepBatchRemoved, d.err
}
func (d *fakePrepDAO) LogPortion(_ context.Context, _, batchID uuid.UUID, date string, section *model.MealSection, loggedAt time.Time, key, hash string) (*model.PrepLogged, model.PrepOutcome, error) {
	d.calls++
	d.loggedBatch, d.loggedDate, d.loggedSection, d.loggedAt, d.key, d.hash = batchID, date, section, loggedAt, key, hash
	return &model.PrepLogged{Entries: []model.FoodEntry{}, Converted: []model.FoodEntry{}}, model.PrepPortionLog, d.err
}

var prepTestNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func newPrepServiceForTest(prep *fakePrepDAO) *prepService {
	return &prepService{prep: prep, profiles: &fakeProfileDAO{tz: "UTC"}, now: func() time.Time { return prepTestNow }}
}

func validAddBatch() model.AddPrepBatchRequest {
	return model.AddPrepBatchRequest{Meal: &model.MealRef{ID: uuid.New()}, Portions: 5, OperationKey: "prep-batch:1"}
}

func TestNewPrepServiceUsesTheClock(t *testing.T) {
	svc, ok := NewPrepService(&fakePrepDAO{}, &fakeProfileDAO{tz: "UTC"}, nil).(*prepService)
	if !ok || svc.now == nil {
		t.Fatal("the service is built with a clock")
	}
}

func TestListPrepSortsByStateAndBuildsTheShoppingList(t *testing.T) {
	food := model.Food{ID: uuid.New(), Name: "Rice", Servings: []model.Serving{{Label: "100 g", Grams: 100}}, Per100g: model.Per100g{EnergyKcal: 130, ProteinG: 2.7, CarbsG: 28, FatG: 0.3}}
	item := model.NewSavedMealItem(food, model.Serving{Label: "100 g", Grams: 100}, 2)
	cooked := prepTestNow
	toCook := model.PrepBatch{ID: uuid.New(), Portions: 4, PortionsLeft: 4}
	toCook.SetItems([]model.SavedMealItem{item})
	ready := model.PrepBatch{ID: uuid.New(), Portions: 5, PortionsLeft: 3, CookedAt: &cooked}
	ready.SetItems([]model.SavedMealItem{item})
	done := model.PrepBatch{ID: uuid.New(), Portions: 2, PortionsLeft: 0, CookedAt: &cooked, FinishedAt: &cooked}
	done.SetItems([]model.SavedMealItem{item})

	list, err := newPrepServiceForTest(&fakePrepDAO{open: []model.PrepBatch{toCook, ready}, finished: []model.PrepBatch{done}}).ListPrep(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if len(list.ToCook) != 1 || len(list.Ready) != 1 || len(list.Finished) != 1 {
		t.Fatalf("lists = %d to cook, %d ready, %d finished", len(list.ToCook), len(list.Ready), len(list.Finished))
	}
	// Only the batch to cook counts: 100 g x 2 x 4 portions.
	if len(list.Shopping) != 1 || list.Shopping[0].Grams != 800 {
		t.Fatalf("shopping = %+v", list.Shopping)
	}
	if list.Drafts.Enabled {
		t.Fatal("this server builds no drafts")
	}
}

func TestListPrepOfNothingIsEmptyLists(t *testing.T) {
	list, err := newPrepServiceForTest(&fakePrepDAO{}).ListPrep(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if list.ToCook == nil || list.Ready == nil || list.Finished == nil || list.Shopping == nil {
		t.Fatal("every list is empty, never nil")
	}
}

func TestListPrepPassesADAOFailureOn(t *testing.T) {
	boom := errors.New("boom")
	if _, err := newPrepServiceForTest(&fakePrepDAO{err: boom}).ListPrep(context.Background(), uuid.New()); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestAddBatchValidation(t *testing.T) {
	long := strings.Repeat("a", 601)
	for _, test := range []struct {
		label  string
		change func(*model.AddPrepBatchRequest)
		field  string
	}{
		{"no meal", func(r *model.AddPrepBatchRequest) { r.Meal = nil }, "meal"},
		{"nil meal id", func(r *model.AddPrepBatchRequest) { r.Meal.ID = uuid.Nil }, "meal"},
		{"zero portions", func(r *model.AddPrepBatchRequest) { r.Portions = 0 }, "portions"},
		{"31 portions", func(r *model.AddPrepBatchRequest) { r.Portions = 31 }, "portions"},
		{"601 character note", func(r *model.AddPrepBatchRequest) { r.Note = &long }, "note"},
		{"blank operation key", func(r *model.AddPrepBatchRequest) { r.OperationKey = "  " }, "operation_key"},
		{"long operation key", func(r *model.AddPrepBatchRequest) { r.OperationKey = strings.Repeat("k", 129) }, "operation_key"},
	} {
		repo := &fakePrepDAO{}
		req := validAddBatch()
		test.change(&req)
		_, _, err := newPrepServiceForTest(repo).AddBatch(context.Background(), uuid.New(), req)
		wantFieldIndex(t, test.label, err, test.field, -1)
		if repo.calls != 0 {
			t.Fatalf("%s: an invalid request must not reach the DAO", test.label)
		}
	}
}

func TestAddBatchNormalizesAndHashes(t *testing.T) {
	repo := &fakePrepDAO{}
	svc := newPrepServiceForTest(repo)
	req := validAddBatch()
	note := "  Roast at 200 C  "
	req.Note, req.OperationKey = &note, " prep-batch:1 "
	batch, outcome, err := svc.AddBatch(context.Background(), uuid.New(), req)
	if err != nil || outcome != model.PrepBatchAdded || batch.Portions != 5 {
		t.Fatalf("batch = %+v, outcome = %q, err = %v", batch, outcome, err)
	}
	if repo.addedMeal != req.Meal.ID || repo.addedPortions != 5 || repo.key != "prep-batch:1" {
		t.Fatalf("DAO got meal %v, %d portions, key %q", repo.addedMeal, repo.addedPortions, repo.key)
	}
	if repo.addedNote == nil || *repo.addedNote != "Roast at 200 C" {
		t.Fatalf("note = %v, want it trimmed", repo.addedNote)
	}
	first := repo.hash

	// The same request written with other spacing is the same request.
	same := validAddBatch()
	same.Meal = req.Meal
	trimmed := "Roast at 200 C"
	same.Note = &trimmed
	if _, _, err := svc.AddBatch(context.Background(), uuid.New(), same); err != nil || repo.hash != first {
		t.Fatalf("an equal request hashes the same: %v", err)
	}
	// One more portion is a different request.
	same.Portions = 6
	if _, _, err := svc.AddBatch(context.Background(), uuid.New(), same); err != nil || repo.hash == first {
		t.Fatal("a different request hashes differently")
	}
}

func TestAddBatchTreatsABlankNoteAsNone(t *testing.T) {
	repo := &fakePrepDAO{}
	req := validAddBatch()
	blank := "   "
	req.Note = &blank
	if _, _, err := newPrepServiceForTest(repo).AddBatch(context.Background(), uuid.New(), req); err != nil {
		t.Fatal(err)
	}
	if repo.addedNote != nil {
		t.Fatal("a blank note is no note")
	}
}

func TestAddBatchPassesTheLimitOn(t *testing.T) {
	repo := &fakePrepDAO{err: &model.PrepBatchLimitError{Limit: model.MaxOpenPrepBatches}}
	_, _, err := newPrepServiceForTest(repo).AddBatch(context.Background(), uuid.New(), validAddBatch())
	var limit *model.PrepBatchLimitError
	if !errors.As(err, &limit) || limit.Limit != 20 {
		t.Fatalf("got %v", err)
	}
}

func TestChangeBatchValidation(t *testing.T) {
	yes := true
	one, zero := int64(1), int64(0)
	portions := func(v int) *int { return &v }
	long := strings.Repeat("a", 601)
	for _, test := range []struct {
		label string
		req   model.ChangePrepBatchRequest
		field string
	}{
		{"blank operation key", model.ChangePrepBatchRequest{Cooked: &yes, ExpectedRevision: &one}, "operation_key"},
		{"no revision", model.ChangePrepBatchRequest{Cooked: &yes, OperationKey: "k"}, "expected_revision"},
		{"revision of zero", model.ChangePrepBatchRequest{Cooked: &yes, ExpectedRevision: &zero, OperationKey: "k"}, "expected_revision"},
		{"nothing to change", model.ChangePrepBatchRequest{ExpectedRevision: &one, OperationKey: "k"}, "cooked"},
		{"zero portions", model.ChangePrepBatchRequest{Portions: portions(0), ExpectedRevision: &one, OperationKey: "k"}, "portions"},
		{"31 portions", model.ChangePrepBatchRequest{Portions: portions(31), ExpectedRevision: &one, OperationKey: "k"}, "portions"},
		{"negative portions left", model.ChangePrepBatchRequest{PortionsLeft: portions(-1), ExpectedRevision: &one, OperationKey: "k"}, "portions_left"},
		{"31 portions left", model.ChangePrepBatchRequest{PortionsLeft: portions(31), ExpectedRevision: &one, OperationKey: "k"}, "portions_left"},
		{"601 character note", model.ChangePrepBatchRequest{Note: model.OptionalText{Present: true, Value: &long}, ExpectedRevision: &one, OperationKey: "k"}, "note"},
	} {
		repo := &fakePrepDAO{}
		_, _, err := newPrepServiceForTest(repo).ChangeBatch(context.Background(), uuid.New(), uuid.New(), test.req)
		wantFieldIndex(t, test.label, err, test.field, -1)
		if repo.calls != 0 {
			t.Fatalf("%s: an invalid request must not reach the DAO", test.label)
		}
	}
}

func TestChangeBatchNormalizesAndHashes(t *testing.T) {
	repo := &fakePrepDAO{}
	svc := newPrepServiceForTest(repo)
	id := uuid.New()
	revision := int64(3)
	yes := true
	note := "  Keeps four days  "
	req := model.ChangePrepBatchRequest{Cooked: &yes, Note: model.OptionalText{Present: true, Value: &note}, ExpectedRevision: &revision, OperationKey: " prep-batch:2 "}
	batch, outcome, err := svc.ChangeBatch(context.Background(), uuid.New(), id, req)
	if err != nil || outcome != model.PrepBatchChanged || batch.ID != id {
		t.Fatalf("batch = %+v, outcome = %q, err = %v", batch, outcome, err)
	}
	if repo.changedID != id || repo.key != "prep-batch:2" || *repo.changed.Note.Value != "Keeps four days" {
		t.Fatalf("DAO got id %v, key %q, note %q", repo.changedID, repo.key, *repo.changed.Note.Value)
	}
	withNote := repo.hash

	// The same change to another batch is a different request.
	if _, _, err := svc.ChangeBatch(context.Background(), uuid.New(), uuid.New(), req); err != nil || repo.hash == withNote {
		t.Fatal("the batch id is part of the hash")
	}
}

// A note that is absent keeps the stored note; a note that is null clears
// it. The two must never replay each other.
func TestChangeBatchTellsAnAbsentNoteFromANullOne(t *testing.T) {
	repo := &fakePrepDAO{}
	svc := newPrepServiceForTest(repo)
	id := uuid.New()
	revision := int64(1)
	yes := true
	absent := model.ChangePrepBatchRequest{Cooked: &yes, ExpectedRevision: &revision, OperationKey: "k"}
	if _, _, err := svc.ChangeBatch(context.Background(), uuid.New(), id, absent); err != nil {
		t.Fatal(err)
	}
	absentHash := repo.hash
	if repo.changed.Note.Present {
		t.Fatal("an absent note stays absent")
	}
	null := absent
	null.Note = model.OptionalText{Present: true}
	if _, _, err := svc.ChangeBatch(context.Background(), uuid.New(), id, null); err != nil {
		t.Fatal(err)
	}
	if repo.hash == absentHash {
		t.Fatal("absent and null hash differently")
	}
	blank := "  "
	cleared := absent
	cleared.Note = model.OptionalText{Present: true, Value: &blank}
	if _, _, err := svc.ChangeBatch(context.Background(), uuid.New(), id, cleared); err != nil {
		t.Fatal(err)
	}
	if !repo.changed.Note.Present || repo.changed.Note.Value != nil {
		t.Fatal("a blank note clears the note")
	}
}

func TestRemoveBatch(t *testing.T) {
	repo := &fakePrepDAO{}
	svc := newPrepServiceForTest(repo)
	id := uuid.New()
	if _, err := svc.RemoveBatch(context.Background(), uuid.New(), id, 0, "k"); err == nil {
		t.Fatal("revision of zero is refused")
	}
	if _, err := svc.RemoveBatch(context.Background(), uuid.New(), id, 2, "  "); err == nil {
		t.Fatal("a blank operation key is refused")
	}
	if repo.calls != 0 {
		t.Fatal("an invalid request must not reach the DAO")
	}
	outcome, err := svc.RemoveBatch(context.Background(), uuid.New(), id, 2, " k ")
	if err != nil || outcome != model.PrepBatchRemoved {
		t.Fatalf("outcome = %q, err = %v", outcome, err)
	}
	if repo.removedID != id || repo.removedRev != 2 || repo.key != "k" {
		t.Fatalf("DAO got id %v, revision %d, key %q", repo.removedID, repo.removedRev, repo.key)
	}
	first := repo.hash
	if _, err := svc.RemoveBatch(context.Background(), uuid.New(), id, 3, "k"); err != nil || repo.hash == first {
		t.Fatal("the revision is part of the hash")
	}
}

func TestLogPortionValidation(t *testing.T) {
	brunch := model.MealSection("brunch")
	valid := func() model.LogPrepRequest {
		return model.LogPrepRequest{Batch: &model.PrepBatchRef{ID: uuid.New()}, OperationKey: "prep-log:1"}
	}
	for _, test := range []struct {
		label  string
		date   string
		change func(*model.LogPrepRequest)
		field  string
	}{
		{"bad date", "30-12-2026", func(*model.LogPrepRequest) {}, "date"},
		{"tomorrow", "2026-12-31", func(*model.LogPrepRequest) {}, "date"},
		{"blank operation key", "2026-12-30", func(r *model.LogPrepRequest) { r.OperationKey = " " }, "operation_key"},
		{"no batch", "2026-12-30", func(r *model.LogPrepRequest) { r.Batch = nil }, "batch"},
		{"nil batch id", "2026-12-30", func(r *model.LogPrepRequest) { r.Batch.ID = uuid.Nil }, "batch"},
		{"unknown heading", "2026-12-30", func(r *model.LogPrepRequest) { r.Section = &brunch }, "section"},
	} {
		repo := &fakePrepDAO{}
		req := valid()
		test.change(&req)
		_, _, err := newPrepServiceForTest(repo).LogPortion(context.Background(), uuid.New(), test.date, req)
		wantFieldIndex(t, test.label, err, test.field, -1)
		if repo.calls != 0 {
			t.Fatalf("%s: an invalid request must not reach the DAO", test.label)
		}
	}
}

func TestLogPortionPassesTheRequestOn(t *testing.T) {
	repo := &fakePrepDAO{}
	svc := newPrepServiceForTest(repo)
	lunch := model.MealSectionLunch
	req := model.LogPrepRequest{Batch: &model.PrepBatchRef{ID: uuid.New()}, Section: &lunch, OperationKey: " prep-log:1 "}
	logged, outcome, err := svc.LogPortion(context.Background(), uuid.New(), "2026-12-29", req)
	if err != nil || outcome != model.PrepPortionLog || logged == nil {
		t.Fatalf("outcome = %q, err = %v", outcome, err)
	}
	if repo.loggedBatch != req.Batch.ID || repo.loggedDate != "2026-12-29" || *repo.loggedSection != lunch || repo.key != "prep-log:1" {
		t.Fatalf("DAO got batch %v, date %q, key %q", repo.loggedBatch, repo.loggedDate, repo.key)
	}
	if !repo.loggedAt.Equal(prepTestNow) {
		t.Fatalf("logged at %v, want the clock's now", repo.loggedAt)
	}
	first := repo.hash

	// The date is part of the request.
	if _, _, err := svc.LogPortion(context.Background(), uuid.New(), "2026-12-30", req); err != nil || repo.hash == first {
		t.Fatal("another date hashes differently")
	}
	// A time the app sends is used as it is.
	at := time.Date(2026, 12, 29, 13, 5, 0, 0, time.UTC)
	req.LoggedAt = &at
	if _, _, err := svc.LogPortion(context.Background(), uuid.New(), "2026-12-29", req); err != nil || !repo.loggedAt.Equal(at) {
		t.Fatalf("logged at %v, want %v", repo.loggedAt, at)
	}
}

func TestLogPortionUsesTheAthletesLocalDay(t *testing.T) {
	repo := &fakePrepDAO{}
	// Noon UTC on the 30th is already the 31st in Kiritimati (UTC+14).
	svc := &prepService{prep: repo, profiles: &fakeProfileDAO{tz: "Pacific/Kiritimati"}, now: func() time.Time { return prepTestNow }}
	req := model.LogPrepRequest{Batch: &model.PrepBatchRef{ID: uuid.New()}, OperationKey: "k"}
	if _, _, err := svc.LogPortion(context.Background(), uuid.New(), "2026-12-31", req); err != nil {
		t.Fatalf("the athlete's own today is allowed: %v", err)
	}
	bad := &prepService{prep: repo, profiles: &fakeProfileDAO{tz: "Not/AZone"}, now: func() time.Time { return prepTestNow }}
	if _, _, err := bad.LogPortion(context.Background(), uuid.New(), "2026-12-30", req); err == nil {
		t.Fatal("a saved timezone that does not load is refused")
	}
}
