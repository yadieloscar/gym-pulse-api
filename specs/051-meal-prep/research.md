# Research: Meal prep

**Feature**: `gympulse-meal-prep` | **Spec**: [spec.md](./spec.md) | **Date**: 2026-12-30

Sources read: `docs/CONTRACTS.md` (Nutrition, Food logging, Saved meals, Macro calculator, Program
generation), specs 014, 015, 016, 028, and 032, the plan and data model of 028,
`internal/nutritionplan/`, `internal/service/program_generator*.go`,
`internal/dao/program_generation_dao.go`, the generation settings in `internal/config/config.go`,
and migrations 030, 040, 041, and the program generation ledger. Helper names cited from the
saved-meal and entry code were confirmed to exist; their bodies are read again at the tasks stage. Claude API facts (model, effort, structured output stop
reasons, caching, prices) come from the Claude API reference bundled with the agent tooling, cached
2026-12-10; recheck them against the live documentation when part 3 is implemented.

## Decisions

### D1. A batch is two tables and stores no values

- **Decision**: `prep_batches` and `prep_batch_items`, shaped like `saved_meals` and
  `saved_meal_items` (migration 040). A batch copies the meal's name, heading, and items when it is
  added. Energy and macros are computed on every read from the foods' current facts with
  `model.NewSavedMealItem` and `model.SumMealItems`.
- **Rationale**: Spec FR-001, FR-005, FR-016. The copy makes a batch independent of later meal
  edits and deletes, the same promise a logged day has. Reusing the saved-meal item shape lets the
  batch share the serving-by-label rule (`MatchSavedServing`) and the unavailable-item rule, so a
  batch the list shows as loggable always logs.
- **Alternatives**: (a) A `portions` column on `saved_meals` with items as the whole pot. Rejected:
  an older app would log the whole pot as one meal, and a portion would need division with rounding
  on every log. (b) A batch that only references the meal. Rejected: editing or deleting the meal
  would change or orphan food that is already in the fridge.

### D2. State is derived, never stored

- **Decision**: `cooked_at IS NULL` is to cook; cooked with `portions_left > 0` is ready; cooked
  with `portions_left = 0` is finished. `finished_at` is stored only to order and cap the finished
  list. A check constraint keeps `0 <= portions_left <= portions`, and `portions_left = portions`
  while `cooked_at IS NULL`.
- **Rationale**: FR-013. One source of truth; no state that can disagree with the count.

### D3. Logging a portion is the meal-log transaction plus one counter update

- **Decision**: `POST /nutrition/days/{date}/prep-logs` runs under the existing per-athlete
  `nutrition:` advisory lock: ledger replay, lock the batch row, resolve items, typed-totals
  conversion, one `food_entries` insert per item, one day rollup, then
  `cooked_at = COALESCE(cooked_at, now())`, `portions_left = GREATEST(portions_left - 1, 0)`,
  `finished_at` when it reaches zero, `revision + 1`, ledger, commit. Lock order: advisory lock,
  batch row, day row (the order meal logs use for lock, meal, day).
- **Rationale**: FR-008 to FR-011, FR-014, SC-002 to SC-004. Entries and the count move together
  or not at all, and a replay returns the stored answer without touching the count.
- **The log carries no `expected_revision`**: it must work from an offline queue, and the count
  can never block a log (FR-010). It does advance the revision, so a stepper edit made against an
  older count gets `REVISION_CONFLICT` and the app re-reads.
- **Alternatives**: the app calls the existing meal-log route with the batch's items and then
  updates the count. Rejected: two requests, not atomic, needs the meal to still exist, and a retry
  could move the count twice.

### D4. The count is the athlete's to correct

- **Decision**: `PUT /nutrition/prep/batches/{id}` takes any of `portions` (to cook only),
  `cooked` (true or false), `portions_left` (cooked only), and `note`, with `expected_revision`.
  Undo of a log is the app deleting the returned entries and sending `portions_left + 1`.
- **Rationale**: FR-007, FR-012. No link from an entry to a batch exists (spec Non-Goals), so the
  service cannot put a portion back when an entry is deleted, and should not guess.

### D5. The shopping list is computed in the service at read time

- **Decision**: `GET /nutrition/prep` returns `shopping`: one line per food across to-cook batches.
  `grams` is the sum of `serving_g x amount x portions`, to one decimal. `servings` is set when
  every item of that food uses the same serving label and weight: the sum of `amount x portions`,
  to two decimals, with that serving. Order: food name, then id. Nothing is stored.
- **Rationale**: FR-006, SC-005. One rule and one rounding for the app, mock mode, and a draft.
  The list is bounded (20 open batches x 20 items).

### D6. One read carries the lists, the shopping list, and what drafts offer

- **Decision**: `GET /nutrition/prep` returns `to_cook`, `ready`, `finished` (10 newest),
  `shopping`, and `drafts` (`enabled`, `request`, `limit`, `remaining_today`, `resets_at`).
- **Rationale**: FR-003, FR-027. The app opens the page with one request and knows whether to show
  "Build my prep" and the request field. An app probes this route to detect the feature; a `404`
  without an error code means an older server. Since contract 1.30.0 every response also carries
  `X-GymPulse-Contract`, so an app that has seen a version under 1.31.0 need not ask at all.

### D7. Limits

- **Decision**: 20 batches that are not finished (`409 PREP_BATCH_LIMIT_REACHED`,
  `details.limit: 20`), 1 to 30 portions, note at most 600 characters. Finished batches are kept
  and not pruned; the read caps them at 10.
- **Rationale**: FR-002. Finished rows grow by a few a week per athlete; pruning adds a rule
  without a need. Revisit if the export grows.

### D8. The engine is the checker and the second writer

- **Decision**: A new exported entry point in `internal/nutritionplan` builds meals for chosen
  headings from a day target, reusing `mealTargets`, `selectFoods`, and `solveMeal` unchanged.
  Headings map to the calculator's slots as the app already does (breakfast 1, lunch 2, snacks 3,
  dinner 4). A `variant` integer rotates the food picks so "another draft" differs. The same
  package sizes a Claude-written meal (D11).
- **Rationale**: FR-023 to FR-025, SC-009, SC-010. The solver already fits portions to protein,
  carbohydrate, and fat for a meal and is covered by a test matrix. The calculator's numbers and
  plan must not change (spec Non-Goals), so nothing existing is edited; one function is added.
- **Alternatives**: a second solver in a new package. Rejected: two rules for the same maths.

### D9. Sizing when the target lacks carbohydrate or fat

- **Decision**: A draft needs the target's calories and protein (FR-026). When the target has both
  carbohydrate and fat they are used. Otherwise the missing ones are filled for sizing only: fat
  from the athlete's saved calculated plan when one exists, else 30% of calories; carbohydrate is
  what remains. The draft says which were filled (`sized_to.derived`). The tolerance check
  (FR-023) is on calories and protein only.
- **Rationale**: The solver needs three macro targets, and most athletes have a target with
  protein and calories only. The filled values are never stored, never shown as a need, and never
  written to the target.
- **Open to the owner**: 30% is a starting split, like the one-tenth tolerance.

### D10. What Claude may pick from: a bundled pantry

- **Decision**: Claude chooses foods by id from a pantry bundled with the service: the
  calculator's 18 USDA foods at first, grown to about 120 common prep foods (each a USDA
  FoodData Central record with its FDC id, role, tags, unit, and step). The pantry is written to
  the shared food catalog the way the 18 already are (spec 032 A1), so every draft item is a
  catalog food the athlete can log. The request schema makes any other id impossible.
- **Rationale**: FR-024, SC-011. This is how program generation grounds Claude in the exercise
  catalog. It makes "every food is a real food" true by construction, and the cached system prompt
  carries the table.
- **Alternatives**: (a) Claude names foods freely and the service searches USDA for each.
  Rejected for now: the top match for "chicken breast" can be a breaded product, which breaks the
  one promise that sets the app apart. (b) Claude calls a food-search tool in a loop. Rejected for
  now: several model turns per draft, more cost and latency, and still needs match review. (c) The
  athlete's own foods and recents as candidates. Rejected: their names are the athlete's data and
  the spec sends no history to the provider.
- **Risk**: variety is bounded by the pantry. With 18 foods a Claude-written draft differs from the
  engine's mainly in combinations and the cooking note. Growing the pantry is its own task and
  needs the USDA values checked against the source with the service's key; this session could not
  reach USDA.

### D11. Claude proposes, the service sizes

- **Decision**: Claude returns, per heading, a name, 1 to 8 pantry foods with grams, a cooking
  note, and one reason for the whole draft. The service then: drops any item that is excluded or
  repeated; scales the meal to its share of the target with two factors (protein-role foods, and
  the rest) solved from calories and protein, each bounded between a quarter and four times what
  Claude gave; rounds each food to its step; recomputes every value from catalog facts; and checks
  the one-tenth tolerance. A heading that fails is written by the engine instead. If every heading
  fails, the whole draft is the engine's.
- **Rationale**: FR-023, FR-024, US8 scenario 2. Claude is good at what goes together and how to
  cook it; arithmetic belongs to the service. Two factors keep Claude's proportions inside each
  group, so the dish stays the dish.
- **Text**: `note` and `reason` are the only model text returned. They are length-capped, stripped
  of control characters, and dropped (text only, not the meal) when they state a nutrition number
  (a figure followed by kcal, calories, or grams of a macro). Cooking numbers (minutes, degrees)
  are kept.

### D12. The Claude request

- **Decision**: One Messages API request through the SDK the program generator already uses
  (`anthropic-sdk-go`), behind an interface with a fake for tests, built by a pure function so a
  test proves what leaves the service.
  - Model from `PREP_DRAFT_MODEL`, default `claude-opus-5-6` ($4 input, $20 output per million
    tokens; needs 30-day data retention on the account, which zero-retention accounts lack).
  - `output_config.effort` set explicitly to `medium`, the recommended starting point for that
    model; compare `low` during acceptance.
  - Structured output (`output_config.format`, JSON schema) with the pantry ids and the requested
    headings as enums. No forced tool choice: that returns `400` on this model.
  - System block: the rules plus the pantry table, sorted and byte-stable, with
    `cache_control: ephemeral`. User message: the per-heading targets, days, preferred foods,
    exclusions, and the request in words.
  - Not streamed; `max_tokens` 16,000 (about twice the expected output, as the structured-output
    guidance asks); request timeout 30 seconds (SC-010).
  - Read `stop_reason` before parsing. `refusal`, `schema_enforcement_failed`, `max_tokens`, a
    provider error, a timeout, or JSON that does not parse all mean "Claude could not write it",
    and the engine writes the draft.
- **Server-side model fallbacks**: the Claude API guidance is to opt in to them for this model.
  Here the engine is already the fallback and the time budget is 30 seconds, so the plan is to add
  the `fallbacks: "default"` option only if the installed SDK version supports it without an
  upgrade; an SDK major upgrade is not part of this feature. The owner may decline it.
- **Cost (estimate, to be measured)**: about 6,000 input tokens with a 120-food pantry (about 2 to
  3 cents uncached, a tenth of that on a cache hit) and 3,000 to 4,000 output tokens including
  thinking (6 to 8 cents): under 10 cents a draft. At the default limit (D13) that is at most about
  one dollar per athlete per day, and usually far less.
- **Logged**: provider status and token counts only, as program generation does. Never the request
  in words, the draft, or the target.

### D13. The daily limit never blocks

- **Decision**: A new ledger table `prep_draft_generations` (same shape as `program_generations`)
  counts Claude-written drafts per athlete per local day. `PREP_DRAFT_DAILY_LIMIT` defaults to 10.
  Past the limit, or with no provider key, or unless `PREP_DRAFT_PROVIDER=claude`, the engine writes
  the draft and the answer says why (`fallback_reason`) and when Claude-written drafts return
  (`resets_at`). A failed provider call does not count.
- **Rationale**: FR-028, US8 scenarios 3 and 4, and the owner's answer to Q4. "Another draft" is
  part of the flow, so 10 rather than program generation's 5.
- **Alternatives**: a `kind` column on `program_generations`. Rejected: it alters a shipped table
  and couples two limits for no gain.

### D14. Accepting a draft is one transaction over existing rules

- **Decision**: `POST /nutrition/prep/drafts/accept` carries the meals as the athlete left them.
  Under the `nutrition:` lock: ledger replay; check the 50-meal and 20-batch limits for the whole
  request; for each meal pick a free name (the name, then "name 2", "name 3", compared ignoring
  case); validate items exactly as saved-meal create does; insert the meal, its items, the batch,
  and the batch's items; ledger `201`; commit.
- **Rationale**: FR-029, SC-012. Drafts are not stored, so accept cannot refer to one by id; it is
  validated as new input, which also covers every edit the athlete made.
- **Code**: the saved-meal create body becomes a transaction-level helper both routes call, so
  there is one implementation of meal validation. The static tests that pin saved-meal behaviour
  must keep passing unchanged.

### D15. Draft errors

- **Decision**: No `503` for drafts, because the engine always answers a well-formed request.
  `422 VALIDATION_ERROR` with `details.field` `target` (no target, or none with calories),
  `sections`, `days`, `request`, or `exclusions` (the allowed foods cannot reach the target; the
  message says to drop a limit, as program generation's `avoid` does).
- **Rationale**: FR-025, FR-026. Stable, field-level, and nothing new for the app to learn.

### D16. Export, deletion, and security

- **Decision**: Account deletion removes `prep_batches` (items cascade) before `user_foods`, and
  `prep_draft_generations`. The export gains `nutrition.prep_batches` (additive;
  `schema_version` unchanged). Both tables get row-level security, the Data API revoke, and the
  runtime-role grant and policy, as migration 040 does.
- **Rationale**: FR-017, FR-018, and the least-privilege runtime role (spec 011).

### D17. Two contract versions

- **Decision**: Part 1 is contract 1.31.0 (the prep list, batches, prep logs; `drafts.enabled` is
  `false`). Part 3 is contract 1.32.0 (drafts and accept). Part 2 needs no API change.
- **Rationale**: Each part ships alone (spec Rollout), and the app gates part 3 on
  `drafts.enabled`.

## As built: part 3 (contract 1.32.0)

Where the code differs from a decision above, this section is what shipped.

- **D8 (engine)**: `BuildPrepMeals` and `SizeFoods` in `internal/nutritionplan/prep.go`. The
  engine works on food facts rounded to one decimal, the precision the food catalog stores, so its
  values are the values the athlete later logs. `variant` starts the search at another
  protein-and-carbohydrate pair; the app can tell when variants repeat by comparing drafts, so no
  `variant_exhausted` field exists. A matrix test builds more than 10,000 meals (every goal, three
  body sizes, hand-set targets, every subset of headings, every exclusion set, three variants) and
  every one lands within a tenth of its share.
- **D9 (sizing)**: as decided, with the cases spelled out: both macros given are scaled together
  to the calories the protein leaves; one given keeps its value (capped at what the calories
  allow) and the other takes the rest; neither given takes fat from the saved calculated plan, or
  30% of calories, then carbohydrate from the rest. `sized_to.derived` names what was filled in.
- **D10 (pantry)**: the pantry is the calculator's 18 foods. It has **not** been grown (T027):
  that needs each added food checked against FoodData Central with the service's key, which this
  session cannot reach, and no value may be invented. `internal/nutritionplan/pantry.go` holds the
  empty list of additions. Until it grows, a Claude-written draft differs from the engine's mainly
  in combinations, names, and the cooking note. "Grow the pantry before part 3" therefore means
  before part 3 is released, not before it is built.
- **D11 (Claude proposes, the service sizes)**: a proposed meal may hold 1 to 20 foods (the rules
  ask for 2 to 6). A meal that names a food outside the pantry, an excluded food, a food twice, or
  a weight of zero is **not repaired**: the whole meal is dropped and the engine writes that
  heading. The engine's draft is worked out first on every request; when it can fill no heading
  the request is refused (`target`, or `exclusions` when exclusions were sent) and the provider is
  never called. A heading neither writer can fill is listed in the additive field `unfilled`.
  Text screen: `reason`, `note`, and `name` are dropped when they hold a link or a nutrition
  number (a figure with kcal, calories, kJ, or grams of a macro or fibre; a macro or energy word
  followed by a figure; a percentage beside "calories", "target", "protein", and the like). A
  name is refused, not cut, past 60 characters, and the engine's name stands in. A note or reason
  past its limit ends at the last full sentence that fits.
- **D12 (the request)**: the JSON schema is the same for every request (all four headings and
  every pantry id as enums), not narrowed to the requested headings, so the cached prefix (system
  block and schema) is byte-identical across athletes and requests. The service ignores meals for
  headings that were not asked for. `fallbacks: "default"` with the
  `server-side-fallback-2026-07-01` beta is sent: SDK `v1.84.0` supports it, so no upgrade was
  needed. Thinking is left to the model (it cannot be turned off on the default model). One
  retry. A stop reason or model id the service does not recognise is logged as `other`, so
  nothing a response carries is logged raw.
- **D13 (the limit)**: a draft counts only when at least one of its meals is Claude's. With the
  engine as the only writer the offer is `{enabled: true, request: false, limit: 0,
  remaining_today: 0, resets_at: null}`.
- **Rate limit (added while building)**: `POST /nutrition/prep/drafts` allows 12 requests per
  athlete per minute. A failed provider call does not count against the day, so without this a
  client retrying through an outage could keep spending on calls that time out.
- **D14 (accept)**: `internal/dao/prep_accept_dao.go` reuses the saved-meal item resolution and
  insert helpers and the batch copy statement; it does not call the create route's transaction.
  A name is tried as given and then with " 2" to " 99".
- **Known tuning risk**: effort `medium` under a 30-second deadline may time out often and fall
  back to the engine. `PREP_DRAFT_TIMEOUT` and `PREP_DRAFT_MODEL` are settings; only the measured
  run (T041) can say what they should be.

## Open items for the owner

- **Privacy text**: the app's published privacy page does not name an AI provider. Before Claude
  writes drafts for anyone but the owner, it should say that the daily target, food choices, and a
  typed request are sent to Anthropic to write a draft. Wording and timing are the owner's call.
- **D9 and the one-tenth tolerance** are starting values.
- **D10**: which foods join the pantry, and when.

## Resolved technical questions

| Question | Answer |
| --- | --- |
| New dependency? | None. The Anthropic SDK is already a dependency (`v1.84.0`). |
| New concurrency? | None. Writes serialise under the existing `nutrition:` advisory lock; the provider call happens outside any transaction. |
| Does anything existing change shape? | No. Saved meals, entries, days, targets, and the calculator keep their requests, responses, and errors. |
| Mixed versions? | Older apps never call the new routes. Entries a portion logged are ordinary entries. Meals an accepted draft saved are ordinary saved meals. |
| Rollback? | Down migrations drop the new tables. Batches are lost; logged entries and saved meals are not. |
