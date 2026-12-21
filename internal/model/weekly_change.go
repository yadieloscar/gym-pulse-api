package model

import (
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
)

// WeeklyChangeKindLiftTarget is a new target for one exercise of the program:
// the only kind of contract 1.28.0. See lighter_week.go for the other.
const WeeklyChangeKindLiftTarget = "lift_target"

// The states of a weekly change. A client sends accepted or skipped.
const (
	WeeklyChangeAccepted = "accepted"
	WeeklyChangeSkipped  = "skipped"
	WeeklyChangeUndone   = "undone"
)

// The reasons a weekly change cannot be applied or undone, returned as
// details.reason of 409 WEEKLY_CHANGE_CONFLICT.
const (
	WeeklyChangeReasonTargetChanged   = "target_changed"
	WeeklyChangeReasonAlreadyStarted  = "already_started"
	WeeklyChangeReasonNotPlanned      = "not_planned"
	WeeklyChangeReasonAlreadyAnswered = "already_answered"
	WeeklyChangeReasonWeekOver        = "week_over"
)

const (
	// MaxWeeklyChanges is how many changes one request may answer.
	MaxWeeklyChanges = 40
	// MaxWeeklyChangesRangeDays is the longest inclusive from..to range
	// GET /weekly-changes accepts.
	MaxWeeklyChangesRangeDays = 366
	// maxWeeklyWeightRatio and maxWeeklyWeightStep guard against a broken
	// client: a weight may not move by more than both. They are not a
	// training rule; the client holds the rules.
	maxWeeklyWeightRatio = 0.25
	maxWeeklyWeightStep  = 10
	maxWeeklyWeight      = 9999999.99
)

// LiftTarget is the reps and the weight one set asks for. A nil weight means
// the program names none and the set opens at what was last lifted.
type LiftTarget struct {
	TargetReps   int      `json:"target_reps"`
	TargetWeight *float64 `json:"target_weight"`
}

// Equal reports whether both targets ask for the same reps and weight, to the
// two decimals the database keeps.
func (t LiftTarget) Equal(other LiftTarget) bool {
	if t.TargetReps != other.TargetReps {
		return false
	}
	if t.TargetWeight == nil || other.TargetWeight == nil {
		return t.TargetWeight == nil && other.TargetWeight == nil
	}
	return RoundWeight(*t.TargetWeight) == RoundWeight(*other.TargetWeight)
}

// RoundWeight returns weight to the two decimals the database keeps.
func RoundWeight(weight float64) float64 { return math.Round(weight*100) / 100 }

// WeeklyChange is one answer an athlete gave to a change proposed for a week.
// See docs/CONTRACTS.md "Weekly changes".
type WeeklyChange struct {
	ID                uuid.UUID  `json:"id"`
	WeekStart         string     `json:"week_start"`
	Kind              string     `json:"kind"`
	Status            string     `json:"status"`
	ProgramWorkoutID  *uuid.UUID `json:"program_workout_id"`
	ProgramExerciseID *uuid.UUID `json:"program_exercise_id"`
	CatalogID         *uuid.UUID `json:"catalog_id"`
	ExerciseName      string     `json:"exercise_name"`
	From              LiftTarget `json:"from"`
	To                LiftTarget `json:"to"`
	// Workouts is what a lighter week changed, in date order. It is absent on
	// a lift, whose From and To say what changed; on a lighter week those two
	// are zero.
	Workouts  []LighterWorkout `json:"workouts,omitempty"`
	Revision  int64            `json:"revision"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
}

// ProgramTarget is what an accepted change leaves in a program whose exercise
// held From: the new reps, and the new weight only where it named one.
func (c WeeklyChange) ProgramTarget() LiftTarget {
	target := LiftTarget{TargetReps: c.To.TargetReps}
	if c.From.TargetWeight != nil {
		target.TargetWeight = c.To.TargetWeight
	}
	return target
}

// WeeklyChangesResponse is the body of GET and POST /weekly-changes.
// WeeklyChanges is never nil. Kinds, on GET, are the kinds this server
// accepts; a server older than contract 1.29.0 sends none.
type WeeklyChangesResponse struct {
	WeeklyChanges []WeeklyChange `json:"weekly_changes"`
	Kinds         []string       `json:"kinds,omitempty"`
}

// WeeklyChangeAnswer is one change of an AnswerWeeklyChangesRequest. A lift
// names ProgramExerciseID, From, and To; a lighter week names Workouts when it
// is accepted and nothing more when it is skipped.
type WeeklyChangeAnswer struct {
	Kind              string                 `json:"kind"`
	Answer            string                 `json:"answer"`
	ProgramExerciseID uuid.UUID              `json:"program_exercise_id"`
	From              LiftTarget             `json:"from"`
	To                LiftTarget             `json:"to"`
	Workouts          []LighterWorkoutAnswer `json:"workouts,omitempty"`
}

// LighterWeek returns the request's lighter week answer, or nil.
func (r AnswerWeeklyChangesRequest) LighterWeek() *WeeklyChangeAnswer {
	for i := range r.Changes {
		if r.Changes[i].Kind == WeeklyChangeKindLighterWeek {
			return &r.Changes[i]
		}
	}
	return nil
}

// Lifts returns the request's lift answers, in order.
func (r AnswerWeeklyChangesRequest) Lifts() []WeeklyChangeAnswer {
	lifts := make([]WeeklyChangeAnswer, 0, len(r.Changes))
	for _, change := range r.Changes {
		if change.Kind == WeeklyChangeKindLiftTarget {
			lifts = append(lifts, change)
		}
	}
	return lifts
}

// AnswerWeeklyChangesRequest is the body of POST /weekly-changes.
type AnswerWeeklyChangesRequest struct {
	OperationKey string               `json:"operation_key"`
	WeekStart    string               `json:"week_start"`
	Changes      []WeeklyChangeAnswer `json:"changes"`
}

// Validate checks everything that does not depend on the week or on stored
// data.
func (r AnswerWeeklyChangesRequest) Validate() error {
	if r.OperationKey == "" {
		return validationError("operation_key", "operation_key is required")
	}
	if len(r.Changes) == 0 || len(r.Changes) > MaxWeeklyChanges {
		return validationError("changes", fmt.Sprintf("changes must hold 1 to %d items", MaxWeeklyChanges))
	}
	seen := make(map[uuid.UUID]bool, len(r.Changes))
	lighterWeeks := 0
	for i, change := range r.Changes {
		if change.Kind == WeeklyChangeKindLighterWeek {
			if err := change.validateLighterWeek(); err != nil {
				err.Index = &i
				return err
			}
			if lighterWeeks++; lighterWeeks > 1 {
				return &ValidationError{Field: "kind", Message: "a week may be made lighter once per request", Index: &i}
			}
			continue
		}
		if err := change.validate(); err != nil {
			err.Index = &i
			return err
		}
		if seen[change.ProgramExerciseID] {
			return &ValidationError{Field: "program_exercise_id", Message: "an exercise may be answered once per request", Index: &i}
		}
		seen[change.ProgramExerciseID] = true
	}
	return nil
}

func (a WeeklyChangeAnswer) validate() *ValidationError {
	switch {
	case a.Kind != WeeklyChangeKindLiftTarget:
		return &ValidationError{Field: "kind", Message: "kind must be lift_target or lighter_week"}
	case a.Answer != WeeklyChangeAccepted && a.Answer != WeeklyChangeSkipped:
		return &ValidationError{Field: "answer", Message: "answer must be accepted or skipped"}
	case a.ProgramExerciseID == uuid.Nil:
		return &ValidationError{Field: "program_exercise_id", Message: "program_exercise_id is required"}
	case !a.From.valid():
		return &ValidationError{Field: "from", Message: "from needs target_reps 1 to 100 and a target_weight above 0 or null"}
	case !a.To.valid():
		return &ValidationError{Field: "to", Message: "to needs target_reps 1 to 100 and a target_weight above 0 or null"}
	case a.From.Equal(a.To):
		return &ValidationError{Field: "to", Message: "to must differ from from"}
	case a.From.TargetWeight != nil && a.To.TargetWeight == nil:
		return &ValidationError{Field: "to", Message: "a change cannot remove a weight"}
	case a.From.TargetWeight != nil:
		step := math.Abs(*a.To.TargetWeight - *a.From.TargetWeight)
		if step > maxWeeklyWeightStep && step > *a.From.TargetWeight*maxWeeklyWeightRatio {
			return &ValidationError{Field: "to", Message: "a weight may change by at most 25 percent"}
		}
	}
	return nil
}

func (t LiftTarget) valid() bool {
	if t.TargetReps < 1 || t.TargetReps > 100 {
		return false
	}
	return t.TargetWeight == nil || (RoundWeight(*t.TargetWeight) > 0 && *t.TargetWeight <= maxWeeklyWeight)
}

// UndoWeeklyChangeRequest is the body of POST /weekly-changes/{id}/undo.
type UndoWeeklyChangeRequest struct {
	OperationKey     string `json:"operation_key" validate:"required"`
	ExpectedRevision int64  `json:"expected_revision" validate:"required,min=1"`
}

// ProgramLift is a program exercise as a weekly change sees it.
type ProgramLift struct {
	ProgramID        uuid.UUID
	ProgramWorkoutID uuid.UUID
	ExerciseID       uuid.UUID
	CatalogID        *uuid.UUID
	Name             string
	Target           LiftTarget
}

// PlannedLiftSet is one set of a dated workout that came from a program
// exercise, dated the changed week's Monday or later.
type PlannedLiftSet struct {
	SetID      uuid.UUID
	WorkoutID  uuid.UUID
	ExerciseID uuid.UUID
	Date       string
	// Open is true for a planned workout, dated today or later, that has not
	// started. Only such a workout may change.
	Open bool
	// Started is true once the workout has an active or completed session or
	// a logged set.
	Started bool
	Target  LiftTarget
}

// LiftTargetWrites is what applying or undoing weekly changes has to store.
type LiftTargetWrites struct {
	Sets      map[uuid.UUID]LiftTarget
	Exercises map[uuid.UUID]LiftTarget
	// Workouts and Programs are the rows whose revision advances.
	Workouts map[uuid.UUID]bool
	Programs map[uuid.UUID]bool
}

func newLiftTargetWrites() *LiftTargetWrites {
	return &LiftTargetWrites{
		Sets: map[uuid.UUID]LiftTarget{}, Exercises: map[uuid.UUID]LiftTarget{},
		Workouts: map[uuid.UUID]bool{}, Programs: map[uuid.UUID]bool{},
	}
}

func (w *LiftTargetWrites) setTarget(set PlannedLiftSet, target LiftTarget) {
	if set.Target.Equal(target) {
		return
	}
	w.Sets[set.SetID] = target
	w.Workouts[set.WorkoutID] = true
}

func (w *LiftTargetWrites) exerciseTarget(lift ProgramLift, target LiftTarget) {
	if lift.Target.Equal(target) {
		return
	}
	w.Exercises[lift.ExerciseID] = target
	w.Programs[lift.ProgramID] = true
}

// WeeklyChangeConflictError reports a change that no longer fits the program
// or the week (409 WEEKLY_CHANGE_CONFLICT). Nothing was applied.
type WeeklyChangeConflictError struct {
	Message           string
	Reason            string
	ProgramExerciseID *uuid.UUID
	// ScheduledWorkoutID is the workout a lighter week could not change.
	ScheduledWorkoutID *uuid.UUID
}

func (e *WeeklyChangeConflictError) Error() string { return e.Message }

func weeklyConflict(reason, message string, exerciseID uuid.UUID) error {
	return &WeeklyChangeConflictError{Reason: reason, Message: message, ProgramExerciseID: &exerciseID}
}

// PlanLiftTargets decides what accepting a set of changes writes. weekEnd is
// the Sunday of the changed week. The week's open workouts take the new
// target; the program takes the new reps, and the new weight only where it
// names one; workouts of later weeks follow the program unless the athlete
// edited their target. It returns a WeeklyChangeConflictError, and nothing to
// write, when one accepted change no longer fits.
func PlanLiftTargets(answers []WeeklyChangeAnswer, lifts map[uuid.UUID]ProgramLift, sets []PlannedLiftSet, weekEnd string) (*LiftTargetWrites, error) {
	writes := newLiftTargetWrites()
	byExercise := setsByExercise(sets)
	for _, answer := range answers {
		if answer.Answer != WeeklyChangeAccepted {
			continue
		}
		lift := lifts[answer.ProgramExerciseID]
		if !lift.Target.Equal(answer.From) {
			return nil, weeklyConflict(WeeklyChangeReasonTargetChanged, "the program's target changed", lift.ExerciseID)
		}
		inProgram := WeeklyChange{From: answer.From, To: answer.To}.ProgramTarget()
		planned := false
		for _, set := range byExercise[lift.ExerciseID] {
			switch {
			case set.Date <= weekEnd && set.Started:
				return nil, weeklyConflict(WeeklyChangeReasonAlreadyStarted, "a workout with this exercise has already started this week", lift.ExerciseID)
			case !set.Open:
				continue
			case set.Date > weekEnd:
				if set.Target.Equal(answer.From) {
					writes.setTarget(set, inProgram)
				}
			case !set.Target.Equal(answer.From):
				return nil, weeklyConflict(WeeklyChangeReasonTargetChanged, "this week's target changed", lift.ExerciseID)
			default:
				planned = true
				writes.setTarget(set, answer.To)
			}
		}
		if !planned {
			return nil, weeklyConflict(WeeklyChangeReasonNotPlanned, "no workout with this exercise is left this week", lift.ExerciseID)
		}
		writes.exerciseTarget(lift, inProgram)
	}
	return writes, nil
}

// PlanLiftUndo decides what undoing an accepted change writes: the earlier
// target, only where the value is still the one the change wrote.
func PlanLiftUndo(change WeeklyChange, lift ProgramLift, sets []PlannedLiftSet, weekEnd string) (*LiftTargetWrites, error) {
	writes := newLiftTargetWrites()
	inProgram := change.ProgramTarget()
	for _, set := range setsByExercise(sets)[lift.ExerciseID] {
		written := change.To
		if set.Date > weekEnd {
			written = inProgram
		} else if set.Started {
			return nil, weeklyConflict(WeeklyChangeReasonAlreadyStarted, "a workout with this exercise has already started this week", lift.ExerciseID)
		}
		if set.Open && set.Target.Equal(written) {
			writes.setTarget(set, change.From)
		}
	}
	if lift.Target.Equal(inProgram) {
		writes.exerciseTarget(lift, change.From)
	}
	return writes, nil
}

func setsByExercise(sets []PlannedLiftSet) map[uuid.UUID][]PlannedLiftSet {
	grouped := make(map[uuid.UUID][]PlannedLiftSet)
	for _, set := range sets {
		grouped[set.ExerciseID] = append(grouped[set.ExerciseID], set)
	}
	return grouped
}

// MatchWeeklyChanges finds the exercise each change belongs to after a program
// save gave the unit's exercises new ids. A change belongs to an exercise of
// the same unit with the same catalog id, or the same name. Equal reps win, so
// a lift that appears twice in a unit keeps its two changes apart, and no
// exercise takes two. The result maps change id to exercise; a change whose
// exercise is gone is left out.
func MatchWeeklyChanges(changes []WeeklyChange, units []ProgramWorkout) map[uuid.UUID]ProgramExercise {
	byUnit := make(map[uuid.UUID][]ProgramExercise, len(units))
	for i := range units {
		byUnit[units[i].ID] = units[i].Exercises
	}
	matched := make(map[uuid.UUID]ProgramExercise, len(changes))
	used := make(map[string]bool, len(changes))
	for _, sameReps := range []bool{true, false} {
		for _, change := range changes {
			if _, done := matched[change.ID]; done || change.ProgramWorkoutID == nil {
				continue
			}
			for _, exercise := range byUnit[*change.ProgramWorkoutID] {
				key := change.WeekStart + exercise.ID.String()
				if used[key] || !change.names(exercise) {
					continue
				}
				if sameReps && (exercise.TargetReps == nil || *exercise.TargetReps != change.currentReps()) {
					continue
				}
				matched[change.ID], used[key] = exercise, true
				break
			}
		}
	}
	return matched
}

func (c WeeklyChange) names(exercise ProgramExercise) bool {
	if c.CatalogID != nil && exercise.CatalogID != nil {
		return *c.CatalogID == *exercise.CatalogID
	}
	return ExerciseNoteKey(c.ExerciseName) == ExerciseNoteKey(exercise.Name)
}

// currentReps is the rep target the program holds after this answer.
func (c WeeklyChange) currentReps() int {
	if c.Status == WeeklyChangeAccepted {
		return c.To.TargetReps
	}
	return c.From.TargetReps
}
