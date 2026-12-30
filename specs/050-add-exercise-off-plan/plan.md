# Implementation Plan: Add an exercise during an off-plan workout

**Feature ID**: `gympulse-add-exercise-off-plan` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.30.0 in `docs/CONTRACTS.md` in the same change, with the version stated once and
checked by a test; II no new route or query path: the new insert is reached only through the log
row the request's authenticated user has just created or been matched to; III no migration, the
operation key and one-log-per-date rule are unchanged, and a released request serialises to the
same bytes so its replay hash does not move; IV unit tests for every rule, the tagged integration
suite for storage and reads, a smoke step for the wire, coverage stays above 90%; V handler →
service → DAO, no new dependency, no concurrency.

## Design assessment

| Area | Decision |
| --- | --- |
| Contract | `exercise_id` on a set-log item becomes optional. Three optional strings, `exercise_name`, `exercise_category`, `exercise_modality`, name the exercise when it is absent. They are the names a stored set already returns, so a client can send back what it read. |
| Validation | `validateSetLogs` cleans the name in place (so the stored value and the replay hash use the cleaned form), checks length, category, and modality, and refuses a repeated name and set index. All failures use `details.field = "set_logs"`, the field every other set failure uses. |
| Storage | `insertSetLogs` keeps its statement for saved exercises, which derives the snapshot from the owned exercise. A set without an id is a plain insert of the values sent, with `exercise_id NULL`. No migration: the columns exist and imports already use them this way. |
| Order | A read orders by `logged_at`, and every row of one transaction shares `now()`. Added sets are stored one microsecond apart after it, so they read after the saved workout's sets in the order sent, with no new column. |
| Ownership | The plain insert names only `day_log_id`, the row this transaction created or locked for the authenticated user. No client-supplied id is trusted, because there is none. |
| Uniqueness | The table's unique key `(day_log_id, exercise_id, set_index)` does not cover rows with no id, so the service refuses a repeated name and index before the insert. |
| Capability | `ContractVersionMiddleware` sets `X-GymPulse-Contract` on every response, first in the chain after the request id so errors carry it too. The constant lives beside it; a test reads `docs/CONTRACTS.md` and fails when the two differ or when the document mentions a newer version. CORS exposes the header. |
| Compatibility | Pointer and `omitempty` on the new request fields keep a released request's JSON, and so its idempotency hash, byte for byte. A test pins the shape. |
| Reads | None changed. The day, the lift's sessions, records, volume, and the export already read name-only sets. |
| Privacy | An exercise name the athlete chose, stored where exercise names already are. Nothing logs it. |

Simpler alternative rejected: adding the exercise to the saved workout and then logging it by id.
It changes what every later workout from that saved workout contains, which the athlete did not
ask for, and it needs two writes that can fail apart.

Alternative rejected for the capability signal: a new key on a response. No response belongs to
this change, and the next change would need its own key again. One header that states the version
serves this and later changes.

## Files

`internal/model/set_log.go`, `internal/service/log_svc.go`, `internal/dao/log_dao.go`,
`internal/middleware/{contract_version,cors}.go`, `internal/router/router.go`,
`internal/handler/logs.go` (description only), tests beside each
(`internal/service/added_exercise_svc_test.go`, `internal/middleware/contract_version_test.go`,
`internal/dao/added_exercise_integration_test.go`), `docs/CONTRACTS.md`, `docs/DATABASE_DESIGN.md`,
generated swagger, `scripts/smoke.sh` step 12c, `CLAUDE.md`.

## Rollout

Deploy the API, then ship the app. Rolling back the API is safe before the app ships. After it,
sets stored without an exercise id stay readable by an older API (imports already look the same),
and the app stops offering "Add exercise" once it no longer reads the header.
