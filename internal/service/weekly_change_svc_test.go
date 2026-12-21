package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// weeklyChangeStore records what the service hands the DAO.
type weeklyChangeStore struct {
	timezone string
	err      error
	listed   [2]string
	kinds    []string
	records  []model.IdempotencyRecord
	undone   uuid.UUID
}

func (s *weeklyChangeStore) Timezone(context.Context, uuid.UUID) (string, error) {
	return s.timezone, s.err
}

func (s *weeklyChangeStore) List(_ context.Context, _ uuid.UUID, from, to string, kinds []string) ([]model.WeeklyChange, error) {
	s.listed, s.kinds = [2]string{from, to}, kinds
	return []model.WeeklyChange{}, s.err
}

func (s *weeklyChangeStore) Answer(_ context.Context, _ uuid.UUID, _ model.AnswerWeeklyChangesRequest, _ time.Time, record model.IdempotencyRecord) (*model.WeeklyChangesResponse, error) {
	s.records = append(s.records, record)
	return &model.WeeklyChangesResponse{WeeklyChanges: []model.WeeklyChange{}}, nil
}

func (s *weeklyChangeStore) Undo(_ context.Context, _, changeID uuid.UUID, _ int64, _ time.Time, record model.IdempotencyRecord) (*model.WeeklyChange, error) {
	s.undone = changeID
	s.records = append(s.records, record)
	return &model.WeeklyChange{ID: changeID}, nil
}

func weeklyChangeServiceAt(store *weeklyChangeStore, now time.Time) *weeklyChangeService {
	return &weeklyChangeService{changes: store, validator: validator.New(), now: func() time.Time { return now }}
}

func answerFor(week string) model.AnswerWeeklyChangesRequest {
	from, to := 185.0, 190.0
	return model.AnswerWeeklyChangesRequest{OperationKey: "key", WeekStart: week, Changes: []model.WeeklyChangeAnswer{{
		Kind: model.WeeklyChangeKindLiftTarget, Answer: model.WeeklyChangeAccepted, ProgramExerciseID: uuid.New(),
		From: model.LiftTarget{TargetReps: 5, TargetWeight: &from}, To: model.LiftTarget{TargetReps: 5, TargetWeight: &to},
	}}}
}

// 2026-12-21 02:00 UTC is still Sunday 12-20 in New York, so the athlete's
// current week starts on 12-14.
var sundayNight = time.Date(2026, 12, 21, 2, 0, 0, 0, time.UTC)

func TestWeeklyChangeAnswerWeek(t *testing.T) {
	for week, field := range map[string]string{
		"2026-12-14": "", "2026-12-21": "",
		"2026-12-07": "week_start", "2026-12-28": "week_start", "2026-12-15": "week_start", "soon": "week_start",
	} {
		store := &weeklyChangeStore{timezone: "America/New_York"}
		_, err := weeklyChangeServiceAt(store, sundayNight).Answer(t.Context(), uuid.New(), answerFor(week))
		if field == "" {
			if err != nil || len(store.records) != 1 {
				t.Errorf("week %s: err = %v, calls = %d", week, err, len(store.records))
			}
			continue
		}
		if got := validationField(t, err); got != field || len(store.records) != 0 {
			t.Errorf("week %s: field = %s, calls = %d", week, got, len(store.records))
		}
	}
}

func TestWeeklyChangeAnswerRefusals(t *testing.T) {
	empty := answerFor("2026-12-14")
	empty.Changes = nil
	if _, err := weeklyChangeServiceAt(&weeklyChangeStore{}, sundayNight).Answer(t.Context(), uuid.New(), empty); validationField(t, err) != "changes" {
		t.Errorf("err = %v", err)
	}
	if _, err := weeklyChangeServiceAt(&weeklyChangeStore{timezone: "Nowhere/Here"}, sundayNight).Answer(t.Context(), uuid.New(), answerFor("2026-12-14")); validationField(t, err) != "timezone" {
		t.Errorf("err = %v", err)
	}
	broken := errors.New("database is away")
	if _, err := weeklyChangeServiceAt(&weeklyChangeStore{err: broken}, sundayNight).Answer(t.Context(), uuid.New(), answerFor("2026-12-14")); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}
}

func TestWeeklyChangeRequestHash(t *testing.T) {
	store := &weeklyChangeStore{}
	svc := weeklyChangeServiceAt(store, sundayNight)
	request := answerFor("2026-12-21")
	for range 2 {
		if _, err := svc.Answer(t.Context(), uuid.New(), request); err != nil {
			t.Fatal(err)
		}
	}
	request.Changes[0].Answer = model.WeeklyChangeSkipped
	if _, err := svc.Answer(t.Context(), uuid.New(), request); err != nil {
		t.Fatal(err)
	}
	first, second, other := store.records[0], store.records[1], store.records[2]
	if first.RequestHash != second.RequestHash || first.RequestHash == other.RequestHash || first.Scope != "weekly-changes/answer" || first.OperationKey != "key" {
		t.Fatalf("records = %+v", store.records)
	}
}

func TestWeeklyChangeUndo(t *testing.T) {
	store := &weeklyChangeStore{}
	svc := weeklyChangeServiceAt(store, sundayNight)
	id := uuid.New()
	if _, err := svc.Undo(t.Context(), uuid.New(), id, model.UndoWeeklyChangeRequest{OperationKey: "k"}); validationField(t, err) != "body" {
		t.Fatalf("err = %v", err)
	}
	if _, err := svc.Undo(t.Context(), uuid.New(), id, model.UndoWeeklyChangeRequest{OperationKey: "k", ExpectedRevision: 1}); err != nil || store.undone != id || store.records[0].Scope != "weekly-changes/undo" {
		t.Fatalf("err = %v, store = %+v", err, store)
	}
}

func TestWeeklyChangeList(t *testing.T) {
	store := &weeklyChangeStore{}
	svc := weeklyChangeServiceAt(store, sundayNight)
	got, err := svc.List(t.Context(), uuid.New(), "2026-01-01", "2026-12-31", "")
	if err != nil || got.WeeklyChanges == nil || store.listed != [2]string{"2026-01-01", "2026-12-31"} {
		t.Fatalf("got = %+v, err = %v, listed = %v", got, err, store.listed)
	}
	// An app older than contract 1.29.0 names no kinds and reads lifts only.
	if !slices.Equal(store.kinds, []string{"lift_target"}) || !slices.Equal(got.Kinds, []string{"lift_target", "lighter_week"}) {
		t.Fatalf("asked for %v, told %v", store.kinds, got.Kinds)
	}
	if _, err := svc.List(t.Context(), uuid.New(), "2026-01-01", "2026-12-31", "lift_target,lighter_week"); err != nil || !slices.Equal(store.kinds, []string{"lift_target", "lighter_week"}) {
		t.Fatalf("err = %v, asked for %v", err, store.kinds)
	}
	if _, err := svc.List(t.Context(), uuid.New(), "2026-01-01", "2026-12-31", "lift_target,move"); validationField(t, err) != "kinds" {
		t.Fatalf("err = %v", err)
	}
	for _, tc := range []struct{ from, to, field string }{
		{"", "2026-12-31", "from"}, {"2026-01-01", "x", "to"}, {"2026-02-01", "2026-01-01", "to"}, {"2025-01-01", "2026-12-31", "range"},
	} {
		if _, err := svc.List(t.Context(), uuid.New(), tc.from, tc.to, ""); validationField(t, err) != tc.field {
			t.Errorf("%s..%s: err = %v, want field %s", tc.from, tc.to, err, tc.field)
		}
	}
	store.err = errors.New("database is away")
	if _, err := svc.List(t.Context(), uuid.New(), "2026-01-01", "2026-12-31", ""); !errors.Is(err, store.err) {
		t.Errorf("err = %v", err)
	}
}

func TestWeeklyChangeLighterWeekReachesTheStore(t *testing.T) {
	store := &weeklyChangeStore{timezone: "America/New_York"}
	svc := weeklyChangeServiceAt(store, sundayNight)
	lighter := model.AnswerWeeklyChangesRequest{OperationKey: "key", WeekStart: "2026-12-21", Changes: []model.WeeklyChangeAnswer{{
		Kind: model.WeeklyChangeKindLighterWeek, Answer: model.WeeklyChangeAccepted,
		Workouts: []model.LighterWorkoutAnswer{{ScheduledWorkoutID: uuid.New(), ExpectedRevision: 1, Exercises: []model.LighterExerciseAnswer{{ExerciseOrder: 1, Sets: 3, Keep: 2}}}},
	}}}
	if _, err := svc.Answer(t.Context(), uuid.New(), lighter); err != nil || len(store.records) != 1 {
		t.Fatalf("err = %v, calls = %d", err, len(store.records))
	}
	// Another number of sets kept is another request.
	lighter.Changes[0].Workouts[0].Exercises[0].Keep = 1
	lighter.Changes[0].Workouts[0].Exercises[0].Sets = 2
	if _, err := svc.Answer(t.Context(), uuid.New(), lighter); err != nil || store.records[0].RequestHash == store.records[1].RequestHash {
		t.Fatalf("err = %v, records = %+v", err, store.records)
	}
	lighter.Changes[0].Workouts[0].Exercises[0].Keep = 2
	if _, err := svc.Answer(t.Context(), uuid.New(), lighter); validationField(t, err) != "keep" || len(store.records) != 2 {
		t.Fatalf("err = %v, calls = %d", err, len(store.records))
	}
}
