//go:build integration

package dao

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type prepFixture struct {
	*savedMealFixture
	prep PrepDAO
}

func newPrepFixture(t *testing.T) *prepFixture {
	t.Helper()
	base := newSavedMealFixture(t)
	return &prepFixture{savedMealFixture: base, prep: NewPrepDAO(base.pool)}
}

func (f *prepFixture) addBatch(t *testing.T, userID, mealID uuid.UUID, portions int) *model.PrepBatch {
	t.Helper()
	k, h := f.key("batch")
	batch, outcome, err := f.prep.AddBatch(f.ctx, userID, mealID, portions, nil, k, h)
	if err != nil || outcome != model.PrepBatchAdded {
		t.Fatalf("add batch: outcome=%v err=%v", outcome, err)
	}
	return batch
}

func (f *prepFixture) change(t *testing.T, userID uuid.UUID, batch *model.PrepBatch, req model.ChangePrepBatchRequest) *model.PrepBatch {
	t.Helper()
	req.ExpectedRevision = &batch.Revision
	k, h := f.key("change")
	changed, outcome, err := f.prep.ChangeBatch(f.ctx, userID, batch.ID, req, k, h)
	if err != nil || outcome != model.PrepBatchChanged {
		t.Fatalf("change batch: outcome=%v err=%v", outcome, err)
	}
	return changed
}

func (f *prepFixture) logPortion(t *testing.T, userID, batchID uuid.UUID, date string) *model.PrepLogged {
	t.Helper()
	k, h := f.key("prep-log")
	logged, outcome, err := f.prep.LogPortion(f.ctx, userID, batchID, date, nil, time.Now(), k, h)
	if err != nil || outcome != model.PrepPortionLog {
		t.Fatalf("log portion: outcome=%v err=%v", outcome, err)
	}
	return logged
}

// list returns the athlete's prep list the way the service builds it.
func (f *prepFixture) list(t *testing.T, userID uuid.UUID) *model.PrepList {
	t.Helper()
	open, finished, err := f.prep.ListPrep(f.ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	return model.NewPrepList(open, finished)
}

func (f *prepFixture) batchCount(t *testing.T, userID uuid.UUID) (batches, items int) {
	t.Helper()
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM prep_batches WHERE user_id=$1`, userID).Scan(&batches); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM prep_batch_items i JOIN prep_batches b ON b.id=i.batch_id WHERE b.user_id=$1`, userID).Scan(&items); err != nil {
		t.Fatal(err)
	}
	return batches, items
}

func boolPtr(v bool) *bool  { return &v }
func intPtrPrep(v int) *int { return &v }

func TestPrepAddCopiesTheMealAndListsItWithWhatToBuy(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	banana := f.catalogFood(t, "Banana", bananaPer, medium)
	whey := f.ownFood(t, f.userID, "Whey")
	lunch := model.MealSectionLunch
	mk, mh := f.key("meal")
	meal, _, err := f.meals.CreateMeal(f.ctx, f.userID, model.SaveMealRequest{Name: "Oats bowl", Section: &lunch, Items: []model.MealItemInput{itemFor(oats, cup, 1), itemFor(banana, medium, 0.5), itemFor(whey, scoop, 1.5)}}, mk, mh)
	if err != nil {
		t.Fatal(err)
	}

	note := "Soak overnight"
	k, h := f.key("batch")
	batch, outcome, err := f.prep.AddBatch(f.ctx, f.userID, meal.ID, 5, &note, k, h)
	if err != nil || outcome != model.PrepBatchAdded {
		t.Fatalf("add: outcome=%v err=%v", outcome, err)
	}
	if batch.State != model.PrepBatchToCook || batch.Portions != 5 || batch.PortionsLeft != 5 || batch.CookedAt != nil || batch.FinishedAt != nil || batch.Revision != 1 {
		t.Fatalf("a new batch is to cook with every portion: %+v", batch)
	}
	if batch.Name != "Oats bowl" || batch.Section == nil || *batch.Section != lunch || batch.SourceMealID == nil || *batch.SourceMealID != meal.ID || *batch.Note != note {
		t.Fatalf("the batch copies the meal's name and heading and names its meal: %+v", batch)
	}
	if len(batch.Items) != 3 || batch.Items[0].Food.ID != oats.ID || batch.Items[1].Food.ID != banana.ID || batch.Items[2].Food.ID != whey.ID {
		t.Fatalf("items are copied in the meal's order: %+v", batch.Items)
	}
	if batch.Items[1].Amount != 0.5 || batch.Items[1].BatchAmount != 2.5 || batch.Items[1].BatchGrams != 295 {
		t.Fatalf("banana: 0.5 a portion, 2.5 and 295 g for the batch: %+v", batch.Items[1])
	}
	if batch.Totals == nil || batch.Totals.EnergyKcal != meal.Totals.EnergyKcal || batch.Totals.ProteinG != meal.Totals.ProteinG {
		t.Fatalf("one portion gives what the meal gives: %+v vs %+v", batch.Totals, meal.Totals)
	}

	// A verbatim retry replays the answer and adds nothing.
	again, outcome, err := f.prep.AddBatch(f.ctx, f.userID, meal.ID, 5, &note, k, h)
	if err != nil || outcome != model.PrepBatchAdded || again.ID != batch.ID {
		t.Fatalf("replay: %+v %v %v", again, outcome, err)
	}
	if batches, items := f.batchCount(t, f.userID); batches != 1 || items != 3 {
		t.Fatalf("a replay adds nothing: %d batches, %d items", batches, items)
	}
	// The same key with another body is a conflict.
	var conflict *model.ConflictError
	if _, _, err := f.prep.AddBatch(f.ctx, f.userID, meal.ID, 6, nil, k, "other-hash"); !errors.As(err, &conflict) {
		t.Fatalf("a reused key with a different payload conflicts: %v", err)
	}
	// An unknown meal is not found.
	var notFound *model.NotFoundError
	uk, uh := f.key("batch")
	if _, _, err := f.prep.AddBatch(f.ctx, f.userID, uuid.New(), 5, nil, uk, uh); !errors.As(err, &notFound) {
		t.Fatalf("an unknown meal is not found: %v", err)
	}

	// A second batch shares oats, so the list sums them on one line.
	second := f.createMeal(t, f.userID, "Plain oats", itemFor(oats, cup, 2))
	f.addBatch(t, f.userID, second.ID, 3)
	list := f.list(t, f.userID)
	if len(list.ToCook) != 2 || list.ToCook[0].ID != batch.ID || len(list.Ready) != 0 || len(list.Finished) != 0 {
		t.Fatalf("two batches to cook, oldest first: %+v", list.ToCook)
	}
	if len(list.Shopping) != 3 || list.Shopping[0].Food.ID != banana.ID || list.Shopping[1].Food.ID != oats.ID || list.Shopping[2].Food.ID != whey.ID {
		t.Fatalf("one line per food, by name: %+v", list.Shopping)
	}
	// Oats: 81 x 1 x 5 + 81 x 2 x 3 = 891 g, 11 cups.
	if line := list.Shopping[1]; line.Grams != 891 || line.Servings == nil || *line.Servings != 11 || line.Serving.Label != cup.Label {
		t.Fatalf("oats = %+v", line)
	}
	if line := list.Shopping[2]; line.Grams != 225 || *line.Servings != 7.5 {
		t.Fatalf("whey: 30 x 1.5 x 5 = 225 g, 7.5 scoops: %+v", line)
	}

	// Changing the meal, then deleting it, changes nothing in the batch.
	uk, uh = f.key("update")
	if _, _, err := f.meals.UpdateMeal(f.ctx, f.userID, meal.ID, model.SaveMealRequest{Name: "Renamed", Items: []model.MealItemInput{itemFor(banana, medium, 3)}, ExpectedRevision: ptrInt64(meal.Revision)}, uk, uh); err != nil {
		t.Fatal(err)
	}
	kept := f.list(t, f.userID).ToCook[0]
	if kept.Name != "Oats bowl" || len(kept.Items) != 3 || kept.Items[1].Amount != 0.5 || kept.Revision != 1 {
		t.Fatalf("a batch keeps what it copied when its meal changes: %+v", kept)
	}
	dk, dh := f.key("delete")
	if _, err := f.meals.DeleteMeal(f.ctx, f.userID, meal.ID, meal.Revision+1, dk, dh); err != nil {
		t.Fatal(err)
	}
	kept = f.list(t, f.userID).ToCook[0]
	if kept.SourceMealID != nil || kept.Name != "Oats bowl" || len(kept.Items) != 3 {
		t.Fatalf("deleting the meal keeps the batch and clears its meal id: %+v", kept)
	}
}

func TestPrepBatchLimitCountsOnlyOpenBatches(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	var first *model.PrepBatch
	for i := range model.MaxOpenPrepBatches {
		batch := f.addBatch(t, f.userID, meal.ID, 1)
		if i == 0 {
			first = batch
		}
	}
	var limit *model.PrepBatchLimitError
	k, h := f.key("batch")
	if _, _, err := f.prep.AddBatch(f.ctx, f.userID, meal.ID, 1, nil, k, h); !errors.As(err, &limit) || limit.Limit != 20 {
		t.Fatalf("the 21st open batch is refused: %v", err)
	}
	if batches, _ := f.batchCount(t, f.userID); batches != 20 {
		t.Fatalf("a refused batch stores nothing: %d", batches)
	}

	// Finishing one makes room, and the finished one is still listed.
	done := f.logPortion(t, f.userID, first.ID, "2026-12-20").Batch
	if done.State != model.PrepBatchFinished {
		t.Fatalf("a batch of one portion is finished after one log: %+v", done)
	}
	f.addBatch(t, f.userID, meal.ID, 1)
	list := f.list(t, f.userID)
	if len(list.ToCook) != 20 || len(list.Finished) != 1 {
		t.Fatalf("20 open and 1 finished: %d, %d", len(list.ToCook), len(list.Finished))
	}

	// Bringing the finished one back would be the 21st open batch.
	ck, ch := f.key("change")
	_, _, err := f.prep.ChangeBatch(f.ctx, f.userID, done.ID, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(1), ExpectedRevision: &done.Revision}, ck, ch)
	if !errors.As(err, &limit) {
		t.Fatalf("reopening past the limit is refused: %v", err)
	}
	ck, ch = f.key("change")
	_, _, err = f.prep.ChangeBatch(f.ctx, f.userID, done.ID, model.ChangePrepBatchRequest{Cooked: boolPtr(false), ExpectedRevision: &done.Revision}, ck, ch)
	if !errors.As(err, &limit) {
		t.Fatalf("putting a finished batch back to cook past the limit is refused: %v", err)
	}
}

func TestPrepLogPortionWritesEntriesTheDayAndTheCountTogether(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	banana := f.catalogFood(t, "Banana", bananaPer, medium)
	dinner := model.MealSectionDinner
	mk, mh := f.key("meal")
	meal, _, err := f.meals.CreateMeal(f.ctx, f.userID, model.SaveMealRequest{Name: "Oats and banana", Section: &dinner, Items: []model.MealItemInput{itemFor(oats, cup, 1), itemFor(banana, medium, 1)}}, mk, mh)
	if err != nil {
		t.Fatal(err)
	}
	batch := f.addBatch(t, f.userID, meal.ID, 3)
	const date = "2026-12-21"

	// The first log marks a batch that was still to cook as cooked.
	at := time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC)
	k, h := f.key("prep-log")
	logged, outcome, err := f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, nil, at, k, h)
	if err != nil || outcome != model.PrepPortionLog {
		t.Fatalf("log: %v %v", outcome, err)
	}
	if len(logged.Entries) != 2 || logged.Entries[0].Food.ID != oats.ID || logged.Entries[1].Food.ID != banana.ID {
		t.Fatalf("one entry per item, in item order: %+v", logged.Entries)
	}
	for i, entry := range logged.Entries {
		if entry.Kind != model.FoodEntryKindFood || entry.Section == nil || *entry.Section != dinner || entry.Revision != 1 {
			t.Fatalf("entry %d is an ordinary food entry under the batch's heading: %+v", i, entry)
		}
		if *entry.EnergyKcal != *batch.Items[i].EnergyKcal || *entry.ProteinG != *batch.Items[i].ProteinG {
			t.Fatalf("entry %d carries one portion's values: %+v", i, entry)
		}
	}
	if !logged.Entries[1].LoggedAt.After(logged.Entries[0].LoggedAt) {
		t.Fatal("entries keep the batch's order in the day list")
	}
	if logged.Batch.State != model.PrepBatchReady || logged.Batch.PortionsLeft != 2 || logged.Batch.CookedAt == nil || logged.Batch.Revision != 2 {
		t.Fatalf("the batch is cooked with two left and a new revision: %+v", logged.Batch)
	}
	if len(logged.Converted) != 0 || logged.Converted == nil {
		t.Fatalf("nothing to convert is an empty list: %+v", logged.Converted)
	}
	if *logged.Day.EnergyKcal != batch.Totals.EnergyKcal {
		t.Fatalf("the day rises by one portion: %d vs %d", *logged.Day.EnergyKcal, batch.Totals.EnergyKcal)
	}
	assertDayIsSumOfEntries(t, f.day(t, f.userID, date))

	// A verbatim retry replays the same answer and moves nothing.
	again, _, err := f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, nil, at, k, h)
	if err != nil || len(again.Entries) != 2 || again.Entries[0].ID != logged.Entries[0].ID || again.Batch.PortionsLeft != 2 || again.Batch.Revision != 2 {
		t.Fatalf("replay: %+v %v", again, err)
	}
	if day := f.day(t, f.userID, date); len(day.Entries) != 2 {
		t.Fatalf("a replay logs nothing again: %d entries", len(day.Entries))
	}
	if left := f.list(t, f.userID).Ready[0].PortionsLeft; left != 2 {
		t.Fatalf("a replay does not move the count: %d", left)
	}
	var conflict *model.ConflictError
	if _, _, err := f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, nil, at, k, "other-hash"); !errors.As(err, &conflict) {
		t.Fatalf("a reused key with a different payload conflicts: %v", err)
	}

	// A heading in the request wins over the batch's own.
	snacks := model.MealSectionSnacks
	sk, sh := f.key("prep-log")
	second, _, err := f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, &snacks, time.Now(), sk, sh)
	if err != nil || *second.Entries[0].Section != snacks || second.Batch.PortionsLeft != 1 || second.Batch.FinishedAt != nil {
		t.Fatalf("second log: %+v %v", second, err)
	}

	// The last portion finishes the batch.
	third := f.logPortion(t, f.userID, batch.ID, date)
	if third.Batch.State != model.PrepBatchFinished || third.Batch.PortionsLeft != 0 || third.Batch.FinishedAt == nil {
		t.Fatalf("the last portion finishes the batch: %+v", third.Batch)
	}
	finishedAt := *third.Batch.FinishedAt

	// One more is still logged; the count stays at zero.
	extra := f.logPortion(t, f.userID, batch.ID, date)
	if len(extra.Entries) != 2 || extra.Batch.PortionsLeft != 0 || extra.Batch.State != model.PrepBatchFinished || !extra.Batch.FinishedAt.Equal(finishedAt) {
		t.Fatalf("a log at zero lands and the count stays at zero: %+v", extra.Batch)
	}
	day := f.day(t, f.userID, date)
	if len(day.Entries) != 8 || *day.Day.EnergyKcal != 4*batch.Totals.EnergyKcal {
		t.Fatalf("four portions on the day: %d entries, %d kcal", len(day.Entries), *day.Day.EnergyKcal)
	}
	assertDayIsSumOfEntries(t, day)
	list := f.list(t, f.userID)
	if len(list.Finished) != 1 || len(list.Ready) != 0 || len(list.ToCook) != 0 || len(list.Shopping) != 0 {
		t.Fatalf("the batch is listed as finished and nothing is left to buy: %+v", list)
	}

	// An unknown batch is not found and writes nothing.
	var notFound *model.NotFoundError
	uk, uh := f.key("prep-log")
	if _, _, err := f.prep.LogPortion(f.ctx, f.userID, uuid.New(), date, nil, time.Now(), uk, uh); !errors.As(err, &notFound) {
		t.Fatalf("an unknown batch is not found: %v", err)
	}
	if day := f.day(t, f.userID, date); len(day.Entries) != 8 {
		t.Fatalf("a failed log changes nothing: %d entries", len(day.Entries))
	}
}

func TestPrepLogConvertsTypedTotalsAndSerialisesConcurrentLogs(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	banana := f.catalogFood(t, "Banana", bananaPer, medium)
	meal := f.createMeal(t, f.userID, "Oats and banana", itemFor(oats, cup, 1), itemFor(banana, medium, 1))

	// A day that held typed totals keeps them as one quick add.
	const typedDate = "2026-12-18"
	energy, protein := 600, 40.0
	if _, _, err := NewNutritionDAO(f.pool).SaveDay(f.ctx, f.userID, &model.NutritionDay{
		Date: typedDate, EnergyKcal: &energy, ProteinG: &protein, Source: model.NutritionSourceAppleHealth, LoggedAt: time.Now(),
	}, nil, false, "typed-"+uuid.NewString(), "typed-hash"); err != nil {
		t.Fatal(err)
	}
	typed := f.addBatch(t, f.userID, meal.ID, 2)
	logged := f.logPortion(t, f.userID, typed.ID, typedDate)
	if len(logged.Converted) != 1 || logged.Converted[0].Kind != model.FoodEntryKindQuickAdd || *logged.Converted[0].EnergyKcal != 600 {
		t.Fatalf("typed totals become one quick add: %+v", logged.Converted)
	}
	day := f.day(t, f.userID, typedDate)
	if len(day.Entries) != 3 || *day.Day.EnergyKcal != 600+typed.Totals.EnergyKcal {
		t.Fatalf("nothing the athlete saved disappears: %d entries, %d kcal", len(day.Entries), *day.Day.EnergyKcal)
	}
	assertDayIsSumOfEntries(t, day)

	// Two phones log at once from a batch of four: every log lands, the sum
	// is exact, and the count stops at zero.
	batch := f.addBatch(t, f.userID, meal.ID, 4)
	const date = "2026-12-19"
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		k, h := f.key("concurrent")
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, nil, time.Now(), k, h)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("concurrent log failed: %v", err)
		}
	}
	day = f.day(t, f.userID, date)
	if len(day.Entries) != 12 || *day.Day.EnergyKcal != 6*batch.Totals.EnergyKcal {
		t.Fatalf("six concurrent logs of two foods → 12 entries and an exact sum: %d entries, %d kcal", len(day.Entries), *day.Day.EnergyKcal)
	}
	assertDayIsSumOfEntries(t, day)
	var left int
	var revision int64
	if err := f.pool.QueryRow(f.ctx, `SELECT portions_left, revision FROM prep_batches WHERE id=$1`, batch.ID).Scan(&left, &revision); err != nil {
		t.Fatal(err)
	}
	if left != 0 || revision != 7 {
		t.Fatalf("six logs from four portions leave zero at revision 7: %d left, revision %d", left, revision)
	}
}

func TestPrepChangeBatchUnderItsRevision(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 5)

	// Portions change while to cook, and the shopping list follows.
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Portions: intPtrPrep(6)})
	if batch.Portions != 6 || batch.PortionsLeft != 6 || batch.Revision != 2 || batch.Items[0].BatchGrams != 486 {
		t.Fatalf("six portions: %+v", batch)
	}
	if line := f.list(t, f.userID).Shopping[0]; line.Grams != 486 {
		t.Fatalf("the shopping list follows the portions: %+v", line)
	}

	// Cooked: every portion is left and nothing is left to buy.
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Cooked: boolPtr(true)})
	if batch.State != model.PrepBatchReady || batch.PortionsLeft != 6 || batch.CookedAt == nil {
		t.Fatalf("cooked: %+v", batch)
	}
	cookedAt := *batch.CookedAt
	if list := f.list(t, f.userID); len(list.Ready) != 1 || len(list.Shopping) != 0 {
		t.Fatalf("a cooked batch is ready and off the shopping list: %+v", list)
	}

	// Portions cannot change once cooked; portions left can.
	var validation *model.ValidationError
	k, h := f.key("change")
	if _, _, err := f.prep.ChangeBatch(f.ctx, f.userID, batch.ID, model.ChangePrepBatchRequest{Portions: intPtrPrep(8), ExpectedRevision: &batch.Revision}, k, h); !errors.As(err, &validation) || validation.Field != "portions" {
		t.Fatalf("portions on a cooked batch are refused: %v", err)
	}
	k, h = f.key("change")
	if _, _, err := f.prep.ChangeBatch(f.ctx, f.userID, batch.ID, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(7), ExpectedRevision: &batch.Revision}, k, h); !errors.As(err, &validation) || validation.Field != "portions_left" {
		t.Fatalf("more left than portions is refused: %v", err)
	}
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(3)})
	if batch.PortionsLeft != 3 || !batch.CookedAt.Equal(cookedAt) {
		t.Fatalf("three left, cooked when it was: %+v", batch)
	}

	// A note is set, kept by a change that does not name it, and cleared.
	note := "Keeps four days"
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Note: model.OptionalText{Present: true, Value: &note}})
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(2)})
	if batch.Note == nil || *batch.Note != note {
		t.Fatalf("a change without a note keeps the note: %+v", batch)
	}
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Note: model.OptionalText{Present: true}})
	if batch.Note != nil {
		t.Fatalf("a present empty note clears it: %+v", batch)
	}

	// Zero finishes; one reopens.
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(0)})
	if batch.State != model.PrepBatchFinished || batch.FinishedAt == nil {
		t.Fatalf("zero left finishes: %+v", batch)
	}
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(1)})
	if batch.State != model.PrepBatchReady || batch.FinishedAt != nil {
		t.Fatalf("one left reopens: %+v", batch)
	}

	// Back to cook: no cooked date, every portion, on the shopping list again.
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Cooked: boolPtr(false)})
	if batch.State != model.PrepBatchToCook || batch.CookedAt != nil || batch.PortionsLeft != 6 {
		t.Fatalf("back to cook: %+v", batch)
	}
	if list := f.list(t, f.userID); len(list.ToCook) != 1 || len(list.Shopping) != 1 {
		t.Fatalf("back on the shopping list: %+v", list)
	}

	// A stale revision is refused with the batch as it is now.
	var conflict *model.ConflictError
	stale := batch.Revision - 1
	k, h = f.key("change")
	_, _, err := f.prep.ChangeBatch(f.ctx, f.userID, batch.ID, model.ChangePrepBatchRequest{Cooked: boolPtr(true), ExpectedRevision: &stale}, k, h)
	if !errors.As(err, &conflict) || conflict.Actual != batch.Revision {
		t.Fatalf("a stale revision conflicts: %v", err)
	}
	current, ok := conflict.Authoritative.(*model.PrepBatch)
	if !ok || current.ID != batch.ID || current.Revision != batch.Revision || len(current.Items) != 1 {
		t.Fatalf("the conflict carries the batch: %+v", conflict.Authoritative)
	}

	// A verbatim retry replays the answer without changing the batch again.
	k, h = f.key("change")
	req := model.ChangePrepBatchRequest{Portions: intPtrPrep(4), ExpectedRevision: &batch.Revision}
	first, _, err := f.prep.ChangeBatch(f.ctx, f.userID, batch.ID, req, k, h)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := f.prep.ChangeBatch(f.ctx, f.userID, batch.ID, req, k, h)
	if err != nil || again.Revision != first.Revision || again.Portions != 4 {
		t.Fatalf("replay: %+v %v", again, err)
	}
}

func TestPrepRemoveAndChangesNeverRewriteLoggedDays(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 4)
	const date = "2026-12-17"
	batch = f.logPortion(t, f.userID, batch.ID, date).Batch
	before := f.day(t, f.userID, date)

	same := func(label string) {
		t.Helper()
		after := f.day(t, f.userID, date)
		if len(after.Entries) != len(before.Entries) || after.Day.Revision != before.Day.Revision || *after.Day.EnergyKcal != *before.Day.EnergyKcal {
			t.Fatalf("%s must not change a logged day: %+v → %+v", label, before.Day, after.Day)
		}
		for i := range after.Entries {
			if after.Entries[i].ID != before.Entries[i].ID || after.Entries[i].Revision != before.Entries[i].Revision || !after.Entries[i].UpdatedAt.Equal(before.Entries[i].UpdatedAt) {
				t.Fatalf("%s must not touch entry %d", label, i)
			}
		}
	}
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(0)})
	same("finishing a batch")
	batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Cooked: boolPtr(false)})
	same("putting a batch back to cook")

	// A stale revision does not remove.
	var conflict *model.ConflictError
	k, h := f.key("remove")
	if _, err := f.prep.RemoveBatch(f.ctx, f.userID, batch.ID, batch.Revision-1, k, h); !errors.As(err, &conflict) {
		t.Fatalf("a stale revision does not remove: %v", err)
	}
	k, h = f.key("remove")
	outcome, err := f.prep.RemoveBatch(f.ctx, f.userID, batch.ID, batch.Revision, k, h)
	if err != nil || outcome != model.PrepBatchRemoved {
		t.Fatalf("remove: %v %v", outcome, err)
	}
	same("removing a batch")
	if batches, items := f.batchCount(t, f.userID); batches != 0 || items != 0 {
		t.Fatalf("the batch and its items are gone: %d, %d", batches, items)
	}
	// A verbatim retry replays the removal; a new request finds nothing.
	if outcome, err := f.prep.RemoveBatch(f.ctx, f.userID, batch.ID, batch.Revision, k, h); err != nil || outcome != model.PrepBatchRemoved {
		t.Fatalf("replayed removal: %v %v", outcome, err)
	}
	var notFound *model.NotFoundError
	k, h = f.key("remove")
	if _, err := f.prep.RemoveBatch(f.ctx, f.userID, batch.ID, batch.Revision, k, h); !errors.As(err, &notFound) {
		t.Fatalf("a removed batch is not found: %v", err)
	}
	// The entries it logged are ordinary: they can still be changed.
	ek, eh := f.key("entry")
	if _, _, err := f.entries.DeleteEntry(f.ctx, f.userID, before.Entries[0].ID, before.Entries[0].Revision, ek, eh); err != nil {
		t.Fatalf("an entry a portion logged is deletable after its batch is gone: %v", err)
	}
}

func TestPrepOwnership(t *testing.T) {
	f := newPrepFixture(t)
	other := f.newUser(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 3)

	var notFound *model.NotFoundError
	k, h := f.key("batch")
	if _, _, err := f.prep.AddBatch(f.ctx, other, meal.ID, 2, nil, k, h); !errors.As(err, &notFound) {
		t.Fatalf("another athlete's meal is not found: %v", err)
	}
	k, h = f.key("change")
	if _, _, err := f.prep.ChangeBatch(f.ctx, other, batch.ID, model.ChangePrepBatchRequest{Cooked: boolPtr(true), ExpectedRevision: &batch.Revision}, k, h); !errors.As(err, &notFound) {
		t.Fatalf("another athlete's batch cannot be changed: %v", err)
	}
	k, h = f.key("remove")
	if _, err := f.prep.RemoveBatch(f.ctx, other, batch.ID, batch.Revision, k, h); !errors.As(err, &notFound) {
		t.Fatalf("another athlete's batch cannot be removed: %v", err)
	}
	k, h = f.key("prep-log")
	if _, _, err := f.prep.LogPortion(f.ctx, other, batch.ID, "2026-12-16", nil, time.Now(), k, h); !errors.As(err, &notFound) {
		t.Fatalf("another athlete's batch cannot be logged: %v", err)
	}
	if list := f.list(t, other); len(list.ToCook)+len(list.Ready)+len(list.Finished)+len(list.Shopping) != 0 {
		t.Fatalf("another athlete sees nothing: %+v", list)
	}
	if day := f.day(t, other, "2026-12-16"); len(day.Entries) != 0 {
		t.Fatal("a refused log writes nothing")
	}
	// The owner's batch is as it was.
	if kept := f.list(t, f.userID).ToCook[0]; kept.Revision != 1 || kept.PortionsLeft != 3 {
		t.Fatalf("the owner's batch is untouched: %+v", kept)
	}
	// One athlete's operation key means nothing to another.
	k, h = f.key("batch")
	if _, _, err := f.prep.AddBatch(f.ctx, f.userID, meal.ID, 2, nil, k, h); err != nil {
		t.Fatal(err)
	}
	otherOats := f.createMeal(t, other, "Oats", itemFor(oats, cup, 1))
	if added, _, err := f.prep.AddBatch(f.ctx, other, otherOats.ID, 7, nil, k, h); err != nil || added.Portions != 7 {
		t.Fatalf("the same key from another athlete is its own request: %+v %v", added, err)
	}
}

func TestPrepArchivedOwnFoodStillLogsFromABatch(t *testing.T) {
	f := newPrepFixture(t)
	whey := f.ownFood(t, f.userID, "Whey")
	meal := f.createMeal(t, f.userID, "Shake", itemFor(whey, scoop, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 2)
	k, h := f.key("archive")
	if _, err := f.foods.ArchiveUserFood(f.ctx, f.userID, whey.ID, *whey.Revision, k, h); err != nil {
		t.Fatal(err)
	}
	logged := f.logPortion(t, f.userID, batch.ID, "2026-12-15")
	if len(logged.Entries) != 1 || logged.Entries[0].Food.ID != whey.ID || *logged.Entries[0].EnergyKcal != 120 {
		t.Fatalf("an archived own food still logs from a batch that holds it: %+v", logged.Entries)
	}
	if listed := f.list(t, f.userID).Ready[0]; !listed.Items[0].Available || !listed.Items[0].Food.Archived {
		t.Fatalf("the batch still shows the archived food's values: %+v", listed.Items[0])
	}
}

// A serving the source renamed away still logs by its stored weight, and one
// whose weight the source changed logs at the food's current weight, as a
// saved meal does (spec 028).
func TestPrepLogMatchesServingsByLabel(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 3)
	if _, err := f.pool.Exec(f.ctx, `UPDATE food_catalog SET servings = '[{"label":"1 cup (81 g)","grams":90}]'::jsonb WHERE id=$1`, oats.ID); err != nil {
		t.Skipf("the catalog stores servings another way: %v", err)
	}
	logged := f.logPortion(t, f.userID, batch.ID, "2026-12-14")
	if got := logged.Entries[0].Serving.Grams; got != 90 {
		t.Fatalf("the serving is matched by label and logs at the food's current weight: %v g", got)
	}
	want := int(math.Round(oatsPer.EnergyKcal * 90 / 100))
	if *logged.Entries[0].EnergyKcal != want {
		t.Fatalf("values come from the current facts: %d, want %d", *logged.Entries[0].EnergyKcal, want)
	}
}

func TestPrepAccountDeletionCascadeAndExport(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	whey := f.ownFood(t, f.userID, "Whey")
	breakfast := f.createMeal(t, f.userID, "Breakfast", itemFor(oats, cup, 1), itemFor(whey, scoop, 1.5))
	first := f.addBatch(t, f.userID, breakfast.ID, 5)
	second := f.addBatch(t, f.userID, breakfast.ID, 2)
	f.logPortion(t, f.userID, second.ID, "2026-12-13")

	export, err := NewExportDAO(f.pool).Export(f.ctx, f.userID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	batches := export.Nutrition.PrepBatches
	if len(batches) != 2 || batches[0].Name != "Breakfast" || batches[0].State != "to_cook" || batches[0].Portions != 5 || batches[0].PortionsLeft != 5 || batches[0].CookedAt != nil {
		t.Fatalf("the export lists batches oldest first: %+v", batches)
	}
	if len(batches[0].Items) != 2 || batches[0].Items[0].FoodName != "Oats" || batches[0].Items[1].FoodName != "Whey" || batches[0].Items[1].Amount != 1.5 || batches[0].Items[0].ServingG != 81 {
		t.Fatalf("each batch carries its foods: %+v", batches[0].Items)
	}
	if batches[1].State != "ready" || batches[1].PortionsLeft != 1 || batches[1].CookedAt == nil {
		t.Fatalf("a cooked batch exports its state and count: %+v", batches[1])
	}
	empty, err := NewExportDAO(f.pool).Export(f.ctx, f.newUser(t), time.Now())
	if err != nil || empty.Nutrition.PrepBatches == nil || len(empty.Nutrition.PrepBatches) != 0 {
		t.Fatalf("an athlete with no batches exports an empty list: %v %v", err, empty.Nutrition.PrepBatches)
	}

	// A batch item references the own food, so the order of account deletion
	// matters.
	if err := NewAccountDAO(f.pool).DeleteUserData(f.ctx, f.userID); err != nil {
		t.Fatalf("account deletion with a batch that holds an own food: %v", err)
	}
	if batches, items := f.batchCount(t, f.userID); batches != 0 || items != 0 {
		t.Fatalf("account deletion removes batches: %d batches, %d items", batches, items)
	}
	_ = first

	// Removing the identity alone also clears everything.
	cascaded := f.newUser(t)
	own := f.ownFood(t, cascaded, "Own")
	gone := f.createMeal(t, cascaded, "Gone", itemFor(own, scoop, 1), itemFor(oats, cup, 1))
	f.addBatch(t, cascaded, gone.ID, 3)
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM auth.users WHERE id=$1`, cascaded); err != nil {
		t.Fatalf("deleting the identity cascades through batches, meals, and own foods: %v", err)
	}
	if batches, items := f.batchCount(t, cascaded); batches != 0 || items != 0 {
		t.Fatalf("identity removal cascades: %d batches, %d items", batches, items)
	}
}

func TestPrepDatabaseConstraints(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 3)
	for label, statement := range map[string]string{
		"more left than portions":            `UPDATE prep_batches SET cooked_at=now(), portions_left=4 WHERE id=$1`,
		"a negative count":                   `UPDATE prep_batches SET cooked_at=now(), portions_left=-1 WHERE id=$1`,
		"a batch to cook with portions gone": `UPDATE prep_batches SET portions_left=2 WHERE id=$1`,
		"finished without a finish time":     `UPDATE prep_batches SET cooked_at=now(), portions_left=0 WHERE id=$1`,
		"a finish time with portions left":   `UPDATE prep_batches SET cooked_at=now(), finished_at=now() WHERE id=$1`,
		"31 portions":                        `UPDATE prep_batches SET portions=31, portions_left=31 WHERE id=$1`,
		"an unknown heading":                 `UPDATE prep_batches SET section='brunch' WHERE id=$1`,
		"a blank note":                       `UPDATE prep_batches SET note='' WHERE id=$1`,
		"a revision of zero":                 `UPDATE prep_batches SET revision=0 WHERE id=$1`,
	} {
		if _, err := f.pool.Exec(f.ctx, statement, batch.ID); err == nil {
			t.Errorf("%s must be refused by the database", label)
		}
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO prep_batch_items (id, batch_id, position, serving_label, serving_g, amount) VALUES (gen_random_uuid(), $1, 1, 'x', 10, 1)`, batch.ID); err == nil {
		t.Error("an item with no food must be refused")
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO prep_batch_items (id, batch_id, position, catalog_food_id, serving_label, serving_g, amount) VALUES (gen_random_uuid(), $1, 0, $2, 'x', 10, 1)`, batch.ID, oats.ID); err == nil {
		t.Error("two items at one position must be refused")
	}
}

// Whatever order batches are cooked, logged, corrected, and put back in, the
// count the service keeps equals a plain model of the rules, the batch's
// state follows its data, and the day always equals the sum of its entries
// (SC-002, SC-004).
func TestPrepCountMatchesAModelOverManyOperations(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	dates := []string{}
	for seed := 1; seed <= 6; seed++ {
		// One day per batch keeps each day's totals inside the day's limits.
		date := fmt.Sprintf("2026-12-%02d", seed)
		dates = append(dates, date)
		portions := 1 + seed%5
		batch := f.addBatch(t, f.userID, meal.ID, portions)
		cooked, left, logs := false, portions, 0
		state := uint32(seed * 2654435761)
		next := func(n int) int {
			state = state*1664525 + 1013904223
			return int(state>>16) % n
		}
		for step := range 14 {
			label := fmt.Sprintf("seed %d step %d", seed, step)
			switch next(4) {
			case 0, 1:
				batch = f.logPortion(t, f.userID, batch.ID, date).Batch
				logs++
				cooked = true
				if left > 0 {
					left--
				}
			case 2:
				want := !cooked
				batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Cooked: &want})
				cooked, left = want, portions
			case 3:
				if !cooked {
					portions = 1 + next(model.MaxPrepPortions)
					batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Portions: &portions})
					left = portions
				} else {
					left = next(portions + 1)
					batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: &left})
				}
			}
			if batch.Portions != portions || batch.PortionsLeft != left || (batch.CookedAt != nil) != cooked {
				t.Fatalf("%s: batch %d/%d cooked=%v, model %d/%d cooked=%v", label, batch.PortionsLeft, batch.Portions, batch.CookedAt != nil, left, portions, cooked)
			}
			if batch.State != model.PrepState(batch.CookedAt, batch.PortionsLeft) || (batch.FinishedAt != nil) != (batch.State == model.PrepBatchFinished) {
				t.Fatalf("%s: state %q does not follow the data: %+v", label, batch.State, batch)
			}
		}
		// Finish it so the next seed's batch has room under the limit.
		if batch.State != model.PrepBatchFinished {
			if batch.CookedAt == nil {
				batch = f.change(t, f.userID, batch, model.ChangePrepBatchRequest{Cooked: boolPtr(true)})
			}
			f.change(t, f.userID, batch, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(0)})
		}
		_ = logs
	}
	for _, date := range dates {
		if day := f.day(t, f.userID, date); len(day.Entries) > 0 {
			assertDayIsSumOfEntries(t, day)
		}
	}
	list := f.list(t, f.userID)
	if len(list.Finished) != 6 || len(list.ToCook)+len(list.Ready) != 0 {
		t.Fatalf("every batch ended finished: %d finished, %d open", len(list.Finished), len(list.ToCook)+len(list.Ready))
	}
	for i := 1; i < len(list.Finished); i++ {
		if list.Finished[i].FinishedAt.After(*list.Finished[i-1].FinishedAt) {
			t.Fatal("finished batches are listed newest first")
		}
	}
}

func TestPrepListShowsOnlyTheTenNewestFinished(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meal := f.createMeal(t, f.userID, "Oats", itemFor(oats, cup, 1))
	var last *model.PrepBatch
	for range model.FinishedPrepBatchesShown + 2 {
		batch := f.addBatch(t, f.userID, meal.ID, 1)
		last = f.logPortion(t, f.userID, batch.ID, "2026-12-11").Batch
	}
	list := f.list(t, f.userID)
	if len(list.Finished) != model.FinishedPrepBatchesShown || list.Finished[0].ID != last.ID {
		t.Fatalf("the ten newest finished batches, newest first: %d", len(list.Finished))
	}
	if batches, _ := f.batchCount(t, f.userID); batches != model.FinishedPrepBatchesShown+2 {
		t.Fatalf("older finished batches are kept, only not listed: %d", batches)
	}
}

// A batch stores no values: it shows whatever its foods say now. A food whose
// facts cannot be shown makes the batch unloggable, and a refused log writes
// nothing and moves no count (FR-005, FR-009, SC-003).
func TestPrepBatchFollowsFoodFactsAndRefusesAnUnavailableItemWhole(t *testing.T) {
	f := newPrepFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	whey := f.ownFood(t, f.userID, "Whey")
	meal := f.createMeal(t, f.userID, "Shake", itemFor(oats, cup, 1), itemFor(whey, scoop, 1))
	batch := f.addBatch(t, f.userID, meal.ID, 3)
	if *batch.Items[1].EnergyKcal != 120 {
		t.Fatalf("whey starts at 120 kcal a scoop: %+v", batch.Items[1])
	}

	// The athlete corrects the food: the batch follows without being changed.
	if _, err := f.pool.Exec(f.ctx, `UPDATE user_foods SET energy_kcal=150, protein_g=30 WHERE id=$1`, whey.ID); err != nil {
		t.Fatal(err)
	}
	listed := f.list(t, f.userID).ToCook[0]
	if *listed.Items[1].EnergyKcal != 150 || *listed.Items[1].ProteinG != 30 || listed.Revision != 1 {
		t.Fatalf("a batch shows its food's current facts: %+v", listed.Items[1])
	}
	if listed.Totals.EnergyKcal != *listed.Items[0].EnergyKcal+150 {
		t.Fatalf("totals follow too: %+v", listed.Totals)
	}
	const date = "2026-12-10"
	if got := *f.logPortion(t, f.userID, batch.ID, date).Entries[1].EnergyKcal; got != 150 {
		t.Fatalf("a portion logs the facts of that moment: %d", got)
	}

	// 150 kcal in a 1 g serving is not a real food: its facts are not shown.
	if _, err := f.pool.Exec(f.ctx, `UPDATE user_foods SET serving_g=1 WHERE id=$1`, whey.ID); err != nil {
		t.Fatal(err)
	}
	listed = f.list(t, f.userID).Ready[0]
	if listed.Items[1].Available || listed.Items[1].EnergyKcal != nil || listed.Totals != nil || !listed.Items[0].Available {
		t.Fatalf("an unavailable item has no values and the batch no totals: %+v", listed)
	}
	before := f.day(t, f.userID, date)
	k, h := f.key("prep-log")
	_, _, err := f.prep.LogPortion(f.ctx, f.userID, batch.ID, date, nil, time.Now(), k, h)
	wantItemFault(t, "a batch with an unavailable food", err, 1)
	after := f.day(t, f.userID, date)
	if len(after.Entries) != len(before.Entries) || after.Day.Revision != before.Day.Revision {
		t.Fatalf("a refused log writes nothing: %d→%d entries", len(before.Entries), len(after.Entries))
	}
	if kept := f.list(t, f.userID).Ready[0]; kept.PortionsLeft != 2 || kept.Revision != listed.Revision {
		t.Fatalf("a refused log moves no count: %+v", kept)
	}
	// The batch can still be corrected and removed.
	f.change(t, f.userID, &listed, model.ChangePrepBatchRequest{PortionsLeft: intPtrPrep(0)})
}
