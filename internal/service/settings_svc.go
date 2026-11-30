package service

import (
	"context"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type SettingsService interface {
	Get(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error)
	Update(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error)
}

type settingsService struct {
	repo      dao.SettingsDAO
	validator *validator.Validate
}

func NewSettingsService(repo dao.SettingsDAO, v *validator.Validate) SettingsService {
	return &settingsService{repo: repo, validator: v}
}

func (s *settingsService) Get(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error) {
	return s.repo.Get(ctx, userID)
}

func (s *settingsService) Update(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid settings", Field: "body"}
	}
	if req.CustomColors != nil {
		req.CustomColors.Normalize()
	}
	if req.SavedColors != nil {
		normalized := model.NormalizeSavedColors(*req.SavedColors)
		req.SavedColors = &normalized
	}

	return s.repo.Patch(ctx, userID, req)
}
