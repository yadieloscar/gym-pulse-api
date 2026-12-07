# Tasks: Week-by-week sport targets

**Feature ID**: `gympulse-training-plan-weeks` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

- [x] T001 Migration 057 (up and down): `program_workouts.week_targets`, `sport_intensity` on
  `program_workouts` and `scheduled_workouts`, `sport_activities.setting`, with their checks.
- [x] T002 Model: `WeekTarget`, `WeekTargetList` (encodes nil as `[]`), `ProgramWorkout.WeekTargets`,
  `SportTarget.Intensity`, `ProgramWorkout.TargetFor(date)`; `sessionFromUnit` uses it (FR-001,
  FR-004, FR-006).
- [x] T003 Model: `sameUnitContent` compares week entries and intensity (FR-005).
- [x] T004 Service: validate and sort week entries and intensity in `validateSportUnit`; refuse
  entries on an exercises unit (FR-002, FR-006).
- [x] T005 DAO: read and write the unit columns; `keepStoredWeekTargets` before the diff (FR-003).
- [x] T006 DAO: session inserts and scans carry `sport_intensity`; `resnapshotUnitSessions` sets
  each session's minutes from its slot week (FR-004, FR-005).
- [x] T007 Sport activity `setting`: model, validation, insert, read, export (FR-007).
- [x] T008 Unit tests: model layout and diff, service validation, sport activity setting.
- [x] T009 Integration tests: program round trip, omitted key kept, fill snapshot, re-snapshot by
  week, moved session keeps its week, activity setting.
- [x] T010 `docs/CONTRACTS.md` (contract 1.24.0), `docs/DATABASE_DESIGN.md`, regenerated swagger.
- [x] T011 `scripts/smoke.sh` checks week entries and intensity in its program step, run against this
  branch (CI `smoke` job runs it again).

## Evidence

Run on 2026-12-07 on `feat/044-training-plan-weeks`, against a scratch PostgreSQL 16 migrated
through 057 by `go run ./cmd/migrate`.

| Check | Result |
| --- | --- |
| `go test ./...` | pass |
| `golangci-lint run` | 0 issues |
| `./scripts/validate-database-design.sh` | pass: 47 tables, 501 columns |
| `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate` | pass (migration 057 re-run and down/up included) |
| Coverage | `internal/service` 91.7%, `internal/middleware` 93.2% |
| `swag init -g cmd/server/main.go --output docs` | regenerated, committed |
| `scripts/smoke.sh` against this branch's server and the scratch database | 56 passed, 0 failed |

Not verified here: the release itself. Migration 057 runs in the pre-deploy step when the pull
request is merged.
