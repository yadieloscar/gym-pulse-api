package model

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
)

// settingsPalettes is every palette name the API accepts. irisViolet was added
// in contract 1.9.0; mossChartreuse, oliveCitrine, and slateMint are no longer
// offered by the app but older builds still send them.
var settingsPalettes = []string{
	"obsidianEmber", "abyssCerulean", "mossChartreuse", "voltLime", "oliveCitrine", "slateMint", "irisViolet",
}

func TestDefaultUserSettings(t *testing.T) {
	got := DefaultUserSettings()
	want := UserSettings{WeightUnit: "lb", WeeklyGoal: 5, Palette: "voltLime", SavedColors: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DefaultUserSettings() = %+v, want %+v", got, want)
	}
	if err := validator.New().Struct(got); err != nil {
		t.Errorf("default settings do not validate: %v", err)
	}
}

func TestSettingsPaletteValidation(t *testing.T) {
	v := validator.New()
	for _, palette := range settingsPalettes {
		if err := v.Struct(UserSettings{WeightUnit: "lb", WeeklyGoal: 5, Palette: palette}); err != nil {
			t.Errorf("UserSettings palette %q rejected: %v", palette, err)
		}
		if err := v.Struct(UpdateUserSettingsRequest{Palette: &palette}); err != nil {
			t.Errorf("UpdateUserSettingsRequest palette %q rejected: %v", palette, err)
		}
	}
	for _, palette := range []string{"neonGrape", "irisviolet", "iris", ""} {
		if err := v.Struct(UserSettings{WeightUnit: "lb", WeeklyGoal: 5, Palette: palette}); err == nil {
			t.Errorf("UserSettings palette %q accepted", palette)
		}
		if err := v.Struct(UpdateUserSettingsRequest{Palette: &palette}); err == nil {
			t.Errorf("UpdateUserSettingsRequest palette %q accepted", palette)
		}
	}
	if err := v.Struct(UpdateUserSettingsRequest{}); err != nil {
		t.Errorf("empty update rejected: %v", err)
	}
}

// TestSettingsPaletteMigration keeps the database check, the column default,
// and the request validator in step. A palette the validator accepts but the
// check rejects would surface as a 500 instead of a stored value.
func TestSettingsPaletteMigration(t *testing.T) {
	up, err := os.ReadFile("../../migrations/042_add_settings_palette_iris.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	upSQL := string(up)
	for _, palette := range settingsPalettes {
		if !strings.Contains(upSQL, "'"+palette+"'") {
			t.Errorf("migration 042 check does not allow %q", palette)
		}
	}
	if !strings.Contains(upSQL, "SET DEFAULT '"+DefaultUserSettings().Palette+"'") {
		t.Errorf("migration 042 column default does not match DefaultUserSettings palette %q", DefaultUserSettings().Palette)
	}
	if strings.Contains(upSQL, "UPDATE ") {
		t.Error("migration 042 must not rewrite stored palettes")
	}

	down, err := os.ReadFile("../../migrations/042_add_settings_palette_iris.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downSQL := string(down)
	_, check, found := strings.Cut(downSQL, "CHECK")
	if !found {
		t.Fatal("down migration has no CHECK")
	}
	if strings.Contains(check, "irisViolet") {
		t.Error("down migration must remove irisViolet from the check")
	}
	for _, palette := range settingsPalettes[:6] {
		if !strings.Contains(check, "'"+palette+"'") {
			t.Errorf("down migration check drops %q", palette)
		}
	}
	if !strings.Contains(downSQL, "WHERE palette = 'irisViolet'") || !strings.Contains(downSQL, "SET DEFAULT 'obsidianEmber'") {
		t.Error("down migration must move irisViolet rows first and restore the obsidianEmber default")
	}
}

func themeColors() *ThemeColors {
	return &ThemeColors{Accent: "#ff4fa3", Background: "#0E1320", Surface: "#1A2233", Text: "#F4F6FB"}
}

func TestCustomColorsValidation(t *testing.T) {
	v := validator.New()
	valid := []CustomColors{
		{Active: true, Dark: themeColors()},
		{Active: false, Light: themeColors()},
		{Active: true, Dark: themeColors(), Light: themeColors()},
	}
	for i, custom := range valid {
		if err := v.Struct(UpdateUserSettingsRequest{CustomColors: &custom}); err != nil {
			t.Errorf("valid custom colors %d rejected: %v", i, err)
		}
	}

	withAccent := func(accent string) CustomColors {
		colors := themeColors()
		colors.Accent = accent
		return CustomColors{Active: true, Dark: colors}
	}
	invalid := map[string]CustomColors{
		"no appearance":     {Active: true},
		"short hex":         withAccent("#F4A"),
		"hex with alpha":    withAccent("#FF4FA3FF"),
		"no hash":           withAccent("FF4FA3A"),
		"not hex":           withAccent("#GG4FA3"),
		"colour name":       withAccent("magenta"),
		"empty colour":      withAccent(""),
		"missing a colour":  {Active: true, Light: &ThemeColors{Accent: "#FF4FA3", Background: "#FFFFFF", Text: "#000000"}},
		"one bad of a pair": {Active: true, Dark: themeColors(), Light: &ThemeColors{}},
	}
	for name, custom := range invalid {
		if err := v.Struct(UpdateUserSettingsRequest{CustomColors: &custom}); err == nil {
			t.Errorf("%s: accepted %+v", name, custom)
		}
	}
}

func TestCustomColorsNormalizeUppercasesEveryColour(t *testing.T) {
	custom := CustomColors{
		Dark:  &ThemeColors{Accent: "#ff4fa3", Background: "#0e1320", Surface: "#1a2233", Text: "#f4f6fb"},
		Light: nil,
	}
	custom.Normalize()
	want := ThemeColors{Accent: "#FF4FA3", Background: "#0E1320", Surface: "#1A2233", Text: "#F4F6FB"}
	if *custom.Dark != want {
		t.Errorf("Normalize() dark = %+v, want %+v", *custom.Dark, want)
	}
}

// TestSettingsCustomColorsMigration keeps migration 055 additive: it may add
// the column and its check, and must not touch the palette or any stored row.
func TestSettingsCustomColorsMigration(t *testing.T) {
	up, err := os.ReadFile("../../migrations/055_settings_custom_colors.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	upSQL := string(up)
	if !strings.Contains(upSQL, "ADD COLUMN IF NOT EXISTS custom_colors JSONB;") {
		t.Error("migration 055 must add a nullable custom_colors JSONB column with no default")
	}
	for _, forbidden := range []string{"UPDATE ", "palette_check", "SET DEFAULT", "NOT NULL"} {
		if strings.Contains(upSQL, forbidden) {
			t.Errorf("migration 055 must stay additive, found %q", forbidden)
		}
	}
	down, err := os.ReadFile("../../migrations/055_settings_custom_colors.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DROP COLUMN IF EXISTS custom_colors") {
		t.Error("down migration must drop custom_colors")
	}
}

func TestNormalizeSavedColors(t *testing.T) {
	got := NormalizeSavedColors([]string{"#ffe600", "#0e1320", "#FFE600", "#0E1320", "#a8005c"})
	if want := []string{"#FFE600", "#0E1320", "#A8005C"}; !reflect.DeepEqual(got, want) {
		t.Errorf("NormalizeSavedColors = %v, want %v", got, want)
	}
	if got := NormalizeSavedColors(nil); got == nil || len(got) != 0 {
		t.Errorf("NormalizeSavedColors(nil) = %#v, want an empty list", got)
	}
}

func TestSettingsSavedColorsMigration(t *testing.T) {
	up, err := os.ReadFile("../../migrations/056_settings_saved_colors.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	upSQL := string(up)
	if !strings.Contains(upSQL, "ADD COLUMN IF NOT EXISTS saved_colors TEXT[] NOT NULL DEFAULT '{}';") {
		t.Error("migration 056 must add saved_colors TEXT[] with an empty default")
	}
	if !strings.Contains(upSQL, "cardinality(saved_colors) <= 24") {
		t.Errorf("migration 056 check must match MaxSavedColors (%d)", MaxSavedColors)
	}
	for _, forbidden := range []string{"UPDATE ", "palette_check", "custom_colors"} {
		if strings.Contains(upSQL, forbidden) {
			t.Errorf("migration 056 must stay additive, found %q", forbidden)
		}
	}
	down, err := os.ReadFile("../../migrations/056_settings_saved_colors.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DROP COLUMN IF EXISTS saved_colors") {
		t.Error("down migration must drop saved_colors")
	}
}
