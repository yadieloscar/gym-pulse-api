package model

import (
	"fmt"
	"sort"
)

// A superset group joins exercises of one workout that the athlete does in
// alternation (contract 1.25.0). Exercises that share a group number and sit
// next to each other are one group; nil means not grouped.
const (
	// MaxSupersetGroup is the largest group number a workout may use.
	MaxSupersetGroup = 20
	// MaxSupersetMembers is the most exercises one group may hold.
	MaxSupersetMembers = 6
)

// NormalizeSupersetGroups checks the group numbers of a workout's exercises,
// given in workout order, and clears a group that has only one member. The
// members of a group must be next to each other.
func NormalizeSupersetGroups(groups []*int, field string) error {
	closed := map[int]bool{}
	start := 0
	for index := 0; index <= len(groups); index++ {
		if index < len(groups) && groups[index] != nil {
			if *groups[index] < 1 || *groups[index] > MaxSupersetGroup {
				return validationError(field, fmt.Sprintf("superset_group must be between 1 and %d", MaxSupersetGroup))
			}
		}
		if index < len(groups) && index > start && sameGroup(groups[start], groups[index]) {
			continue
		}
		if index > start && groups[start] != nil {
			number := *groups[start]
			if closed[number] {
				return validationError(field, "exercises in a superset must be next to each other")
			}
			closed[number] = true
			switch members := index - start; {
			case members > MaxSupersetMembers:
				return validationError(field, fmt.Sprintf("a superset has at most %d exercises", MaxSupersetMembers))
			case members == 1:
				groups[start] = nil
			}
		}
		start = index
	}
	return nil
}

func sameGroup(a, b *int) bool {
	return a != nil && b != nil && *a == *b
}

// NormalizeProgramSupersets applies NormalizeSupersetGroups to a program
// workout's exercises in exercise order.
func NormalizeProgramSupersets(exercises []ProgramExercise) error {
	ordered := make([]*ProgramExercise, len(exercises))
	for index := range exercises {
		ordered[index] = &exercises[index]
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ExerciseOrder < ordered[j].ExerciseOrder })
	groups := make([]*int, len(ordered))
	for index, exercise := range ordered {
		groups[index] = exercise.SupersetGroup
	}
	if err := NormalizeSupersetGroups(groups, "workouts"); err != nil {
		return err
	}
	for index, exercise := range ordered {
		exercise.SupersetGroup = groups[index]
	}
	return nil
}

// NormalizeScheduledSupersets applies NormalizeSupersetGroups to a dated
// workout's sets. Every set of one exercise must carry the same group.
func NormalizeScheduledSupersets(sets []ScheduledSet) error {
	orders := []int{}
	byOrder := map[int]*int{}
	for index := range sets {
		set := &sets[index]
		group, seen := byOrder[set.ExerciseOrder]
		if !seen {
			orders = append(orders, set.ExerciseOrder)
			byOrder[set.ExerciseOrder] = set.SupersetGroup
			continue
		}
		if !equalPtr(group, set.SupersetGroup) {
			return validationError("required_sets", "every set of an exercise must carry the same superset_group")
		}
	}
	sort.Ints(orders)
	groups := make([]*int, len(orders))
	for index, order := range orders {
		groups[index] = byOrder[order]
	}
	if err := NormalizeSupersetGroups(groups, "required_sets"); err != nil {
		return err
	}
	for index, order := range orders {
		byOrder[order] = groups[index]
	}
	for index := range sets {
		sets[index].SupersetGroup = byOrder[sets[index].ExerciseOrder]
	}
	return nil
}
