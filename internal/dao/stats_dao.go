package dao

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type StatsDAO interface {
	GetWeeklyCount(ctx context.Context, userID uuid.UUID, weekStart, weekEnd time.Time) (int, error)
	GetTotalWorkouts(ctx context.Context, userID uuid.UUID) (int, error)
	GetDistribution(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error)
	GetDayStreak(ctx context.Context, userID uuid.UUID) (int, error)
	GetWeeklyVolume(ctx context.Context, userID uuid.UUID, since time.Time) ([]model.WeeklyVolume, error)
}

type statsDAO struct {
	pool *pgxpool.Pool
}

func NewStatsDAO(pool *pgxpool.Pool) StatsDAO {
	return &statsDAO{pool: pool}
}

// The summary's reads. Rest days are logged intent, not workouts: they must not
// tick the weekly goal (and therefore the week streak). Neither does a sauna or
// an unlinked Apple Health import. $1 is the user; the dated reads take a range.
const (
	weeklyCountSQL = `
		SELECT COUNT(*) FROM (
		  SELECT date FROM day_logs WHERE user_id=$1 AND date BETWEEN $2 AND $3 AND type_id <> 'rest'
		  UNION
		  SELECT date FROM workout_sessions ws WHERE user_id=$1 AND date BETWEEN $2 AND $3 AND status <> 'discarded'
		    AND (status='completed' OR EXISTS (SELECT 1 FROM set_logs sl WHERE sl.workout_session_id=ws.id AND sl.completed=true))
		  UNION
		  SELECT date FROM sport_activities WHERE user_id=$1 AND date BETWEEN $2 AND $3
		    AND NOT ` + uncreditedActivitySQL + `
		) performed_days`
	performedDatesSQL = `
		SELECT date FROM day_logs WHERE user_id=$1 AND date BETWEEN $2 AND $3 AND type_id <> 'rest'
		UNION
		SELECT date FROM workout_sessions ws WHERE user_id=$1 AND date BETWEEN $2 AND $3 AND status <> 'discarded'
		  AND (status='completed' OR EXISTS (SELECT 1 FROM set_logs sl WHERE sl.workout_session_id=ws.id AND sl.completed=true))
		UNION
		SELECT date FROM sport_activities WHERE user_id=$1 AND date BETWEEN $2 AND $3
		  AND NOT ` + uncreditedActivitySQL
	totalWorkoutsSQL = `
		SELECT COUNT(*) FROM (
		  SELECT 'legacy:' || id::text AS identity FROM day_logs WHERE user_id=$1 AND type_id <> 'rest'
		  UNION ALL
		  SELECT 'session:' || id::text FROM workout_sessions ws WHERE user_id=$1 AND status <> 'discarded'
		    AND (status='completed' OR EXISTS (SELECT 1 FROM set_logs sl WHERE sl.workout_session_id=ws.id AND sl.completed=true))
		) performed_workouts`
	dayStreakSQL = `
		WITH opportunities AS (
			SELECT local_date,
			       BOOL_OR(participated) AS participated,
			       ROW_NUMBER() OVER (ORDER BY local_date DESC) AS opportunity_number
			FROM day_participation
			WHERE user_id=$1 AND scheduled_opportunity=true AND finalized_at IS NOT NULL
			GROUP BY local_date
		),
		first_miss AS (
			SELECT MIN(opportunity_number) AS opportunity_number
			FROM opportunities WHERE participated=false
		)
		SELECT COUNT(*)
		FROM opportunities, first_miss
		WHERE opportunities.participated=true
		  AND opportunities.opportunity_number < COALESCE(first_miss.opportunity_number, 9223372036854775807)`
)

// StatsSummaryRead is what the stats summary needs, read in one round trip.
type StatsSummaryRead struct {
	// WeeklyGoal is nil when the athlete has no settings row.
	WeeklyGoal     *int
	WeekCount      int
	TotalWorkouts  int
	DayStreak      int
	PerformedDates []time.Time
}

// ReadSummary reads the weekly goal, the count for weekStart..weekEnd, the
// total, the day streak, and the trained dates of datesFrom..datesTo in one
// round trip.
func (r *statsDAO) ReadSummary(ctx context.Context, userID uuid.UUID, weekStart, weekEnd, datesFrom, datesTo time.Time) (*StatsSummaryRead, error) {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT weekly_goal FROM user_settings WHERE user_id=$1`, userID)
	batch.Queue(weeklyCountSQL, userID, weekStart, weekEnd)
	batch.Queue(totalWorkoutsSQL, userID)
	batch.Queue(dayStreakSQL, userID)
	batch.Queue(performedDatesSQL, userID, datesFrom, datesTo)
	results := r.pool.SendBatch(ctx, batch)
	read, err := readStatsSummary(results)
	if closeErr := results.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("reading stats summary: %w", closeErr)
	}
	if err != nil {
		return nil, err
	}
	return read, nil
}

func readStatsSummary(results pgx.BatchResults) (*StatsSummaryRead, error) {
	read := &StatsSummaryRead{}
	var goal int
	err := results.QueryRow().Scan(&goal)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("querying weekly goal: %w", err)
	default:
		read.WeeklyGoal = &goal
	}
	if err := results.QueryRow().Scan(&read.WeekCount); err != nil {
		return nil, fmt.Errorf("counting weekly logs: %w", err)
	}
	if err := results.QueryRow().Scan(&read.TotalWorkouts); err != nil {
		return nil, fmt.Errorf("counting total workouts: %w", err)
	}
	if err := results.QueryRow().Scan(&read.DayStreak); err != nil {
		return nil, fmt.Errorf("calculating day streak: %w", err)
	}
	rows, err := results.Query()
	if err != nil {
		return nil, fmt.Errorf("querying performed dates: %w", err)
	}
	if read.PerformedDates, err = pgx.CollectRows(rows, pgx.RowTo[time.Time]); err != nil {
		return nil, fmt.Errorf("reading performed dates: %w", err)
	}
	return read, nil
}

func (r *statsDAO) GetWeeklyCount(ctx context.Context, userID uuid.UUID, weekStart, weekEnd time.Time) (int, error) {
	var count int
	// Rest days are logged intent, not workouts — they must not tick the
	// weekly goal (and therefore the week streak). Neither does a sauna or an
	// unlinked Apple Health import.
	err := r.pool.QueryRow(ctx, weeklyCountSQL,
		userID, weekStart, weekEnd,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting weekly logs: %w", err)
	}
	return count, nil
}

// PerformedDates returns each distinct date in the range on which the athlete
// trained, by the same rule as GetWeeklyCount. The week streak reads a year of
// weeks from one call instead of one call per week.
func (r *statsDAO) PerformedDates(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]time.Time, error) {
	rows, err := r.pool.Query(ctx, performedDatesSQL, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("querying performed dates: %w", err)
	}
	dates, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		return nil, fmt.Errorf("reading performed dates: %w", err)
	}
	return dates, nil
}

func (r *statsDAO) GetTotalWorkouts(ctx context.Context, userID uuid.UUID) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx, totalWorkoutsSQL,
		userID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting total workouts: %w", err)
	}
	return count, nil
}

func (r *statsDAO) GetDistribution(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT type_id, subtype_id, COUNT(*) AS count
		FROM day_logs
		WHERE user_id = $1
		GROUP BY type_id, subtype_id
		ORDER BY type_id, subtype_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying distribution: %w", err)
	}
	defer rows.Close()

	typeMap := make(map[string]*model.TypeDistribution)
	var typeOrder []string

	for rows.Next() {
		var typeID, subtypeID string
		var count int
		if err := rows.Scan(&typeID, &subtypeID, &count); err != nil {
			return nil, fmt.Errorf("scanning distribution row: %w", err)
		}

		td, ok := typeMap[typeID]
		if !ok {
			td = &model.TypeDistribution{
				TypeID:   typeID,
				Subtypes: []model.SubtypeDistribution{},
			}
			typeMap[typeID] = td
			typeOrder = append(typeOrder, typeID)
		}
		td.Count += count
		td.Subtypes = append(td.Subtypes, model.SubtypeDistribution{
			SubtypeID: subtypeID,
			Count:     count,
		})
	}

	result := make([]model.TypeDistribution, 0, len(typeOrder))
	for _, typeID := range typeOrder {
		result = append(result, *typeMap[typeID])
	}
	return result, rows.Err()
}

func (r *statsDAO) GetDayStreak(ctx context.Context, userID uuid.UUID) (int, error) {
	var count int
	err := r.pool.QueryRow(ctx, dayStreakSQL,
		userID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("calculating day streak: %w", err)
	}
	return count, nil
}

// GetWeeklyVolume returns total lifted volume per ISO week (Monday-keyed) since
// the given date, ordered oldest-first.
func (r *statsDAO) GetWeeklyVolume(ctx context.Context, userID uuid.UUID, since time.Time) ([]model.WeeklyVolume, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT to_char(date_trunc('week', performed.date), 'YYYY-MM-DD') AS week_start,
		       COALESCE(SUM(performed.actual_weight * performed.actual_reps), 0) AS volume
		FROM (
		  SELECT dl.date, sl.actual_weight, sl.actual_reps FROM set_logs sl JOIN day_logs dl ON dl.id=sl.day_log_id
		  WHERE dl.user_id=$1 AND dl.date >= $2 AND sl.completed=true
		  UNION ALL
		  SELECT ws.date, sl.actual_weight, sl.actual_reps FROM set_logs sl JOIN workout_sessions ws ON ws.id=sl.workout_session_id
		  WHERE ws.user_id=$1 AND ws.date >= $2 AND ws.status <> 'discarded' AND sl.completed=true
		) performed
		WHERE performed.actual_weight IS NOT NULL AND performed.actual_reps IS NOT NULL
		GROUP BY week_start
		ORDER BY week_start`,
		userID, since,
	)
	if err != nil {
		return nil, fmt.Errorf("querying weekly volume: %w", err)
	}
	defer rows.Close()

	volumes := []model.WeeklyVolume{}
	for rows.Next() {
		var v model.WeeklyVolume
		if err := rows.Scan(&v.WeekStart, &v.Volume); err != nil {
			return nil, fmt.Errorf("scanning weekly volume: %w", err)
		}
		volumes = append(volumes, v)
	}
	return volumes, rows.Err()
}
