# Quickstart: Meal prep

Shapes are in [contracts/meal-prep.openapi.yaml](./contracts/meal-prep.openapi.yaml); tables and
transactions are in [data-model.md](./data-model.md); decisions are in [research.md](./research.md).

Part 1 and part 3 are separate deliveries, each with its own baseline, gate, and deploy. Part 2
changes nothing here.

## Baseline (before any code)

`./scripts/gate.sh` on a fresh checkout of the branch. Record the result. Never build on red.

## Part 1: the prep list (contract 1.31.0)

1. Fetch `origin/main` and confirm the migration number (064 unless taken). Migration up and down:
   `prep_batches`, `prep_batch_items`, indexes, checks, RLS, Data API revoke, runtime-role policy
   and grants; `docs/DATABASE_DESIGN.md`; `./scripts/validate-database-design.sh`;
   `supabase_security_migration_test.go` expectations.
2. Model: `PrepBatch`, `PrepBatchItem`, `PrepList`, `ShoppingLine`, requests, outcomes,
   `PrepBatchLimitError`; state from data; shopping-list maths; unit tests.
3. DAO: list, add, change, remove, log, each with ledger replay; integration tests.
4. Service: request validation, local-date rule, hashing, item values and totals, shopping list,
   `drafts` (disabled in part 1).
5. Handler, routes, `response.go` mapping, wiring in `main.go`, router test.
6. `account_dao.go` deletion order; `export_dao.go` and `model/export.go`.
7. `docs/CONTRACTS.md` ("Meal prep (contract 1.31.0)" after "Saved meals", codes, export line,
   version history); smoke step; Swagger regeneration.
8. `./scripts/gate.sh`, `./scripts/smoke-toggle.sh`, the integration suite, and
   `./scripts/validate-supabase-security.sh` on a migrated database.

### Tests identified before implementation (part 1)

| Requirement | Evidence |
| --- | --- |
| FR-001, US1 | Integration: add from a three-item meal → `201`, `to_cook`, `portions_left = portions`, items and heading copied in order. Handler: `422` for portions 0 and 31, a note of 601 characters, a missing meal id; `404` for an unknown and a foreign meal |
| FR-002 | Integration: the 21st open batch → `409 PREP_BATCH_LIMIT_REACHED` with `details.limit` 20 and no row; finishing one frees a place; reopening a finished batch at the limit → the same `409` |
| FR-003, FR-004, FR-013 | Integration: the read returns `to_cook` and `ready` oldest first and at most 10 `finished` newest first; `[]` for each when empty; `state` follows the data in every transition |
| FR-005, FR-016 | Integration: change the meal's items, then delete the meal → the batch's items are unchanged and `source_meal_id` is `null`; change a food's `per_100g` → the batch's values follow; archive an own food in a batch → it still shows and logs |
| FR-006, SC-005 | Unit matrix: one food in two batches with the same serving → one line with `servings`; with different servings → one line, grams only; ready, finished, and removed batches do not count; each line equals the sum |
| FR-007, FR-012 | Integration: cook, uncook, portions while to cook, portions left while cooked (0 finishes, 1 reopens), note set and cleared; `portions` on a cooked batch and `portions_left` on a to-cook batch → `422` on that field; stale revision → `409 REVISION_CONFLICT` with the batch as `resource` |
| FR-008, FR-011 | Integration: log a portion → one entry per item in item order with `per_100g x grams x amount / 100` snapshots under the request's heading, else the batch's; onto a `manual` day → one `quick_add` under `converted`; the day's totals equal the sum |
| FR-009, SC-003 | Integration: an item that no longer resolves → `422` with `details.index`, zero entries, day unchanged, count unchanged |
| FR-010, SC-004 | Integration: log from a to-cook batch → it is cooked with `portions - 1` left; log at 0 left → entries land and the count stays 0; a property test over random log, stepper, cook, and uncook sequences keeps `0 <= portions_left <= portions` |
| FR-014 | Integration: verbatim replay of add `201`, change `200`, remove `204`, log `201` returns the same body, adds no rows, and moves no count; the same key with a different body → `409 IDEMPOTENCY_CONFLICT` |
| SC-002 | Integration: two connections log from one batch at once → both land, the count moves twice, and the day's totals equal the sum |
| FR-015, SC-006 | Integration: after a log, change, finish, and remove the batch and delete the meal → the logged day's entries and totals are byte-identical; the entries change and delete through the existing entry routes |
| FR-017, SC-007 | Integration: a second athlete gets `404` reading through, changing, removing, and logging the first athlete's batch, and adding from the first athlete's meal; account deletion leaves no batch rows |
| FR-018 | Integration: the export holds `nutrition.prep_batches` with items |
| FR-019, SC-008 | The existing nutrition, food, saved-meal, and calculator tests and smoke steps pass unchanged |
| FR-020 | `docs/CONTRACTS.md` in the same change; the contract check in the gate |

## Part 3: drafts (contract 1.32.0)

1. Migration: `prep_draft_generations` with the security block.
2. `internal/nutritionplan`: an exported entry point that builds meals for chosen headings from a
   day target with a `variant`, and one that sizes a given list of foods to a meal target. No
   existing function changes; the calculator's tests pass unchanged.
3. The pantry: the calculator's 18 foods first. Growing it is a separate task that checks each
   added food against USDA with the service's key.
4. `PrepDraftWriter` interface with the Anthropic adapter and a fake; a pure request builder.
5. Service: target read, sizing targets (research D9), provider gate and ledger, Claude draft
   check (research D11), engine fallback, shopping list, text screen.
6. DAO: accept transaction on top of the saved-meal create helper; ledger for drafts.
7. Config: `PREP_DRAFT_PROVIDER` (`engine` by default; `claude` turns Claude on and needs the
   key; amended, see spec.md FR-028), `PREP_DRAFT_MODEL`, `PREP_DRAFT_DAILY_LIMIT`, `PREP_DRAFT_TIMEOUT`; `.env.example`;
   deployment notes. The key is the existing `ANTHROPIC_API_KEY`.
8. Handler, routes, contract section, smoke step with the engine provider, gate.
9. A measured run against the provider with the owner's key (cost, latency, cache hits), agreed
   with the owner before it is run, because it spends money.

### Tests identified before implementation (part 3)

| Requirement | Evidence |
| --- | --- |
| FR-021, FR-026 | Service: no target → `422` on `target`; a target without calories → `422` on `target`; days 0 and 8, no headings, a repeated heading, a request of 201 characters → `422` on that field; nothing is written to any athlete table |
| FR-022, FR-023, SC-009 | Matrix (every goal, small and large bodies, 1 to 7 days, every heading subset, each exclusion): every meal's calories and protein are within one tenth of its share; `day` equals the sum of the meals; `shopping` equals items times portions |
| FR-024, SC-011 | Provider-boundary test on the pure request builder: the request holds only the per-heading targets, days, headings, food choices, the pantry, and the request in words; a fixture athlete's id, email, weight, height, age, sex, logged foods, and own food names never appear. A fake writer that returns wrong numbers, an unknown food id, and a note with "450 kcal" yields a draft whose numbers are the service's, without that food, and without that note |
| FR-025, SC-010 | With no key: every matrix case answers from the engine in under two seconds; exclusions that leave no protein food → `422` on `exclusions` |
| FR-027 | The prep read's `drafts` reflects configuration and today's count |
| FR-028 | Fake writer: success → `written_by: claude`, one ledger row; refusal, schema failure, truncation, timeout, and provider error each → `written_by: engine`, `fallback_reason: unavailable`, `request_used: false`, no counted row; at the limit → `limit_reached` with `resets_at`; no key → `not_configured`. A log capture holds no request text |
| FR-029, SC-012 | Integration: accept two meals → two saved meals and two to-cook batches in one transaction; a taken name is saved as "name 2"; a bad item in the second meal → `422` with `details.meal` 1 and nothing stored; the 51st meal or 21st batch → the limit error and nothing stored; verbatim replay returns the same body and adds nothing |

## Acceptance against a deployed service

Part 1: smoke passes on staging; then, from the app build that carries part 1, add a batch, cook
it, log a portion on two devices, and compare the day with the sum of its entries.

Part 3: the same with a draft asked, edited, and accepted; one draft with the provider turned off;
one past the daily limit.
