package model

import (
	"encoding/json"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
)

const (
	MaxTrainingRangeDays = 366
	LegacyProgramName    = "Imported weekly plan"

	GoalGeneralHealth   = "general_health"
	GoalStrength        = "strength"
	GoalHypertrophy     = "hypertrophy"
	GoalConditioning    = "conditioning"
	GoalPower           = "power"
	GoalBodyComposition = "body_composition"

	WorkoutStatusPlanned    = "planned"
	WorkoutStatusInProgress = "in_progress"
	WorkoutStatusCompleted  = "completed"
	WorkoutStatusIncomplete = "incomplete"
	WorkoutStatusMissed     = "missed"

	// ResolutionSkipped and ResolutionRecovered record how an athlete resolved a
	// missed workout. A nil resolution means the missed workout is unresolved.
	ResolutionSkipped   = "skipped"
	ResolutionRecovered = "recovered"
)

var (
	ValidTrainingGoals = []string{
		GoalGeneralHealth, GoalStrength, GoalHypertrophy,
		GoalConditioning, GoalPower, GoalBodyComposition,
	}
	ValidActivityLevels   = []string{"sedentary", "light", "moderate", "high"}
	ValidExperienceLevels = []string{"beginner", "intermediate", "advanced"}
	ValidEquipment        = []string{
		"bodyweight", "bands", "dumbbells", "barbell", "machines",
		"cardio_machine", "full_gym",
	}
	ValidWorkoutStatuses = []string{
		WorkoutStatusPlanned, WorkoutStatusInProgress, WorkoutStatusCompleted,
		WorkoutStatusIncomplete, WorkoutStatusMissed,
	}
	ValidSessionStatuses = []string{"draft", "active", "completed", "discarded"}
)

func IsValidTrainingGoal(goal string) bool {
	return slices.Contains(ValidTrainingGoals, goal)
}

func IsValidWorkoutStatus(status string) bool {
	return slices.Contains(ValidWorkoutStatuses, status)
}

// TrainingProfile is the goal-led training contract. It intentionally remains
// separate from UserProfile and UserSettings so legacy profile/settings reads
// retain their existing wire shapes.
type TrainingProfile struct {
	PrimaryGoal            string         `json:"primary_goal"`
	AvailableDays          []int          `json:"available_days"`
	UsualActivity          string         `json:"usual_activity"`
	Experience             string         `json:"experience"`
	Equipment              []string       `json:"equipment"`
	SessionDurationMinutes int            `json:"session_duration_minutes"`
	Timezone               string         `json:"timezone"`
	Preferences            map[string]any `json:"preferences"`
	Revision               int64          `json:"revision"`
	CreatedAt              time.Time      `json:"created_at"`
	UpdatedAt              time.Time      `json:"updated_at"`
}

// Validate rejects values that would make schedule generation ambiguous.
func (p TrainingProfile) Validate() error {
	if !IsValidTrainingGoal(p.PrimaryGoal) {
		return validationError("primary_goal", "unknown training goal")
	}
	if !slices.Contains(ValidActivityLevels, p.UsualActivity) {
		return validationError("usual_activity", "unknown activity level")
	}
	if !slices.Contains(ValidExperienceLevels, p.Experience) {
		return validationError("experience", "unknown experience level")
	}
	if len(p.AvailableDays) == 0 || len(p.AvailableDays) > 7 {
		return validationError("available_days", "available_days must contain 1 to 7 unique ISO weekdays")
	}
	seenDays := make(map[int]struct{}, len(p.AvailableDays))
	for _, day := range p.AvailableDays {
		if day < 1 || day > 7 {
			return validationError("available_days", "available_days must use ISO weekdays 1 through 7")
		}
		if _, exists := seenDays[day]; exists {
			return validationError("available_days", "available_days must be unique")
		}
		seenDays[day] = struct{}{}
	}
	seenEquipment := make(map[string]struct{}, len(p.Equipment))
	for _, equipment := range p.Equipment {
		if !slices.Contains(ValidEquipment, equipment) {
			return validationError("equipment", "unknown equipment value")
		}
		if _, exists := seenEquipment[equipment]; exists {
			return validationError("equipment", "equipment values must be unique")
		}
		seenEquipment[equipment] = struct{}{}
	}
	if p.SessionDurationMinutes < 20 || p.SessionDurationMinutes > 120 {
		return validationError("session_duration_minutes", "session_duration_minutes must be between 20 and 120")
	}
	if p.Timezone == "" {
		return validationError("timezone", "timezone is required")
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return validationError("timezone", "timezone must be a valid IANA timezone")
	}
	return nil
}

// UpdateTrainingProfileRequest is a partial profile update. The service merges
// it onto the current profile and validates the resulting complete profile.
type UpdateTrainingProfileRequest struct {
	PrimaryGoal            *string         `json:"primary_goal,omitempty"`
	AvailableDays          *[]int          `json:"available_days,omitempty"`
	UsualActivity          *string         `json:"usual_activity,omitempty"`
	Experience             *string         `json:"experience,omitempty"`
	Equipment              *[]string       `json:"equipment,omitempty"`
	SessionDurationMinutes *int            `json:"session_duration_minutes,omitempty"`
	Timezone               *string         `json:"timezone,omitempty"`
	Preferences            *map[string]any `json:"preferences,omitempty"`
	ExpectedRevision       int64           `json:"expected_revision" validate:"gte=0"`
	OperationKey           string          `json:"operation_key" validate:"required"`
}

type StarterProgramFilter struct {
	PrimaryGoal            string
	AvailableDays          int
	AvailableWeekdays      []int
	UsualActivity          string
	Experience             string
	Equipment              []string
	SessionDurationMinutes int
}

type StarterProgram struct {
	ID              uuid.UUID        `json:"id"`
	Slug            string           `json:"slug"`
	Version         int              `json:"version"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	PrimaryGoal     string           `json:"primary_goal"`
	MinDays         int              `json:"min_days"`
	MaxDays         int              `json:"max_days"`
	Experience      []string         `json:"experience"`
	Equipment       []string         `json:"equipment"`
	DurationMinutes int              `json:"duration_minutes"`
	Rationale       string           `json:"rationale"`
	Roadmap         map[string]any   `json:"roadmap"`
	Workouts        []ProgramWorkout `json:"workouts"`
}

type Program struct {
	ID               uuid.UUID        `json:"id"`
	StarterProgramID *uuid.UUID       `json:"starter_program_id,omitempty"`
	StarterVersion   *int             `json:"starter_version,omitempty"`
	Name             string           `json:"name"`
	PrimaryGoal      string           `json:"primary_goal"`
	Roadmap          map[string]any   `json:"roadmap"`
	Active           bool             `json:"active"`
	Revision         int64            `json:"revision"`
	Workouts         []ProgramWorkout `json:"workouts"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
	// ScheduledThrough is the last date the schedule fill covered for this
	// program. It is storage state, not part of the contract.
	ScheduledThrough *string `json:"-"`
}

// Placed reports whether every unit of the program has its weekdays. A program
// is always all placed or all unplaced.
func (p *Program) Placed() bool {
	if p == nil || len(p.Workouts) == 0 {
		return false
	}
	for _, unit := range p.Workouts {
		if len(unit.Weekdays) == 0 {
			return false
		}
	}
	return true
}

// UnitKind says whether a program or scheduled unit is an exercise workout or
// a planned sport session.
type UnitKind string

const (
	// UnitKindExercises is a set-based workout; the default for every unit
	// created before planned sport sessions existed.
	UnitKindExercises UnitKind = "exercises"
	// UnitKindSport is a planned sport session completed by a linked sport
	// activity.
	UnitKindSport UnitKind = "sport"
)

// NormalizeUnitKind treats an absent kind as exercises so older clients and
// rows keep their shape.
func NormalizeUnitKind(kind UnitKind) UnitKind {
	if kind == "" {
		return UnitKindExercises
	}
	return kind
}

// DistanceSports are the sport identifiers that may carry a planned distance.
var DistanceSports = map[string]bool{"cycling": true, "running": true, "swimming": true, "other": true}

// SportTarget is the planned sport snapshot of a sport unit.
type SportTarget struct {
	SportID               string  `json:"sport_id"`
	SportName             string  `json:"sport_name"`
	TargetDurationMinutes int     `json:"target_duration_minutes"`
	TargetDistanceMeters  *int    `json:"target_distance_meters,omitempty"`
	Notes                 *string `json:"notes,omitempty"`
	// Intensity says how the session is meant to feel. Its only value is
	// IntensityEasy; it is left out when unset.
	Intensity *string `json:"intensity,omitempty" enums:"easy"`
}

// Copy returns a value copy with its own pointer fields.
func (t SportTarget) Copy() SportTarget {
	out := t
	if t.Intensity != nil {
		intensity := *t.Intensity
		out.Intensity = &intensity
	}
	if t.TargetDistanceMeters != nil {
		distance := *t.TargetDistanceMeters
		out.TargetDistanceMeters = &distance
	}
	if t.Notes != nil {
		notes := *t.Notes
		out.Notes = &notes
	}
	return out
}

// ScheduledSport is the sport snapshot of a scheduled sport session plus the
// activity that completed it, when one exists.
type ScheduledSport struct {
	SportTarget
	SportActivityID *uuid.UUID `json:"sport_activity_id,omitempty"`
	PerformedDate   *string    `json:"performed_date,omitempty"`
}

// Size limits for a program. Schedule materialization allocates one set per
// target set of every exercise of every unit, so each factor is bounded.
const (
	MaxProgramWorkouts         = 14
	MaxProgramWorkoutExercises = 50
	MaxProgramTargetSets       = 20
	// MaxProgramRoadmapBytes bounds the free-form roadmap, measured as
	// compact JSON. Real roadmaps are a few hundred bytes.
	MaxProgramRoadmapBytes = 16 * 1024
)

// ScheduleHorizonDays is how far ahead of today the active program is kept
// filled with sessions.
const ScheduleHorizonDays = 56

// WeekdayList is the ISO weekdays (Monday=1) a program unit sits on. A nil
// list means the unit is unplaced. It always encodes as a JSON array, so a
// client can tell that the API supports weekdays from the field's presence.
type WeekdayList []int

// MarshalJSON encodes a nil list as [] rather than null.
func (l WeekdayList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]int(l))
}

type ProgramWorkout struct {
	ID               uuid.UUID    `json:"id"`
	Kind             UnitKind     `json:"kind"`
	Name             string       `json:"name"`
	PreferredWeekday *int         `json:"preferred_weekday,omitempty"`
	Weekdays         WeekdayList  `json:"weekdays"`
	SequencePosition int          `json:"sequence_position"`
	Sport            *SportTarget `json:"sport,omitempty"`
	// WeekTargets is the planned duration of a sport unit for named weeks. A
	// week without an entry uses the sport target's duration. Responses
	// always carry the key. On a program update, a key that is absent keeps
	// the stored entries of a unit named by id, so a client older than
	// contract 1.24.0 does not erase them; [] clears them. An exercises unit
	// never has any.
	WeekTargets WeekTargetList `json:"week_targets"`
	// WarmupRoutineID and CooldownRoutineID name the stretching routines the
	// athlete chose for this workout; null means the app picks by body area.
	// Responses always carry both keys. On a program update, a key that is
	// absent keeps the stored choice of a unit named by id, so a client older
	// than contract 1.16.0 does not clear it; null or "" clears it. A sport
	// unit never has one.
	WarmupRoutineID   OptionalText      `json:"warmup_routine_id" swaggertype:"string"`
	CooldownRoutineID OptionalText      `json:"cooldown_routine_id" swaggertype:"string"`
	Exercises         []ProgramExercise `json:"exercises"`
}

// IsSport reports whether the unit is a planned sport session.
func (w ProgramWorkout) IsSport() bool { return NormalizeUnitKind(w.Kind) == UnitKindSport }

type ProgramExercise struct {
	ID                      uuid.UUID  `json:"id"`
	CatalogID               *uuid.UUID `json:"catalog_id,omitempty"`
	SourceStarterExerciseID *uuid.UUID `json:"source_starter_exercise_id,omitempty"`
	Name                    string     `json:"name"`
	Category                string     `json:"category"`
	Modality                string     `json:"modality"`
	ExerciseOrder           int        `json:"exercise_order"`
	TargetSets              int        `json:"target_sets"`
	TargetReps              *int       `json:"target_reps,omitempty"`
	TargetWeight            *float64   `json:"target_weight,omitempty"`
	TargetDurationSeconds   *int       `json:"target_duration_seconds,omitempty"`
	RestSeconds             *int       `json:"rest_seconds,omitempty"`
	Notes                   *string    `json:"notes,omitempty"`
	// SupersetGroup joins this exercise with its neighbours that carry the
	// same number (contract 1.25.0); null means not grouped. Responses always
	// carry the key.
	SupersetGroup *int `json:"superset_group"`
}

type CreateProgramRequest struct {
	Name        string           `json:"name" validate:"required,min=1,max=200"`
	PrimaryGoal string           `json:"primary_goal" validate:"required"`
	Roadmap     map[string]any   `json:"roadmap"`
	Workouts    []ProgramWorkout `json:"workouts" validate:"required,min=1"`
	// Active false saves the program without starting it. Omitted means true,
	// which is what clients older than contract 1.10.0 rely on.
	Active       *bool  `json:"active,omitempty"`
	OperationKey string `json:"operation_key" validate:"required"`
}

type UpdateProgramRequest struct {
	Name             string           `json:"name" validate:"required,min=1,max=200"`
	PrimaryGoal      string           `json:"primary_goal" validate:"required"`
	Roadmap          map[string]any   `json:"roadmap"`
	Active           bool             `json:"active"`
	Workouts         []ProgramWorkout `json:"workouts" validate:"required,min=1"`
	ExpectedRevision int64            `json:"expected_revision" validate:"required,min=1"`
	OperationKey     string           `json:"operation_key" validate:"required"`
}

type CloneStarterProgramRequest struct {
	StarterProgramID uuid.UUID `json:"starter_program_id" validate:"required"`
	StarterVersion   int       `json:"starter_version" validate:"required,min=1"`
	Name             *string   `json:"name,omitempty"`
	OperationKey     string    `json:"operation_key" validate:"required"`
}

type AdoptLegacyProgramRequest struct {
	OperationKey     string `json:"operation_key" validate:"required"`
	ExpectedRevision int64  `json:"expected_revision" validate:"eq=0"`
}

type AdoptLegacyProgramResponse struct {
	Program  Program            `json:"program"`
	Schedule []ScheduledWorkout `json:"schedule"`
	Adopted  bool               `json:"adopted"`
}

// LegacyWeeklyAssignment is an owned legacy template assigned to an ISO
// weekday. It is an import input and never becomes mutable goal-training
// provenance.
type LegacyWeeklyAssignment struct {
	Weekday  int
	Template WorkoutTemplate
}

// ProgramFromLegacyWeeklyPlan maps owned recurring assignments into a detached
// goal-training program without mutating or retaining legacy row identity.
func ProgramFromLegacyWeeklyPlan(primaryGoal string, assignments []LegacyWeeklyAssignment) (*Program, []int, error) {
	if !IsValidTrainingGoal(primaryGoal) {
		return nil, nil, validationError("primary_goal", "unknown training goal")
	}
	ordered := append([]LegacyWeeklyAssignment(nil), assignments...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Weekday < ordered[j].Weekday })
	if len(ordered) == 0 {
		return nil, nil, validationError("weekly_plan", "no adoptable weekly workouts")
	}

	program := &Program{
		Name:        LegacyProgramName,
		PrimaryGoal: primaryGoal,
		Roadmap:     map[string]any{"source": "legacy_weekly_plan"},
		Active:      true,
		Workouts:    make([]ProgramWorkout, 0, len(ordered)),
	}
	weekdays := make([]int, 0, len(ordered))
	seen := make(map[int]bool, len(ordered))
	for index, assignment := range ordered {
		if assignment.Weekday < 1 || assignment.Weekday > 7 || seen[assignment.Weekday] {
			return nil, nil, validationError("weekly_plan", "weekly assignments must use unique ISO weekdays")
		}
		seen[assignment.Weekday] = true
		if len(assignment.Template.Exercises) == 0 {
			return nil, nil, validationError("weekly_plan", "assigned templates must contain an exercise")
		}
		weekday := assignment.Weekday
		workout := ProgramWorkout{
			Name:             assignment.Template.Name,
			PreferredWeekday: &weekday,
			// An adopted weekly plan already says which day each workout
			// sits on, so the program is placed from the start.
			Weekdays:         WeekdayList{weekday},
			SequencePosition: index + 1,
			Exercises:        make([]ProgramExercise, 0, len(assignment.Template.Exercises)),
		}
		for exerciseIndex, legacy := range assignment.Template.Exercises {
			if legacy.Name == "" {
				return nil, nil, validationError("weekly_plan", "assigned exercises require a name")
			}
			modality := "strength"
			targetSets := 1
			if legacy.Sets != nil && *legacy.Sets > 0 {
				targetSets = min(*legacy.Sets, MaxProgramTargetSets)
			}
			var durationSeconds *int
			if legacy.DurationMinutes != nil {
				modality = "cardio"
				targetSets = 1
				seconds := *legacy.DurationMinutes * 60
				durationSeconds = &seconds
			} else if legacy.DurationSeconds != nil {
				// A hold or stretch stays strength work, timed per set.
				durationSeconds = legacy.DurationSeconds
			}
			category := assignment.Template.SubtypeID
			if category == "" || category == "general" {
				category = assignment.Template.TypeID
			}
			if category == "" {
				category = "other"
			}
			workout.Exercises = append(workout.Exercises, ProgramExercise{
				CatalogID:             legacy.CatalogID,
				Name:                  legacy.Name,
				Category:              category,
				Modality:              modality,
				ExerciseOrder:         exerciseIndex + 1,
				TargetSets:            targetSets,
				TargetReps:            legacy.Reps,
				TargetWeight:          legacy.Weight,
				TargetDurationSeconds: durationSeconds,
				RestSeconds:           legacy.RestSeconds,
				Notes:                 legacy.Notes,
				SupersetGroup:         legacy.SupersetGroup,
			})
		}
		program.Workouts = append(program.Workouts, workout)
		weekdays = append(weekdays, weekday)
	}
	return program, weekdays, nil
}

// NextFutureWeek returns the next local Monday-through-Sunday range. If today
// is Monday, it starts seven days later so adoption never targets this week.
func NextFutureWeek(now time.Time, timezone string) (string, string, error) {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return "", "", validationError("timezone", "timezone must be a valid IANA timezone")
	}
	local := now.In(location)
	date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, location)
	daysUntilMonday := (int(time.Monday) - int(date.Weekday()) + 7) % 7
	if daysUntilMonday == 0 {
		daysUntilMonday = 7
	}
	from := date.AddDate(0, 0, daysUntilMonday)
	to := from.AddDate(0, 0, 6)
	return from.Format(time.DateOnly), to.Format(time.DateOnly), nil
}

type ScheduledWorkout struct {
	ID               uuid.UUID       `json:"id"`
	Kind             UnitKind        `json:"kind"`
	ProgramID        *uuid.UUID      `json:"program_id,omitempty"`
	ProgramWorkoutID *uuid.UUID      `json:"program_workout_id,omitempty"`
	Date             string          `json:"date"`
	Name             string          `json:"name"`
	SequencePosition *int            `json:"sequence_position,omitempty"`
	Sport            *ScheduledSport `json:"sport,omitempty"`
	Status           string          `json:"status"`
	FinalizedAt      *time.Time      `json:"finalized_at,omitempty"`
	Resolution       *string         `json:"resolution,omitempty" enums:"skipped,recovered"`
	ResolvedAt       *time.Time      `json:"resolved_at,omitempty"`
	Revision         int64           `json:"revision"`
	RequiredSets     []ScheduledSet  `json:"required_sets"`
	ExtraSets        []PerformedSet  `json:"extra_sets"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	// SlotDate is the layout date the program fill generated this session
	// for. It never changes, including when the session is moved, and is nil
	// for recover copies and off-plan sessions. Storage state only.
	SlotDate *string `json:"-"`
}

// IsSport reports whether the scheduled unit is a sport session.
func (w ScheduledWorkout) IsSport() bool { return NormalizeUnitKind(w.Kind) == UnitKindSport }

func (w ScheduledWorkout) Validate() error {
	if !IsValidWorkoutStatus(w.Status) {
		return validationError("status", "unknown scheduled workout status")
	}
	if w.IsSport() {
		if w.Sport == nil {
			return validationError("sport", "sport sessions require a sport snapshot")
		}
		if len(w.RequiredSets) > 0 || len(w.ExtraSets) > 0 {
			return validationError("kind", "sport sessions have no sets")
		}
		if w.Status == WorkoutStatusInProgress || w.Status == WorkoutStatusIncomplete {
			return validationError("status", "sport sessions are planned, completed, or missed")
		}
	}
	for _, set := range w.RequiredSets {
		if err := set.Validate(); err != nil {
			return err
		}
	}
	for _, set := range w.ExtraSets {
		if !set.IsExtra || set.ScheduledSetID != nil {
			return validationError("extra_sets", "extra sets cannot satisfy a required set")
		}
	}
	return nil
}

type ScheduledSet struct {
	ID                    uuid.UUID  `json:"id"`
	ProgramExerciseID     *uuid.UUID `json:"program_exercise_id,omitempty"`
	CatalogID             *uuid.UUID `json:"catalog_id,omitempty"`
	ExerciseName          string     `json:"exercise_name"`
	ExerciseCategory      string     `json:"exercise_category"`
	ExerciseModality      string     `json:"exercise_modality"`
	ExerciseOrder         int        `json:"exercise_order"`
	SetIndex              int        `json:"set_index"`
	TargetReps            *int       `json:"target_reps,omitempty"`
	TargetWeight          *float64   `json:"target_weight,omitempty"`
	TargetDurationSeconds *int       `json:"target_duration_seconds,omitempty"`
	RestSeconds           *int       `json:"rest_seconds,omitempty"`
	Notes                 *string    `json:"notes,omitempty"`
	// SupersetGroup is the exercise's group, repeated on each of its sets
	// (contract 1.25.0); null means not grouped.
	SupersetGroup         *int       `json:"superset_group"`
	Checked               bool       `json:"checked"`
	PerformedSetID        *uuid.UUID `json:"performed_set_id,omitempty"`
	ActualReps            *int       `json:"actual_reps"`
	ActualWeight          *float64   `json:"actual_weight"`
	ActualDurationSeconds *int       `json:"actual_duration_seconds"`
}

func (s ScheduledSet) Validate() error {
	if s.ExerciseName == "" || s.ExerciseCategory == "" {
		return validationError("required_sets", "scheduled sets require immutable exercise snapshots")
	}
	if s.ExerciseModality != "strength" && s.ExerciseModality != "cardio" {
		return validationError("required_sets", "unknown exercise modality")
	}
	if s.ExerciseOrder < 1 || s.SetIndex < 1 {
		return validationError("required_sets", "exercise_order and set_index must be positive")
	}
	return nil
}

type WorkoutSession struct {
	ID                 uuid.UUID      `json:"id"`
	ScheduledWorkoutID *uuid.UUID     `json:"scheduled_workout_id,omitempty"`
	Date               string         `json:"date"`
	Name               string         `json:"name"`
	Status             string         `json:"status"`
	Notes              *string        `json:"notes,omitempty"`
	StartedAt          *time.Time     `json:"started_at,omitempty"`
	CompletedAt        *time.Time     `json:"completed_at,omitempty"`
	Revision           int64          `json:"revision"`
	Sets               []PerformedSet `json:"sets"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}

type PerformedSet struct {
	ID               uuid.UUID  `json:"id"`
	ScheduledSetID   *uuid.UUID `json:"scheduled_set_id,omitempty"`
	ExerciseID       *uuid.UUID `json:"exercise_id,omitempty"`
	IsExtra          bool       `json:"is_extra"`
	ExerciseName     string     `json:"exercise_name"`
	ExerciseCategory string     `json:"exercise_category"`
	ExerciseModality string     `json:"exercise_modality"`
	SetIndex         int        `json:"set_index"`
	TargetReps       *int       `json:"target_reps,omitempty"`
	TargetWeight     *float64   `json:"target_weight,omitempty"`
	ActualReps       *int       `json:"actual_reps,omitempty"`
	ActualWeight     *float64   `json:"actual_weight,omitempty"`
	DurationSeconds  *int       `json:"duration_seconds,omitempty"`
	Completed        bool       `json:"completed"`
	OperationKey     string     `json:"operation_key"`
	Revision         int64      `json:"revision"`
}

func (s PerformedSet) Validate() error {
	if s.IsExtra == (s.ScheduledSetID != nil) {
		return validationError("is_extra", "required results must reference a scheduled set and extra sets must not")
	}
	if s.ExerciseName == "" || s.ExerciseCategory == "" {
		return validationError("exercise_name", "performed sets require immutable exercise snapshots")
	}
	if s.ExerciseModality != "strength" && s.ExerciseModality != "cardio" {
		return validationError("exercise_modality", "unknown exercise modality")
	}
	return nil
}

type SetMutationRequest struct {
	OperationKey     string   `json:"operation_key" validate:"required"`
	ExpectedRevision int64    `json:"expected_revision" validate:"required,min=1"`
	ActualReps       *int     `json:"actual_reps,omitempty"`
	ActualWeight     *float64 `json:"actual_weight,omitempty"`
	DurationSeconds  *int     `json:"duration_seconds,omitempty"`
	Completed        bool     `json:"completed"`
}

type ExtraSetRequest struct {
	OperationKey     string     `json:"operation_key" validate:"required"`
	ExpectedRevision int64      `json:"expected_revision" validate:"required,min=1"`
	ExerciseID       *uuid.UUID `json:"exercise_id,omitempty"`
	ExerciseName     string     `json:"exercise_name" validate:"required"`
	ExerciseCategory string     `json:"exercise_category" validate:"required"`
	ExerciseModality string     `json:"exercise_modality" validate:"required,oneof=strength cardio"`
	SetIndex         int        `json:"set_index" validate:"required,min=1"`
	ActualReps       *int       `json:"actual_reps,omitempty"`
	ActualWeight     *float64   `json:"actual_weight,omitempty"`
	DurationSeconds  *int       `json:"duration_seconds,omitempty"`
	Completed        bool       `json:"completed"`
}

type RevisionRequest struct {
	OperationKey     string `json:"operation_key" validate:"required"`
	ExpectedRevision int64  `json:"expected_revision" validate:"required,min=1"`
}

type MaterializeScheduleRequest struct {
	ProgramID        uuid.UUID `json:"program_id" validate:"required"`
	From             string    `json:"from" validate:"required"`
	To               string    `json:"to" validate:"required"`
	OperationKey     string    `json:"operation_key" validate:"required"`
	ExpectedRevision int64     `json:"expected_revision" validate:"required,min=1"`
}

type RegenerateScheduleRequest struct {
	ProgramID        uuid.UUID `json:"program_id" validate:"required"`
	From             string    `json:"from" validate:"required"`
	To               string    `json:"to" validate:"required"`
	Apply            bool      `json:"apply"`
	PreviewToken     string    `json:"preview_token,omitempty"`
	OperationKey     string    `json:"operation_key" validate:"required"`
	ExpectedRevision int64     `json:"expected_revision" validate:"required,min=1"`
}

type RegenerateScheduleResponse struct {
	PreviewToken      string             `json:"preview_token"`
	RetainedFrom      *string            `json:"retained_from,omitempty"`
	RetainedTo        *string            `json:"retained_to,omitempty"`
	ReplacedFrom      *string            `json:"replaced_from,omitempty"`
	ReplacedTo        *string            `json:"replaced_to,omitempty"`
	ScheduledWorkouts []ScheduledWorkout `json:"scheduled_workouts"`
}

type PatchScheduledWorkoutRequest struct {
	Name             *string         `json:"name,omitempty"`
	RequiredSets     *[]ScheduledSet `json:"required_sets,omitempty"`
	OperationKey     string          `json:"operation_key" validate:"required"`
	ExpectedRevision int64           `json:"expected_revision" validate:"required,min=1"`
}

type PatchScheduledSetTargetRequest struct {
	TargetReps            *int     `json:"target_reps,omitempty"`
	TargetWeight          *float64 `json:"target_weight,omitempty"`
	TargetDurationSeconds *int     `json:"target_duration_seconds,omitempty"`
	RestSeconds           *int     `json:"rest_seconds,omitempty"`
	Notes                 *string  `json:"notes,omitempty"`
	OperationKey          string   `json:"operation_key" validate:"required"`
	ExpectedRevision      int64    `json:"expected_revision" validate:"required,min=1"`
}

// MoveScheduledWorkoutRequest moves one planned, unstarted session to another
// date. The program's weekdays do not change.
type MoveScheduledWorkoutRequest struct {
	Date             string `json:"date" validate:"required"`
	OperationKey     string `json:"operation_key" validate:"required"`
	ExpectedRevision int64  `json:"expected_revision" validate:"required,min=1"`
}

type RecoverScheduledWorkoutRequest struct {
	Date         string `json:"date" validate:"required"`
	OperationKey string `json:"operation_key" validate:"required"`
}

type ProposedTrainingProfile struct {
	PrimaryGoal            string         `json:"primary_goal"`
	AvailableDays          []int          `json:"available_days"`
	UsualActivity          string         `json:"usual_activity"`
	Experience             string         `json:"experience"`
	Equipment              []string       `json:"equipment"`
	SessionDurationMinutes int            `json:"session_duration_minutes"`
	Timezone               string         `json:"timezone"`
	Preferences            map[string]any `json:"preferences"`
}

func (p ProposedTrainingProfile) TrainingProfile() TrainingProfile {
	return TrainingProfile{PrimaryGoal: p.PrimaryGoal, AvailableDays: p.AvailableDays, UsualActivity: p.UsualActivity, Experience: p.Experience, Equipment: p.Equipment, SessionDurationMinutes: p.SessionDurationMinutes, Timezone: p.Timezone, Preferences: p.Preferences}
}

// PreviewPlanTransitionRequest previews the start of a program, optionally
// together with a training-profile change. Without a proposed profile the
// stored profile is used and left unchanged. Without a program or starter the
// athlete's active program is the target, and the top recommended starter
// when there is none. To only bounds the sessions returned.
type PreviewPlanTransitionRequest struct {
	ProposedProfile  *ProposedTrainingProfile `json:"proposed_profile,omitempty"`
	ProgramID        *uuid.UUID               `json:"program_id,omitempty"`
	StarterProgramID *uuid.UUID               `json:"starter_program_id,omitempty"`
	StarterVersion   *int                     `json:"starter_version,omitempty"`
	From             string                   `json:"from" validate:"required"`
	To               string                   `json:"to,omitempty"`
}

// DefaultTransitionPreviewDays is how many days of sessions a start preview
// returns when the request names no end date.
const DefaultTransitionPreviewDays = 28

type ApplyPlanTransitionRequest struct {
	PreviewPlanTransitionRequest
	PreviewToken            string `json:"preview_token" validate:"required"`
	OperationKey            string `json:"operation_key" validate:"required"`
	ExpectedProfileRevision int64  `json:"expected_profile_revision" validate:"gte=0"`
}

// ProgramRef names a program without its units.
type ProgramRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type PlanTransitionPreview struct {
	PreviewToken              string                   `json:"preview_token"`
	ProposedProfile           *ProposedTrainingProfile `json:"proposed_profile"`
	TargetProgram             Program                  `json:"target_program"`
	RecommendedStarterProgram *StarterProgram          `json:"recommended_starter_program"`
	FirstAffectedDate         *string                  `json:"first_affected_date"`
	ScheduledWorkouts         []ScheduledWorkout       `json:"scheduled_workouts"`
	// StartDate is the first date the start may change: the later of the
	// requested from date and today in the athlete's timezone.
	StartDate string `json:"start_date"`
	// ReplacesProgram is the active program this start would replace. It is
	// nil when there is none or when the target is already the active one.
	ReplacesProgram *ProgramRef `json:"replaces_program"`
	// OffAvailability lists the target's units that sit on weekdays outside
	// the athlete's available days. It is always present.
	OffAvailability []OffAvailabilityUnit `json:"off_availability"`
}

type CreateWorkoutSessionRequest struct {
	ScheduledWorkoutID *uuid.UUID `json:"scheduled_workout_id,omitempty"`
	Date               string     `json:"date" validate:"required"`
	Name               string     `json:"name" validate:"required"`
	Notes              *string    `json:"notes,omitempty"`
	OperationKey       string     `json:"operation_key" validate:"required"`
	ExpectedRevision   int64      `json:"expected_revision" validate:"gte=0"`
}

type PatchWorkoutSessionRequest struct {
	Name             *string `json:"name,omitempty"`
	Notes            *string `json:"notes,omitempty"`
	Status           *string `json:"status,omitempty"`
	OperationKey     string  `json:"operation_key" validate:"required"`
	ExpectedRevision int64   `json:"expected_revision" validate:"required,min=1"`
}

type DayParticipation struct {
	ID                   uuid.UUID `json:"id"`
	Date                 string    `json:"date"`
	ScheduledOpportunity bool      `json:"scheduled_opportunity"`
	Participated         bool      `json:"participated"`
	FinalizedAt          time.Time `json:"finalized_at"`
	Timezone             string    `json:"timezone"`
	LocalDate            string    `json:"local_date"`
	Revision             int64     `json:"revision"`
}

type IdempotencyRecord struct {
	Scope            string
	OperationKey     string
	RequestHash      string
	ResponseStatus   int
	ResponseBody     []byte
	ResourceType     string
	ResourceID       *uuid.UUID
	ResourceRevision *int64
	CreatedAt        time.Time
	ExpiresAt        *time.Time
}

func validationError(field, message string) error {
	return &ValidationError{Field: field, Message: message}
}

func ValidateDateRange(from, to string) error {
	fromDate, err := ParseDate(from)
	if err != nil {
		return validationError("from", "from must be YYYY-MM-DD")
	}
	toDate, err := ParseDate(to)
	if err != nil {
		return validationError("to", "to must be YYYY-MM-DD")
	}
	if toDate.Before(fromDate) {
		return validationError("to", "to must not be before "+from)
	}
	if toDate.After(fromDate.AddDate(0, 0, MaxTrainingRangeDays-1)) {
		return validationError("range", "date range must not exceed 366 inclusive days")
	}
	return nil
}

// SwapScheduledExerciseRequest replaces one exercise of a dated workout with
// another for that date only. Sets already performed stay under the exercise
// they were performed as; the program and the saved workout do not change.
type SwapScheduledExerciseRequest struct {
	OperationKey     string `json:"operation_key" validate:"required"`
	ExpectedRevision int64  `json:"expected_revision" validate:"required,min=1"`
	ExerciseName     string `json:"exercise_name" validate:"required,max=120"`
	ExerciseCategory string `json:"exercise_category" validate:"required,max=64"`
}
