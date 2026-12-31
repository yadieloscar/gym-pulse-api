package service

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/nutritionplan"
)

// PrepDraftService builds prep drafts and saves the ones an athlete accepts.
// A draft is one meal for each chosen heading, sized to that heading's share
// of the athlete's daily target. Claude chooses the foods and writes the
// words where the provider is configured and the athlete is under the day's
// limit; otherwise this service's own engine does. Either way every number
// in a draft is computed here from food facts, and building a draft stores
// nothing but a row in the limit ledger. See docs/CONTRACTS.md "Meal prep".
type PrepDraftService interface {
	// Offer says what drafts the athlete can ask for today.
	Offer(ctx context.Context, userID uuid.UUID) (model.PrepDraftsOffer, error)
	Draft(ctx context.Context, userID uuid.UUID, req model.PrepDraftRequest) (*model.PrepDraft, error)
	Accept(ctx context.Context, userID uuid.UUID, req model.AcceptPrepDraftRequest) (*model.AcceptedPrepDraft, error)
}

// PrepDraftTargets reads the daily target in force on a local date.
type PrepDraftTargets interface {
	GetCurrentTarget(ctx context.Context, userID uuid.UUID, localToday string) (*model.NutritionTarget, error)
}

// PrepDraftPlans reads the athlete's saved calculated plan.
type PrepDraftPlans interface {
	Get(ctx context.Context, userID uuid.UUID) (*model.NutritionProfile, error)
}

// PrepDraftProvider is the model provider's side of drafts. A nil Writer
// means the engine writes every draft and no ledger is kept.
type PrepDraftProvider struct {
	Writer  PrepDraftWriter
	Ledger  dao.PrepDraftDAO
	Model   string
	Limit   int
	Timeout time.Duration
}

// defaultFatShare is the part of the day's calories given to fat when
// neither the daily target nor a saved calculated plan says how much:
// thirty percent, the middle of the 20 to 35 percent range the Dietary
// Guidelines for Americans give adults.
const defaultFatShare = 0.30

type prepDraftService struct {
	targets  PrepDraftTargets
	plans    PrepDraftPlans
	profiles dao.TrainingProfileDAO
	catalog  TemplateFoodCatalog
	accept   dao.PrepAcceptDAO
	provider PrepDraftProvider
	now      func() time.Time

	pantryMu sync.Mutex
	pantry   map[string]model.Food
}

// NewPrepDraftService wires the reads a draft is built from, the catalog its
// foods are written to, and the DAO that saves an accepted draft.
func NewPrepDraftService(targets PrepDraftTargets, plans PrepDraftPlans, profiles dao.TrainingProfileDAO, catalog TemplateFoodCatalog, accept dao.PrepAcceptDAO, provider PrepDraftProvider) PrepDraftService {
	if provider.Writer == nil || provider.Ledger == nil || provider.Limit < 1 {
		provider = PrepDraftProvider{}
	}
	return &prepDraftService{targets: targets, plans: plans, profiles: profiles, catalog: catalog, accept: accept, provider: provider, now: time.Now}
}

func (s *prepDraftService) usesClaude() bool { return s.provider.Writer != nil }

// localDay returns the athlete's local date and when their next day starts.
// An athlete without a profile, or with a time zone this server cannot
// load, is placed in UTC: a draft does not depend on the hour.
func (s *prepDraftService) localDay(ctx context.Context, userID uuid.UUID) (string, time.Time, error) {
	now := s.now()
	timezone := "UTC"
	profile, err := s.profiles.Get(ctx, userID)
	var notFound *model.NotFoundError
	switch {
	case errors.As(err, &notFound):
	case err != nil:
		return "", time.Time{}, err
	default:
		timezone = profile.Timezone
	}
	day, err := model.LocalDate(now, timezone)
	if err != nil {
		timezone = "UTC"
		day, _ = model.LocalDate(now, timezone)
	}
	resets, _ := model.NextLocalMidnight(now, timezone)
	return day, resets, nil
}

func (s *prepDraftService) Offer(ctx context.Context, userID uuid.UUID) (model.PrepDraftsOffer, error) {
	if !s.usesClaude() {
		// The engine's drafts cost nothing and have no limit.
		return model.PrepDraftsOffer{Enabled: true}, nil
	}
	day, resets, err := s.localDay(ctx, userID)
	if err != nil {
		return model.PrepDraftsOffer{}, err
	}
	used, err := s.provider.Ledger.CountToday(ctx, userID, day)
	if err != nil {
		return model.PrepDraftsOffer{}, err
	}
	return s.offer(used, resets), nil
}

// offer describes the day once used Claude-written drafts are counted.
func (s *prepDraftService) offer(used int, resets time.Time) model.PrepDraftsOffer {
	remaining := max(s.provider.Limit-used, 0)
	offer := model.PrepDraftsOffer{Enabled: true, Request: remaining > 0, Limit: s.provider.Limit, RemainingToday: remaining}
	if remaining == 0 {
		offer.ResetsAt = &resets
	}
	return offer
}

// prepDraftInput is a validated draft request in the engine's terms.
type prepDraftInput struct {
	days     int
	sections []string
	proteins []string
	carbs    []string
	excluded []string
	request  string
	variant  int
}

func normalizePrepDraftRequest(req model.PrepDraftRequest) (prepDraftInput, error) {
	in := prepDraftInput{days: req.Days, variant: req.Variant}
	if req.Days < model.MinPrepDraftDays || req.Days > model.MaxPrepDraftDays {
		return in, &model.ValidationError{Message: "days must be between 1 and 7", Field: "days"}
	}
	if len(req.Sections) < 1 || len(req.Sections) > model.MaxPrepDraftSections {
		return in, &model.ValidationError{Message: "sections must name between 1 and 4 headings", Field: "sections"}
	}
	for _, section := range req.Sections {
		if !nutritionplan.IsPrepSection(string(section)) || slices.Contains(in.sections, string(section)) {
			return in, &model.ValidationError{Message: "sections must be breakfast, lunch, dinner, or snacks, each at most once", Field: "sections"}
		}
		in.sections = append(in.sections, string(section))
	}
	var err error
	if in.proteins, err = prepDraftFoodChoices(req.PreferredProteins, nutritionplan.RoleProtein, "preferred_proteins"); err != nil {
		return in, err
	}
	if in.carbs, err = prepDraftFoodChoices(req.PreferredCarbs, nutritionplan.RoleCarb, "preferred_carbs"); err != nil {
		return in, err
	}
	if len(req.Exclusions) > len(nutritionplan.ExclusionTags) {
		return in, &model.ValidationError{Message: "exclusions has too many entries", Field: "exclusions"}
	}
	for _, tag := range req.Exclusions {
		if !slices.Contains(nutritionplan.ExclusionTags, tag) {
			return in, &model.ValidationError{Message: "exclusions has an unknown value", Field: "exclusions"}
		}
		if !slices.Contains(in.excluded, tag) {
			in.excluded = append(in.excluded, tag)
		}
	}
	in.request = cleanPrepDraftRequest(req.Request)
	if utf8.RuneCountInString(in.request) > model.MaxPrepDraftRequestLength {
		return in, &model.ValidationError{Message: "request must be at most 200 characters", Field: "request"}
	}
	if req.Variant < 0 || req.Variant > model.MaxPrepDraftVariant {
		return in, &model.ValidationError{Message: "variant must be between 0 and 99", Field: "variant"}
	}
	return in, nil
}

// prepDraftFoodChoices checks a list of preferred foods: at most 20 pantry
// ids of the given role that an athlete may choose, each kept once.
func prepDraftFoodChoices(ids []string, role, field string) ([]string, error) {
	const maxEntries = 20
	if len(ids) > maxEntries {
		return nil, &model.ValidationError{Message: field + " allows at most 20 entries", Field: field}
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		food, ok := nutritionplan.PantryFood(id)
		if !ok || food.Role != role || !food.Selectable {
			return nil, &model.ValidationError{Message: field + " has an unknown value", Field: field}
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

// cleanPrepDraftRequest trims the athlete's words and turns every run of
// whitespace or control characters into one space.
func cleanPrepDraftRequest(text string) string {
	return strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
}

func prepDraftTargetError(message string) error {
	return &model.ValidationError{Message: message, Field: "target"}
}

// sizingDay turns the daily target into the day the meals are sized to. A
// draft needs the target's calories and protein. Calories and protein are
// kept as they are; carbohydrate and fat take what is left, in the
// proportion the target gives them. A macro the target does not carry is
// filled for sizing only: fat from the saved calculated plan, or thirty
// percent of calories, and carbohydrate from what then remains.
func (s *prepDraftService) sizingDay(ctx context.Context, userID uuid.UUID, target *model.NutritionTarget) (nutritionplan.DayMacros, model.PrepDraftSizedTo, error) {
	none := nutritionplan.DayMacros{}
	if target.EnergyKcal == nil || *target.EnergyKcal <= 0 {
		return none, model.PrepDraftSizedTo{}, prepDraftTargetError("a draft needs a daily target with calories")
	}
	energy := float64(*target.EnergyKcal)
	protein := math.Round(target.ProteinG)
	rest := energy - 4*protein
	if protein <= 0 || rest <= 0 {
		return none, model.PrepDraftSizedTo{}, prepDraftTargetError("the daily target's protein leaves no calories for anything else")
	}
	derived := []string{}
	var carbs, fat float64
	switch {
	case target.CarbsG != nil && target.FatG != nil:
		carbs, fat = *target.CarbsG, *target.FatG
		// Bring the two to what the calories leave, keeping their proportion.
		if given := 4*carbs + 9*fat; given > 0 {
			carbs, fat = carbs*rest/given, fat*rest/given
		} else {
			carbs, fat = rest/4, 0
		}
	case target.FatG != nil:
		fat = math.Min(*target.FatG, rest/9)
		carbs = (rest - 9*fat) / 4
		derived = append(derived, model.PrepDraftDerivedCarbs)
	case target.CarbsG != nil:
		carbs = math.Min(*target.CarbsG, rest/4)
		fat = (rest - 4*carbs) / 9
		derived = append(derived, model.PrepDraftDerivedFat)
	default:
		fat = defaultFatShare * energy / 9
		plan, err := s.plans.Get(ctx, userID)
		var notFound *model.NotFoundError
		switch {
		case errors.As(err, &notFound):
		case err != nil:
			return none, model.PrepDraftSizedTo{}, err
		case plan.FatG > 0:
			fat = float64(plan.FatG)
		}
		fat = math.Min(fat, rest/9)
		carbs = (rest - 9*fat) / 4
		derived = append(derived, model.PrepDraftDerivedCarbs, model.PrepDraftDerivedFat)
	}
	day := nutritionplan.NewPrepDay(int(protein), int(math.Round(carbs)), int(math.Round(fat)))
	return day, model.PrepDraftSizedTo{
		EnergyKcal: day.EnergyKcal,
		ProteinG:   float64(day.ProteinG),
		CarbsG:     float64(day.CarbsG),
		FatG:       float64(day.FatG),
		Derived:    derived,
	}, nil
}

// pantryFoods returns the catalog food behind every pantry food, by pantry
// id, writing the pantry to the shared catalog once per process. A draft
// names catalog foods so it can be saved and logged like any other meal.
func (s *prepDraftService) pantryFoods(ctx context.Context) (map[string]model.Food, error) {
	s.pantryMu.Lock()
	defer s.pantryMu.Unlock()
	if s.pantry != nil {
		return s.pantry, nil
	}
	pantry := nutritionplan.Pantry()
	foods := make([]model.Food, 0, len(pantry))
	for _, f := range pantry {
		foods = append(foods, model.Food{
			Source:    model.FoodSourceUSDA,
			SourceID:  strconv.Itoa(f.FDCID),
			DataType:  templateFoodDataType,
			Name:      f.USDAName,
			Servings:  model.EnsureHundredGramServing(templateServings(f)),
			Per100g:   model.Per100g{EnergyKcal: f.Kcal, ProteinG: f.Protein, CarbsG: f.Carbs, FatG: f.Fat},
			FetchedAt: s.now(),
		})
	}
	saved, err := s.catalog.UpsertCatalogFoods(ctx, foods)
	if err != nil {
		return nil, err
	}
	if len(saved) != len(foods) {
		return nil, errPrepPantryShort
	}
	byID := make(map[string]model.Food, len(saved))
	for i, food := range saved {
		byID[pantry[i].ID] = food
	}
	s.pantry = byID
	return byID, nil
}

func (s *prepDraftService) Draft(ctx context.Context, userID uuid.UUID, req model.PrepDraftRequest) (*model.PrepDraft, error) {
	in, err := normalizePrepDraftRequest(req)
	if err != nil {
		return nil, err
	}
	day, resets, err := s.localDay(ctx, userID)
	if err != nil {
		return nil, err
	}
	target, err := s.targets.GetCurrentTarget(ctx, userID, day)
	var notFound *model.NotFoundError
	if errors.As(err, &notFound) {
		return nil, prepDraftTargetError("a draft needs a daily target with calories")
	}
	if err != nil {
		return nil, err
	}
	sizing, sizedTo, err := s.sizingDay(ctx, userID, target)
	if err != nil {
		return nil, err
	}
	pantry, err := s.pantryFoods(ctx)
	if err != nil {
		return nil, err
	}

	// The engine's answer is worked out first: it costs nothing, it is what
	// stands in for any heading the provider does not fill, and when it
	// fills nothing the target cannot be met from the allowed foods, so the
	// provider is not asked.
	engine := map[string]model.PrepDraftMeal{}
	built, _ := nutritionplan.BuildPrepMeals(nutritionplan.PrepInput{
		Day: sizing, Sections: in.sections, PreferredProteins: in.proteins, PreferredCarbs: in.carbs, Exclusions: in.excluded, Variant: in.variant,
	})
	for _, meal := range built {
		if out, ok := prepDraftMeal(meal, in.days, pantry); ok {
			out.Name = engineMealName(meal)
			engine[meal.Section] = out
		}
	}
	if len(engine) == 0 {
		if len(in.excluded) > 0 {
			return nil, &model.ValidationError{Message: "the foods left after these exclusions cannot reach the daily target", Field: "exclusions"}
		}
		return nil, prepDraftTargetError("no meal of the pantry's foods comes close enough to this daily target")
	}

	draft := &model.PrepDraft{
		WrittenBy: model.PrepDraftByEngine,
		Days:      in.days,
		SizedTo:   sizedTo,
		Meals:     make([]model.PrepDraftMeal, 0, len(in.sections)),
		Unfilled:  []model.MealSection{},
		Drafts:    model.PrepDraftsOffer{Enabled: true},
	}
	var proposal *PrepDraftProposal
	reservation := uuid.Nil
	if !s.usesClaude() {
		draft.FallbackReason = new(model.PrepDraftNotConfigured)
	} else {
		var used int
		reservation, used, err = s.provider.Ledger.Reserve(ctx, userID, day, s.provider.Limit, s.provider.Model)
		if err != nil {
			return nil, err
		}
		draft.Drafts = s.offer(used, resets)
		if reservation == uuid.Nil {
			draft.FallbackReason = new(model.PrepDraftLimitReached)
		} else if proposal = s.write(ctx, sizing, in); proposal == nil {
			draft.FallbackReason = new(model.PrepDraftUnavailable)
		}
	}

	fromClaude := 0
	for _, section := range nutritionplan.PrepSections {
		if !slices.Contains(in.sections, section) {
			continue
		}
		if meal, ok := claudeDraftMeal(proposal, sizing, section, in, pantry); ok {
			draft.Meals = append(draft.Meals, meal)
			fromClaude++
			continue
		}
		if meal, ok := engine[section]; ok {
			draft.Meals = append(draft.Meals, meal)
			continue
		}
		draft.Unfilled = append(draft.Unfilled, model.MealSection(section))
	}
	if reservation != uuid.Nil {
		// A call that gave the athlete nothing of Claude's does not count
		// against their day.
		status := dao.PrepDraftFailed
		if fromClaude > 0 {
			status = dao.PrepDraftSucceeded
			draft.WrittenBy = model.PrepDraftByClaude
			draft.RequestUsed = in.request != ""
			draft.Reason = screenDraftText(proposal.Reason, model.MaxPrepDraftReasonLength)
		} else {
			draft.FallbackReason = new(model.PrepDraftUnavailable)
			draft.Drafts = s.offer(s.provider.Limit-draft.Drafts.RemainingToday-1, resets)
		}
		// The ledger is settled even when the athlete has stopped waiting.
		if err := s.provider.Ledger.Complete(context.WithoutCancel(ctx), reservation, status); err != nil {
			slog.ErrorContext(ctx, "settling prep draft reservation failed", "error", err)
		}
	}

	batches := make([]model.PrepBatch, 0, len(draft.Meals))
	for _, meal := range draft.Meals {
		draft.Day.EnergyKcal += meal.Totals.EnergyKcal
		draft.Day.ProteinG += meal.Totals.ProteinG
		draft.Day.CarbsG += meal.Totals.CarbsG
		draft.Day.FatG += meal.Totals.FatG
		batches = append(batches, model.PrepDraftShoppingBatch(meal.Portions, meal.Items))
	}
	draft.Day.ProteinG, draft.Day.CarbsG, draft.Day.FatG = roundTenth(draft.Day.ProteinG), roundTenth(draft.Day.CarbsG), roundTenth(draft.Day.FatG)
	draft.Shopping = model.PrepShopping(batches)
	// Only counts are logged: never the request, the foods, or the words.
	slog.InfoContext(ctx, "prep draft built", "written_by", draft.WrittenBy, "fallback_reason", fallbackText(draft.FallbackReason), "meals", len(draft.Meals), "meals_from_claude", fromClaude, "unfilled", len(draft.Unfilled))
	return draft, nil
}

// errPrepPantryShort means the food catalog answered with fewer foods than
// the pantry holds, so a draft could name a food that cannot be saved.
var errPrepPantryShort = errors.New("writing the prep pantry to the food catalog returned a different number of foods")

func fallbackText(reason *string) string {
	if reason == nil {
		return ""
	}
	return *reason
}

func roundTenth(v float64) float64 { return math.Round(v*10) / 10 }

// write asks the provider for a proposal inside the provider deadline. Any
// failure gives nil: the engine's draft is already in hand.
func (s *prepDraftService) write(ctx context.Context, sizing nutritionplan.DayMacros, in prepDraftInput) *PrepDraftProposal {
	brief := PrepDraftBrief{
		Days:              in.days,
		PreferredProteins: in.proteins,
		PreferredCarbs:    in.carbs,
		Exclusions:        in.excluded,
		Request:           in.request,
		Variant:           in.variant,
	}
	for _, section := range nutritionplan.PrepSections {
		if !slices.Contains(in.sections, section) {
			continue
		}
		share, _ := nutritionplan.PrepShare(sizing, section)
		brief.Meals = append(brief.Meals, PrepDraftBriefMeal{Section: section, EnergyKcal: share.EnergyKcal, ProteinG: share.ProteinG, CarbsG: share.CarbsG, FatG: share.FatG})
	}
	callCtx, cancel := context.WithTimeout(ctx, s.provider.Timeout)
	defer cancel()
	proposal, err := s.provider.Writer.Write(callCtx, brief)
	if err != nil || proposal == nil {
		// The cause is logged by its kind only; the adapter never puts the
		// request or the answer in an error.
		slog.WarnContext(ctx, "prep draft provider gave no draft", "timed_out", errors.Is(err, context.DeadlineExceeded) || callCtx.Err() != nil)
		return nil
	}
	return proposal
}

// claudeDraftMeal turns the proposal's meal for a heading into a draft meal:
// its foods are checked against the pantry and the exclusions, its weights
// are resized to the heading's share, and its words are screened. ok is
// false when the proposal has no usable meal for the heading; the engine's
// meal then stands in.
func claudeDraftMeal(proposal *PrepDraftProposal, sizing nutritionplan.DayMacros, section string, in prepDraftInput, pantry map[string]model.Food) (model.PrepDraftMeal, bool) {
	if proposal == nil {
		return model.PrepDraftMeal{}, false
	}
	index := slices.IndexFunc(proposal.Meals, func(m PrepDraftProposedMeal) bool { return m.Section == section })
	if index < 0 {
		return model.PrepDraftMeal{}, false
	}
	proposed := proposal.Meals[index]
	if len(proposed.Foods) < 1 || len(proposed.Foods) > model.MaxSavedMealItems {
		return model.PrepDraftMeal{}, false
	}
	picks := make([]nutritionplan.PrepPick, 0, len(proposed.Foods))
	seen := map[string]bool{}
	for _, food := range proposed.Foods {
		pick, ok := nutritionplan.PantryFood(food.ID)
		// A food outside the pantry, an excluded food, or a food named twice
		// spoils the meal: the dish was built around it.
		if !ok || seen[food.ID] || !pick.Allowed(in.excluded) {
			return model.PrepDraftMeal{}, false
		}
		seen[food.ID] = true
		picks = append(picks, nutritionplan.PrepPick{Food: pick, Grams: food.Grams})
	}
	sized, ok := nutritionplan.SizeFoods(sizing, section, picks)
	if !ok {
		return model.PrepDraftMeal{}, false
	}
	meal, ok := prepDraftMeal(sized, in.days, pantry)
	if !ok {
		return model.PrepDraftMeal{}, false
	}
	if name, ok := screenDraftName(proposed.Name); ok {
		meal.Name = name
	} else {
		meal.Name = engineMealName(sized)
	}
	meal.Note = screenDraftText(proposed.Note, model.MaxPrepNoteLength)
	return meal, true
}

// prepDraftMeal expresses a sized meal as catalog foods with the serving
// and amount a saved meal would hold, and checks it once more against its
// share using the values the catalog's facts give.
func prepDraftMeal(meal nutritionplan.PrepMeal, days int, pantry map[string]model.Food) (model.PrepDraftMeal, bool) {
	items := make([]model.SavedMealItem, 0, len(meal.Items))
	for _, item := range meal.Items {
		food, ok := pantry[item.Food.ID]
		if !ok {
			return model.PrepDraftMeal{}, false
		}
		// A food measured in grams is a plain weight; any other food is an
		// amount of its everyday unit, as the calculator's meals are.
		serving, amount := model.GramsOnlyServing(item.Grams), 1.0
		if servings := templateServings(item.Food); len(servings) > 0 {
			serving, amount = servings[0], item.Units
		}
		resolved, err := model.ResolveServing(&food, serving)
		if err != nil {
			return model.PrepDraftMeal{}, false
		}
		saved := model.NewSavedMealItem(food, resolved, amount)
		if !saved.Available {
			return model.PrepDraftMeal{}, false
		}
		items = append(items, saved)
	}
	totals := model.SumMealItems(items)
	if totals == nil || !nutritionplan.WithinPrepTolerance(totals.EnergyKcal, totals.ProteinG, meal.Share) {
		return model.PrepDraftMeal{}, false
	}
	return model.PrepDraftMeal{
		Section:  model.MealSection(meal.Section),
		Portions: days,
		Items:    items,
		Totals:   *totals,
		Share:    model.PrepDraftShare{EnergyKcal: meal.Share.EnergyKcal, ProteinG: float64(meal.Share.ProteinG)},
	}, true
}

// engineMealName names a meal by its two leading foods, each by the part of
// its name before any comma: "Chicken breast and white rice".
func engineMealName(meal nutritionplan.PrepMeal) string {
	short := func(item nutritionplan.PrepItem) string {
		name, _, _ := strings.Cut(item.Food.Name, ",")
		return strings.TrimSpace(name)
	}
	if len(meal.Items) == 0 {
		return "Meal"
	}
	name := short(meal.Items[0])
	second := slices.IndexFunc(meal.Items, func(item nutritionplan.PrepItem) bool { return item.Role == nutritionplan.RoleCarb })
	if second < 1 && len(meal.Items) > 1 {
		second = 1
	}
	if second > 0 {
		name += " and " + strings.ToLower(short(meal.Items[second]))
	}
	if runes := []rune(name); len(runes) > model.MaxSavedMealNameLength {
		name = strings.TrimSpace(string(runes[:model.MaxSavedMealNameLength]))
	}
	return name
}

func (s *prepDraftService) Accept(ctx context.Context, userID uuid.UUID, req model.AcceptPrepDraftRequest) (*model.AcceptedPrepDraft, error) {
	req.OperationKey = strings.TrimSpace(req.OperationKey)
	if err := validateNutritionOperationKey(req.OperationKey); err != nil {
		return nil, err
	}
	if len(req.Meals) < 1 || len(req.Meals) > model.MaxPrepDraftSections {
		return nil, &model.ValidationError{Message: "meals must hold between 1 and 4 meals", Field: "meals"}
	}
	for i := range req.Meals {
		meal := &req.Meals[i]
		mealError := func(err error) error {
			position := i
			var validation *model.ValidationError
			if errors.As(err, &validation) {
				return &model.ValidationError{Message: validation.Message, Field: "meals", Meal: &position, Index: validation.Index}
			}
			return err
		}
		// A meal of a draft is held to the rules of any saved meal.
		save := model.SaveMealRequest{Name: meal.Name, Section: meal.Section, Items: meal.Items, OperationKey: req.OperationKey}
		if err := normalizeSaveMealRequest(&save); err != nil {
			return nil, mealError(err)
		}
		meal.Name = save.Name
		if meal.Portions < 1 || meal.Portions > model.MaxPrepPortions {
			return nil, mealError(&model.ValidationError{Message: "portions must be between 1 and 30"})
		}
		note, err := normalizePrepNote(meal.Note)
		if err != nil {
			return nil, mealError(err)
		}
		meal.Note = note
	}
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	return s.accept.AcceptDraft(ctx, userID, req.Meals, req.OperationKey, hash)
}
