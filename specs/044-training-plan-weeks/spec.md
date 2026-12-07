# Feature Specification: Week-by-week sport targets

**Feature Branch**: `feat/044-training-plan-weeks`

**Feature ID**: `gympulse-training-plan-weeks`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/070-training-plan-weeks/spec.md)

**Created**: 2026-12-07

**Status**: Approved 2026-12-07 (owner: "OK, start", after the proposal that listed these changes)

**Input**: The owner asked for a winter cycling endurance plan from December 2026 to March 2027:
a weekly template (lifting, an easy ride, volleyball, lifting with an easy spin, rest, a long ride)
in which the long ride grows about 15 minutes a week and every fourth week is a recovery week at
about 70%. They want to see each day's session, the long ride for every week, and planned against
actual ride minutes; to edit any target; to log indoor or outdoor and heart rate; and to be told
when an easy session was logged at effort 6 or more.

A program already holds sport days with a planned duration, lays them out on weekdays, and a logged
sport activity completes its session (`gympulse-planned-sport-sessions`, API spec 013). Four things
are missing on the API: a sport day's target cannot differ from week to week, a week cannot be
marked as a recovery week, a sport day cannot be marked easy, and an activity cannot say indoor or
outdoor.

Governing product rules: workspace `docs/PRODUCT.md`, "Plan versus performance", "One source of
truth per day", and "Do not use shame, guilt, or fabricated urgency".

## Changed intent

This feature changes two earlier decisions and says so here, as `docs/CONTEXT_SOURCES.md` requires:

- Spec 013 kept "planned intensity, session type" out of the plan. A sport day may now be marked
  `easy`. It is one optional word on the target; there are still no zones, intervals, or pace.
- Spec 013 said nothing computes from perceived effort. The API still computes nothing from it. The
  app may compare a logged effort with an `easy` session and show one calm note.

## Decisions

- **Week targets live on the sport unit, keyed by the week's Monday.** A unit keeps its one base
  target and may add `week_targets`: a planned duration for named weeks. A week without an entry
  uses the base target. Rejected: a second "plan → weeks → sessions" model beside programs. The
  schedule, Today, the calendar, the weekly count, and sport logging already read program units, and
  a parallel model would break "one source of truth per day".
- **Absolute weeks, not week numbers.** A program has no stored start (spec 041), and weeks are
  already named by their Monday (weeks off, spec 038). A client that shows "week 3 of 16" counts
  from the first entry.
- **A recovery week is a mark on the week entry.** `recovery: true` says that week's session is
  short on purpose. The API stores and returns it and computes nothing from it.
- **A session snapshots its week's target when it is created**, like every other target. The week
  is the one its slot date falls in, so a session moved into another week keeps its target.
- **Editing one week is a program save.** The athlete edits "any target" by changing or adding that
  week's entry, and the existing rule for saving the active program re-snapshots the planned,
  unstarted sessions. Rejected: a second route that edits one dated sport session. Two ways to set
  the same number would let a later program save silently overwrite a one-date edit.
- **Stored as one JSONB column on the unit.** The entries are read and written only together with
  their unit, at most 104 of them. Rejected: a child table, which adds row-level security, grants,
  account-deletion, and export surface for rows that are never queried on their own.
- **`intensity` is optional text with one value, `easy`**, snapshotted onto the session so history
  stays true when the unit changes later. Rejected: a boolean, which a second value would outgrow.
- **`setting` on a sport activity is `indoor` or `outdoor`, optional.** It is a display fact like
  effort and never feeds records, volume, distribution, or participation.

## User journeys

1. **Start a plan whose long ride grows.** The app saves a program whose "Long ride" unit has a base
   target and sixteen week entries. Each Saturday's session carries its own week's minutes.
2. **Change one week.** The athlete shortens week 6's long ride. The program save updates that
   week's planned session and leaves finished and missed sessions alone.
3. **Move the long ride to Sunday.** The existing move keeps the session's target.
4. **Log a ride indoors.** The activity stores `setting: "indoor"` and an average heart rate typed
   by hand.

## Requirements

- **FR-001**: Every program unit in every program response MUST carry `week_targets`, always an
  array, `[]` when the unit has none. An entry is `{ "week_start", "target_duration_minutes",
  "recovery" }`, returned oldest week first.
- **FR-002**: On write, `week_targets` MUST hold at most 104 entries; `week_start` MUST be a
  `YYYY-MM-DD` Monday and unique within the unit; `target_duration_minutes` MUST be 1–1,440;
  `recovery` defaults to `false`. Entries are allowed only on a `sport` unit. A violation is
  `422 VALIDATION_ERROR` with `details.field = "workouts"`.
- **FR-003**: `POST /api/v1/programs` MUST store the entries a unit carries; an omitted key is none.
  On `PUT /api/v1/programs/{id}`, for a unit the program already has, an omitted or `null`
  `week_targets` MUST keep the stored entries, so an older client does not erase them; `[]` clears
  them. A unit saved as `exercises` drops its entries.
- **FR-004**: A scheduled sport session created for a unit MUST snapshot, as
  `sport.target_duration_minutes`, the entry for the Monday-to-Sunday week of its slot date, or the
  unit's base target when that week has no entry. This holds for every path that creates sessions:
  the rolling fill, materialize, regenerate, plan transitions (preview and apply), and program
  saves.
- **FR-005**: Saving the active program with changed `week_targets` (or `intensity`) MUST
  re-snapshot that unit's planned, unstarted sessions dated today or later, each from its own
  week, under the existing program-save rules. Finished, missed, started, and past sessions MUST
  NOT change. A moved session MUST keep the target of its slot week.
- **FR-006**: A sport target MAY carry `intensity`, whose only value is `"easy"`. It is omitted
  when unset. Any other value is `422 VALIDATION_ERROR` with `details.field = "workouts"`. A
  scheduled sport session MUST snapshot it as `sport.intensity`.
- **FR-007**: `POST /api/v1/sport-activities` MUST accept optional `setting`, `"indoor"` or
  `"outdoor"`, for any `source`, store it, and return it when set. Any other value is
  `422 VALIDATION_ERROR` with `field: "setting"`. The data export MUST include it.
- **FR-008**: The change MUST be additive. A program without entries and an activity without
  `setting` behave and read exactly as before, apart from the new always-present `week_targets: []`.
  Starter programs, `from-starter`, `adopt-legacy`, and generated drafts produce no entries and no
  intensity.

## Non-goals

- No dated edit of a single sport session, no week numbers, no program start date, and no end date.
- No week entries for exercise workouts, and no week-by-week distance.
- No zones, intervals, pace, power, or any intensity other than `easy`.
- The API does not judge effort against intensity, and returns no flag for it.
- No edit or delete of a sport activity (still deferred, spec 013).
- No starter-catalog change: the "Winter Endurance" plan is bundled in the app and saved through
  `POST /api/v1/programs`.

## Compatibility and rollout

Additive (contract 1.24.0). Deploy the API first; migration 057 adds nullable columns and rewrites
no row. An older app ignores `week_targets`, `intensity`, and `setting`, and its program saves keep
stored week entries (FR-003). A newer app against an older API sees units without `week_targets`
and does not offer week-by-week targets.

## Acceptance

| Requirement | Evidence |
| --- | --- |
| FR-001 | `TestWeekTargetListMarshalsEmptyArray`, `TestProgramWeekTargetsRoundTrip` (integration) |
| FR-002 | `TestValidateWeekTargets`, `TestProgramCreateRejectsBadWeekTargets` |
| FR-003 | `TestKeepStoredWeekTargets`, `TestProgramReplaceKeepsOmittedWeekTargets` (integration) |
| FR-004 | `TestLayoutSessionsUseWeekTargets`, `TestFillSnapshotsWeekTargets` (integration) |
| FR-005 | `TestDiffUnitsSeesWeekTargetsAndIntensity`, `TestProgramReplaceResnapshotsWeekTargets` (integration) |
| FR-006 | `TestValidateSportIntensity`, `TestLayoutSessionsSnapshotIntensity`, `TestFillSnapshotsWeekTargets` (integration) |
| FR-007 | `TestSportActivitySetting` (service), `TestSportActivitySettingRoundTrip` (integration; it also reads the data export) |
| FR-008 | Full unit and integration suites unchanged apart from the new tests and the new key; `TestWeekTargetColumnsRefuseWhatTheAPIWouldNotSend` (integration) for the database checks |
