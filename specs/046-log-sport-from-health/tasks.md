# Tasks: Log a sport from Apple Health

**Feature ID**: `gympulse-log-sport-from-health`

- [x] T001 Migration 061 and `docs/DATABASE_DESIGN.md` (FR-002, FR-010)
- [x] T002 Model types, conflict error, and its 409 mapping (FR-006, FR-009)
- [x] T003 Service: validation, normalising, unchanged hash (FR-001, FR-009); `sport_activity_svc_test.go`
- [x] T004 DAO: create with sessions, late and retried import, lists and export (FR-001, FR-003, FR-004)
- [x] T005 DAO: replace the sessions of a log (FR-005, FR-006)
- [x] T006 DAO: delete a log, shared reopen helper (FR-007)
- [x] T007 Handlers, routes, `docs/CONTRACTS.md`, generated swagger
- [x] T008 PostgreSQL tests in `sport_health_sessions_integration_test.go` (SC-001, SC-002, FR-008)
- [x] T009 Smoke step 13e2
- [ ] T010 CI green on the pull request
- [ ] T011 Merged and deployed by the owner's word, before the app

## Evidence, 2026-12-15

| Check | Result |
| --- | --- |
| `go test ./...`, coverage gate | passed; lowest package 91.4% |
| Integration suite, `-p 1 -race`, scratch PostgreSQL 16, including the migration round trip | passed |
| `golangci-lint run` | 0 issues |
| `validate-database-design.sh`, `validate-supabase-security.sh` | passed |
| `smoke.sh` against a local server as the restricted role | 59 passed, 0 failed |
