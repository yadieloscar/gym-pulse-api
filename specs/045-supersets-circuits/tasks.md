# Tasks: Supersets and circuits

**Feature ID**: `gympulse-supersets-circuits` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

- [X] T001 Migration 060 (up and down): `superset_group` with a 1–20 check on `exercises`, `program_exercises`, `scheduled_sets`, `set_logs`.
- [X] T002 Model: the field on `Exercise`, `ProgramExercise`, `ScheduledSet`, `SetLog`, their requests, and the export; `NormalizeSupersetGroups` and the program and dated-workout wrappers.
- [X] T003 Services: saved workouts, programs, and the one-date edit normalise and refuse; a log's sets of one exercise must agree.
- [X] T004 DAOs: every read and write of the four tables carries the column.
- [X] T005 A program's groups reach its dated workouts; a change to groups re-lays them; a started workout takes the edited groups and keeps its sets.
- [X] T006 Skip clears the group from a member left alone; swap and remove-set leave groups as they are.
- [X] T007 Unit tests: model rules, the four services.
- [X] T008 Integration tests: program to sessions and back, swap, skip (three to two, two to one, a started member), remove a set, the one-date edit, a saved workout, its off-plan log and replay, the export, the range checks.
- [X] T009 `docs/CONTRACTS.md` (contract 1.25.0), `docs/DATABASE_DESIGN.md`, regenerated swagger, smoke step 8g.
- [ ] T010 `./scripts/smoke.sh` against a running stack (CI `smoke` job runs it).

## Evidence

2026-12-14, branch `feat/045-supersets-circuits`:

| Check | Result |
| --- | --- |
| `go test ./...` | Passed |
| `golangci-lint run` | Passed, 0 issues |
| Service, handler coverage | 91.7% and 91.3% |
| `./scripts/validate-database-design.sh` | Passed: 47 tables, 505 columns |
| `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate` on a scratch PostgreSQL 16 migrated to 060 | Passed |
| `scripts/validate-supabase-security.sh` on the same database | Passed |
| `swag init` (v1.16.4) | Regenerated, committed |
| `./scripts/smoke.sh` | Not run locally (no dev stack running); step 8g is syntax-checked only and runs in CI |

| Requirement | Test |
| --- | --- |
| Groups stored and read on saved workouts, programs, dated workouts | `TestSavedWorkoutAndItsLogKeepSupersetGroups`, `TestSupersetGroupsTravelFromAProgramToItsSessions`, `TestReplacingADatedWorkoutStoresItsSupersetGroups` |
| Adjacent, two to six, a group of one cleared, range | `TestNormalizeSupersetGroups` and the model tests beside it, `TestTemplateServiceSupersetGroups`, `TestProgramServiceSupersetGroups`, `TestPatchWorkoutSupersetGroups` |
| A program edit reaches dated workouts and a started one keeps its sets | `TestSupersetGroupsTravelFromAProgramToItsSessions` |
| Swap keeps, skip clears a lone member, remove-set changes nothing | `TestSupersetGroupsSurviveSwapSkipAndRemoveSet`, `TestSkippingAStartedSupersetMemberKeepsItsLoggedSet` |
| Off-plan log keeps its groups; a repeated finish makes one log | `TestSavedWorkoutAndItsLogKeepSupersetGroups`, `TestLogServiceSupersetGroups` |
| An older client's save clears groups | `TestTemplateServiceSupersetGroups` |
