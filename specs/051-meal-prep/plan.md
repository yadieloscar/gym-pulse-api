# Implementation Plan: Meal prep

**Branch**: `claude/keen-bell-fec4o8` | **Date**: 2026-12-30 | **Spec**: [spec.md](./spec.md)

**Input**: Feature specification from `/specs/051-meal-prep/spec.md`

**Status**: The spec was approved on 2026-12-30: the owner confirmed Q1 to Q3 and Q5 as written
("defaults are fine"). The choices this plan recommended for part 3 were put to the owner in the
same message and stand as written: the pantry grows before part 3 is built, the default model, the
server-side model fallback only without an SDK upgrade, and a privacy line before anyone but the
owner uses drafts.

## Summary

Three parts, two of them here.

**Part 1, the prep list (contract 1.31.0).** An athlete adds a batch from a saved meal with a
number of portions. Two new owner-scoped tables hold the batch and a copy of the meal's items; no
values are stored. One read returns what is to cook, what is ready, the last ten finished, and a
shopping list computed from the batches still to cook. Logging a portion runs in one transaction
under the existing `nutrition:` lock: it inserts ordinary `food_entries` rows with spec 014's
maths and takes one off the count. Five additive routes under `/api/v1/nutrition`.

**Part 2, prep against the daily target.** No change to this service.

**Part 3, Build my prep (contract 1.32.0).** One request builds a draft from the athlete's daily
target; nothing is stored. Claude writes it by default, choosing foods from a pantry bundled with
the service; the service sizes every meal to its share of the target with the calculator's solver
and computes every number from food facts. The service's own engine writes the draft whenever
Claude is not configured, fails, is too slow, or the athlete is past the daily limit, so a draft
request is never refused for those reasons. A second request saves the draft as saved meals and
batches to cook in one transaction. Two additive routes and one ledger table.

## Workflow and Specialist Scope

- **Feature**: `gympulse-meal-prep`, new scope built on shipped specs 014, 028, and 032; sibling
  [app spec](../../../gym-pulse-app/specs/082-meal-prep/spec.md). This repository ships and
  deploys first, part by part.
- **gym-pulse-api-engineering**: route shape, validation placement, transaction design, error
  codes, migrations (this plan, `research.md`, `data-model.md`, `contracts/`).
- **gym-pulse-cross-repo-delivery**: additive rollout and mixed-version behaviour; the prep read
  doubles as the capability probe and carries full `Food` objects because the app logs a portion
  offline (`research.md` D3, D6, D17).
- **supabase-postgres-best-practices**: partial indexes for the open and finished lists, check
  constraints that keep the count and the state consistent, RLS and the runtime-role policy on
  every new table (`data-model.md`).
- **Claude API reference** (agent tooling): model, effort, structured output, stop reasons,
  caching, and cost for the part 3 provider call (`research.md` D12). Recheck against the live
  documentation at implementation.
- **gym-pulse-engineering-lead**: owns the two-repo sequence. Single-agent execution: one lane,
  sequential design, overlapping files.

## Technical Context

**Language/Version**: Go 1.26+

**Primary Dependencies**: chi, pgx/pgxpool, google/uuid; `anthropic-sdk-go` v1.84.0, already a
dependency (no additions, no upgrade)

**Storage**: PostgreSQL; new `prep_batches`, `prep_batch_items` (part 1) and
`prep_draft_generations` (part 3); no change to existing tables

**Testing**: Go unit and handler tests with stub DAOs and a fake draft writer; DAO tests behind
the `integration` tag against a migrated PostgreSQL; `./scripts/gate.sh`,
`./scripts/smoke-toggle.sh`, `./scripts/validate-database-design.sh`,
`./scripts/validate-supabase-security.sh`

**Target Platform**: Linux HTTP service and Supabase-hosted PostgreSQL

**Project Type**: Go web service

**Performance Goals**: A portion log is one transaction with one food read, at most 20 entry
inserts, one day rollup, and one batch update (SC-001). The prep read is four queries for at most
30 batches x 20 items. An engine draft answers in under 2 seconds; a Claude-written draft answers
or falls back within 30 seconds (SC-010).

**Constraints**: Additive only (FR-019); owner-scoped with the shared 404; no values stored on a
batch (FR-005); all-or-nothing log and accept (FR-009, FR-029); entries carry no link to a batch;
no model-written number returned (FR-024); the provider receives no identity, body number,
history, or logged food (FR-028); the provider call is never made inside a database transaction

**Scale/Scope**: Part 1: one migration (two tables), one model file, one DAO, one service, one
handler, five routes, export and account-deletion additions, contract and schema documentation,
one smoke step. Part 3: one migration (one table), one exported entry point in
`internal/nutritionplan`, a draft writer interface with one adapter, one service, two routes,
four configuration values, contract documentation, one smoke step.

## Constitution Check

*GATE: Passed before Phase 0 and re-checked after Phase 1 design.*

- [x] Contract changes are identified in `contracts/meal-prep.openapi.yaml` and land in
  `docs/CONTRACTS.md` as "Meal prep (contract 1.31.0)" after "Saved meals", with one line in "Data
  export" for `nutrition.prep_batches`; part 3 adds its routes to the same section as 1.32.0.
- [x] Authentication, ownership, idempotency, revision, and error behaviour are specified: batches
  are read and locked by `(user_id, id)` with the shared 404; add, change, remove, log, and accept
  use `Idempotency-Key` equal to `operation_key` with ledger replay; change and remove take
  `expected_revision`, stale → `REVISION_CONFLICT` with the batch as `resource`; the log takes no
  revision and never fails on the count; one new stable code `PREP_BATCH_LIMIT_REACHED`; item
  faults are `VALIDATION_ERROR` on `items` with `details.index`; a draft request stores nothing
  and needs no key.
- [x] Tests are identified before implementation in `quickstart.md`, including contract smoke,
  schema-document validation, the PostgreSQL integration suite, and the provider-boundary test.
- [x] Each migration creates tables with RLS, Data API revoke, and the runtime-role policy and
  touches no existing table or row. Down migrations drop the new tables; batches are lost, logged
  entries and saved meals are not.
- [x] New dependency: none. New layer: none (handler → service → DAO; the draft writer sits behind
  an interface as the program generator does). New concurrency: none; writes serialise under the
  existing per-athlete `nutrition:` advisory lock.
- [x] Privacy: the provider request is built by a pure function with a boundary test; the request
  in words, the draft, and the target are never logged or stored. The app's privacy text needs the
  owner's wording before part 3 reaches anyone but the owner (`research.md`, open items).
- [x] `docs/PRODUCT.md`: the Nutrition section's amendment is written in the spec and applied by
  the owner in the workspace repository; it is not available in this checkout.

## Project Structure

### Documentation (this feature)

```text
specs/051-meal-prep/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/meal-prep.openapi.yaml
├── checklists/requirements.md
└── tasks.md                                          # next stage
```

### Source Code (repository root)

Part 1:

```text
cmd/server/main.go                                    # wire DAO, service, handler
docs/CONTRACTS.md                                     # "Meal prep" section; export line; codes; version
docs/DATABASE_DESIGN.md                               # two table sections, index rows, counts, FK matrix
migrations/064_create_prep_batches.{up,down}.sql
internal/
├── dao/{prep_dao.go,prep_dao_test.go}                # list, add, change, remove, log transactions
├── dao/prep_integration_test.go                      # //go:build integration
├── dao/account_dao.go                                # delete prep_batches before user_foods
├── dao/export_dao.go                                 # readExportPrepBatches
├── dao/supabase_security_migration_test.go           # expect the new tables
├── handler/{prep.go,prep_test.go}                    # five routes
├── handler/response.go                               # PREP_BATCH_LIMIT_REACHED mapping
├── model/{prep.go,prep_test.go}                      # PrepBatch, items, list, shopping line, requests, limit error
├── model/export.go                                   # ExportPrepBatch under ExportNutrition
├── router/router.go                                  # routes under /api/v1/nutrition
└── service/{prep_svc.go,prep_svc_test.go}            # validation, local-date rule, hashing, shopping list
scripts/smoke.sh                                      # add → list → cook → log → replay → change → remove
```

Part 3:

```text
migrations/065_create_prep_draft_generations.{up,down}.sql
internal/
├── nutritionplan/prep.go (+ test)                    # meals for chosen headings; size a food list to a meal
├── nutritionplan/pantry.go (+ test)                  # the foods a draft may use
├── service/prep_draft_svc.go, prep_draft_writer.go (+ tests)                  # PrepDraftWriter interface, check, fallback, text screen
├── service/prep_draft_anthropic.go (+ test)          # request builder and adapter
├── dao/prep_draft_dao.go (+ integration test)        # generation ledger; accept transaction
├── dao/saved_meal_dao.go                             # create body as a transaction-level helper
├── config/config.go (+ test)                         # PREP_DRAFT_PROVIDER, _MODEL, _DAILY_LIMIT, _TIMEOUT
├── handler/prep.go, router/router.go                 # two routes
.env.example, docs/CONTRACTS.md, scripts/smoke.sh
```

**Structure Decision**: A separate prep DAO, service, and handler beside the saved-meal ones. The
prep DAO shares the package-level helpers the entry and meal DAOs already use inside
`internal/dao` (`lockUserDomain`, `findIdempotency`, `insertIdempotency`, `listFoodsByIDs`,
`lockNutritionDay`, `insertFoodEntry`, `recomputeNutritionDay`), so the day rollup keeps one
implementation. The typed-totals conversion is mirrored as the meal DAO mirrors it, because a
static test pins that block inside `CreateEntry` and a test is never weakened to make room for a
refactor. The same rule applies to the saved-meal create helper in part 3: if a static test pins
its body, the accept transaction calls the DAO's own unexported steps without moving them.

## Design Assessment

| Concern | Decision |
| --- | --- |
| Contract | `GET /nutrition/prep`; `POST /nutrition/prep/batches`; `PUT/DELETE /nutrition/prep/batches/{id}`; `POST /nutrition/days/{date}/prep-logs`; part 3 `POST /nutrition/prep/drafts` and `POST /nutrition/prep/drafts/accept`. Statuses 200/201/204/404/409/422; collections `[]`, never `null` |
| Identity and ownership | `userID` from the auth middleware through handler → service → DAO; every batch query filters `user_id`; a batch's items come from a meal read by `(user_id, id)` |
| Invariant placement | Database: count within portions, to-cook has every portion, finished follows the count, item rules as saved meals. Transaction: 20-open-batch count, all-or-nothing log and accept, the count floor. Service: request shape, local-date rule, hashing, shopping list, draft check |
| Transaction and races | One transaction per mutation under `nutrition:`; lock order advisory lock → batch row → day row, the order meal logs use. Two devices logging from one batch serialise on the advisory lock |
| State | Derived from `cooked_at` and `portions_left`, never stored (research D2) |
| Offline log | The log takes no revision and cannot fail on the count, so the app may queue it; it advances the revision so a stale stepper edit is caught (research D3) |
| Drafts | Claude proposes foods and words; the service sizes and computes; the engine checks and is the fallback; the limit and failures never block (research D8, D10 to D13, D15) |
| Provider boundary | Per-heading targets, days, headings, food choices, pantry, and the request in words. Built by a pure function with a test. Nothing logged but status and token counts |
| Compatibility | Additive; older apps never call the routes and see entries a portion logged as ordinary entries and accepted meals as ordinary saved meals |
| Evidence | See `quickstart.md` |

## Risks

| Risk | Handling |
| --- | --- |
| A pantry of 18 foods makes a Claude-written draft little different from the engine's | Part 3's value depends on growing the pantry (research D10). That is its own task and needs USDA values checked with the service's key. Decide the pantry before part 3 is built |
| The two-factor sizing cannot bring an unusual dish within one tenth | That heading is written by the engine instead; the draft still answers (research D11). The matrix in `quickstart.md` measures how often |
| Cost of drafts | Under 10 cents a draft by estimate, bounded by the daily limit; measured before part 3 is turned on for anyone but the owner (research D12, quickstart part 3 step 9) |
| Claude API facts change | `research.md` D12 records them as of 2026-12-10; recheck at implementation. The adapter reads the stop reason first and treats anything unexpected as "fall back" |

## Complexity Tracking

No constitution violations. The items table is the normal form for an ordered list with foreign
keys, as for saved meals. The second generator (Claude beside the engine) is the owner's decision
on spec question Q4; the engine is needed in any case as the checker.
