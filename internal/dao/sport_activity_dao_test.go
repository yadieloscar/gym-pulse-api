package dao

import (
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func TestSportActivityDAOCreateKeepsAtomicWriteOrder(t *testing.T) {
	body, err := os.ReadFile("sport_activity_dao.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	create := strings.Index(source, "func (r *sportActivityDAO) Create(")
	guard := strings.Index(source[create:], "if !isUncreditedActivity(activity) {")
	credit := strings.Index(source[create:], "creditSportParticipation(ctx, tx, userID, activity.Date, timezone)")
	if create < 0 || guard < 0 || credit < 0 || guard > credit {
		t.Fatal("create must skip participation for a sauna and for an unlinked Apple Health import")
	}
}

func TestIsUncreditedActivity(t *testing.T) {
	linked := uuid.New()
	tests := []struct {
		name     string
		activity model.SportActivity
		want     bool
	}{
		{name: "timed sauna", activity: model.SportActivity{SportID: "other", SportName: "Sauna", Source: model.ActivitySourceManual}, want: true},
		{name: "case and spaces", activity: model.SportActivity{SportID: "other", SportName: " sauna ", Source: model.ActivitySourceManual}, want: true},
		{name: "other activity", activity: model.SportActivity{SportID: "other", SportName: "Rowing", Source: model.ActivitySourceManual}},
		{name: "another sport named sauna", activity: model.SportActivity{SportID: "cycling", SportName: "Sauna", Source: model.ActivitySourceManual}},
		{name: "sauna on a planned session", activity: model.SportActivity{SportID: "other", SportName: "Sauna", Source: model.ActivitySourceManual, ScheduledWorkoutID: &linked}},
		{name: "imported walk", activity: model.SportActivity{SportID: "walking", SportName: "Walking", Source: model.ActivitySourceAppleHealth}, want: true},
		{name: "imported ride", activity: model.SportActivity{SportID: "cycling", SportName: "Cycling", Source: model.ActivitySourceAppleHealth}, want: true},
		{name: "imported ride on a planned session", activity: model.SportActivity{SportID: "cycling", SportName: "Cycling", Source: model.ActivitySourceAppleHealth, ScheduledWorkoutID: &linked}},
		{name: "ride typed in GymPulse", activity: model.SportActivity{SportID: "cycling", SportName: "Cycling", Source: model.ActivitySourceManual}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isUncreditedActivity(&test.activity); got != test.want {
				t.Errorf("isUncreditedActivity(%+v) = %v, want %v", test.activity, got, test.want)
			}
		})
	}
}
