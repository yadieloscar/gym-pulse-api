# Tasks: Store and apply weekly changes (part 1)

**Feature ID**: `gympulse-weekly-changes`

- [x] T001 Migration 062 and `docs/DATABASE_DESIGN.md` (FR-013)
- [x] T002 Model types, `PlanLiftTargets`, conflict error and its 409 mapping; unit tests (FR-003 to FR-006, FR-010)
- [x] T003 DAO: answer, list, undo (FR-001, FR-003 to FR-006, FR-008, FR-009, FR-012)
- [x] T004 DAO: answers follow a program save (FR-007)
- [x] T005 Service: validation, week check, request hash; unit tests (FR-002, FR-010, FR-012)
- [x] T006 Handlers, routes, `docs/CONTRACTS.md`, generated swagger; handler tests
- [x] T007 Export section and account deletion (FR-013, FR-014)
- [x] T008 PostgreSQL tests: accept, conflict, undo, save, race, ownership, export
- [x] T009 Engine progression line and its tests (FR-011)
- [x] T010 Smoke: accept, replay, conflict, undo inside step 13l, which has a started program
- [ ] T011 CI green on the pull request
- [ ] T012 Merged and deployed by the owner's word, before the app

## Evidence

Run on 2026-12-15 against a scratch PostgreSQL 16 with migration 062 applied:

- `go test ./...` passes; service 91.8%, handler 91.6%, router 100% statement coverage.
- `golangci-lint run`: 0 issues. `validate-database-design.sh` and `validate-supabase-security.sh` pass.
- `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate` passes, including the
  migration round trip.
- `scripts/smoke.sh` passes against this build with one query connection, the way CI runs it.

## Amendment A1: a lighter week (part 2)

- [x] T013 Migration 063 and `docs/DATABASE_DESIGN.md` (FR-018, FR-020, FR-022)
- [x] T014 Model: request shape, `PlanLighterWeek`, validation and guard; unit tests (FR-015 to FR-017)
- [x] T015 DAO: accept, skip, list by kind, undo with restore (FR-015, FR-016, FR-018 to FR-020, FR-023)
- [x] T016 DAO: a program save ends a lighter week it broke (FR-021)
- [x] T017 Service and handler: `kinds` on GET, `docs/CONTRACTS.md` 1.29.0, generated swagger; tests
- [x] T018 Export row (FR-022)
- [x] T019 PostgreSQL tests: scenarios 7 to 12, a program save, ownership, export
- [ ] T020 CI green on the pull request
- [ ] T021 Merged and deployed by the owner's word, before the app

### Evidence (A1)

- 2026-12-21: `go test ./...`, `go vet ./...`, `go vet -tags=integration ./internal/dao`, the migration lint, `swag init`, and `scripts/validate-database-design.sh` pass locally.
- The PostgreSQL tests (`lighter_week_integration_test.go`) and the smoke step were not run locally: Docker did not answer on the build machine. CI's `smoke` job runs both. T019 is ticked for the tests being written; their first run is CI's.
