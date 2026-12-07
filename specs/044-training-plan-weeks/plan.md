# Implementation Plan: Week-by-week sport targets

**Feature ID**: `gympulse-training-plan-weeks` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.24.0 in `docs/CONTRACTS.md` in the same change; II no new route or table, every
changed query keeps its `user_id` scope; III additive migration 057, program saves keep their
operation key and revision, an older client's save keeps stored week entries; IV tests named in the
spec's acceptance table, service coverage stays above 90%; V handler → service → DAO, no new
dependency, no concurrency.

## Design assessment

| Area | Decision |
| --- | --- |
| Contract | `week_targets` on every program unit (always an array). `sport.intensity` on a sport target and on a scheduled sport session. `setting` on a sport activity and in the export. No new route, status, or error code. |
| Identity | Unchanged. The new fields ride on rows already scoped to the owner. |
| Invariants | Entry shape, Monday, uniqueness, the 104 limit, and "sport units only": service (`validateSportUnit`), with database checks as the backstop (`jsonb_typeof = 'array'`, size bound, sport-only). `intensity` and `setting` values: service and a database check each. |
| Resolution | `model.ProgramWorkout.TargetFor(date)` returns the sport target for a slot date: the week entry's minutes or the base. `sessionFromUnit` uses it, so every layout path (fill, materialize, regenerate, transition preview and apply, program save) agrees without its own code. |
| Re-snapshot | `sameUnitContent` compares week entries and intensity, so a changed entry puts the unit in `UnitDiff.Resnapshot`. `resnapshotUnitSessions` sets each session's minutes from the entry for the week of `COALESCE(slot_date, date)`, in the one existing `UPDATE`, by joining the unit's entries as JSONB. |
| Older clients | `keepStoredWeekTargets` runs before the diff: a kept unit whose request carried no `week_targets` (nil) takes the stored entries, so the save neither erases them nor re-snapshots. An explicit `[]` clears. |
| Transaction | Unchanged: the program save's existing transaction covers units, entries, and sessions. |
| Schema | `program_workouts.week_targets JSONB`, `program_workouts.sport_intensity TEXT`, `scheduled_workouts.sport_intensity TEXT`, `sport_activities.setting TEXT`. All nullable, no default, no backfill, no index: none is filtered or joined on. |
| Compatibility | Additive. Old clients ignore the keys; old rows read as `week_targets: []`, no `intensity`, no `setting`. |

Simpler alternative rejected: storing the week entries in the program's free-form `roadmap`. The
schedule fill would have to parse an undocumented shape to pick a session's target, and a client
that rewrites `roadmap` would erase it.

Legacy paths: `programDAO.Create` and `Replace` (used only when the service has no mutation DAO,
which production never does) store and read the new columns through the shared insert and scan
helpers, and do not re-snapshot sessions, as today.

## Files

`migrations/057_training_plan_weeks.{up,down}.sql`, `internal/model/training.go`,
`internal/model/week_target.go`, `internal/model/training_layout.go`,
`internal/model/sport_activity.go`, `internal/model/export.go`, `internal/service/training_svc.go`,
`internal/service/sport_activity_svc.go`, `internal/dao/program_dao.go`,
`internal/dao/schedule_dao.go`, `internal/dao/schedule_fill.go`,
`internal/dao/training_mutation_dao.go`, `internal/dao/sport_activity_dao.go`,
`internal/dao/export_dao.go`, tests beside each, `docs/CONTRACTS.md`, `docs/DATABASE_DESIGN.md`,
generated swagger.

## Verification

`go test ./...`, `golangci-lint run`, `./scripts/validate-database-design.sh`, the tagged
integration suite and the migration round trip against a scratch PostgreSQL 16, and the `smoke`
job in CI.
