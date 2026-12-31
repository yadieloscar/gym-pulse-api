# Tasks: Meal prep

**Input**: [spec.md](spec.md), [plan.md](plan.md), [data-model.md](data-model.md), [research.md](research.md), [quickstart.md](quickstart.md), [contract](contracts/meal-prep.openapi.yaml) | **Feature ID**: `gympulse-meal-prep`

Tests are required by the constitution and by SC-002 to SC-012. Part 1 (phases 1 to 8) is one
delivery and is contract 1.31.0. Part 3 (phases 9 to 13) is a second delivery and is contract
1.32.0. Part 2 has no task here.

## Phase 1: Setup

- [x] T001 Fetch `origin/main`, confirm the next free migration number (064) and the contract version (1.31.0; 1.30.0 was taken on main and merged in), and record the baseline: `./scripts/gate.sh` on the branch before any code. Stop if it is red.

## Phase 2: Foundational

- [x] T002 Create `migrations/064_create_prep_batches.up.sql` and `.down.sql`: `prep_batches`, `prep_batch_items`, the three checks, the partial indexes, RLS, Data API revocation, runtime-role policy and grants (data-model.md)
- [x] T003 Document both tables, indexes, FK matrix rows, counts, and the migration in `docs/DATABASE_DESIGN.md`; update expectations in `internal/dao/supabase_security_migration_test.go`; run `./scripts/validate-database-design.sh`
- [x] T004 [P] Add `PrepBatch`, `PrepBatchItem`, `PrepList`, `ShoppingLine`, `DraftsOffer`, `AddPrepBatchRequest`, `ChangePrepBatchRequest`, `LogPrepRequest`, `PrepLogged`, outcomes, `PrepBatchLimitError`, state-from-data, and the shopping sum in `internal/model/prep.go` with unit tests in `internal/model/prep_test.go` (state transitions; the shopping matrix of quickstart FR-006)
- [x] T005 Map `PrepBatchLimitError` to `409 PREP_BATCH_LIMIT_REACHED` (`details.limit`) in `internal/handler/response.go`

## Phase 3: User Story 1 - List what I will cook (P1)

**Independent test**: add 5 portions of a three-item meal → `201`, `to_cook`, items copied in order; the read lists it with what one portion gives; the 21st open batch → `409`.

- [x] T006 [P] [US1] Service tests for portions, note, meal id, operation key, and hashing in `internal/service/prep_svc_test.go`
- [x] T007 [P] [US1] Handler tests for `201`, `422` shapes with `details.field`, `404`, the `409` limit, and header mismatch in `internal/handler/prep_test.go`
- [x] T008 [US1] Implement `AddBatch` in `internal/dao/prep_dao.go` (lock, ledger replay, meal lock by owner, open count, insert, item copy, ledger write)
- [x] T009 [US1] Implement `ListPrep` in the DAO (open, ten finished, items, foods in one read-only transaction)
- [x] T010 [US1] Implement validation, hashing, and response assembly (item values, totals, `available`, batch amounts, lists by state, `drafts` disabled) in `internal/service/prep_svc.go`
- [x] T011 [US1] Implement `List` and `Add` in `internal/handler/prep.go`; wire routes in `internal/router/router.go` and the DAO, service, and handler in `cmd/server/main.go`; router test

## Phase 4: User Story 2 - One shopping list (P1)

**Independent test**: two to-cook batches sharing a food → one line with the sum; mark one cooked → its amounts leave the list.

- [x] T012 [US2] Build `shopping` in the service from the to-cook batches with the model's sum; service tests for same-serving, mixed-serving, unavailable food, and order by name

## Phase 5: User Story 3 - Cook, then log a portion (P1)

**Independent test**: mark cooked → `ready` with every portion; log a portion → one entry per item in order, day totals equal the sum, count down by one; retry → same body, count unchanged; log at zero → entries land, count stays zero.

- [x] T013 [P] [US3] Service tests for the date rule, section, and hashing of a prep log; handler tests for `201`, `404`, `422`
- [x] T014 [US3] Implement `LogPortion` in `internal/dao/prep_dao.go` (lock, replay, batch row lock, item resolution by label, snapshots, day lock, typed-totals conversion mirrored from the meal DAO, ordered inserts, one rollup, cook-if-needed, count floor, finished stamp, revision, ledger) with a static order test in `internal/dao/prep_dao_test.go`
- [x] T015 [US3] Implement `LogPortion` in the service and handler; route `POST /nutrition/days/{date}/prep-logs`; router test
- [x] T016 [US3] Implement `ChangeBatch` for `cooked` in the DAO, service, and handler; route `PUT /nutrition/prep/batches/{id}`

## Phase 6: User Story 4 - Correct or remove a batch (P2), and User Story 5 - Prep again (P3)

**Independent test**: portions on a to-cook batch, portions left on a cooked one (0 finishes, 1 reopens), note set and cleared, stale revision → `409` with the batch; remove → `204`; logged days unchanged. A finished batch still carries `source_meal_id` while the meal exists.

- [x] T017 [P] [US4] Service and handler tests for `portions`, `portions_left`, `note`, wrong-state fields, the reopen limit, revision, and replay statuses
- [x] T018 [US4] Complete `ChangeBatch` (field order of data-model.md) and implement `RemoveBatch` in the DAO, service, and handler; route `DELETE /nutrition/prep/batches/{id}`
- [x] T019 [US5] Confirm by test that `source_meal_id` is returned on every state and becomes `null` when the meal is deleted (no new route: prepping again is `AddBatch`)

## Phase 7: Cross-cutting

- [x] T020 Delete `prep_batches` before `user_foods` in `internal/dao/account_dao.go` with its static test
- [x] T021 Add `nutrition.prep_batches` to `internal/model/export.go` and `internal/dao/export_dao.go` with test updates
- [x] T022 PostgreSQL integration tests in `internal/dao/prep_integration_test.go` (`//go:build integration`): every row of quickstart's part 1 table that says "Integration", including two connections logging at once, the count property test, ownership, and byte-identical logged days
- [x] T023 Document "Meal prep (contract 1.31.0)", the new code, the export line, and the version history in `docs/CONTRACTS.md`; regenerate Swagger if the repository generates it
- [x] T024 Add a smoke step to `scripts/smoke.sh`: save a meal → add a batch → list → cook → log → replay → change → stale → remove → day keeps entries

## Phase 8: Verification (part 1)

- [x] T025 Run `./scripts/gate.sh`, `./scripts/smoke-toggle.sh`, the integration suite, and `./scripts/validate-supabase-security.sh` on a migrated database; record commands and results below, marking anything not run as unverified
- [x] T026 Run the analyze stage across spec, plan, and tasks for part 1 and record findings

## Phase 9: Part 3 foundations

- [ ] T027 Decide the pantry with the owner's key available: check each added USDA food against FoodData Central, record FDC ids, roles, tags, units, and steps in `internal/nutritionplan/pantry.go` with a test that every pantry food has a role and positive densities
- [x] T028 Create the migration for `prep_draft_generations` with the security block; document it; update the security test expectations
- [x] T029 [P] Add `BuildPrepMeals` (chosen headings, day target, variant) and `SizeFoods` (a food list to a meal target, two factors, bounds, steps) in `internal/nutritionplan/prep.go` with the matrix test of quickstart FR-023; the calculator's existing tests must pass unchanged
- [x] T030 [P] Add configuration `PREP_DRAFT_PROVIDER`, `PREP_DRAFT_MODEL`, `PREP_DRAFT_DAILY_LIMIT`, `PREP_DRAFT_TIMEOUT` in `internal/config/config.go` with tests; `.env.example`

## Phase 10: User Story 6 - Ask for a draft (P1)

- [x] T031 [P] [US6] Service tests with a fake writer: validation, no target, sizing targets with derived macros, engine answer with no key, exclusions that cannot reach the target
- [x] T032 [US6] Implement the draft service in `internal/service/prep_draft_svc.go` (with `prep_draft_writer.go`): target read, sizing targets, engine draft, shopping list, `drafts` offer
- [x] T033 [US6] Handler and route `POST /nutrition/prep/drafts`; `drafts.enabled` true on the prep read

## Phase 11: User Story 8 - Ask in my own words (P1)

- [x] T034 [P] [US8] Provider-boundary test on the pure request builder (what is sent, what never is) and adapter tests for each stop reason and failure in `internal/service/prep_draft_anthropic_test.go`
- [x] T035 [US8] Implement the request builder and Anthropic adapter in `internal/service/prep_draft_anthropic.go` (cached system block with the pantry, structured output with enums, effort set, stop reason read first)
- [x] T036 [US8] Implement the Claude path in the service: ledger reservation and settle in `internal/dao/prep_draft_dao.go`, the check and sizing of a Claude-written meal, the text screen, per-heading and whole-draft fallback, `fallback_reason`, `resets_at`; log capture test that no request text is logged

## Phase 12: User Story 7 - Use the draft (P1)

- [x] T037 [P] [US7] Service and handler tests for accept: shapes, limits, `details.meal` and `details.index`, replay
- [x] T038 [US7] Implement the accept transaction in the DAO on the saved-meal create steps (free names, both limits, all or nothing), the service, the handler, and the route; integration tests

## Phase 13: Verification (part 3)

- [x] T039 Document drafts and accept as contract 1.32.0 in `docs/CONTRACTS.md`; smoke step with the engine provider; deletion and export coverage for `prep_draft_generations`
- [x] T040 Run the gate, smoke, and integration suites; record results
- [ ] T041 With the owner's agreement on the spend, run a measured set of drafts against the provider (cost, latency, cache reads, fallback rate) and record it; recheck research D12 against the live Claude API documentation
- [x] T042 Amendment A1 (spec.md): the engine writes prep drafts unless `PREP_DRAFT_PROVIDER=claude` and a key are both set; config test, README, `.env.example`, CONTRACTS.md wording. T041 stays open and comes before Claude is turned on anywhere

## Verification record

### Part 1 (contract 1.31.0), run 2026-12-30 in a cloud session

Tools: Go 1.26.12 (the version `go.mod` pins), golangci-lint v2.11.4, gitleaks 8.24.3, swag v1.16.4,
PostgreSQL 16 on `127.0.0.1:15432` with the CI roles (`scripts/ci/runtime-role.sql`). Docker was
not available, so the API was started from a local build with the environment CI's smoke job uses.

| Check | Command | Result |
|---|---|---|
| Baseline before any code | `./scripts/gate.sh` on the branch after merging `origin/main` | Every step passed except "Reachable vulnerability scan", which the session's network blocked at the time |
| Migration applies | `go run ./cmd/migrate` | `migrations complete version=64` |
| Unit, handler, router, static DAO, migration lint | `go test ./... -count=1` | Pass |
| Lint | `golangci-lint run ./...` | 0 issues |
| Database design drift | `./scripts/validate-database-design.sh` | Pass: 51 tables, 550 columns, 63 named indexes |
| Live security check | `./scripts/validate-supabase-security.sh` | Pass: RLS on, no Data API privileges, runtime role has DML and policies only |
| PostgreSQL integration, both packages | `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate -count=1` | Pass (14 new tests in `prep_integration_test.go`; the migration round trip and re-run of 064 included) |
| Wire-level smoke | `./scripts/smoke.sh` against the local API | 63 passed, 0 failed (step 13k2 is meal prep) |
| Full gate on the commit | `./scripts/gate.sh` | Passed, every step, the vulnerability scan included (run after the owner allowed `vuln.go.dev` for this session's environment) |

Not run, and why:

- **`./scripts/smoke-toggle.sh`**: it recreates the Docker container, and no Docker daemon runs in
  this session. `./scripts/smoke.sh` was run directly against an API started with the same
  settings (`ENVIRONMENT=test`, HMAC secret, empty JWKS URL, one query connection).
- The `container-scan` CI job (the gate does not run it).
- The food search steps of the smoke script reach Open Food Facts, which this network refuses; those
  steps already tolerate an unreachable source and passed.

### Part 3 (contract 1.32.0), run 2026-12-31 in a cloud session

Same tools and local database as part 1. No request was sent to the model provider: every provider
test runs against a local fixture server, and no API key was present.

| Check | Command | Result |
|---|---|---|
| Baseline before any code | `go build ./...`, `go test ./...` | Pass |
| Migration applies | `ENVIRONMENT=test go run ./cmd/migrate` | `migrations complete version=65` |
| Unit, handler, router, static DAO, migration lint | `go test ./... -count=1` | Pass |
| Coverage of the service package | `go test -coverprofile ./internal/service` | 92.8% of statements (target above 90%) |
| Engine matrix (FR-023) | `go test ./internal/nutritionplan` | Pass: more than 10,000 meals, none unfilled, each within a tenth of its share |
| Provider boundary (FR-027) | `TestPrepDraftBriefHoldsNothingAboutTheAthlete`, `TestBuildPrepDraftRequestSendsOnlyTheBrief` | Pass: the request holds the model, the fixed system block and schema, and one user turn built from the brief |
| The request in words is never logged | `TestTheRequestInWordsIsNeverLogged`, `TestAnthropicPrepDraftWriterTreatsEveryFailureAsUnavailable` | Pass. The second test found a real leak while it was written: an unrecognised stop reason was logged as the provider sent it. It is now logged as `other` |
| PostgreSQL integration, both packages | `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate -count=1` | Pass (9 new tests in `prep_draft_integration_test.go`: the ledger's limit, counting rule, concurrency, constraints and deletion; accept's batches, name numbering, replay, all-or-nothing, and both limits) |
| Database design drift | `./scripts/validate-database-design.sh` | Pass: 52 tables, 557 columns, 64 named indexes |
| Live security check | `./scripts/validate-supabase-security.sh` | Pass |
| Wire-level smoke | `./scripts/smoke.sh` against a local API started with CI's smoke settings | 64 passed, 0 failed (step 13k3 is prep drafts, with the engine as the writer) |
| Full gate | `./scripts/gate.sh` on commit `9547a22` | Passed, every step (secret scan, docs, database design drift, contract drift, lint, build, vulnerability scan, tests, coverage) |

Not run, and why:

- **T027, the pantry**: not grown. It needs FoodData Central and the service's key.
- **T041, a measured run against the provider**: needs the owner's agreement on the spend and a
  key. Until then cost, latency, cache reads, and how often the 30-second deadline falls back to
  the engine are unmeasured, and no Claude-written draft has been produced by the real provider.
- `./scripts/smoke-toggle.sh` and the `container-scan` job: no Docker daemon in this session.

### Amendment A1 and the merge of main, run 2026-12-31 in a cloud session

- `main` was merged in (the gate now also runs the image scan and the smoke job). The merge had no
  conflict but broke one thing silently: `main` moved the smoke script's scratch files to a
  per-run folder, and the meal prep steps still read the old path, so the batch step failed.
  Fixed in `scripts/smoke.sh`.
- `./scripts/gate.sh`: every step of the `ci` job passed (secret scan, Swagger drift, database
  design, contract drift, lint, build, govulncheck, tests, the 90% coverage gate). The
  `container-scan` and `smoke` jobs **failed here and are unverified as the gate runs them**: the
  image build cannot reach the Alpine package mirror from this session, so no image was built or
  scanned and the Compose stack never started. The gate record for the commit is a failure, and
  no `local-gate` status was posted (GitHub refused the write from this session).
- The smoke job's steps were run by hand against the same code built natively, with a local
  PostgreSQL 16 holding the runtime role: migrations applied by `./cmd/migrate`, the API booted
  with the smoke stack's settings, the security validator passed, `scripts/smoke.sh` passed
  **64 of 64**, and the DAO integration suite and the migration checks passed. That run had a
  placeholder `ANTHROPIC_API_KEY` and no `PREP_DRAFT_PROVIDER`: the engine wrote the drafts, which
  is amendment A1 seen on the wire.
- Before merge, on a machine with Docker: `./scripts/gate.sh`, for the image build, the Trivy
  scan, and the smoke job as CI runs it.

### Analyze stage, part 1

Read `spec.md`, `plan.md`, `data-model.md`, `quickstart.md`, the OpenAPI file, and this list against
the code. Findings, all settled:

1. `data-model.md` said the service attaches item values; the DAO does, as the saved-meal DAO does,
   because the idempotency ledger stores the full answer. The document was corrected.
2. `data-model.md` showed hand-written RLS and grant statements; migrations since 044 call
   `gym_pulse_private.secure_table`, and 064 does too. The document was corrected.
3. T012 placed the shopping sum in the service. It is the pure `model.PrepShopping`, called by
   `model.NewPrepList`, with a fixed case and a 60-seed property test in `internal/model`; the
   service test covers the lists by state.
4. The OpenAPI text for `cooked: true` could be read as resetting the count of a batch that is
   already cooked. The rule built and documented in `docs/CONTRACTS.md` is that the value the
   batch already has changes nothing. The OpenAPI text now says so.
5. Strict migrations (043 and later) must be re-runnable, so 064 uses `IF NOT EXISTS`; the lint test
   caught the first draft.
6. FR-009 (an item that no longer resolves) cannot happen through the API: the foreign keys keep
   every food. It is still enforced and tested, by giving an own food facts that are not plausible.
7. `docs/CONTRACTS.md` has no version-history section, so T023's "version history" is the
   `Contract version:` line and the section's own "contract 1.31.0" note.

Still open for the owner (none blocks part 1 of the API):

- The Nutrition wording in the workspace `docs/PRODUCT.md` lives outside this repository; the
  amendment proposed in `spec.md` has not been applied.
- Part 3 needs the pantry values checked against FoodData Central with the service's key (T027) and
  agreement on what a measured run against the model provider may cost (T041).
