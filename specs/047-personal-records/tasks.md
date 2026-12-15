# Tasks: Personal records read

- [x] T001 Reproduce the disagreement between `/exercises/records` and `/exercises/sessions` (FR-007)
- [x] T002 `LiftRecord` model and `LiftBests` query, with PostgreSQL tests: both sources, discarded,
      incomplete, cardio, zero, another athlete, runtime role (FR-002, FR-009)
- [x] T003 Service rules with table tests: lift identity, kind, ties, previous, other best, weeks
      (FR-001, FR-003 to FR-006, FR-008)
- [x] T004 `/exercises/sessions` accepts several names, and equals the record (FR-007)
- [x] T005 Handler, route, mocks, and handler tests (FR-001)
- [x] T006 `docs/CONTRACTS.md` 1.27.0, swagger, smoke step (FR-010)
- [x] T007 Query time on 20,000 sets; full gates; review of the diff

## Evidence (2026-12-15)

- T001: before the change, a planned 205 × 5 after an off-plan 185 × 5 gave 185 from `RecordSets` and
  205 from `ExerciseSessions`; deleting the saved exercise, as an edit does, left `RecordSets` empty.
- T007: 20,000 sets over 1,000 workouts and 40 lifts: query 22 ms on PostgreSQL 16, request 28 ms,
  answer 16 KB. `go test ./...`, the tagged DAO suite with the runtime role, `golangci-lint`, and
  `scripts/smoke.sh` (61 of 61, against a local server and a scratch database) passed.
