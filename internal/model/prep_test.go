package model

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
)

func prepTestFood(name string, energy, protein, carbs, fat float64) Food {
	return Food{ID: uuid.New(), Source: FoodSourceUSDA, Name: name, Servings: []Serving{{Label: "100 g", Grams: 100}}, Per100g: Per100g{EnergyKcal: energy, ProteinG: protein, CarbsG: carbs, FatG: fat}}
}

func prepTestBatch(portions, left int, cooked bool, items ...SavedMealItem) PrepBatch {
	batch := PrepBatch{ID: uuid.New(), Name: "Chicken and rice", Portions: portions, PortionsLeft: left}
	if cooked {
		at := time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC)
		batch.CookedAt = &at
	}
	batch.SetItems(items)
	return batch
}

func TestPrepStateFollowsTheData(t *testing.T) {
	at := time.Now()
	cases := []struct {
		cooked *time.Time
		left   int
		want   PrepBatchState
	}{
		{nil, 5, PrepBatchToCook},
		{nil, 0, PrepBatchToCook},
		{&at, 3, PrepBatchReady},
		{&at, 1, PrepBatchReady},
		{&at, 0, PrepBatchFinished},
	}
	for _, c := range cases {
		if got := PrepState(c.cooked, c.left); got != c.want {
			t.Errorf("PrepState(cooked=%v, left=%d) = %q, want %q", c.cooked != nil, c.left, got, c.want)
		}
	}
}

func TestPrepBatchSetItemsDescribesOnePortionAndTheWholeBatch(t *testing.T) {
	chicken := prepTestFood("Chicken breast", 165, 31, 0, 3.6)
	rice := prepTestFood("Rice, cooked", 130, 2.7, 28.2, 0.3)
	batch := prepTestBatch(5, 5, false,
		NewSavedMealItem(chicken, Serving{Label: "100 g", Grams: 100}, 1.5),
		NewSavedMealItem(rice, Serving{Label: "1 cup", Grams: 158}, 1),
	)
	if batch.State != PrepBatchToCook {
		t.Fatalf("state = %q", batch.State)
	}
	if got := batch.Items[0]; got.BatchAmount != 7.5 || got.BatchGrams != 750 {
		t.Fatalf("chicken for the batch = %v x, %v g; want 7.5 x, 750 g", got.BatchAmount, got.BatchGrams)
	}
	if got := batch.Items[1]; got.BatchAmount != 5 || got.BatchGrams != 790 {
		t.Fatalf("rice for the batch = %v x, %v g; want 5 x, 790 g", got.BatchAmount, got.BatchGrams)
	}
	// One portion: 165 x 1.5 = 248 kcal (rounded) and 130 x 1.58 = 205.
	if batch.Totals == nil || batch.Totals.EnergyKcal != 248+205 {
		t.Fatalf("totals = %+v, want 453 kcal for one portion", batch.Totals)
	}
	if *batch.Items[0].EnergyKcal != 248 || *batch.Items[0].ProteinG != 46.5 {
		t.Fatalf("item values are one portion's: %+v", batch.Items[0])
	}
	if len(batch.PortionItems()) != 2 || batch.PortionItems()[1].Food.ID != rice.ID {
		t.Fatal("PortionItems returns the items in order")
	}
}

func TestPrepBatchWithAnUnavailableFoodHasNoTotals(t *testing.T) {
	bad := prepTestFood("Broken", 2000, 0, 0, 0)
	batch := prepTestBatch(2, 2, false, NewSavedMealItem(bad, Serving{Label: "100 g", Grams: 100}, 1))
	if batch.Totals != nil || batch.Items[0].Available || batch.Items[0].EnergyKcal != nil {
		t.Fatalf("an implausible food gives no values: %+v", batch.Items[0])
	}
	if batch.Items[0].BatchGrams != 200 {
		t.Fatal("the weight for the batch is still known")
	}
}

func TestPrepBatchWithNoItemsHasEmptyLists(t *testing.T) {
	batch := prepTestBatch(1, 1, false)
	if batch.Items == nil || len(batch.Items) != 0 {
		t.Fatal("items is an empty list, never nil")
	}
}

func TestPrepShoppingSumsTheBatches(t *testing.T) {
	chicken := prepTestFood("Chicken breast", 165, 31, 0, 3.6)
	rice := prepTestFood("Rice, cooked", 130, 2.7, 28.2, 0.3)
	broccoli := prepTestFood("Broccoli", 34, 2.8, 6.6, 0.4)
	hundred := Serving{Label: "100 g", Grams: 100}
	cup := Serving{Label: "1 cup", Grams: 158}
	lunch := prepTestBatch(5, 5, false,
		NewSavedMealItem(chicken, hundred, 1.5),
		NewSavedMealItem(rice, cup, 1),
	)
	dinner := prepTestBatch(4, 4, false,
		NewSavedMealItem(chicken, hundred, 2),
		NewSavedMealItem(rice, hundred, 1.2),
		NewSavedMealItem(broccoli, hundred, 0.85),
	)
	lines := PrepShopping([]PrepBatch{lunch, dinner})
	if len(lines) != 3 {
		t.Fatalf("one line per food, got %d", len(lines))
	}
	if lines[0].Food.ID != broccoli.ID || lines[1].Food.ID != chicken.ID || lines[2].Food.ID != rice.ID {
		t.Fatalf("lines are ordered by food name: %q, %q, %q", lines[0].Food.Name, lines[1].Food.Name, lines[2].Food.Name)
	}
	// Chicken: 100 x 1.5 x 5 + 100 x 2 x 4 = 1550 g, the same serving both times.
	if lines[1].Grams != 1550 || lines[1].Serving == nil || *lines[1].Serving != hundred || *lines[1].Servings != 15.5 {
		t.Fatalf("chicken = %+v", lines[1])
	}
	// Rice: 158 x 1 x 5 + 100 x 1.2 x 4 = 1270 g, two servings, so no count.
	if lines[2].Grams != 1270 || lines[2].Serving != nil || lines[2].Servings != nil {
		t.Fatalf("rice = %+v", lines[2])
	}
	// Broccoli: 100 x 0.85 x 4 = 340 g.
	if lines[0].Grams != 340 || *lines[0].Servings != 3.4 {
		t.Fatalf("broccoli = %+v", lines[0])
	}
}

// Every line is the sum over the batches of weight times amount times
// portions for that food, whatever the batches hold (SC-005).
func TestPrepShoppingEqualsTheSumForManyBatches(t *testing.T) {
	foods := []Food{prepTestFood("A", 100, 10, 10, 1), prepTestFood("B", 200, 5, 30, 2), prepTestFood("C", 50, 1, 2, 0)}
	servings := []Serving{{Label: "100 g", Grams: 100}, {Label: "1 tub", Grams: 170}, {Label: "1 slice", Grams: 28.4}}
	for seed := range 60 {
		want := map[uuid.UUID]float64{}
		var batches []PrepBatch
		for b := range 1 + seed%5 {
			portions := 1 + (seed*7+b*3)%MaxPrepPortions
			var items []SavedMealItem
			for i := range 1 + (seed+b)%3 {
				food := foods[(seed+b+i)%len(foods)]
				serving := servings[(seed*3+i)%len(servings)]
				amount := 0.25 * float64(1+(seed+i*5)%12)
				items = append(items, NewSavedMealItem(food, serving, amount))
				want[food.ID] += serving.Grams * amount * float64(portions)
			}
			batches = append(batches, prepTestBatch(portions, portions, false, items...))
		}
		lines := PrepShopping(batches)
		if len(lines) != len(want) {
			t.Fatalf("seed %d: %d lines for %d foods", seed, len(lines), len(want))
		}
		for _, line := range lines {
			if math.Abs(line.Grams-want[line.Food.ID]) > 0.05 {
				t.Fatalf("seed %d: %s = %v g, want %v", seed, line.Food.Name, line.Grams, want[line.Food.ID])
			}
		}
	}
}

func TestPrepShoppingOfNothingIsAnEmptyList(t *testing.T) {
	if lines := PrepShopping(nil); lines == nil || len(lines) != 0 {
		t.Fatal("no batches gives an empty list, never nil")
	}
}

func TestPrepShoppingOrdersSameNamesById(t *testing.T) {
	a, b := prepTestFood("Oats", 380, 13, 60, 7), prepTestFood("Oats", 380, 13, 60, 7)
	if a.ID.String() > b.ID.String() {
		a, b = b, a
	}
	serving := Serving{Label: "100 g", Grams: 100}
	lines := PrepShopping([]PrepBatch{prepTestBatch(1, 1, false, NewSavedMealItem(b, serving, 1), NewSavedMealItem(a, serving, 1))})
	if lines[0].Food.ID != a.ID {
		t.Fatal("two foods with one name are ordered by id")
	}
}

func TestNewPrepListSortsByStateAndCountsOnlyBatchesToCook(t *testing.T) {
	chicken := prepTestFood("Chicken breast", 165, 31, 0, 3.6)
	item := NewSavedMealItem(chicken, Serving{Label: "100 g", Grams: 100}, 1)
	toCook := prepTestBatch(3, 3, false, item)
	ready := prepTestBatch(5, 2, true, item)
	secondToCook := prepTestBatch(2, 2, false, item)
	done := prepTestBatch(4, 0, true, item)
	list := NewPrepList([]PrepBatch{toCook, ready, secondToCook}, []PrepBatch{done})
	if len(list.ToCook) != 2 || list.ToCook[0].ID != toCook.ID || list.ToCook[1].ID != secondToCook.ID {
		t.Fatalf("to cook keeps the order it arrived in: %+v", list.ToCook)
	}
	if len(list.Ready) != 1 || list.Ready[0].ID != ready.ID || len(list.Finished) != 1 || list.Finished[0].ID != done.ID {
		t.Fatal("ready and finished hold their batches")
	}
	// Only the two batches to cook count: 100 x (3 + 2) = 500 g.
	if len(list.Shopping) != 1 || list.Shopping[0].Grams != 500 {
		t.Fatalf("shopping = %+v, want one line of 500 g", list.Shopping)
	}
	if list.Drafts.Enabled || list.Drafts.ResetsAt != nil {
		t.Fatal("drafts are off unless the service turns them on")
	}
}

func TestNewPrepListOfNothingHasEmptyLists(t *testing.T) {
	list := NewPrepList(nil, nil)
	if list.ToCook == nil || list.Ready == nil || list.Finished == nil || list.Shopping == nil {
		t.Fatal("every list is empty, never nil")
	}
}

func TestApplyPrepBatchChange(t *testing.T) {
	yes, no := true, false
	note := "Roast at 200 C"
	cases := []struct {
		name          string
		portions      int
		left          int
		cooked        bool
		req           ChangePrepBatchRequest
		wantField     string
		wantPortions  int
		wantLeft      int
		wantCooked    bool
		wantFinished  bool
		wantReopens   bool
		wantNoteValue *string
	}{
		{name: "cook a batch", portions: 5, left: 5, req: ChangePrepBatchRequest{Cooked: &yes}, wantPortions: 5, wantLeft: 5, wantCooked: true},
		{name: "cooking a cooked batch keeps its count", portions: 5, left: 2, cooked: true, req: ChangePrepBatchRequest{Cooked: &yes}, wantPortions: 5, wantLeft: 2, wantCooked: true},
		{name: "back to cook restores every portion", portions: 5, left: 2, cooked: true, req: ChangePrepBatchRequest{Cooked: &no}, wantPortions: 5, wantLeft: 5},
		{name: "a finished batch back to cook reopens", portions: 5, left: 0, cooked: true, req: ChangePrepBatchRequest{Cooked: &no}, wantPortions: 5, wantLeft: 5, wantReopens: true},
		{name: "portions while to cook", portions: 5, left: 5, req: ChangePrepBatchRequest{Portions: intPtr(6)}, wantPortions: 6, wantLeft: 6},
		{name: "portions on a cooked batch", portions: 5, left: 5, cooked: true, req: ChangePrepBatchRequest{Portions: intPtr(6)}, wantField: "portions"},
		{name: "portions out of range", portions: 5, left: 5, req: ChangePrepBatchRequest{Portions: intPtr(31)}, wantField: "portions"},
		{name: "portions of zero", portions: 5, left: 5, req: ChangePrepBatchRequest{Portions: intPtr(0)}, wantField: "portions"},
		{name: "un-cook then change portions in one request", portions: 5, left: 1, cooked: true, req: ChangePrepBatchRequest{Cooked: &no, Portions: intPtr(8)}, wantPortions: 8, wantLeft: 8},
		{name: "portions left on a cooked batch", portions: 5, left: 4, cooked: true, req: ChangePrepBatchRequest{PortionsLeft: intPtr(3)}, wantPortions: 5, wantLeft: 3, wantCooked: true},
		{name: "portions left of zero finishes", portions: 5, left: 4, cooked: true, req: ChangePrepBatchRequest{PortionsLeft: intPtr(0)}, wantPortions: 5, wantLeft: 0, wantCooked: true, wantFinished: true},
		{name: "portions left above zero reopens a finished batch", portions: 5, left: 0, cooked: true, req: ChangePrepBatchRequest{PortionsLeft: intPtr(1)}, wantPortions: 5, wantLeft: 1, wantCooked: true, wantReopens: true},
		{name: "portions left while to cook", portions: 5, left: 5, req: ChangePrepBatchRequest{PortionsLeft: intPtr(3)}, wantField: "portions_left"},
		{name: "portions left above portions", portions: 5, left: 4, cooked: true, req: ChangePrepBatchRequest{PortionsLeft: intPtr(6)}, wantField: "portions_left"},
		{name: "portions left below zero", portions: 5, left: 4, cooked: true, req: ChangePrepBatchRequest{PortionsLeft: intPtr(-1)}, wantField: "portions_left"},
		{name: "cook and set what is left in one request", portions: 5, left: 5, req: ChangePrepBatchRequest{Cooked: &yes, PortionsLeft: intPtr(4)}, wantPortions: 5, wantLeft: 4, wantCooked: true},
		{name: "a note", portions: 5, left: 5, req: ChangePrepBatchRequest{Note: OptionalText{Present: true, Value: &note}}, wantPortions: 5, wantLeft: 5, wantNoteValue: &note},
		{name: "a cleared note", portions: 5, left: 5, req: ChangePrepBatchRequest{Note: OptionalText{Present: true}}, wantPortions: 5, wantLeft: 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			old := "Old note"
			batch := prepTestBatch(c.portions, c.left, c.cooked)
			batch.Note = &old
			change, err := ApplyPrepBatchChange(&batch, c.req)
			if c.wantField != "" {
				var validation *ValidationError
				if !errors.As(err, &validation) || validation.Field != c.wantField {
					t.Fatalf("want a validation error on %q, got %v", c.wantField, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if change.Portions != c.wantPortions || change.PortionsLeft != c.wantLeft || change.Cooked != c.wantCooked || change.Finished != c.wantFinished || change.Reopens != c.wantReopens {
				t.Fatalf("change = %+v", change)
			}
			wantNote := &old
			if c.req.Note.Present {
				wantNote = c.wantNoteValue
			}
			if (change.Note == nil) != (wantNote == nil) || (wantNote != nil && *change.Note != *wantNote) {
				t.Fatalf("note = %v, want %v", change.Note, wantNote)
			}
			if batch.Portions != c.portions || batch.PortionsLeft != c.left {
				t.Fatal("the batch passed in is not changed")
			}
		})
	}
}

func TestPrepBatchLimitErrorMessage(t *testing.T) {
	if (&PrepBatchLimitError{Limit: MaxOpenPrepBatches}).Error() != "prep batch limit reached" {
		t.Fatal("the message is stable")
	}
}
