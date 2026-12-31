package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/nutritionplan"
)

type fakeDraftTargets struct {
	target *model.NutritionTarget
	err    error
	day    string
}

func (f *fakeDraftTargets) GetCurrentTarget(_ context.Context, _ uuid.UUID, localToday string) (*model.NutritionTarget, error) {
	f.day = localToday
	if f.err != nil {
		return nil, f.err
	}
	if f.target == nil {
		return nil, &model.NotFoundError{Message: "nutrition target not found"}
	}
	return f.target, nil
}

type fakeDraftPlans struct {
	plan  *model.NutritionProfile
	err   error
	calls int
}

func (f *fakeDraftPlans) Get(context.Context, uuid.UUID) (*model.NutritionProfile, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if f.plan == nil {
		return nil, &model.NotFoundError{Message: "nutrition profile not found"}
	}
	return f.plan, nil
}

// fakeDraftLedger counts like the real one: succeeded and pending rows.
type fakeDraftLedger struct {
	used       int
	reserved   []string
	completed  map[uuid.UUID]string
	reserveErr error
	countErr   error
	finishErr  error
	day, model string
}

func (l *fakeDraftLedger) Reserve(_ context.Context, _ uuid.UUID, localDate string, limit int, modelID string) (uuid.UUID, int, error) {
	l.day, l.model = localDate, modelID
	if l.reserveErr != nil {
		return uuid.Nil, 0, l.reserveErr
	}
	if l.used >= limit {
		return uuid.Nil, l.used, nil
	}
	l.used++
	id := uuid.New()
	l.reserved = append(l.reserved, id.String())
	return id, l.used, nil
}

func (l *fakeDraftLedger) Complete(_ context.Context, id uuid.UUID, status string) error {
	if l.completed == nil {
		l.completed = map[uuid.UUID]string{}
	}
	l.completed[id] = status
	if status == dao.PrepDraftFailed {
		l.used--
	}
	return l.finishErr
}

func (l *fakeDraftLedger) CountToday(context.Context, uuid.UUID, string) (int, error) {
	return l.used, l.countErr
}

func (l *fakeDraftLedger) statuses() []string {
	out := []string{}
	for _, status := range l.completed {
		out = append(out, status)
	}
	slices.Sort(out)
	return out
}

type fakeDraftWriter struct {
	proposal *PrepDraftProposal
	err      error
	briefs   []PrepDraftBrief
	wait     bool
}

func (w *fakeDraftWriter) Write(ctx context.Context, brief PrepDraftBrief) (*PrepDraftProposal, error) {
	w.briefs = append(w.briefs, brief)
	if w.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return w.proposal, w.err
}

type fakeAcceptDAO struct {
	meals     []model.AcceptPrepDraftMeal
	key, hash string
	calls     int
	err       error
}

func (d *fakeAcceptDAO) AcceptDraft(_ context.Context, _ uuid.UUID, meals []model.AcceptPrepDraftMeal, key, hash string) (*model.AcceptedPrepDraft, error) {
	d.calls++
	d.meals, d.key, d.hash = meals, key, hash
	if d.err != nil {
		return nil, d.err
	}
	return &model.AcceptedPrepDraft{Meals: make([]model.SavedMeal, len(meals)), Batches: make([]model.PrepBatch, len(meals))}, nil
}

type draftHarness struct {
	svc     *prepDraftService
	targets *fakeDraftTargets
	plans   *fakeDraftPlans
	catalog *templateCatalog
	ledger  *fakeDraftLedger
	writer  *fakeDraftWriter
	accept  *fakeAcceptDAO
}

func fullTarget() *model.NutritionTarget {
	return &model.NutritionTarget{ProteinG: 180, EnergyKcal: intPtr(2640), CarbsG: floatPtr(300), FatG: floatPtr(80)}
}

// newDraftHarness builds the service on the engine alone, or with a writer
// and a ledger when claude is true.
func newDraftHarness(claude bool) *draftHarness {
	h := &draftHarness{targets: &fakeDraftTargets{target: fullTarget()}, plans: &fakeDraftPlans{}, catalog: &templateCatalog{}, ledger: &fakeDraftLedger{}, writer: &fakeDraftWriter{}, accept: &fakeAcceptDAO{}}
	provider := PrepDraftProvider{}
	if claude {
		provider = PrepDraftProvider{Writer: h.writer, Ledger: h.ledger, Model: "claude-test", Limit: 3, Timeout: time.Second}
	}
	svc, _ := NewPrepDraftService(h.targets, h.plans, &fakeProfileDAO{tz: "America/Puerto_Rico"}, h.catalog, h.accept, provider).(*prepDraftService)
	svc.now = func() time.Time { return prepTestNow }
	h.svc = svc
	return h
}

func lunchDinner() model.PrepDraftRequest {
	return model.PrepDraftRequest{Days: 5, Sections: []model.MealSection{model.MealSectionDinner, model.MealSectionLunch}}
}

// goodProposal is a sensible answer for lunch and dinner.
func goodProposal() *PrepDraftProposal {
	return &PrepDraftProposal{
		Reason: "Two bowls that reheat well and use the foods you like.",
		Meals: []PrepDraftProposedMeal{
			{Section: "lunch", Name: "Chicken and rice bowl", Note: "Grill the chicken for 12 minutes. Keeps 4 days in the fridge.", Foods: []PrepDraftProposedFood{{ID: "chicken_breast", Grams: 150}, {ID: "white_rice", Grams: 250}, {ID: "olive_oil", Grams: 12}}},
			{Section: "dinner", Name: "Beef and potato skillet", Note: "Brown the beef, boil the potatoes, and combine.", Foods: []PrepDraftProposedFood{{ID: "ground_beef_93", Grams: 150}, {ID: "potatoes", Grams: 350}, {ID: "avocado", Grams: 50}}},
		},
	}
}

func draftFoodNames(meal model.PrepDraftMeal) []string {
	names := []string{}
	for _, item := range meal.Items {
		names = append(names, item.Food.Name)
	}
	return names
}

// assertDraftNumbers checks every promise a draft makes about its numbers.
func assertDraftNumbers(t *testing.T, draft *model.PrepDraft) {
	t.Helper()
	var day model.MealTotals
	for _, meal := range draft.Meals {
		if meal.Portions != draft.Days {
			t.Errorf("%s: %d portions for %d days", meal.Section, meal.Portions, draft.Days)
		}
		if len(meal.Items) < 1 || len(meal.Items) > model.MaxSavedMealItems || meal.Name == "" || len([]rune(meal.Name)) > model.MaxSavedMealNameLength {
			t.Errorf("%s: name %q with %d items", meal.Section, meal.Name, len(meal.Items))
		}
		var sum model.MealTotals
		for _, item := range meal.Items {
			if !item.Available || item.Food.ID == uuid.Nil {
				t.Fatalf("%s: item %+v", meal.Section, item)
			}
			// Each value is the food log's entry rule on the catalog food.
			energy, protein, carbs, fat := model.EntryValues(item.Food.Per100g, item.Serving.Grams, item.Amount)
			if *item.EnergyKcal != energy || *item.ProteinG != protein || *item.CarbsG != carbs || *item.FatG != fat {
				t.Errorf("%s: %s values are not the entry rule's", meal.Section, item.Food.Name)
			}
			if _, err := model.ResolveServing(&item.Food, item.Serving); err != nil {
				t.Errorf("%s: %s has a serving that cannot be saved: %+v", meal.Section, item.Food.Name, item.Serving)
			}
			if item.Amount < 0.1 || item.Amount > 50 || math.Abs(item.Amount*100-math.Round(item.Amount*100)) > 1e-6 {
				t.Errorf("%s: %s amount %v cannot be saved", meal.Section, item.Food.Name, item.Amount)
			}
			sum.EnergyKcal += energy
			sum.ProteinG += protein
			sum.CarbsG += carbs
			sum.FatG += fat
		}
		if meal.Totals.EnergyKcal != sum.EnergyKcal || math.Abs(meal.Totals.ProteinG-sum.ProteinG) > 0.051 {
			t.Errorf("%s: totals %+v, items sum to %+v", meal.Section, meal.Totals, sum)
		}
		if math.Abs(float64(meal.Totals.EnergyKcal-meal.Share.EnergyKcal)) > 0.1*float64(meal.Share.EnergyKcal) || math.Abs(meal.Totals.ProteinG-meal.Share.ProteinG) > 0.1*meal.Share.ProteinG {
			t.Errorf("%s: totals %+v are not within a tenth of the share %+v", meal.Section, meal.Totals, meal.Share)
		}
		day.EnergyKcal += meal.Totals.EnergyKcal
		day.ProteinG += meal.Totals.ProteinG
	}
	if draft.Day.EnergyKcal != day.EnergyKcal || math.Abs(draft.Day.ProteinG-day.ProteinG) > 0.051 {
		t.Errorf("day %+v, meals sum to %+v", draft.Day, day)
	}
	if draft.Unfilled == nil || draft.Shopping == nil || draft.SizedTo.Derived == nil {
		t.Error("a list in the draft is nil")
	}
}

func TestEngineDraftWithoutAProvider(t *testing.T) {
	h := newDraftHarness(false)
	draft, err := h.svc.Draft(context.Background(), uuid.New(), lunchDinner())
	if err != nil {
		t.Fatal(err)
	}
	if draft.WrittenBy != model.PrepDraftByEngine || draft.FallbackReason == nil || *draft.FallbackReason != model.PrepDraftNotConfigured || draft.RequestUsed || draft.Reason != nil {
		t.Errorf("written by %q, fallback %v, request used %v, reason %v", draft.WrittenBy, draft.FallbackReason, draft.RequestUsed, draft.Reason)
	}
	// Meals come back in heading order whatever order was asked for.
	if len(draft.Meals) != 2 || draft.Meals[0].Section != model.MealSectionLunch || draft.Meals[1].Section != model.MealSectionDinner {
		t.Fatalf("meals = %+v", draft.Meals)
	}
	assertDraftNumbers(t, draft)
	if draft.Meals[0].Name != "Chicken breast and potatoes" || draft.Meals[0].Note != nil {
		t.Errorf("lunch is named %q with note %v", draft.Meals[0].Name, draft.Meals[0].Note)
	}
	// The target carried all four numbers, so nothing was filled in.
	if draft.SizedTo.EnergyKcal != 2640 || draft.SizedTo.ProteinG != 180 || draft.SizedTo.CarbsG != 300 || draft.SizedTo.FatG != 80 || len(draft.SizedTo.Derived) != 0 {
		t.Errorf("sized to %+v", draft.SizedTo)
	}
	if draft.Drafts != (model.PrepDraftsOffer{Enabled: true}) {
		t.Errorf("offer = %+v", draft.Drafts)
	}
	// The target read used the athlete's local day: noon UTC is 8 am in Puerto Rico.
	if h.targets.day != "2026-12-30" {
		t.Errorf("target read for %q", h.targets.day)
	}
	// Shopping is one line per food over both meals, each for 5 portions.
	foods := map[uuid.UUID]float64{}
	for _, meal := range draft.Meals {
		for _, item := range meal.Items {
			foods[item.Food.ID] += item.Serving.Grams * item.Amount * 5
		}
	}
	if len(draft.Shopping) != len(foods) {
		t.Fatalf("shopping has %d lines for %d foods", len(draft.Shopping), len(foods))
	}
	for _, line := range draft.Shopping {
		if math.Abs(line.Grams-foods[line.Food.ID]) > 0.051 {
			t.Errorf("%s: %v g to buy, the meals need %v", line.Food.Name, line.Grams, foods[line.Food.ID])
		}
	}
	// The pantry is written to the catalog once however many drafts follow.
	if _, err := h.svc.Draft(context.Background(), uuid.New(), lunchDinner()); err != nil || h.catalog.calls != 1 {
		t.Errorf("second draft: %v after %d catalog writes", err, h.catalog.calls)
	}
}

func TestEngineDraftVariantsAndChoices(t *testing.T) {
	h := newDraftHarness(false)
	ctx := context.Background()
	req := model.PrepDraftRequest{Days: 3, Sections: []model.MealSection{model.MealSectionLunch}}
	first, err := h.svc.Draft(ctx, uuid.New(), req)
	if err != nil {
		t.Fatal(err)
	}
	req.Variant = 1
	second, err := h.svc.Draft(ctx, uuid.New(), req)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(draftFoodNames(first.Meals[0]), draftFoodNames(second.Meals[0])) {
		t.Errorf("variant 1 is the same meal: %v", draftFoodNames(first.Meals[0]))
	}
	assertDraftNumbers(t, second)

	req = model.PrepDraftRequest{Days: 7, Sections: []model.MealSection{model.MealSectionBreakfast, model.MealSectionLunch, model.MealSectionDinner, model.MealSectionSnacks},
		PreferredProteins: []string{"sirloin_steak", "sirloin_steak"}, PreferredCarbs: []string{"sweet_potatoes"}, Exclusions: []string{"dairy", "rice", "dairy"}}
	chosen, err := h.svc.Draft(ctx, uuid.New(), req)
	if err != nil {
		t.Fatal(err)
	}
	assertDraftNumbers(t, chosen)
	if len(chosen.Meals) != 4 {
		t.Fatalf("%d meals", len(chosen.Meals))
	}
	for _, meal := range chosen.Meals {
		for _, name := range draftFoodNames(meal) {
			lower := strings.ToLower(name)
			if strings.Contains(lower, "rice") || strings.Contains(lower, "yogurt") || strings.Contains(lower, "whey") || strings.Contains(lower, "cheese") {
				t.Errorf("%s holds an excluded food: %s", meal.Section, name)
			}
		}
	}
	if names := strings.Join(draftFoodNames(chosen.Meals[1]), "|"); !strings.Contains(names, "sirloin") || !strings.Contains(names, "Sweet potato") {
		t.Errorf("lunch ignores the preferred foods: %s", names)
	}
}

func TestSizingDayFillsWhatTheTargetLacks(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		target  model.NutritionTarget
		plan    *model.NutritionProfile
		want    model.PrepDraftSizedTo
		planHit int
	}{
		{name: "calories and protein only, no plan: fat is thirty percent of calories",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 270, FatG: 80, Derived: []string{"carbs_g", "fat_g"}}, planHit: 1},
		{name: "calories and protein only, with a plan: fat is the plan's",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400)}, plan: &model.NutritionProfile{FatG: 60},
			want: model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 315, FatG: 60, Derived: []string{"carbs_g", "fat_g"}}, planHit: 1},
		{name: "fat given: carbohydrate is what remains",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400), FatG: floatPtr(100)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 225, FatG: 100, Derived: []string{"carbs_g"}}},
		{name: "carbohydrate given: fat is what remains",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400), CarbsG: floatPtr(225)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 225, FatG: 100, Derived: []string{"fat_g"}}},
		{name: "all four given but adding up to more than the calories: carbohydrate and fat shrink together",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400), CarbsG: floatPtr(450), FatG: floatPtr(200)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 225, FatG: 100, Derived: []string{}}},
		{name: "a fat number larger than the calories allow is capped",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(1500), FatG: floatPtr(200)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 1500, ProteinG: 150, CarbsG: 0, FatG: 100, Derived: []string{"carbs_g"}}},
		{name: "a carbohydrate number larger than the calories allow is capped",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(1500), CarbsG: floatPtr(400)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 1500, ProteinG: 150, CarbsG: 225, FatG: 0, Derived: []string{"fat_g"}}},
		{name: "both given as zero: everything left is carbohydrate",
			target: model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400), CarbsG: floatPtr(0), FatG: floatPtr(0)},
			want:   model.PrepDraftSizedTo{EnergyKcal: 2400, ProteinG: 150, CarbsG: 450, FatG: 0, Derived: []string{}}},
	}
	for _, c := range cases {
		h := newDraftHarness(false)
		h.plans.plan = c.plan
		day, sized, err := h.svc.sizingDay(ctx, uuid.New(), &c.target)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if sized.EnergyKcal != c.want.EnergyKcal || sized.ProteinG != c.want.ProteinG || sized.CarbsG != c.want.CarbsG || sized.FatG != c.want.FatG || !slices.Equal(sized.Derived, c.want.Derived) {
			t.Errorf("%s: sized to %+v, want %+v", c.name, sized, c.want)
		}
		if day.EnergyKcal != sized.EnergyKcal || float64(day.ProteinG) != sized.ProteinG {
			t.Errorf("%s: the engine's day %+v is not what is reported %+v", c.name, day, sized)
		}
		if h.plans.calls != c.planHit {
			t.Errorf("%s: the saved plan was read %d times", c.name, h.plans.calls)
		}
	}
}

func TestDraftNeedsATargetWithCaloriesAndProtein(t *testing.T) {
	ctx := context.Background()
	cases := map[string]*model.NutritionTarget{
		"no target":                   nil,
		"no calories":                 {ProteinG: 150},
		"zero calories":               {ProteinG: 150, EnergyKcal: intPtr(0)},
		"no protein":                  {ProteinG: 0, EnergyKcal: intPtr(2000)},
		"protein is all the calories": {ProteinG: 500, EnergyKcal: intPtr(2000)},
		// A day of 8 kcal: no food's smallest step is small enough.
		"a target no food comes near": {ProteinG: 1, EnergyKcal: intPtr(8)},
	}
	for name, target := range cases {
		h := newDraftHarness(true)
		h.targets.target = target
		_, err := h.svc.Draft(ctx, uuid.New(), lunchDinner())
		var validation *model.ValidationError
		if !errors.As(err, &validation) || validation.Field != "target" {
			t.Errorf("%s: error = %v", name, err)
		}
		// The provider is never asked about a target that cannot be met.
		if len(h.writer.briefs) != 0 || len(h.ledger.reserved) != 0 {
			t.Errorf("%s: the provider was asked", name)
		}
	}
	// With exclusions in play the refusal names them instead.
	h := newDraftHarness(false)
	h.targets.target = &model.NutritionTarget{ProteinG: 1, EnergyKcal: intPtr(8)}
	req := lunchDinner()
	req.Exclusions = []string{"dairy"}
	_, err := h.svc.Draft(ctx, uuid.New(), req)
	var validation *model.ValidationError
	if !errors.As(err, &validation) || validation.Field != "exclusions" {
		t.Errorf("error = %v", err)
	}
}

func TestDraftRequestValidation(t *testing.T) {
	long := strings.Repeat("a", 201)
	many := make([]string, 21)
	for i := range many {
		many[i] = "chicken_breast"
	}
	cases := map[string]struct {
		field  string
		mutate func(*model.PrepDraftRequest)
	}{
		"no days":     {"days", func(r *model.PrepDraftRequest) { r.Days = 0 }},
		"eight days":  {"days", func(r *model.PrepDraftRequest) { r.Days = 8 }},
		"no headings": {"sections", func(r *model.PrepDraftRequest) { r.Sections = nil }},
		"five headings": {"sections", func(r *model.PrepDraftRequest) {
			r.Sections = []model.MealSection{"breakfast", "lunch", "dinner", "snacks", "lunch"}
		}},
		"an unknown heading":   {"sections", func(r *model.PrepDraftRequest) { r.Sections = []model.MealSection{"brunch"} }},
		"a heading twice":      {"sections", func(r *model.PrepDraftRequest) { r.Sections = []model.MealSection{"lunch", "lunch"} }},
		"an unknown protein":   {"preferred_proteins", func(r *model.PrepDraftRequest) { r.PreferredProteins = []string{"tofu"} }},
		"a carb as a protein":  {"preferred_proteins", func(r *model.PrepDraftRequest) { r.PreferredProteins = []string{"white_rice"} }},
		"a food not offered":   {"preferred_proteins", func(r *model.PrepDraftRequest) { r.PreferredProteins = []string{"egg_whites"} }},
		"too many proteins":    {"preferred_proteins", func(r *model.PrepDraftRequest) { r.PreferredProteins = many }},
		"a protein as a carb":  {"preferred_carbs", func(r *model.PrepDraftRequest) { r.PreferredCarbs = []string{"chicken_breast"} }},
		"an unknown exclusion": {"exclusions", func(r *model.PrepDraftRequest) { r.Exclusions = []string{"soy"} }},
		"too many exclusions": {"exclusions", func(r *model.PrepDraftRequest) {
			r.Exclusions = []string{"rice", "rice", "rice", "rice", "rice", "rice", "rice"}
		}},
		"a request too long":     {"request", func(r *model.PrepDraftRequest) { r.Request = long }},
		"a negative variant":     {"variant", func(r *model.PrepDraftRequest) { r.Variant = -1 }},
		"a variant past the end": {"variant", func(r *model.PrepDraftRequest) { r.Variant = 100 }},
	}
	for name, c := range cases {
		h := newDraftHarness(true)
		req := lunchDinner()
		c.mutate(&req)
		_, err := h.svc.Draft(context.Background(), uuid.New(), req)
		var validation *model.ValidationError
		if !errors.As(err, &validation) || validation.Field != c.field {
			t.Errorf("%s: error = %v, want field %s", name, err, c.field)
		}
		if h.targets.day != "" || len(h.writer.briefs) != 0 {
			t.Errorf("%s: work was done for a refused request", name)
		}
	}
	// 200 characters after trimming are allowed, and inner whitespace is collapsed.
	in, err := normalizePrepDraftRequest(model.PrepDraftRequest{Days: 1, Sections: []model.MealSection{"lunch"}, Request: "  " + strings.Repeat("b", 200) + " \n"})
	if err != nil || len(in.request) != 200 {
		t.Errorf("a 200-character request: %v, kept %d", err, len(in.request))
	}
	if got := cleanPrepDraftRequest(" no\tfish,\n\nplease \x00 "); got != "no fish, please" {
		t.Errorf("cleaned request = %q", got)
	}
}

func TestClaudeDraft(t *testing.T) {
	h := newDraftHarness(true)
	h.writer.proposal = goodProposal()
	req := lunchDinner()
	req.Request = "  spicy,   no fish "
	req.PreferredProteins = []string{"chicken_breast"}
	req.Exclusions = []string{"nuts"}
	req.Variant = 2
	draft, err := h.svc.Draft(context.Background(), uuid.New(), req)
	if err != nil {
		t.Fatal(err)
	}
	if draft.WrittenBy != model.PrepDraftByClaude || draft.FallbackReason != nil || !draft.RequestUsed {
		t.Errorf("written by %q, fallback %v, request used %v", draft.WrittenBy, draft.FallbackReason, draft.RequestUsed)
	}
	if draft.Reason == nil || *draft.Reason != "Two bowls that reheat well and use the foods you like." {
		t.Errorf("reason = %v", draft.Reason)
	}
	assertDraftNumbers(t, draft)
	lunch, dinner := draft.Meals[0], draft.Meals[1]
	if lunch.Name != "Chicken and rice bowl" || lunch.Note == nil || !strings.Contains(*lunch.Note, "12 minutes") {
		t.Errorf("lunch = %q, note %v", lunch.Name, lunch.Note)
	}
	if got := strings.Join(draftFoodNames(dinner), "|"); !strings.Contains(got, "Beef") || !strings.Contains(got, "Potatoes") || !strings.Contains(got, "Avocado") {
		t.Errorf("dinner's foods are not the proposed ones: %s", got)
	}
	// The weights are the service's: 150 g of chicken as proposed would be 5.5 oz only by chance.
	if lunch.Items[0].Serving.Label != "1 oz" || lunch.Items[2].Amount != 1 || !strings.HasSuffix(lunch.Items[2].Serving.Label, " g") {
		t.Errorf("lunch servings = %+v, %+v", lunch.Items[0].Serving, lunch.Items[2].Serving)
	}
	// One slot of three was used.
	if draft.Drafts != (model.PrepDraftsOffer{Enabled: true, Request: true, Limit: 3, RemainingToday: 2}) {
		t.Errorf("offer = %+v", draft.Drafts)
	}
	if got := h.ledger.statuses(); !slices.Equal(got, []string{dao.PrepDraftSucceeded}) || h.ledger.model != "claude-test" || h.ledger.day != "2026-12-30" {
		t.Errorf("ledger: %v for model %q on %q", got, h.ledger.model, h.ledger.day)
	}

	// The brief is the whole of what the provider is given.
	if len(h.writer.briefs) != 1 {
		t.Fatalf("%d provider calls", len(h.writer.briefs))
	}
	brief := h.writer.briefs[0]
	if brief.Days != 5 || brief.Request != "spicy, no fish" || brief.Variant != 2 || !slices.Equal(brief.PreferredProteins, []string{"chicken_breast"}) || !slices.Equal(brief.Exclusions, []string{"nuts"}) {
		t.Errorf("brief = %+v", brief)
	}
	if len(brief.Meals) != 2 || brief.Meals[0].Section != "lunch" || brief.Meals[1].Section != "dinner" {
		t.Fatalf("brief meals = %+v", brief.Meals)
	}
	// Lunch's share of 180 g protein, 300 g carbohydrate, 80 g fat.
	if brief.Meals[0] != (PrepDraftBriefMeal{Section: "lunch", EnergyKcal: 4*45 + 4*60 + 9*24, ProteinG: 45, CarbsG: 60, FatG: 24}) {
		t.Errorf("lunch in the brief = %+v", brief.Meals[0])
	}
}

func TestClaudeDraftKeepsWhatIsUsableAndFillsTheRest(t *testing.T) {
	spoil := map[string]func(*PrepDraftProposedMeal){
		"a food outside the pantry": func(m *PrepDraftProposedMeal) { m.Foods[0].ID = "tofu" },
		"an excluded food":          func(m *PrepDraftProposedMeal) { m.Foods[2].ID = "cheddar" },
		"a food named twice":        func(m *PrepDraftProposedMeal) { m.Foods[1].ID = m.Foods[0].ID },
		"no foods":                  func(m *PrepDraftProposedMeal) { m.Foods = nil },
		"a weight of nothing":       func(m *PrepDraftProposedMeal) { m.Foods[0].Grams = 0 },
		"too many foods":            func(m *PrepDraftProposedMeal) { m.Foods = make([]PrepDraftProposedFood, 21) },
		"a meal that cannot be sized": func(m *PrepDraftProposedMeal) {
			m.Foods = []PrepDraftProposedFood{{ID: "olive_oil", Grams: 30}, {ID: "banana", Grams: 100}}
		},
		"the heading missing": func(m *PrepDraftProposedMeal) { m.Section = "snacks" },
	}
	for name, mutate := range spoil {
		h := newDraftHarness(true)
		h.writer.proposal = goodProposal()
		mutate(&h.writer.proposal.Meals[0])
		req := lunchDinner()
		req.Exclusions = []string{"dairy"}
		draft, err := h.svc.Draft(context.Background(), uuid.New(), req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertDraftNumbers(t, draft)
		// Lunch is the engine's; dinner is still Claude's, so the draft is too.
		if draft.WrittenBy != model.PrepDraftByClaude || draft.FallbackReason != nil || len(draft.Meals) != 2 {
			t.Errorf("%s: written by %q, fallback %v, %d meals", name, draft.WrittenBy, draft.FallbackReason, len(draft.Meals))
		}
		if draft.Meals[0].Note != nil || draft.Meals[0].Name == "Chicken and rice bowl" {
			t.Errorf("%s: lunch kept the spoiled meal: %q", name, draft.Meals[0].Name)
		}
		if draft.Meals[1].Name != "Beef and potato skillet" {
			t.Errorf("%s: dinner = %q", name, draft.Meals[1].Name)
		}
		if got := h.ledger.statuses(); !slices.Equal(got, []string{dao.PrepDraftSucceeded}) {
			t.Errorf("%s: ledger %v", name, got)
		}
	}
}

func TestClaudeDraftTextIsScreened(t *testing.T) {
	h := newDraftHarness(true)
	h.writer.proposal = goodProposal()
	h.writer.proposal.Reason = "Each bowl gives you 45 g of protein."
	h.writer.proposal.Meals[0].Name = "Chicken bowl (600 kcal)"
	h.writer.proposal.Meals[0].Note = "This has 60 g carbs. Cook for 12 minutes."
	h.writer.proposal.Meals[1].Name = strings.Repeat("Very long name ", 6)
	h.writer.proposal.Meals[1].Note = "   "
	draft, err := h.svc.Draft(context.Background(), uuid.New(), lunchDinner())
	if err != nil {
		t.Fatal(err)
	}
	if draft.Reason != nil {
		t.Errorf("a reason with a nutrition number was shown: %q", *draft.Reason)
	}
	if draft.Meals[0].Name != "Chicken breast and white rice" || draft.Meals[0].Note != nil {
		t.Errorf("lunch = %q, note %v", draft.Meals[0].Name, draft.Meals[0].Note)
	}
	if draft.Meals[1].Name != "93/7 ground beef and potatoes" || draft.Meals[1].Note != nil {
		t.Errorf("dinner = %q, note %v", draft.Meals[1].Name, draft.Meals[1].Note)
	}
	// The foods are still Claude's, and the numbers are still the service's.
	if draft.WrittenBy != model.PrepDraftByClaude {
		t.Errorf("written by %q", draft.WrittenBy)
	}
	assertDraftNumbers(t, draft)
}

func TestProviderFailureFallsBackToTheEngineAndDoesNotCount(t *testing.T) {
	cases := map[string]func(*fakeDraftWriter){
		"an error":       func(w *fakeDraftWriter) { w.err = ErrPrepDraftUnavailable },
		"no proposal":    func(w *fakeDraftWriter) {},
		"a timeout":      func(w *fakeDraftWriter) { w.wait = true },
		"nothing usable": func(w *fakeDraftWriter) { w.proposal = &PrepDraftProposal{Reason: "Sorry."} },
		"only unusable meals": func(w *fakeDraftWriter) {
			w.proposal = &PrepDraftProposal{Meals: []PrepDraftProposedMeal{{Section: "lunch"}, {Section: "dinner", Foods: []PrepDraftProposedFood{{ID: "tofu", Grams: 100}}}}}
		},
	}
	for name, set := range cases {
		h := newDraftHarness(true)
		h.svc.provider.Timeout = 20 * time.Millisecond
		set(h.writer)
		req := lunchDinner()
		req.Request = "something nice"
		draft, err := h.svc.Draft(context.Background(), uuid.New(), req)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if draft.WrittenBy != model.PrepDraftByEngine || draft.FallbackReason == nil || *draft.FallbackReason != model.PrepDraftUnavailable || draft.RequestUsed || draft.Reason != nil {
			t.Errorf("%s: written by %q, fallback %v, request used %v", name, draft.WrittenBy, draft.FallbackReason, draft.RequestUsed)
		}
		assertDraftNumbers(t, draft)
		if len(draft.Meals) != 2 {
			t.Errorf("%s: %d meals", name, len(draft.Meals))
		}
		// A failed call gives the slot back.
		if got := h.ledger.statuses(); !slices.Equal(got, []string{dao.PrepDraftFailed}) {
			t.Errorf("%s: ledger %v", name, got)
		}
		if draft.Drafts != (model.PrepDraftsOffer{Enabled: true, Request: true, Limit: 3, RemainingToday: 3}) {
			t.Errorf("%s: offer = %+v", name, draft.Drafts)
		}
	}
}

func TestDailyLimitHandsTheDraftToTheEngine(t *testing.T) {
	h := newDraftHarness(true)
	h.writer.proposal = goodProposal()
	ctx := context.Background()
	user := uuid.New()
	for n := 1; n <= 3; n++ {
		draft, err := h.svc.Draft(ctx, user, lunchDinner())
		if err != nil || draft.WrittenBy != model.PrepDraftByClaude || draft.Drafts.RemainingToday != 3-n {
			t.Fatalf("draft %d: %v, %+v", n, err, draft)
		}
		if n == 3 && (draft.Drafts.ResetsAt == nil || draft.Drafts.Request) {
			t.Errorf("the last draft of the day: offer %+v", draft.Drafts)
		}
	}
	draft, err := h.svc.Draft(ctx, user, lunchDinner())
	if err != nil {
		t.Fatal(err)
	}
	if draft.WrittenBy != model.PrepDraftByEngine || draft.FallbackReason == nil || *draft.FallbackReason != model.PrepDraftLimitReached {
		t.Errorf("written by %q, fallback %v", draft.WrittenBy, draft.FallbackReason)
	}
	// The next local day starts at midnight in Puerto Rico, 04:00 UTC.
	want := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	if draft.Drafts.RemainingToday != 0 || draft.Drafts.Request || draft.Drafts.ResetsAt == nil || !draft.Drafts.ResetsAt.Equal(want) {
		t.Errorf("offer = %+v", draft.Drafts)
	}
	if len(h.writer.briefs) != 3 {
		t.Errorf("the provider was called %d times", len(h.writer.briefs))
	}
	assertDraftNumbers(t, draft)
}

func TestOffer(t *testing.T) {
	ctx := context.Background()
	engine, err := newDraftHarness(false).svc.Offer(ctx, uuid.New())
	if err != nil || engine != (model.PrepDraftsOffer{Enabled: true}) {
		t.Errorf("engine offer = %+v, %v", engine, err)
	}
	h := newDraftHarness(true)
	h.ledger.used = 1
	offer, err := h.svc.Offer(ctx, uuid.New())
	if err != nil || offer != (model.PrepDraftsOffer{Enabled: true, Request: true, Limit: 3, RemainingToday: 2}) {
		t.Errorf("offer = %+v, %v", offer, err)
	}
	h.ledger.used = 5
	offer, err = h.svc.Offer(ctx, uuid.New())
	if err != nil || offer.RemainingToday != 0 || offer.Request || offer.ResetsAt == nil {
		t.Errorf("offer past the limit = %+v, %v", offer, err)
	}
	boom := errors.New("boom")
	h.ledger.countErr = boom
	if _, err := h.svc.Offer(ctx, uuid.New()); !errors.Is(err, boom) {
		t.Errorf("error = %v", err)
	}
	// A provider that is only half configured is no provider.
	svc, _ := NewPrepDraftService(h.targets, h.plans, &fakeProfileDAO{tz: "UTC"}, h.catalog, h.accept, PrepDraftProvider{Writer: h.writer, Limit: 3}).(*prepDraftService)
	if svc.usesClaude() || svc.now == nil {
		t.Error("a writer without a ledger was used")
	}
}

type draftProfileDAO struct {
	fakeProfileDAO
	err error
}

func (p *draftProfileDAO) Get(ctx context.Context, id uuid.UUID) (*model.TrainingProfile, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.fakeProfileDAO.Get(ctx, id)
}

func TestLocalDayWithoutAUsableProfile(t *testing.T) {
	ctx := context.Background()
	h := newDraftHarness(true)
	// No profile and an unknown time zone both place the athlete in UTC.
	for name, profiles := range map[string]dao.TrainingProfileDAO{
		"no profile":        &draftProfileDAO{err: &model.NotFoundError{Message: "none"}},
		"unknown time zone": &fakeProfileDAO{tz: "Mars/Olympus"},
	} {
		h.svc.profiles = profiles
		day, resets, err := h.svc.localDay(ctx, uuid.New())
		if err != nil || day != "2026-12-30" || !resets.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: %q, %v, %v", name, day, resets, err)
		}
	}
	boom := errors.New("boom")
	h.svc.profiles = &draftProfileDAO{err: boom}
	if _, _, err := h.svc.localDay(ctx, uuid.New()); !errors.Is(err, boom) {
		t.Errorf("error = %v", err)
	}
	if _, err := h.svc.Offer(ctx, uuid.New()); !errors.Is(err, boom) {
		t.Errorf("offer error = %v", err)
	}
	if _, err := h.svc.Draft(ctx, uuid.New(), lunchDinner()); !errors.Is(err, boom) {
		t.Errorf("draft error = %v", err)
	}
}

func TestDraftPassesStorageErrorsOn(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	cases := map[string]func(*draftHarness){
		"the target read": func(h *draftHarness) { h.targets.err = boom },
		"the saved plan read": func(h *draftHarness) {
			h.targets.target = &model.NutritionTarget{ProteinG: 150, EnergyKcal: intPtr(2400)}
			h.plans.err = boom
		},
		"the catalog write": func(h *draftHarness) { h.catalog.err = boom },
		"the reservation":   func(h *draftHarness) { h.ledger.reserveErr = boom },
	}
	for name, set := range cases {
		h := newDraftHarness(true)
		h.writer.proposal = goodProposal()
		set(h)
		if _, err := h.svc.Draft(ctx, uuid.New(), lunchDinner()); !errors.Is(err, boom) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	// A ledger that cannot be settled does not take the draft away.
	h := newDraftHarness(true)
	h.writer.proposal = goodProposal()
	h.ledger.finishErr = boom
	if draft, err := h.svc.Draft(ctx, uuid.New(), lunchDinner()); err != nil || draft.WrittenBy != model.PrepDraftByClaude {
		t.Errorf("draft = %+v, %v", draft, err)
	}
	// A catalog that answers with fewer foods than it was given is an error, not a short pantry.
	h = newDraftHarness(false)
	h.svc.catalog = shortCatalog{}
	if _, err := h.svc.Draft(ctx, uuid.New(), lunchDinner()); err == nil {
		t.Error("a short catalog answer built a draft")
	}
}

type shortCatalog struct{}

func (shortCatalog) UpsertCatalogFoods(context.Context, []model.Food) ([]model.Food, error) {
	return []model.Food{}, nil
}

// The athlete's words reach the provider and nothing else: not a log line,
// not an error (spec 051 FR-027).
func TestTheRequestInWordsIsNeverLogged(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(previous)

	const words = "zanzibar-pineapple-secret"
	ctx := context.Background()
	for name, set := range map[string]func(*draftHarness){
		"a written draft":      func(h *draftHarness) { h.writer.proposal = goodProposal() },
		"a failed call":        func(h *draftHarness) { h.writer.err = errors.New("provider said: " + words) },
		"an unusable answer":   func(h *draftHarness) { h.writer.proposal = &PrepDraftProposal{Reason: words} },
		"a ledger that breaks": func(h *draftHarness) { h.writer.proposal = goodProposal(); h.ledger.finishErr = errors.New("db") },
	} {
		h := newDraftHarness(true)
		set(h)
		req := lunchDinner()
		req.Request = words
		if _, err := h.svc.Draft(ctx, uuid.New(), req); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// And a refusal carries the field, not the words.
	h := newDraftHarness(true)
	req := lunchDinner()
	req.Request = words + strings.Repeat("x", 200)
	_, err := h.svc.Draft(ctx, uuid.New(), req)
	if err == nil || strings.Contains(err.Error(), words) {
		t.Errorf("refusal = %v", err)
	}
	if logs.Len() == 0 {
		t.Fatal("nothing was logged, so the check proves nothing")
	}
	if strings.Contains(logs.String(), words) || strings.Contains(logs.String(), "Chicken and rice bowl") {
		t.Errorf("the request or the answer was logged:\n%s", logs.String())
	}
}

func validAccept() model.AcceptPrepDraftRequest {
	lunch := model.MealSectionLunch
	note := "  Keeps 4 days.  "
	item := model.MealItemInput{Food: model.FoodRef{ID: uuid.New()}, Serving: model.Serving{Label: "1 oz", Grams: 28.35}, Amount: 5.5}
	return model.AcceptPrepDraftRequest{
		OperationKey: " accept:1 ",
		Meals: []model.AcceptPrepDraftMeal{
			{Name: "  Chicken bowl ", Section: &lunch, Items: []model.MealItemInput{item}, Portions: 5, Note: &note},
			{Name: "Beef skillet", Items: []model.MealItemInput{item, {Food: model.FoodRef{ID: uuid.New()}, Serving: model.Serving{Label: "14 g", Grams: 14}, Amount: 1}}, Portions: 30},
		},
	}
}

func TestAcceptNormalizesAndSavesOnce(t *testing.T) {
	h := newDraftHarness(false)
	accepted, err := h.svc.Accept(context.Background(), uuid.New(), validAccept())
	if err != nil || accepted == nil || len(accepted.Meals) != 2 {
		t.Fatalf("accept = %+v, %v", accepted, err)
	}
	if h.accept.calls != 1 || h.accept.key != "accept:1" || len(h.accept.hash) != 64 {
		t.Errorf("dao call: %d, key %q, hash %q", h.accept.calls, h.accept.key, h.accept.hash)
	}
	if h.accept.meals[0].Name != "Chicken bowl" || h.accept.meals[0].Note == nil || *h.accept.meals[0].Note != "Keeps 4 days." || h.accept.meals[1].Note != nil {
		t.Errorf("meals reached the dao as %+v", h.accept.meals)
	}
	// The same request hashes the same; a different one does not.
	first := h.accept.hash
	if _, err := h.svc.Accept(context.Background(), uuid.New(), validAccept()); err != nil {
		t.Fatal(err)
	}
	other := validAccept()
	other.Meals[0].Portions = 4
	if _, err := h.svc.Accept(context.Background(), uuid.New(), other); err != nil || h.accept.hash == first {
		t.Errorf("a different draft hashed the same: %v", err)
	}
	boom := errors.New("boom")
	h.accept.err = boom
	if _, err := h.svc.Accept(context.Background(), uuid.New(), validAccept()); !errors.Is(err, boom) {
		t.Errorf("error = %v", err)
	}
}

func TestAcceptValidation(t *testing.T) {
	brunch := model.MealSection("brunch")
	long := strings.Repeat("n", 601)
	cases := map[string]struct {
		field  string
		meal   int // -1 when no meal is named
		index  int // -1 when no item is named
		mutate func(*model.AcceptPrepDraftRequest)
	}{
		"no key":             {"operation_key", -1, -1, func(r *model.AcceptPrepDraftRequest) { r.OperationKey = "  " }},
		"no meals":           {"meals", -1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals = nil }},
		"five meals":         {"meals", -1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals = append(r.Meals, r.Meals[0], r.Meals[0], r.Meals[0]) }},
		"a blank name":       {"meals", 1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[1].Name = "   " }},
		"a long name":        {"meals", 0, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[0].Name = strings.Repeat("n", 61) }},
		"an unknown heading": {"meals", 0, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[0].Section = &brunch }},
		"no items":           {"meals", 1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[1].Items = nil }},
		"a bad item":         {"meals", 1, 1, func(r *model.AcceptPrepDraftRequest) { r.Meals[1].Items[1].Amount = 0 }},
		"no portions":        {"meals", 0, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[0].Portions = 0 }},
		"too many portions":  {"meals", 1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[1].Portions = 31 }},
		"a long note":        {"meals", 1, -1, func(r *model.AcceptPrepDraftRequest) { r.Meals[1].Note = &long }},
	}
	for name, c := range cases {
		h := newDraftHarness(false)
		req := validAccept()
		c.mutate(&req)
		_, err := h.svc.Accept(context.Background(), uuid.New(), req)
		var validation *model.ValidationError
		if !errors.As(err, &validation) || validation.Field != c.field {
			t.Errorf("%s: error = %v, want field %s", name, err, c.field)
			continue
		}
		if (c.meal < 0) != (validation.Meal == nil) || (validation.Meal != nil && *validation.Meal != c.meal) {
			t.Errorf("%s: meal = %v, want %d", name, validation.Meal, c.meal)
		}
		if (c.index < 0) != (validation.Index == nil) || (validation.Index != nil && *validation.Index != c.index) {
			t.Errorf("%s: index = %v, want %d", name, validation.Index, c.index)
		}
		if h.accept.calls != 0 {
			t.Errorf("%s: the dao was called", name)
		}
	}
}

func TestEngineMealName(t *testing.T) {
	food := func(id string) nutritionplan.Food {
		f, _ := nutritionplan.PantryFood(id)
		return f
	}
	item := func(id string) nutritionplan.PrepItem {
		f := food(id)
		return nutritionplan.PrepItem{Food: f, Role: f.Role}
	}
	cases := map[string][]nutritionplan.PrepItem{
		"Meal":                          nil,
		"Chicken breast":                {item("chicken_breast")},
		"Chicken breast and white rice": {item("chicken_breast"), item("olive_oil"), item("white_rice")},
		"Chicken breast and olive oil":  {item("chicken_breast"), item("olive_oil")},
		"Eggs and egg whites":           {item("eggs"), item("egg_whites")},
	}
	for want, items := range cases {
		if got := engineMealName(nutritionplan.PrepMeal{Items: items}); got != want {
			t.Errorf("name = %q, want %q", got, want)
		}
	}
	long := nutritionplan.PrepItem{Food: nutritionplan.Food{Name: strings.Repeat("Very long food name ", 5)}, Role: nutritionplan.RoleProtein}
	if got := engineMealName(nutritionplan.PrepMeal{Items: []nutritionplan.PrepItem{long}}); len([]rune(got)) > model.MaxSavedMealNameLength || strings.HasSuffix(got, " ") {
		t.Errorf("long name = %q", got)
	}
}

// A meal built for a food the catalog did not return, or whose catalog
// facts moved it off its share, is not offered.
func TestPrepDraftMealRefusesWhatTheCatalogCannotBack(t *testing.T) {
	h := newDraftHarness(false)
	pantry, err := h.svc.pantryFoods(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	built, _ := nutritionplan.BuildPrepMeals(nutritionplan.PrepInput{Day: nutritionplan.NewPrepDay(180, 300, 80), Sections: []string{"lunch"}})
	if _, ok := prepDraftMeal(built[0], 5, pantry); !ok {
		t.Fatal("a meal of the engine's is refused")
	}
	missing := map[string]model.Food{}
	if _, ok := prepDraftMeal(built[0], 5, missing); ok {
		t.Error("a meal with a food missing from the catalog is offered")
	}
	// The catalog's facts for the chicken changed: the meal no longer meets its share.
	moved := map[string]model.Food{}
	for id, food := range pantry {
		if id == "chicken_breast" {
			food.Per100g = model.Per100g{EnergyKcal: 400, ProteinG: 5, CarbsG: 0, FatG: 40}
		}
		moved[id] = food
	}
	if _, ok := prepDraftMeal(built[0], 5, moved); ok {
		t.Error("a meal off its share is offered")
	}
	// The catalog lost the unit serving: the amount can no longer be saved.
	unserved := map[string]model.Food{}
	for id, food := range pantry {
		food.Servings = []model.Serving{model.HundredGramServing}
		unserved[id] = food
	}
	if _, ok := prepDraftMeal(built[0], 5, unserved); ok {
		t.Error("a meal whose serving the catalog no longer has is offered")
	}
	implausible := map[string]model.Food{}
	for id, food := range pantry {
		food.Per100g.EnergyKcal = 5000
		implausible[id] = food
	}
	if _, ok := prepDraftMeal(built[0], 5, implausible); ok {
		t.Error("a meal of foods with impossible facts is offered")
	}
}

func TestListPrepCarriesTheOffer(t *testing.T) {
	h := newDraftHarness(true)
	h.ledger.used = 2
	svc := newPrepServiceForTest(&fakePrepDAO{})
	svc.drafts = h.svc
	list, err := svc.ListPrep(context.Background(), uuid.New())
	if err != nil || list.Drafts != (model.PrepDraftsOffer{Enabled: true, Request: true, Limit: 3, RemainingToday: 1}) {
		t.Errorf("list drafts = %+v, %v", list.Drafts, err)
	}
	boom := errors.New("boom")
	h.ledger.countErr = boom
	if _, err := svc.ListPrep(context.Background(), uuid.New()); !errors.Is(err, boom) {
		t.Errorf("error = %v", err)
	}
}
