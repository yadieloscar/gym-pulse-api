package nutritionplan

import (
	"math"
	"slices"
	"testing"
)

// prepDays are day targets across the calculator's goals and body sizes, plus
// hand-set ones at the edges of what an athlete may type.
func prepDays(t *testing.T) []DayMacros {
	t.Helper()
	days := []DayMacros{}
	for _, goal := range Goals {
		for _, body := range []struct {
			weight, height float64
			sex            string
		}{{110, 60, SexFemale}, {180, 70, SexMale}, {300, 78, SexMale}} {
			in := imperialMale()
			in.Goal, in.Weight, in.Height, in.Sex = goal.ID, body.weight, body.height, body.sex
			in = mustResolve(t, in)
			targets := Calculate(in)
			days = append(days, NewPrepDay(targets.ProteinG, targets.CarbsG, targets.FatG))
		}
	}
	for kcal := 1400; kcal <= 4200; kcal += 400 {
		for _, proteinPct := range []int{15, 25, 35} {
			for _, fatPct := range []int{20, 30, 40} {
				protein, fat := kcal*proteinPct/100/4, kcal*fatPct/100/9
				days = append(days, NewPrepDay(protein, (kcal-4*protein-9*fat)/4, fat))
			}
		}
	}
	return days
}

// sectionSubsets is every non-empty choice of the four headings.
func sectionSubsets() [][]string {
	subsets := [][]string{}
	for mask := 1; mask < 1<<len(PrepSections); mask++ {
		subset := []string{}
		for i, section := range PrepSections {
			if mask&(1<<i) != 0 {
				subset = append(subset, section)
			}
		}
		subsets = append(subsets, subset)
	}
	return subsets
}

func prepExclusionSets() [][]string {
	sets := [][]string{nil, ExclusionTags}
	for _, tag := range ExclusionTags {
		sets = append(sets, []string{tag})
	}
	return sets
}

// assertPrepMeal checks everything a returned meal promises.
func assertPrepMeal(t *testing.T, meal PrepMeal, day DayMacros, excluded []string) {
	t.Helper()
	share, ok := PrepShare(day, meal.Section)
	if !ok || share != meal.Share {
		t.Fatalf("%s: share %+v, want %+v", meal.Section, meal.Share, share)
	}
	if !WithinPrepTolerance(meal.Provided.EnergyKcal, meal.Provided.ProteinG, share) {
		t.Fatalf("%s for %+v: provides %d kcal and %.1f g protein against a share of %d kcal and %d g", meal.Section, day, meal.Provided.EnergyKcal, meal.Provided.ProteinG, share.EnergyKcal, share.ProteinG)
	}
	if len(meal.Items) < 1 || len(meal.Items) > 20 {
		t.Fatalf("%s: %d items", meal.Section, len(meal.Items))
	}
	var sum Provided
	ids := map[string]bool{}
	for _, item := range meal.Items {
		f := item.Food
		if ids[f.ID] {
			t.Fatalf("%s: %s appears twice", meal.Section, f.ID)
		}
		ids[f.ID] = true
		if !f.Allowed(excluded) {
			t.Fatalf("%s: %s carries an excluded tag %v", meal.Section, f.ID, excluded)
		}
		// The amount sits on the food's step and inside what a meal item holds.
		if steps := item.Units / f.Step; math.Abs(steps-math.Round(steps)) > 1e-6 || item.Units <= 0 {
			t.Fatalf("%s: %v of %s is off its step of %v", meal.Section, item.Units, f.ID, f.Step)
		}
		if f.Unit == UnitGram {
			if item.Grams <= 0 || item.Grams > 5000 {
				t.Fatalf("%s: %v g of %s", meal.Section, item.Grams, f.ID)
			}
		} else if item.Units < 0.1 || item.Units > 50 {
			t.Fatalf("%s: %v units of %s", meal.Section, item.Units, f.ID)
		}
		// The entry rule: per 100 g x serving grams x amount / 100.
		factor := f.GramsPerUnit * item.Units / 100
		if f.Unit == UnitGram {
			factor = item.Grams / 100
		}
		if want := int(math.Round(round(f.Kcal, 1) * factor)); item.EnergyKcal != want {
			t.Fatalf("%s: %s is %d kcal, want %d", meal.Section, f.ID, item.EnergyKcal, want)
		}
		if want := round(round(f.Protein, 1)*factor, 1); item.ProteinG != want {
			t.Fatalf("%s: %s is %v g protein, want %v", meal.Section, f.ID, item.ProteinG, want)
		}
		sum = sum.plus(Provided{EnergyKcal: item.EnergyKcal, ProteinG: item.ProteinG, CarbsG: item.CarbsG, FatG: item.FatG})
	}
	if sum != meal.Provided {
		t.Fatalf("%s: provided %+v, items sum to %+v", meal.Section, meal.Provided, sum)
	}
}

func prepIDs(meal PrepMeal) []string {
	ids := []string{}
	for _, item := range meal.Items {
		ids = append(ids, item.Food.ID)
	}
	return ids
}

func TestPrepShareIsTheTemplateMeal(t *testing.T) {
	day := NewPrepDay(200, 400, 100)
	want := map[string]DayMacros{
		PrepBreakfast: newDayMacros(50, 100, 30),
		PrepLunch:     newDayMacros(50, 80, 30),
		PrepSnacks:    newDayMacros(50, 140, 10),
		PrepDinner:    newDayMacros(50, 80, 30),
	}
	sum := 0
	for section, share := range want {
		got, ok := PrepShare(day, section)
		if !ok || got != share {
			t.Errorf("PrepShare(%s) = %+v, %v; want %+v", section, got, ok, share)
		}
		sum += got.EnergyKcal
	}
	if sum != day.EnergyKcal {
		t.Errorf("the four shares hold %d kcal, the day %d", sum, day.EnergyKcal)
	}
	if _, ok := PrepShare(day, "brunch"); ok {
		t.Error("an unknown heading has a share")
	}
	if !IsPrepSection(PrepSnacks) || IsPrepSection("") {
		t.Error("IsPrepSection is wrong")
	}
	if got := NewPrepDay(-5, 10, 2); got != newDayMacros(0, 10, 2) {
		t.Errorf("NewPrepDay with a negative macro = %+v", got)
	}
}

// Every well-formed request is answered: every heading, in order, within the
// tolerance, from allowed foods (spec 051 FR-023, FR-025, SC-009).
func TestBuildPrepMealsMatrix(t *testing.T) {
	cases := 0
	for _, day := range prepDays(t) {
		for _, sections := range sectionSubsets() {
			for _, excluded := range prepExclusionSets() {
				for variant := range 3 {
					meals, unfilled := BuildPrepMeals(PrepInput{Day: day, Sections: sections, Exclusions: excluded, Variant: variant})
					if len(unfilled) != 0 {
						t.Fatalf("day %+v, %v, without %v, variant %d: unfilled %v", day, sections, excluded, variant, unfilled)
					}
					got := []string{}
					for _, meal := range meals {
						got = append(got, meal.Section)
						assertPrepMeal(t, meal, day, excluded)
					}
					if !slices.Equal(got, sections) {
						t.Fatalf("meals for %v came back as %v", sections, got)
					}
					cases++
				}
			}
		}
	}
	if cases < 10000 {
		t.Fatalf("the matrix ran %d cases", cases)
	}
}

func TestPrepVariantZeroIsTheTemplatesChoice(t *testing.T) {
	in := mustResolve(t, imperialMale())
	targets := Calculate(in)
	day := NewPrepDay(targets.ProteinG, targets.CarbsG, targets.FatG)
	template := Build(in, targets).Templates[0]
	meals, _ := BuildPrepMeals(PrepInput{Day: day, Sections: PrepSections})
	for _, meal := range meals {
		want := template.Meals[prepSlots[meal.Section]-1]
		if !slices.Equal(prepIDs(meal), itemIDs(want)) {
			t.Errorf("%s: foods %v, the template's meal has %v", meal.Section, prepIDs(meal), itemIDs(want))
		}
		if meal.Provided.EnergyKcal != want.Provided.EnergyKcal && !WithinPrepTolerance(meal.Provided.EnergyKcal, meal.Provided.ProteinG, meal.Share) {
			t.Errorf("%s: %d kcal, the template's meal %d", meal.Section, meal.Provided.EnergyKcal, want.Provided.EnergyKcal)
		}
	}
}

func TestPrepVariantStartsFromAnotherPair(t *testing.T) {
	day := NewPrepDay(180, 300, 80)
	first, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}})
	second, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}, Variant: 1})
	third, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}, Variant: 2})
	if got := prepIDs(first[0])[:1]; !slices.Equal(got, []string{"chicken_breast"}) {
		t.Fatalf("variant 0 leads with %v", got)
	}
	// The carbohydrate food changes first, then the protein.
	if a, b := prepIDs(first[0]), prepIDs(second[0]); a[0] != b[0] || slices.Equal(a, b) {
		t.Errorf("variant 1 = %v after %v", b, a)
	}
	if a, c := prepIDs(first[0]), prepIDs(third[0]); a[0] == c[0] {
		t.Errorf("variant 2 kept the protein: %v after %v", c, a)
	}
	// A variant past the number of pairs wraps to the start; a negative one is the start.
	pairs := len(prepPairs(len(prepCandidates(RoleProtein, 2, nil, nil, nil)), len(prepCandidates(RoleCarb, 2, nil, nil, nil))))
	wrapped, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}, Variant: pairs})
	negative, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}, Variant: -3})
	if !slices.Equal(prepIDs(wrapped[0]), prepIDs(first[0])) || !slices.Equal(prepIDs(negative[0]), prepIDs(first[0])) {
		t.Errorf("wrapped %v, negative %v, first %v", prepIDs(wrapped[0]), prepIDs(negative[0]), prepIDs(first[0]))
	}
}

func TestPrepUsesPreferredFoodsAndSpreadsThem(t *testing.T) {
	day := NewPrepDay(180, 300, 80)
	meals, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch, PrepDinner}, PreferredProteins: []string{"ground_beef_93"}, PreferredCarbs: []string{"white_rice"}})
	for _, meal := range meals {
		ids := prepIDs(meal)
		if !slices.Contains(ids, "ground_beef_93") || !slices.Contains(ids, "white_rice") {
			t.Errorf("%s: %v does not use the preferred foods", meal.Section, ids)
		}
	}
	// With no preference a second meal takes a protein the first did not.
	plain, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch, PrepDinner}})
	if prepIDs(plain[0])[0] == prepIDs(plain[1])[0] {
		t.Errorf("lunch and dinner both lead with %s", prepIDs(plain[0])[0])
	}
	// A preferred food that is excluded is never used.
	excluded, _ := BuildPrepMeals(PrepInput{Day: day, Sections: []string{PrepLunch}, PreferredProteins: []string{"ground_beef_93"}, Exclusions: []string{TagRedMeat}})
	if slices.Contains(prepIDs(excluded[0]), "ground_beef_93") {
		t.Errorf("an excluded preferred food was served: %v", prepIDs(excluded[0]))
	}
}

func TestPrepCandidatesRankLikeTheTemplate(t *testing.T) {
	ids := func(foods []Food) []string {
		out := []string{}
		for _, f := range foods {
			out = append(out, f.ID)
		}
		return out
	}
	// Suited to lunch first, then every other selectable protein; the lean companion is never a candidate.
	got := ids(prepCandidates(RoleProtein, 2, nil, nil, nil))
	if want := []string{"chicken_breast", "ground_beef_93", "sirloin_steak", "eggs", "greek_yogurt", "whey"}; !slices.Equal(got, want) {
		t.Errorf("lunch proteins = %v, want %v", got, want)
	}
	// A used food moves behind the unused suited ones; a preferred food leads even when it does not suit the meal.
	got = ids(prepCandidates(RoleProtein, 2, []string{"whey"}, nil, []string{"chicken_breast"}))
	if want := []string{"whey", "ground_beef_93", "sirloin_steak", "chicken_breast", "eggs", "greek_yogurt"}; !slices.Equal(got, want) {
		t.Errorf("lunch proteins with a preference and a used food = %v, want %v", got, want)
	}
	if got := ids(prepCandidates(RoleFat, 2, nil, []string{TagDairy, TagNuts}, nil)); !slices.Equal(got, []string{"olive_oil", "avocado"}) {
		t.Errorf("lunch fats without dairy and nuts = %v", got)
	}
	if got := prepPairs(2, 3); !slices.Equal(got, [][2]int{{0, 0}, {0, 1}, {1, 0}, {0, 2}, {1, 1}, {1, 2}}) {
		t.Errorf("prepPairs(2, 3) = %v", got)
	}
	if got := prepPairs(0, 3); len(got) != 0 {
		t.Errorf("prepPairs with no protein = %v", got)
	}
}

// A target no allowed food can reach is left unfilled, never bent to fit.
func TestPrepLeavesAnUnreachableHeadingUnfilled(t *testing.T) {
	// All of the day's energy is protein and dairy is out: every protein food
	// left carries too much fat to sit within a tenth of both numbers.
	meals, unfilled := BuildPrepMeals(PrepInput{Day: NewPrepDay(200, 0, 0), Sections: PrepSections, Exclusions: []string{TagDairy}})
	if len(meals) != 0 || !slices.Equal(unfilled, PrepSections) {
		t.Errorf("meals %d, unfilled %v", len(meals), unfilled)
	}
	// No protein in the day at all.
	meals, unfilled = BuildPrepMeals(PrepInput{Day: NewPrepDay(0, 300, 60), Sections: []string{PrepDinner, PrepLunch}})
	if len(meals) != 0 || !slices.Equal(unfilled, []string{PrepLunch, PrepDinner}) {
		t.Errorf("meals %d, unfilled %v", len(meals), unfilled)
	}
	// A heading that is not one of the four is ignored, not built.
	meals, unfilled = BuildPrepMeals(PrepInput{Day: NewPrepDay(180, 300, 80), Sections: []string{"brunch"}})
	if len(meals) != 0 || len(unfilled) != 0 {
		t.Errorf("an unknown heading gave meals %d, unfilled %v", len(meals), unfilled)
	}
}

func TestWithinPrepTolerance(t *testing.T) {
	share := newDayMacros(50, 80, 30) // 790 kcal
	for _, c := range []struct {
		kcal    int
		protein float64
		want    bool
	}{
		{790, 50, true}, {869, 55, true}, {711, 45, true},
		{870, 50, false}, {710, 50, false}, {790, 55.1, false}, {790, 44.9, false},
	} {
		if got := WithinPrepTolerance(c.kcal, c.protein, share); got != c.want {
			t.Errorf("WithinPrepTolerance(%d, %v) = %v", c.kcal, c.protein, got)
		}
	}
	if WithinPrepTolerance(0, 0, DayMacros{}) || WithinPrepTolerance(100, 0, newDayMacros(0, 25, 0)) {
		t.Error("a share without energy or protein can be met")
	}
}

func pantryPick(t *testing.T, id string, grams float64) PrepPick {
	t.Helper()
	f, ok := PantryFood(id)
	if !ok {
		t.Fatalf("no pantry food %q", id)
	}
	return PrepPick{Food: f, Grams: grams}
}

func TestSizeFoodsBringsAProposedMealToItsShare(t *testing.T) {
	day := NewPrepDay(180, 300, 80)
	// A sensible dish at roughly the right size, and the same dish proposed at half and at twice the size.
	for _, scale := range []float64{1, 0.5, 2} {
		picks := []PrepPick{pantryPick(t, "chicken_breast", 150*scale), pantryPick(t, "white_rice", 250*scale), pantryPick(t, "olive_oil", 12*scale)}
		meal, ok := SizeFoods(day, PrepLunch, picks)
		if !ok {
			t.Fatalf("scale %v: not sized", scale)
		}
		assertPrepMeal(t, meal, day, nil)
		if !slices.Equal(prepIDs(meal), []string{"chicken_breast", "white_rice", "olive_oil"}) {
			t.Errorf("scale %v: foods %v", scale, prepIDs(meal))
		}
	}
}

func TestSizeFoodsKeepsProportionsInsideAGroup(t *testing.T) {
	day := NewPrepDay(200, 320, 90)
	// Two proteins at 2:1 and two other foods at 3:1 by weight.
	picks := []PrepPick{pantryPick(t, "chicken_breast", 120), pantryPick(t, "ground_beef_93", 60), pantryPick(t, "potatoes", 300), pantryPick(t, "sweet_potatoes", 100)}
	meal, ok := SizeFoods(day, PrepDinner, picks)
	if !ok {
		t.Fatal("not sized")
	}
	assertPrepMeal(t, meal, day, nil)
	grams := map[string]float64{}
	for _, item := range meal.Items {
		grams[item.Food.ID] = item.Grams
	}
	// Steps and the one-step nudge move a weight by at most two steps of half an ounce.
	if ratio := grams["chicken_breast"] / grams["ground_beef_93"]; ratio < 1.5 || ratio > 2.6 {
		t.Errorf("proteins went from 2:1 to %.2f:1 (%v)", ratio, grams)
	}
	if ratio := grams["potatoes"] / grams["sweet_potatoes"]; ratio < 2.4 || ratio > 3.7 {
		t.Errorf("the others went from 3:1 to %.2f:1 (%v)", ratio, grams)
	}
}

func TestSizeFoodsRefusesWhatItCannotSize(t *testing.T) {
	day := NewPrepDay(180, 300, 80)
	chicken := pantryPick(t, "chicken_breast", 150)
	rice := pantryPick(t, "white_rice", 250)
	cases := map[string]struct {
		section string
		picks   []PrepPick
	}{
		"no foods":               {PrepLunch, nil},
		"an unknown heading":     {"brunch", []PrepPick{chicken, rice}},
		"a weight of nothing":    {PrepLunch, []PrepPick{chicken, {Food: rice.Food, Grams: 0}}},
		"a weight that is NaN":   {PrepLunch, []PrepPick{{Food: chicken.Food, Grams: math.NaN()}, rice}},
		"no protein to speak of": {PrepLunch, []PrepPick{pantryPick(t, "olive_oil", 20), pantryPick(t, "banana", 200)}},
		// Forty times too small is past the factor of four.
		"far too small":       {PrepLunch, []PrepPick{pantryPick(t, "chicken_breast", 4), pantryPick(t, "white_rice", 6)}},
		"far too large":       {PrepLunch, []PrepPick{pantryPick(t, "chicken_breast", 4000), pantryPick(t, "white_rice", 4000)}},
		"a food with no step": {PrepLunch, []PrepPick{chicken, {Food: Food{ID: "x", Role: RoleCarb, Kcal: 100, GramsPerUnit: 1}, Grams: 100}}},
	}
	for name, c := range cases {
		if meal, ok := SizeFoods(day, c.section, c.picks); ok {
			t.Errorf("%s: sized to %+v", name, meal.Provided)
		}
	}
	if _, ok := SizeFoods(NewPrepDay(0, 300, 60), PrepLunch, []PrepPick{chicken, rice}); ok {
		t.Error("a day without protein was sized")
	}
	if _, ok := SizeFoods(day, PrepLunch, []PrepPick{{Food: Food{ID: "water", Role: RoleCarb, GramsPerUnit: 1, Step: 1}, Grams: 100}}); ok {
		t.Error("a food with no energy was sized")
	}
}

// A single group still gets one factor: protein-only and protein-free lists
// are scaled by energy and then judged like any other meal.
func TestSizeFoodsWithOneGroup(t *testing.T) {
	day := NewPrepDay(180, 300, 80)
	// Greek yogurt and whey are both protein foods; their mix can sit near the snack's share.
	meal, ok := SizeFoods(day, PrepSnacks, []PrepPick{pantryPick(t, "greek_yogurt", 300), pantryPick(t, "whey", 20), pantryPick(t, "banana", 240)})
	if !ok {
		t.Fatal("a snack of yogurt, whey, and banana was not sized")
	}
	assertPrepMeal(t, meal, day, nil)
	if _, ok := SizeFoods(day, PrepSnacks, []PrepPick{pantryPick(t, "whey", 30)}); ok {
		t.Error("whey alone cannot hold a snack's energy and protein at once")
	}
}

func TestPrepItemLimits(t *testing.T) {
	chicken, _ := PantryFood("chicken_breast")
	oil, _ := PantryFood("olive_oil")
	if _, ok := newPrepItem(chicken, RoleProtein, 0); ok {
		t.Error("nothing of a food is an item")
	}
	if _, ok := newPrepItem(chicken, RoleProtein, 50.5); ok {
		t.Error("more than 50 servings is an item")
	}
	if _, ok := newPrepItem(oil, RoleFat, 5001); ok {
		t.Error("more than 5,000 g is an item")
	}
	item, ok := newPrepItem(chicken, RoleProtein, 5.5)
	if !ok || item.Grams != 155.9 || item.EnergyKcal != 235 || item.ProteinG != 47.6 {
		t.Errorf("5.5 oz of chicken = %+v", item)
	}
	item, ok = newPrepItem(oil, RoleFat, 14)
	if !ok || item.Grams != 14 || item.EnergyKcal != 124 || item.FatG != 14 {
		t.Errorf("14 g of olive oil = %+v", item)
	}
	if _, ok := fitPrepItems(nil, newDayMacros(50, 80, 30)); ok {
		t.Error("no items fit a share")
	}
}

func TestPantry(t *testing.T) {
	pantry := Pantry()
	if len(pantry) < len(Foods) || !slices.EqualFunc(pantry[:len(Foods)], Foods, func(a, b Food) bool { return a.ID == b.ID }) {
		t.Fatal("the pantry does not start with the template's foods")
	}
	ids, fdc := map[string]bool{}, map[int]bool{}
	for _, f := range pantry {
		if f.ID == "" || ids[f.ID] || f.FDCID == 0 || fdc[f.FDCID] || f.Name == "" || f.USDAName == "" {
			t.Errorf("%q: missing or duplicate id, FDC id, or name", f.ID)
		}
		ids[f.ID], fdc[f.FDCID] = true, true
		if !slices.Contains([]string{RoleProtein, RoleCarb, RoleFat}, f.Role) {
			t.Errorf("%s: role %q", f.ID, f.Role)
		}
		if f.Kcal <= 0 || f.Protein < 0 || f.Carbs < 0 || f.Fat < 0 || f.Protein+f.Carbs+f.Fat <= 0 {
			t.Errorf("%s: facts %v kcal, %v, %v, %v", f.ID, f.Kcal, f.Protein, f.Carbs, f.Fat)
		}
		if !slices.Contains([]string{UnitOz, UnitGram, UnitCup, UnitCount}, f.Unit) || f.GramsPerUnit <= 0 || f.Step <= 0 {
			t.Errorf("%s: unit %q, grams per unit %v, step %v", f.ID, f.Unit, f.GramsPerUnit, f.Step)
		}
		for _, tag := range f.Tags {
			if !slices.Contains(ExclusionTags, tag) {
				t.Errorf("%s: unknown tag %q", f.ID, tag)
			}
		}
		if got, ok := PantryFood(f.ID); !ok || got.FDCID != f.FDCID {
			t.Errorf("PantryFood(%q) = %+v, %v", f.ID, got, ok)
		}
	}
	if _, ok := PantryFood(""); ok {
		t.Error("an empty id is a pantry food")
	}
	if _, ok := PantryFood("unicorn"); ok {
		t.Error("an unknown id is a pantry food")
	}
	rice, _ := PantryFood("white_rice")
	if rice.Allowed([]string{TagRice}) || !rice.Allowed([]string{TagDairy}) {
		t.Error("Allowed does not follow the tags")
	}
}
