# Implementation Plan: Log a sport from Apple Health

**Feature ID**: `gympulse-log-sport-from-health` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.26.0 in `docs/CONTRACTS.md` in the same change; II every statement is scoped by the
authenticated `user_id`, and missing and foreign activities answer the same 404; III additive
migration 061, no backfill, the request hash of an existing payload is unchanged; IV handler and
service unit tests, PostgreSQL tests for storage, races, and credit, coverage stays above 90%;
V handler → service → DAO, no new dependency.

## Design assessment

| Area | Decision |
| --- | --- |
| Storage | `sport_activity_health_sessions`, primary key `(user_id, source, external_id)`, so one session has at most one log (FR-002). `sport_activities.started_at` is nullable. |
| Hidden import | Derived, not stored: lists and the export leave out an import whose identity is in the table. Detaching or deleting the log shows it again with nothing to restore. |
| Counting | `uncreditedActivitySQL` is untouched (FR-008). An attached import is never linked to a planned session: attaching a linked one is refused, linking an attached one is refused, and importing one returns before the planned match. |
| Import order | The attached check runs before the idempotency ledger, so a retried import answers with the log and not with the stored import. |
| Attach and detach | One `PUT` with the whole list. It is idempotent by nature, so no operation key and no second route. Last write wins, as exercise notes do. |
| Delete | `DELETE` answers 204, then 404. `reopenSportSession` is shared with unlink. Credit goes through the existing `dropUnearnedSportCredit`. |
| Locks | `schedule:` then `sport-activity:`, the existing order. The `PUT` takes only the second, because it changes no planned session. |
| Conflicts | `409 HEALTH_SESSION_CONFLICT` with a reason and the resource to show. |
| Capability | `health_sessions` is always present, also on responses stored for replay before the field existed. |
| Privacy | Session identities and a start time only. No samples, nothing logged. |

Rejected: turning the import row itself into the log. It would overwrite what Health said, need a
new counting rule, and leave the ring's copy of the same game as a second entry.

## Rollout

Deploy before the app change (app spec 075). The pre-deploy `./migrate` job applies 061. The current
app ignores the new key. Rolling back the binary is safe: an attached import would be listed again
beside its log and would still not count.
