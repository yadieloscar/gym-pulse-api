//go:build integration

package dao

import (
	"os"
	"testing"
	"time"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func importedActivity(date, sportID, sportName, externalID string) *model.SportActivity {
	return &model.SportActivity{Date: date, SportID: sportID, SportName: sportName, DurationMinutes: 40, Source: model.ActivitySourceAppleHealth, ExternalID: &externalID}
}

// TestHealthImportEarnsNoTrainingDay holds a workout imported from Apple
// Health that is tied to no planned session to a record on the day: no
// participation, no weekly count, no performed date. The same sport typed in
// GymPulse still counts.
func TestHealthImportEarnsNoTrainingDay(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	stats := &statsDAO{pool: f.pool}

	if _, _, err := activities.Create(f.ctx, f.userID, importedActivity("2026-06-01", "walking", "Walking", "hk-walk"), "UTC", "walk", "hash-walk"); err != nil {
		t.Fatal(err)
	}
	typed := &model.SportActivity{Date: "2026-06-02", SportID: "walking", SportName: "Walking", DurationMinutes: 40, Source: model.ActivitySourceManual}
	if _, _, err := activities.Create(f.ctx, f.userID, typed, "UTC", "typed-walk", "hash-typed-walk"); err != nil {
		t.Fatal(err)
	}

	if _, _, found := f.participation(t, "2026-06-01"); found {
		t.Error("an unlinked Apple Health import must write no participation")
	}
	if _, participated, found := f.participation(t, "2026-06-02"); !found || !participated {
		t.Errorf("an activity typed in GymPulse must still be credited: found=%v participated=%v", found, participated)
	}

	monday := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	sunday := monday.AddDate(0, 0, 6)
	count, err := stats.GetWeeklyCount(f.ctx, f.userID, monday, sunday)
	if err != nil {
		t.Fatal(err)
	}
	dates, err := stats.PerformedDates(f.ctx, f.userID, monday, sunday)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(dates) != 1 || dates[0].Format("2006-01-02") != "2026-06-02" {
		t.Fatalf("weekly count = %d, performed dates = %v, want only June 2", count, dates)
	}
}

// TestHealthImportCountsOnceTiedToAPlannedSession covers the three ways an
// import meets a planned sport session: matched on import, tied by hand
// later, and untied again.
func TestHealthImportCountsOnceTiedToAPlannedSession(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)

	// Matched on import: same sport and date as an open planned session.
	f.sportSession(t, "2026-10-31", 2, "cycling", "Cycling")
	matched, _, err := activities.Create(f.ctx, f.userID, importedActivity("2026-10-31", "cycling", "Cycling", "hk-ride-1"), "UTC", "ride-1", "hash-ride-1")
	if err != nil {
		t.Fatal(err)
	}
	if matched.ScheduledWorkoutID == nil {
		t.Fatal("an import on the day of a planned session of its sport must be tied to it")
	}
	if _, participated, found := f.participation(t, "2026-10-31"); !found || !participated {
		t.Errorf("an import tied to a planned session must be credited: found=%v participated=%v", found, participated)
	}

	// Tied by hand: the ride was on another day than the planned session.
	planned := f.sportSession(t, "2026-11-03", 2, "cycling", "Cycling")
	loose, _, err := activities.Create(f.ctx, f.userID, importedActivity("2026-11-02", "cycling", "Cycling", "hk-ride-2"), "UTC", "ride-2", "hash-ride-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, found := f.participation(t, "2026-11-02"); found {
		t.Fatal("the unlinked import must not be credited before it is tied")
	}
	linked, _, err := activities.Link(f.ctx, f.userID, loose.ID, model.LinkSportActivityRequest{ScheduledWorkoutID: planned.ID, ExpectedRevision: planned.Revision, OperationKey: "tie-1"}, "h-tie-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, participated, found := f.participation(t, "2026-11-02"); !found || !participated {
		t.Errorf("tying an import to a planned session must credit its date: found=%v participated=%v", found, participated)
	}

	// Untied again: nothing else is on its date, so the credit goes.
	if _, _, err := activities.Unlink(f.ctx, f.userID, loose.ID, model.UnlinkSportActivityRequest{ExpectedRevision: linked.ScheduledWorkout.Revision, OperationKey: "untie-1"}, "2026-11-10", "UTC", "h-untie-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, found := f.participation(t, "2026-11-02"); found {
		t.Error("untying an import must remove the credit it earned while tied")
	}
}

// TestUntyingAnImportKeepsCreditEarnedByOtherTraining leaves a day credited
// when a workout logged in GymPulse is on it too.
func TestUntyingAnImportKeepsCreditEarnedByOtherTraining(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	planned := f.sportSession(t, "2026-11-03", 2, "cycling", "Cycling")
	loose, _, err := activities.Create(f.ctx, f.userID, importedActivity("2026-11-02", "cycling", "Cycling", "hk-ride-3"), "UTC", "ride-3", "hash-ride-3")
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO workout_sessions (user_id, date, name, status) VALUES ($1,'2026-11-02','session','completed')`, f.userID)
	linked, _, err := activities.Link(f.ctx, f.userID, loose.ID, model.LinkSportActivityRequest{ScheduledWorkoutID: planned.ID, ExpectedRevision: planned.Revision, OperationKey: "tie-2"}, "h-tie-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := activities.Unlink(f.ctx, f.userID, loose.ID, model.UnlinkSportActivityRequest{ExpectedRevision: linked.ScheduledWorkout.Revision, OperationKey: "untie-2"}, "2026-11-10", "UTC", "h-untie-2"); err != nil {
		t.Fatal(err)
	}
	if _, participated, found := f.participation(t, "2026-11-02"); !found || !participated {
		t.Errorf("a day with a GymPulse workout must stay credited: found=%v participated=%v", found, participated)
	}
}

// TestHealthImportBackfillRemovesOnlyImportOnlyCredit runs migration 059 on
// days the old rule credited and checks that only a day with nothing but
// unlinked imports (or saunas) changes.
func TestHealthImportBackfillRemovesOnlyImportOnlyCredit(t *testing.T) {
	f := newReleaseFixture(t)
	sql, err := os.ReadFile("../../migrations/059_health_import_not_training_day.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	credit := func(date string, opportunity bool) {
		t.Helper()
		f.exec(t, `INSERT INTO day_participation (user_id, date, scheduled_opportunity, participated, finalized_at, timezone, local_date)
			VALUES ($1,$2,$3,true,now(),'UTC',$2)`, f.userID, date, opportunity)
	}
	activity := func(date, sportID, name, source string) {
		t.Helper()
		f.exec(t, `INSERT INTO sport_activities (id, user_id, date, sport_id, sport_name, duration_minutes, source, external_id)
			VALUES (gen_random_uuid(),$1,$2,$3,$4,30,$5, CASE WHEN $5='apple_health' THEN gen_random_uuid()::text END)`, f.userID, date, sportID, name, source)
	}
	credit("2026-06-15", false) // imported walk only
	activity("2026-06-15", "walking", "Walking", "apple_health")
	credit("2026-06-16", true) // imported walk on a scheduled day with nothing else
	activity("2026-06-16", "walking", "Walking", "apple_health")
	credit("2026-06-17", false) // imported walk and a workout
	activity("2026-06-17", "walking", "Walking", "apple_health")
	f.exec(t, `INSERT INTO workout_sessions (user_id, date, name, status) VALUES ($1,'2026-06-17','session','completed')`, f.userID)
	credit("2026-06-18", false) // imported walk and a sport typed in GymPulse
	activity("2026-06-18", "walking", "Walking", "apple_health")
	activity("2026-06-18", "volleyball", "Volleyball", "manual")
	credit("2026-06-19", false) // imported walk and a sauna: neither counts
	activity("2026-06-19", "walking", "Walking", "apple_health")
	activity("2026-06-19", "other", "Sauna", "manual")
	credit("2026-06-20", false) // imported ride tied to a planned session
	ride := f.sportSession(t, "2026-06-20", 2, "cycling", "Cycling")
	f.exec(t, `INSERT INTO sport_activities (id, user_id, date, sport_id, sport_name, duration_minutes, source, external_id, scheduled_workout_id)
		VALUES (gen_random_uuid(),$1,'2026-06-20','cycling','Cycling',60,'apple_health','hk-tied',$2)`, f.userID, ride.ID)
	credit("2026-06-21", false) // nothing imported at all

	for range 2 { // re-running changes nothing
		if _, err := f.pool.Exec(f.ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}

	for _, date := range []string{"2026-06-15", "2026-06-19"} {
		if _, _, found := f.participation(t, date); found {
			t.Errorf("%s: a day with only uncredited activities must be removed", date)
		}
	}
	if opportunity, participated, found := f.participation(t, "2026-06-16"); !found || !opportunity || participated {
		t.Errorf("June 16: a scheduled import-only day must stay as missed: found=%v opportunity=%v participated=%v", found, opportunity, participated)
	}
	for _, date := range []string{"2026-06-17", "2026-06-18", "2026-06-20", "2026-06-21"} {
		if _, participated, found := f.participation(t, date); !found || !participated {
			t.Errorf("%s: credit with other evidence must stay", date)
		}
	}
}
