# Data Model: Meal prep

**Feature**: `gympulse-meal-prep` | **Spec**: [spec.md](./spec.md) | **Decisions**: [research.md](./research.md)

Part 1 adds two tables (migration 064, or the next free number on `origin/main`). Part 3 adds one
(the migration after it). No existing table or row changes.

## Part 1 tables

### `prep_batches`

| Column | Type | Rule |
| --- | --- | --- |
| `id` | `UUID` | primary key |
| `user_id` | `UUID NOT NULL` | `REFERENCES auth.users(id) ON DELETE CASCADE` |
| `source_meal_id` | `UUID` | `REFERENCES saved_meals(id) ON DELETE SET NULL`; the meal it was added from, while that meal exists |
| `name` | `TEXT NOT NULL` | 1 to 60 characters; copied from the meal |
| `section` | `TEXT` | one of the four headings or `NULL`; copied from the meal |
| `portions` | `SMALLINT NOT NULL` | 1 to 30 |
| `portions_left` | `SMALLINT NOT NULL` | 0 to `portions` |
| `cooked_at` | `TIMESTAMPTZ` | `NULL` while to cook |
| `finished_at` | `TIMESTAMPTZ` | set when a cooked batch reaches 0 left; cleared when it rises above 0 |
| `note` | `TEXT` | `NULL` or 1 to 600 characters |
| `revision` | `BIGINT NOT NULL DEFAULT 1` | `> 0` |
| `created_at`, `updated_at` | `TIMESTAMPTZ NOT NULL DEFAULT now()` | |

Checks:

- `ck_prep_batches_left`: `portions_left BETWEEN 0 AND portions`.
- `ck_prep_batches_to_cook`: `cooked_at IS NOT NULL OR portions_left = portions` (a batch still to
  cook has every portion).
- `ck_prep_batches_finished`: `(finished_at IS NOT NULL) = (cooked_at IS NOT NULL AND portions_left = 0)`.

Indexes:

- `ix_prep_batches_user_open` on `(user_id, created_at, id) WHERE finished_at IS NULL`: the open
  lists oldest first, and the count for the limit of 20.
- `ix_prep_batches_user_finished` on `(user_id, finished_at DESC, id) WHERE finished_at IS NOT NULL`:
  the 10 newest finished.
- `ix_prep_batches_source_meal` on `(source_meal_id) WHERE source_meal_id IS NOT NULL`: the
  referencing side of the foreign key, so deleting a meal does not scan.

State is never stored (research D2):

| State | Data |
| --- | --- |
| `to_cook` | `cooked_at IS NULL` |
| `ready` | `cooked_at IS NOT NULL AND portions_left > 0` |
| `finished` | `cooked_at IS NOT NULL AND portions_left = 0` |

### `prep_batch_items`

The same shape and rules as `saved_meal_items` (migration 040), with `batch_id` in place of
`meal_id`: `id`, `batch_id REFERENCES prep_batches(id) ON DELETE CASCADE`, `position` 0 to 19,
`catalog_food_id` (`ON DELETE RESTRICT`), `user_food_id` (`NO ACTION DEFERRABLE INITIALLY DEFERRED`,
for the reason migration 040 gives), `serving_label`, `serving_g`, `amount` (one portion), and the
exactly-one-food check.

Indexes: unique `(batch_id, position)`; unique
`(batch_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label)`; partial
`(user_food_id) WHERE user_food_id IS NOT NULL`; partial
`(catalog_food_id) WHERE catalog_food_id IS NOT NULL` only if `validate-database-design.sh` asks
for the referencing side (it did not for `saved_meal_items`).

### Security

Both tables go through `gym_pulse_private.secure_table` (migration 044), as every table since then
does: `ENABLE ROW LEVEL SECURITY` (not forced), `REVOKE ALL` from `anon`, `authenticated`, and
`service_role`, and for `gym_pulse_api` the DML grant and the permissive `gym_pulse_api_access`
policy. `supabase_security_migration_test.go` expects both tables.

## Part 3 table

### `prep_draft_generations`

The shape of `program_generations`: `id`, `user_id` (cascade), `local_date DATE`, `status`
(`pending`, `succeeded`, `failed`), `model TEXT`, `created_at`, `completed_at`; index
`(user_id, local_date, status)`; the same security block. It holds no request text, no target, and
no draft. A row is written `pending` before the provider call and settled after it; `pending` and
`succeeded` count toward the day, `failed` does not. A `pending` row older than the request timeout
plus a margin counts as failed, as program generation treats it.

## Ownership

Batches are read and locked by `(user_id, id)`; an unknown or foreign batch or meal is the shared
`404`. A batch's items are copied inside the transaction from a meal that was itself read by
`(user_id, id)`, so a foreign private food cannot reach a batch. Accepting a draft validates items
through the owner-filtered food read that saved-meal create uses.

## Transactions (DAO, all under `lockUserDomain(nutrition:)`)

**Add a batch** (`prep-batches/post`): replay from the ledger → lock the meal `FOR SHARE` by
`(user_id, id)` (missing → `404`) → count open batches (20 or more → `PREP_BATCH_LIMIT_REACHED`)
→ insert the batch (`portions_left = portions`, revision 1) → copy the meal's items with one
`INSERT ... SELECT` → ledger `201` with the batch → commit.

**Change a batch** (`prep-batches/put`): replay → lock the batch `FOR UPDATE` (`404`) → revision
check (stale → `REVISION_CONFLICT` with the batch as `resource`) → apply, in this order, each
field the request carries:

1. `cooked: true` on a to-cook batch sets `cooked_at = now()` and `portions_left = portions`.
   `cooked: false` clears `cooked_at` and `finished_at` and sets `portions_left = portions`.
2. `portions` is accepted only while to cook (after step 1) and sets `portions_left` to match;
   otherwise `422` on `portions`.
3. `portions_left` is accepted only while cooked (after step 1), from 0 to `portions`; otherwise
   `422` on `portions_left`. Reaching 0 sets `finished_at`; leaving 0 clears it.
4. `note` replaces the note; `null` or blank clears it.

A request that brings a finished batch back above 0 while the athlete already holds 20 open
batches is refused with `PREP_BATCH_LIMIT_REACHED`. Then `revision + 1`, ledger `200`, commit.

**Remove a batch** (`prep-batches/delete`): replay → lock → revision check → delete (items
cascade) → ledger `204` → commit. Entries it logged are not touched.

**Log a portion** (`prep-batches/log`):

1. Replay from the ledger.
2. Lock the batch `FOR UPDATE`; missing or foreign → shared `404`.
3. Resolve each stored item against its food's current servings by label (`MatchSavedServing`),
   archived own foods included. An item that no longer resolves → `422` on `items` with
   `details.index`; nothing is written.
4. Per item `EntryValues(per_100g, grams, amount)`; an implausible food → `422` with the index.
5. `lockNutritionDay`; a `manual` or `apple_health` day with no entries becomes one `quick_add`
   entry, returned under `converted` (spec 014 rule, mirrored as the meal DAO mirrors it).
6. One `insertFoodEntry` per item, item `i` with `logged_at = base + i µs`, under the request's
   `section`, else the batch's, else none.
7. `recomputeNutritionDay` once.
8. Batch: `cooked_at = COALESCE(cooked_at, now())`, `portions_left = GREATEST(portions_left - 1, 0)`,
   `finished_at = now()` when it is now 0 and was not set, `revision + 1`.
9. Ledger `201` with the response body; commit.

The request carries no `expected_revision` (research D3). Any error rolls everything back.

**Accept a draft** (`prep-drafts/accept`, part 3): replay → count meals (existing + new over 50 →
`SAVED_MEAL_LIMIT_REACHED`) and open batches (over 20 → `PREP_BATCH_LIMIT_REACHED`) → for each
meal in request order: pick the first free name among `name`, `name 2`, `name 3`, ... (ignoring
case, within 60 characters, counting names taken earlier in this request), validate and insert the
meal and its items with the saved-meal create helper, insert the batch and copy the items → ledger
`201` → commit. A fault in meal `m`, item `i` is `422` with `details.field` `meals`,
`details.meal` `m`, and `details.index` `i`; nothing is stored.

## Read

`GET /nutrition/prep`, in one read-only repeatable-read transaction: open batches ordered
`created_at, id`; the 10 newest finished; their items by `position`; the foods (catalog, own) in
two queries. The DAO attaches item values and totals with `model.NewSavedMealItem` and
`model.SumMealItems`, as the saved-meal DAO does, because a write's full answer is what the
idempotency ledger stores. The service splits open batches into `to_cook` and `ready`, builds
`shopping` (research D5), and adds `drafts` from configuration and, in part 3, today's count from
`prep_draft_generations`.

## Deletion and export

Account deletion deletes `prep_batches` (items cascade) before `user_foods`, and
`prep_draft_generations`. The export reads batches and items with food names in the existing export
transaction and appends `nutrition.prep_batches`: per batch `name`, `section`, `state`,
`portions`, `portions_left`, `cooked_at`, `finished_at`, `note`, `created_at`, and items
(`food_name`, `serving_label`, `serving_g`, `amount`).

## API models

### Batch

```json
{
  "id": "<uuid>", "name": "Chicken and rice", "section": "lunch",
  "state": "ready", "portions": 5, "portions_left": 3,
  "cooked_at": "<RFC3339>", "finished_at": null,
  "note": null, "source_meal_id": "<uuid>",
  "items": [
    {
      "food": { "...": "Food" },
      "serving": { "label": "100 g", "grams": 100 }, "amount": 1.5,
      "batch_amount": 7.5, "batch_grams": 750,
      "available": true,
      "energy_kcal": 248, "protein_g": 46.5, "carbs_g": 0, "fat_g": 5.4
    }
  ],
  "totals": { "energy_kcal": 612, "protein_g": 52.1, "carbs_g": 68.0, "fat_g": 9.8 },
  "revision": 4, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

`items` and `totals` describe one portion and follow the saved-meal rules: `totals` is `null` and
an item omits its four values when `available` is `false`. `batch_amount` is `amount x portions`
and `batch_grams` is `serving.grams x amount x portions`.

### Prep list

```json
{
  "to_cook": [ { "...": "Batch" } ],
  "ready": [ { "...": "Batch" } ],
  "finished": [ { "...": "Batch" } ],
  "shopping": [
    { "food": { "...": "Food" }, "grams": 3750,
      "serving": { "label": "100 g", "grams": 100 }, "servings": 37.5 }
  ],
  "drafts": { "enabled": false, "request": false,
              "limit": 0, "remaining_today": 0, "resets_at": null }
}
```

`serving` and `servings` are absent from a shopping line whose items use different servings.
Every list is `[]` when empty.

### Draft (part 3, not stored)

```json
{
  "written_by": "claude",
  "fallback_reason": null,
  "request_used": true,
  "days": 5,
  "reason": "One-pan meals that reheat well.",
  "sized_to": { "energy_kcal": 2400, "protein_g": 180, "carbs_g": 255, "fat_g": 80,
                "derived": ["carbs_g", "fat_g"] },
  "day": { "energy_kcal": 1310, "protein_g": 92.4, "carbs_g": 140.2, "fat_g": 41.0 },
  "meals": [
    {
      "section": "lunch", "name": "Chicken, rice and broccoli", "portions": 5,
      "note": "Roast the chicken at 200 C for 25 minutes. Keeps four days chilled.",
      "items": [ { "food": { "...": "Food" }, "serving": { "label": "100 g", "grams": 100 },
                   "amount": 1.5, "energy_kcal": 248, "protein_g": 46.5, "carbs_g": 0, "fat_g": 5.4 } ],
      "totals": { "energy_kcal": 612, "protein_g": 52.1, "carbs_g": 68.0, "fat_g": 9.8 },
      "share": { "energy_kcal": 600, "protein_g": 45 }
    }
  ],
  "shopping": [ { "...": "shopping line" } ],
  "drafts": { "enabled": true, "request": true,
              "limit": 10, "remaining_today": 7, "resets_at": "<RFC3339>" }
}
```

- `written_by` is `claude` or `engine`. `fallback_reason` is `null`, `not_configured`,
  `unavailable`, or `limit_reached`, and is set only when the engine wrote a draft Claude would
  otherwise have written. `request_used` is `false` whenever the engine wrote it.
- `day` is what one day of the draft's meals gives; `sized_to` is the target it was sized to, with
  `derived` naming any macro the target did not carry (research D9). The app draws the two with the
  macro rows it already has.
- `share` is the meal's share of the target for calories and protein (FR-023).
- Every number is computed by the service from food facts. `name`, `note`, and `reason` are the
  only text a model may have written.
