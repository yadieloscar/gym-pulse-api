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
