# Feature Specification: Personal records

**Feature Branch**: `spec/047-personal-records`

**Feature ID**: `gympulse-personal-records`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/076-personal-records/spec.md),
which owns the gap, the rules for what a record is (D1 to D8), and the layouts.

**Created**: 2026-12-15

**Status**: Approved 2026-12-15. The owner picked layout A (one Records page) and all of its rules.
Contract 1.27.0, no migration.

**Input**: Give the app every lift's record, counting program work and lifts without weight.

## What exists, and what is missing

| Read | Why it is not enough |
| --- | --- |
| `GET /exercises/records?ids` | Matches `set_logs.exercise_id` only, which is null on every required set of a program workout. Requires a weight. Returns an estimate. At most 100 ids, which the caller must already know |
| `GET /exercises/progression?ids&weeks` | Same match, same weight requirement |
| Both of the above | A saved-workout edit deletes and re-inserts its exercises, which nulls `exercise_id` on past sets, so the lift loses its record and its trend |
| `GET /exercises/sessions` | Right match and right heaviest set, but one lift per request and no best for reps or holds |

## Decisions

- **One new read of every lift's record.** The finish screen, Progress, and a Records page need the
  same answer, and one answer can be kept on the device for a finish with no connection.
- **Existing reads keep their behavior.** Older apps use them, estimates included.
- **Nothing is stored.** A record is worked out from set logs, so corrections, deletions, and imports
  are right without upkeep. No migration is expected; the plan must confirm the cost of reading an
  imported history of several thousand sets.
- **A lift is identified as in spec 039** (saved exercise, catalog exercise, or name), with each set
  in exactly one lift. A saved exercise's name never changes in place, so the name covers it. Sets of
  one catalog exercise are one lift, whatever name they were logged under. A set with no catalog
  exercise joins the one its name is used for; when that name is used for two, or for none, the name
  is the lift.

## User journeys

1. The app asks once and learns the record of every lift the athlete has done.
2. The app judges a finished workout against every other workout, with or without a connection.

## Requirements

- **FR-001**: An authenticated read MUST return, for each lift with at least one countable set, the
  lift's name and identities, its record, the record's date, and the record it replaced with that
  date, or null when the first mark was never beaten.
- **FR-002**: A countable set is completed, is strength and not cardio, and has reps above zero or a
  duration above zero. Sources are day logs and workout sessions that are not discarded: planned,
  added, off-plan, and imported sets alike.
- **FR-003**: The kind of record MUST be weight when the lift has any countable set with a weight
  above zero and reps; otherwise reps when any set has reps; otherwise time.
- **FR-004**: Better means heavier, then more reps at the same weight; or more reps; or longer. Equal
  is not better, so the earliest date keeps the record. No estimate is returned.
- **FR-005**: The replaced record MUST be the best set from before the record's own workout, so two
  improving sets in one workout do not read as a record replacing itself.
- **FR-006**: The caller MUST be able to leave one of their own workouts out, from one answer it can
  keep on the device: each record names the planned workout it came from, and carries the best set
  from outside that workout.
- **FR-007**: A lift MUST appear once, and its weighted record MUST equal `heaviest` from
  `/exercises/sessions` asked with the identities the record returns. For that, the sessions read
  MUST accept more than one name.
- **FR-008**: The app MUST be able to get the weekly best sets Progress shows for lifts done in
  program workouts too, without changing what `/exercises/progression` answers today for the same
  request.
- **FR-009**: Only the authenticated athlete's sets are read.
- **FR-010**: Additive contract change, documented in `docs/CONTRACTS.md`. Stretching, Knee Kit
  checklists, sauna, and sport never appear.

## Non-goals

- Storing records, notifying, or suggesting a next weight.
- Changing or removing the estimate in `/exercises/records`.
- A log of every time a record was beaten (layout C, not picked).

## Success criteria

- **SC-001**: A lift done planned, off-plan, and by import returns one record, from the best of all.
- **SC-002**: Integration tests cover each kind, ties, first marks, the left-out workout, discarded
  sessions, and another athlete's data.
- **SC-003**: One request answers for every lift.

## Compatibility and rollout

Ships and deploys before the app, as contract 1.27.0. Additive: one new route, and a repeatable
`name` on `/exercises/sessions`, where one name answers as before.

## Known limit

When one name is used for two catalog exercises, a lift known only by that name can show a different
best on its History page, which matches the name under both.
