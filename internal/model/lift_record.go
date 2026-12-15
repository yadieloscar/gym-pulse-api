package model

import "github.com/google/uuid"

// RecordKind says what a lift's record is measured in.
type RecordKind string

const (
	// RecordWeight is the heaviest set, then more reps at that weight.
	RecordWeight RecordKind = "weight"
	// RecordReps is the most reps in one set, for a lift never done with weight.
	RecordReps RecordKind = "reps"
	// RecordTime is the longest set, for a hold.
	RecordTime RecordKind = "time"
)

// RecordSet is one set the athlete completed, in the fields its record's kind
// uses: weight and reps, reps, or a duration. Date is YYYY-MM-DD.
type RecordSet struct {
	Weight          *float64 `json:"weight"`
	Reps            *int     `json:"reps"`
	DurationSeconds *int     `json:"duration_seconds"`
	Date            string   `json:"date"`
	// ScheduledWorkoutID is the planned workout the set was done in; null for
	// an off-plan or imported workout.
	ScheduledWorkoutID *uuid.UUID `json:"scheduled_workout_id"`
}

// LiftRecord is the best set of one lift across planned, off-plan, and
// imported workouts. Never an estimate.
type LiftRecord struct {
	// Name is the name the lift was last logged under.
	Name string `json:"name"`
	// CatalogID and Names are the identities that name this lift to
	// GET /exercises/sessions. Names are lower case and trimmed.
	CatalogID *uuid.UUID `json:"catalog_id"`
	Names     []string   `json:"names"`
	Kind      RecordKind `json:"kind"`
	Record    RecordSet  `json:"record"`
	// Previous is the best set from a day before the record's, the one it
	// replaced. Null when the first day the lift was done still holds it.
	Previous *RecordSet `json:"previous"`
	// OtherBest is the best set from any other workout, before or after. A
	// client comparing the record's own workout uses it in place of Record.
	OtherBest *RecordSet `json:"other_best"`
	// Weeks are the best sets of each week in the requested window, by Kind,
	// oldest first. A week without one is left out.
	Weeks []LiftWeek `json:"weeks"`
}

// LiftWeek is a lift's best set in one Monday-start week.
type LiftWeek struct {
	WeekStart string `json:"week_start"`
	RecordSet
}

// LiftWorkoutBest is the best of one lift's countable sets in one workout,
// under one name. The DAO returns these; the service reduces them to
// LiftRecord. Each measure is nil when no set has it.
type LiftWorkoutBest struct {
	WorkoutID          uuid.UUID
	ScheduledWorkoutID *uuid.UUID
	Date               string
	Name               string
	// NameKey is Name in lower case, trimmed.
	NameKey    string
	CatalogID  *uuid.UUID
	Weight     *float64
	WeightReps *int
	Reps       *int
	Seconds    *int
}
