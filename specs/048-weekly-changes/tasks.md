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
