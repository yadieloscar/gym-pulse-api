# Plan: Saved colours

**Spec**: [spec.md](spec.md)

- Migration `056_settings_saved_colors`: `TEXT[] NOT NULL DEFAULT '{}'`, check `cardinality <= 24`
  and every entry matching `#[0-9A-F]{6}`.
- `model.UserSettings.SavedColors []string` (always serialised), `UpdateUserSettingsRequest.SavedColors
  *[]string` with `omitempty,max=24,dive,len=7,hexcolor`; `NormalizeSavedColors` upper-cases and
  drops repeats in the service after validation.
- DAO `Get` and `Patch` read and write the column; `COALESCE($9::text[], ...)` keeps it when absent.
- Tests: model (normalise, migration text), handler over the real service (always present, keep,
  clear, 422 cases), DAO integration (round trip, first write, database check).
- Docs: CONTRACTS 1.23.0, DATABASE_DESIGN (497 columns), swagger regenerated, smoke step 2d.
