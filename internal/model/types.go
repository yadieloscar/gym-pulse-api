package model

import (
	"slices"
	"strings"
	"time"
)

var ValidTypeIDs = []string{
	"push", "pull", "legs", "cardio",
	"upper", "lower", "full", "core", "other", "rest",
}

var ValidSubtypeIDs = []string{
	"hypertrophy", "strength", "power", "endurance",
	"mobility", "conditioning", "skills", "general",
}

func IsValidTypeID(s string) bool {
	return slices.Contains(ValidTypeIDs, s)
}

func IsValidSubtypeID(s string) bool {
	return slices.Contains(ValidSubtypeIDs, s)
}

// NotFoundError indicates a resource was not found (or not owned by user).
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }

// ValidationError indicates invalid input.
type ValidationError struct {
	Message string
	Field   string
	// Index is the zero-based position of the list item at fault, when one
	// item of a list field is the cause.
	Index *int
	// Meal is the zero-based position of the meal at fault in a request
	// that carries several meals; Index then names the item inside it.
	Meal *int
}

func (e *ValidationError) Error() string { return e.Message }

// ConflictError indicates a uniqueness constraint violation.
type ConflictError struct {
	Message       string
	Expected      int64
	Actual        int64
	Authoritative any
}

func (e *ConflictError) Error() string { return e.Message }

// ResolutionConflictError indicates a skip or unskip that does not apply to the
// workout's current outcome or resolution.
type ResolutionConflictError struct {
	Message       string
	Status        string
	Resolution    *string
	Authoritative any
}

func (e *ResolutionConflictError) Error() string { return e.Message }

// SportSessionConflictError reports a sport activity recorded against a
// scheduled sport session that is already completed. Authoritative is the
// current ScheduledWorkout.
type SportSessionConflictError struct {
	Message string
	Status  string
	// Reason distinguishes link and unlink conflicts: activity_linked,
	// session_completed, or not_linked. Empty for a create against a completed session.
	Reason        string
	Authoritative any
}

func (e *SportSessionConflictError) Error() string { return e.Message }

// The reasons a health session or an imported activity refuses a change.
const (
	// HealthSessionAttached means another log already has the session.
	HealthSessionAttached = "session_attached"
	// HealthSessionCounted means the session's import completed a planned session.
	HealthSessionCounted = "session_counted"
	// HealthActivityImported means the activity is an import, not a log.
	HealthActivityImported = "activity_imported"
)

// HealthSessionConflictError reports a health session that cannot be attached
// or an import that cannot be changed as a log (409 HEALTH_SESSION_CONFLICT).
// Authoritative is the log that has the session, the planned session its import
// completed, or the imported activity.
type HealthSessionConflictError struct {
	Message       string
	Reason        string
	Authoritative any
}

func (e *HealthSessionConflictError) Error() string { return e.Message }

// ThemeColors is the four colours an athlete picks for one appearance. Each is
// "#RRGGBB"; the app derives every other colour from them.
type ThemeColors struct {
	Accent     string `json:"accent" validate:"required,len=7,hexcolor"`
	Background string `json:"background" validate:"required,len=7,hexcolor"`
	Surface    string `json:"surface" validate:"required,len=7,hexcolor"`
	Text       string `json:"text" validate:"required,len=7,hexcolor"`
}

// CustomColors is the athlete's one saved colour set (contract 1.22.0). Active
// says whether the app shows it instead of the built-in palette. At least one
// appearance is set; the app derives the other until the athlete sets it too.
type CustomColors struct {
	Active bool         `json:"active"`
	Dark   *ThemeColors `json:"dark" validate:"required_without=Light"`
	Light  *ThemeColors `json:"light" validate:"required_without=Dark"`
}

// Normalize uppercases every colour so the same colour is stored one way.
func (c *CustomColors) Normalize() {
	for _, colors := range []*ThemeColors{c.Dark, c.Light} {
		if colors == nil {
			continue
		}
		colors.Accent = strings.ToUpper(colors.Accent)
		colors.Background = strings.ToUpper(colors.Background)
		colors.Surface = strings.ToUpper(colors.Surface)
		colors.Text = strings.ToUpper(colors.Text)
	}
}

// UserSettings holds per-user preferences.
type UserSettings struct {
	WeightUnit string `json:"weight_unit" validate:"required,oneof=lb kg"`
	WeeklyGoal int    `json:"weekly_goal" validate:"required,min=1,max=7"`
	Palette    string `json:"palette" validate:"required,oneof=obsidianEmber abyssCerulean mossChartreuse voltLime oliveCitrine slateMint irisViolet"`
	// CustomColors is always present in a response: null until the athlete
	// saves a colour set. Its presence tells the app this API stores one.
	CustomColors *CustomColors `json:"custom_colors" validate:"omitempty"`
	// SavedColors is always present in a response, empty until the athlete
	// saves a colour (contract 1.23.0). Its presence tells the app this API
	// stores them.
	SavedColors []string `json:"saved_colors"`
}

// MaxSavedColors is how many colours an athlete can keep for building sets.
const MaxSavedColors = 24

// NormalizeSavedColors uppercases each colour and drops repeats, keeping the
// order the athlete saved them in.
func NormalizeSavedColors(colors []string) []string {
	out := make([]string, 0, len(colors))
	seen := make(map[string]bool, len(colors))
	for _, color := range colors {
		upper := strings.ToUpper(color)
		if seen[upper] {
			continue
		}
		seen[upper] = true
		out = append(out, upper)
	}
	return out
}

// UpdateUserSettingsRequest is a partial update: an omitted or null field
// keeps its stored value.
type UpdateUserSettingsRequest struct {
	WeightUnit   *string       `json:"weight_unit,omitempty" validate:"omitempty,oneof=lb kg"`
	WeeklyGoal   *int          `json:"weekly_goal,omitempty" validate:"omitempty,min=1,max=7"`
	Palette      *string       `json:"palette,omitempty" validate:"omitempty,oneof=obsidianEmber abyssCerulean mossChartreuse voltLime oliveCitrine slateMint irisViolet"`
	CustomColors *CustomColors `json:"custom_colors,omitempty" validate:"omitempty"`
	// SavedColors replaces the whole list when present ([] clears it).
	SavedColors *[]string `json:"saved_colors,omitempty" validate:"omitempty,max=24,dive,len=7,hexcolor"`
}

// DefaultUserSettings returns the settings an account reads before it has
// stored any, and the values a first partial write fills in for omitted fields.
func DefaultUserSettings() UserSettings {
	return UserSettings{
		WeightUnit:  "lb",
		WeeklyGoal:  5,
		Palette:     "voltLime",
		SavedColors: []string{},
	}
}

// ParseDate parses a "YYYY-MM-DD" string into time.Time.
func ParseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// UTCToday returns midnight of the current UTC calendar day. Date validation
// compares against this so it matches ParseDate (UTC) and the client's
// UTC `toISOString` dates, rather than skewing by a day at local midnight.
func UTCToday() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// MondayOfWeek returns the Monday of the week containing t.
func MondayOfWeek(t time.Time) time.Time {
	weekday := t.Weekday()
	if weekday == 0 { // Sunday
		weekday = 7
	}
	return t.AddDate(0, 0, -int(weekday-1))
}
