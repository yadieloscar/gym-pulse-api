//go:build integration

package dao

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// The scenarios below follow specs/044-training-plan-weeks/spec.md. fillToday
// (2026-11-16) is a Monday, so the fixture weeks start on 16, 23, and 30
// November and 7 December.

// enduranceWeek is a lifting day, an easy spin on Tuesday, and a long ride on
// Saturday whose target changes by week. The week of 30 November has no entry
// and uses the ride's base target.
func enduranceWeek() []model.ProgramWorkout {
	easy := model.IntensityEasy
	spin := weekSport("Easy spin", 2, "cycling", 2)
	spin.Sport.TargetDurationMinutes = 40
	spin.Sport.Intensity = &easy
	ride := weekSport("Long ride", 3, "cycling", 6)
	ride.Sport.TargetDurationMinutes = 180
	ride.WeekTargets = model.WeekTargetList{
		{WeekStart: "2026-11-16", TargetDurationMinutes: 75},
		{WeekStart: "2026-11-23", TargetDurationMinutes: 90},
		{WeekStart: "2026-12-07", TargetDurationMinutes: 60, Recovery: true},
	}
	return []model.ProgramWorkout{weekUnit("Push", 1, 1), spin, ride}
}

func (f *releaseFixture) startEnduranceWeek(t *testing.T) *model.Program {
	t.Helper()
	saved := f.saveProgram(t, "Winter endurance", enduranceWeek())
	f.start(t, saved, fillToday, nil, 0)
	program, err := (&programDAO{pool: f.pool}).Get(f.ctx, f.userID, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

// plannedMinutes returns the planned minutes of the named unit's sessions by date.
func (f *releaseFixture) plannedMinutes(t *testing.T, programID uuid.UUID, name string) map[string]int {
	t.Helper()
	rows, err := f.pool.Query(f.ctx, `SELECT to_char(date, 'YYYY-MM-DD'), target_duration_minutes FROM scheduled_workouts
		WHERE user_id=$1 AND program_id=$2 AND name=$3 ORDER BY date`, f.userID, programID, name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	minutes := map[string]int{}
	for rows.Next() {
		var (
			date   string
			target int
		)
		if err := rows.Scan(&date, &target); err != nil {
			t.Fatal(err)
		}
		minutes[date] = target
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return minutes
}

// saveUnits sends the program back with each unit changed by mutate, the way a
// client saves an edit, and returns what the server answered.
func (f *releaseFixture) saveUnits(t *testing.T, programID uuid.UUID, mutate func(*model.ProgramWorkout)) *model.Program {
	t.Helper()
	current, err := (&programDAO{pool: f.pool}).Get(f.ctx, f.userID, programID)
	if err != nil {
		t.Fatal(err)
	}
	request := &model.Program{ID: current.ID, Name: current.Name, PrimaryGoal: current.PrimaryGoal, Roadmap: current.Roadmap, Active: true}
	for _, unit := range current.Workouts {
		unit.WarmupRoutineID, unit.CooldownRoutineID = model.OptionalText{}, model.OptionalText{}
		mutate(&unit)
		request.Workouts = append(request.Workouts, unit)
	}
	saved, _, err := f.mutations.ReplaceProgram(f.ctx, f.userID, request, current.Revision, saveNoon, releaseRecord("programs/update"))
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// FR-001: week entries and intensity survive a create, a read, and a list, and
// a unit without entries reads as an empty list.
func TestProgramWeekTargetsRoundTrip(t *testing.T) {
	f := newReleaseFixture(t)
	programs := &programDAO{pool: f.pool}
	want := enduranceWeek()[2].WeekTargets

	created := f.saveProgram(t, "Winter endurance", enduranceWeek())
	if ride := unitNamed(t, created, "Long ride"); !reflect.DeepEqual(ride.WeekTargets, want) {
		t.Fatalf("created week targets = %v, want %v", ride.WeekTargets, want)
	}
	for _, name := range []string{"Push", "Easy spin"} {
		if unit := unitNamed(t, created, name); unit.WeekTargets == nil || len(unit.WeekTargets) != 0 {
			t.Fatalf("%s must answer with an empty list: %#v", name, unit.WeekTargets)
		}
	}

	stored, err := programs.Get(f.ctx, f.userID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ride := unitNamed(t, stored, "Long ride"); !reflect.DeepEqual(ride.WeekTargets, want) || ride.Sport.TargetDurationMinutes != 180 || ride.Sport.Intensity != nil {
		t.Fatalf("stored ride = %+v sport=%+v", ride, ride.Sport)
	}
	if spin := unitNamed(t, stored, "Easy spin"); spin.Sport.Intensity == nil || *spin.Sport.Intensity != model.IntensityEasy || len(spin.WeekTargets) != 0 || spin.WeekTargets == nil {
		t.Fatalf("stored spin = %+v sport=%+v", spin, spin.Sport)
	}
	if push := unitNamed(t, stored, "Push"); push.WeekTargets == nil || len(push.WeekTargets) != 0 || push.Sport != nil {
		t.Fatalf("stored Push = %+v", push)
	}

	listed, err := programs.List(f.ctx, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for i := range listed {
		if listed[i].ID != created.ID {
			continue
		}
		found = true
		if ride := unitNamed(t, &listed[i], "Long ride"); !reflect.DeepEqual(ride.WeekTargets, want) {
			t.Fatalf("listed week targets = %v, want %v", ride.WeekTargets, want)
		}
	}
	if !found {
		t.Fatal("the program is missing from the list")
	}
}

// FR-004, FR-006: every session takes the planned minutes of its own week when
// the program starts and when the rolling fill reaches further, and an easy
// unit's sessions say so.
func TestFillSnapshotsWeekTargets(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startEnduranceWeek(t)

	rides := f.plannedMinutes(t, program.ID, "Long ride")
	for date, want := range map[string]int{
		"2026-11-21": 75,  // week of 16 November
		"2026-11-28": 90,  // week of 23 November
		"2026-12-05": 180, // no entry: the base target
		"2026-12-12": 60,  // recovery week
		"2026-12-19": 180, // after the last entry
	} {
		if got, ok := rides[date]; !ok || got != want {
			t.Errorf("long ride on %s is planned for %d min (found %v), want %d", date, got, ok, want)
		}
	}
	for date, minutes := range f.plannedMinutes(t, program.ID, "Easy spin") {
		if minutes != 40 {
			t.Errorf("easy spin on %s is planned for %d min, want 40", date, minutes)
		}
	}

	spin := f.sessionOn(t, program.ID, "2026-11-17", "Easy spin")
	if spin.Sport == nil || spin.Sport.Intensity == nil || *spin.Sport.Intensity != model.IntensityEasy {
		t.Fatalf("the easy spin's session must snapshot its intensity: %+v", spin.Sport)
	}
	ride := f.sessionOn(t, program.ID, "2026-11-21", "Long ride")
	if ride.Sport == nil || ride.Sport.Intensity != nil || ride.Sport.TargetDurationMinutes != 75 {
		t.Fatalf("the long ride's session = %+v", ride.Sport)
	}
	listed, err := f.schedules.List(f.ctx, f.userID, "2026-11-17", "2026-11-17")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Sport == nil || listed[0].Sport.Intensity == nil {
		t.Fatalf("the schedule list must carry the intensity: %+v", listed)
	}

	// Three weeks later the fill reaches three weeks further; the new sessions
	// are past the last entry and take the base target.
	before := len(rides)
	f.fill(t, "2026-12-07")
	later := f.plannedMinutes(t, program.ID, "Long ride")
	if len(later) <= before {
		t.Fatalf("the fill added no long rides: %d before, %d after", before, len(later))
	}
	if got := later["2027-01-30"]; got != 180 {
		t.Errorf("a long ride the later fill created is planned for %d min, want 180", got)
	}
	if got := later["2026-12-12"]; got != 60 {
		t.Errorf("the later fill changed the recovery week to %d min", got)
	}
}

// FR-005: a changed week entry re-snapshots the planned sessions of that unit,
// each from its own week. A moved session keeps its slot week, and a session
// that is no longer planned is left alone.
func TestProgramReplaceResnapshotsWeekTargets(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startEnduranceWeek(t)

	// The athlete moves the ride of 28 November into the next week and misses
	// the ride of 21 November.
	moved := f.sessionOn(t, program.ID, "2026-11-28", "Long ride")
	if _, _, err := f.move(t, moved, "2026-11-30", releaseRecord("scheduled-workouts/move")); err != nil {
		t.Fatal(err)
	}
	missed := f.markMissed(t, f.sessionOn(t, program.ID, "2026-11-21", "Long ride").ID)
	push := f.sessionOn(t, program.ID, "2026-11-23", "Push")
	spin := f.sessionOn(t, program.ID, "2026-11-24", "Easy spin")
	recovery := f.sessionOn(t, program.ID, "2026-12-12", "Long ride")

	saved := f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) {
		if unit.Name != "Long ride" {
			return
		}
		unit.WeekTargets = model.WeekTargetList{
			{WeekStart: "2026-11-16", TargetDurationMinutes: 80},
			{WeekStart: "2026-11-23", TargetDurationMinutes: 100},
			{WeekStart: "2026-11-30", TargetDurationMinutes: 120},
			{WeekStart: "2026-12-07", TargetDurationMinutes: 60, Recovery: true},
		}
	})
	if ride := unitNamed(t, saved, "Long ride"); len(ride.WeekTargets) != 4 || ride.WeekTargets[2].TargetDurationMinutes != 120 {
		t.Fatalf("the response must carry the saved entries: %v", ride.WeekTargets)
	}

	rides := f.plannedMinutes(t, program.ID, "Long ride")
	for date, want := range map[string]int{
		"2026-11-21": 75,  // missed: finished history never changes
		"2026-11-30": 100, // moved from 28 November: its slot week decides
		"2026-12-05": 120, // the week of 30 November now has an entry
		"2026-12-12": 60,  // unchanged entry
		"2026-12-19": 180, // still no entry
	} {
		if got, ok := rides[date]; !ok || got != want {
			t.Errorf("long ride on %s is planned for %d min (found %v), want %d", date, got, ok, want)
		}
	}
	if _, ok := rides["2026-11-28"]; ok {
		t.Error("the moved session's slot must stay empty")
	}
	if after := f.load(t, missed.ID); after.Revision != missed.Revision || after.Status != model.WorkoutStatusMissed {
		t.Errorf("the missed ride changed: revision %d → %d, status %s", missed.Revision, after.Revision, after.Status)
	}
	if after := f.load(t, recovery.ID); after.Revision != recovery.Revision+1 {
		t.Errorf("a re-snapshotted session's revision must advance once: %d → %d", recovery.Revision, after.Revision)
	}
	// Units the save did not change keep their sessions exactly.
	if after := f.load(t, push.ID); after.Revision != push.Revision {
		t.Errorf("the Push session changed: revision %d → %d", push.Revision, after.Revision)
	}
	if after := f.load(t, spin.ID); after.Revision != spin.Revision || after.Sport.Intensity == nil {
		t.Errorf("the easy spin session changed: %+v", after)
	}

	// Taking the easy mark off the spin re-snapshots its planned sessions.
	f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) {
		if unit.Name == "Easy spin" {
			unit.Sport.Intensity = nil
		}
	})
	if after := f.load(t, spin.ID); after.Sport.Intensity != nil || after.Sport.TargetDurationMinutes != 40 || after.Revision != spin.Revision+1 {
		t.Errorf("the spin session must lose its intensity and keep its minutes: %+v revision %d", after.Sport, after.Revision)
	}
}

// FR-003: a save that leaves week_targets out keeps the stored entries and
// touches no session; an empty list clears them.
func TestProgramReplaceKeepsOmittedWeekTargets(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startEnduranceWeek(t)
	want := unitNamed(t, program, "Long ride").WeekTargets
	sessions := f.sessionSnapshot(t)

	saved := f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) { unit.WeekTargets = nil })
	if ride := unitNamed(t, saved, "Long ride"); !reflect.DeepEqual(ride.WeekTargets, want) {
		t.Fatalf("the response must carry the kept entries: %v", ride.WeekTargets)
	}
	stored, err := (&programDAO{pool: f.pool}).Get(f.ctx, f.userID, program.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ride := unitNamed(t, stored, "Long ride"); !reflect.DeepEqual(ride.WeekTargets, want) {
		t.Fatalf("an omitted key erased the entries: %v", ride.WeekTargets)
	}
	if after := f.sessionSnapshot(t); after != sessions {
		t.Fatal("a save that left week_targets out changed a dated session")
	}

	cleared := f.saveUnits(t, program.ID, func(unit *model.ProgramWorkout) { unit.WeekTargets = model.WeekTargetList{} })
	if ride := unitNamed(t, cleared, "Long ride"); ride.WeekTargets == nil || len(ride.WeekTargets) != 0 {
		t.Fatalf("an empty list must clear the entries: %#v", ride.WeekTargets)
	}
	for date, minutes := range f.plannedMinutes(t, program.ID, "Long ride") {
		if minutes != 180 {
			t.Errorf("after clearing, the long ride on %s is planned for %d min, want the base 180", date, minutes)
		}
	}
}

// FR-007: an activity's setting is stored, read back, listed, and exported.
func TestSportActivitySettingRoundTrip(t *testing.T) {
	f := newReleaseFixture(t)
	activities := NewSportActivityDAO(f.pool)
	indoor := model.SettingIndoor
	heartRate := 128

	created, outcome, err := activities.Create(f.ctx, f.userID, &model.SportActivity{
		Date: "2026-11-14", SportID: "cycling", SportName: "Cycling", DurationMinutes: 56,
		Source: model.ActivitySourceManual, Setting: &indoor, AvgHeartRateBPM: &heartRate,
	}, "UTC", "indoor-ride", "hash-indoor")
	if err != nil || outcome != model.SportActivityCreated {
		t.Fatalf("create: outcome=%v err=%v", outcome, err)
	}
	if created.Setting == nil || *created.Setting != model.SettingIndoor {
		t.Fatalf("created activity = %+v", created)
	}
	plain, _, err := activities.Create(f.ctx, f.userID, &model.SportActivity{
		Date: "2026-11-15", SportID: "volleyball", SportName: "Volleyball", DurationMinutes: 90, Source: model.ActivitySourceManual,
	}, "UTC", "volleyball", "hash-volleyball")
	if err != nil || plain.Setting != nil {
		t.Fatalf("an activity without a setting stores none: %+v err=%v", plain, err)
	}

	got, err := activities.Get(f.ctx, f.userID, created.ID)
	if err != nil || got.Setting == nil || *got.Setting != model.SettingIndoor || got.AvgHeartRateBPM == nil || *got.AvgHeartRateBPM != 128 {
		t.Fatalf("read back = %+v err=%v", got, err)
	}
	listed, err := activities.List(f.ctx, f.userID, "2026-11-14", "2026-11-15")
	if err != nil || len(listed) != 2 {
		t.Fatalf("list = %+v err=%v", listed, err)
	}
	// Newest first: the volleyball game, then the ride.
	if listed[0].Setting != nil || listed[1].Setting == nil || *listed[1].Setting != model.SettingIndoor {
		t.Fatalf("listed settings = %v, %v", listed[0].Setting, listed[1].Setting)
	}

	// A replay returns the stored activity with its setting.
	replayed, outcome, err := activities.Create(f.ctx, f.userID, &model.SportActivity{
		Date: "2026-11-14", SportID: "cycling", SportName: "Cycling", DurationMinutes: 56,
		Source: model.ActivitySourceManual, Setting: &indoor, AvgHeartRateBPM: &heartRate,
	}, "UTC", "indoor-ride", "hash-indoor")
	if err != nil || outcome != model.SportActivityReplayed || replayed.ID != created.ID || replayed.Setting == nil {
		t.Fatalf("replay: outcome=%v activity=%+v err=%v", outcome, replayed, err)
	}

	export, err := NewExportDAO(f.pool).Export(f.ctx, f.userID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(export.SportActivities) != 2 {
		t.Fatalf("export holds %d sport activities, want 2", len(export.SportActivities))
	}
	if ride := export.SportActivities[0]; ride.Setting == nil || *ride.Setting != model.SettingIndoor {
		t.Errorf("exported ride = %+v", ride)
	}
	if game := export.SportActivities[1]; game.Setting != nil {
		t.Errorf("exported game gained a setting: %+v", game)
	}

	// The database refuses a value the API would never send.
	if _, err := f.pool.Exec(f.ctx, `UPDATE sport_activities SET setting='gym' WHERE id=$1`, created.ID); err == nil {
		t.Error("the setting check must refuse a value other than indoor or outdoor")
	}
}

// The database is the backstop for the rules the API validates.
func TestWeekTargetColumnsRefuseWhatTheAPIWouldNotSend(t *testing.T) {
	f := newReleaseFixture(t)
	program := f.startEnduranceWeek(t)
	push, ride := unitNamed(t, program, "Push"), unitNamed(t, program, "Long ride")

	for name, statement := range map[string]struct {
		sql string
		id  uuid.UUID
	}{
		"entries on an exercise workout":   {`UPDATE program_workouts SET week_targets='[]'::jsonb WHERE id=$1`, push.ID},
		"entries that are not a list":      {`UPDATE program_workouts SET week_targets='{}'::jsonb WHERE id=$1`, ride.ID},
		"intensity on an exercise workout": {`UPDATE program_workouts SET sport_intensity='easy' WHERE id=$1`, push.ID},
		"an unknown intensity":             {`UPDATE program_workouts SET sport_intensity='hard' WHERE id=$1`, ride.ID},
	} {
		if _, err := f.pool.Exec(f.ctx, statement.sql, statement.id); err == nil {
			t.Errorf("%s: the check must refuse it", name)
		}
	}
	session := f.sessionOn(t, program.ID, "2026-11-23", "Push")
	if _, err := f.pool.Exec(f.ctx, `UPDATE scheduled_workouts SET sport_intensity='easy' WHERE id=$1`, session.ID); err == nil {
		t.Error("an exercise session must not carry an intensity")
	}
}
