package dao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type SettingsDAO interface {
	Get(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error)
	Upsert(ctx context.Context, userID uuid.UUID, settings *model.UserSettings) error
	Patch(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error)
}

type settingsDAO struct {
	pool *pgxpool.Pool
}

func NewSettingsDAO(pool *pgxpool.Pool) SettingsDAO {
	return &settingsDAO{pool: pool}
}

func (r *settingsDAO) Get(ctx context.Context, userID uuid.UUID) (*model.UserSettings, error) {
	s := &model.UserSettings{}
	var custom []byte
	err := r.pool.QueryRow(ctx, `
		SELECT weight_unit, weekly_goal, palette, custom_colors, saved_colors
		FROM user_settings
		WHERE user_id = $1`,
		userID,
	).Scan(&s.WeightUnit, &s.WeeklyGoal, &s.Palette, &custom, &s.SavedColors)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			defaults := model.DefaultUserSettings()
			return &defaults, nil
		}
		return nil, fmt.Errorf("querying user settings: %w", err)
	}
	if err := decodeCustomColors(custom, s); err != nil {
		return nil, err
	}
	return s, nil
}

func (r *settingsDAO) Upsert(ctx context.Context, userID uuid.UUID, settings *model.UserSettings) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO user_settings (user_id, weight_unit, weekly_goal, palette)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE
		SET weight_unit = EXCLUDED.weight_unit,
		    weekly_goal = EXCLUDED.weekly_goal,
		    palette = EXCLUDED.palette,
		    updated_at = now()`,
		userID, settings.WeightUnit, settings.WeeklyGoal, settings.Palette,
	)
	if err != nil {
		return fmt.Errorf("upserting user settings: %w", err)
	}
	return nil
}

// Patch applies only the fields present in req in one database statement. This
// prevents concurrent partial updates from reverting fields changed by another
// client between a read and a write.
func (r *settingsDAO) Patch(ctx context.Context, userID uuid.UUID, req model.UpdateUserSettingsRequest) (*model.UserSettings, error) {
	defaults := model.DefaultUserSettings()
	settings := &model.UserSettings{}
	// A nil slice is sent as NULL, which keeps the stored colour set.
	var custom []byte
	if req.CustomColors != nil {
		encoded, err := json.Marshal(req.CustomColors)
		if err != nil {
			return nil, fmt.Errorf("encoding custom colors: %w", err)
		}
		custom = encoded
	}
	// A nil list is sent as NULL, which keeps the stored saved colours.
	var saved []string
	if req.SavedColors != nil {
		saved = *req.SavedColors
	}
	var stored []byte
	err := r.pool.QueryRow(ctx, `
		INSERT INTO user_settings (user_id, weight_unit, weekly_goal, palette, custom_colors, saved_colors)
		VALUES (
		    $1,
		    COALESCE($2::text, $5::text),
		    COALESCE($3::integer, $6::integer),
		    COALESCE($4::text, $7::text),
		    $8::jsonb,
		    COALESCE($9::text[], '{}')
		)
		ON CONFLICT (user_id) DO UPDATE
		SET weight_unit = COALESCE($2::text, user_settings.weight_unit),
		    weekly_goal = COALESCE($3::integer, user_settings.weekly_goal),
		    palette = COALESCE($4::text, user_settings.palette),
		    custom_colors = COALESCE($8::jsonb, user_settings.custom_colors),
		    saved_colors = COALESCE($9::text[], user_settings.saved_colors),
		    updated_at = now()
		RETURNING weight_unit, weekly_goal, palette, custom_colors, saved_colors`,
		userID, req.WeightUnit, req.WeeklyGoal, req.Palette,
		defaults.WeightUnit, defaults.WeeklyGoal, defaults.Palette,
		custom, saved,
	).Scan(&settings.WeightUnit, &settings.WeeklyGoal, &settings.Palette, &stored, &settings.SavedColors)
	if err != nil {
		return nil, fmt.Errorf("patching user settings: %w", err)
	}
	if err := decodeCustomColors(stored, settings); err != nil {
		return nil, err
	}
	return settings, nil
}

// decodeCustomColors reads the stored colour set into settings; a NULL column
// leaves it unset.
func decodeCustomColors(raw []byte, settings *model.UserSettings) error {
	if raw == nil {
		return nil
	}
	custom := &model.CustomColors{}
	if err := json.Unmarshal(raw, custom); err != nil {
		return fmt.Errorf("decoding custom colors: %w", err)
	}
	settings.CustomColors = custom
	return nil
}
