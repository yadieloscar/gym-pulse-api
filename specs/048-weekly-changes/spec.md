# Feature Specification: Store and apply the weekly changes an athlete accepts

**Feature Branch**: `spec/048-weekly-adjustments`

**Feature ID**: `gympulse-weekly-changes`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/077-weekly-changes/spec.md)

**Created**: 2026-12-15

**Status**: Draft. Waiting for the owner's answers in the app spec (Q1 to Q3). Nothing is built.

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
    "program_workout_id": "<uuid>", "program_exercise_id": "<uuid>",
    "from": { "target_reps": 5, "target_weight": null },
    "to":   { "target_reps": 5, "target_weight": 190 }
  }]
}
```

Response 201: `{ "changes": [WeeklyChange], "scheduled_workouts": [ScheduledWorkout] }`, where a
`WeeklyChange` has `id`, the fields above, `exercise_name`, `status` (`accepted`, `skipped`,
`undone`), `revision`, `created_at`, and `updated_at`, and the workouts are those that changed.

### `GET /api/v1/weekly-changes?from=YYYY-MM-DD&to=YYYY-MM-DD`

`{ "weekly_changes": [WeeklyChange] }` for weeks starting in the range, oldest first, `[]` when none.
Both bounds required, at most 366 days.

### `POST /api/v1/weekly-changes/{id}/undo`

`{ "operation_key": "...", "expected_revision": 1 }`. Response 200: the change and the workouts that
were put back.

## Requirements

- **FR-001**: Every route MUST be scoped to the signed-in athlete. Foreign and missing ids give the
  same 404.
- **FR-002**: `week_start` MUST be the Monday of the current or next week in the training timezone.
- **FR-003**: Accepting MUST change, in one transaction, the unchecked sets of that exercise in the
  week's `planned`, unstarted workouts dated today or later, and raise each workout's `revision`.
- **FR-004**: A set whose target differs from `from` was edited by the athlete. The request MUST then
  change nothing and answer `409 WEEKLY_CHANGE_CONFLICT` with `details.reason: "target_changed"`.
- **FR-005**: When no unstarted workout of the week holds the exercise, the answer MUST be the same
  409 with `details.reason: "already_started"`.
- **FR-006**: The program exercise MUST take the new weight only if it has one, and the new reps when
  they differ. The program's `revision` increases when it changes, and no other week's one-date edit
  is overwritten.
- **FR-007**: A program save that re-lays a unit MUST apply the week's accepted changes again for an
  exercise that is still in that unit with the `from` values, matched by catalog id, else by name.
- **FR-008**: Undo MUST restore the earlier values in unstarted workouts and in the program, only
  where the value is still the one this change wrote. Once a workout of the week with the exercise
  has started: 409 with `already_started`.
- **FR-009**: One answer per exercise, unit, and week. A second one is 409 with `already_answered`,
  except after an undo, when the exercise may be answered again.
- **FR-010**: `target_weight` MUST be above 0 and `target_reps` 1 to 100. The API MUST refuse a weight
  change above 25% as a guard against a broken client. It is not a training rule.
- **FR-011**: The engine's progression line for new drafts MUST read: "When you do every set two
  workouts in a row, add a rep. At the top of the range, add a little weight." Saved programs keep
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
