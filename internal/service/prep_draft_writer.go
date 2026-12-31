package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// PrepDraftWriter chooses the foods and writes the words of a prep draft. It
// decides no number the athlete sees: the weights it proposes are resized by
// this service, and every energy and macro value comes from food facts.
type PrepDraftWriter interface {
	Write(ctx context.Context, brief PrepDraftBrief) (*PrepDraftProposal, error)
}

// ErrPrepDraftUnavailable says the writer gave no usable draft: a provider
// error, a timeout, a refusal, a cut-off answer, or one that does not parse.
// The engine then writes the draft.
var ErrPrepDraftUnavailable = errors.New("prep draft writer unavailable")

// PrepDraftBrief is everything that leaves this service for the model
// provider. It deliberately has no field for who the athlete is, their body,
// their history, anything they logged, or their own foods: only what to
// build, from which foods, and the athlete's request in words.
type PrepDraftBrief struct {
	Days              int
	Meals             []PrepDraftBriefMeal
	PreferredProteins []string
	PreferredCarbs    []string
	Exclusions        []string
	// Request is the athlete's own words. It is never stored or logged.
	Request string
	// Variant asks for another draft from the same inputs.
	Variant int
}

// PrepDraftBriefMeal is one heading to fill and the share of the day the
// meal should come close to.
type PrepDraftBriefMeal struct {
	Section    string
	EnergyKcal int
	ProteinG   int
	CarbsG     int
	FatG       int
}

// PrepDraftProposal is what a writer answers with: foods by pantry id with a
// starting weight, and words.
type PrepDraftProposal struct {
	Reason string                  `json:"reason"`
	Meals  []PrepDraftProposedMeal `json:"meals"`
}

// PrepDraftProposedMeal is one proposed meal.
type PrepDraftProposedMeal struct {
	Section string                  `json:"section"`
	Name    string                  `json:"name"`
	Note    string                  `json:"note"`
	Foods   []PrepDraftProposedFood `json:"foods"`
}

// PrepDraftProposedFood is one food of a proposed meal for one portion.
type PrepDraftProposedFood struct {
	ID    string  `json:"id"`
	Grams float64 `json:"grams"`
}

// nutritionFigure matches a number stated as energy or as a weight or share
// of a macro: "450 kcal", "35 g of protein", "40g carbs", "30% of calories".
// A cooking number ("200 g of rice", "20 minutes", "400 F") does not match.
var nutritionFigure = regexp.MustCompile(`(?i)\d[\d.,]*\s*(?:` +
	`k?cal\b|kilocalories?\b|calories?\b|kj\b|kilojoules?\b|` +
	`(?:g|grams?)\s+(?:of\s+)?(?:protein|carbs?|carbohydrates?|fat|fibre|fiber|sugar)\b|` +
	`%\s*(?:of\s+)?(?:(?:your|the|daily)\s+)*(?:calories|energy|protein|carbs?|carbohydrates?|fat|target|needs?|intake|day)\b)`)

// macroFirstFigure matches the reversed form: "protein: 35 g", "carbs 40g".
var macroFirstFigure = regexp.MustCompile(`(?i)\b(?:protein|carbs?|carbohydrates?|fat|calories|energy)\s*(?:[:=]|is|of|at)?\s*\d[\d.,]*\s*(?:g|grams?|kcal|cal|calories|%)\b`)

// energyFirstFigure matches energy stated with no unit: "Calories: 600".
var energyFirstFigure = regexp.MustCompile(`(?i)\b(?:k?cal|calories|kilocalories|energy)\s*(?:[:=]|is|of|at|about|around)?\s*\d`)

// screenDraftText makes text a writer produced safe to show: control
// characters are removed, whitespace is collapsed, and it is cut at a
// sentence end within limit. It returns nil when nothing is left, when the
// text carries a link, or when it states a nutrition number, because every
// such number an athlete sees must be one this service computed.
func screenDraftText(text string, limit int) *string {
	var cleaned strings.Builder
	space := false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			space = cleaned.Len() > 0
		case unicode.IsControl(r) || !unicode.IsPrint(r):
			// dropped
		default:
			if space {
				cleaned.WriteByte(' ')
				space = false
			}
			cleaned.WriteRune(r)
		}
	}
	out := cleaned.String()
	if out == "" || strings.Contains(out, "://") || strings.Contains(strings.ToLower(out), "www.") {
		return nil
	}
	if nutritionFigure.MatchString(out) || macroFirstFigure.MatchString(out) || energyFirstFigure.MatchString(out) {
		return nil
	}
	if utf8.RuneCountInString(out) > limit {
		out = cutAtSentence(out, limit)
		if out == "" {
			return nil
		}
	}
	return &out
}

// cutAtSentence shortens text to at most limit runes, ending on the last
// full sentence that fits, or on the last whole word when no sentence does.
func cutAtSentence(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	head := string(runes[:limit])
	if end := strings.LastIndexAny(head, ".!?"); end >= 0 {
		return strings.TrimSpace(head[:end+1])
	}
	if end := strings.LastIndex(head, " "); end > 0 {
		return strings.TrimSpace(head[:end])
	}
	return ""
}

// screenDraftName is screenDraftText for a meal's name, which must fit the
// saved-meal name limit whole: a name that is too long is refused, not cut.
func screenDraftName(name string) (string, bool) {
	screened := screenDraftText(name, model.MaxSavedMealNameLength*4)
	if screened == nil || utf8.RuneCountInString(*screened) > model.MaxSavedMealNameLength {
		return "", false
	}
	return *screened, true
}
