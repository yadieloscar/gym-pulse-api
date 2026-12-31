//go:build integration

package dao

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type prepDraftFixture struct {
	*prepFixture
	ledger PrepDraftDAO
	accept PrepAcceptDAO
}

func newPrepDraftFixture(t *testing.T) *prepDraftFixture {
	t.Helper()
	base := newPrepFixture(t)
	return &prepDraftFixture{prepFixture: base, ledger: NewPrepDraftDAO(base.pool, 2*time.Minute), accept: NewPrepAcceptDAO(base.pool)}
}

func (f *prepDraftFixture) ledgerRows(t *testing.T, userID uuid.UUID) map[string]int {
	t.Helper()
	rows, err := f.pool.Query(f.ctx, `SELECT status, count(*) FROM prep_draft_generations WHERE user_id=$1 GROUP BY status`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			t.Fatal(err)
		}
		out[status] = n
	}
	return out
}

func TestPrepDraftLedgerEnforcesTheDailyLimit(t *testing.T) {
	f := newPrepDraftFixture(t)
	const limit = 3
	for i := 1; i <= limit; i++ {
		id, used, err := f.ledger.Reserve(f.ctx, f.userID, "2026-12-30", limit, "m")
		if err != nil || id == uuid.Nil || used != i {
			t.Fatalf("reservation %d: id=%v used=%d err=%v", i, id, used, err)
		}
		if err := f.ledger.Complete(f.ctx, id, PrepDraftSucceeded); err != nil {
			t.Fatal(err)
		}
	}
	id, used, err := f.ledger.Reserve(f.ctx, f.userID, "2026-12-30", limit, "m")
	if err != nil || id != uuid.Nil || used != limit {
		t.Fatalf("a full day: id=%v used=%d err=%v", id, used, err)
	}
	if n, err := f.ledger.CountToday(f.ctx, f.userID, "2026-12-30"); err != nil || n != limit {
		t.Fatalf("count = %d, %v", n, err)
	}
	// Another day, and another athlete, start from nothing.
	if id, used, err := f.ledger.Reserve(f.ctx, f.userID, "2026-12-31", limit, "m"); err != nil || id == uuid.Nil || used != 1 {
		t.Fatalf("the next day: id=%v used=%d err=%v", id, used, err)
	}
	other := f.newUser(t)
	if n, err := f.ledger.CountToday(f.ctx, other, "2026-12-30"); err != nil || n != 0 {
		t.Fatalf("another athlete's count = %d, %v", n, err)
	}
	if id, used, err := f.ledger.Reserve(f.ctx, other, "2026-12-30", limit, "m"); err != nil || id == uuid.Nil || used != 1 {
		t.Fatalf("another athlete: id=%v used=%d err=%v", id, used, err)
	}
}

func TestPrepDraftLedgerCountsOnlyDraftsThatWereWritten(t *testing.T) {
	f := newPrepDraftFixture(t)
	const day, limit = "2026-12-30", 2
	// A failed call gives its slot back.
	failed, _, err := f.ledger.Reserve(f.ctx, f.userID, day, limit, "m")
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := f.ledger.CountToday(f.ctx, f.userID, day); n != 1 {
		t.Fatalf("a call in flight holds its slot: %d", n)
	}
	if err := f.ledger.Complete(f.ctx, failed, PrepDraftFailed); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.ledger.CountToday(f.ctx, f.userID, day); n != 0 {
		t.Fatalf("a failed call does not count: %d", n)
	}
	// A settled row is never settled again.
	if err := f.ledger.Complete(f.ctx, failed, PrepDraftSucceeded); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.ledger.CountToday(f.ctx, f.userID, day); n != 0 {
		t.Fatalf("a failed row was turned into a success: %d", n)
	}
	// A reservation whose call never came back stops counting after the window.
	stale, _, err := f.ledger.Reserve(f.ctx, f.userID, day, limit, "m")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE prep_draft_generations SET created_at = now() - interval '3 minutes' WHERE id=$1`, stale); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.ledger.CountToday(f.ctx, f.userID, day); n != 0 {
		t.Fatalf("a stale reservation still counts: %d", n)
	}
	// A success counts however old it is.
	done, _, err := f.ledger.Reserve(f.ctx, f.userID, day, limit, "claude-test")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ledger.Complete(f.ctx, done, PrepDraftSucceeded); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `UPDATE prep_draft_generations SET created_at = now() - interval '10 hours' WHERE id=$1`, done); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.ledger.CountToday(f.ctx, f.userID, day); n != 1 {
		t.Fatalf("count = %d, want the one success", n)
	}
	if rows := f.ledgerRows(t, f.userID); rows["failed"] != 1 || rows["pending"] != 1 || rows["succeeded"] != 1 {
		t.Fatalf("rows = %v", rows)
	}
	var modelID string
	var completed *time.Time
	if err := f.pool.QueryRow(f.ctx, `SELECT model, completed_at FROM prep_draft_generations WHERE id=$1`, done).Scan(&modelID, &completed); err != nil || modelID != "claude-test" || completed == nil {
		t.Fatalf("row: model %q, completed %v, %v", modelID, completed, err)
	}
}

func TestPrepDraftLedgerSerialisesConcurrentReservations(t *testing.T) {
	f := newPrepDraftFixture(t)
	const limit, callers = 4, 12
	var wg sync.WaitGroup
	results := make(chan uuid.UUID, callers)
	failures := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, _, err := f.ledger.Reserve(f.ctx, f.userID, "2026-12-30", limit, "m")
			if err != nil {
				failures <- err
				return
			}
			results <- id
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	granted := 0
	for id := range results {
		if id != uuid.Nil {
			granted++
		}
	}
	if granted != limit {
		t.Fatalf("%d of %d concurrent callers were given a slot, want %d", granted, callers, limit)
	}
}

func TestPrepDraftLedgerConstraintsAndDeletion(t *testing.T) {
	f := newPrepDraftFixture(t)
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO prep_draft_generations (id, user_id, local_date, status, model) VALUES ($1,$2,'2026-12-30','done','m')`, uuid.New(), f.userID); err == nil {
		t.Fatal("an unknown status was stored")
	}
	if _, err := f.pool.Exec(f.ctx, `INSERT INTO prep_draft_generations (id, user_id, local_date, model) VALUES ($1,$2,'2026-12-30','m')`, uuid.New(), uuid.New()); err == nil {
		t.Fatal("a row for no athlete was stored")
	}
	if _, _, err := f.ledger.Reserve(f.ctx, f.userID, "2026-12-30", 5, "m"); err != nil {
		t.Fatal(err)
	}
	if err := NewAccountDAO(f.pool).DeleteUserData(f.ctx, f.userID); err != nil {
		t.Fatal(err)
	}
	if rows := f.ledgerRows(t, f.userID); len(rows) != 0 {
		t.Fatalf("account deletion left ledger rows: %v", rows)
	}
	cascaded := f.newUser(t)
	if _, _, err := f.ledger.Reserve(f.ctx, cascaded, "2026-12-30", 5, "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(f.ctx, `DELETE FROM auth.users WHERE id=$1`, cascaded); err != nil {
		t.Fatal(err)
	}
	if rows := f.ledgerRows(t, cascaded); len(rows) != 0 {
		t.Fatalf("identity removal left ledger rows: %v", rows)
	}
}

func draftMeal(name string, portions int, items ...model.MealItemInput) model.AcceptPrepDraftMeal {
	return model.AcceptPrepDraftMeal{Name: name, Items: items, Portions: portions}
}

func TestAcceptDraftSavesEachMealAndItsBatchTogether(t *testing.T) {
	f := newPrepDraftFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	whey := f.ownFood(t, f.userID, "Whey")
	lunch := model.MealSectionLunch
	note := "Keeps 4 days."
	first := draftMeal("Oat bowl", 5, itemFor(oats, cup, 1), itemFor(whey, scoop, 1.5))
	first.Section, first.Note = &lunch, &note
	second := draftMeal("Plain oats", 3, itemFor(oats, model.GramsOnlyServing(120), 1))
	k, h := f.key("accept")
	accepted, err := f.accept.AcceptDraft(f.ctx, f.userID, []model.AcceptPrepDraftMeal{first, second}, k, h)
	if err != nil {
		t.Fatal(err)
	}
	if len(accepted.Meals) != 2 || len(accepted.Batches) != 2 {
		t.Fatalf("accepted = %+v", accepted)
	}
	meal, batch := accepted.Meals[0], accepted.Batches[0]
	if meal.Name != "Oat bowl" || meal.Section == nil || *meal.Section != lunch || len(meal.Items) != 2 || meal.Revision != 1 {
		t.Fatalf("meal = %+v", meal)
	}
	if batch.Name != "Oat bowl" || batch.Portions != 5 || batch.PortionsLeft != 5 || batch.State != model.PrepBatchToCook || batch.Note == nil || *batch.Note != note || batch.Section == nil || *batch.Section != lunch || batch.CookedAt != nil {
		t.Fatalf("batch = %+v", batch)
	}
	if batch.SourceMealID == nil || *batch.SourceMealID != meal.ID {
		t.Fatalf("the batch does not point at its meal: %v", batch.SourceMealID)
	}
	if len(batch.Items) != 2 || batch.Items[0].Food.ID != oats.ID || batch.Items[1].Food.ID != whey.ID || batch.Items[1].Amount != 1.5 || batch.Items[1].Serving.Label != "1 scoop" || batch.Items[1].BatchAmount != 7.5 {
		t.Fatalf("batch items = %+v", batch.Items)
	}
	// The batch's totals describe one portion: the meal's own totals.
	if batch.Totals == nil || meal.Totals == nil || *batch.Totals != *meal.Totals {
		t.Fatalf("one portion %+v, meal %+v", batch.Totals, meal.Totals)
	}
	if got := accepted.Batches[1]; got.Portions != 3 || got.Note != nil || got.Section != nil || len(got.Items) != 1 || got.Items[0].Serving.Grams != 120 {
		t.Fatalf("second batch = %+v", got)
	}

	// What was answered is what the lists now show.
	list := f.list(t, f.userID)
	if len(list.ToCook) != 2 || len(list.Shopping) != 2 {
		t.Fatalf("list = %d to cook, %d to buy", len(list.ToCook), len(list.Shopping))
	}
	meals, err := f.meals.ListMeals(f.ctx, f.userID)
	if err != nil || len(meals) != 2 {
		t.Fatalf("saved meals: %d, %v", len(meals), err)
	}
	// An accepted batch is an ordinary batch: it cooks and logs like any other.
	cooked := f.change(t, f.userID, &accepted.Batches[0], model.ChangePrepBatchRequest{Cooked: boolPtr(true)})
	if cooked.State != model.PrepBatchReady {
		t.Fatalf("state = %s", cooked.State)
	}
	if logged := f.logPortion(t, f.userID, cooked.ID, "2026-12-30"); logged.Batch.PortionsLeft != 4 || len(logged.Entries) != 2 {
		t.Fatalf("logged = %+v", logged)
	}
}

func TestAcceptDraftNumbersATakenName(t *testing.T) {
	f := newPrepDraftFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	item := itemFor(oats, cup, 1)
	f.createMeal(t, f.userID, "chicken BOWL", item)
	accept := func(meals ...model.AcceptPrepDraftMeal) []string {
		t.Helper()
		k, h := f.key("accept")
		accepted, err := f.accept.AcceptDraft(f.ctx, f.userID, meals, k, h)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for i, meal := range accepted.Meals {
			if accepted.Batches[i].Name != meal.Name {
				t.Fatalf("batch %q is not named for its meal %q", accepted.Batches[i].Name, meal.Name)
			}
			names = append(names, meal.Name)
		}
		return names
	}
	// Names compare without case; two meals of one draft with the same name both land.
	if got := accept(draftMeal("Chicken bowl", 5, item), draftMeal("Chicken bowl", 5, item), draftMeal("Rice bowl", 5, item)); strings.Join(got, "|") != "Chicken bowl 2|Chicken bowl 3|Rice bowl" {
		t.Fatalf("names = %v", got)
	}
	if got := accept(draftMeal("Chicken bowl", 2, item)); got[0] != "Chicken bowl 4" {
		t.Fatalf("names = %v", got)
	}
	// A name at the limit is shortened to make room for the number.
	long := strings.Repeat("abcdefghij", 6)
	if got := accept(draftMeal(long, 2, item)); got[0] != long {
		t.Fatalf("names = %v", got)
	}
	if got := accept(draftMeal(long, 2, item)); got[0] != long[:58]+" 2" {
		t.Fatalf("names = %v", got)
	}
	// Another athlete's names take nothing.
	other := f.newUser(t)
	k, h := f.key("accept")
	accepted, err := f.accept.AcceptDraft(f.ctx, other, []model.AcceptPrepDraftMeal{draftMeal("Chicken bowl", 5, item)}, k, h)
	if err != nil || accepted.Meals[0].Name != "Chicken bowl" {
		t.Fatalf("another athlete: %v, %v", accepted, err)
	}
}

func TestAcceptDraftReplaysOnceAndRefusesAnotherDraftUnderTheSameKey(t *testing.T) {
	f := newPrepDraftFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	meals := []model.AcceptPrepDraftMeal{draftMeal("Oat bowl", 5, itemFor(oats, cup, 1))}
	k, h := f.key("accept")
	first, err := f.accept.AcceptDraft(f.ctx, f.userID, meals, k, h)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.accept.AcceptDraft(f.ctx, f.userID, meals, k, h)
	if err != nil || again.Meals[0].ID != first.Meals[0].ID || again.Batches[0].ID != first.Batches[0].ID || again.Meals[0].Name != "Oat bowl" {
		t.Fatalf("replay = %+v, %v", again, err)
	}
	if meals, _ := f.mealCount(t, f.userID); meals != 1 {
		t.Fatalf("a replay saved again: %d meals", meals)
	}
	if batches, items := f.batchCount(t, f.userID); batches != 1 || items != 1 {
		t.Fatalf("a replay added again: %d batches, %d items", batches, items)
	}
	// The replay answers what was first answered, even after the batch moved on.
	f.change(t, f.userID, &first.Batches[0], model.ChangePrepBatchRequest{Cooked: boolPtr(true)})
	if again, err := f.accept.AcceptDraft(f.ctx, f.userID, meals, k, h); err != nil || again.Batches[0].State != model.PrepBatchToCook {
		t.Fatalf("replay after a change = %+v, %v", again, err)
	}
	var conflict *model.ConflictError
	if _, err := f.accept.AcceptDraft(f.ctx, f.userID, meals, k, "another-hash"); !errors.As(err, &conflict) {
		t.Fatalf("the same key with another draft: %v", err)
	}
	// The key is the athlete's own: another athlete may use the same one.
	other := f.newUser(t)
	if accepted, err := f.accept.AcceptDraft(f.ctx, other, meals, k, h); err != nil || accepted.Meals[0].ID == first.Meals[0].ID {
		t.Fatalf("another athlete under the same key: %v, %v", accepted, err)
	}

	// Two requests at once under one key save once.
	k2, h2 := f.key("accept")
	var wg sync.WaitGroup
	ids := make(chan uuid.UUID, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			accepted, err := f.accept.AcceptDraft(f.ctx, f.userID, []model.AcceptPrepDraftMeal{draftMeal("Twice", 2, itemFor(oats, cup, 1))}, k2, h2)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- accepted.Batches[0].ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[uuid.UUID]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("%d batches were made for one key", len(seen))
	}
}

func TestAcceptDraftIsAllOrNothing(t *testing.T) {
	f := newPrepDraftFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	good := draftMeal("Good", 5, itemFor(oats, cup, 1))
	stranger := f.newUser(t)
	foreign := f.ownFood(t, stranger, "Not yours")
	archived := f.ownFood(t, f.userID, "Old whey")
	k, h := f.key("archive")
	if _, err := f.foods.ArchiveUserFood(f.ctx, f.userID, archived.ID, *archived.Revision, k, h); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		meal  model.AcceptPrepDraftMeal
		index int
	}{
		"a food that does not exist": {draftMeal("Bad", 2, itemFor(oats, cup, 1), model.MealItemInput{Food: model.FoodRef{ID: uuid.New()}, Serving: cup, Amount: 1}), 1},
		"another athlete's own food": {draftMeal("Bad", 2, itemFor(foreign, scoop, 1)), 0},
		"an archived own food":       {draftMeal("Bad", 2, itemFor(oats, cup, 1), itemFor(oats, cup, 1), itemFor(archived, scoop, 1)), 2},
		"a serving the food lacks":   {draftMeal("Bad", 2, itemFor(oats, model.Serving{Label: "1 bucket", Grams: 900}, 1)), 0},
	}
	for name, c := range cases {
		k, h := f.key("accept")
		_, err := f.accept.AcceptDraft(f.ctx, f.userID, []model.AcceptPrepDraftMeal{good, good, c.meal}, k, h)
		var validation *model.ValidationError
		if !errors.As(err, &validation) || validation.Field != "meals" || validation.Meal == nil || *validation.Meal != 2 || validation.Index == nil || *validation.Index != c.index {
			t.Errorf("%s: error = %v (%+v)", name, err, validation)
		}
		// The two good meals before it are not kept.
		if meals, items := f.mealCount(t, f.userID); meals != 0 || items != 0 {
			t.Fatalf("%s: %d meals and %d items were kept", name, meals, items)
		}
		if batches, items := f.batchCount(t, f.userID); batches != 0 || items != 0 {
			t.Fatalf("%s: %d batches and %d items were kept", name, batches, items)
		}
		// The key was not spent: the corrected draft goes through under it.
		if accepted, err := f.accept.AcceptDraft(f.ctx, f.userID, []model.AcceptPrepDraftMeal{good}, k, "corrected-"+h); err != nil || len(accepted.Batches) != 1 {
			t.Fatalf("%s: the corrected draft: %v", name, err)
		}
		if err := NewAccountDAO(f.pool).DeleteUserData(f.ctx, f.userID); err != nil {
			t.Fatal(err)
		}
		archived = f.ownFood(t, f.userID, "Old whey")
		k, h = f.key("archive")
		if _, err := f.foods.ArchiveUserFood(f.ctx, f.userID, archived.ID, *archived.Revision, k, h); err != nil {
			t.Fatal(err)
		}
		cases["an archived own food"].meal.Items[2] = itemFor(archived, scoop, 1)
	}
}

func TestAcceptDraftLimitsAreJudgedForTheWholeDraft(t *testing.T) {
	f := newPrepDraftFixture(t)
	oats := f.catalogFood(t, "Oats", oatsPer, cup)
	item := itemFor(oats, cup, 1)
	draft := func(n int, prefix string) []model.AcceptPrepDraftMeal {
		meals := []model.AcceptPrepDraftMeal{}
		for i := range n {
			meals = append(meals, draftMeal(fmt.Sprintf("%s %d", prefix, i), 2, item))
		}
		return meals
	}
	// 18 open batches: a draft of two fits, a draft of three does not.
	for i := range 18 {
		meal := f.createMeal(t, f.userID, fmt.Sprintf("Meal %d", i), item)
		f.addBatch(t, f.userID, meal.ID, 2)
	}
	k, h := f.key("accept")
	var batchLimit *model.PrepBatchLimitError
	if _, err := f.accept.AcceptDraft(f.ctx, f.userID, draft(3, "Over"), k, h); !errors.As(err, &batchLimit) || batchLimit.Limit != model.MaxOpenPrepBatches {
		t.Fatalf("three more batches at 18: %v", err)
	}
	if meals, _ := f.mealCount(t, f.userID); meals != 18 {
		t.Fatalf("a refused draft kept meals: %d", meals)
	}
	if batches, _ := f.batchCount(t, f.userID); batches != 18 {
		t.Fatalf("a refused draft kept batches: %d", batches)
	}
	k, h = f.key("accept")
	if _, err := f.accept.AcceptDraft(f.ctx, f.userID, draft(2, "Fits"), k, h); err != nil {
		t.Fatalf("two more batches at 18: %v", err)
	}
	// Finished batches leave room again.
	if _, err := f.pool.Exec(f.ctx, `UPDATE prep_batches SET cooked_at=now(), portions_left=0, finished_at=now() WHERE user_id=$1`, f.userID); err != nil {
		t.Fatal(err)
	}
	// 20 saved meals so far; fill to 48: a draft of two fits, of three does not.
	for i := 20; i < 48; i++ {
		f.createMeal(t, f.userID, fmt.Sprintf("Meal %d", i), item)
	}
	k, h = f.key("accept")
	var mealLimit *model.SavedMealLimitError
	if _, err := f.accept.AcceptDraft(f.ctx, f.userID, draft(3, "Too many"), k, h); !errors.As(err, &mealLimit) || mealLimit.Limit != model.MaxSavedMeals {
		t.Fatalf("three more meals at 48: %v", err)
	}
	k, h = f.key("accept")
	if _, err := f.accept.AcceptDraft(f.ctx, f.userID, draft(2, "Last"), k, h); err != nil {
		t.Fatalf("two more meals at 48: %v", err)
	}
	if meals, _ := f.mealCount(t, f.userID); meals != model.MaxSavedMeals {
		t.Fatalf("%d saved meals", meals)
	}
}
