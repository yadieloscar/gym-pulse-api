# Feature Specification: Supersets and circuits

**Feature Branch**: `feat/045-supersets-circuits`

**Feature ID**: `gympulse-supersets-circuits`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/072-supersets-circuits/spec.md)

**Created**: 2026-12-14

**Status**: Draft. The owner chose the feature on 2026-12-14; the app sibling's open questions (Q1 to Q3) do not change this API scope, so planning here may start once the owner confirms the feature's shape.

**Input**: Owner, 2026-12-14: supersets and circuits. The athlete groups two or more exercises in a workout so the player alternates them and rests after the round instead of after each set.

Governing product rules: workspace `docs/PRODUCT.md`. This feature adds one line there (see the app sibling). The API's part is small: it stores and returns which exercises are grouped. How a group is played, timed, and drawn is decided by the app.

## What exists today

- A saved workout (`exercises`) and a program workout (`program_exercises`) have one row per exercise.
- A dated workout has no exercise row: `scheduled_sets` rows share an `exercise_order` and repeat the exercise's name.
- An off-plan workout is logged whole with `POST /api/v1/logs`; its `set_logs` name a saved-workout exercise.
- Nothing stores a group. "Supersets" were a stated non-goal of the workout history import (spec 026).

## Decisions (drafting defaults)

| ID | Question | Decision |
| --- | --- | --- |
| D1 | How is a group stored? | One nullable whole number, `superset_group`, on each exercise. Exercises of one workout with the same number are one group. `null` means not grouped, which is every exercise that exists today. |
| D2 | Superset or circuit? | The API does not tell them apart. Two members or six is the same field; the app chooses the word. |
| D3 | Which exercises may share a group? | Two to six exercises that sit next to each other in the workout's order. A request whose group members are not adjacent, or that has more than six in one group, answers 422. |
| D4 | A group of one | Stored as `null`. A request that sends a group number on a single exercise is accepted and saved as not grouped, so a client never has to tidy up after a skip. |
| D5 | Rest | No new rest field. Each exercise keeps its `rest_seconds`; the app rests after the round using the rest of the exercise the round ended on. |
| D6 | Dated workouts | `scheduled_sets` repeats the group number on every set of the exercise, as it repeats the name. A program workout's groups are copied to its dated workouts when they are laid out, and a change to a program's groups re-lays the untouched dated workouts exactly as a change to its sets does today. |
| D7 | Swap | The replacement keeps the group. When a swap splits an exercise (some sets performed), both parts keep it. |
| D8 | Skip and remove-set | Unchanged routes. After a skip that leaves one exercise of a group with any set, that exercise's sets are saved as not grouped (D4). Performed sets are never renamed, removed, or reordered by this. |
| D9 | Off-plan logs | A `set_logs` item may carry `superset_group`, so a past off-plan workout still shows its groups after the saved workout is changed or deleted. Sets of the same exercise must carry the same value. |
| D10 | Numbers | 1 to 20 per workout. They are labels, not an order: the app sends whatever it likes inside that range and the API returns it unchanged, apart from D4. |
| D11 | Starters, the program engine, and the history import | Unchanged: none of them creates a group. |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Save a group in a saved workout and in a program (Priority: P1)

The athlete pairs Bench press with Bent-over row in a saved workout, and three exercises in a program day.

**Independent Test**: save a workout with two adjacent exercises in group 1 and read it back.

**Acceptance Scenarios**:

1. **Given** a saved workout, **When** it is saved with two adjacent exercises carrying `superset_group: 1`, **Then** a read returns both with `1` and every other exercise with `null`.
2. **Given** a program workout saved with a group, **When** the program is started, **Then** every set of those exercises in the dated workouts carries the group number.
3. **Given** a request whose two members of a group have another exercise between them, **Then** the answer is 422 and nothing is saved.
4. **Given** a request made by a client that has never heard of groups (no key), **When** it replaces a saved workout or a program, **Then** exercises it sends are saved as not grouped for a saved workout, and a program workout sent without the key keeps the stored groups of the exercises it still names by `id`.

### User Story 2 - A dated workout keeps its groups through today's changes (Priority: P1)

**Acceptance Scenarios**:

1. **Given** a dated workout with a group, **When** one member is swapped, **Then** the replacement's sets carry the same group number.
2. **Given** a group of two, **When** one member with no performed set is skipped, **Then** the other member's sets read as not grouped.
3. **Given** a group of three, **When** one member is skipped, **Then** the other two stay grouped.
4. **Given** the one-date edit (`PATCH /scheduled-workouts/{id}`) sends groups, **Then** they are saved under the same rules as User Story 1.
5. **Given** a set result is sent twice with the same operation key, **Then** the second answer is the recorded one, exactly as today.

### User Story 3 - An off-plan workout remembers its groups (Priority: P2)

**Acceptance Scenarios**:

1. **Given** `POST /api/v1/logs` with `set_logs` carrying a group number, **Then** a read of that day returns the same numbers.
2. **Given** the same request repeated with the same `Idempotency-Key`, **Then** one log exists and the recorded response is returned.
3. **Given** `set_logs` without the key, **Then** the log is saved as today and reads return `null`.

### Edge Cases

- A group number outside 1 to 20, or not a whole number, answers 422.
- Seven adjacent exercises in one group answer 422.
- Sport sessions have no exercises and ignore the field.
- Another athlete's workout answers 404, as today.
- A stale `expected_revision` answers 409 with the authoritative workout, groups included.

## Requirements *(mandatory)*

- **FR-001**: Saved-workout exercises, program exercises, dated-workout sets, and off-plan set logs each carry `superset_group` (whole number 1 to 20, or `null`).
- **FR-002**: Every read of those resources returns the key, `null` when not grouped, so a client can tell the server supports groups.
- **FR-003**: A write is refused with 422 when a group's members are not adjacent in order or number more than six. A group of one is saved as `null`.
- **FR-004**: Program groups are copied to dated workouts at layout, and compared when deciding whether a program edit re-lays untouched dated workouts.
- **FR-005**: Swap keeps the group; skip clears it from a member left alone; remove-set changes nothing about groups.
- **FR-006**: No existing row changes: the migration adds nullable columns only, and every workout saved before it reads as not grouped.
- **FR-007**: Ownership, idempotency, revision checks, and error shapes of every touched route are unchanged.
- **FR-008**: The data export includes the field wherever it already exports the exercise or set it belongs to.

## Non-goals

- No rest-between-exercises field, round counter, or timing stored on the server.
- No groups in starter programs, generated programs, or imported history.
- No statistics by group. Records, volume, muscles, and weekly targets count sets exactly as today.

## Success Criteria *(mandatory)*

- **SC-001**: A group saved in a program appears on the dated workout the athlete opens that week, with no extra request.
- **SC-002**: Every workout, program, and log that existed before the change reads the same, with one added key that is `null` (integration tests on a migrated copy).
- **SC-003**: No performed set is lost, renamed, or reordered by any group change (integration tests).

## Compatibility and rollout

- Additive, contract 1.25.0, migration 060 (nullable columns only).
- Old app, new API: the old app never sends the key. Its saves of a saved workout clear that workout's groups, which only matters once a newer app has made some; the app sibling ships after this API, so no group exists before then.
- New app, old API: the app sees no key and does not offer groups.
- Deploy this API before the app change is installed.
