package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

var (
	benchEntry   = uuid.MustParse("aaaaaaaa-0000-4000-8000-000000000001")
	inclineEntry = uuid.MustParse("aaaaaaaa-0000-4000-8000-000000000002")
)

// liftRow is one LiftWorkoutBest row, in a workout of its own unless one is named.
type liftRow struct {
	date    string
	name    string
	entry   *uuid.UUID
	workout uuid.UUID
	planned *uuid.UUID
	weight  float64
	reps    int
	seconds int
}

func (r liftRow) best() model.LiftWorkoutBest {
	b := model.LiftWorkoutBest{WorkoutID: r.workout, ScheduledWorkoutID: r.planned, Date: r.date, Name: r.name, NameKey: r.name, CatalogID: r.entry}
	if b.WorkoutID == uuid.Nil {
		b.WorkoutID = uuid.New()
	}
	if r.weight > 0 {
		b.Weight, b.WeightReps = &r.weight, &r.reps
	}
	if r.reps > 0 {
		b.Reps = &r.reps
	}
	if r.seconds > 0 {
		b.Seconds = &r.seconds
	}
	return b
}

func weightSet(weight float64, reps int, date string) *model.RecordSet {
	return &model.RecordSet{Weight: &weight, Reps: &reps, Date: date}
}

func repsSet(reps int, date string) *model.RecordSet {
	return &model.RecordSet{Reps: &reps, Date: date}
}

func timeSet(seconds int, date string) *model.RecordSet {
	return &model.RecordSet{DurationSeconds: &seconds, Date: date}
}

func TestReduceLiftRecords_Rules(t *testing.T) {
	tests := []struct {
		name      string
		rows      []liftRow
		kind      model.RecordKind
		record    *model.RecordSet
		previous  *model.RecordSet
		otherBest *model.RecordSet
	}{
		{
			name:   "the first mark replaced nothing",
			rows:   []liftRow{{date: "2026-12-01", name: "bench", weight: 185, reps: 5}},
			kind:   model.RecordWeight,
			record: weightSet(185, 5, "2026-12-01"),
		},
		{
			name: "a heavier set replaces the best before it",
			rows: []liftRow{
				{date: "2026-12-01", name: "bench", weight: 185, reps: 5},
				{date: "2026-12-02", name: "bench", weight: 175, reps: 8},
				{date: "2026-12-08", name: "bench", weight: 190, reps: 3},
			},
			kind:      model.RecordWeight,
			record:    weightSet(190, 3, "2026-12-08"),
			previous:  weightSet(185, 5, "2026-12-01"),
			otherBest: weightSet(185, 5, "2026-12-01"),
		},
		{
			name: "a lighter set with more reps is not better, whatever an estimate says",
			rows: []liftRow{
				{date: "2026-12-01", name: "bench", weight: 200, reps: 1},
				{date: "2026-12-08", name: "bench", weight: 185, reps: 5},
			},
			kind:      model.RecordWeight,
			record:    weightSet(200, 1, "2026-12-01"),
			otherBest: weightSet(185, 5, "2026-12-08"),
		},
		{
			name: "more reps at the heaviest weight is better",
			rows: []liftRow{
				{date: "2026-12-01", name: "bench", weight: 185, reps: 5},
				{date: "2026-12-08", name: "bench", weight: 185, reps: 6},
			},
			kind:      model.RecordWeight,
			record:    weightSet(185, 6, "2026-12-08"),
			previous:  weightSet(185, 5, "2026-12-01"),
			otherBest: weightSet(185, 5, "2026-12-01"),
		},
		{
			name: "a tie keeps the earlier day",
			rows: []liftRow{
				{date: "2026-12-01", name: "bench", weight: 185, reps: 5},
				{date: "2026-12-08", name: "bench", weight: 185, reps: 5},
			},
			kind:      model.RecordWeight,
			record:    weightSet(185, 5, "2026-12-01"),
			otherBest: weightSet(185, 5, "2026-12-08"),
		},
		{
			name: "without weight the most reps in one set",
			rows: []liftRow{
				{date: "2026-12-01", name: "pull-up", reps: 12},
				{date: "2026-12-08", name: "pull-up", reps: 13, seconds: 60},
			},
			kind:      model.RecordReps,
			record:    repsSet(13, "2026-12-08"),
			previous:  repsSet(12, "2026-12-01"),
			otherBest: repsSet(12, "2026-12-01"),
		},
		{
			name: "a hold by its longest time",
			rows: []liftRow{
				{date: "2026-12-01", name: "plank", seconds: 75},
				{date: "2026-12-08", name: "plank", seconds: 90},
			},
			kind:      model.RecordTime,
			record:    timeSet(90, "2026-12-08"),
			previous:  timeSet(75, "2026-12-01"),
			otherBest: timeSet(75, "2026-12-01"),
		},
		{
			name: "one weighted set makes the record a weight, and reps alone no longer compare",
			rows: []liftRow{
				{date: "2026-12-01", name: "pull-up", reps: 15},
				{date: "2026-12-08", name: "pull-up", weight: 25, reps: 5},
			},
			kind:   model.RecordWeight,
			record: weightSet(25, 5, "2026-12-08"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bests := []model.LiftWorkoutBest{}
			for _, row := range tc.rows {
				bests = append(bests, row.best())
			}
			got := reduceLiftRecords(bests, time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC))
			if len(got) != 1 {
				t.Fatalf("got %d records, want 1: %+v", len(got), got)
			}
			if got[0].Kind != tc.kind || !reflect.DeepEqual(&got[0].Record, tc.record) {
				t.Errorf("record = %s %+v, want %s %+v", got[0].Kind, got[0].Record, tc.kind, *tc.record)
			}
			if !reflect.DeepEqual(got[0].Previous, tc.previous) {
				t.Errorf("previous = %+v, want %+v", got[0].Previous, tc.previous)
			}
			if !reflect.DeepEqual(got[0].OtherBest, tc.otherBest) {
				t.Errorf("other best = %+v, want %+v", got[0].OtherBest, tc.otherBest)
			}
		})
	}
}

// A workout can hold two rows of one lift, under two names. Neither stands as
// the record the other replaced, and the planned workout id is kept.
func TestReduceLiftRecords_OwnWorkout(t *testing.T) {
	workout, planned := uuid.New(), uuid.New()
	got := reduceLiftRecords([]model.LiftWorkoutBest{
		liftRow{date: "2026-12-01", name: "bench press", entry: &benchEntry, weight: 180, reps: 5}.best(),
		liftRow{date: "2026-12-08", name: "bench press", entry: &benchEntry, workout: workout, planned: &planned, weight: 185, reps: 5}.best(),
		liftRow{date: "2026-12-08", name: "flat bench", entry: &benchEntry, workout: workout, planned: &planned, weight: 190, reps: 5}.best(),
	}, time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC))
	if len(got) != 1 {
		t.Fatalf("got %d records, want 1", len(got))
	}
	if *got[0].Record.Weight != 190 || got[0].Record.ScheduledWorkoutID == nil || *got[0].Record.ScheduledWorkoutID != planned {
		t.Errorf("record = %+v, want 190 from the planned workout", got[0].Record)
	}
	for label, set := range map[string]*model.RecordSet{"previous": got[0].Previous, "other best": got[0].OtherBest} {
		if set == nil || *set.Weight != 180 {
			t.Errorf("%s = %+v, want 180", label, set)
		}
	}
}

func TestReduceLiftRecords_Identity(t *testing.T) {
	since := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)

	t.Run("one catalog entry is one lift under any name, and a name it alone uses joins it", func(t *testing.T) {
		got := reduceLiftRecords([]model.LiftWorkoutBest{
			liftRow{date: "2026-10-01", name: "flat bench", weight: 200, reps: 1}.best(),
			liftRow{date: "2026-11-01", name: "flat bench", entry: &benchEntry, weight: 180, reps: 5}.best(),
			liftRow{date: "2026-12-01", name: "bench press", entry: &benchEntry, weight: 185, reps: 5}.best(),
		}, since)
		if len(got) != 1 {
			t.Fatalf("got %d lifts, want 1: %+v", len(got), got)
		}
		if got[0].Name != "bench press" || got[0].CatalogID == nil || *got[0].CatalogID != benchEntry ||
			!reflect.DeepEqual(got[0].Names, []string{"flat bench", "bench press"}) || *got[0].Record.Weight != 200 {
			t.Errorf("lift = %+v, want the bench entry under both names at 200", got[0])
		}
	})

	t.Run("a name used for two entries joins neither and names neither", func(t *testing.T) {
		got := reduceLiftRecords([]model.LiftWorkoutBest{
			liftRow{date: "2026-12-01", name: "press", entry: &benchEntry, weight: 185, reps: 5}.best(),
			liftRow{date: "2026-12-02", name: "press", entry: &inclineEntry, weight: 135, reps: 5}.best(),
			liftRow{date: "2026-12-03", name: "press", weight: 95, reps: 5}.best(),
		}, since)
		if len(got) != 3 {
			t.Fatalf("got %d lifts, want 3: %+v", len(got), got)
		}
		for _, l := range got {
			want := []string{}
			if l.CatalogID == nil {
				want = []string{"press"}
			}
			if !reflect.DeepEqual(l.Names, want) {
				t.Errorf("names for %+v = %v, want %v", l.CatalogID, l.Names, want)
			}
		}
	})

	t.Run("newest record first, then by name", func(t *testing.T) {
		got := reduceLiftRecords([]model.LiftWorkoutBest{
			liftRow{date: "2026-12-01", name: "squat", weight: 225, reps: 5}.best(),
			liftRow{date: "2026-12-08", name: "row", weight: 135, reps: 5}.best(),
			liftRow{date: "2026-12-08", name: "bench", weight: 185, reps: 5}.best(),
		}, since)
		names := []string{}
		for _, l := range got {
			names = append(names, l.Name)
		}
		if want := []string{"bench", "row", "squat"}; !reflect.DeepEqual(names, want) {
			t.Errorf("order = %v, want %v", names, want)
		}
	})
}

func TestReduceLiftRecords_Weeks(t *testing.T) {
	got := reduceLiftRecords([]model.LiftWorkoutBest{
		liftRow{date: "2026-11-22", name: "bench", weight: 300, reps: 1}.best(), // the Sunday before the window
		liftRow{date: "2026-11-23", name: "bench", weight: 175, reps: 5}.best(),
		liftRow{date: "2026-11-29", name: "bench", weight: 180, reps: 5}.best(), // Sunday, same week
		liftRow{date: "2026-12-07", name: "bench", weight: 185, reps: 5}.best(),
		liftRow{date: "2026-12-09", name: "bench", weight: 185, reps: 5}.best(), // a tie keeps Monday
		liftRow{date: "2026-12-10", name: "bench", reps: 20}.best(),
	}, time.Date(2026, 11, 23, 9, 30, 0, 0, time.UTC))
	week := func(start, date string, weight float64) model.LiftWeek {
		reps := 5
		return model.LiftWeek{WeekStart: start, RecordSet: model.RecordSet{Weight: &weight, Reps: &reps, Date: date}}
	}
	want := []model.LiftWeek{week("2026-11-23", "2026-11-29", 180), week("2026-12-07", "2026-12-07", 185)}
	if !reflect.DeepEqual(got[0].Weeks, want) {
		t.Errorf("weeks = %+v, want %+v", got[0].Weeks, want)
	}
}

func TestReduceLiftRecords_WeeksWithoutWeight(t *testing.T) {
	got := reduceLiftRecords([]model.LiftWorkoutBest{
		liftRow{date: "2026-11-23", name: "pull-up", reps: 10}.best(),
		liftRow{date: "2026-12-07", name: "pull-up", reps: 11}.best(),
		liftRow{date: "2026-12-09", name: "pull-up", reps: 12}.best(),
	}, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC))
	weeks := got[0].Weeks
	if len(weeks) != 2 || *weeks[0].Reps != 10 || *weeks[1].Reps != 12 || weeks[1].Date != "2026-12-09" || weeks[0].Weight != nil {
		t.Errorf("weeks = %+v, want 10 then 12 reps", weeks)
	}
}

func TestLogService_LiftRecords(t *testing.T) {
	ctx, userID := context.Background(), uuid.New()

	t.Run("reads the athlete's own lifts and returns a list, never null", func(t *testing.T) {
		var asked uuid.UUID
		repo := &MockLogDAO{LiftBestsFunc: func(_ context.Context, uid uuid.UUID) ([]model.LiftWorkoutBest, error) {
			asked = uid
			return nil, nil
		}}
		got, err := newLogSvcWith(repo, &MockTemplateDAO{}).LiftRecords(ctx, userID, "")
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("LiftRecords = %+v, %v, want an empty list", got, err)
		}
		if asked != userID {
			t.Errorf("asked for %s, want %s", asked, userID)
		}
	})

	t.Run("weeks outside 1 to 52 is refused before reading", func(t *testing.T) {
		repo := &MockLogDAO{LiftBestsFunc: func(context.Context, uuid.UUID) ([]model.LiftWorkoutBest, error) {
			t.Error("LiftBests called for invalid input")
			return nil, nil
		}}
		for _, weeks := range []string{"0", "53", "many"} {
			_, err := newLogSvcWith(repo, &MockTemplateDAO{}).LiftRecords(ctx, userID, weeks)
			var invalid *model.ValidationError
			if !errors.As(err, &invalid) || invalid.Field != "weeks" {
				t.Errorf("weeks=%q: err = %v, want a validation error for weeks", weeks, err)
			}
		}
	})

	t.Run("a read failure is returned", func(t *testing.T) {
		boom := errors.New("boom")
		repo := &MockLogDAO{LiftBestsFunc: func(context.Context, uuid.UUID) ([]model.LiftWorkoutBest, error) { return nil, boom }}
		if _, err := newLogSvcWith(repo, &MockTemplateDAO{}).LiftRecords(ctx, userID, "12"); !errors.Is(err, boom) {
			t.Errorf("err = %v, want %v", err, boom)
		}
	})
}
