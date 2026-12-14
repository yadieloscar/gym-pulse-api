# Implementation Plan: Supersets and circuits

**Feature ID**: `gympulse-supersets-circuits` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.25.0 in `docs/CONTRACTS.md` in the same change; II no new route or query path: the
column is read and written by statements already scoped by the authenticated `user_id`;
III additive migration 060 (four nullable columns), no backfill, operation keys and revisions
unchanged, the group is part of the payload a replay compares; IV unit tests for the rules, the
tagged integration suite for storage and the skip rule, coverage stays above 90%;
V handler → service → DAO, no new dependency, no concurrency.

## Design assessment

| Area | Decision |
| --- | --- |
| Contract | One field, `superset_group` (1–20 or `null`), on a saved-workout exercise, a program exercise, every required set of a dated workout, and an off-plan set log. No new route, no rest field. Every read returns the key, so a client can tell a 1.25.0 server. |
| Invariants | Members adjacent, two to six, a group of one saved as `null`: `model.NormalizeSupersetGroups`, called by the template, program, and dated-workout services. The database checks only the range, as the backstop. |
| Dated workouts | The group is repeated on each `scheduled_sets` row, like the exercise name, so no new table and every existing read carries it. `SnapshotScheduledSets` copies it from the program. |
| Program edits | `sameUnitContent` compares the group, so a change to groups re-lays untouched dated workouts as a change to sets does. A started workout keeps its sets; `regroupStartedSession` sets the group of every set from the edited unit by `exercise_order`. |
| Swap, skip, remove a set | Swap leaves the column alone, so the replacement keeps its place. Skip clears the group from sets left with one `exercise_order` in their group; a member that keeps performed sets still counts. Remove-set changes nothing. |
| Off-plan logs | `set_logs.superset_group` for day-log sets. Sets of one `exercise_id` must agree; a log's sets carry no order, so adjacency and size are not checked there. Planned workouts read their groups from `scheduled_sets`. |
| Transaction | Unchanged. Every write of the column happens inside the statement or transaction that already wrote the row. |
| Compatibility | Additive. An older client reads and ignores the key. Its `PUT` of a saved workout or a program replaces the exercise list without the key, which clears the groups in what it saves; the spec records this. An older server ignores the key on write and returns none, which the app reads as "not supported". |
| Export | A saved workout's exercises carry the field; `schema_version` stays 1. |
| Privacy | A small integer with no meaning outside its workout. Nothing logs it. |

Simpler alternative rejected: a `superset_groups` table with member rows. It would need its own
ownership checks, a second write in every exercise-list replace, and a join in every read, to hold
what one nullable number per exercise already says.

## Files

`migrations/060_superset_groups.{up,down}.sql`, `internal/model/superset.go`,
`internal/model/{training,training_layout,training_materialization,template,set_log,export}.go`,
`internal/service/{template,training,schedule,log}_svc.go`,
`internal/dao/{template,log,program,schedule,training_mutation,scheduled_exercise,export}_dao.go`,
tests beside each, `docs/CONTRACTS.md`, `docs/DATABASE_DESIGN.md`, generated swagger,
`scripts/smoke.sh` step 8g.

## Verification

`go test ./...`, `golangci-lint run`, `./scripts/validate-database-design.sh`, the tagged
integration suite and the migration round trip against a scratch PostgreSQL 16,
`validate-supabase-security.sh` against the same database, and the `smoke` job in CI.

## Rollout

Merge and deploy this change before the app change (app spec 072). The pre-deploy `./migrate` job
applies 060. The app offers groups only when a read carries `superset_group`.
