# Feature Specification: Log a sport from Apple Health

**Feature Branch**: `feat/046-log-sport-from-health`

**Feature ID**: `gympulse-log-sport-from-health`

**Sibling Spec**: [App specification](../../../gym-pulse-app/specs/075-log-sport-from-health/spec.md)

**Created**: 2026-12-15

**Status**: Approved 2026-12-15 (the owner picked option B in the app sibling). Built as contract 1.26.0, migration 061; not deployed.

**Input**: Owner, 2026-12-15: "I played volleyball and now I want to log a sport in the past and link the session" (the session their watch recorded in Apple Health).

Governing rules: workspace `docs/PRODUCT.md`, and spec 004 with Amendment A2 (an Apple Health import earns no training day unless tied to a planned session).

## What exists today

- `POST /sport-activities` with `source: "apple_health"` keeps one import per `external_id` and completes an open planned session of the same sport and date when it is at least a third of the planned length.
- `POST /sport-activities/{id}/link` and `/unlink` tie an activity to a planned session of the same sport. There is no way to make an import count on a day without one.
- A typed activity (`source: "manual"`) counts its date. It cannot carry an `external_id`, so typing a game the watch also recorded leaves two activities.
- Nothing stores a start time, and no route deletes a sport activity.

## Decisions (drafting defaults)

| ID | Question | Decision |
| --- | --- | --- |
| D1 | Which record counts? | The athlete's log, a manual activity. The Health session is attached to it. Spec 004 A2 stays exactly as written: an unattached, unplanned import still earns nothing. |
| D2 | Where does the import go? | It is kept and left out of every list, export, and count while a log has it. Detaching shows it again unchanged. Nothing the import held is overwritten or deleted. |
| D3 | How many sessions per log? | One to five, because a watch and a ring can both record one game. A session belongs to at most one log per athlete. |
| D4 | A session never imported | May be attached by its identity alone. A later import of that identity answers with the log and writes nothing: no entry, no credit, no automatic match to a planned session. |
| D5 | Start time | A new optional `started_at` on an activity, for logs and imports. Stored as sent; `date` remains the fact that counts. |
| D6 | An import that already completed a planned session | Attaching it answers 409 with the planned session. It already counts. The athlete undoes that match first, with the existing unlink. |
| D7 | Delete | A manual activity may be deleted. Its sessions become unattached, its planned session reopens by the existing unlink rule, and its date loses credit unless something else earns it. An import cannot be deleted: the next full import would bring it back. |
| D8 | How does a client know this is supported? | Every activity in a response carries a `health_sessions` array, empty when none. An older API omits the key. |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Create a log with its session, in one step (Priority: P1)

**Independent Test**: import a volleyball, create a log with that identity, and list the date: one activity, participation true.

**Acceptance Scenarios**:

1. **Given** an unattached import on a date with nothing else, **When** a log is created with its identity, **Then** the date counts, and a list of the date holds the log only.
2. **Given** an identity never imported, **When** a log is created with it and the import arrives later, **Then** the import request answers 200 with the log and nothing is written.
3. **Given** the same request sent again with the same operation key, **Then** the original log is returned.
4. **Given** a different operation key and an identity a log already has, **Then** the answer is 409 with that log, and nothing is written.
5. **Given** two identities (a watch and a ring), **Then** both are attached and neither is listed.
6. **Given** `scheduled_workout_id` in the same request, **Then** the planned session is completed in the same transaction; if it cannot be, nothing is saved.

### User Story 2 - Attach to and detach from an existing log (Priority: P2)

**Acceptance Scenarios**:

1. **Given** a typed log and an import, **When** the identity is attached, **Then** the log's own values are unchanged and the import is no longer listed.
2. **Given** an attached session, **When** it is detached, **Then** the log still counts and the import, if one was kept, is listed again and does not count.

### User Story 3 - Delete a log (Priority: P2)

**Acceptance Scenarios**:

1. **Given** a date whose only credit is a log, **When** it is deleted, **Then** the date no longer counts and any attached import is listed again.
2. **Given** a log that completed a planned session, **When** it is deleted, **Then** the session is planned again from today on, or missed before today.
3. **Given** another athlete's log, an unknown one, or an import, **Then** the answer is 404 for the first two and 409 for the import, with nothing changed.

### Edge Cases

- Two requests for the same identity at once: one log has it; the other answers 409.
- A session identity is 1 to 128 characters after trimming; duplicates within a request are treated as one.
- A `started_at` without an offset, or later than now, is rejected with 422. It need not fall on `date`: the athlete may correct the date.
- A change to an existing log sends the whole list of its sessions, so a retry is safe and `[]` detaches them all.
- A sauna with a session attached still earns nothing (spec 004 A1).
- An attached import never completes a planned session by itself later.
- Deleting an account removes attachments with everything else. The data export lists each log's sessions and does not list an attached import twice.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: Creating a manual activity MUST accept 1 to 5 Apple Health session identities and an optional start time, and MUST store the log, the attachments, the planned-session link, and participation atomically.
- **FR-002**: An athlete's session identity MUST be attached to at most one activity, enforced by the database.
- **FR-003**: An import whose identity is attached MUST be absent from activity lists, the export's activity list, participation, statistics, and planned-session matching.
- **FR-004**: An import request whose identity is attached MUST answer with the log that has it and MUST write nothing.
- **FR-005**: Attaching to and detaching from an existing manual activity MUST be idempotent and MUST NOT change the activity's own values or its credit.
- **FR-006**: Attaching an import that is linked to a planned session MUST be refused with a stable conflict code and the planned session.
- **FR-007**: Deleting a manual activity MUST follow D7 in one transaction and be safe to retry.
- **FR-008**: The counting predicate of spec 004 A1 and A2 MUST NOT change, and no date's credit may change when this ships.
- **FR-009**: Every activity in a response MUST carry `health_sessions`, and `started_at` when stored. A request without the new keys MUST behave exactly as today, including the stored request hash of a retried import.
- **FR-010**: All reads and writes MUST be limited to the authenticated athlete; missing and foreign identifiers are indistinguishable. Any new table uses the `secure_table` helper.

### Key Entities

- **Sport activity**: gains an optional start time and the list of attached session identities.
- **Session attachment**: athlete, origin, session identity, and the activity that has it.

## Success Criteria *(mandatory)*

- **SC-001**: Any order of import, create, attach, detach, retry, and delete leaves one listed activity per attached session and at most one credit per date, shown by integration tests against PostgreSQL.
- **SC-002**: Participation for every existing date is the same before and after the migration.
- **SC-003**: The existing sport, planned-session, participation, export, and account-deletion suites pass unchanged.
- **SC-004**: The app on the phone today can list, create, import, link, and unlink with the same results as before.

## Non-Goals

- Receiving heart rate, routes, or any other Health sample.
- Editing a saved activity's values.
- Deciding on the server whether two sessions are the same game; the app sends both identities.
- Deleting imports, or a route that lists attached ones.
- Attaching sessions to gym workouts.

## Compatibility and rollout

Additive: the next minor contract version after 1.25.0 and the next free migration (061 at the time of writing; check the remotes again). Deploy before the app. The current app ignores the new keys and shows one entry for a linked game, labelled as a typed log.
