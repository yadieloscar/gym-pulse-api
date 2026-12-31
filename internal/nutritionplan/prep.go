package nutritionplan

import (
	"math"
	"slices"
)

// Headings a prep draft can be built for. They are the food log's four
// headings; each maps to one of the template's four meals, so a heading's
// share of the day is the share the meal template gives that meal.
const (
	PrepBreakfast = "breakfast"
	PrepLunch     = "lunch"
	PrepDinner    = "dinner"
	PrepSnacks    = "snacks"
)

// PrepSections lists the headings in the order a draft returns them.
var PrepSections = []string{PrepBreakfast, PrepLunch, PrepDinner, PrepSnacks}

// prepSlots maps a heading to its template meal, as the app's calculator
// screen does when it logs a template meal under a heading.
var prepSlots = map[string]int{PrepBreakfast: 1, PrepLunch: 2, PrepSnacks: 3, PrepDinner: 4}

// PrepTolerance is how far a prep meal's calories and protein may sit from
// its share of the day: one tenth.
const PrepTolerance = 0.1

// Bounds on how far SizeFoods may scale the weights it is given, so a
// proposed dish stays that dish.
const (
	minSizeFactor = 0.25
	maxSizeFactor = 4.0
)

// Limits a prep item must meet to be saved as a meal item: an amount of a
// unit serving between 0.1 and 50, or a plain weight of at most 5,000 g.
const (
	minPrepUnits = 0.1
	maxPrepUnits = 50.0
	maxPrepGrams = 5000.0
)

// PrepInput is what a prep draft is built from. Day is the target the meals
// are sized to; only headings named in Sections are built.
type PrepInput struct {
	Day               DayMacros
	Sections          []string
	PreferredProteins []string
	PreferredCarbs    []string
	Exclusions        []string
	// Variant picks another combination of foods from the same inputs.
	Variant int
}

// PrepItem is one food of a prep meal. Units is the amount in Food.Unit at
// the food's step; Grams is its weight to one decimal. The four values follow
// the food log's entry rule (per 100 g x serving grams x amount / 100, energy
// to a whole kcal and macros to one decimal) on the food's facts to one
// decimal, which is how the food catalog holds them, so logging the item
// stores these numbers.
type PrepItem struct {
	Food       Food
	Role       string
	Units      float64
	Grams      float64
	EnergyKcal int
	ProteinG   float64
	CarbsG     float64
	FatG       float64
}

// PrepMeal is one meal of a draft: its heading, that heading's share of the
// day, the foods, and what one portion of them provides.
type PrepMeal struct {
	Section  string
	Share    DayMacros
	Items    []PrepItem
	Provided Provided
}

// PrepPick is a food and a weight proposed for a meal, before sizing.
type PrepPick struct {
	Food  Food
	Grams float64
}

// NewPrepDay builds a day target from whole grams; its energy is always
// 4·protein + 4·carbs + 9·fat.
func NewPrepDay(proteinG, carbsG, fatG int) DayMacros {
	return newDayMacros(max(proteinG, 0), max(carbsG, 0), max(fatG, 0))
}

// IsPrepSection reports whether section is one of the four headings.
func IsPrepSection(section string) bool {
	_, ok := prepSlots[section]
	return ok
}

// PrepShare returns a heading's share of the day: the target the meal
// template gives the meal that heading maps to.
func PrepShare(day DayMacros, section string) (DayMacros, bool) {
	slot, ok := prepSlots[section]
	if !ok {
		return DayMacros{}, false
	}
	return mealTargets(day)[slot-1], true
}

// WithinPrepTolerance reports whether calories and protein are each within
// one tenth of the share.
func WithinPrepTolerance(energyKcal int, proteinG float64, share DayMacros) bool {
	if share.EnergyKcal <= 0 || share.ProteinG <= 0 {
		return false
	}
	return math.Abs(float64(energyKcal-share.EnergyKcal)) <= PrepTolerance*float64(share.EnergyKcal)+1e-9 &&
		math.Abs(proteinG-float64(share.ProteinG)) <= PrepTolerance*float64(share.ProteinG)+1e-9
}

// BuildPrepMeals builds one meal for each requested heading, in PrepSections
// order, from the template's own foods and solver. A heading whose allowed
// foods cannot come within the tolerance of its share is returned in
// unfilled instead of as a meal.
//
// For each heading the candidate proteins and carbohydrate foods are ranked
// the way the template ranks them (preferred and suited to the meal first,
// foods not yet used in this draft before used ones). Pairs are tried from
// the Variant-th on, wrapping, so Variant 0 is the template's own choice and
// a higher Variant starts from another pair.
func BuildPrepMeals(in PrepInput) (meals []PrepMeal, unfilled []string) {
	meals, unfilled = []PrepMeal{}, []string{}
	var usedProteins, usedCarbs []string
	for _, section := range PrepSections {
		if !slices.Contains(in.Sections, section) {
			continue
		}
		meal, ok := buildPrepMeal(in, section, usedProteins, usedCarbs)
		if !ok {
			unfilled = append(unfilled, section)
			continue
		}
		for _, item := range meal.Items {
			switch item.Role {
			case RoleProtein:
				usedProteins = append(usedProteins, item.Food.ID)
			case RoleCarb:
				usedCarbs = append(usedCarbs, item.Food.ID)
			}
		}
		meals = append(meals, meal)
	}
	return meals, unfilled
}

func buildPrepMeal(in PrepInput, section string, usedProteins, usedCarbs []string) (PrepMeal, bool) {
	share, _ := PrepShare(in.Day, section)
	if share.EnergyKcal <= 0 || share.ProteinG <= 0 {
		return PrepMeal{}, false
	}
	slot := prepSlots[section]
	proteins := prepCandidates(RoleProtein, slot, in.PreferredProteins, in.Exclusions, usedProteins)
	carbs := prepCandidates(RoleCarb, slot, in.PreferredCarbs, in.Exclusions, usedCarbs)
	fats := prepCandidates(RoleFat, slot, nil, in.Exclusions, nil)
	pairs := prepPairs(len(proteins), len(carbs))
	if len(pairs) == 0 {
		return PrepMeal{}, false
	}
	start := max(in.Variant, 0) % len(pairs)
	for n := range pairs {
		pair := pairs[(start+n)%len(pairs)]
		// A meal may do without a fat source, so the solver is also asked once
		// with none when no fat food is allowed.
		tries := fats
		if len(tries) == 0 {
			tries = []Food{{}}
		}
		for _, fat := range tries {
			foods := mealFoods{protein: proteins[pair[0]], carb: carbs[pair[1]], fat: fat}
			items := roundPrepPortions(solveMeal(share, foods, in.Exclusions))
			if fitted, ok := fitPrepItems(items, share); ok {
				return newPrepMeal(section, share, fitted), true
			}
		}
	}
	return PrepMeal{}, false
}

// prepCandidates ranks the allowed, selectable foods of a role for a meal:
// preferred and suited and unused, preferred and suited, any preferred food
// unused, any preferred food, suited and unused, suited, then the rest. The
// first candidate is therefore the food the template would pick.
func prepCandidates(role string, slot int, preferred, excluded, used []string) []Food {
	var suited []Food
	for _, id := range slotOrder[role][slot] {
		if f, ok := FoodByID(id); ok {
			suited = append(suited, f)
		}
	}
	var all []Food
	for _, f := range Foods {
		if f.Role == role {
			all = append(all, f)
		}
	}
	isPreferred := func(f Food) bool { return slices.Contains(preferred, f.ID) }
	isUnused := func(f Food) bool { return !slices.Contains(used, f.ID) }
	always := func(Food) bool { return true }
	tiers := []struct {
		from []Food
		keep []func(Food) bool
	}{
		{from: suited, keep: []func(Food) bool{isPreferred, isUnused}},
		{from: suited, keep: []func(Food) bool{isPreferred}},
		{from: all, keep: []func(Food) bool{isPreferred, isUnused}},
		{from: all, keep: []func(Food) bool{isPreferred}},
		{from: suited, keep: []func(Food) bool{isUnused}},
		{from: suited, keep: []func(Food) bool{always}},
		{from: all, keep: []func(Food) bool{always}},
	}
	out := []Food{}
	seen := map[string]bool{}
	for _, tier := range tiers {
		for _, f := range tier.from {
			if seen[f.ID] || !f.Selectable || !f.allowed(excluded) {
				continue
			}
			ok := true
			for _, keep := range tier.keep {
				ok = ok && keep(f)
			}
			if ok {
				seen[f.ID] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// prepPairs lists every (protein, carbohydrate) index pair ordered by how far
// down the two rankings it reaches, the carbohydrate food changing first.
func prepPairs(proteins, carbs int) [][2]int {
	pairs := make([][2]int, 0, proteins*carbs)
	for sum := 0; sum <= proteins+carbs-2; sum++ {
		for p := 0; p <= sum && p < proteins; p++ {
			if c := sum - p; c < carbs {
				pairs = append(pairs, [2]int{p, c})
			}
		}
	}
	return pairs
}

// roundPrepPortions rounds solved weights to each food's step, protein foods
// first, then carbohydrate, then fat, dropping any that round to nothing.
func roundPrepPortions(portions []portion) []PrepItem {
	roleOrder := map[string]int{RoleProtein: 0, RoleCarb: 1, RoleFat: 2}
	slices.SortStableFunc(portions, func(a, b portion) int { return roleOrder[a.role] - roleOrder[b.role] })
	items := make([]PrepItem, 0, len(portions))
	for _, p := range portions {
		if p.food.GramsPerUnit <= 0 || p.food.Step <= 0 {
			continue
		}
		if item, ok := newPrepItem(p.food, p.role, math.Round(p.grams/p.food.GramsPerUnit/p.food.Step)*p.food.Step); ok {
			items = append(items, item)
		}
	}
	return items
}

// newPrepItem values units of a food by the food log's entry rule. ok is
// false when the amount is nothing or outside what a meal item may hold.
func newPrepItem(f Food, role string, units float64) (PrepItem, bool) {
	units = round(units, 2)
	grams := round(units*f.GramsPerUnit, 1)
	if units <= 0 || grams <= 0 {
		return PrepItem{}, false
	}
	// A food measured in grams is logged as a plain weight with an amount of
	// 1; any other food as an amount of its unit serving.
	factor := grams / 100
	if f.Unit != UnitGram {
		if units < minPrepUnits || units > maxPrepUnits {
			return PrepItem{}, false
		}
		factor = f.GramsPerUnit * units / 100
	} else if grams > maxPrepGrams {
		return PrepItem{}, false
	}
	return PrepItem{
		Food:       f,
		Role:       role,
		Units:      units,
		Grams:      grams,
		EnergyKcal: int(math.Round(round(f.Kcal, 1) * factor)),
		ProteinG:   round(round(f.Protein, 1)*factor, 1),
		CarbsG:     round(round(f.Carbs, 1)*factor, 1),
		FatG:       round(round(f.Fat, 1)*factor, 1),
	}, true
}

func newPrepMeal(section string, share DayMacros, items []PrepItem) PrepMeal {
	meal := PrepMeal{Section: section, Share: share, Items: items}
	for _, item := range items {
		meal.Provided = meal.Provided.plus(Provided{EnergyKcal: item.EnergyKcal, ProteinG: item.ProteinG, CarbsG: item.CarbsG, FatG: item.FatG})
	}
	return meal
}

// fitPrepItems returns the items when they are within the tolerance of the
// share. When step rounding left them outside it, the three foods that carry
// the most energy are each tried one step up and down, and the closest
// combination that is within the tolerance wins.
func fitPrepItems(items []PrepItem, share DayMacros) ([]PrepItem, bool) {
	if len(items) == 0 {
		return nil, false
	}
	if provided := newPrepMeal("", share, items).Provided; WithinPrepTolerance(provided.EnergyKcal, provided.ProteinG, share) {
		return items, true
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return items[b].EnergyKcal - items[a].EnergyKcal })
	order = order[:min(len(order), 3)]

	var best []PrepItem
	bestErr := math.Inf(1)
	deltas := []float64{0, 1, -1}
	steps := make([]float64, len(order))
	var try func(depth int)
	try = func(depth int) {
		if depth < len(order) {
			for _, d := range deltas {
				steps[depth] = d
				try(depth + 1)
			}
			return
		}
		candidate := slices.Clone(items)
		for n, index := range order {
			item := candidate[index]
			moved, ok := newPrepItem(item.Food, item.Role, item.Units+steps[n]*item.Food.Step)
			if !ok {
				return
			}
			candidate[index] = moved
		}
		provided := newPrepMeal("", share, candidate).Provided
		if !WithinPrepTolerance(provided.EnergyKcal, provided.ProteinG, share) {
			return
		}
		kcalGap := float64(provided.EnergyKcal-share.EnergyKcal) / float64(share.EnergyKcal)
		proteinGap := (provided.ProteinG - float64(share.ProteinG)) / float64(share.ProteinG)
		if err := kcalGap*kcalGap + proteinGap*proteinGap; err < bestErr-1e-12 {
			best, bestErr = candidate, err
		}
	}
	try(0)
	return best, best != nil
}

// SizeFoods scales a proposed list of foods and weights to a heading's share
// of the day. Protein foods share one factor and every other food another,
// solved so the meal lands on the share's calories and protein; each factor
// is held between a quarter and four times what was proposed, so the
// proportions inside each group, and so the dish, are kept. Weights are then
// rounded to each food's step. ok is false when the list is empty or the
// rounded meal is not within the tolerance.
func SizeFoods(day DayMacros, section string, picks []PrepPick) (PrepMeal, bool) {
	share, ok := PrepShare(day, section)
	if !ok || share.EnergyKcal <= 0 || share.ProteinG <= 0 || len(picks) == 0 {
		return PrepMeal{}, false
	}
	// Energy and protein each group supplies at the proposed weights.
	var kcalA, proteinA, kcalB, proteinB float64
	for _, pick := range picks {
		if pick.Grams <= 0 || math.IsNaN(pick.Grams) || math.IsInf(pick.Grams, 0) {
			return PrepMeal{}, false
		}
		kcal := round(pick.Food.Kcal, 1) / 100 * pick.Grams
		protein := round(pick.Food.Protein, 1) / 100 * pick.Grams
		if pick.Food.Role == RoleProtein {
			kcalA, proteinA = kcalA+kcal, proteinA+protein
		} else {
			kcalB, proteinB = kcalB+kcal, proteinB+protein
		}
	}
	if kcalA+kcalB <= 0 {
		return PrepMeal{}, false
	}
	wantKcal, wantProtein := float64(share.EnergyKcal), float64(share.ProteinG)
	// One factor for everything is the answer when a group is missing or the
	// two groups are the same mix of energy and protein.
	factorA := wantKcal / (kcalA + kcalB)
	factorB := factorA
	if det := kcalA*proteinB - kcalB*proteinA; kcalA > 0 && kcalB > 0 && math.Abs(det) > 1e-9 {
		factorA = (wantKcal*proteinB - kcalB*wantProtein) / det
		factorB = (kcalA*wantProtein - wantKcal*proteinA) / det
	}
	factorA = math.Min(math.Max(factorA, minSizeFactor), maxSizeFactor)
	factorB = math.Min(math.Max(factorB, minSizeFactor), maxSizeFactor)

	items := make([]PrepItem, 0, len(picks))
	for _, pick := range picks {
		f := pick.Food
		if f.GramsPerUnit <= 0 || f.Step <= 0 {
			return PrepMeal{}, false
		}
		factor := factorB
		if f.Role == RoleProtein {
			factor = factorA
		}
		units := math.Round(pick.Grams*factor/f.GramsPerUnit/f.Step) * f.Step
		// A food too small for its step is left out; the check below still
		// decides whether the meal stands without it.
		if item, ok := newPrepItem(f, f.Role, units); ok {
			items = append(items, item)
		}
	}
	fitted, ok := fitPrepItems(items, share)
	if !ok {
		return PrepMeal{}, false
	}
	return newPrepMeal(section, share, fitted), true
}
