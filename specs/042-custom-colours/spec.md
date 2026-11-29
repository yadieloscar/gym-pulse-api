# Feature Specification: Custom colours

**Feature Branch**: `feat/custom-colours`

**Feature ID**: `gympulse-custom-colours`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/063-custom-colours/spec.md)

**Created**: 2026-11-28

**Status**: Approved in shape 2026-11-28. The owner asked to "give full customization to the user
to the apps colors. And to save the customizations", then picked from drawn options: four colours
(accent, background, cards, text), one saved set beside the built-in palettes, and a set for each
appearance with the other one made by the app.

**Input**: The athlete picks their own colours in the app. The set must be kept with the account
so it survives a reinstall and reaches another device.

Governing product rules: workspace `docs/PRODUCT.md`, "User ownership", "Privacy by design",
"Accessible by default", and the palette line under "Experience principles" as amended for this
feature.

## What exists today

`user_settings.palette` is one of seven fixed names behind a database check, read and written by
`GET` and `PUT /api/v1/settings`. A custom set cannot be expressed as a palette name.

## Decisions

- **One more settings field, not a new route.** `custom_colors` rides on the settings object the
  app already reads at launch, so applying the colours costs no extra round trip. Rejected: a
  `/theme` resource, which adds a request to every launch for one small value.
- **`palette` is left alone.** The set carries its own `active` flag. Rejected: a palette value
  `custom`. An older app build sends its whole settings object back on any change, so it would
  overwrite `custom` with the palette it fell back to and silently turn the set off; an omitted
  `custom_colors` cannot do that.
- **Omitted or `null` keeps the stored set.** Older builds never send the field, so they never
  clear it. There is no delete: "stop using it" is `active: false`, and the colours stay for later.
  The row goes with the account.
- **Four colours per appearance, at least one appearance.** The app derives every other colour and
  the missing appearance, so stored data stays valid when the app's derivation changes.
- **The server checks shape, not taste.** It accepts `#RRGGBB` only and stores upper case. Whether
  text is readable is the app's rule: it must hold when the phone is offline, and the app checks
  again before drawing, so a set written by any client cannot make the app unreadable.
- **Last write wins.** One row per athlete, the whole set replaced in one statement; no revision.
  Two devices editing colours at once keep the later save. Accepted for a cosmetic preference.
- **Not in the data export.** The export's settings section carries weight unit and weekly goal
  and has never carried the palette; colours follow the palette.

## User journeys

1. **Save a set.** The athlete saves dark colours. Every later read returns them.
2. **Change something else.** They change the weekly goal, on this build or an older one. The set
   is still there.
3. **Go back to a built-in palette.** They save the set with `active: false`. The palette shows
   and the colours are kept.
4. **A malformed set.** A set with a bad colour or no appearance is refused and nothing changes.

## Requirements

- **FR-001**: `GET /api/v1/settings` MUST always include `custom_colors`: `null` until a set is
  saved, otherwise `{ "active", "dark", "light" }` with four `#RRGGBB` colours per appearance.
- **FR-002**: `PUT /api/v1/settings` MUST accept `custom_colors`, replace the stored set with it,
  and return the full settings object with 200.
- **FR-003**: A body that omits `custom_colors` or sends `null` MUST keep the stored set, and a
  body that carries only `custom_colors` MUST keep weight unit, weekly goal, and palette.
- **FR-004**: A set with neither appearance, an appearance missing a colour, or a colour that is
  not `#` and six hex digits MUST return 422 `VALIDATION_ERROR` with `field: "body"` and store
  nothing from that request.
- **FR-005**: Colours MUST be stored and returned in upper case.
- **FR-006**: The set MUST be private to the authenticated athlete and removed with the account.
- **FR-007**: The change MUST be additive: no existing field, palette name, default, or stored row
  changes, and a client that does not know the field keeps working.

## Non-goals

- No named or multiple sets, no sharing a set, no server-side contrast rules.
- No change to the seven palette names or the default.

## Compatibility and rollout

Additive (contract 1.22.0). Deploy the API first; migration 055 adds one nullable column. An older
app ignores the new key and never clears it. A newer app against an older API sees no
`custom_colors` key and keeps the set on the device until the key appears.

## Acceptance

| Requirement | Evidence |
| --- | --- |
| FR-001 | `TestSettingsHandler_CustomColors` (explicit null, stored set), `TestSettingsCustomColorsRoundTrip` |
| FR-002 | `TestSettingsHandler_CustomColors`, `TestSettingsCustomColorsRoundTrip`, smoke step 2c |
| FR-003 | `TestSettingsHandler_CustomColors` (partial updates keep it), `TestSettingsCustomColorsRoundTrip`, `TestSettingsCustomColorsFirstWriteStoresDefaults`, smoke step 2c |
| FR-004 | `TestCustomColorsValidation`, `TestSettingsHandler_CustomColors` (422 and nothing stored), `TestSettingsService_UpdateNormalizesCustomColors`, `TestSettingsCustomColorsCheckRejectsNonObjects`, smoke step 2c |
| FR-005 | `TestCustomColorsNormalizeUppercasesEveryColour`, `TestSettingsService_UpdateNormalizesCustomColors`, `TestSettingsHandler_CustomColors` |
| FR-006 | Every settings query is scoped by the authenticated `user_id` (unchanged); the column lives on `user_settings`, which cascades from `auth.users` |
| FR-007 | `TestSettingsCustomColorsMigration`, the existing settings suites unchanged, migration round trip |
