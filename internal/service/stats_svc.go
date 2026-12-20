package service

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

const (
	defaultVolumeWeeks = 8
	maxVolumeWeeks     = 52
)

type StatsService interface {
	GetSummary(ctx context.Context, userID uuid.UUID) (*model.StatsSummary, error)
	GetDistribution(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error)
	GetVolume(ctx context.Context, userID uuid.UUID, weeksParam string) ([]model.WeeklyVolume, error)
}

type statsService struct {
	statsRepo    dao.StatsDAO
	settingsRepo dao.SettingsDAO
}

func NewStatsService(statsRepo dao.StatsDAO, settingsRepo dao.SettingsDAO) StatsService {
	return &statsService{statsRepo: statsRepo, settingsRepo: settingsRepo}
}

// statsSummaryReader is implemented by a stats repository that reads every
// input of the summary in one round trip.
type statsSummaryReader interface {
	ReadSummary(ctx context.Context, userID uuid.UUID, weekStart, weekEnd, datesFrom, datesTo time.Time) (*dao.StatsSummaryRead, error)
}

func (s *statsService) GetSummary(ctx context.Context, userID uuid.UUID) (*model.StatsSummary, error) {
	if reader, ok := s.statsRepo.(statsSummaryReader); ok {
		return s.readSummary(ctx, userID, reader)
	}
	settings, err := s.settingsRepo.Get(ctx, userID)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	monday := model.MondayOfWeek(now)
	sunday := monday.AddDate(0, 0, 6)

	thisWeekCount, err := s.statsRepo.GetWeeklyCount(ctx, userID, monday, sunday)
	if err != nil {
		return nil, err
	}

	totalWorkouts, err := s.statsRepo.GetTotalWorkouts(ctx, userID)
	if err != nil {
		return nil, err
	}

	streak, err := s.calculateStreak(ctx, userID, settings.WeeklyGoal)
	if err != nil {
		return nil, err
	}

	dayStreak, err := s.statsRepo.GetDayStreak(ctx, userID)
	if err != nil {
		return nil, err
	}

	return &model.StatsSummary{
		ThisWeek: model.WeekProgress{
			Completed: thisWeekCount,
			Goal:      settings.WeeklyGoal,
		},
		StreakWeeks:   streak,
		StreakDays:    dayStreak,
		TotalWorkouts: totalWorkouts,
	}, nil
}

// readSummary builds the summary from one read of its inputs. The trained
// dates cover the first streak chunk, so a streak shorter than a year needs no
// other read.
func (s *statsService) readSummary(ctx context.Context, userID uuid.UUID, reader statsSummaryReader) (*model.StatsSummary, error) {
	monday := model.MondayOfWeek(time.Now())
	sunday := monday.AddDate(0, 0, 6)
	datesFrom := monday.AddDate(0, 0, -7*(streakChunkWeeks-1))
	read, err := reader.ReadSummary(ctx, userID, monday, sunday, datesFrom, sunday)
	if err != nil {
		return nil, err
	}
	goal := model.DefaultUserSettings().WeeklyGoal
	if read.WeeklyGoal != nil {
		goal = *read.WeeklyGoal
	}
	counter := s.weeklyCounter(ctx, userID)
	if lister, ok := s.statsRepo.(performedDatesLister); ok {
		counter = chunkedWeeklyCounter(ctx, userID, lister, read.PerformedDates, datesFrom)
	}
	streak, err := streakWeeks(monday, goal, counter)
	if err != nil {
		return nil, err
	}
	return &model.StatsSummary{
		ThisWeek:      model.WeekProgress{Completed: read.WeekCount, Goal: goal},
		StreakWeeks:   streak,
		StreakDays:    read.DayStreak,
		TotalWorkouts: read.TotalWorkouts,
	}, nil
}

func (s *statsService) GetDistribution(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error) {
	return s.statsRepo.GetDistribution(ctx, userID)
}

// GetVolume returns a continuous weeks-long series of weekly volume (oldest
// first), padding weeks with no logged volume to 0 so the chart has no gaps.
func (s *statsService) GetVolume(ctx context.Context, userID uuid.UUID, weeksParam string) ([]model.WeeklyVolume, error) {
	weeks := defaultVolumeWeeks
	if weeksParam != "" {
		n, err := strconv.Atoi(weeksParam)
		if err != nil || n < 1 {
			return nil, &model.ValidationError{Message: "weeks must be a positive integer", Field: "weeks"}
		}
		weeks = min(n, maxVolumeWeeks)
	}

	currentMonday := model.MondayOfWeek(time.Now())
	since := currentMonday.AddDate(0, 0, -7*(weeks-1))

	rows, err := s.statsRepo.GetWeeklyVolume(ctx, userID, since)
	if err != nil {
		return nil, err
	}
	byWeek := make(map[string]float64, len(rows))
	for _, v := range rows {
		byWeek[v.WeekStart] = v.Volume
	}

	series := make([]model.WeeklyVolume, weeks)
	for i := range weeks {
		monday := currentMonday.AddDate(0, 0, -7*(weeks-1-i))
		key := monday.Format("2006-01-02")
		series[i] = model.WeeklyVolume{WeekStart: key, Volume: byWeek[key]}
	}
	return series, nil
}

// performedDatesLister is implemented by a stats repository that can return
// every trained date of a range in one query.
type performedDatesLister interface {
	PerformedDates(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]time.Time, error)
}

// streakChunkWeeks is how many weeks one query covers. A longer streak reads
// another chunk.
const streakChunkWeeks = 52

func (s *statsService) calculateStreak(ctx context.Context, userID uuid.UUID, goal int) (int, error) {
	return streakWeeks(model.MondayOfWeek(time.Now()), goal, s.weeklyCounter(ctx, userID))
}

// streakWeeks counts the weeks on target back from currentMonday: this week
// counts once it has a training day, and each earlier week must meet goal.
func streakWeeks(currentMonday time.Time, goal int, weekCount func(monday time.Time) (int, error)) (int, error) {
	streak := 0
	checkWeek := currentMonday

	for {
		count, err := weekCount(checkWeek)
		if err != nil {
			return 0, err
		}

		if checkWeek.Equal(currentMonday) {
			// Current week: grace period.
			if count > 0 {
				streak++
			}
			// Move to previous week regardless.
			checkWeek = checkWeek.AddDate(0, 0, -7)
			continue
		}

		// Past weeks: must meet goal.
		if count >= goal {
			streak++
			checkWeek = checkWeek.AddDate(0, 0, -7)
		} else {
			break
		}
	}

	return streak, nil
}

// weeklyCounter returns how many days the athlete trained in the week that
// starts on a given Monday. It reads a year of weeks per database round trip
// when the repository supports it; the streak used to cost one round trip
// per week.
func (s *statsService) weeklyCounter(ctx context.Context, userID uuid.UUID) func(monday time.Time) (int, error) {
	lister, ok := s.statsRepo.(performedDatesLister)
	if !ok {
		return func(monday time.Time) (int, error) {
			return s.statsRepo.GetWeeklyCount(ctx, userID, monday, monday.AddDate(0, 0, 6))
		}
	}
	return chunkedWeeklyCounter(ctx, userID, lister, nil, time.Time{})
}

// chunkedWeeklyCounter counts a week's training days from trained dates read
// a year at a time. seed holds the dates already read from seedFrom on; a
// zero seedFrom means nothing was read yet.
func chunkedWeeklyCounter(ctx context.Context, userID uuid.UUID, lister performedDatesLister, seed []time.Time, seedFrom time.Time) func(monday time.Time) (int, error) {
	const day = "2006-01-02"
	counts := map[string]int{}
	for _, date := range seed {
		counts[model.MondayOfWeek(date).Format(day)]++
	}
	loadedFrom := seedFrom
	return func(monday time.Time) (int, error) {
		if loadedFrom.IsZero() || monday.Before(loadedFrom) {
			from := monday.AddDate(0, 0, -7*(streakChunkWeeks-1))
			dates, err := lister.PerformedDates(ctx, userID, from, monday.AddDate(0, 0, 6))
			if err != nil {
				return 0, err
			}
			for _, date := range dates {
				counts[model.MondayOfWeek(date).Format(day)]++
			}
			loadedFrom = from
		}
		return counts[monday.Format(day)], nil
	}
}
