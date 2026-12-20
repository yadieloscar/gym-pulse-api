//go:build integration

package dao

import (
	"reflect"
	"testing"
	"time"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// TestReadSummaryMatchesTheSeparateReads holds the one-round-trip summary
// read to what the separate stats and settings reads return.
func TestReadSummaryMatchesTheSeparateReads(t *testing.T) {
	f := newReleaseFixture(t)
	f.fill(t, fillToday)
	stats := &statsDAO{pool: f.pool}
	monday := model.MondayOfWeek(time.Now())
	sunday := monday.AddDate(0, 0, 6)
	from := monday.AddDate(0, 0, -7*51)

	read, err := stats.ReadSummary(f.ctx, f.userID, monday, sunday, from, sunday)
	if err != nil {
		t.Fatal(err)
	}
	week, err := stats.GetWeeklyCount(f.ctx, f.userID, monday, sunday)
	if err != nil {
		t.Fatal(err)
	}
	total, err := stats.GetTotalWorkouts(f.ctx, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	streak, err := stats.GetDayStreak(f.ctx, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	dates, err := stats.PerformedDates(f.ctx, f.userID, from, sunday)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := NewSettingsDAO(f.pool).Get(f.ctx, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	goal := settings.WeeklyGoal
	if read.WeeklyGoal != nil && *read.WeeklyGoal != goal {
		t.Errorf("weekly goal = %d, want %d", *read.WeeklyGoal, goal)
	}
	if read.WeeklyGoal == nil && goal != model.DefaultUserSettings().WeeklyGoal {
		t.Errorf("no settings row read, but the settings read gave goal %d", goal)
	}
	if read.WeekCount != week || read.TotalWorkouts != total || read.DayStreak != streak {
		t.Errorf("read = week %d total %d streak %d, want %d %d %d", read.WeekCount, read.TotalWorkouts, read.DayStreak, week, total, streak)
	}
	if len(read.PerformedDates) != len(dates) || (len(dates) > 0 && !reflect.DeepEqual(read.PerformedDates, dates)) {
		t.Errorf("performed dates = %v, want %v", read.PerformedDates, dates)
	}
}
