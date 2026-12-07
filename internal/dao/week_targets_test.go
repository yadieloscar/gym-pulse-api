package dao

import (
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func TestKeepStoredWeekTargets(t *testing.T) {
	sport := func(id uuid.UUID, entries model.WeekTargetList) model.ProgramWorkout {
		return model.ProgramWorkout{
			ID: id, Kind: model.UnitKindSport, Name: "Long ride", WeekTargets: entries,
			Sport: &model.SportTarget{SportID: "cycling", SportName: "Cycling", TargetDurationMinutes: 180},
		}
	}
	stored := model.WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}, {WeekStart: "2026-12-28", TargetDurationMinutes: 60, Recovery: true}}
	rideID, spinID, liftID := uuid.New(), uuid.New(), uuid.New()
	before := []model.ProgramWorkout{
		sport(rideID, stored),
		sport(spinID, stored),
		sport(liftID, stored),
	}

	omitted := sport(rideID, nil)
	cleared := sport(spinID, model.WeekTargetList{})
	// A unit saved as an exercise workout arrives with an empty list from the
	// service, never nil; a nil here is a kind change the service did not see.
	becameLift := model.ProgramWorkout{ID: liftID, Kind: model.UnitKindExercises, Name: "Push"}
	added := sport(uuid.Nil, nil)
	edited := sport(uuid.New(), model.WeekTargetList{{WeekStart: "2027-01-04", TargetDurationMinutes: 105}})
	saved := []model.ProgramWorkout{omitted, cleared, becameLift, added, edited}

	keepStoredWeekTargets(before, saved)

	if !reflect.DeepEqual(saved[0].WeekTargets, stored) {
		t.Errorf("an omitted key keeps the stored entries: %v", saved[0].WeekTargets)
	}
	if len(saved[1].WeekTargets) != 0 || saved[1].WeekTargets == nil {
		t.Errorf("an empty list clears the entries: %#v", saved[1].WeekTargets)
	}
	if len(saved[2].WeekTargets) != 0 || saved[2].WeekTargets == nil {
		t.Errorf("an exercise workout keeps no entries: %#v", saved[2].WeekTargets)
	}
	if len(saved[3].WeekTargets) != 0 || saved[3].WeekTargets == nil {
		t.Errorf("a new unit starts without entries: %#v", saved[3].WeekTargets)
	}
	if len(saved[4].WeekTargets) != 1 || saved[4].WeekTargets[0].TargetDurationMinutes != 105 {
		t.Errorf("entries the request carried are kept as sent: %v", saved[4].WeekTargets)
	}
	// The kept entries are a copy: editing the saved unit leaves the stored one alone.
	saved[0].WeekTargets[0].TargetDurationMinutes = 1
	if before[0].WeekTargets[0].TargetDurationMinutes != 75 {
		t.Error("kept entries must not alias the stored unit")
	}
	// An omitted key therefore does not look like a change.
	saved[0].WeekTargets[0].TargetDurationMinutes = 75
	if diff := model.DiffUnits(before[:1], saved[:1]); len(diff.Resnapshot) != 0 {
		t.Errorf("a save that left the key out must not re-snapshot: %+v", diff)
	}
}

func TestWeekTargetColumnRoundTrip(t *testing.T) {
	if column, err := weekTargetColumn(nil); err != nil || column != nil {
		t.Fatalf("no entries store NULL: %s, %v", column, err)
	}
	if column, err := weekTargetColumn(model.WeekTargetList{}); err != nil || column != nil {
		t.Fatalf("an empty list stores NULL: %s, %v", column, err)
	}
	entries := model.WeekTargetList{{WeekStart: "2026-12-07", TargetDurationMinutes: 75}, {WeekStart: "2026-12-28", TargetDurationMinutes: 60, Recovery: true}}
	column, err := weekTargetColumn(entries)
	if err != nil {
		t.Fatal(err)
	}
	got, err := weekTargetList(column)
	if err != nil || !reflect.DeepEqual(got, entries) {
		t.Fatalf("round trip = %v, %v; want %v", got, err, entries)
	}
	empty, err := weekTargetList(nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("a NULL column reads as an empty list: %#v, %v", empty, err)
	}
	if _, err := weekTargetList([]byte(`{"not":"a list"}`)); err == nil {
		t.Fatal("a column that is not a list must be an error")
	}
}
