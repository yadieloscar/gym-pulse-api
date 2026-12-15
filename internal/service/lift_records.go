package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// LiftRecords returns the record of every strength lift the athlete has done,
// newest record first, from planned, off-plan, and imported workouts alike.
// Each weighted lift also carries its heaviest set per week for the current
// week and the weeks-1 before it, the window of ExerciseProgression.
func (s *logService) LiftRecords(ctx context.Context, userID uuid.UUID, weeksParam string) ([]model.LiftRecord, error) {
	weeks, err := parseProgressionWeeks(weeksParam)
	if err != nil {
		return nil, err
	}
	bests, err := s.repo.LiftBests(ctx, userID)
	if err != nil {
		return nil, err
	}
	return reduceLiftRecords(bests, progressionSince(weeks)), nil
}

// lift is one lift's workouts, oldest first, with the names that identify it.
type lift struct {
	catalogID *uuid.UUID
	names     []string
	bests     []model.LiftWorkoutBest
}

// reduceLiftRecords turns one row per lift name and workout, oldest first,
// into one record per lift. Weekly sets start at since.
func reduceLiftRecords(bests []model.LiftWorkoutBest, since time.Time) []model.LiftRecord {
	records := []model.LiftRecord{}
	for _, l := range groupLifts(bests) {
		if record, ok := l.record(since.Format(time.DateOnly)); ok {
			records = append(records, record)
		}
	}
	slices.SortStableFunc(records, func(a, b model.LiftRecord) int {
		if c := strings.Compare(b.Record.Date, a.Record.Date); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return records
}

// groupLifts puts every row in exactly one lift. Rows of one catalog entry
// are one lift whatever name they were logged under. A row with no catalog
// entry joins the entry its name is used for, when there is exactly one;
// otherwise its name is the lift.
func groupLifts(bests []model.LiftWorkoutBest) []*lift {
	entries := map[string][]uuid.UUID{}
	for i := range bests {
		if id := bests[i].CatalogID; id != nil && !slices.Contains(entries[bests[i].NameKey], *id) {
			entries[bests[i].NameKey] = append(entries[bests[i].NameKey], *id)
		}
	}

	type key struct {
		catalogID uuid.UUID
		name      string
	}
	byKey := map[key]*lift{}
	lifts := []*lift{}
	for i := range bests {
		b := bests[i]
		catalogID := b.CatalogID
		if used := entries[b.NameKey]; catalogID == nil && len(used) == 1 {
			catalogID = &used[0]
		}
		k := key{name: b.NameKey}
		if catalogID != nil {
			k = key{catalogID: *catalogID}
		}
		l, ok := byKey[k]
		if !ok {
			l = &lift{catalogID: catalogID, names: []string{}}
			byKey[k] = l
			lifts = append(lifts, l)
		}
		// A name shared by two catalog entries would bring the other's sets
		// into this lift's history, so only its entry identifies it. The
		// history read takes a limited number of names.
		shared := catalogID != nil && len(entries[b.NameKey]) > 1
		if !shared && len(l.names) < maxExerciseNames && !slices.Contains(l.names, b.NameKey) {
			l.names = append(l.names, b.NameKey)
		}
		l.bests = append(l.bests, b)
	}
	return lifts
}

// kind is weight once any set had weight, otherwise reps, otherwise time.
func (l *lift) kind() model.RecordKind {
	kind := model.RecordTime
	for i := range l.bests {
		if l.bests[i].Weight != nil {
			return model.RecordWeight
		}
		if l.bests[i].Reps != nil {
			kind = model.RecordReps
		}
	}
	return kind
}

func (l *lift) record(since string) (model.LiftRecord, bool) {
	kind := l.kind()
	holder := l.best(kind, func(model.LiftWorkoutBest) bool { return true })
	if holder == nil {
		return model.LiftRecord{}, false
	}
	record := model.LiftRecord{
		Name:      l.bests[len(l.bests)-1].Name,
		CatalogID: l.catalogID,
		Names:     l.names,
		Kind:      kind,
		Record:    recordSet(kind, *holder),
		Weeks:     []model.ProgressionWeek{},
	}
	if b := l.best(kind, func(b model.LiftWorkoutBest) bool { return b.Date < holder.Date }); b != nil {
		set := recordSet(kind, *b)
		record.Previous = &set
	}
	if b := l.best(kind, func(b model.LiftWorkoutBest) bool { return b.WorkoutID != holder.WorkoutID }); b != nil {
		set := recordSet(kind, *b)
		record.OtherBest = &set
	}
	if kind == model.RecordWeight {
		record.Weeks = l.weeks(since)
	}
	return record, true
}

// best returns the best row that keep allows, or nil. Equal is not better, so
// the earliest day keeps a record.
func (l *lift) best(kind model.RecordKind, keep func(model.LiftWorkoutBest) bool) *model.LiftWorkoutBest {
	var best *model.LiftWorkoutBest
	for i := range l.bests {
		b := &l.bests[i]
		if measured(kind, *b) && keep(*b) && (best == nil || better(kind, *b, *best)) {
			best = b
		}
	}
	return best
}

// weeks returns the heaviest set of each Monday-start week from since on.
func (l *lift) weeks(since string) []model.ProgressionWeek {
	weeks := []model.ProgressionWeek{}
	var held *model.LiftWorkoutBest
	for i := range l.bests {
		b := &l.bests[i]
		if b.Weight == nil || b.Date < since {
			continue
		}
		day, err := time.Parse(time.DateOnly, b.Date)
		if err != nil {
			continue
		}
		week := model.ProgressionWeek{
			WeekStart: model.MondayOfWeek(day).Format(time.DateOnly),
			MaxWeight: *b.Weight, MaxWeightReps: *b.WeightReps, Date: b.Date,
		}
		switch last := len(weeks) - 1; {
		case last < 0 || weeks[last].WeekStart != week.WeekStart:
			weeks = append(weeks, week)
			held = b
		case better(model.RecordWeight, *b, *held):
			weeks[last] = week
			held = b
		}
	}
	return weeks
}

func measured(kind model.RecordKind, b model.LiftWorkoutBest) bool {
	switch kind {
	case model.RecordWeight:
		return b.Weight != nil && b.WeightReps != nil
	case model.RecordReps:
		return b.Reps != nil
	default:
		return b.Seconds != nil
	}
}

// better reports whether a beats b; both must be measured in kind.
func better(kind model.RecordKind, a, b model.LiftWorkoutBest) bool {
	switch kind {
	case model.RecordWeight:
		return *a.Weight > *b.Weight || (*a.Weight == *b.Weight && *a.WeightReps > *b.WeightReps)
	case model.RecordReps:
		return *a.Reps > *b.Reps
	default:
		return *a.Seconds > *b.Seconds
	}
}

func recordSet(kind model.RecordKind, b model.LiftWorkoutBest) model.RecordSet {
	set := model.RecordSet{Date: b.Date, ScheduledWorkoutID: b.ScheduledWorkoutID}
	switch kind {
	case model.RecordWeight:
		set.Weight, set.Reps = b.Weight, b.WeightReps
	case model.RecordReps:
		set.Reps = b.Reps
	default:
		set.DurationSeconds = b.Seconds
	}
	return set
}
