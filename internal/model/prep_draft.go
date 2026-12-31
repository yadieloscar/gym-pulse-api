package model

// A prep draft is a proposed set of meals to cook, one per chosen heading,
// each sized to that heading's share of the athlete's daily target. Nothing
// about a draft is stored: it becomes saved meals and batches only when the
// athlete accepts it. Every number in a draft is computed by this service
// from food facts; whoever writes the draft chooses foods and words only.
// See docs/CONTRACTS.md "Meal prep".

const (
	// PrepDraftByClaude and PrepDraftByEngine name who chose a draft's foods.
	PrepDraftByClaude = "claude"
	PrepDraftByEngine = "engine"

	// Why the engine wrote a draft Claude could have written.
	PrepDraftNotConfigured = "not_configured"
	PrepDraftUnavailable   = "unavailable"
	PrepDraftLimitReached  = "limit_reached"

	MinPrepDraftDays          = 1
	MaxPrepDraftDays          = 7
	MaxPrepDraftSections      = 4
	MaxPrepDraftRequestLength = 200
	MaxPrepDraftVariant       = 99
	MaxPrepDraftReasonLength  = 300

	// PrepDraftDerivedCarbs and PrepDraftDerivedFat name a macro the daily
	// target did not carry and the draft filled for sizing only.
	PrepDraftDerivedCarbs = "carbs_g"
	PrepDraftDerivedFat   = "fat_g"
)

// PrepDraftRequest asks for a draft. Request is the athlete's own words; it
// reaches the model provider when Claude writes the draft and is never stored
// or logged.
type PrepDraftRequest struct {
	Days              int           `json:"days"`
	Sections          []MealSection `json:"sections"`
	PreferredProteins []string      `json:"preferred_proteins,omitempty"`
	PreferredCarbs    []string      `json:"preferred_carbs,omitempty"`
	Exclusions        []string      `json:"exclusions,omitempty"`
	Request           string        `json:"request,omitempty"`
	Variant           int           `json:"variant,omitempty"`
}

// PrepDraftSizedTo is the day the draft's meals were sized to: the athlete's
// daily target, with any macro it does not carry filled in. Derived names
// the filled macros; a filled value is used for sizing only and is not a
// statement of what the athlete needs.
type PrepDraftSizedTo struct {
	EnergyKcal int      `json:"energy_kcal"`
	ProteinG   float64  `json:"protein_g"`
	CarbsG     float64  `json:"carbs_g"`
	FatG       float64  `json:"fat_g"`
	Derived    []string `json:"derived"`
}

// PrepDraftShare is one heading's share of the day the draft was sized to.
type PrepDraftShare struct {
	EnergyKcal int     `json:"energy_kcal"`
	ProteinG   float64 `json:"protein_g"`
}

// PrepDraftMeal is one meal of a draft. Items and Totals describe one
// portion; Totals' calories and protein are within one tenth of Share.
type PrepDraftMeal struct {
	Section  MealSection     `json:"section"`
	Name     string          `json:"name"`
	Portions int             `json:"portions"`
	Note     *string         `json:"note"`
	Items    []SavedMealItem `json:"items"`
	Totals   MealTotals      `json:"totals"`
	Share    PrepDraftShare  `json:"share"`
}

// PrepDraft is the answer to a draft request. Unfilled lists the requested
// headings no allowed food could bring within the tolerance; Day is what one
// day of the meals gives.
type PrepDraft struct {
	WrittenBy      string           `json:"written_by"`
	FallbackReason *string          `json:"fallback_reason"`
	RequestUsed    bool             `json:"request_used"`
	Days           int              `json:"days"`
	Reason         *string          `json:"reason"`
	SizedTo        PrepDraftSizedTo `json:"sized_to"`
	Day            MealTotals       `json:"day"`
	Meals          []PrepDraftMeal  `json:"meals"`
	Unfilled       []MealSection    `json:"unfilled"`
	Shopping       []ShoppingLine   `json:"shopping"`
	Drafts         PrepDraftsOffer  `json:"drafts"`
}

// AcceptPrepDraftMeal is one meal of a draft as the athlete left it.
type AcceptPrepDraftMeal struct {
	Name     string          `json:"name"`
	Section  *MealSection    `json:"section,omitempty"`
	Items    []MealItemInput `json:"items"`
	Portions int             `json:"portions"`
	Note     *string         `json:"note,omitempty"`
}

// AcceptPrepDraftRequest saves a draft: one saved meal and one batch to cook
// for each meal, all or nothing.
type AcceptPrepDraftRequest struct {
	Meals        []AcceptPrepDraftMeal `json:"meals"`
	OperationKey string                `json:"operation_key"`
}

// AcceptedPrepDraft is what accepting a draft created, in request order.
type AcceptedPrepDraft struct {
	Meals   []SavedMeal `json:"meals"`
	Batches []PrepBatch `json:"batches"`
}

// PrepDraftAccepted is the outcome of accepting a draft.
const PrepDraftAccepted PrepOutcome = "accepted"

// PrepDraftShoppingBatch is a batch that exists only to add a draft's meal
// to a shopping sum.
func PrepDraftShoppingBatch(portions int, items []SavedMealItem) PrepBatch {
	batch := PrepBatch{Portions: portions, PortionsLeft: portions}
	batch.SetItems(items)
	return batch
}
