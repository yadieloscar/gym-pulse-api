//go:build integration

package dao

import (
	"testing"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// TestLoggedWorkoutsCountAsTrainingDays reads a week in which nothing wrote a
// stored outcome and checks which logged workouts make a day participated.
func TestLoggedWorkoutsCountAsTrainingDays(t *testing.T) {
	f := newReleaseFixture(t)
	session := func(date, status string, doneSets, openSets int) {
		t.Helper()
		var id uuid.UUID
		if err := f.pool.QueryRow(f.ctx, `INSERT INTO workout_sessions (user_id, date, name, status) VALUES ($1,$2,'session',$3) RETURNING id`,
			f.userID, date, status).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < doneSets+openSets; i++ {
			f.exec(t, `INSERT INTO set_logs (workout_session_id, is_extra, exercise_name, exercise_category, exercise_modality, set_index, completed)
				VALUES ($1,true,'Row','pull','strength',$2,$3)`, id, i+1, i < doneSets)
		}
	}
	f.exec(t, `INSERT INTO day_logs (user_id, date, type_id) VALUES ($1,'2026-06-01','strength')`, f.userID) // off-plan workout
	f.exec(t, `INSERT INTO day_logs (user_id, date, type_id) VALUES ($1,'2026-06-02','rest')`, f.userID)     // rest
	session("2026-06-03", "active", 1, 2)                                                                    // started, one set done, never finished
	session("2026-06-04", "active", 0, 3)                                                                    // opened, nothing done
	session("2026-06-05", "discarded", 2, 0)                                                                 // discarded
	session("2026-06-06", "completed", 0, 0)                                                                 // finished
	// A scheduled day stored as missed on which a workout was logged anyway.
	f.exec(t, `INSERT INTO day_participation (user_id, date, scheduled_opportunity, participated, finalized_at, timezone, local_date)
		VALUES ($1,'2026-06-07',true,false,now(),'UTC','2026-06-07')`, f.userID)
	f.exec(t, `INSERT INTO day_logs (user_id, date, type_id) VALUES ($1,'2026-06-07','strength')`, f.userID)
	// A scheduled day stored as missed with nothing logged.
	f.exec(t, `INSERT INTO day_participation (user_id, date, scheduled_opportunity, participated, finalized_at, timezone, local_date)
		VALUES ($1,'2026-06-08',true,false,now(),'UTC','2026-06-08')`, f.userID)

	participation := NewParticipationDAO(f.pool)
	days, err := participation.List(f.ctx, f.userID, "2026-06-01", "2026-06-08")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.DayParticipation{}
	for _, day := range days {
		if day.LocalDate != day.Date || day.Timezone == "" || day.ID == uuid.Nil || day.Revision < 1 {
			t.Errorf("%s: incomplete outcome %+v", day.Date, day)
		}
		got[day.Date] = day
	}
	for _, date := range []string{"2026-06-01", "2026-06-03", "2026-06-06", "2026-06-07"} {
		if day, found := got[date]; !found || !day.Participated {
			t.Errorf("%s: a logged workout must count: found=%v participated=%v", date, found, day.Participated)
		}
	}
	for _, date := range []string{"2026-06-02", "2026-06-04", "2026-06-05"} {
		if _, found := got[date]; found {
			t.Errorf("%s: a rest log, an empty session, and a discarded session must not count", date)
		}
	}
	if day := got["2026-06-07"]; !day.ScheduledOpportunity {
		t.Error("June 7: the stored scheduled opportunity must be kept")
	}
	if day, found := got["2026-06-08"]; !found || day.Participated || !day.ScheduledOpportunity {
		t.Errorf("June 8: a missed day with nothing logged must stay missed: %+v", day)
	}

	again, err := participation.List(f.ctx, f.userID, "2026-06-01", "2026-06-08")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range again {
		if day.ID != got[day.Date].ID {
			t.Errorf("%s: the id must be the same on every read", day.Date)
		}
	}
}
