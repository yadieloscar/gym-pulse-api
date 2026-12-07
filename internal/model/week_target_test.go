package model

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestWeekTargetListMarshalsEmptyArray(t *testing.T) {
	unit := layoutUnit("Push", 1, 1)
	body, err := json.Marshal(unit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"week_targets":[]`) {
		t.Fatalf("a unit without entries must encode week_targets as []: %s", body)
	}

	ride := layoutSport("Long ride", 1, 6)
	ride.WeekTargets = WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}}
	body, err = json.Marshal(ride)
	if err != nil {
		t.Fatal(err)
	}
	want := `"week_targets":[{"week_start":"2026-12-07","target_duration_minutes":75,"recovery":false}]`
	if !strings.Contains(string(body), want) {
		t.Fatalf("got %s, want it to contain %s", body, want)
	}
}

// A request tells "left out" from "cleared": the first keeps a stored unit's
// entries and the second removes them.
func TestWeekTargetListDecodesAbsentNullAndEmpty(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantNil    bool
		wantLen    int
	}{
		{name: "absent", body: `{"name":"Ride"}`, wantNil: true},
		{name: "null", body: `{"name":"Ride","week_targets":null}`, wantNil: true},
		{name: "empty", body: `{"name":"Ride","week_targets":[]}`},
		{name: "one", body: `{"name":"Ride","week_targets":[{"week_start":"2026-12-07","target_duration_minutes":75,"recovery":true}]}`, wantLen: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var unit ProgramWorkout
			if err := json.Unmarshal([]byte(tc.body), &unit); err != nil {
				t.Fatal(err)
			}
			if (unit.WeekTargets == nil) != tc.wantNil || len(unit.WeekTargets) != tc.wantLen {
				t.Fatalf("WeekTargets = %#v, want nil=%v len=%d", unit.WeekTargets, tc.wantNil, tc.wantLen)
			}
		})
	}
}

func TestValidateWeekTargets(t *testing.T) {
	entries := WeekTargetList{
		{WeekStart: "2026-12-14", TargetDurationMinutes: 90},
		{WeekStart: "2026-12-07", TargetDurationMinutes: 75},
		{WeekStart: "2026-12-28", TargetDurationMinutes: 60, Recovery: true},
	}
	if err := ValidateWeekTargets(entries); err != nil {
		t.Fatalf("valid entries: %v", err)
	}
	got := []string{entries[0].WeekStart, entries[1].WeekStart, entries[2].WeekStart}
	if want := []string{"2026-12-07", "2026-12-14", "2026-12-28"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries are returned oldest week first: got %v, want %v", got, want)
	}
	if err := ValidateWeekTargets(nil); err != nil {
		t.Fatalf("no entries: %v", err)
	}

	tooMany := make(WeekTargetList, MaxWeekTargets+1)
	for _, tc := range []struct {
		name    string
		entries WeekTargetList
	}{
		{"not a date", WeekTargetList{{WeekStart: "next week", TargetDurationMinutes: 60}}},
		{"a Tuesday", WeekTargetList{{WeekStart: "2026-12-08", TargetDurationMinutes: 60}}},
		{"a Sunday", WeekTargetList{{WeekStart: "2026-12-13", TargetDurationMinutes: 60}}},
		{"a repeated week", WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 60}, {WeekStart: "2026-12-07", TargetDurationMinutes: 75}}},
		{"zero minutes", WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 0}}},
		{"more than a day", WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 1441}}},
		{"more than 104 weeks", tooMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ve *ValidationError
			if err := ValidateWeekTargets(tc.entries); !errors.As(err, &ve) || ve.Field != "workouts" {
				t.Fatalf("want a workouts validation error, got %v", err)
			}
		})
	}
}

func TestLayoutSessionsUseWeekTargets(t *testing.T) {
	// The ride sits on Saturday and Sunday so both ends of a week are checked.
	ride := layoutSport("Long ride", 1, 6, 7)
	ride.Sport.TargetDurationMinutes = 180
	ride.WeekTargets = WeekTargetList{
		{WeekStart: "2026-12-07", TargetDurationMinutes: 75},
		{WeekStart: "2026-12-14", TargetDurationMinutes: 90},
		{WeekStart: "2026-12-28", TargetDurationMinutes: 60, Recovery: true},
	}
	lift := layoutUnit("Push", 2, 1)
	p := &Program{Workouts: []ProgramWorkout{ride, lift}}

	sessions, err := LayoutSessions(p, "2026-12-07", "2027-01-03")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, session := range sessions {
		if session.Sport != nil {
			got[session.Date] = session.Sport.TargetDurationMinutes
		}
	}
	want := map[string]int{
		"2026-12-12": 75, "2026-12-13": 75, // week of 7 Dec
		"2026-12-19": 90, "2026-12-20": 90, // week of 14 Dec
		"2026-12-26": 180, "2026-12-27": 180, // no entry: the base target
		"2027-01-02": 60, "2027-01-03": 60, // recovery week
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("planned minutes by date = %v, want %v", got, want)
	}
	// The unit's own target is the base and is not changed by a layout.
	if p.Workouts[0].Sport.TargetDurationMinutes != 180 {
		t.Fatalf("layout changed the unit's base target to %d", p.Workouts[0].Sport.TargetDurationMinutes)
	}
}

func TestLayoutSessionsSnapshotIntensity(t *testing.T) {
	easy := IntensityEasy
	spin := layoutSport("Easy spin", 1, 2)
	spin.Sport.Intensity = &easy
	game := layoutSport("Volleyball", 2, 3)
	sessions, err := LayoutSessions(&Program{Workouts: []ProgramWorkout{spin, game}}, "2026-12-08", "2026-12-09")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("got %d sessions, want 2", len(sessions))
	}
	if sessions[0].Sport.Intensity == nil || *sessions[0].Sport.Intensity != IntensityEasy {
		t.Fatalf("the easy unit's session must snapshot its intensity: %+v", sessions[0].Sport)
	}
	if sessions[0].Sport.Intensity == spin.Sport.Intensity {
		t.Fatal("the session must hold its own copy of the intensity")
	}
	if sessions[1].Sport.Intensity != nil {
		t.Fatalf("a unit without intensity must not gain one: %+v", sessions[1].Sport)
	}
	body, err := json.Marshal(sessions[1])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "intensity") || strings.Contains(string(body), "week_targets") {
		t.Fatalf("a session carries no unset intensity and no week entries: %s", body)
	}
}

func TestDiffUnitsSeesWeekTargetsAndIntensity(t *testing.T) {
	easy := IntensityEasy
	ride := layoutSport("Long ride", 1, 6)
	ride.WeekTargets = WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}}
	spin := layoutSport("Easy spin", 2, 2)
	game := layoutSport("Volleyball", 3, 3)
	before := []ProgramWorkout{ride, spin, game}

	longerRide := ride
	longerRide.WeekTargets = WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 90}}
	easySpin := spin
	target := *spin.Sport
	target.Intensity = &easy
	easySpin.Sport = &target
	sameGame := game
	sameGame.WeekTargets = WeekTargetList{}

	diff := DiffUnits(before, []ProgramWorkout{longerRide, easySpin, sameGame})
	if !reflect.DeepEqual(diff.Resnapshot, []int{0, 1}) {
		t.Fatalf("Resnapshot = %v, want [0 1]", diff.Resnapshot)
	}
	if len(diff.Added)+len(diff.Removed)+len(diff.Replaced) != 0 {
		t.Fatalf("only content changed: %+v", diff)
	}

	recovery := ride
	recovery.WeekTargets = WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75, Recovery: true}}
	if diff := DiffUnits([]ProgramWorkout{ride}, []ProgramWorkout{recovery}); !reflect.DeepEqual(diff.Resnapshot, []int{0}) {
		t.Fatalf("a changed recovery mark is a content change: %+v", diff)
	}
}
