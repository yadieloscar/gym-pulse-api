//go:build integration

package dao

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

func settingsStrPtr(s string) *string { return &s }

func TestSettingsDefaultsForAccountWithoutRow(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	got, err := settings.Get(f.ctx, f.userID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	want := model.UserSettings{WeightUnit: "lb", WeeklyGoal: 5, Palette: "voltLime", SavedColors: []string{}}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("Get with no row = %+v, want %+v", *got, want)
	}
	var rows int
	if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM user_settings WHERE user_id = $1`, f.userID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("Get stored %d rows, want 0", rows)
	}

	// A first write that omits the palette stores the default.
	goal := 3
	got, err = settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{WeeklyGoal: &goal})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	want = model.UserSettings{WeightUnit: "lb", WeeklyGoal: 3, Palette: "voltLime", SavedColors: []string{}}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("first Patch = %+v, want %+v", *got, want)
	}
}

func TestSettingsPaletteColumnDefaultIsVolt(t *testing.T) {
	f := newMobilityFixture(t)

	var palette string
	err := f.pool.QueryRow(f.ctx,
		`INSERT INTO user_settings (user_id, weight_unit, weekly_goal) VALUES ($1, 'kg', 4) RETURNING palette`,
		f.userID).Scan(&palette)
	if err != nil {
		t.Fatal(err)
	}
	if palette != model.DefaultUserSettings().Palette {
		t.Errorf("column default = %q, want %q", palette, model.DefaultUserSettings().Palette)
	}
}

func TestSettingsStoresEveryAcceptedPalette(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	unit, goal := "kg", 4
	if _, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{WeightUnit: &unit, WeeklyGoal: &goal}); err != nil {
		t.Fatalf("seed Patch: %v", err)
	}

	for _, palette := range []string{"irisViolet", "obsidianEmber", "abyssCerulean", "mossChartreuse", "oliveCitrine", "slateMint", "voltLime"} {
		got, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr(palette)})
		if err != nil {
			t.Fatalf("Patch(%q): %v", palette, err)
		}
		want := model.UserSettings{WeightUnit: "kg", WeeklyGoal: 4, Palette: palette, SavedColors: []string{}}
		if !reflect.DeepEqual(*got, want) {
			t.Errorf("Patch(%q) = %+v, want %+v", palette, *got, want)
		}
		read, err := settings.Get(f.ctx, f.userID)
		if err != nil {
			t.Fatalf("Get after Patch(%q): %v", palette, err)
		}
		if !reflect.DeepEqual(*read, want) {
			t.Errorf("Get after Patch(%q) = %+v, want %+v", palette, *read, want)
		}
	}

	if err := settings.Upsert(f.ctx, f.userID, &model.UserSettings{WeightUnit: "lb", WeeklyGoal: 2, Palette: "irisViolet", SavedColors: []string{}}); err != nil {
		t.Fatalf("Upsert irisViolet: %v", err)
	}
}

func TestSettingsPaletteCheckRejectsUnknownName(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	if _, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr("irisViolet")}); err != nil {
		t.Fatalf("seed Patch: %v", err)
	}
	_, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr("neonGrape")})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "user_settings_palette_check" {
		t.Fatalf("Patch(neonGrape) error = %v, want a user_settings_palette_check violation", err)
	}
	got, err := settings.Get(f.ctx, f.userID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Palette != "irisViolet" {
		t.Errorf("palette after rejected write = %q, want irisViolet", got.Palette)
	}
}

func TestSettingsCustomColorsRoundTrip(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	got, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr("irisViolet")})
	if err != nil {
		t.Fatalf("seed Patch: %v", err)
	}
	if got.CustomColors != nil {
		t.Fatalf("custom colors before a save = %+v, want nil", got.CustomColors)
	}

	dark := model.ThemeColors{Accent: "#FF4FA3", Background: "#0E1320", Surface: "#1A2233", Text: "#F4F6FB"}
	got, err = settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{CustomColors: &model.CustomColors{Active: true, Dark: &dark}})
	if err != nil {
		t.Fatalf("Patch custom colors: %v", err)
	}
	if got.Palette != "irisViolet" {
		t.Errorf("a colour-only Patch changed the palette to %q", got.Palette)
	}
	if got.CustomColors == nil || !got.CustomColors.Active || got.CustomColors.Light != nil || got.CustomColors.Dark == nil || *got.CustomColors.Dark != dark {
		t.Fatalf("Patch returned custom colors %+v", got.CustomColors)
	}

	// An update that omits the set keeps it.
	goal := 2
	if _, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{WeeklyGoal: &goal}); err != nil {
		t.Fatalf("Patch weekly goal: %v", err)
	}
	read, err := settings.Get(f.ctx, f.userID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if read.WeeklyGoal != 2 || read.CustomColors == nil || read.CustomColors.Dark == nil || *read.CustomColors.Dark != dark {
		t.Errorf("Get after an unrelated Patch = %+v (custom %+v)", *read, read.CustomColors)
	}

	// Turning it off replaces the whole value and keeps the colours.
	light := model.ThemeColors{Accent: "#A8005C", Background: "#FFFFFF", Surface: "#F3F4F8", Text: "#0E1320"}
	got, err = settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{CustomColors: &model.CustomColors{Active: false, Dark: &dark, Light: &light}})
	if err != nil {
		t.Fatalf("Patch inactive: %v", err)
	}
	if got.CustomColors == nil || got.CustomColors.Active || got.CustomColors.Light == nil || *got.CustomColors.Light != light {
		t.Errorf("Patch inactive returned %+v", got.CustomColors)
	}
}

func TestSettingsCustomColorsFirstWriteStoresDefaults(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	light := model.ThemeColors{Accent: "#A8005C", Background: "#FFFFFF", Surface: "#F3F4F8", Text: "#0E1320"}
	got, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{CustomColors: &model.CustomColors{Active: true, Light: &light}})
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if got.WeightUnit != "lb" || got.WeeklyGoal != 5 || got.Palette != "voltLime" {
		t.Errorf("first write defaults = %+v", *got)
	}
	if got.CustomColors == nil || got.CustomColors.Light == nil || *got.CustomColors.Light != light {
		t.Errorf("first write custom colors = %+v", got.CustomColors)
	}
}

func TestSettingsCustomColorsCheckRejectsNonObjects(t *testing.T) {
	f := newMobilityFixture(t)
	if _, err := NewSettingsDAO(f.pool).Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr("voltLime")}); err != nil {
		t.Fatalf("seed Patch: %v", err)
	}
	for _, value := range []string{`"#FF4FA3"`, `[1,2]`, `{"pad":"` + strings.Repeat("x", 1100) + `"}`} {
		_, err := f.pool.Exec(f.ctx, `UPDATE user_settings SET custom_colors = $2::jsonb WHERE user_id = $1`, f.userID, value)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != "user_settings_custom_colors_check" {
			t.Errorf("custom_colors %.20s: error = %v, want a user_settings_custom_colors_check violation", value, err)
		}
	}
}

func TestSettingsSavedColorsRoundTrip(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)

	got, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{Palette: settingsStrPtr("irisViolet")})
	if err != nil {
		t.Fatalf("seed Patch: %v", err)
	}
	if got.SavedColors == nil || len(got.SavedColors) != 0 {
		t.Fatalf("saved colors before a save = %#v, want an empty list", got.SavedColors)
	}
	colors := []string{"#FFE600", "#0E1320"}
	if got, err = settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{SavedColors: &colors}); err != nil || !reflect.DeepEqual(got.SavedColors, colors) {
		t.Fatalf("Patch saved colors = %v, %v", got, err)
	}
	goal := 2
	if _, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{WeeklyGoal: &goal}); err != nil {
		t.Fatalf("Patch weekly goal: %v", err)
	}
	read, err := settings.Get(f.ctx, f.userID)
	if err != nil || !reflect.DeepEqual(read.SavedColors, colors) || read.Palette != "irisViolet" {
		t.Fatalf("Get after an unrelated Patch = %+v, %v", read, err)
	}
	empty := []string{}
	if got, err = settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{SavedColors: &empty}); err != nil || len(got.SavedColors) != 0 {
		t.Errorf("Patch [] = %v, %v", got, err)
	}
}

func TestSettingsSavedColorsFirstWriteAndCheck(t *testing.T) {
	f := newMobilityFixture(t)
	settings := NewSettingsDAO(f.pool)
	colors := []string{"#A8005C"}
	got, err := settings.Patch(f.ctx, f.userID, model.UpdateUserSettingsRequest{SavedColors: &colors})
	if err != nil || got.Palette != "voltLime" || !reflect.DeepEqual(got.SavedColors, colors) {
		t.Fatalf("first write = %+v, %v", got, err)
	}
	for _, value := range []string{`{"#fff000"}`, `{"yellow"}`, `{` + strings.TrimSuffix(strings.Repeat(`"#000000",`, 25), ",") + `}`} {
		_, err := f.pool.Exec(f.ctx, `UPDATE user_settings SET saved_colors = $2::text[] WHERE user_id = $1`, f.userID, value)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != "user_settings_saved_colors_check" {
			t.Errorf("saved_colors %.24s: error = %v, want a user_settings_saved_colors_check violation", value, err)
		}
	}
}
