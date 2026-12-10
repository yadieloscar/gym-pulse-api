//go:build integration

package dao

import (
	"os"
	"testing"
	"time"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func saunaActivity(date, name string) *model.SportActivity {
	return &model.SportActivity{Date: date, SportID: "other", SportName: name, DurationMinutes: 18, Source: model.ActivitySourceManual}
}

// TestSaunaEarnsNoTrainingDay holds a timed sauna to a note on the day: no
// participation, no weekly count, no performed date. Any other activity,
// including another "Other" one, still counts.
func TestSaunaEarnsNoTrainingDay(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	stats := &statsDAO{pool: f.pool}

	if _, _, err := activities.Create(f.ctx, f.userID, saunaActivity("2026-06-01", "Sauna"), "UTC", "sauna-1", "hash-sauna-1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := activities.Create(f.ctx, f.userID, saunaActivity("2026-06-02", "  sauna "), "UTC", "sauna-2", "hash-sauna-2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := activities.Create(f.ctx, f.userID, saunaActivity("2026-06-03", "Rowing"), "UTC", "rowing", "hash-rowing"); err != nil {
		t.Fatal(err)
	}

	for _, date := range []string{"2026-06-01", "2026-06-02"} {
		if _, _, found := f.participation(t, date); found {
			t.Errorf("%s: a sauna must write no participation", date)
		}
	}
	if _, participated, found := f.participation(t, "2026-06-03"); !found || !participated {
		t.Errorf("another Other activity must still be credited: found=%v participated=%v", found, participated)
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
	if count != 1 || len(dates) != 1 || dates[0].Format("2006-01-02") != "2026-06-03" {
		t.Fatalf("weekly count = %d, performed dates = %v, want only June 3", count, dates)
	}
}

// TestSaunaDoesNotRescueAMissedDay keeps a missed scheduled day missed when
// the only other thing on it is a sauna, on create and on the delete recompute.
func TestSaunaDoesNotRescueAMissedDay(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	f.exec(t, `INSERT INTO day_participation (user_id, date, scheduled_opportunity, participated, finalized_at, timezone, local_date)
		VALUES ($1,'2026-06-08',true,false,now(),'UTC','2026-06-08')`, f.userID)
	if _, _, err := activities.Create(f.ctx, f.userID, saunaActivity("2026-06-08", "Sauna"), "UTC", "sauna-missed", "hash-sauna-missed"); err != nil {
		t.Fatal(err)
	}
	if opportunity, participated, found := f.participation(t, "2026-06-08"); !found || !opportunity || participated {
		t.Fatalf("a sauna must leave a missed day missed: found=%v opportunity=%v participated=%v", found, opportunity, participated)
	}

	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if _, err := tx.Exec(f.ctx, `UPDATE day_participation SET participated=true WHERE user_id=$1 AND date='2026-06-08'`, f.userID); err != nil {
		t.Fatal(err)
	}
	if err := recomputeParticipation(f.ctx, tx, f.userID, "2026-06-08"); err != nil {
		t.Fatal(err)
	}
	var found bool
	if err := tx.QueryRow(f.ctx, `SELECT EXISTS (SELECT 1 FROM day_participation WHERE user_id=$1 AND date='2026-06-08')`, f.userID).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("recompute must not count a sauna as what remains on the day")
	}
}

// TestSaunaBackfillRemovesOnlySaunaOnlyCredit runs migration 058 on days the
// old rule credited and checks that only a day with nothing but a sauna changes.
func TestSaunaBackfillRemovesOnlySaunaOnlyCredit(t *testing.T) {
	f := newReleaseFixture(t)
	sql, err := os.ReadFile("../../migrations/058_sauna_not_training_day.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	credit := func(date string, opportunity bool) {
		t.Helper()
		f.exec(t, `INSERT INTO day_participation (user_id, date, scheduled_opportunity, participated, finalized_at, timezone, local_date)
			VALUES ($1,$2,$3,true,now(),'UTC',$2)`, f.userID, date, opportunity)
	}
	activity := func(date, name string) {
		t.Helper()
		f.exec(t, `INSERT INTO sport_activities (id, user_id, date, sport_id, sport_name, duration_minutes, source)
			VALUES (gen_random_uuid(),$1,$2,'other',$3,18,'manual')`, f.userID, date, name)
	}
	credit("2026-06-15", false) // sauna only
	activity("2026-06-15", "Sauna")
	credit("2026-06-16", true) // sauna on a scheduled day with nothing else
	activity("2026-06-16", "Sauna")
	credit("2026-06-17", false) // sauna and a workout
	activity("2026-06-17", "Sauna")
	f.exec(t, `INSERT INTO workout_sessions (user_id, date, name, status) VALUES ($1,'2026-06-17','session','completed')`, f.userID)
	credit("2026-06-18", false) // sauna and another activity
	activity("2026-06-18", "Sauna")
	activity("2026-06-18", "Rowing")
	credit("2026-06-19", false) // no sauna at all

	for range 2 { // re-running changes nothing
		if _, err := f.pool.Exec(f.ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, found := f.participation(t, "2026-06-15"); found {
		t.Error("June 15: a sauna-only day must be removed")
	}
	if opportunity, participated, found := f.participation(t, "2026-06-16"); !found || !opportunity || participated {
		t.Errorf("June 16: a scheduled sauna-only day must stay as missed: found=%v opportunity=%v participated=%v", found, opportunity, participated)
	}
	for _, date := range []string{"2026-06-17", "2026-06-18", "2026-06-19"} {
		if _, participated, found := f.participation(t, date); !found || !participated {
			t.Errorf("%s: credit with other evidence must stay", date)
		}
	}
}
