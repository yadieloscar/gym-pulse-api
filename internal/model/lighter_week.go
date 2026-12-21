package model

import (
	"fmt"
	"sort"

	"github.com/google/uuid"
)

// WeeklyChangeKindLighterWeek is fewer sets in the week's unstarted program
// workouts, at the same weights (contract 1.29.0). The app proposes it; the
// API holds no rule for when, and none for how many sets.
const WeeklyChangeKindLighterWeek = "lighter_week"

// WeeklyChangeKinds are the kinds this server accepts, oldest first. A client
// reads them from GET /weekly-changes to learn what it may send.
var WeeklyChangeKinds = []string{WeeklyChangeKindLiftTarget, WeeklyChangeKindLighterWeek}

const (
	// MaxLighterWorkouts is how many workouts one lighter week may name.
	MaxLighterWorkouts = 14
	// MaxLighterExercises is how many exercises of one workout it may name.
	MaxLighterExercises = 40
)

// LighterExerciseAnswer is one exercise of a workout in a lighter week
// request: its place in the workout, the sets the app read, and the sets it
// keeps.
type LighterExerciseAnswer struct {
	ExerciseOrder int `json:"exercise_order"`
	Sets          int `json:"sets"`
	Keep          int `json:"keep"`
}

// LighterWorkoutAnswer is one workout of a lighter week request.
type LighterWorkoutAnswer struct {
	ScheduledWorkoutID uuid.UUID               `json:"scheduled_workout_id"`
	ExpectedRevision   int64                   `json:"expected_revision"`
	Exercises          []LighterExerciseAnswer `json:"exercises"`
}

// LighterExercise is one exercise a lighter week changed, as stored and read.
type LighterExercise struct {
	ExerciseOrder int    `json:"exercise_order"`
	ExerciseName  string `json:"exercise_name"`
	Sets          int    `json:"sets"`
	Keep          int    `json:"keep"`
}

// LighterWorkout is one workout a lighter week changed, as stored and read.
type LighterWorkout struct {
	ScheduledWorkoutID uuid.UUID         `json:"scheduled_workout_id"`
	Date               string            `json:"date"`
	Exercises          []LighterExercise `json:"exercises"`
}

// validateLighterWeek checks one lighter week answer without stored data.
func (a WeeklyChangeAnswer) validateLighterWeek() *ValidationError {
	switch {
	case a.Answer != WeeklyChangeAccepted && a.Answer != WeeklyChangeSkipped:
		return &ValidationError{Field: "answer", Message: "answer must be accepted or skipped"}
	case a.ProgramExerciseID != uuid.Nil:
		return &ValidationError{Field: "program_exercise_id", Message: "a lighter week names no exercise of the program"}
	case a.Answer == WeeklyChangeSkipped && len(a.Workouts) > 0:
		return &ValidationError{Field: "workouts", Message: "a skipped lighter week names no workout"}
	case a.Answer == WeeklyChangeSkipped:
		return nil
	case len(a.Workouts) == 0 || len(a.Workouts) > MaxLighterWorkouts:
		return &ValidationError{Field: "workouts", Message: fmt.Sprintf("workouts must hold 1 to %d items", MaxLighterWorkouts)}
	}
	total, removed := 0, 0
	workouts := make(map[uuid.UUID]bool, len(a.Workouts))
	for _, workout := range a.Workouts {
		switch {
		case workout.ScheduledWorkoutID == uuid.Nil:
			return &ValidationError{Field: "scheduled_workout_id", Message: "scheduled_workout_id is required"}
		case workouts[workout.ScheduledWorkoutID]:
			return &ValidationError{Field: "scheduled_workout_id", Message: "a workout may be named once"}
		case workout.ExpectedRevision < 1:
			return &ValidationError{Field: "expected_revision", Message: "expected_revision is required"}
		case len(workout.Exercises) == 0 || len(workout.Exercises) > MaxLighterExercises:
			return &ValidationError{Field: "exercises", Message: fmt.Sprintf("exercises must hold 1 to %d items", MaxLighterExercises)}
		}
		workouts[workout.ScheduledWorkoutID] = true
		orders := make(map[int]bool, len(workout.Exercises))
		for _, exercise := range workout.Exercises {
			switch {
			case exercise.ExerciseOrder < 1 || orders[exercise.ExerciseOrder]:
				return &ValidationError{Field: "exercise_order", Message: "exercise_order must be above 0 and named once per workout"}
			case exercise.Sets < 2 || exercise.Sets > MaxProgramTargetSets:
				return &ValidationError{Field: "sets", Message: fmt.Sprintf("sets must be 2 to %d", MaxProgramTargetSets)}
			case exercise.Keep < 1 || exercise.Keep >= exercise.Sets:
				return &ValidationError{Field: "keep", Message: "keep must be at least 1 and below sets"}
			}
			orders[exercise.ExerciseOrder] = true
			total += exercise.Sets
			removed += exercise.Sets - exercise.Keep
		}
	}
	// A guard against a broken client, not a training rule.
	if removed > (total+1)/2 {
		return &ValidationError{Field: "keep", Message: "a lighter week may remove at most half of the sets it names"}
	}
	return nil
}

// LighterSet is one planned set of a workout a lighter week names.
type LighterSet struct {
	ID            uuid.UUID
	ExerciseOrder int
	SetIndex      int
	ExerciseName  string
	SupersetGroup *int
}

// LighterWorkoutState is a dated workout as a lighter week sees it.
type LighterWorkoutState struct {
	ID       uuid.UUID
	Date     string
	Revision int64
	// FromProgram is true for a workout the program laid out.
	FromProgram bool
	// Open is true for a planned workout, dated today or later, that has not
	// started. Only such a workout may change.
	Open bool
	// Started is true once the workout has an active or completed session or
	// a logged set.
	Started bool
	// Sets are ordered by exercise and set index.
	Sets []LighterSet
}

// LighterWeekWrites is what accepting a lighter week has to store.
type LighterWeekWrites struct {
	// RemoveSets are the planned sets to delete.
	RemoveSets []uuid.UUID
	// Workouts is the answer as stored, in date order. Its workouts are the
	// rows whose revision advances.
	Workouts []LighterWorkout
}

func lighterConflict(reason, message string, workoutID uuid.UUID) error {
	return &WeeklyChangeConflictError{Reason: reason, Message: message, ScheduledWorkoutID: &workoutID}
}

// PlanLighterWeek decides what accepting a lighter week writes: the last sets
// of each named exercise, down to the number kept. weekStart and weekEnd are
// the Monday and Sunday of the week. A workout missing from loaded is not the
// athlete's and answers NotFoundError; a workout that no longer fits answers a
// WeeklyChangeConflictError. Either way there is nothing to write.
func PlanLighterWeek(answers []LighterWorkoutAnswer, loaded map[uuid.UUID]LighterWorkoutState, weekStart, weekEnd string) (*LighterWeekWrites, error) {
	writes := &LighterWeekWrites{}
	for _, answer := range answers {
		workout, ok := loaded[answer.ScheduledWorkoutID]
		if !ok {
			return nil, &NotFoundError{Message: "scheduled workout not found"}
		}
		switch {
		case !workout.FromProgram || workout.Date < weekStart || workout.Date > weekEnd:
			return nil, lighterConflict(WeeklyChangeReasonNotPlanned, "the workout is not a program workout of this week", workout.ID)
		case workout.Started:
			return nil, lighterConflict(WeeklyChangeReasonAlreadyStarted, "the workout has already started", workout.ID)
		case !workout.Open:
			return nil, lighterConflict(WeeklyChangeReasonNotPlanned, "the workout is no longer planned", workout.ID)
		case workout.Revision != answer.ExpectedRevision:
			return nil, lighterConflict(WeeklyChangeReasonTargetChanged, "the workout changed", workout.ID)
		}
		byOrder := map[int][]LighterSet{}
		for _, set := range workout.Sets {
			byOrder[set.ExerciseOrder] = append(byOrder[set.ExerciseOrder], set)
		}
		stored := LighterWorkout{ScheduledWorkoutID: workout.ID, Date: workout.Date, Exercises: make([]LighterExercise, 0, len(answer.Exercises))}
		keptByGroup := map[int]int{}
		for _, exercise := range answer.Exercises {
			sets := byOrder[exercise.ExerciseOrder]
			if len(sets) != exercise.Sets {
				return nil, lighterConflict(WeeklyChangeReasonTargetChanged, "the workout's sets changed", workout.ID)
			}
			if group := sets[0].SupersetGroup; group != nil {
				if kept, seen := keptByGroup[*group]; seen && kept != exercise.Keep {
					return nil, &ValidationError{Field: "keep", Message: "every exercise of one group must keep the same number of sets"}
				}
				keptByGroup[*group] = exercise.Keep
			}
			for _, set := range sets[exercise.Keep:] {
				writes.RemoveSets = append(writes.RemoveSets, set.ID)
			}
			stored.Exercises = append(stored.Exercises, LighterExercise{ExerciseOrder: exercise.ExerciseOrder, ExerciseName: sets[0].ExerciseName, Sets: exercise.Sets, Keep: exercise.Keep})
		}
		// A group is cut by its rounds, so no exercise of it may be left out.
		for _, set := range workout.Sets {
			if set.SupersetGroup == nil {
				continue
			}
			if _, named := keptByGroup[*set.SupersetGroup]; named && !lighterNames(answer.Exercises, set.ExerciseOrder) {
				return nil, &ValidationError{Field: "exercises", Message: "every exercise of one group must be named"}
			}
		}
		sort.Slice(stored.Exercises, func(i, j int) bool { return stored.Exercises[i].ExerciseOrder < stored.Exercises[j].ExerciseOrder })
		writes.Workouts = append(writes.Workouts, stored)
	}
	sort.SliceStable(writes.Workouts, func(i, j int) bool { return writes.Workouts[i].Date < writes.Workouts[j].Date })
	return writes, nil
}

func lighterNames(exercises []LighterExerciseAnswer, order int) bool {
	for _, exercise := range exercises {
		if exercise.ExerciseOrder == order {
			return true
		}
	}
	return false
}
