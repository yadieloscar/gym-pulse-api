# Feature Specification: Saved colours

**Feature Branch**: `feat/saved-colours`

**Feature ID**: `gympulse-saved-colours`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/066-saved-colours/spec.md)

**Created**: 2026-11-30

**Status**: Approved 2026-11-30. After using custom colours (spec 042), the owner asked to "save
any colors we need as presets to mix and match more easier", then chose: "I want to save like
normal colors to then use when constructing the presets".

**Builds on**: `specs/042-custom-colours` (contract 1.22.0).

## What exists today

`user_settings` stores one colour set (`custom_colors`). The athlete cannot keep colours they like
to reuse in another slot or appearance.

## Decisions

- **One more settings field, not a new route.** `saved_colors` rides on the settings object, like
  `custom_colors`, so the app reads it in the request it already makes.
- **A list of colours, nothing else.** No names, no grouping. Order is the order saved.
- **At most 24.** Enough for a working palette; small enough for one row of swatches to scroll.
- **The list is replaced whole.** The app owns the order and sends the full list; `null` or a
  missing key keeps it, `[]` clears it.

## Requirements

- **FR-001**: `GET /api/v1/settings` MUST always carry `saved_colors`, `[]` until a save.
- **FR-002**: `PUT /api/v1/settings` MUST accept `saved_colors` and replace the stored list. An
  omitted or `null` value MUST keep it.
- **FR-003**: More than 24 entries, or an entry that is not `#` and six hex digits, MUST be
  `422 VALIDATION_ERROR` with `details.field = "body"`, storing nothing.
- **FR-004**: Colours MUST be stored upper case; a repeat MUST be dropped, keeping the first.
- **FR-005**: A first write with only `saved_colors` MUST store the defaults for the rest.
- **FR-006**: Migration 056 MUST be additive (`saved_colors TEXT[] NOT NULL DEFAULT '{}'`) with a
  check backstop on length and format; the down migration drops it.

## Compatibility and rollout

Contract 1.23.0, additive. Deploy before the app build that sends `saved_colors`. Older apps omit
the field and keep the list. The app keeps saved colours on the device against an older API.
