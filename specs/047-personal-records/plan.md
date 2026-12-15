# Implementation Plan: Personal records read

**Feature ID**: `gympulse-personal-records` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.27.0 in `docs/CONTRACTS.md` in the same change; II both set sources are joined to their
owner by the authenticated `user_id`; III no migration and no write, so no idempotency or revision;
IV service unit tests for the rules, PostgreSQL tests for the rows, handler tests for the route;
V handler → service → DAO, no new dependency, no concurrency.

## Design assessment

| Area | Decision |
| --- | --- |
| Contract | `GET /exercises/lift-records?weeks=N` → `LiftRecord[]`, newest record first. `weeks` as in `/exercises/progression`: default 12, 1 to 52, else 422. A new path, because `/exercises/records` without `ids` already answers `[]`. |
| Rules | Service, as pure functions: which lift a set belongs to, the kind, the record, the one before it, the best outside its workout, and the weekly best sets. |
| Query | One `UNION ALL` over the two set sources, grouped to one row per lift name and workout (best weighted set, most reps, longest time). The database is in another region, so rows are reduced there and the route costs one round trip. |
| Own workout (FR-006) | No query parameter. The record carries `scheduled_workout_id` and `other_best`, so one copy on the device serves every workout, offline too. Off-plan sets reach the API only at the finish, so they never need leaving out. |
| Weekly sets (FR-008) | Part of the same answer, from the same rows. `/exercises/progression` is unchanged. |
| History (FR-007) | `/exercises/sessions` accepts `name` more than once, at most 20. The record returns the names to send, leaving out a name used for another catalog exercise too. |
| Schema | None. The driving filters are `day_logs(user_id)` and `workout_sessions(user_id, date)`, as for the existing reads. |
| Compatibility | Additive. An older server answers 404 without the JSON envelope. |

Rejected: an `exclude` parameter (a second request, and no answer offline); a stored records table
(upkeep on every correction, deletion, and import); union by saved exercise id (a name never changes
in place, so it adds nothing).

## Verification

`go test ./...`, `golangci-lint run`, tagged DAO suite with the runtime role, smoke step, `swag init`
drift, and the query time on 20,000 sets.
