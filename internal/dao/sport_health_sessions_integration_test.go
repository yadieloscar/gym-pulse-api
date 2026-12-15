//go:build integration

package dao

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func healthSessions(ids ...string) []model.HealthSession {
	sessions := make([]model.HealthSession, len(ids))
	for i, id := range ids {
		sessions[i] = model.HealthSession{Source: model.ActivitySourceAppleHealth, ExternalID: id}
	}
	return sessions
}

func volleyballLog(date string, ids ...string) *model.SportActivity {
	return &model.SportActivity{Date: date, SportID: "volleyball", SportName: "Volleyball", DurationMinutes: 92,
		Source: model.ActivitySourceManual, HealthSessions: healthSessions(ids...)}
}

func wantHealthConflict(t *testing.T, err error, reason string) *model.HealthSessionConflictError {
	t.Helper()
	var conflict *model.HealthSessionConflictError
	if !errors.As(err, &conflict) || conflict.Reason != reason {
		t.Fatalf("error = %v, want a health session conflict with reason %s", err, reason)
	}
	return conflict
}

// listed returns the ids listed on one date.
func (f *releaseFixture) listed(t *testing.T, date string) []model.SportActivity {
	t.Helper()
	activities, err := NewSportActivityDAO(f.pool).List(f.ctx, f.userID, date, date)
	if err != nil {
		t.Fatal(err)
	}
	return activities
}

func (f *releaseFixture) createSport(t *testing.T, activity *model.SportActivity, key string) (*model.SportActivity, model.SportActivityCreateOutcome) {
	t.Helper()
	created, outcome, err := NewSportActivityDAO(f.pool).Create(f.ctx, f.userID, activity, "UTC", key, "hash-"+key)
	if err != nil {
		t.Fatal(err)
	}
	return created, outcome
}

func (f *releaseFixture) counted(t *testing.T, date string) bool {
	t.Helper()
	_, participated, found := f.participation(t, date)
	day, err := time.Parse("2006-01-02", date)
	if err != nil {
		t.Fatal(err)
	}
	count, err := (&statsDAO{pool: f.pool}).GetWeeklyCount(f.ctx, f.userID, day, day)
	if err != nil {
		t.Fatal(err)
	}
	if (count == 1) != (found && participated) {
		t.Errorf("%s: weekly count %d disagrees with participation %v", date, count, participated)
	}
	return count == 1
}

// TestLogFromHealthSessionIsOneCountedEntry covers the owner's case in both
// orders: the watch session imported first, and the import arriving after.
func TestLogFromHealthSessionIsOneCountedEntry(t *testing.T) {
	f := newReleaseFixture(t)
	const before, after = "2026-06-02", "2026-06-04"

	f.createSport(t, importedActivity(before, "volleyball", "Volleyball", "watch-1"), "hk:watch-1")
	if f.counted(t, before) {
		t.Fatal("an import alone must not count")
	}
	startedAt := time.Date(2026, 6, 2, 18, 30, 0, 0, time.UTC)
	log := volleyballLog(before, "ring-1", "watch-1")
	log.StartedAt = &startedAt
	saved, outcome := f.createSport(t, log, "log-1")
	if outcome != model.SportActivityCreated {
		t.Fatalf("outcome = %v, want created", outcome)
	}
	entries := f.listed(t, before)
	if len(entries) != 1 || entries[0].ID != saved.ID || len(entries[0].HealthSessions) != 2 || entries[0].StartedAt == nil || !entries[0].StartedAt.Equal(startedAt) {
		t.Fatalf("entries = %+v, want the log alone with both sessions and its start", entries)
	}
	if !f.counted(t, before) {
		t.Error("the log must count its date")
	}

	// The import of a session that already has a log, new or retried, writes nothing.
	for _, id := range []string{"ring-1", "watch-1"} {
		got, outcome := f.createSport(t, importedActivity(before, "volleyball", "Volleyball", id), "hk:"+id)
		if outcome != model.SportActivityExisting || got.ID != saved.ID {
			t.Errorf("import %s: outcome=%v id=%v, want the log", id, outcome, got.ID)
		}
	}

	// Never imported before: a planned session of the sport stays open too.
	log2, _ := f.createSport(t, volleyballLog(after, "watch-2"), "log-2")
	planned := f.sportSession(t, after, 2, "volleyball", "Volleyball")
	got, outcome := f.createSport(t, importedActivity(after, "volleyball", "Volleyball", "watch-2"), "hk:watch-2")
	if outcome != model.SportActivityExisting || got.ID != log2.ID || len(f.listed(t, after)) != 1 {
		t.Errorf("a late import must answer with the log: outcome=%v id=%v", outcome, got.ID)
	}
	var status string
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM scheduled_workouts WHERE id=$1`, planned.ID).Scan(&status); err != nil || status == model.WorkoutStatusCompleted {
		t.Errorf("planned session status = %s (%v), want it open", status, err)
	}

	// A retry of the log replays; another log cannot take the session.
	replay, outcome := f.createSport(t, volleyballLog(after, "watch-2"), "log-2")
	if outcome != model.SportActivityReplayed || replay.ID != log2.ID {
		t.Errorf("retry: outcome=%v id=%v", outcome, replay.ID)
	}
	_, _, err := NewSportActivityDAO(f.pool).Create(f.ctx, f.userID, volleyballLog(after, "watch-2"), "UTC", "log-3", "hash-log-3")
	conflict := wantHealthConflict(t, err, model.HealthSessionAttached)
	if holder, ok := conflict.Authoritative.(*model.SportActivity); !ok || holder.ID != log2.ID {
		t.Errorf("conflict resource = %+v, want the log", conflict.Authoritative)
	}
	if len(f.listed(t, after)) != 1 {
		t.Error("a refused log must write nothing")
	}

	export := &model.DataExport{}
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if err := readExportSportActivities(f.ctx, tx, f.userID, export); err != nil {
		t.Fatal(err)
	}
	if len(export.SportActivities) != 2 || len(export.SportActivities[0].HealthSessionIDs) != 2 {
		t.Errorf("export = %+v, want the two logs only", export.SportActivities)
	}
}

// TestLogFromHealthSessionCompletesPlannedSession saves the log, the session,
// and the planned match together, or nothing.
func TestLogFromHealthSessionCompletesPlannedSession(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	planned := f.sportSession(t, "2026-11-03", 2, "volleyball", "Volleyball")
	other := f.sportSession(t, "2026-11-04", 3, "cycling", "Cycling")

	wrong := volleyballLog("2026-11-03", "watch-1")
	wrong.ScheduledWorkoutID = &other.ID
	if _, _, err := activities.Create(f.ctx, f.userID, wrong, "UTC", "wrong", "hash-wrong"); err == nil {
		t.Fatal("a log for another sport's session must be refused")
	}
	if len(f.listed(t, "2026-11-03")) != 0 {
		t.Fatal("a refused log must save nothing")
	}

	log := volleyballLog("2026-11-03", "watch-1")
	log.ScheduledWorkoutID = &planned.ID
	saved, _ := f.createSport(t, log, "log")

	// Deleting it on a later day leaves the planned session missed.
	if err := activities.Delete(f.ctx, f.userID, saved.ID, "2026-11-10", "UTC"); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM scheduled_workouts WHERE id=$1`, planned.ID).Scan(&status); err != nil || status != model.WorkoutStatusMissed {
		t.Errorf("status = %s (%v), want missed", status, err)
	}
	if f.counted(t, "2026-11-03") {
		t.Error("the date must stop counting")
	}

	// Deleted on or before its date, it is planned again.
	again := volleyballLog("2026-11-03", "watch-1")
	again.ScheduledWorkoutID = &planned.ID
	saved, _ = f.createSport(t, again, "log-again")
	if err := activities.Delete(f.ctx, f.userID, saved.ID, "2026-11-03", "UTC"); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.ctx, `SELECT status FROM scheduled_workouts WHERE id=$1`, planned.ID).Scan(&status); err != nil || status != model.WorkoutStatusPlanned {
		t.Errorf("status = %s (%v), want planned", status, err)
	}

	// An import that completed a planned session already counts: no second log.
	matched, _ := f.createSport(t, importedActivity("2026-11-04", "cycling", "Cycling", "watch-ride"), "hk:ride")
	if matched.ScheduledWorkoutID == nil {
		t.Fatal("setup: the import must match the planned ride")
	}
	_, _, err := activities.Create(f.ctx, f.userID, volleyballLog("2026-11-04", "watch-ride"), "UTC", "late", "hash-late")
	conflict := wantHealthConflict(t, err, model.HealthSessionCounted)
	if session, ok := conflict.Authoritative.(*model.ScheduledWorkout); !ok || session.ID != other.ID {
		t.Errorf("conflict resource = %+v, want the planned ride", conflict.Authoritative)
	}
}

// TestSetHealthSessionsAndDelete attaches to a typed log, detaches, and deletes.
func TestSetHealthSessionsAndDelete(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	const date = "2026-06-09"
	imported, _ := f.createSport(t, importedActivity(date, "volleyball", "Volleyball", "watch"), "hk:watch")
	typed, _ := f.createSport(t, volleyballLog(date), "typed")
	if len(f.listed(t, date)) != 2 {
		t.Fatal("setup: the typed log and the import must both be listed")
	}

	for range 2 { // a retry changes nothing
		got, err := activities.SetHealthSessions(f.ctx, f.userID, typed.ID, healthSessions("watch"))
		if err != nil {
			t.Fatal(err)
		}
		if got.DurationMinutes != 92 || len(got.HealthSessions) != 1 {
			t.Fatalf("log = %+v, want its own values and one session", got)
		}
	}
	if entries := f.listed(t, date); len(entries) != 1 || entries[0].ID != typed.ID || !f.counted(t, date) {
		t.Errorf("entries = %+v, want the typed log alone, counted", entries)
	}

	// The hidden import cannot be tied to a planned session behind the log.
	planned := f.sportSession(t, date, 2, "volleyball", "Volleyball")
	_, _, err := activities.Link(f.ctx, f.userID, imported.ID, model.LinkSportActivityRequest{ScheduledWorkoutID: planned.ID, ExpectedRevision: planned.Revision, OperationKey: "tie"}, "h-tie")
	wantHealthConflict(t, err, model.HealthSessionAttached)

	second, _ := f.createSport(t, volleyballLog("2026-06-10"), "second")
	_, err = activities.SetHealthSessions(f.ctx, f.userID, second.ID, healthSessions("watch"))
	wantHealthConflict(t, err, model.HealthSessionAttached)
	_, err = activities.SetHealthSessions(f.ctx, f.userID, imported.ID, healthSessions("other"))
	wantHealthConflict(t, err, model.HealthActivityImported)
	wantHealthConflict(t, activities.Delete(f.ctx, f.userID, imported.ID, date, "UTC"), model.HealthActivityImported)

	var missing *model.NotFoundError
	stranger := uuid.New()
	if _, err := activities.SetHealthSessions(f.ctx, stranger, typed.ID, healthSessions("x")); !errors.As(err, &missing) {
		t.Errorf("another athlete's set = %v, want not found", err)
	}
	if err := activities.Delete(f.ctx, stranger, typed.ID, date, "UTC"); !errors.As(err, &missing) {
		t.Errorf("another athlete's delete = %v, want not found", err)
	}

	if got, err := activities.SetHealthSessions(f.ctx, f.userID, typed.ID, nil); err != nil || len(got.HealthSessions) != 0 {
		t.Fatalf("detach = %+v, %v", got, err)
	}
	if len(f.listed(t, date)) != 2 || !f.counted(t, date) {
		t.Error("detaching must list the import again and keep the log's credit")
	}

	if _, err := activities.SetHealthSessions(f.ctx, f.userID, typed.ID, healthSessions("watch")); err != nil {
		t.Fatal(err)
	}
	if err := activities.Delete(f.ctx, f.userID, typed.ID, date, "UTC"); err != nil {
		t.Fatal(err)
	}
	if entries := f.listed(t, date); len(entries) != 1 || entries[0].ID != imported.ID || f.counted(t, date) {
		t.Errorf("entries = %+v, want the uncounted import alone", entries)
	}
	if err := activities.Delete(f.ctx, f.userID, typed.ID, date, "UTC"); !errors.As(err, &missing) {
		t.Errorf("second delete = %v, want not found", err)
	}
}

// TestDeletingALogKeepsCreditEarnedByOtherTraining leaves a day with a workout
// counted.
func TestDeletingALogKeepsCreditEarnedByOtherTraining(t *testing.T) {
	f := newReleaseFixture(t)
	const date = "2026-06-11"
	log, _ := f.createSport(t, volleyballLog(date, "watch"), "log")
	f.exec(t, `INSERT INTO workout_sessions (user_id, date, name, status) VALUES ($1,$2,'session','completed')`, f.userID, date)
	if err := NewSportActivityDAO(f.pool).Delete(f.ctx, f.userID, log.ID, date, "UTC"); err != nil {
		t.Fatal(err)
	}
	if !f.counted(t, date) {
		t.Error("a day with a finished workout must stay counted")
	}
}

// TestConcurrentLogsOfOneHealthSession lets one of several simultaneous saves win.
func TestConcurrentLogsOfOneHealthSession(t *testing.T) {
	f := newReleaseFixture(t)
	const date = "2026-06-12"
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			key := uuid.NewString()
			_, _, errs[i] = NewSportActivityDAO(f.pool).Create(f.ctx, f.userID, volleyballLog(date, "watch"), "UTC", key, key)
		})
	}
	wg.Wait()
	saved := 0
	for _, err := range errs {
		if err == nil {
			saved++
			continue
		}
		wantHealthConflict(t, err, model.HealthSessionAttached)
	}
	if saved != 1 || len(f.listed(t, date)) != 1 {
		t.Errorf("saved = %d, want exactly one log", saved)
	}
}
