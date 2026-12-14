package model

import (
	"errors"
	"testing"
)

func groupList(values ...int) []*int {
	groups := make([]*int, len(values))
	for index, value := range values {
		if value != 0 {
			v := value
			groups[index] = &v
		}
	}
	return groups
}

func groupValues(groups []*int) []int {
	values := make([]int, len(groups))
	for index, group := range groups {
		if group != nil {
			values[index] = *group
		}
	}
	return values
}

func TestNormalizeSupersetGroups(t *testing.T) {
	tests := []struct {
		name    string
		in      []int
		want    []int
		wantErr bool
	}{
		{name: "no groups", in: []int{0, 0, 0}, want: []int{0, 0, 0}},
		{name: "empty", in: []int{}, want: []int{}},
		{name: "pair", in: []int{1, 1, 0}, want: []int{1, 1, 0}},
		{name: "two groups", in: []int{2, 2, 0, 5, 5, 5}, want: []int{2, 2, 0, 5, 5, 5}},
		{name: "touching groups", in: []int{1, 1, 2, 2}, want: []int{1, 1, 2, 2}},
		{name: "group of one is cleared", in: []int{0, 3, 0}, want: []int{0, 0, 0}},
		{name: "trailing group of one is cleared", in: []int{1, 1, 4}, want: []int{1, 1, 0}},
		{name: "six members", in: []int{1, 1, 1, 1, 1, 1}, want: []int{1, 1, 1, 1, 1, 1}},
		{name: "seven members", in: []int{1, 1, 1, 1, 1, 1, 1}, wantErr: true},
		{name: "members apart", in: []int{1, 1, 0, 1, 1}, wantErr: true},
		{name: "single apart from its group", in: []int{1, 1, 0, 1}, wantErr: true},
		{name: "below range", in: []int{-1, -1}, wantErr: true},
		{name: "above range", in: []int{21, 21}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			groups := groupList(test.in...)
			err := NormalizeSupersetGroups(groups, "exercises")
			if test.wantErr {
				var validation *ValidationError
				if !errors.As(err, &validation) || validation.Field != "exercises" {
					t.Fatalf("NormalizeSupersetGroups(%v) error = %v, want a validation error on exercises", test.in, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeSupersetGroups(%v) error = %v", test.in, err)
			}
			got := groupValues(groups)
			for index := range test.want {
				if got[index] != test.want[index] {
					t.Fatalf("NormalizeSupersetGroups(%v) = %v, want %v", test.in, got, test.want)
				}
			}
		})
	}
}

func TestNormalizeProgramSupersetsUsesExerciseOrder(t *testing.T) {
	one := 1
	exercises := []ProgramExercise{
		{Name: "Row", ExerciseOrder: 3, SupersetGroup: &one},
		{Name: "Bench", ExerciseOrder: 2, SupersetGroup: &one},
		{Name: "Squat", ExerciseOrder: 1, SupersetGroup: &one},
		{Name: "Curl", ExerciseOrder: 4},
	}
	if err := NormalizeProgramSupersets(exercises); err != nil {
		t.Fatalf("NormalizeProgramSupersets() error = %v", err)
	}
	for _, exercise := range exercises[:3] {
		if exercise.SupersetGroup == nil || *exercise.SupersetGroup != 1 {
			t.Errorf("%s group = %v, want 1", exercise.Name, exercise.SupersetGroup)
		}
	}
	exercises[1].ExerciseOrder = 5
	if err := NormalizeProgramSupersets(exercises); err == nil {
		t.Error("NormalizeProgramSupersets() with a member moved away = nil, want an error")
	}
}

func TestNormalizeScheduledSupersets(t *testing.T) {
	one, two := 1, 2
	sets := []ScheduledSet{
		{ExerciseName: "Bench", ExerciseOrder: 1, SetIndex: 1, SupersetGroup: &one},
		{ExerciseName: "Bench", ExerciseOrder: 1, SetIndex: 2, SupersetGroup: &one},
		{ExerciseName: "Row", ExerciseOrder: 2, SetIndex: 1, SupersetGroup: &one},
		{ExerciseName: "Curl", ExerciseOrder: 3, SetIndex: 1, SupersetGroup: &two},
	}
	if err := NormalizeScheduledSupersets(sets); err != nil {
		t.Fatalf("NormalizeScheduledSupersets() error = %v", err)
	}
	if sets[0].SupersetGroup == nil || sets[2].SupersetGroup == nil {
		t.Error("the pair lost its group")
	}
	if sets[3].SupersetGroup != nil {
		t.Errorf("a group of one = %v, want nil", *sets[3].SupersetGroup)
	}

	sets[1].SupersetGroup = nil
	var validation *ValidationError
	if err := NormalizeScheduledSupersets(sets); !errors.As(err, &validation) {
		t.Errorf("sets of one exercise with different groups: error = %v, want a validation error", err)
	}
}

func TestSnapshotScheduledSetsCarriesSupersetGroup(t *testing.T) {
	one := 1
	sets := SnapshotScheduledSets([]ProgramExercise{
		{Name: "Bench", Category: "chest", Modality: "strength", ExerciseOrder: 1, TargetSets: 2, SupersetGroup: &one},
		{Name: "Curl", Category: "arms", Modality: "strength", ExerciseOrder: 2, TargetSets: 1},
	})
	if len(sets) != 3 {
		t.Fatalf("SnapshotScheduledSets() gave %d sets, want 3", len(sets))
	}
	if sets[0].SupersetGroup == nil || *sets[0].SupersetGroup != 1 || sets[1].SupersetGroup == nil {
		t.Error("the grouped exercise's sets do not carry its group")
	}
	if sets[2].SupersetGroup != nil {
		t.Error("an ungrouped exercise's set carries a group")
	}
}

func TestSameUnitContentComparesSupersetGroup(t *testing.T) {
	one := 1
	unit := func(group *int) *ProgramWorkout {
		return &ProgramWorkout{Name: "Push", SequencePosition: 1, Exercises: []ProgramExercise{
			{Name: "Bench", Category: "chest", Modality: "strength", ExerciseOrder: 1, TargetSets: 3, SupersetGroup: group},
		}}
	}
	if !sameUnitContent(unit(&one), unit(&one)) {
		t.Error("units with the same group differ")
	}
	if sameUnitContent(unit(nil), unit(&one)) {
		t.Error("units with different groups are the same")
	}
}
