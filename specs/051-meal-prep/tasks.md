# Tasks: Meal prep

**Input**: [spec.md](spec.md), [plan.md](plan.md), [data-model.md](data-model.md), [research.md](research.md), [quickstart.md](quickstart.md), [contract](contracts/meal-prep.openapi.yaml) | **Feature ID**: `gympulse-meal-prep`

Tests are required by the constitution and by SC-002 to SC-012. Part 1 (phases 1 to 8) is one
delivery and is contract 1.31.0. Part 3 (phases 9 to 13) is a second delivery and is contract
1.32.0. Part 2 has no task here.

## Phase 1: Setup

- [ ] T001 Fetch `origin/main`, confirm the next free migration number (064) and the contract version (1.31.0; 1.30.0 was taken on main and merged in), and record the baseline: `./scripts/gate.sh` on the branch before any code. Stop if it is red.

## Phase 2: Foundational

- [ ] T002 Create `migrations/064_create_prep_batches.up.sql` and `.down.sql`: `prep_batches`, `prep_batch_items`, the three checks, the partial indexes, RLS, Data API revocation, runtime-role policy and grants (data-model.md)
- [ ] T003 Document both tables, indexes, FK matrix rows, counts, and the migration in `docs/DATABASE_DESIGN.md`; update expectations in `internal/dao/supabase_security_migration_test.go`; run `./scripts/validate-database-design.sh`
- [ ] T004 [P] Add `PrepBatch`, `PrepBatchItem`, `PrepList`, `ShoppingLine`, `DraftsOffer`, `AddPrepBatchRequest`, `ChangePrepBatchRequest`, `LogPrepRequest`, `PrepLogged`, outcomes, `PrepBatchLimitError`, state-from-data, and the shopping sum in `internal/model/prep.go` with unit tests in `internal/model/prep_test.go` (state transitions; the shopping matrix of quickstart FR-006)
- [ ] T005 Map `PrepBatchLimitError` to `409 PREP_BATCH_LIMIT_REACHED` (`details.limit`) in `internal/handler/response.go`

## Phase 3: User Story 1 - List what I will cook (P1)

**Independent test**: add 5 portions of a three-item meal → `201`, `to_cook`, items copied in order; the read lists it with what one portion gives; the 21st open batch → `409`.

- [ ] T006 [P] [US1] Service tests for portions, note, meal id, operation key, and hashing in `internal/service/prep_svc_test.go`
- [ ] T007 [P] [US1] Handler tests for `201`, `422` shapes with `details.field`, `404`, the `409` limit, and header mismatch in `internal/handler/prep_test.go`
- [ ] T008 [US1] Implement `AddBatch` in `internal/dao/prep_dao.go` (lock, ledger replay, meal lock by owner, open count, insert, item copy, ledger write)
- [ ] T009 [US1] Implement `ListPrep` in the DAO (open, ten finished, items, foods in one read-only transaction)
- [ ] T010 [US1] Implement validation, hashing, and response assembly (item values, totals, `available`, batch amounts, lists by state, `drafts` disabled) in `internal/service/prep_svc.go`
- [ ] T011 [US1] Implement `List` and `Add` in `internal/handler/prep.go`; wire routes in `internal/router/router.go` and the DAO, service, and handler in `cmd/server/main.go`; router test

## Phase 4: User Story 2 - One shopping list (P1)

**Independent test**: two to-cook batches sharing a food → one line with the sum; mark one cooked → its amounts leave the list.

- [ ] T012 [US2] Build `shopping` in the service from the to-cook batches with the model's sum; service tests for same-serving, mixed-serving, unavailable food, and order by name

## Phase 5: User Story 3 - Cook, then log a portion (P1)

**Independent test**: mark cooked → `ready` with every portion; log a portion → one entry per item in order, day totals equal the sum, count down by one; retry → same body, count unchanged; log at zero → entries land, count stays zero.

- [ ] T013 [P] [US3] Service tests for the date rule, section, and hashing of a prep log; handler tests for `201`, `404`, `422`
- [ ] T014 [US3] Implement `LogPortion` in `internal/dao/prep_dao.go` (lock, replay, batch row lock, item resolution by label, snapshots, day lock, typed-totals conversion mirrored from the meal DAO, ordered inserts, one rollup, cook-if-needed, count floor, finished stamp, revision, ledger) with a static order test in `internal/dao/prep_dao_test.go`
- [ ] T015 [US3] Implement `LogPortion` in the service and handler; route `POST /nutrition/days/{date}/prep-logs`; router test
- [ ] T016 [US3] Implement `ChangeBatch` for `cooked` in the DAO, service, and handler; route `PUT /nutrition/prep/batches/{id}`

## Phase 6: User Story 4 - Correct or remove a batch (P2), and User Story 5 - Prep again (P3)

**Independent test**: portions on a to-cook batch, portions left on a cooked one (0 finishes, 1 reopens), note set and cleared, stale revision → `409` with the batch; remove → `204`; logged days unchanged. A finished batch still carries `source_meal_id` while the meal exists.

- [ ] T017 [P] [US4] Service and handler tests for `portions`, `portions_left`, `note`, wrong-state fields, the reopen limit, revision, and replay statuses
- [ ] T018 [US4] Complete `ChangeBatch` (field order of data-model.md) and implement `RemoveBatch` in the DAO, service, and handler; route `DELETE /nutrition/prep/batches/{id}`
- [ ] T019 [US5] Confirm by test that `source_meal_id` is returned on every state and becomes `null` when the meal is deleted (no new route: prepping again is `AddBatch`)

## Phase 7: Cross-cutting

- [ ] T020 Delete `prep_batches` before `user_foods` in `internal/dao/account_dao.go` with its static test
- [ ] T021 Add `nutrition.prep_batches` to `internal/model/export.go` and `internal/dao/export_dao.go` with test updates
- [ ] T022 PostgreSQL integration tests in `internal/dao/prep_integration_test.go` (`//go:build integration`): every row of quickstart's part 1 table that says "Integration", including two connections logging at once, the count property test, ownership, and byte-identical logged days
- [ ] T023 Document "Meal prep (contract 1.31.0)", the new code, the export line, and the version history in `docs/CONTRACTS.md`; regenerate Swagger if the repository generates it
- [ ] T024 Add a smoke step to `scripts/smoke.sh`: save a meal → add a batch → list → cook → log → replay → change → stale → remove → day keeps entries

## Phase 8: Verification (part 1)

- [ ] T025 Run `./scripts/gate.sh`, `./scripts/smoke-toggle.sh`, the integration suite, and `./scripts/validate-supabase-security.sh` on a migrated database; record commands and results below, marking anything not run as unverified
- [ ] T026 Run the analyze stage across spec, plan, and tasks for part 1 and record findings

## Phase 9: Part 3 foundations

- [ ] T027 Decide the pantry with the owner's key available: check each added USDA food against FoodData Central, record FDC ids, roles, tags, units, and steps in `internal/nutritionplan/pantry.go` with a test that every pantry food has a role and positive densities
- [ ] T028 Create the migration for `prep_draft_generations` with the security block; document it; update the security test expectations
- [ ] T029 [P] Add `BuildPrepMeals` (chosen headings, day target, variant) and `SizeFoods` (a food list to a meal target, two factors, bounds, steps) in `internal/nutritionplan/prep.go` with the matrix test of quickstart FR-023; the calculator's existing tests must pass unchanged
- [ ] T030 [P] Add configuration `PREP_DRAFT_PROVIDER`, `PREP_DRAFT_MODEL`, `PREP_DRAFT_DAILY_LIMIT`, `PREP_DRAFT_TIMEOUT` in `internal/config/config.go` with tests; `.env.example`

## Phase 10: User Story 6 - Ask for a draft (P1)

- [ ] T031 [P] [US6] Service tests with a fake writer: validation, no target, sizing targets with derived macros, engine answer with no key, exclusions that cannot reach the target
- [ ] T032 [US6] Implement the draft service in `internal/service/prep_draft.go`: target read, sizing targets, engine draft, shopping list, `drafts` offer
- [ ] T033 [US6] Handler and route `POST /nutrition/prep/drafts`; `drafts.enabled` true on the prep read

## Phase 11: User Story 8 - Ask in my own words (P1)

- [ ] T034 [P] [US8] Provider-boundary test on the pure request builder (what is sent, what never is) and adapter tests for each stop reason and failure in `internal/service/prep_draft_anthropic_test.go`
- [ ] T035 [US8] Implement the request builder and Anthropic adapter in `internal/service/prep_draft_anthropic.go` (cached system block with the pantry, structured output with enums, effort set, stop reason read first)
- [ ] T036 [US8] Implement the Claude path in the service: ledger reservation and settle in `internal/dao/prep_draft_dao.go`, the check and sizing of a Claude-written meal, the text screen, per-heading and whole-draft fallback, `fallback_reason`, `resets_at`; log capture test that no request text is logged

## Phase 12: User Story 7 - Use the draft (P1)

- [ ] T037 [P] [US7] Service and handler tests for accept: shapes, limits, `details.meal` and `details.index`, replay
- [ ] T038 [US7] Implement the accept transaction in the DAO on the saved-meal create steps (free names, both limits, all or nothing), the service, the handler, and the route; integration tests

## Phase 13: Verification (part 3)

- [ ] T039 Document drafts and accept as contract 1.32.0 in `docs/CONTRACTS.md`; smoke step with the engine provider; deletion and export coverage for `prep_draft_generations`
- [ ] T040 Run the gate, smoke, and integration suites; record results
- [ ] T041 With the owner's agreement on the spend, run a measured set of drafts against the provider (cost, latency, cache reads, fallback rate) and record it; recheck research D12 against the live Claude API documentation

## Verification record

Nothing has been run yet.
