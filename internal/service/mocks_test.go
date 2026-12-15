package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type MockProfileDAO struct {
	GetFunc           func(ctx context.Context, userID uuid.UUID) (*model.UserProfile, error)
	UpsertFunc        func(ctx context.Context, userID uuid.UUID, profile *model.UpdateProfileRequest) error
	ReplaceAvatarFunc func(ctx context.Context, userID uuid.UUID, avatarURL string) (*model.UserProfile, error)
}

func (m *MockProfileDAO) Get(ctx context.Context, userID uuid.UUID) (*model.UserProfile, error) {
	if m.GetFunc != nil {
		return m.GetFunc(ctx, userID)
	}
	return nil, nil
}

func (m *MockProfileDAO) Upsert(ctx context.Context, userID uuid.UUID, profile *model.UpdateProfileRequest) error {
	if m.UpsertFunc != nil {
		return m.UpsertFunc(ctx, userID, profile)
	}
	return nil
}

func (m *MockProfileDAO) ReplaceAvatar(ctx context.Context, userID uuid.UUID, avatarURL string) (*model.UserProfile, error) {
	if m.ReplaceAvatarFunc != nil {
		return m.ReplaceAvatarFunc(ctx, userID, avatarURL)
	}
	if m.UpsertFunc != nil {
		if err := m.UpsertFunc(ctx, userID, &model.UpdateProfileRequest{AvatarURL: &avatarURL}); err != nil {
			return nil, err
		}
	}
	var profile *model.UserProfile
	if m.GetFunc != nil {
		var err error
		profile, err = m.GetFunc(ctx, userID)
		if err != nil {
			return nil, err
		}
	}
	if profile == nil {
		profile = &model.UserProfile{ID: userID}
	}
	profile.AvatarURL = &avatarURL
	return profile, nil
}

type MockBodyWeightDAO struct {
	UpsertFunc func(ctx context.Context, userID uuid.UUID, w *model.BodyWeight) (*model.BodyWeight, error)
	ListFunc   func(ctx context.Context, userID uuid.UUID) ([]model.BodyWeight, error)
	DeleteFunc func(ctx context.Context, userID uuid.UUID, entryID uuid.UUID) error
}

func (m *MockBodyWeightDAO) Upsert(ctx context.Context, userID uuid.UUID, w *model.BodyWeight) (*model.BodyWeight, error) {
	if m.UpsertFunc != nil {
		return m.UpsertFunc(ctx, userID, w)
	}
	return nil, nil
}

func (m *MockBodyWeightDAO) List(ctx context.Context, userID uuid.UUID) ([]model.BodyWeight, error) {
	if m.ListFunc != nil {
		return m.ListFunc(ctx, userID)
	}
	return nil, nil
}

func (m *MockBodyWeightDAO) Delete(ctx context.Context, userID uuid.UUID, entryID uuid.UUID) error {
	if m.DeleteFunc != nil {
		return m.DeleteFunc(ctx, userID, entryID)
	}
	return nil
}

type MockLogDAO struct {
	ListByWeekFunc      func(ctx context.Context, userID uuid.UUID, weekStart time.Time) ([]model.DayLogSummary, error)
	GetByDateFunc       func(ctx context.Context, userID uuid.UUID, date string) (*model.DayLog, error)
	CreateFunc          func(ctx context.Context, userID uuid.UUID, l *model.DayLog) error
	CreateOnceFunc      func(ctx context.Context, userID uuid.UUID, l *model.DayLog, operationKey, requestHash string) (bool, error)
	UpdateFunc          func(ctx context.Context, userID uuid.UUID, date string, update model.DayLogUpdate) error
	DeleteFunc          func(ctx context.Context, userID uuid.UUID, date string) error
	ExerciseHistoryFunc func(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID) ([]model.ExerciseHistory, error)
	RecordSetsFunc      func(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID) ([]model.SetPerf, error)

	WeeklyHeaviestSetsFunc func(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID, since time.Time) ([]model.ExerciseProgression, error)
	ExerciseSessionsFunc   func(ctx context.Context, userID uuid.UUID, filter model.ExerciseSessionsFilter) (*model.ExerciseSessionsPage, error)
	LiftBestsFunc          func(ctx context.Context, userID uuid.UUID) ([]model.LiftWorkoutBest, error)
}

func (m *MockLogDAO) LiftBests(ctx context.Context, userID uuid.UUID) ([]model.LiftWorkoutBest, error) {
	if m.LiftBestsFunc != nil {
		return m.LiftBestsFunc(ctx, userID)
	}
	return []model.LiftWorkoutBest{}, nil
}

func (m *MockLogDAO) ExerciseSessions(ctx context.Context, userID uuid.UUID, filter model.ExerciseSessionsFilter) (*model.ExerciseSessionsPage, error) {
	if m.ExerciseSessionsFunc != nil {
		return m.ExerciseSessionsFunc(ctx, userID, filter)
	}
	return &model.ExerciseSessionsPage{Sessions: []model.ExerciseSession{}}, nil
}

func (m *MockLogDAO) ListByWeek(ctx context.Context, userID uuid.UUID, weekStart time.Time) ([]model.DayLogSummary, error) {
	if m.ListByWeekFunc != nil {
		return m.ListByWeekFunc(ctx, userID, weekStart)
	}
	return nil, nil
}

func (m *MockLogDAO) GetByDate(ctx context.Context, userID uuid.UUID, date string) (*model.DayLog, error) {
	if m.GetByDateFunc != nil {
		return m.GetByDateFunc(ctx, userID, date)
	}
	return nil, nil
}

func (m *MockLogDAO) Create(ctx context.Context, userID uuid.UUID, l *model.DayLog) error {
	if m.CreateFunc != nil {
		return m.CreateFunc(ctx, userID, l)
	}
	return nil
}

func (m *MockLogDAO) CreateOnce(ctx context.Context, userID uuid.UUID, l *model.DayLog, operationKey, requestHash string) (bool, error) {
	if m.CreateOnceFunc != nil {
		return m.CreateOnceFunc(ctx, userID, l, operationKey, requestHash)
	}
	return false, nil
}

func (m *MockLogDAO) Update(ctx context.Context, userID uuid.UUID, date string, update model.DayLogUpdate) error {
	if m.UpdateFunc != nil {
		return m.UpdateFunc(ctx, userID, date, update)
	}
	return nil
}

func (m *MockLogDAO) Delete(ctx context.Context, userID uuid.UUID, date string) error {
	if m.DeleteFunc != nil {
		return m.DeleteFunc(ctx, userID, date)
	}
	return nil
}

func (m *MockLogDAO) ExerciseHistory(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID) ([]model.ExerciseHistory, error) {
	if m.ExerciseHistoryFunc != nil {
		return m.ExerciseHistoryFunc(ctx, userID, exerciseIDs)
	}
	return []model.ExerciseHistory{}, nil
}

func (m *MockLogDAO) RecordSets(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID) ([]model.SetPerf, error) {
	if m.RecordSetsFunc != nil {
		return m.RecordSetsFunc(ctx, userID, exerciseIDs)
	}
	return []model.SetPerf{}, nil
}

func (m *MockLogDAO) WeeklyHeaviestSets(ctx context.Context, userID uuid.UUID, exerciseIDs []uuid.UUID, since time.Time) ([]model.ExerciseProgression, error) {
	if m.WeeklyHeaviestSetsFunc != nil {
		return m.WeeklyHeaviestSetsFunc(ctx, userID, exerciseIDs, since)
	}
	return []model.ExerciseProgression{}, nil
}

type MockTemplateDAO struct {
	ListFunc    func(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error)
	GetByIDFunc func(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error)
	CreateFunc  func(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error
	UpdateFunc  func(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error
	DeleteFunc  func(ctx context.Context, userID, templateID uuid.UUID) error
}

func (m *MockTemplateDAO) List(ctx context.Context, userID uuid.UUID, typeFilter, subtypeFilter string) ([]model.TemplateSummary, error) {
	if m.ListFunc != nil {
		return m.ListFunc(ctx, userID, typeFilter, subtypeFilter)
	}
	return nil, nil
}

func (m *MockTemplateDAO) GetByID(ctx context.Context, userID, templateID uuid.UUID) (*model.WorkoutTemplate, error) {
	if m.GetByIDFunc != nil {
		return m.GetByIDFunc(ctx, userID, templateID)
	}
	return nil, nil
}

func (m *MockTemplateDAO) Create(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error {
	if m.CreateFunc != nil {
		return m.CreateFunc(ctx, userID, t)
	}
	return nil
}

func (m *MockTemplateDAO) Update(ctx context.Context, userID uuid.UUID, t *model.WorkoutTemplate) error {
	if m.UpdateFunc != nil {
		return m.UpdateFunc(ctx, userID, t)
	}
	return nil
}

func (m *MockTemplateDAO) Delete(ctx context.Context, userID, templateID uuid.UUID) error {
	if m.DeleteFunc != nil {
		return m.DeleteFunc(ctx, userID, templateID)
	}
	return nil
}

type MockStatsDAO struct {
	GetWeeklyCountFunc   func(ctx context.Context, userID uuid.UUID, weekStart, weekEnd time.Time) (int, error)
	GetTotalWorkoutsFunc func(ctx context.Context, userID uuid.UUID) (int, error)
	GetDistributionFunc  func(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error)
	GetDayStreakFunc     func(ctx context.Context, userID uuid.UUID) (int, error)
	GetWeeklyVolumeFunc  func(ctx context.Context, userID uuid.UUID, since time.Time) ([]model.WeeklyVolume, error)
}

func (m *MockStatsDAO) GetWeeklyCount(ctx context.Context, userID uuid.UUID, weekStart, weekEnd time.Time) (int, error) {
	if m.GetWeeklyCountFunc != nil {
		return m.GetWeeklyCountFunc(ctx, userID, weekStart, weekEnd)
	}
	return 0, nil
}

func (m *MockStatsDAO) GetTotalWorkouts(ctx context.Context, userID uuid.UUID) (int, error) {
	if m.GetTotalWorkoutsFunc != nil {
		return m.GetTotalWorkoutsFunc(ctx, userID)
	}
	return 0, nil
}

func (m *MockStatsDAO) GetDistribution(ctx context.Context, userID uuid.UUID) ([]model.TypeDistribution, error) {
	if m.GetDistributionFunc != nil {
		return m.GetDistributionFunc(ctx, userID)
	}
	return nil, nil
}

func (m *MockStatsDAO) GetDayStreak(ctx context.Context, userID uuid.UUID) (int, error) {
	if m.GetDayStreakFunc != nil {
		return m.GetDayStreakFunc(ctx, userID)
	}
	return 0, nil
}

func (m *MockStatsDAO) GetWeeklyVolume(ctx context.Context, userID uuid.UUID, since time.Time) ([]model.WeeklyVolume, error) {
	if m.GetWeeklyVolumeFunc != nil {
		return m.GetWeeklyVolumeFunc(ctx, userID, since)
	}
	return []model.WeeklyVolume{}, nil
}

type MockSettingsDAO struct {
	GetFunc    func(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error)
	UpsertFunc func(ctx context.Context, userID uuid.UUID, settings *model.UserSettings) error
	PatchFunc  func(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error)
}

func (m *MockSettingsDAO) Patch(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error) {
	if m.PatchFunc != nil {
		return m.PatchFunc(ctx, userID, req)
	}
	settings := model.DefaultUserSettings()
	if req.WeightUnit != nil {
		settings.WeightUnit = *req.WeightUnit
	}
	if req.WeeklyGoal != nil {
		settings.WeeklyGoal = *req.WeeklyGoal
	}
	if req.Palette != nil {
		settings.Palette = *req.Palette
	}
	return &settings, nil
}

func (m *MockSettingsDAO) Get(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error) {
	if m.GetFunc != nil {
		return m.GetFunc(ctx, userID)
	}
	return nil, nil
}

func (m *MockSettingsDAO) Upsert(ctx context.Context, userID uuid.UUID, settings *model.UserSettings) error {
	if m.UpsertFunc != nil {
		return m.UpsertFunc(ctx, userID, settings)
	}
	return nil
}

type MockExerciseCatalogDAO struct {
	ListFunc func(ctx context.Context, category string) ([]model.CatalogExercise, error)
}

func (m *MockExerciseCatalogDAO) List(ctx context.Context, category string) ([]model.CatalogExercise, error) {
	if m.ListFunc != nil {
		return m.ListFunc(ctx, category)
	}
	return []model.CatalogExercise{}, nil
}

type MockPlanDAO struct {
	GetWeeklyFunc      func(ctx context.Context, userID uuid.UUID) ([]model.WeeklyPlanDay, error)
	GetOverridesFunc   func(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.PlanOverride, error)
	PutWeeklyFunc      func(ctx context.Context, userID uuid.UUID, days []model.WeeklyPlanDay) error
	UpsertOverrideFunc func(ctx context.Context, userID uuid.UUID, date string, o model.PutPlanOverrideRequest) error
	DeleteOverrideFunc func(ctx context.Context, userID uuid.UUID, date string) error
}

func (m *MockPlanDAO) GetWeekly(ctx context.Context, userID uuid.UUID) ([]model.WeeklyPlanDay, error) {
	if m.GetWeeklyFunc != nil {
		return m.GetWeeklyFunc(ctx, userID)
	}
	return []model.WeeklyPlanDay{}, nil
}

func (m *MockPlanDAO) GetOverrides(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.PlanOverride, error) {
	if m.GetOverridesFunc != nil {
		return m.GetOverridesFunc(ctx, userID, from, to)
	}
	return []model.PlanOverride{}, nil
}

func (m *MockPlanDAO) PutWeekly(ctx context.Context, userID uuid.UUID, days []model.WeeklyPlanDay) error {
	if m.PutWeeklyFunc != nil {
		return m.PutWeeklyFunc(ctx, userID, days)
	}
	return nil
}

func (m *MockPlanDAO) UpsertOverride(ctx context.Context, userID uuid.UUID, date string, o model.PutPlanOverrideRequest) error {
	if m.UpsertOverrideFunc != nil {
		return m.UpsertOverrideFunc(ctx, userID, date, o)
	}
	return nil
}

func (m *MockPlanDAO) DeleteOverride(ctx context.Context, userID uuid.UUID, date string) error {
	if m.DeleteOverrideFunc != nil {
		return m.DeleteOverrideFunc(ctx, userID, date)
	}
	return nil
}
