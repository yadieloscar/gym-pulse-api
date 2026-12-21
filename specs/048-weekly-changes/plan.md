# Implementation Plan: Store and apply weekly changes (part 1)

**Feature ID**: `gympulse-weekly-changes` | **Spec**: [spec.md](spec.md) | **Date**: 2026-12-15

## Constitution check

I contract 1.28.0 in `docs/CONTRACTS.md` in the same change; II every statement is scoped by the
authenticated `user_id`, and missing and foreign exercises and changes answer the same 404; III
additive migration 062, no backfill; IV unit tests for the decision and the service, PostgreSQL
tests for storage, races, undo, and program saves, coverage stays above 90%; V handler → service →
DAO, no new dependency.

## Design assessment

| Area | Decision |
| --- | --- |
| Storage | `weekly_changes`, one row per answer with the values before and after. `program_workout_id` and `program_exercise_id` are set null when the program drops them, so history stays. |
| One answer a week | Partial unique index on `(user_id, week_start, program_exercise_id)` where the row is not undone. The user lock orders two phones; the index is the backstop. |
| Deciding | `model.PlanLiftTargets` is a pure function over the loaded exercises, sets, and answers. It returns what to write or the conflict. The DAO only reads and writes. |
| Round trips | The API and database are in different regions. One read for exercises, one for sets, one for answers, then one array write per table, however many lifts are accepted. |
| Locks | `program:` then `schedule:`, the order a program save uses. |
| Started | A workout with an active or completed session, or any logged set. A missed or skipped one has not started. |
| Program save | After the units are rewritten, answers whose exercise reference was cleared are matched again in Go: same unit, same catalog id or name, equal reps first, each exercise used once. One extra read per save, no write when the week has no answers. |
| Idempotency | Scopes `weekly-changes/answer` and `weekly-changes/undo` in `idempotency_records`. |
| Conflicts | `409 WEEKLY_CHANGE_CONFLICT`, `details.reason` and `details.program_exercise_id`. |
| Privacy | No field for a reason, a score, or any health value. Nothing is logged. |

Rejected: storing the changes inside the program roadmap (an answer must outlive an edit and reach the
export), and returning every changed workout (two trips each).

## Rollout

Deploy before the app (app spec 077). The pre-deploy `./migrate` job applies 062. Older apps never
call the routes. Rolling back the binary is safe: accepted targets are ordinary targets.

## Amendment A1: a lighter week (part 2)

**Date**: 2026-12-21 | **Spec**: [spec.md, amendment A1](spec.md#amendment-a1-a-lighter-week-part-2)

### Constitution check

I contract 1.29.0 in `docs/CONTRACTS.md` in the same change; II every statement is scoped by the
authenticated `user_id`, and a missing and a foreign workout answer the same 404; III migration 063
widens checks and adds two nullable columns, no row is rewritten; IV unit tests for the decision and
the service, PostgreSQL tests for accept, conflict, undo, a program save, ownership, and export; V
handler → service → DAO, no new dependency.

### Design assessment

| Area | Decision |
| --- | --- |
| Request | One change of `kind: "lighter_week"` in the existing `POST /weekly-changes`. Accepted: `workouts[]`, each with `scheduled_workout_id`, `expected_revision`, and `exercises[]` of `exercise_order`, `sets`, `keep`. Skipped: no workouts. An exercise of a dated workout is its `exercise_order`, the key `scheduled_sets` is already unique on. |
| Storage | The same table. `kind` allows `lighter_week`; the lift columns become nullable and a shape check ties them to the kind. `workouts` (JSONB) is what the athlete accepted, returned on read. `removed_sets` (JSONB) is the removed `scheduled_sets` rows, used only by undo and never returned. |
| One answer a week | Partial unique index on `(user_id, week_start)` for the kind where the row is not undone. |
| Deciding | `model.PlanLighterWeek` is a pure function over the loaded workouts and the request: it returns the set ids to remove and the stored detail, or the conflict. |
| Round trips | One read for the named workouts with their sets, one delete that returns the rows, one revision write, one insert. |
| Undo | Removed sets go back into the stored workouts that are still planned and unstarted. A set returns only where its exercise is still at that place by name, and never over a set that is already there. It takes the reps and weight the exercise's kept sets hold now, so a step down accepted meanwhile is not lost (FR-023). No such workout left: 409 `already_started`. |
| Program save (FR-021) | Decision: the save ends the lighter week. When a save of the running program replaced a changed workout or brought a removed set back, the same transaction restores the rest and marks the change `undone`. The app reads `undone` and may propose again. Re-applying the cut was rejected: the API holds no rule for how many sets to keep. |
| Program switch | A new program replaces the week's workouts. The answer stays as history; the app shows "lighter week" only on workouts the answer still names. |
| Older apps | `GET` returns only `lift_target` rows unless `kinds=lighter_week` is asked, so an app that reads every row as a lift never sees one. The response names the kinds the server accepts in `kinds`, which is how the app detects 1.29.0. |
| Guard | `keep` is 1 to below `sets`; one group keeps one number; a request may not remove more than half its sets, rounded up. Not training rules. |
| Privacy | No field for a reason or a health value. `removed_sets` holds only planned sets the athlete already owned. |

### Rollout

Deploy before the app (app spec 077 A1). The pre-deploy `./migrate` job applies 063. Rolling back the
binary is safe while no lighter week row exists; after one exists an older binary fails to scan its
null reps, so roll forward.
