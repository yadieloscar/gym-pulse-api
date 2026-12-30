package model

import (
	"math"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Limits on an athlete's prep list. See docs/CONTRACTS.md "Meal prep".
const (
	// MaxOpenPrepBatches caps the batches that are not finished.
	MaxOpenPrepBatches = 20
	MaxPrepPortions    = 30
	MaxPrepNoteLength  = 600
	// FinishedPrepBatchesShown is how many finished batches the list returns.
	FinishedPrepBatchesShown = 10
)

// PrepBatchState is never stored. It follows the batch's data: not cooked is
// to cook, cooked with portions left is ready, cooked with none is finished.
type PrepBatchState string

const (
	PrepBatchToCook   PrepBatchState = "to_cook"
	PrepBatchReady    PrepBatchState = "ready"
	PrepBatchFinished PrepBatchState = "finished"
)

// PrepState derives a batch's state from when it was cooked and what is left.
func PrepState(cookedAt *time.Time, portionsLeft int) PrepBatchState {
	switch {
	case cookedAt == nil:
		return PrepBatchToCook
	case portionsLeft > 0:
		return PrepBatchReady
	default:
		return PrepBatchFinished
	}
}

// PrepBatchItem is one food of a batch. The embedded item describes one
// portion at the food's current facts, by the saved-meal rules; BatchAmount
// and BatchGrams are that amount for every portion of the batch.
type PrepBatchItem struct {
	SavedMealItem
	BatchAmount float64 `json:"batch_amount"`
	BatchGrams  float64 `json:"batch_grams"`
}

// PrepBatch is a number of portions of one saved meal that the athlete plans
// to cook and then eats from. It copies the meal's name, heading, and items
// when it is added and stores no energy or macro value. Totals describes one
// portion and is nil when any item is unavailable. Revision advances on every
// change and on every portion logged.
type PrepBatch struct {
	ID           uuid.UUID       `json:"id"`
	Name         string          `json:"name"`
	Section      *MealSection    `json:"section"`
	State        PrepBatchState  `json:"state"`
	Portions     int             `json:"portions"`
	PortionsLeft int             `json:"portions_left"`
	CookedAt     *time.Time      `json:"cooked_at"`
	FinishedAt   *time.Time      `json:"finished_at"`
	Note         *string         `json:"note"`
	SourceMealID *uuid.UUID      `json:"source_meal_id"`
	Items        []PrepBatchItem `json:"items"`
	Totals       *MealTotals     `json:"totals"`
	Revision     int64           `json:"revision"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// SetItems attaches one portion's items to the batch and derives everything
// that follows from them and from the batch's own columns: the state, each
// item's amount for the whole batch, and one portion's totals.
func (b *PrepBatch) SetItems(items []SavedMealItem) {
	b.State = PrepState(b.CookedAt, b.PortionsLeft)
	b.Items = make([]PrepBatchItem, 0, len(items))
	for _, item := range items {
		b.Items = append(b.Items, PrepBatchItem{
			SavedMealItem: item,
			BatchAmount:   roundTo(item.Amount*float64(b.Portions), 2),
			BatchGrams:    roundTo(item.Serving.Grams*item.Amount*float64(b.Portions), 1),
		})
	}
	b.Totals = SumMealItems(items)
}

// PortionItems returns the batch's items as saved-meal items: one portion.
func (b *PrepBatch) PortionItems() []SavedMealItem {
	items := make([]SavedMealItem, 0, len(b.Items))
	for _, item := range b.Items {
		items = append(items, item.SavedMealItem)
	}
	return items
}

// ShoppingLine is one food across the batches still to cook with the total
// weight needed. Serving and Servings are present only when every item of
// that food uses the same serving.
type ShoppingLine struct {
	Food     Food     `json:"food"`
	Grams    float64  `json:"grams"`
	Serving  *Serving `json:"serving,omitempty"`
	Servings *float64 `json:"servings,omitempty"`
}

// PrepDraftsOffer says whether the service builds prep drafts for this
// athlete and what is left of today's allowance. Enabled is false on a
// server that does not build drafts.
type PrepDraftsOffer struct {
	Enabled        bool       `json:"enabled"`
	Request        bool       `json:"request"`
	Limit          int        `json:"limit"`
	RemainingToday int        `json:"remaining_today"`
	ResetsAt       *time.Time `json:"resets_at"`
}

// PrepList is the athlete's prep list in one read. No list is ever nil.
type PrepList struct {
	ToCook   []PrepBatch     `json:"to_cook"`
	Ready    []PrepBatch     `json:"ready"`
	Finished []PrepBatch     `json:"finished"`
	Shopping []ShoppingLine  `json:"shopping"`
	Drafts   PrepDraftsOffer `json:"drafts"`
}

// NewPrepList sorts batches into their lists by state, keeping the order
// they arrive in, and builds the shopping list from the ones to cook.
func NewPrepList(open, finished []PrepBatch) *PrepList {
	list := &PrepList{ToCook: []PrepBatch{}, Ready: []PrepBatch{}, Finished: []PrepBatch{}}
	for _, batch := range open {
		switch batch.State {
		case PrepBatchToCook:
			list.ToCook = append(list.ToCook, batch)
		case PrepBatchReady:
			list.Ready = append(list.Ready, batch)
		case PrepBatchFinished:
			list.Finished = append(list.Finished, batch)
		}
	}
	list.Finished = append(list.Finished, finished...)
	list.Shopping = PrepShopping(list.ToCook)
	return list
}

// PrepShopping adds up what the given batches need: one line per food, the
// weight as serving grams times amount times portions summed over every item
// of that food, ordered by the food's name and then its id. The number of
// servings is given only when every item of the food uses one serving. An
// item whose food can no longer be shown still counts: its weight is known.
func PrepShopping(batches []PrepBatch) []ShoppingLine {
	type sum struct {
		food     Food
		grams    float64
		servings float64
		serving  Serving
		mixed    bool
	}
	sums := map[uuid.UUID]*sum{}
	order := []uuid.UUID{}
	for _, batch := range batches {
		for _, item := range batch.Items {
			amount := item.Amount * float64(batch.Portions)
			line, ok := sums[item.Food.ID]
			if !ok {
				line = &sum{food: item.Food, serving: item.Serving}
				sums[item.Food.ID] = line
				order = append(order, item.Food.ID)
			}
			if line.serving != item.Serving {
				line.mixed = true
			}
			line.grams += item.Serving.Grams * amount
			line.servings += amount
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := sums[order[i]].food, sums[order[j]].food
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.ID.String() < b.ID.String()
	})
	lines := make([]ShoppingLine, 0, len(order))
	for _, id := range order {
		line := sums[id]
		out := ShoppingLine{Food: line.food, Grams: roundTo(line.grams, 1)}
		if !line.mixed {
			serving, servings := line.serving, roundTo(line.servings, 2)
			out.Serving, out.Servings = &serving, &servings
		}
		lines = append(lines, out)
	}
	return lines
}

// AddPrepBatchRequest adds a batch from one of the athlete's saved meals.
type AddPrepBatchRequest struct {
	Meal         *MealRef `json:"meal"`
	Portions     int      `json:"portions"`
	Note         *string  `json:"note,omitempty"`
	OperationKey string   `json:"operation_key"`
}

// ChangePrepBatchRequest changes a batch under its revision. At least one of
// Cooked, Portions, PortionsLeft, and Note is present; they apply in that
// order. A present Note that is null or blank clears the note.
type ChangePrepBatchRequest struct {
	Cooked           *bool        `json:"cooked,omitempty"`
	Portions         *int         `json:"portions,omitempty"`
	PortionsLeft     *int         `json:"portions_left,omitempty"`
	Note             OptionalText `json:"note" swaggertype:"string"`
	ExpectedRevision *int64       `json:"expected_revision"`
	OperationKey     string       `json:"operation_key"`
}

// PrepBatchRef names a batch by id.
type PrepBatchRef struct {
	ID uuid.UUID `json:"id"`
}

// LogPrepRequest logs one portion of a batch to a day. It carries no
// revision so it can be sent later, after other changes to the batch.
type LogPrepRequest struct {
	Batch *PrepBatchRef `json:"batch"`
	// Section is the heading for every entry of this log; nil uses the
	// batch's own.
	Section      *MealSection `json:"section,omitempty"`
	LoggedAt     *time.Time   `json:"logged_at,omitempty"`
	OperationKey string       `json:"operation_key"`
}

// PrepLogged is the result of logging a portion: a meal log's answer plus
// the batch after the log.
type PrepLogged struct {
	Entries   []FoodEntry   `json:"entries"`
	Day       *NutritionDay `json:"day"`
	Converted []FoodEntry   `json:"converted"`
	Batch     *PrepBatch    `json:"batch"`
}

// PrepOutcome is stored in the idempotency ledger so a verbatim retry
// replays the original status.
type PrepOutcome string

const (
	PrepBatchAdded   PrepOutcome = "added"
	PrepBatchChanged PrepOutcome = "changed"
	PrepBatchRemoved PrepOutcome = "removed"
	PrepPortionLog   PrepOutcome = "logged"
)

// PrepBatchLimitError refuses another open batch once the athlete holds
// Limit. The handler maps it to 409 PREP_BATCH_LIMIT_REACHED.
type PrepBatchLimitError struct {
	Limit int
}

func (e *PrepBatchLimitError) Error() string { return "prep batch limit reached" }

// PrepBatchChange is a change after ApplyPrepBatchChange worked it out: the
// columns to write.
type PrepBatchChange struct {
	Portions     int
	PortionsLeft int
	Cooked       bool
	// Finished is true when the batch is cooked with nothing left.
	Finished bool
	// Reopens is true when a finished batch has portions left again, which
	// counts against the open-batch limit.
	Reopens bool
	Note    *string
}

// ApplyPrepBatchChange applies the fields a request carries to a batch, in
// the documented order: cooked, portions, portions left, note. It returns
// the columns to store or a ValidationError naming the field at fault. It
// reads nothing but its arguments.
func ApplyPrepBatchChange(batch *PrepBatch, req ChangePrepBatchRequest) (*PrepBatchChange, error) {
	change := &PrepBatchChange{
		Portions:     batch.Portions,
		PortionsLeft: batch.PortionsLeft,
		Cooked:       batch.CookedAt != nil,
		Note:         batch.Note,
	}
	wasFinished := change.Cooked && change.PortionsLeft == 0
	if req.Cooked != nil && *req.Cooked != change.Cooked {
		// Cooking and un-cooking both leave every portion.
		change.Cooked = *req.Cooked
		change.PortionsLeft = change.Portions
	}
	if req.Portions != nil {
		if change.Cooked {
			return nil, &ValidationError{Message: "portions can change only while the batch is still to cook", Field: "portions"}
		}
		if *req.Portions < 1 || *req.Portions > MaxPrepPortions {
			return nil, &ValidationError{Message: "portions must be between 1 and 30", Field: "portions"}
		}
		change.Portions, change.PortionsLeft = *req.Portions, *req.Portions
	}
	if req.PortionsLeft != nil {
		if !change.Cooked {
			return nil, &ValidationError{Message: "portions_left can change only once the batch is cooked", Field: "portions_left"}
		}
		if *req.PortionsLeft < 0 || *req.PortionsLeft > change.Portions {
			return nil, &ValidationError{Message: "portions_left must be between 0 and the batch's portions", Field: "portions_left"}
		}
		change.PortionsLeft = *req.PortionsLeft
	}
	if req.Note.Present {
		change.Note = req.Note.Value
	}
	change.Finished = change.Cooked && change.PortionsLeft == 0
	change.Reopens = wasFinished && !change.Finished
	return change, nil
}

func roundTo(value float64, decimals int) float64 {
	scale := math.Pow(10, float64(decimals))
	return math.Round(value*scale) / scale
}
