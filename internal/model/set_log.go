package model

import (
	"time"

	"github.com/google/uuid"
)

// SetLog is one performed (or planned-but-skipped) set within a day's workout.
// It is the per-set source of truth behind the active workout player and the
// "last time you did X" history. exercise_overrides keeps per-exercise notes.
type SetLog struct {
	ID       uuid.UUID `json:"id"`
	DayLogID uuid.UUID `json:"-"`
	// ExerciseID is the owned saved-workout exercise. It is null for an
	// imported set with no matching saved-workout exercise, or when that
	// exercise was deleted; the name snapshot below still identifies it.
	ExerciseID       *uuid.UUID `json:"exercise_id"`
	ExerciseName     string     `json:"exercise_name,omitempty"`
	ExerciseCategory string     `json:"exercise_category,omitempty"`
	ExerciseModality string     `json:"exercise_modality,omitempty"`
	SetIndex         int        `json:"set_index" validate:"required,min=1"`
	TargetReps       *int       `json:"target_reps,omitempty"`
	TargetWeight     *float64   `json:"target_weight,omitempty"`
	ActualReps       *int       `json:"actual_reps,omitempty"`
	ActualWeight     *float64   `json:"actual_weight,omitempty"`
	DurationSeconds  *int       `json:"duration_seconds,omitempty"`
	Completed        bool       `json:"completed"`
	// SupersetGroup is the group the exercise was done in (contract 1.25.0);
	// null means not grouped.
	SupersetGroup *int `json:"superset_group"`
}

// CreateSetLogRequest is a single set in a create/update day-log request. A
// completed set must record what was done — actual_reps or duration_seconds.
//
// A set names its exercise one of two ways. ExerciseID is an exercise of the
// athlete's saved workout, and the stored name, category, and modality are
// read from it. A set without ExerciseID belongs to an exercise the athlete
// added during the workout (contract 1.30.0) and carries its own
// ExerciseName, ExerciseCategory, and ExerciseModality.
type CreateSetLogRequest struct {
	ExerciseID       *uuid.UUID `json:"exercise_id,omitempty"`
	ExerciseName     string     `json:"exercise_name,omitempty"`
	ExerciseCategory string     `json:"exercise_category,omitempty"`
	ExerciseModality string     `json:"exercise_modality,omitempty"`
	SetIndex         int        `json:"set_index" validate:"required,min=1"`
	TargetReps       *int       `json:"target_reps,omitempty"`
	TargetWeight     *float64   `json:"target_weight,omitempty"`
	ActualReps       *int       `json:"actual_reps,omitempty"`
	ActualWeight     *float64   `json:"actual_weight,omitempty"`
	DurationSeconds  *int       `json:"duration_seconds,omitempty"`
	Completed        bool       `json:"completed"`
	// SupersetGroup is 1 to 20 and the same on every set of one exercise.
	SupersetGroup *int `json:"superset_group,omitempty" validate:"omitempty,min=1,max=20"`
}

// MaxAddedExerciseNameLength bounds the name of an exercise added during a
// workout, in characters after trimming.
const MaxAddedExerciseNameLength = 120

// ExerciseHistory is the most recent completed sets for one exercise, used to
// surface "last time" hints in the player. Date is the day those sets were done.
type ExerciseHistory struct {
	ExerciseID uuid.UUID `json:"exercise_id"`
	Date       string    `json:"date"`
	Sets       []SetLog  `json:"sets"`
}

// SetPerf is one completed strength set's load, used to compute records. The
// DAO returns these raw; the service reduces them to ExerciseRecord.
type SetPerf struct {
	ExerciseID uuid.UUID
	Weight     float64
	Reps       int
	Date       string
}

// ExerciseRecord is a user's all-time bests for one exercise: heaviest weight
// lifted, and best estimated 1RM (Epley). Pointers are nil when the exercise
// has no completed weighted sets yet.
type ExerciseRecord struct {
	ExerciseID    uuid.UUID `json:"exercise_id"`
	MaxWeight     *float64  `json:"max_weight"`
	MaxWeightReps *int      `json:"max_weight_reps"`
	MaxWeightDate *string   `json:"max_weight_date,omitempty"`
	BestE1RM      *float64  `json:"best_e1rm"`
	E1RMWeight    *float64  `json:"e1rm_weight"`
	E1RMReps      *int      `json:"e1rm_reps"`
	E1RMDate      *string   `json:"e1rm_date,omitempty"`
}

// ProgressionWeek is the heaviest completed weighted set of one week for one
// exercise. WeekStart is the week's Monday and Date is the day the set was
// lifted, both YYYY-MM-DD.
type ProgressionWeek struct {
	WeekStart     string  `json:"week_start"`
	MaxWeight     float64 `json:"max_weight"`
	MaxWeightReps int     `json:"max_weight_reps"`
	Date          string  `json:"date"`
}

// ExerciseProgression is one exercise's weekly heaviest sets, oldest week
// first. Only weeks with a completed weighted set have an entry.
type ExerciseProgression struct {
	ExerciseID uuid.UUID         `json:"exercise_id"`
	Weeks      []ProgressionWeek `json:"weeks"`
}

// ExerciseSessionSet is one completed set of a lift on one day. Reps, weight,
// and duration are what the athlete did; any of them may be absent.
type ExerciseSessionSet struct {
	ActualReps      *int     `json:"actual_reps"`
	ActualWeight    *float64 `json:"actual_weight"`
	DurationSeconds *int     `json:"duration_seconds"`
}

// ExerciseSession is one day a lift was performed, with its completed sets in
// the order they were done. Date is YYYY-MM-DD.
type ExerciseSession struct {
	Date string               `json:"date"`
	Sets []ExerciseSessionSet `json:"sets"`
}

// HeaviestSet is the heaviest completed weighted set in a lift's whole
// history, not only the page returned with it.
type HeaviestSet struct {
	Date   string  `json:"date"`
	Weight float64 `json:"weight"`
	Reps   int     `json:"reps"`
}

// ExerciseSessionsPage is one page of a lift's history, newest day first.
// NextBefore is the before value that returns the next page, nil on the last.
type ExerciseSessionsPage struct {
	Sessions   []ExerciseSession `json:"sessions"`
	NextBefore *string           `json:"next_before"`
	Heaviest   *HeaviestSet      `json:"heaviest"`
}

// ExerciseSessionsFilter names one lift and one page of its history. A set
// belongs to the lift when it matches any identity given: the saved-workout
// exercise, the catalog entry, or one of the names (lower case, trimmed). Before, when set, keeps days strictly earlier than it.
type ExerciseSessionsFilter struct {
	ExerciseID *uuid.UUID
	CatalogID  *uuid.UUID
	Names      []string
	Before     *time.Time
	Limit      int
}
