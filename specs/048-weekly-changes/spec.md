# Feature Specification: Store and apply the weekly changes an athlete accepts

**Feature Branch**: `spec/048-weekly-adjustments`

**Feature ID**: `gympulse-weekly-changes`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/077-weekly-changes/spec.md)

**Created**: 2026-12-15

**Status**: Approved 2026-12-15 (layout A, two full workouts, rules on the phone). Part 1 in build.

**Input**: the app proposes changes to the coming week and the athlete accepts or skips each one.
The app works the proposals out on the phone, because readiness and strain never leave it. The API
has to apply accepted changes to the week safely, remember the answer, and undo it.

## Why existing routes are not enough

| Need | Existing route | Gap |
| --- | --- | --- |
| New weight for a lift this week | `PATCH /scheduled-workouts/{id}/sets/{set_id}/target` | One request per set. Four lifts over two days is over 20 requests, and half of them can fail. |
| New weight from now on | `PUT /programs/{id}` | Replaces the whole program and re-lays every changed unit, which also erases targets the athlete edited for one date. |
| Skipped stays skipped, and Undo | none | Neither the answer nor the earlier values are kept. |
| Move a workout (part 3) | `POST /scheduled-workouts/{id}/move` | None. Part 3 uses it as it is. |

## Decisions

- **The API does not decide anything.** It holds no rule, threshold, or reason. The client names the
  lift, the earlier values it saw, and the new ones.
- **No health data, in any form.** There is no field for a reason or a score. A field the
  contract does not name is ignored, as on every other route, and is never stored or logged.
- **The week is changed, and the program only where it names a value.** A program exercise with a
  weight gets the new weight; one without stays null, so later weeks open at what was last lifted.
- **One table, one row per change**, holding the earlier values. Rejected: a JSON column on the
  program, because the answer must outlive a program edit and belongs in the data export.
- **All or nothing per request.**

## Contract (part 1)

Additive. Contract number and migration are the next free ones when built: spec 047 uses 1.27.0, so
1.28.0 and migration 062 are expected.

### `POST /api/v1/weekly-changes`

```json
{
  "operation_key": "weekly-2026-12-21-ab12", "week_start": "2026-12-21",
  "changes": [{
    "kind": "lift_target", "answer": "accepted",
    "program_exercise_id": "<uuid>",
    "from": { "target_reps": 5, "target_weight": null },
    "to":   { "target_reps": 5, "target_weight": 190 }
  }]
}
```

Response 201: `{ "weekly_changes": [WeeklyChange] }`, where a `WeeklyChange` has `id`, `week_start`,
`kind`, `status` (`accepted`, `skipped`, `undone`), `program_workout_id`, `program_exercise_id`,
`catalog_id`, `exercise_name`, `from`, `to`, `revision`, `created_at`, and `updated_at`. The client
reads the schedule and the program again after a change; repeating them here would cost two more
database trips per workout.

### `GET /api/v1/weekly-changes?from=YYYY-MM-DD&to=YYYY-MM-DD`

`{ "weekly_changes": [WeeklyChange] }` for weeks starting in the range, oldest first, `[]` when none.
Both bounds required, at most 366 days.

### `POST /api/v1/weekly-changes/{id}/undo`

`{ "operation_key": "...", "expected_revision": 1 }`. Response 200: the change, now `undone`.

## Requirements

- **FR-001**: Every route MUST be scoped to the signed-in athlete. Foreign and missing ids give the
  same 404.
- **FR-002**: `week_start` MUST be the Monday of the current or next week in the training timezone.
- **FR-003**: Accepting MUST change, in one transaction, the unchecked sets of that exercise in the
  week's `planned`, unstarted workouts dated today or later, and raise each workout's `revision`.
- **FR-004**: `from` MUST equal the program exercise and every open set of it in the week's unstarted
  workouts. A difference means the athlete edited the program or one date. The request MUST then
  change nothing and answer `409 WEEKLY_CHANGE_CONFLICT` with `details.reason: "target_changed"`.
- **FR-005**: The answer MUST be the same 409 with `already_started` when a workout of the week with
  the exercise has started, and with `not_planned` when no unstarted workout of the week holds it.
- **FR-006**: The program exercise MUST take the new weight only if it has one, and the new reps when
  they differ. The program's `revision` increases when it changes. Workouts of later weeks that are
  already laid out MUST follow the program, except sets whose target the athlete edited.
- **FR-007**: A program save that rewrites a unit gives its exercises new ids. The week's answers MUST
  follow the exercise (same unit, then catalog id, else name), and an accepted weight the program
  does not hold MUST be applied to the week's workouts again when the reps are still the accepted ones.
- **FR-008**: Undo MUST restore the earlier values in unstarted workouts and in the program, only
  where the value is still the one this change wrote. 409 with `already_started` once a workout of
  the week with the exercise has started, `not_planned` when the exercise left the program, and
  `week_over` after the week.
- **FR-009**: One answer per exercise, unit, and week. A second one is 409 with `already_answered`,
  except after an undo, when the exercise may be answered again.
- **FR-010**: `target_weight` MUST be above 0 or null and `target_reps` 1 to 100. `to` MUST differ from
  `from` and MUST NOT remove a weight. The API MUST refuse a weight change above both 25% and 10
  units as a guard against a broken client. It is not a training rule.
- **FR-011**: The engine's progression line for new drafts MUST read: "When you do every set two
  workouts in a row, add a rep. At the top of the range, add a little load." Saved programs keep
  their text.
- **FR-012**: The same key and body MUST replay the stored answer. The same key with another body is
  `409 IDEMPOTENCY_CONFLICT`. Body key and header must match.
- **FR-013**: The table MUST be provisioned with `gym_pulse_private.secure_table`, be deleted with the
  account, and be in the data export.
- **FR-014**: A field the contract does not name MUST NOT be stored, returned, exported, or logged.

## Later parts, additive

- **Part 2**: `kind: "lighter_week"` with the number of sets for each exercise. It lowers the week's
  sets only, never the program, and undo puts them back.
- **Part 3**: `kind: "move"` stores the answer; the move itself is the existing route. The plan
  decides whether one request should do both.

## User scenarios

1. Accept three changes: three rows stored, the week's sets changed, one response.
2. Accept, lose the answer, retry with the same key: the same response, nothing applied twice.
3. One of three lifts was edited on another phone: nothing is applied, and the 409 names it.
4. Accept, then save the program with a new day name: the accepted weight is still there.
5. Accept, then undo before training: the earlier targets are back, and so is the program's weight.
6. Skip on one phone: the other phone reads `skipped` and does not offer it.

## Tests

Contract and service tests for each requirement. Integration tests against PostgreSQL for FR-003 to
FR-009, for two requests at once, and for row security between two athletes. The migration lint,
database design check, and smoke script run as usual.

## Rollout and rollback

Deploy before the app. An older app never calls these routes. An older API answers 404 without the
JSON envelope, and the app hides the feature. Rolling the app back leaves ordinary targets that any
version reads.

---

## Amendment A1: a lighter week (part 2)

**Added**: 2026-12-19

**Branch**: `spec/048-a1-lighter-week`

**Sibling**: app spec 077, [amendment A1](../../../gym-pulse-app/specs/077-weekly-changes/spec.md)

**Status**: Approved 2026-12-21. The owner picked drawing B in the app spec; the contract is the same for every drawing.

The app decides on the phone that a lighter week is worth proposing, because the signs include
readiness and strain. The API applies the accepted one to the week, remembers the answer, and puts
the sets back on undo. It never learns why.

### Contract (additive, 1.29.0 and migration 063 expected)

`POST /api/v1/weekly-changes` also accepts one change of `kind: "lighter_week"` for a week. It names
each unstarted program workout of the week, the revision the app read, and for each exercise the
number of sets it has and the number it keeps. A skipped lighter week names no workout. The plan
fixes the exact fields.

`GET` returns it as a `WeeklyChange` with `kind: "lighter_week"` and the workouts it changed.
`POST /api/v1/weekly-changes/{id}/undo` works for it as for a lift.

### Requirements added

- **FR-015**: Accepting MUST remove, in one transaction, the last open sets of each named exercise
  down to the number kept, in the named workouts only, and raise each workout's `revision`. Weights,
  reps, rest, groups, and order MUST stay. The program MUST NOT change.
- **FR-016**: The request MUST change nothing and answer `409 WEEKLY_CHANGE_CONFLICT` when a named
  workout is started, is not this week's, is not the athlete's (same 404 as FR-001), has another
  revision, or holds another number of sets than the app read. `details.reason` is `already_started`,
  `not_planned`, or `target_changed`.
- **FR-017**: A kept number MUST be at least 1 and below the number the exercise has. Every exercise
  of one group MUST keep the same number. A request that removes more than half the sets of the
  week, rounded up, MUST be refused as a guard against a broken client. It is not a training rule.
- **FR-018**: The API MUST remember each removed set so undo can restore it as it was: its place,
  target, rest, and group.
- **FR-019**: Undo MUST restore the removed sets in the week's workouts that are still unstarted and
  leave started and finished ones as they are. It answers 409 with `week_over` after the week and
  `already_started` when no workout is left to restore.
- **FR-020**: One lighter week answer per week. A second one is 409 with `already_answered`, except
  after an undo.
- **FR-021**: A program save or a re-lay of the week MUST NOT silently bring the removed sets back
  while the lighter week is accepted. The plan decides whether the re-lay re-applies it or the save
  marks the change undone, and the app is told which.
- **FR-022**: The row MUST hold no reason and no health value (FR-014). It MUST be deleted with the
  account and be in the data export.
- **FR-023**: A lift change for the same week MUST still work beside an accepted lighter week, so a
  step down can be accepted.

### User scenarios added

7. Accept a lighter week for three workouts: one row stored, sets removed, one response.
8. Retry with the same key: the same response, nothing removed twice.
9. One workout was edited on another phone: nothing is applied, and the 409 names it.
10. Undo before training: every set is back as it was.
11. Train Monday lighter, then undo: Monday is untouched, Wednesday and Friday are full again.
12. Skip on one phone: the other phone reads `skipped` and does not offer it.
