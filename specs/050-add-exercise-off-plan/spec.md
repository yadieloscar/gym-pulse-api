# Feature Specification: Add an exercise during an off-plan workout

**Feature Branch**: `claude/focused-hypatia-jusu76`

**Feature ID**: `gympulse-add-exercise-off-plan`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/081-add-exercise-off-plan/spec.md)

**Created**: 2026-12-29

**Status**: Built on the drafting defaults below; the owner can change any of them.

**Input**: Owner, 2026-12-29: "If I start a random workout for today and it isn't planned, I cannot just add exercises, which is wrong. Find the best way to add for this type of workout."

Governing product rules: workspace `docs/PRODUCT.md`. The API's part is small: it stores a set whose exercise is not on the saved workout, and it tells a client that it can. Where "Add exercise" sits, how the exercise is picked, and what it starts with are decided by the app.

## What exists today

- An off-plan workout is started from a saved workout and logged whole with `POST /api/v1/logs`.
- Every item of `set_logs` must carry `exercise_id`, and that exercise must belong to the log's saved workout. Anything else answers 422 and nothing is saved.
- So an exercise the athlete decides to do in the gym cannot be logged unless the saved workout is changed first, which would also change every later workout made from it.
- The table already allows it: `set_logs.exercise_id` is nullable, each row holds its own name, category, and modality, and imported history is stored that way. Reads (the day, the lift's history, records, volume, the export) already handle a set with no `exercise_id`.
- A client has no general way to tell which contract version an API speaks. Each feature so far is detected by a key that happens to be in a response.

## Decisions (drafting defaults)

| ID | Question | Decision |
| --- | --- | --- |
| D1 | How does a set name an exercise that is not on the saved workout? | It leaves `exercise_id` out and carries `exercise_name`, `exercise_category`, and `exercise_modality`: the three values a stored set already has. No new table and no migration. |
| D2 | What is one exercise? | Sets with the same name, compared without regard to case, after the name is trimmed and its inner whitespace collapsed. Each `set_index` may appear once per exercise. |
| D3 | Limits | Name 1 to 120 characters. Category is any workout type except `rest`. Modality is `strength` or `cardio`. |
| D4 | A set that carries both an `exercise_id` and the three fields | The id wins and the fields are ignored, as before: the stored name comes from the saved exercise. A client may send back what it read. |
| D5 | Where do they read back? | After the saved workout's sets, in the order sent, with `exercise_id: null`. |
| D6 | Does the saved workout change? | No. Nothing is added to it and nothing about it is touched. |
| D7 | Which routes? | `POST /api/v1/logs` and the `set_logs` replacement of `PUT /api/v1/logs/{date}`. Planned workouts are untouched: they already have their own way to add work. |
| D8 | Records, history, volume | Unchanged queries. An added strength set counts for its lift by name, exactly as an imported set does. |
| D9 | How does a client know? | Every response carries `X-GymPulse-Contract`, the contract version of `docs/CONTRACTS.md`. A client sends an added exercise only to an API that reports 1.30.0 or later, because an older one refuses the whole finish. |
| D10 | Supersets | Sets of one added exercise must agree on `superset_group`, the rule saved exercises already follow. |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A finished off-plan workout keeps the exercises added to it (Priority: P1)

The athlete starts "Arms" from a saved workout, adds Lat Pulldown in the gym, and finishes.

**Independent Test**: `POST /api/v1/logs` with one set of a saved exercise and two sets naming "Lat Pulldown", then read the day.

**Acceptance Scenarios**:

1. **Given** a log made from a saved workout, **When** its `set_logs` hold a set without `exercise_id` that carries a name, category, and modality, **Then** the answer is 201 and a read returns that set with `exercise_id: null` and the name it was given, after the saved workout's sets.
2. **Given** two added exercises sent one after the other, **Then** a read returns them in that order.
3. **Given** the same finish sent twice with one `Idempotency-Key`, **Then** one log exists, each set is stored once, and the recorded answer is returned.
4. **Given** the log is saved, **Then** the saved workout it came from holds the same exercises as before.
5. **Given** an added strength exercise with a weight, **Then** `GET /api/v1/exercises/sessions?name=` returns that day for it, and `GET /api/v1/exercises/lift-records` counts it.

### User Story 2 - A wrong request is refused whole (Priority: P1)

**Acceptance Scenarios**:

1. **Given** a set with neither `exercise_id` nor a name, **Then** the answer is 422 with `details.field = "set_logs"` and nothing is saved.
2. **Given** a name longer than 120 characters, a category of `rest` or an unknown one, or a modality other than `strength` and `cardio`, **Then** 422.
3. **Given** the same name and `set_index` twice, in any letter case, **Then** 422.
4. **Given** an added exercise beside a set whose `exercise_id` belongs to another saved workout, **Then** 422 and nothing is saved, as today.

### User Story 3 - A client can tell what the API accepts (Priority: P1)

**Acceptance Scenarios**:

1. **Given** any request, successful or not, **Then** the response carries `X-GymPulse-Contract` with the version in `docs/CONTRACTS.md`.
2. **Given** a browser client, **Then** the header is readable (it is in the CORS exposed headers).

### Edge Cases

- A request from a released client (every set has `exercise_id`, no new field) hashes to the same idempotency payload as before, so a retry of a finish made before the deploy still replays.
- `PUT /api/v1/logs/{date}` with `set_logs` replaces the day's sets, added ones included; without `set_logs` they are kept.
- A rest-day log still refuses any set.
- An added cardio set needs `duration_seconds` when completed, the rule for every set.

## Requirements *(mandatory)*

- **FR-001**: A `set_logs` item may omit `exercise_id` when it carries `exercise_name`, `exercise_category`, and `exercise_modality`; it is stored with those values and no exercise reference.
- **FR-002**: The name is trimmed and its inner whitespace collapsed before it is stored or compared.
- **FR-003**: Violations of D2, D3, and D10 answer 422 `VALIDATION_ERROR` with `details.field = "set_logs"`; the request saves nothing.
- **FR-004**: A set with `exercise_id` behaves exactly as before, whatever else it carries.
- **FR-005**: Reads return added sets after the saved workout's sets, in the order sent.
- **FR-006**: The saved workout, its exercises, and every other stored row are unchanged by this.
- **FR-007**: Every response carries `X-GymPulse-Contract`; the value and the contract document cannot disagree without a failing test.
- **FR-008**: Ownership, idempotency, the one-log-per-date rule, and error shapes of the touched routes are unchanged.

## Non-goals

- No change to the saved workout, and no "save this exercise to the workout" route.
- No added exercises through the planned-workout routes, which have swap and extra sets.
- No order field: an added exercise is read after the saved workout's exercises.
- No catalog reference on a day-log set. The lift is matched by name, as it is for imports.

## Success Criteria *(mandatory)*

- **SC-001**: An off-plan workout with an added exercise is stored in one request, with no change to the saved workout (integration test).
- **SC-002**: Every request a released app makes is accepted and stored exactly as before (unit test on the request's JSON shape, the existing suites).
- **SC-003**: The added lift appears in its history and records without a second write (integration test).

## Compatibility and rollout

- Additive, contract 1.30.0, no migration.
- Old app, new API: the old app always sends `exercise_id`; nothing changes for it. It reads a past workout's added sets as sets with `exercise_id: null`, which it already handles for imports.
- New app, old API: the app reads no `X-GymPulse-Contract` of 1.30.0 or later and does not offer "Add exercise".
- Deploy this API before the app change is installed.
