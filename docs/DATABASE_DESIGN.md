# GymPulse Database Design

**Owner**: GymPulse API
**Status**: Current schema documented through migration 026; target changes are proposals
**Last reviewed**: 2026-10-21
**Database**: PostgreSQL, hosted by Supabase
**Application boundary**: Expo client → Go API → PostgreSQL; Supabase is auth and avatar storage

## 1. Purpose and status vocabulary

This is the authoritative persistence design for GymPulse. It covers the current schema produced by
`migrations/001` through `migrations/026`, the SQL access patterns under `internal/dao`, the public
behavior in `docs/CONTRACTS.md`, and the mobile contract types in `gym-pulse-app/types/index.ts`.

The document uses three labels:

- **Current**: implemented by the checked-in migrations or application.
- **Gap**: a mismatch, missing guard, or operational behavior not proved by the repository.
- **Target**: the chosen future design. A target is not deployed until a later migration, code
  change, and PostgreSQL-backed verification land.

The current inventory contains **52 tables and 557 supported columns**. For the Supabase-managed
`auth.users` table, only the `id` column is part of GymPulse's supported persistence contract;
provider-managed columns are deliberately outside this inventory.

## 2. Design goals and non-goals

### Goals

1. Keep the authenticated UUID present in every user-owned lookup and mutation.
2. Make durable invalid states hard to represent with keys, FKs, uniqueness, and checks.
3. Preserve historical meaning with immutable snapshots while allowing provenance references to
   disappear.
4. Make retries and concurrent writes deterministic through idempotency, revisions, and short
   transactions.
5. Derive indexes from real filters, joins, ordering, cascades, and scale.
6. Support additive, forward-only schema evolution while old mobile/API versions coexist.
7. Define deletion, retention, recovery, and observability as part of the data model.

### Non-goals

- The database is not a direct mobile-client API. The Go API owns application authorization and
  business rules.
- This document does not apply the target migrations it recommends.
- Analytics warehousing, social/community graphs, billing, clinical records, and multi-region
  multi-writer storage are outside the current product.

## 3. System boundary

```mermaid
flowchart LR
    App[Expo mobile app]
    Auth[Supabase Auth]
    Storage[Supabase Storage]
    API[GymPulse Go API]
    DB[(Supabase PostgreSQL)]

    App -->|sign in / refresh| Auth
    Auth -->|JWT with UUID sub| App
    App -->|Bearer JWT + /api/v1| API
    API -->|validate issuer, audience, signature, sub| Auth
    API -->|pgx transactions as runtime DB role| DB
    API -->|avatar upload with server-only credential| Storage
    DB -.->|auth.users id is identity FK target| Auth
```

### Boundary rules

- Supabase Auth is the identity authority. The validated JWT `sub` UUID becomes `user_id`.
- The API never trusts a client-supplied owner. Owned queries include the authenticated UUID.
- Supabase Storage holds avatar bytes. PostgreSQL stores only the durable avatar URL.
- Application data is accessed only through the Go API. Direct Supabase Data API access is not part
  of the app architecture.
- MMKV data in the app is a cache/outbox, not a database source of truth.

## 4. Source-of-truth model

| Classification | Data | Rule |
|---|---|---|
| External | Supabase users, sessions, JWTs, avatar objects | PostgreSQL references only the user UUID and avatar URL |
| Authoritative | Profiles, settings, body weights, templates, programs, scheduled workouts, sessions, performed sets, participation, sport activities, criteria blocks/exposures/transitions | Mutated through authenticated API transactions |
| Versioned catalog | Exercise catalog and starter programs | System-owned; changes ship in reviewed migrations |
| Snapshot | User program copies, scheduled exercise/target fields, performed exercise fields | Historical values do not follow later source edits |
| Derived | Stats, streaks, distribution, volume, template exercise counts, checked-set state, stage qualification/progress | Recomputed from authoritative rows; no stats table |
| Compatibility | Legacy day logs, weekly plans, overrides, legacy adoption | Retained for installed clients and migration paths |
| Client cache | MMKV cached responses and mutation outbox | May be stale; reconciled with authoritative revisions |

## 5. Current relationship model

### Identity, preferences, catalog, and legacy logging

```mermaid
erDiagram
    AUTH_USERS ||--o| USER_PROFILES : owns
    AUTH_USERS ||--o| TRAINING_PROFILES : owns
    AUTH_USERS ||--o{ PROGRAMS : owns
    AUTH_USERS ||--o{ SCHEDULED_WORKOUTS : owns
    AUTH_USERS ||--o{ WORKOUT_SESSIONS : owns
    AUTH_USERS ||--o{ DAY_PARTICIPATION : owns
    AUTH_USERS ||--o{ IDEMPOTENCY_RECORDS : owns
    AUTH_USERS ||--o| LEGACY_ADOPTIONS : owns
    AUTH_USERS ||--o{ WORKOUT_TEMPLATES : owns
    AUTH_USERS ||--o{ DAY_LOGS : owns
    AUTH_USERS ||--o| USER_SETTINGS : owns
    AUTH_USERS ||--o{ BODY_WEIGHTS : owns
    AUTH_USERS ||--o{ WEEKLY_PLANS : owns
    AUTH_USERS ||--o{ PLAN_OVERRIDES : owns
    AUTH_USERS ||--o{ SPORT_ACTIVITIES : owns
    AUTH_USERS ||--o{ CRITERIA_TRAINING_BLOCKS : owns
    AUTH_USERS ||--o{ WEEKLY_CHANGES : owns
    PROGRAM_EXERCISES o|--o{ WEEKLY_CHANGES : association
    PROGRAMS o|--o{ CRITERIA_TRAINING_BLOCKS : association
    CRITERIA_TRAINING_BLOCKS ||--o{ CRITERIA_TRAINING_STAGES : contains
    CRITERIA_TRAINING_BLOCKS ||--o{ CRITERIA_TRAINING_EXPOSURES : records
    CRITERIA_TRAINING_BLOCKS ||--o{ CRITERIA_TRAINING_TRANSITIONS : records
    CRITERIA_TRAINING_STAGES ||--o{ CRITERIA_TRAINING_EXPOSURES : same_block
    CRITERIA_TRAINING_STAGES o|--o{ CRITERIA_TRAINING_TRANSITIONS : from_or_to

    WORKOUT_TEMPLATES ||--o{ EXERCISES : contains
    WORKOUT_TEMPLATES o|--o{ DAY_LOGS : selected_by
    WORKOUT_TEMPLATES o|--o{ WEEKLY_PLANS : assigned_to
    WORKOUT_TEMPLATES o|--o{ PLAN_OVERRIDES : assigned_to
    EXERCISES ||--o{ EXERCISE_OVERRIDES : aggregates
    DAY_LOGS ||--o{ EXERCISE_OVERRIDES : contains
    DAY_LOGS ||--o{ SET_LOGS : legacy_parent
    WORKOUT_SESSIONS ||--o{ SET_LOGS : session_parent
    EXERCISE_CATALOG o|--o{ EXERCISES : provenance
```

Migration 017 adds and validates `auth.users(id) ON DELETE CASCADE` ownership FKs for
`workout_templates`, `day_logs`, `user_settings`, `body_weights`, `weekly_plans`, and
`plan_overrides`. DAO ownership filters remain required; FK validity does not enforce same-owner
references between arbitrary application rows.

### Goal-based planning and execution

```mermaid
erDiagram
    STARTER_PROGRAMS ||--o{ STARTER_WORKOUTS : contains
    STARTER_WORKOUTS ||--o{ STARTER_EXERCISES : contains
    EXERCISE_CATALOG o|--o{ STARTER_EXERCISES : provenance

    STARTER_PROGRAMS o|--o{ PROGRAMS : copied_into
    PROGRAMS ||--o{ PROGRAM_WORKOUTS : contains
    PROGRAM_WORKOUTS ||--o{ PROGRAM_EXERCISES : contains
    STARTER_EXERCISES o|--o{ PROGRAM_EXERCISES : provenance
    EXERCISE_CATALOG o|--o{ PROGRAM_EXERCISES : provenance

    PROGRAMS o|--o{ SCHEDULED_WORKOUTS : materializes
    PROGRAM_WORKOUTS o|--o{ SCHEDULED_WORKOUTS : provenance
    SCHEDULED_WORKOUTS ||--o{ SCHEDULED_SETS : snapshots
    PROGRAM_EXERCISES o|--o{ SCHEDULED_SETS : provenance
    EXERCISE_CATALOG o|--o{ SCHEDULED_SETS : provenance

    SCHEDULED_WORKOUTS o|--o{ WORKOUT_SESSIONS : attempted_by
    SCHEDULED_SETS o|--o{ SET_LOGS : performed_as
    PROGRAMS ||--o| LEGACY_ADOPTIONS : adoption_target
```

Nullable catalog/program FKs are provenance. The non-null snapshot columns on program exercises,
scheduled sets, and session-owned set logs preserve historical display and analysis.

## 6. Physical schema catalog — current

Conventions used below:

- `uuid` IDs are UUIDv4 generated with `gen_random_uuid()` unless stated otherwise.
- `timestamptz` values are stored as instants and emitted as RFC 3339.
- `date` values are calendar facts; training profile/participation timezone fields preserve their
  interpretation.
- Sensitivity: **Public**, **Account**, **Private**, **Health**, or **Operational**.
- Primary keys and unique constraints have PostgreSQL-created backing indexes even when no separate
  named index is listed.

### Table: `auth.users`

**Purpose**: Supabase-managed identity root in production; minimal compatibility stub in local
PostgreSQL. GymPulse supports only its primary key.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; no app default | Authenticated JWT subject | Account |

**Current constraints and indexes**

- Primary key: `id`.
- Provider-managed columns and indexes exist in hosted Supabase but are not owned or referenced by
  GymPulse migrations.

**Ownership/lifecycle**: Deletion cascades to all user-owned roots listed below. Current
account deletion leaves this row to the Supabase Admin API, after application and avatar deletion; see
[Account deletion](#12-account-deletion-and-retention).

**Migration source**: `006_create_user_profiles`.

### Table: `public.user_profiles`

**Purpose**: User display and onboarding profile.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | User ID and row identity | Account |
| `display_name` | `text` | nullable | User-facing name | Private |
| `avatar_url` | `text` | nullable | Public/durable avatar object URL | Private |
| `onboarding_completed` | `boolean` | not null; `false` | Monotonic onboarding flag | Private |
| `created_at` | `timestamptz` | not null; `now()` | Profile creation instant | Private |

**Current constraints and indexes**

- Primary key: `id`.
- FK `id → auth.users(id) ON DELETE CASCADE`.
- No `updated_at`; partial upsert behavior is enforced in `profile_dao.go`.

**Migration source**: `006_create_user_profiles`.

### Table: `public.user_settings`

**Purpose**: Singleton display/measurement settings.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | User ID and row identity | Account |
| `weight_unit` | `text` | not null; `'lb'` | Display/entry unit | Private |
| `weekly_goal` | `integer` | not null; `5` | Weekly workout goal | Health |
| `created_at` | `timestamptz` | not null; `now()` | First persistence instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last settings mutation | Private |
| `palette` | `text` | not null; `'voltLime'` | App color palette | Private |
| `custom_colors` | `jsonb` | null | The athlete's own colour set: `active`, and four colours each for `dark` and `light` | Private |
| `saved_colors` | `text[]` | not null; `'{}'` | Up to 24 colours the athlete saved to build sets from, in the order saved | Private |

**Current constraints and indexes**

- Primary key: `user_id`.
- Check: `palette IN ('obsidianEmber', 'abyssCerulean', 'mossChartreuse', 'voltLime', 'oliveCitrine', 'slateMint', 'irisViolet')`.
- Check `user_settings_custom_colors_check`: `custom_colors` is null, or a JSON object of at most 1024 bytes. The API validates the shape and each colour.
- Check `user_settings_saved_colors_check`: at most 24 entries, each `#` and six upper-case hex digits.
- **Gap**: `weight_unit` and `weekly_goal` are service-validated but not database-checked.
- Validated FK `user_settings_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Migration sources**: `005_create_user_settings`, `015_add_settings_palette`, `023_add_settings_palette_moss`, `024_add_settings_palette_directions`, `042_add_settings_palette_iris`, `055_settings_custom_colors`, `056_settings_saved_colors`.

### Table: `public.training_profiles`

**Purpose**: Goal-based training preferences and planning inputs.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | User ID and row identity | Account |
| `primary_goal` | `text` | not null | Canonical training goal | Health |
| `available_days` | `smallint[]` | not null | ISO weekdays available for training | Health |
| `usual_activity` | `text` | not null | Baseline activity band | Health |
| `experience` | `text` | not null | Training experience band | Health |
| `equipment` | `text[]` | not null | Available equipment | Private |
| `session_duration_minutes` | `integer` | not null | Preferred session duration | Health |
| `timezone` | `text` | not null | IANA timezone used for local training dates | Private |
| `preferences` | `jsonb` | not null; `{}` | Forward-compatible training preferences | Health |
| `revision` | `bigint` | not null; `1` | Optimistic concurrency revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last mutation instant | Private |

**Current constraints and indexes**

- Primary key and FK: `user_id → auth.users(id) ON DELETE CASCADE`.
- Goal check: `general_health|strength|hypertrophy|conditioning|power|body_composition`.
- `available_days`: cardinality 1–7 and values limited to 1–7.
- Activity: `sedentary|light|moderate|high`.
- Experience: `beginner|intermediate|advanced`.
- Duration: 20–120 minutes.
- Revision: `> 0`.
- **Gap**: the array check permits duplicate weekdays; service validation rejects them.

**Migration source**: `012_create_training_domain`.

### Table: `public.body_weights`

**Purpose**: One body-weight measurement per user/calendar date.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Measurement identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `date` | `date` | not null | Measurement calendar date | Health |
| `weight` | `numeric(5,2)` | not null | Exact entered weight | Health |
| `unit` | `text` | not null | Unit captured with the value | Health |
| `logged_at` | `timestamptz` | not null; `now()` | Last upsert instant | Health |

**Current constraints and indexes**

- Primary key: `id`.
- Unique: `(user_id, date)`.
- Check: `unit IN ('lb', 'kg')`.
- Named index `idx_body_weights_user(user_id)`; the unique index also supports user/date ordering.
- **Gap**: positive weight is service-validated but not database-checked.
- Validated FK `body_weights_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Migration source**: `007_create_body_weights`.

### Table: `public.exercise_catalog`

**Purpose**: System-curated, read-only exercise catalog.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Catalog identity | Public |
| `name` | `text` | not null | Display name | Public |
| `category` | `text` | not null | Workout category/type | Public |
| `modality` | `text` | not null | Strength or cardio | Public |
| `mechanic` | `text` | nullable | Compound/isolation for strength | Public |
| `sort_order` | `integer` | not null; `0` | Order within category | Public |
| `pattern` | `text` | not null | Movement pattern for the program engine (squat, hinge, lunge, horizontal_push, vertical_push, horizontal_pull, vertical_pull, carry, core, explosive, locomotion, isolation) | Public |
| `muscle_group` | `text` | not null | Primary muscle group (chest, back, shoulders, arms, quads, hamstrings, glutes, calves, core, full_body) | Public |
| `equipment_required` | `text[]` | not null | Profile equipment values the entry needs; `{bodyweight}` is always available | Public |
| `impact` | `text` | not null | `low` or `high` | Public |
| `sub_pattern` | `text` | nullable | Finer pattern for isolation and push entries (incline_push, chest_isolation, shoulder_isolation, rear_delt, triceps, biceps, quad_isolation, hamstring_isolation, glute_isolation, calf) | Public |

**Current constraints and indexes**

- Primary key: `id`.
- Unique: `(category, name)`.
- Modality: `strength|cardio`; mechanic: `compound|isolation`.
- Shape check: strength requires a mechanic; cardio requires `NULL` mechanic.
- Pattern, muscle group, impact, and sub-pattern enumerations; `equipment_required` non-empty and
  a subset of the profile equipment values (`exercise_catalog_*_check`).
- Named indexes `idx_exercise_catalog_category(category)` and `idx_exercise_catalog_pattern(pattern)`.

**Lifecycle**: Changes and seed additions ship as migrations; there is no public write endpoint.
Migration 032 seeds the programming metadata for all 79 entries and fails if any row is missed;
migration 034 adds `sub_pattern` for 20 entries and four power entries (83 rows). Migration 053
seeds 34 machine, cable, and Smith entries after each category's last `sort_order` (117 rows; migration 054 adds Machine Low Row, 118 rows) and
fails unless all 34 are present.

**Migration source**: `008_create_exercise_catalog`, `032_add_exercise_catalog_programming`,
`034_add_exercise_catalog_sub_pattern_and_power`, `053_seed_machine_exercises`,
`054_seed_machine_low_row`.

### Table: `public.workout_templates`

**Purpose**: User-owned reusable legacy workout template.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Template identity | Private |
| `user_id` | `uuid` | not null | Owner | Account |
| `name` | `text` | not null | User template name | Private |
| `type_id` | `text` | not null | Workout type | Health |
| `subtype_id` | `text` | not null; `'general'` | Workout subtype | Health |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last replacement instant | Private |
| `warmup_routine_id` | `text` | nullable | Stretching routine the athlete chose to open the workout; `NULL` lets the app pick by body area | Health |
| `cooldown_routine_id` | `text` | nullable | Stretching routine the athlete chose to close the workout; `NULL` lets the app pick by body area | Health |

**Current constraints and indexes**

- Primary key: `id`.
- Checks `workout_templates_warmup_routine_id_check` and
  `workout_templates_cooldown_routine_id_check`: `NULL`, or a 1–64 character lowercase slug.
  Routines are bundled in the app, so the slug is not a foreign key (049).
- Named indexes `idx_templates_user(user_id)` and
  `idx_templates_user_type(user_id, type_id)`.
- Type and subtype vocabularies are service-validated, not database-checked.
- Validated FK `workout_templates_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Mutation model**: Updating a template replaces all child exercise rows in one transaction. Past
scheduled/performed snapshots do not change.

**Migration sources**: `001_create_workout_templates`, `049_timed_exercises_and_workout_routines`, `060_superset_groups`.

### Table: `public.exercises`

**Purpose**: Ordered exercise prescription inside a legacy template.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Template-exercise identity | Private |
| `template_id` | `uuid` | not null | Parent template | Private |
| `name` | `text` | not null | Exercise snapshot/display name | Health |
| `sort_order` | `integer` | not null; `0` | Zero-based template order | Private |
| `sets` | `integer` | nullable | Strength set target | Health |
| `reps` | `integer` | nullable | Strength repetition target | Health |
| `weight` | `numeric(7,2)` | nullable | Optional target weight | Health |
| `rest_seconds` | `integer` | nullable | Rest target | Health |
| `notes` | `text` | nullable | User prescription notes | Health |
| `catalog_id` | `uuid` | nullable | Catalog provenance | Public |
| `duration_minutes` | `integer` | nullable | Cardio duration target | Health |
| `intensity` | `text` | nullable | Cardio intensity | Health |
| `duration_seconds` | `integer` | nullable | Seconds per set of a hold or stretch | Health |
| `superset_group` | `smallint` | nullable | Superset or circuit the exercise is done in; `NULL` when not grouped | Health |

**Current constraints and indexes**

- Primary key: `id`.
- Check `exercises_duration_seconds_check`: `NULL` or 1–3600 (049).
- Check `exercises_superset_group_check`: `NULL` or 1–20 (060); `program_exercises`,
  `scheduled_sets`, and `set_logs` carry the same check under their own names. That a group's
  members are adjacent and number two to six is service-validated.
- FK `template_id → workout_templates(id) ON DELETE CASCADE`.
- FK `catalog_id → exercise_catalog(id) ON DELETE SET NULL`.
- Check: `intensity IN ('easy', 'moderate', 'hard')`.
- Named index `idx_exercises_template(template_id)`.
- That an exercise is exactly one of strength (sets and reps), timed (sets and
  `duration_seconds`), or cardio (`duration_minutes`), and positive targets, are
  service-validated, not database-checked.

**Migration sources**: `002_create_exercises`, `009_alter_exercises_cardio`,
`049_timed_exercises_and_workout_routines`.

### Table: `public.day_logs`

**Purpose**: Legacy date-oriented workout/rest record.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Legacy log identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `date` | `date` | not null | Workout calendar date | Health |
| `type_id` | `text` | not null | Workout/rest type | Health |
| `subtype_id` | `text` | not null; `'general'` | Workout subtype | Health |
| `template_id` | `uuid` | nullable | Optional template provenance | Private |
| `session_notes` | `text` | nullable | User session notes | Health |
| `logged_at` | `timestamptz` | not null; `now()` | Creation instant | Health |
| `import_id` | `uuid` | nullable | Workout import that created the log (035); null for logs recorded in GymPulse | Operational |

**Current constraints and indexes**

- Primary key: `id`.
- FK `template_id → workout_templates(id) ON DELETE SET NULL`.
- FK `import_id → workout_imports(id) ON DELETE CASCADE` (035): removing an import removes its logs, and their set logs and overrides through the existing cascades.
- Named index `idx_logs_user_date(user_id, date)`.
- Partial index `idx_day_logs_import(import_id) WHERE import_id IS NOT NULL` (035) serves import removal.
- Migration 003 created unique `(user_id, date)`; migration 012 dropped it.
- **P0 gap**: the current API still creates, gets, updates, and deletes a singular log by date and
  maps duplicate insert to `409`. Without uniqueness, duplicate rows are possible, `QueryRow` is
  nondeterministic, and date deletion removes all matches. The target restores unique
  `(user_id, date)` after duplicate audit/repair.
- Validated FK `day_logs_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Migration sources**: `003_create_day_logs`, uniqueness changed by
`012_create_training_domain`.

### Table: `public.exercise_overrides`

**Purpose**: Legacy per-exercise aggregates, notes, and skipped state for a day log.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Override identity | Health |
| `day_log_id` | `uuid` | not null | Parent log | Health |
| `exercise_id` | `uuid` | not null | Owned template exercise | Health |
| `actual_sets` | `integer` | nullable | Aggregate performed sets | Health |
| `actual_reps` | `integer` | nullable | Aggregate repetitions | Health |
| `actual_weight` | `numeric(7,2)` | nullable | Aggregate weight | Health |
| `notes` | `text` | nullable | Per-exercise notes | Health |
| `skipped` | `boolean` | nullable; `false` | Skipped marker | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FK `day_log_id → day_logs(id) ON DELETE CASCADE`.
- FK `exercise_id → exercises(id) ON DELETE CASCADE`.
- Named index `idx_overrides_log(day_log_id)`.
- **Gap**: no unique `(day_log_id, exercise_id)` and `skipped` is not `NOT NULL`.

**Migration source**: `004_create_exercise_overrides`.

### Table: `public.set_logs`

**Purpose**: Shared per-set performance history. Each row belongs to exactly one legacy day log or
goal-based workout session.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Performed-set identity | Health |
| `day_log_id` | `uuid` | nullable | Legacy parent | Health |
| `exercise_id` | `uuid` | nullable | Legacy exercise provenance; `NULL` for an exercise added during an off-plan workout (spec 050), an imported set, and a set whose saved exercise was deleted | Health |
| `set_index` | `integer` | not null | One-based set order | Health |
| `target_reps` | `integer` | nullable | Captured repetition target | Health |
| `target_weight` | `numeric(7,2)` | nullable | Captured weight target | Health |
| `actual_reps` | `integer` | nullable | Performed repetitions | Health |
| `actual_weight` | `numeric(7,2)` | nullable | Performed weight | Health |
| `duration_seconds` | `integer` | nullable | Performed duration: a cardio set, or a timed hold or stretch | Health |
| `completed` | `boolean` | not null; `false` | Counts as performed | Health |
| `logged_at` | `timestamptz` | not null; `now()` | Last insert/upsert instant | Health |
| `workout_session_id` | `uuid` | nullable | Goal-based parent | Health |
| `scheduled_set_id` | `uuid` | nullable | Required-set provenance | Health |
| `is_extra` | `boolean` | not null; `true` | Required versus extra set | Health |
| `exercise_name` | `text` | not null | Immutable display snapshot | Health |
| `exercise_category` | `text` | not null | Immutable category snapshot | Health |
| `exercise_modality` | `text` | not null | Immutable strength/cardio snapshot | Health |
| `operation_key` | `text` | nullable | Client retry identity | Operational |
| `revision` | `bigint` | not null; `1` | Per-set optimistic revision | Operational |
| `superset_group` | `smallint` | nullable | Group the set's exercise was done in (legacy day-log sets); `NULL` when not grouped | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FKs: `day_log_id → day_logs CASCADE`, `workout_session_id → workout_sessions CASCADE`,
  `exercise_id → exercises SET NULL`, `scheduled_set_id → scheduled_sets SET NULL`.
- Legacy unique: `(day_log_id, exercise_id, set_index)`. It does not cover rows without an
  `exercise_id`; for an exercise added during the workout the service refuses a repeated
  name and set index before the insert (spec 050).
- Exactly one parent: `num_nonnulls(day_log_id, workout_session_id) = 1`.
- Required/extra: extra implies no scheduled set; required implies a scheduled set.
- Modality: `strength|cardio`; revision `> 0`.
- Named indexes `idx_setlogs_log(day_log_id)` and `idx_setlogs_exercise(exercise_id)`.
- Partial unique `idx_setlogs_session_operation(workout_session_id, operation_key) WHERE
  operation_key IS NOT NULL`.
- Partial unique `idx_setlogs_required_result(workout_session_id, scheduled_set_id) WHERE
  scheduled_set_id IS NOT NULL`.
- **Gap**: session-owned reads by `workout_session_id` lack a complete parent index; both partial
  unique indexes exclude some rows or predicates.
- **Gap**: positive set index/targets/actuals, completed-value shape, and required operation keys are
  service-validated but not fully database-checked.

**Migration sources**: `011_create_set_logs`, extended by `012_create_training_domain`.

### Table: `public.weekly_plans`

**Purpose**: Legacy recurring weekly template/rest assignment.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Assignment identity | Private |
| `user_id` | `uuid` | not null | Owner | Account |
| `weekday` | `integer` | not null | ISO weekday 1–7 | Health |
| `template_id` | `uuid` | nullable | Assigned template | Private |
| `rest` | `boolean` | not null; `false` | Explicit rest day | Health |

**Current constraints and indexes**

- Primary key: `id`; unique `(user_id, weekday)`.
- FK `template_id → workout_templates(id) ON DELETE SET NULL`.
- Weekday 1–7; rest and non-null template cannot coexist.
- Named index `idx_weekly_plans_user(user_id)`.
- Validated FK `weekly_plans_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Migration source**: `010_create_weekly_plans`.

### Table: `public.plan_overrides`

**Purpose**: Legacy one-date template/rest override.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Override identity | Private |
| `user_id` | `uuid` | not null | Owner | Account |
| `date` | `date` | not null | Override date | Health |
| `template_id` | `uuid` | nullable | Assigned template | Private |
| `rest` | `boolean` | not null; `false` | Explicit rest day | Health |

**Current constraints and indexes**

- Primary key: `id`; unique `(user_id, date)`.
- FK `template_id → workout_templates(id) ON DELETE SET NULL`.
- Rest and non-null template cannot coexist.
- Named index `idx_plan_overrides_user_date(user_id, date)`.
- Validated FK `plan_overrides_user_auth_fk`: `user_id → auth.users(id) ON DELETE CASCADE` (017).

**Migration source**: `010_create_weekly_plans`.

### Table: `public.starter_programs`

**Purpose**: Versioned system catalog of starter training programs.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Starter version identity | Public |
| `slug` | `text` | not null | Stable program family key | Public |
| `version` | `integer` | not null | Immutable positive version | Public |
| `name` | `text` | not null | Display name | Public |
| `description` | `text` | not null; `''` | Program description | Public |
| `primary_goal` | `text` | not null | Goal classification | Public |
| `min_days` | `smallint` | not null | Minimum weekly availability | Public |
| `max_days` | `smallint` | not null | Maximum weekly availability | Public |
| `experience` | `text[]` | not null; `{}` | Matching experience values | Public |
| `equipment` | `text[]` | not null; `{}` | Matching equipment values | Public |
| `duration_minutes` | `integer` | not null | Expected session duration | Public |
| `rationale` | `text` | not null; `''` | Recommendation rationale | Public |
| `roadmap` | `jsonb` | not null; `{}` | Versioned program roadmap | Public |
| `active` | `boolean` | not null; `true` | Discoverable version flag | Public |
| `created_at` | `timestamptz` | not null; `now()` | Catalog creation instant | Operational |

**Current constraints and indexes**

- Primary key: `id`; unique `(slug, version)`.
- Version `> 0`; min/max days within 1–7 and `max_days >= min_days`.
- Goal vocabulary matches training profiles.
- Duration 20–120 minutes.
- Starter list filters may scan this small curated catalog; no speculative array/JSON index.

**Lifecycle**: Published versions are treated as immutable. New content receives a new version; old
versions remain addressable for copy provenance.

**Migration sources**: `012_create_training_domain`, seeded by
`013_seed_starter_programs` and `021_seed_push_pull_legs_starter`.

### Table: `public.starter_workouts`

**Purpose**: Ordered workout within a starter-program version.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Starter workout identity | Public |
| `starter_program_id` | `uuid` | not null | Parent version | Public |
| `name` | `text` | not null | Display name | Public |
| `weekday` | `smallint` | nullable | Preferred ISO weekday | Public |
| `sequence_position` | `integer` | not null | Positive order in program | Public |

**Current constraints and indexes**

- Primary key: `id`.
- FK `starter_program_id → starter_programs(id) ON DELETE CASCADE`.
- Unique `(starter_program_id, sequence_position)`; weekday 1–7 when present; position `> 0`.
- The unique backing index supports parent loading ordered by sequence.

**Migration source**: `012_create_training_domain`.

### Table: `public.starter_exercises`

**Purpose**: Ordered exercise prescription in a starter workout.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Starter exercise identity | Public |
| `starter_workout_id` | `uuid` | not null | Parent workout | Public |
| `catalog_id` | `uuid` | nullable | Catalog provenance | Public |
| `name` | `text` | not null | Immutable display name | Public |
| `category` | `text` | not null | Immutable category | Public |
| `modality` | `text` | not null | Strength/cardio | Public |
| `exercise_order` | `integer` | not null | Positive order | Public |
| `target_sets` | `integer` | not null | Positive set count | Public |
| `target_reps` | `integer` | nullable | Repetition target | Public |
| `target_weight` | `numeric(9,2)` | nullable | Weight target | Public |
| `target_duration_seconds` | `integer` | nullable | Duration target | Public |
| `rest_seconds` | `integer` | nullable | Rest target | Public |
| `notes` | `text` | nullable | Prescription notes | Public |

**Current constraints and indexes**

- Primary key: `id`.
- FK `starter_workout_id → starter_workouts CASCADE`; FK `catalog_id → exercise_catalog SET NULL`.
- Unique `(starter_workout_id, exercise_order)`.
- Modality `strength|cardio`; order and set count `> 0`.
- At least one of repetition or duration target is present.
- **Gap**: the check allows both targets and does not enforce modality-specific/positive targets.
- **Gap**: no child-side index beginning with `catalog_id`.

**Migration source**: `012_create_training_domain`.

### Table: `public.programs`

**Purpose**: User-owned custom program or immutable copy of a starter version.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Program identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `starter_program_id` | `uuid` | nullable | Source starter provenance | Public |
| `starter_version` | `integer` | nullable | Copied starter version | Public |
| `name` | `text` | not null | User program name | Health |
| `primary_goal` | `text` | not null | Program goal | Health |
| `roadmap` | `jsonb` | not null; `{}` | User program roadmap | Health |
| `active` | `boolean` | not null; `true` | Current-program marker | Health |
| `revision` | `bigint` | not null; `1` | Optimistic concurrency revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last replacement/activation | Private |
| `scheduled_through` | `date` | nullable | Last date the schedule fill covered; only moves forward | Operational |

**Current constraints and indexes**

- Primary key: `id`.
- FK `user_id → auth.users CASCADE`; FK `starter_program_id → starter_programs SET NULL`.
- Goal vocabulary matches training profiles; revision `> 0`.
- Named index `idx_programs_user(user_id)`.
- Partial unique `idx_programs_one_active_per_user(user_id) WHERE active=true`.
- **Gap**: `starter_program_id` and `starter_version` may be independently null/non-null.

**Mutation model**: Create/replace takes a per-user program advisory lock, deactivates the prior
active program when necessary, and changes the revision. Replace updates the units the request
names by `id` in place, inserts the rest, and deletes units the request omits; when the program is
active it also updates that program's planned unstarted sessions in the same transaction.

**Migration sources**: `012_create_training_domain`; one-active invariant added by
`014_guided_experience_contracts`; `scheduled_through` added by
`045_program_weekdays_and_rolling_schedule`.

### Table: `public.program_workouts`

**Purpose**: Ordered workout in a user-owned program snapshot.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Program workout identity | Health |
| `program_id` | `uuid` | not null | Parent program | Health |
| `name` | `text` | not null | Workout name snapshot | Health |
| `preferred_weekday` | `smallint` | nullable | Preferred ISO weekday | Health |
| `sequence_position` | `integer` | not null | Positive program order | Health |
| `kind` | `text` | not null; `'exercises'` | `exercises` workout or planned `sport` session | Health |
| `sport_id` | `text` | nullable | Canonical sport identifier of a sport unit | Health |
| `sport_name` | `text` | nullable | Stored sport display name of a sport unit | Health |
| `target_duration_minutes` | `integer` | nullable | Planned duration of a sport unit | Health |
| `target_distance_meters` | `integer` | nullable | Planned distance of a distance-sport unit | Health |
| `sport_notes` | `text` | nullable | Planned note of a sport unit | Health |
| `weekdays` | `smallint[]` | nullable | ISO weekdays the unit sits on; null while the unit is unplaced | Health |
| `warmup_routine_id` | `text` | nullable | Stretching routine the athlete chose to open the workout; `NULL` lets the app pick by body area | Health |
| `cooldown_routine_id` | `text` | nullable | Stretching routine the athlete chose to close the workout; `NULL` lets the app pick by body area | Health |
| `week_targets` | `jsonb` | nullable | Planned minutes of a sport unit for named weeks: a list of `{ week_start, target_duration_minutes, recovery }`, oldest week first; `NULL` when the unit has none | Health |
| `sport_intensity` | `text` | nullable | How a sport unit is meant to feel; only `easy` | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FK `program_id → programs(id) ON DELETE CASCADE`.
- Unique `(program_id, sequence_position)`.
- Weekday 1–7 when present; sequence position `> 0`.
- `kind IN ('exercises', 'sport')`; `program_workouts_sport_kind_check` requires `sport_id`, `sport_name`, and `target_duration_minutes` exactly when `kind = 'sport'` and allows `target_distance_meters` and `sport_notes` only then. Sport id is a 1–64 lowercase slug, name 1–80, duration 1–1440, distance 1–1,000,000, notes 1–2,000.
- A sport unit has no `program_exercises` rows; an exercises unit has at least one (application-enforced).
- `program_workouts_weekdays_check`: `weekdays` is null or holds 1–7 values from 1–7. Uniqueness and ascending order of the values, and "all units placed or none", are application-enforced.
- Checks `program_workouts_warmup_routine_id_check` and `program_workouts_cooldown_routine_id_check`: `NULL`, or a 1–64 character lowercase slug, the rule `workout_templates` follows. The slug names a routine the app bundles or one in the athlete's `stretch_libraries` document, so it is not a foreign key. "No routine on a sport unit" is application-enforced. The choice is not copied to `scheduled_workouts` (050).
- `program_workouts_week_targets_check`: `week_targets` is null, or a JSON array of at most 16,384 bytes on a `sport` unit. Each entry's shape, the Monday rule, one entry per week, and the 104-entry limit are application-enforced. A week without an entry uses `target_duration_minutes` (057).
- `program_workouts_sport_intensity_check`: `sport_intensity` is null, or `easy` on a `sport` unit (057).

**Migration source**: `012_create_training_domain`, `027_add_planned_sport_sessions`,
`045_program_weekdays_and_rolling_schedule`, `050_stretch_libraries_and_program_unit_routines`.

### Table: `public.program_exercises`

**Purpose**: Ordered exercise snapshot in a user-owned program workout.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Program exercise identity | Health |
| `program_workout_id` | `uuid` | not null | Parent workout | Health |
| `catalog_id` | `uuid` | nullable | Catalog provenance | Public |
| `source_starter_exercise_id` | `uuid` | nullable | Starter provenance | Public |
| `name` | `text` | not null | Immutable display snapshot | Health |
| `category` | `text` | not null | Immutable category snapshot | Health |
| `modality` | `text` | not null | Strength/cardio snapshot | Health |
| `exercise_order` | `integer` | not null | Positive order | Health |
| `target_sets` | `integer` | not null | Positive set count | Health |
| `target_reps` | `integer` | nullable | Repetition target | Health |
| `target_weight` | `numeric(9,2)` | nullable | Weight target | Health |
| `target_duration_seconds` | `integer` | nullable | Duration target | Health |
| `rest_seconds` | `integer` | nullable | Rest target | Health |
| `notes` | `text` | nullable | User prescription notes | Health |
| `superset_group` | `smallint` | nullable | Superset or circuit the exercise is done in; `NULL` when not grouped | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FK `program_workout_id → program_workouts CASCADE`.
- FKs `catalog_id → exercise_catalog SET NULL` and
  `source_starter_exercise_id → starter_exercises SET NULL`.
- Unique `(program_workout_id, exercise_order)`.
- Modality `strength|cardio`; order and target sets `> 0`.
- At least one of repetition or duration target is present.
- **Gap**: modality shape/positive targets are not fully database-enforced.
- **Gap**: provenance FKs have no child-side indexes.

**Migration source**: `012_create_training_domain`.

### Table: `public.scheduled_workouts`

**Purpose**: Dated materialized workout snapshot and authoritative planned outcome.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Scheduled workout identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `program_id` | `uuid` | nullable | Program provenance | Health |
| `program_workout_id` | `uuid` | nullable | Program-workout provenance | Health |
| `date` | `date` | not null | Scheduled local calendar date | Health |
| `name` | `text` | not null | Immutable workout name snapshot | Health |
| `sequence_position` | `integer` | nullable | Program sequence position | Health |
| `status` | `text` | not null; `'planned'` | Planned/finalized outcome | Health |
| `finalized_at` | `timestamptz` | nullable | Outcome finalization instant | Health |
| `resolution` | `text` | nullable | How a missed workout was resolved: `skipped` or `recovered` | Health |
| `resolved_at` | `timestamptz` | nullable | Resolution instant | Health |
| `revision` | `bigint` | not null; `1` | Optimistic concurrency revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Materialization instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last snapshot/outcome change | Private |
| `kind` | `text` | not null; `'exercises'` | `exercises` workout or planned `sport` session snapshot | Health |
| `sport_id` | `text` | nullable | Sport identifier snapshot of a sport session | Health |
| `sport_name` | `text` | nullable | Sport display snapshot of a sport session | Health |
| `target_duration_minutes` | `integer` | nullable | Planned duration snapshot | Health |
| `target_distance_meters` | `integer` | nullable | Planned distance snapshot | Health |
| `sport_notes` | `text` | nullable | Planned note snapshot | Health |
| `slot_date` | `date` | nullable | Layout date the program fill generated this session for; never updated, including by a move; null on recover copies, off-plan sessions, and rows older than migration 045 | Operational |
| `sport_intensity` | `text` | nullable | Intensity snapshot of a sport session; only `easy` | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FK `user_id → auth.users CASCADE`.
- FKs `program_id → programs SET NULL` and `program_workout_id → program_workouts SET NULL`.
- Status: `planned|in_progress|completed|incomplete|missed`; revision `> 0`. A sport session only ever holds `planned`, `completed`, or `missed` (application-enforced).
- `kind IN ('exercises', 'sport')`; `scheduled_workouts_sport_kind_check` mirrors the `program_workouts` pair rule. A sport row has no `scheduled_sets`; its completion is the `sport_activities` row whose `scheduled_workout_id` points at it.
- Named index `idx_scheduled_workouts_user_date(user_id, date)`.
- Partial unique `uq_scheduled_workouts_unit_slot(program_workout_id, slot_date) WHERE program_workout_id IS NOT NULL AND slot_date IS NOT NULL`: one session per program unit per layout date, so the fill is idempotent and a moved session's slot is never refilled.
- Partial index `idx_scheduled_workouts_program_planned(program_id, date) WHERE status = 'planned'` for program start, edit, and removal.
- Resolution: `skipped|recovered`; `scheduled_workouts_resolution_check` limits values and `scheduled_workouts_resolution_pair` requires `resolution` and `resolved_at` to be both null or both set.
- `scheduled_workouts_sport_intensity_check`: `sport_intensity` is null, or `easy` on a `sport` session. `target_duration_minutes` is the unit's entry for the Monday-to-Sunday week of `slot_date`, or the unit's base target when that week has none (057).
- Migration `020` backfilled `recovered` from `idempotency_records` rows with scope `schedule/recover`, marking the missed source each recovery copied.
- **Gap**: no DB check ties finalized states to `finalized_at`.
- **Gap**: no DB check limits `resolution` to `missed` rows; corrections clear it in application code.
- **Gap**: no provenance FK indexes.

**Migration source**: `012_create_training_domain`, `020_add_scheduled_workout_resolution`, `027_add_planned_sport_sessions`.

### Table: `public.scheduled_sets`

**Purpose**: Immutable dated set target snapshot under a scheduled workout.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Scheduled-set identity | Health |
| `scheduled_workout_id` | `uuid` | not null | Parent scheduled workout | Health |
| `program_exercise_id` | `uuid` | nullable | Program-exercise provenance | Health |
| `catalog_id` | `uuid` | nullable | Catalog provenance | Public |
| `exercise_name` | `text` | not null | Immutable display snapshot | Health |
| `exercise_category` | `text` | not null | Immutable category snapshot | Health |
| `exercise_modality` | `text` | not null | Strength/cardio snapshot | Health |
| `exercise_order` | `integer` | not null | Positive exercise order | Health |
| `set_index` | `integer` | not null | Positive set order | Health |
| `target_reps` | `integer` | nullable | Repetition target | Health |
| `target_weight` | `numeric(9,2)` | nullable | Weight target | Health |
| `target_duration_seconds` | `integer` | nullable | Duration target | Health |
| `rest_seconds` | `integer` | nullable | Rest target | Health |
| `notes` | `text` | nullable | Dated prescription notes | Health |
| `created_at` | `timestamptz` | not null; `now()` | Snapshot creation instant | Private |
| `superset_group` | `smallint` | nullable | Group of the set's exercise, repeated on each of its sets; `NULL` when not grouped | Health |

**Current constraints and indexes**

- Primary key: `id`.
- FK `scheduled_workout_id → scheduled_workouts CASCADE`.
- FKs `program_exercise_id → program_exercises SET NULL` and
  `catalog_id → exercise_catalog SET NULL`.
- Unique `(scheduled_workout_id, exercise_order, set_index)`.
- Modality `strength|cardio`; exercise order/set index `> 0`.
- At least one of repetition or duration target is present.
- The unique backing index supports ordered parent loads.
- **Gap**: modality shape/positive targets are not fully database-enforced.
- **Gap**: provenance FKs have no child-side indexes.

**Migration source**: `012_create_training_domain`.

### Table: `public.workout_sessions`

**Purpose**: UUID-addressed performed workout; multiple sessions may share a calendar date.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Session identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `scheduled_workout_id` | `uuid` | nullable | Optional planned-workout provenance | Health |
| `date` | `date` | not null | Session local calendar date | Health |
| `name` | `text` | not null | Session name | Health |
| `status` | `text` | not null; `'draft'` | Session lifecycle state | Health |
| `notes` | `text` | nullable | Session notes | Health |
| `started_at` | `timestamptz` | nullable | Start instant | Health |
| `completed_at` | `timestamptz` | nullable | Completion instant | Health |
| `revision` | `bigint` | not null; `1` | Optimistic concurrency revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Private |
| `updated_at` | `timestamptz` | not null; `now()` | Last mutation instant | Private |

**Current constraints and indexes**

- Primary key: `id`.
- FK `user_id → auth.users CASCADE`.
- FK `scheduled_workout_id → scheduled_workouts SET NULL`.
- Status: `draft|active|completed|discarded`; revision `> 0`.
- Named index `idx_workout_sessions_user_date(user_id, date)`.
- **Gap**: no index beginning with `scheduled_workout_id`.
- **Gap**: timestamp/state consistency is service-enforced only.

**Migration source**: `012_create_training_domain`.

### Table: `public.day_participation`

**Purpose**: Finalized daily opportunity/participation fact used for streak semantics.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Participation identity | Health |
| `user_id` | `uuid` | not null | Owner | Account |
| `date` | `date` | not null | Opportunity date | Health |
| `scheduled_opportunity` | `boolean` | not null | Whether a plan created an opportunity | Health |
| `participated` | `boolean` | not null | Whether qualifying activity occurred | Health |
| `finalized_at` | `timestamptz` | not null | Finalization instant | Health |
| `timezone` | `text` | not null | Immutable timezone basis | Private |
| `local_date` | `date` | not null | Immutable local-date basis | Health |
| `revision` | `bigint` | not null; `1` | Monotonic preservation revision | Operational |

**Current constraints and indexes**

- Primary key: `id`; unique `(user_id, date)`.
- FK `user_id → auth.users CASCADE`; revision `> 0`.
- Named index `idx_day_participation_user_date(user_id, date)`.
- Finalize inserts once; preserve may change `participated` to true but never back to false.

**Migration source**: `012_create_training_domain`.

### Table: `public.idempotency_records`

**Purpose**: Durable mutation replay, payload mismatch detection, and authoritative response storage.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Record identity | Operational |
| `user_id` | `uuid` | not null | Owner/key namespace | Account |
| `scope` | `text` | not null | Operation family | Operational |
| `operation_key` | `text` | not null | Stable client operation key | Operational |
| `request_hash` | `text` | not null | Canonical payload fingerprint | Operational |
| `response_status` | `integer` | not null | Original HTTP status | Operational |
| `response_body` | `jsonb` | not null | Original authoritative response | Private |
| `resource_type` | `text` | not null | Affected resource kind | Operational |
| `resource_id` | `uuid` | nullable | Affected resource identity | Private |
| `resource_revision` | `bigint` | nullable | Resulting revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | First accepted request instant | Private |
| `expires_at` | `timestamptz` | nullable | Optional replay expiry | Private |

**Current constraints and indexes**

- Primary key: `id`.
- FK `user_id → auth.users CASCADE`.
- Unique `(user_id, scope, operation_key)`, which supports replay lookup and row locking.
- **Gap**: no expiry index/cleanup job and most writers leave `expires_at` null.
- **Gap**: response status, revision, and expiry ordering are not checked.

**Migration source**: `012_create_training_domain`.

### Table: `public.legacy_adoptions`

**Purpose**: One-time marker linking a user's legacy training data to an adopted program.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | User identity and row identity | Account |
| `program_id` | `uuid` | not null | Adopted program | Health |
| `operation_key` | `text` | not null | Adoption retry key | Operational |
| `adopted_at` | `timestamptz` | not null; `now()` | Adoption instant | Private |

**Current constraints and indexes**

- Primary key and FK: `user_id → auth.users CASCADE`.
- FK `program_id → programs CASCADE`.
- Unique `(user_id, operation_key)`; because `user_id` is already the PK, this second uniqueness is
  logically redundant for cardinality but records the intended retry identity.
- **Gap**: no child-side index beginning with `program_id`.

**Migration source**: `012_create_training_domain`.

### Table: `public.sport_activities`

**Purpose**: Independent completed sport record; never a structured workout or automatic schedule change.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Resource identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `date` | `date` | not null | Local activity date | Health |
| `sport_id` | `text` | not null | Canonical sport identifier | Health |
| `sport_name` | `text` | not null | Stored sport display name | Health |
| `duration_minutes` | `integer` | not null | Performed duration | Health |
| `notes` | `text` | nullable | Optional athlete notes | Health |
| `source` | `text` | not null; `'manual'` | Origin: `manual` or `apple_health` | Health |
| `external_id` | `text` | nullable | Health store identity of an imported workout | Health |
| `distance_meters` | `integer` | nullable | Imported distance | Health |
| `energy_kcal` | `integer` | nullable | Imported active energy | Health |
| `avg_heart_rate_bpm` | `smallint` | nullable | Imported average heart rate | Health |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Latest aggregate mutation instant | Health |
| `scheduled_workout_id` | `uuid` | nullable | Scheduled sport session this activity fulfilled | Health |
| `perceived_effort` | `smallint` | nullable | Athlete's whole-session effort, 1–10, given after the fact | Health |
| `setting` | `text` | nullable | Where the athlete did it: `indoor` or `outdoor` | Health |
| `started_at` | `timestamptz` | nullable | When the sport began, when known; `date` decides what counts | Health |

**Current constraints and indexes**

- PK `id`; UUID is application-generated (no database default).
- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: sport ID 1–64 characters and lowercase hyphenated slug; sport name 1–80; duration 1–1440 minutes; non-null notes 1–2000.
- Checks: `source IN ('manual', 'apple_health')`; non-null `external_id` 1–128; `distance_meters` 1–1,000,000; `energy_kcal` 1–20,000; `avg_heart_rate_bpm` 30–250; `sport_activities_source_identity_check` requires `external_id` exactly when `source <> 'manual'`.
- Index `idx_sport_activities_user_date(user_id, date DESC, created_at DESC, id DESC)` supports deterministic bounded date-history reads.
- `sport_activities_setting_check`: `setting` is null, `indoor`, or `outdoor` (057). It is a display fact and feeds nothing.
- Partial unique `ux_sport_activities_user_source_external(user_id, source, external_id) WHERE external_id IS NOT NULL` makes a re-imported health workout map to one activity per athlete.
- FK `scheduled_workout_id → scheduled_workouts(id) ON DELETE SET NULL`; partial unique `ux_sport_activities_scheduled_workout(scheduled_workout_id) WHERE scheduled_workout_id IS NOT NULL` allows one activity per scheduled sport session.
- Creation atomically writes participation and an idempotency response; the sport row has no operation-key or revision column. An import whose `(user_id, source, external_id)` already exists returns the existing row and writes nothing. When the request names an owned open sport session, or an import matches the earliest open session for the same sport and date, the same transaction links the activity and marks the session `completed`.

**Ownership/lifecycle**: Private to the authenticated owner, directly or through its block.
Account deletion removes the owned record and any composition children; RLS is enabled without direct-client
policies and existing Data API roles have table privileges revoked.

- Check: `perceived_effort` 1–10 when present. Display only; no stat reads it.
- Link and unlink (contract 1.3.0) change only `scheduled_workout_id`, take `schedule:` then `sport-activity:`, lock the activity and session rows, and store an idempotency response.

**Migration source**: 018, 022 (origin, identity, and measurements), 027 (scheduled sport session link), 028 (perceived effort).

### Table: `public.sport_activity_health_sessions`

**Purpose**: Says that a session recorded in Apple Health is the same game as an activity the athlete logged. A row may name a session that was never imported.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `source` | `text` | not null | Health store: `apple_health` | Health |
| `external_id` | `text` | not null | The health store's identity for the session | Health |
| `sport_activity_id` | `uuid` | not null | The log that has the session | Health |
| `created_at` | `timestamptz` | not null; `now()` | When it was attached | Operational |

**Current constraints and indexes**

- PK `(user_id, source, external_id)`: one athlete's session belongs to at most one log.
- FK `user_id → auth.users(id) ON DELETE CASCADE`; FK `sport_activity_id → sport_activities(id) ON DELETE CASCADE`.
- Checks: `source = 'apple_health'`; `external_id` 1–128 characters. At most five sessions per log, and only on a `manual` activity, are enforced by the API.
- Index `idx_sport_activity_health_sessions_activity(sport_activity_id)`.

**Ownership/lifecycle**: Private to the authenticated owner. Written only under the `sport-activity:` lock, after checking that no other log has the session and that its import completed no planned session. While a row exists, the `sport_activities` import with the same identity is kept but left out of lists and exports, and a later import of it writes nothing. It never changes credit: an attached import is unlinked, so it earns none. Removed with its log or the account. RLS, Data API revocation, and runtime-role provisioning use `secure_table`.

**Migration source**: 061.

### Table: `public.health_exports`

**Purpose**: Write-once record of the health-store identity a device received when it wrote a finished workout to Apple Health, so the same workout is never written twice.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Export identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `workout_kind` | `text` | not null | `scheduled_workout` or `day_log` | Health |
| `workout_id` | `uuid` | not null | The finished workout in that table | Health |
| `source` | `text` | not null | Health store written to (`apple_health`) | Health |
| `external_id` | `text` | not null | Health store identity of the exported workout | Health |
| `exported_at` | `timestamptz` | not null | When the device wrote it | Health |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- FK `user_id → auth.users(id) ON DELETE CASCADE`. No FK to the workout tables: the kind spans two tables; ownership and finished state are checked in the recording transaction.
- Checks: `workout_kind IN ('scheduled_workout', 'day_log')`; `source IN ('apple_health')`; `external_id` 1–128.
- Unique `ux_health_exports_workout(user_id, workout_kind, workout_id, source)` makes the identity write-once per workout and origin.
- Index `idx_health_exports_user_exported(user_id, exported_at DESC, id DESC)` supports owner history reads.
- Recording checks that the workout is owned and finished (planned: finalized with a `completed` or `incomplete` outcome; log: not `rest`), replays the same identity, and conflicts on a different one; it never mutates workouts, participation, or stats.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS is enabled without direct-client policies and existing Data API roles have table privileges revoked.

**Migration source**: 025.

### Table: `public.program_generations`

**Purpose**: Per-athlete ledger of program-draft generation attempts, used only to enforce the daily limit; it stores no draft content.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Attempt identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `local_date` | `date` | not null | Athlete's civil date in the profile timezone when reserved | Operational |
| `status` | `text` | not null; `'pending'` | `pending`, `succeeded`, or `failed` | Operational |
| `model` | `text` | not null | Configured provider model id at request time | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Reservation instant | Operational |
| `completed_at` | `timestamptz` | null | When the provider answered | Operational |

**Current constraints and indexes**

- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Check: `status IN ('pending', 'succeeded', 'failed')`.
- Index `idx_program_generations_user_date(user_id, local_date, status)` serves the daily count.
- Reservation runs under a per-athlete advisory lock: count `succeeded` rows plus `pending` rows younger than two minutes for the local date; insert `pending` when below the limit. The provider call happens outside the transaction; the row is then set to `succeeded` or `failed`. Failed and stale pending rows never count.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS is enabled without direct-client policies, Data API roles have table privileges revoked, and the runtime role holds the `gym_pulse_api_access` policy.

**Migration source**: 031.

### Table: `public.mobility_sessions`

**Purpose**: Finished stretching routine recorded by the athlete. A stored fact only; no stat, participation, record, volume, plan, or schedule read consumes it.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Entry identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `date` | `date` | not null | Athlete's local date of the routine | Health |
| `routine_id` | `text` | not null | App-bundled routine identifier (not validated against a catalog) | Health |
| `routine_name` | `text` | not null | Routine display name at recording time | Health |
| `context` | `text` | not null | `warmup`, `cooldown`, `rest_day`, or `anytime` | Health |
| `duration_seconds` | `integer` | not null | Time spent in the routine | Health |
| `moves_completed` | `smallint` | not null | Moves finished | Health |
| `moves_total` | `smallint` | not null | Moves in the routine | Health |
| `content_version` | `text` | not null | App routine-content version | Operational |
| `operation_key` | `text` | not null | Client create identity | Operational |
| `request_hash` | `text` | not null | Hash of the create request for replay comparison | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: routine ID 1–64 characters and lowercase hyphenated slug; routine name 1–80; `context IN ('warmup', 'cooldown', 'rest_day', 'anytime')`; duration 1–7200 seconds; moves 1–100 each; `mobility_sessions_moves_check` requires `moves_completed <= moves_total`; content version 1–32; operation key 1–128.
- Unique `ux_mobility_sessions_user_operation(user_id, operation_key)` is the create retry identity: insert-on-conflict-do-nothing, then a matching `request_hash` replays and a different one is an idempotency conflict. No `idempotency_records` row is written.
- Index `idx_mobility_sessions_user_date(user_id, date DESC, created_at DESC, id DESC)` supports deterministic bounded range reads.
- Rows are write-once; the owner may delete one. No revision column.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS is enabled without direct-client policies, Data API roles have table privileges revoked, and the runtime role holds the `gym_pulse_api_access` policy.

**Migration source**: 033.

### Table: `public.workout_imports`

**Purpose**: One Strong or Hevy CSV import committed by the athlete. The file is never stored; the row keeps the options, counts, and the replay body. Each day log the import created references it.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; generated | Import identity (application-generated on commit) | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `source` | `text` | not null | `strong` or `hevy` | Private |
| `source_weight_unit` | `text` | not null | Unit the file's weights were in (`lb`/`kg`) | Private |
| `weight_unit` | `text` | not null | Athlete unit the weights were converted to | Private |
| `unmatched` | `text` | not null | `keep` or `skip` for unmatched exercise names | Private |
| `first_date` | `date` | nullable | First imported date | Health |
| `last_date` | `date` | nullable | Last imported date | Health |
| `workout_count` | `integer` | not null | Source workouts imported | Health |
| `day_count` | `integer` | not null | Day logs created | Health |
| `set_count` | `integer` | not null | Set logs created | Health |
| `operation_key` | `text` | not null | Client commit identity | Operational |
| `request_hash` | `text` | not null | File hash plus options, for replay comparison | Operational |
| `response_body` | `jsonb` | not null | Stored commit response for exact replay | Health |
| `created_at` | `timestamptz` | not null; `now()` | Commit instant | Operational |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: `source IN ('strong', 'hevy')`; both units `IN ('lb', 'kg')`; `unmatched IN ('keep', 'skip')`; counts ≥ 0; operation key 1–128; `workout_imports_range_check` requires `last_date >= first_date`.
- Unique `ux_workout_imports_user_operation(user_id, operation_key)` is the commit retry identity: a matching `request_hash` replays `response_body`; a different one is an idempotency conflict. No `idempotency_records` row is written.
- Index `idx_workout_imports_user_created(user_id, created_at DESC, id DESC)` serves the owner list.
- Commit runs under a per-athlete advisory lock, re-reads existing log dates, and inserts the day logs and set logs with array `unnest` inserts (COPY is refused under RLS for the runtime role).
- Rows are write-once; deleting one cascades to its day logs.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS is enabled without direct-client policies, Data API roles have table privileges revoked, and the runtime role holds the `gym_pulse_api_access` policy.

**Migration source**: 038.

### Table: `public.knee_kit_days`

**Purpose**: One athlete's daily knee checklist and pain log for one local calendar date. A stored fact only; the API computes no guidance or streak from it, and no stat, participation, record, volume, plan, schedule, or day-status read consumes it.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Record identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `date` | `date` | not null | Athlete's local calendar date | Health |
| `completed_items` | `text[]` | not null; `'{}'` | App-bundled checklist item ids the athlete ticked, stored sorted (not validated against a catalog) | Health |
| `morning_pain` | `smallint` | nullable | Morning knee pain, 0–10; null when not logged | Health |
| `activity_pain` | `smallint` | nullable | Knee pain during activity, 0–10; null when not logged | Health |
| `sharp_pain` | `boolean` | not null; `false` | Athlete reported sharp pain | Health |
| `limping` | `boolean` | not null; `false` | Athlete reported limping | Health |
| `revision` | `bigint` | not null; `1` | Optimistic concurrency revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | First save instant | Operational |
| `updated_at` | `timestamptz` | not null; `now()` | Last replacement instant | Operational |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: each pain value 0–10; `revision > 0`; `ck_knee_kit_days_completed_items` allows at most 12 items, none null or empty, each a lowercase hyphenated slug of 1–64 characters (checked on the comma-joined array). Uniqueness of items within a day is enforced by the API, because a CHECK cannot compare array elements.
- Unique `ux_knee_kit_days_user_date(user_id, date)` is the identity and serves the oldest-first range read.
- A save fully replaces the row and increments `revision`; an empty day is still a row. Retries use `idempotency_records` under scope `knee-kit-days/put`, written in the same transaction.

**Ownership/lifecycle**: Private to the authenticated owner. Rows are removed only by account deletion; RLS is enabled without direct-client policies, Data API roles have table privileges revoked, and the runtime role holds the `gym_pulse_api_access` policy.

**Migration source**: 037.

### Table: `public.nutrition_days`

**Purpose**: One set of daily nutrition totals per athlete and calendar date, typed, imported from Health, or (since 030) the sum of the date's food entries.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Day identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `date` | `date` | not null | Athlete's local calendar date | Health |
| `energy_kcal` | `integer` | nullable | Energy in kilocalories | Health |
| `protein_g` | `numeric(6,1)` | nullable | Protein in grams | Health |
| `carbs_g` | `numeric(6,1)` | nullable | Carbohydrate in grams | Health |
| `fat_g` | `numeric(6,1)` | nullable | Fat in grams | Health |
| `source` | `text` | not null | `manual` (athlete), `apple_health` (import), or `foods` (sum of food entries) | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision for athlete saves | Operational |
| `logged_at` | `timestamptz` | not null | Last athlete or device save | Health |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: `energy_kcal` 0–20,000; each macro 0–2,000; `source IN ('manual', 'apple_health', 'foods')` (widened in 030); `revision > 0`; `ck_nutrition_days_has_value` requires at least one of the four values.
- Unique `ux_nutrition_days_user_date(user_id, date)` is the identity and serves the oldest-first range read.
- The save transaction enforces: athlete saves carry the current revision; a Health save never overwrites a `manual` row (it returns the stored row and writes only the idempotency ledger); an athlete save over an `apple_health` row converts it to `manual`.
- A `foods` row is the sum of the date's `food_entries`, rewritten by the entry transaction; typed saves and removes on it are refused (`DAY_HAS_FOOD_ENTRIES`) and Health saves are ignored.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS is enabled without direct-client policies, Data API role privileges are revoked, and the `gym_pulse_api` runtime role holds DML plus the `gym_pulse_api_access` policy.

**Migration source**: 029.

### Table: `public.nutrition_targets`

**Purpose**: The athlete's chosen daily nutrition target with the date it took effect, so past days are judged against the target that applied then. GymPulse never computes or changes a target.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Target identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `effective_from` | `date` | not null | First local date the target applies to | Health |
| `protein_g` | `numeric(6,1)` | not null | Daily protein target in grams | Health |
| `energy_kcal` | `integer` | nullable | Optional daily energy target | Health |
| `carbs_g` | `numeric(6,1)` | nullable | Optional daily carbohydrate target | Health |
| `fat_g` | `numeric(6,1)` | nullable | Optional daily fat target | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision of the current target | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: `protein_g` > 0 and ≤ 2,000; `energy_kcal` 1–20,000; each optional macro 0–2,000; `revision > 0`.
- Unique `ux_nutrition_targets_user_effective(user_id, effective_from)`; the current target is the latest `effective_from` on or before the athlete's local today.
- Saving for an existing `effective_from` replaces that row; a new date inserts and earlier rows remain.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; RLS, Data API revocation, and runtime-role provisioning as for `nutrition_days`.

**Migration source**: 029.

### Table: `public.food_catalog`

**Purpose**: Shared copy of every outside food the API has returned, from USDA FoodData Central or Open Food Facts, with values per 100 g. Filled lazily by lookups; refreshed when older than 90 days and the source answers; never edited by clients and never deleted. Open Food Facts rows are tagged by `source` so the ODbL-derived subset can be exported.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Catalog identity | Operational |
| `source` | `text` | not null | `usda` or `open_food_facts` | Operational |
| `source_id` | `text` | not null | `fdcId` or OFF product code | Operational |
| `data_type` | `text` | nullable | `foundation`, `sr_legacy`, `branded`, `off_product` | Operational |
| `gtin` | `text` | nullable | Zero-padded GTIN-14 | Operational |
| `name` | `text` | not null | Food name, 1–200 chars | Operational |
| `brand` | `text` | nullable | Brand, ≤ 120 chars | Operational |
| `energy_kcal_100g` | `numeric(6,1)` | not null | Energy per 100 g | Operational |
| `protein_g_100g` | `numeric(6,1)` | not null | Protein per 100 g | Operational |
| `carbs_g_100g` | `numeric(6,1)` | not null | Carbohydrate per 100 g | Operational |
| `fat_g_100g` | `numeric(6,1)` | not null | Fat per 100 g | Operational |
| `servings` | `jsonb` | not null | List of `{label, grams}`; always includes `100 g` | Operational |
| `search_vector` | `tsvector` | generated | `to_tsvector('simple', name || ' ' || brand)` stored | Operational |
| `fetched_at` | `timestamptz` | not null | Last successful source read | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Operational |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Operational |

**Current constraints and indexes**

- PK `id`; UUID is application-generated.
- Checks: `source IN ('usda', 'open_food_facts')`; `source_id` 1–64 chars; `data_type` in its four values; `gtin ~ '^[0-9]{14}$'`; `name` 1–200; `brand` ≤ 120; energy 0–900 and each macro 0–100 per 100 g; `servings` is a non-empty JSON array.
- Unique `ux_food_catalog_source_id(source, source_id)` is the identity for upserts.
- `ix_food_catalog_gtin(gtin) WHERE gtin IS NOT NULL` serves barcode lookups in one indexed read.
- `ix_food_catalog_search USING GIN (search_vector)` serves `websearch_to_tsquery` search when the outside source is unavailable.

**Ownership/lifecycle**: Shared; no `user_id` and no personal data. Account deletion leaves it untouched. RLS is enabled without direct-client policies, Data API role privileges are revoked, and the `gym_pulse_api` runtime role holds DML plus the `gym_pulse_api_access` policy.

**Migration source**: 030.

### Table: `public.user_foods`

**Purpose**: A food the athlete typed from a label, stored per serving as read. Private to its owner; archived rather than deleted so existing entries keep their reference.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Food identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `name` | `text` | not null | Food name, 1–200 chars | Health |
| `brand` | `text` | nullable | Brand, ≤ 120 chars | Health |
| `gtin` | `text` | nullable | Zero-padded GTIN-14 | Health |
| `serving_label` | `text` | not null | Serving as labelled, 1–60 chars | Health |
| `serving_g` | `numeric(7,1)` | not null | Serving weight in grams | Health |
| `energy_kcal` | `integer` | not null | Energy per serving | Health |
| `protein_g` | `numeric(6,1)` | not null | Protein per serving | Health |
| `carbs_g` | `numeric(6,1)` | not null | Carbohydrate per serving | Health |
| `fat_g` | `numeric(6,1)` | not null | Fat per serving | Health |
| `archived_at` | `timestamptz` | nullable | Set when archived | Operational |
| `revision` | `bigint` | not null; `1` | Optimistic revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: `name` 1–200; `brand` ≤ 120; `gtin ~ '^[0-9]{14}$'`; `serving_label` 1–60; `serving_g` 0–5,000 exclusive of zero; `energy_kcal` 0–20,000; each macro 0–2,000; `revision > 0`.
- `ix_user_foods_user_active(user_id) WHERE archived_at IS NULL` serves own-food search.
- `ix_user_foods_user_gtin(user_id, gtin) WHERE gtin IS NOT NULL` serves the owner-first barcode lookup.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows after `food_entries`. RLS, Data API revocation, and runtime-role provisioning as for `food_catalog`.

**Migration source**: 030.

### Table: `public.food_entries`

**Purpose**: One logged item on an athlete's day with the values it was logged with, either a food (catalog or own) with a serving and amount, or a quick add of raw totals. The sum of a date's entries is written into `nutrition_days` (`source = 'foods'`) in the same transaction as every change.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Entry identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `date` | `date` | not null | Athlete's local calendar date | Health |
| `kind` | `text` | not null | `food` or `quick_add` | Health |
| `catalog_food_id` | `uuid` | nullable | Catalog food logged | Health |
| `user_food_id` | `uuid` | nullable | Own food logged | Health |
| `serving_label` | `text` | nullable | Serving used, 1–60 chars | Health |
| `serving_g` | `numeric(7,1)` | nullable | Serving weight in grams | Health |
| `amount` | `numeric(5,2)` | nullable | Servings logged, 0.1–50 | Health |
| `energy_kcal` | `integer` | nullable | Snapshot energy | Health |
| `protein_g` | `numeric(6,1)` | nullable | Snapshot protein | Health |
| `carbs_g` | `numeric(6,1)` | nullable | Snapshot carbohydrate | Health |
| `fat_g` | `numeric(6,1)` | nullable | Snapshot fat | Health |
| `section` | `text` | nullable | Day heading the athlete put it under: `breakfast`, `lunch`, `dinner`, `snacks`, or none | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision | Operational |
| `logged_at` | `timestamptz` | not null | When the athlete logged it | Health |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`; FK `catalog_food_id → food_catalog(id) ON DELETE RESTRICT`; FK `user_food_id → user_foods(id) ON DELETE RESTRICT`.
- Checks: `kind IN ('food', 'quick_add')`; `ck_food_entries_kind` requires a `food` entry to reference exactly one food with serving, amount, and all four values, and a `quick_add` entry to reference none with at least one value; value bounds as on `nutrition_days`; `amount` 0.1–50; `revision > 0`; `section` is one of the four headings or null (041). A heading is a label only: no total, target, or other table reads it, and moving an entry between headings writes only `section`, `revision`, and `updated_at`.
- `ix_food_entries_user_date(user_id, date, logged_at)` serves the day list oldest first and the rollup sum.
- `ix_food_entries_user_logged(user_id, logged_at DESC)` serves the 30-day recents query.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows first among the food tables. RLS, Data API revocation, and runtime-role provisioning as for `food_catalog`.

**Migration source**: 030; `section` added by 041.

### Table: `public.food_barcode_misses`

**Purpose**: Barcodes no source could answer, remembered for seven days so a retried scan does not spend the shared Open Food Facts budget. Written only when every source was reachable and said no.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `gtin` | `text` | not null | Zero-padded GTIN-14 | Operational |
| `checked_at` | `timestamptz` | not null | Last time every source said no | Operational |

**Current constraints and indexes**

- PK `gtin`; check `gtin ~ '^[0-9]{14}$'`.

**Ownership/lifecycle**: Shared; no personal data. RLS, Data API revocation, and runtime-role provisioning as for `food_catalog`.

**Migration source**: 030.

### Table: `public.saved_meals`

**Purpose**: A named, ordered list of foods an athlete saved to log again in one request. It stores no energy or macro values; a meal's values are always computed from its foods' current facts. Logging a meal inserts ordinary `food_entries` rows, which never reference a meal.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Meal identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `name` | `text` | not null | Athlete's name for the meal, 1–60 chars | Health |
| `section` | `text` | nullable | Day heading its entries are logged under unless the log names another; same four values as `food_entries.section` | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision; advances on name or item change only | Operational |
| `last_logged_at` | `timestamptz` | nullable | Last time the meal was logged; list order | Health |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Checks: `char_length(name)` 1–60; `revision > 0`; `section` is one of the four headings or null (041).
- Unique `ux_saved_meals_user_name(user_id, lower(name))` enforces one name per athlete ignoring case and serves the owner list and count.

**Ownership/lifecycle**: Private to the authenticated owner; at most 50 per athlete, counted in the create transaction under the `nutrition:` lock. Hard-deleted by the athlete (no entry references a meal). Account deletion removes the rows before `user_foods`. RLS, Data API revocation, and runtime-role provisioning as for `food_catalog`.

**Migration source**: 040; `section` added by 041.

### Table: `public.saved_meal_items`

**Purpose**: One food in a saved meal with the serving and amount to log. Owned through its meal.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Item identity | Operational |
| `meal_id` | `uuid` | not null | Owning meal | Operational |
| `position` | `smallint` | not null | Order in the meal, 0–19 | Health |
| `catalog_food_id` | `uuid` | nullable | Catalog food | Health |
| `user_food_id` | `uuid` | nullable | Own food | Health |
| `serving_label` | `text` | not null | Serving to log, 1–60 chars | Health |
| `serving_g` | `numeric(7,1)` | not null | Serving weight in grams | Health |
| `amount` | `numeric(5,2)` | not null | Servings to log, 0.1–50 | Health |

**Current constraints and indexes**

- PK `id`; FK `meal_id → saved_meals(id) ON DELETE CASCADE`; FK `catalog_food_id → food_catalog(id) ON DELETE RESTRICT`; FK `user_food_id → user_foods(id) ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED` (checked at commit, after the identity cascade has removed both the food and the meal, so removing `auth.users` succeeds; deleting a food a meal still holds is refused at commit).
- Checks: `position` 0–19; `ck_saved_meal_items_food` requires exactly one food reference; serving label 1–60; `serving_g` in (0, 5000]; `amount` 0.1–50.
- Unique `ux_saved_meal_items_position(meal_id, position)` keeps the order and, with the position check, caps a meal at 20 items.
- Unique `ux_saved_meal_items_food_serving(meal_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label)` allows a food and serving once per meal.
- `ix_saved_meal_items_user_food(user_food_id) WHERE user_food_id IS NOT NULL` is the referencing side of the own-food key.

**Ownership/lifecycle**: Inherited from the meal; replaced as a set when the meal changes. The API resolves an own food through the owner-filtered food read before inserting, so an item never references another athlete's food. RLS, Data API revocation, and runtime-role provisioning as for `food_catalog`.

**Migration source**: 040.

### Table: `public.prep_batches`

**Purpose**: A number of portions of one saved meal an athlete plans to cook and then eats from. It copies the meal's name, heading, and items when it is added, so a later change to the meal never changes it. It stores no energy or macro values; they are always computed from its foods' current facts. Logging a portion inserts ordinary `food_entries` rows, which never reference a batch.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Batch identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `source_meal_id` | `uuid` | nullable | The saved meal the batch was added from, while that meal exists; never read to build the batch | Operational |
| `name` | `text` | not null | Meal name copied when the batch was added, 1–60 chars | Health |
| `section` | `text` | nullable | Day heading its portions are logged under unless the log names another; same four values as `food_entries.section` | Health |
| `portions` | `smallint` | not null | Portions the batch makes, 1–30 | Health |
| `portions_left` | `smallint` | not null | Portions not yet eaten, 0 to `portions` | Health |
| `cooked_at` | `timestamptz` | nullable | When the batch was marked cooked; null while it is still to cook | Health |
| `finished_at` | `timestamptz` | nullable | When the last portion went; orders the finished list | Health |
| `note` | `text` | nullable | Athlete's own note, 1–600 chars | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision; advances on every change, a logged portion included | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last change instant | Health |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`; FK `source_meal_id → saved_meals(id) ON DELETE SET NULL`.
- Checks: `char_length(name)` 1–60; `section` is one of the four headings or null; `portions` 1–30; `note` null or 1–600 chars; `revision > 0`; `ck_prep_batches_left` keeps `portions_left` in 0..`portions`; `ck_prep_batches_to_cook` gives a batch not yet cooked every portion; `ck_prep_batches_finished` sets `finished_at` exactly when the batch is cooked with none left.
- `ix_prep_batches_user_open(user_id, created_at, id) WHERE finished_at IS NULL` serves the open lists oldest first and the count for the limit of 20.
- `ix_prep_batches_user_finished(user_id, finished_at DESC, id) WHERE finished_at IS NOT NULL` serves the ten most recently finished.
- `ix_prep_batches_source_meal(source_meal_id) WHERE source_meal_id IS NOT NULL` is the referencing side of the saved-meal key.

**Ownership/lifecycle**: Private to the authenticated owner; at most 20 unfinished per athlete, counted in the add and reopen transactions under the `nutrition:` lock. Finished batches are kept and only the newest ten are listed. Hard-deleted by the athlete (no entry references a batch). Account deletion removes the rows before `saved_meals` and `user_foods`. RLS, Data API revocation, and the runtime-role policy come from `secure_table`.

**Migration source**: 064.

### Table: `public.prep_batch_items`

**Purpose**: One food in one portion of a batch, with its serving and amount, copied from the saved meal's item when the batch was added. Owned through its batch.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Item identity | Operational |
| `batch_id` | `uuid` | not null | Owning batch | Operational |
| `position` | `smallint` | not null | Order in the batch, 0–19 | Health |
| `catalog_food_id` | `uuid` | nullable | Catalog food | Health |
| `user_food_id` | `uuid` | nullable | Own food | Health |
| `serving_label` | `text` | not null | Serving to log, 1–60 chars | Health |
| `serving_g` | `numeric(7,1)` | not null | Serving weight in grams | Health |
| `amount` | `numeric(5,2)` | not null | Servings in one portion, 0.1–50 | Health |

**Current constraints and indexes**

- PK `id`; FK `batch_id → prep_batches(id) ON DELETE CASCADE`; FK `catalog_food_id → food_catalog(id) ON DELETE RESTRICT`; FK `user_food_id → user_foods(id) ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED` (checked at commit, after the identity cascade has removed both the batch and the food).
- Checks: `position` 0–19; `ck_prep_batch_items_food` requires exactly one food reference; serving label 1–60; `serving_g` in (0, 5000]; `amount` 0.1–50.
- Unique `ux_prep_batch_items_position(batch_id, position)` keeps the order and, with the position check, caps a batch at 20 items.
- Unique `ux_prep_batch_items_food_serving(batch_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label)` allows a food and serving once per batch.
- `ix_prep_batch_items_user_food(user_food_id) WHERE user_food_id IS NOT NULL` is the referencing side of the own-food key.

**Ownership/lifecycle**: Inherited from the batch; written once, by one `INSERT ... SELECT` from the owner's saved meal in the add transaction, and never changed. RLS, Data API revocation, and the runtime-role policy come from `secure_table`.

**Migration source**: 064.

### Table: `public.prep_draft_generations`

**Purpose**: Per-athlete ledger of Claude-written prep drafts, used only to enforce the daily limit; it stores no request text, no target, and no draft. Drafts written by the service's own engine are not recorded.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Attempt identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `local_date` | `date` | not null | Athlete's civil date in the profile timezone when reserved | Operational |
| `status` | `text` | not null; `'pending'` | `pending`, `succeeded`, or `failed` | Operational |
| `model` | `text` | not null | Configured provider model id at request time | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Reservation instant | Operational |
| `completed_at` | `timestamptz` | null | When the provider answered | Operational |

**Current constraints and indexes**

- FK `user_id → auth.users(id) ON DELETE CASCADE`.
- Check: `status IN ('pending', 'succeeded', 'failed')`.
- Index `ix_prep_draft_generations_user_date(user_id, local_date, status)` serves the daily count.
- Reservation runs under a per-athlete advisory lock (`prep-draft:`): count `succeeded` rows plus `pending` rows younger than the provider timeout and a margin for the local date; insert `pending` when below the limit. The provider call happens outside the transaction; the row is then set to `succeeded` or `failed`. Failed and stale pending rows never count, so a provider failure never costs the athlete a draft.

**Ownership/lifecycle**: Private to the authenticated owner. Account deletion removes the rows; `secure_table` provisions RLS without direct-client policies, the Data API revoke, and the runtime-role grant and policy. Not part of the account data export: the rows describe no athlete data.

**Migration source**: 065.

### Table: `public.nutrition_profiles`

**Purpose**: The athlete's saved macro calculator plan: the numbers they entered and the targets the service computed when they saved. One row per athlete. Meal templates are never stored; they are rebuilt from the stored targets and the service's fixed USDA food list on every read.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | Authenticated owner; primary key | Account |
| `unit_system` | `text` | not null | `imperial` or `metric`: the units `weight` and `height` were entered in | Operational |
| `weight` | `numeric(5,1)` | not null | Body weight in pounds or kilograms | Health |
| `height` | `numeric(4,1)` | not null | Height in total inches or centimetres | Health |
| `age_years` | `smallint` | not null | Age when saved, 18–100 | Health |
| `sex` | `text` | not null | `male` or `female`, for the resting-energy equation | Health |
| `strength_days` | `smallint` | not null | Weekly strength training days, 0–7 | Health |
| `cardio_days` | `smallint` | not null | Weekly cardio or sport days, 0–7 | Health |
| `activity_level` | `text` | nullable | Athlete's override (`light`, `moderate`, `very`); null follows the suggestion | Health |
| `goal` | `text` | not null | `fat_loss`, `recomp`, `maintenance`, or `muscle_gain` | Health |
| `calorie_adjustment_kcal` | `integer` | not null | Chosen adjustment to maintenance energy | Health |
| `protein_g_per_lb` | `numeric(3,2)` | not null | Chosen protein rate, 0.70–1.10 | Health |
| `fat_g_per_lb` | `numeric(3,2)` | not null | Chosen fat rate, 0.25–0.45 | Health |
| `carb_cycling` | `boolean` | not null; `false` | Whether a training/rest carbohydrate split is shown | Health |
| `preferred_proteins` | `text[]` | not null; `{}` | Preferred protein food ids from the service's fixed list | Health |
| `preferred_carbs` | `text[]` | not null; `{}` | Preferred carbohydrate food ids | Health |
| `exclusions` | `text[]` | not null; `{}` | Exclusion tags (for example `dairy`) | Health |
| `meal_choices` | `jsonb` | not null; `[]` | Up to four `{slot, protein?, carb?, fat?}` swaps | Health |
| `bmr_kcal` | `integer` | not null | Resting energy computed at save | Health |
| `tdee_kcal` | `integer` | not null | Maintenance energy computed at save | Health |
| `target_kcal` | `integer` | not null | Target energy computed at save | Health |
| `protein_g` | `integer` | not null | Protein target computed at save | Health |
| `carbs_g` | `integer` | not null | Carbohydrate target computed at save | Health |
| `fat_g` | `integer` | not null | Fat target computed at save | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision; advances on every replace | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Record instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last save instant | Health |

**Current constraints and indexes**

- PK `user_id`; FK `user_id → auth.users(id) ON DELETE CASCADE`. No secondary index: every read and write is by owner.
- Checks: closed sets for `unit_system`, `sex`, `activity_level`, `goal`; ranges for `weight` (30–660), `height` (48–244), `age_years`, both day counts, the adjustment (−500 to 400), and both rates; each list at most 20 entries; `meal_choices` is a JSON array of at most 4; energy values positive, gram values non-negative; `revision > 0`. The per-unit-system and per-goal ranges are enforced by the service.

**Ownership/lifecycle**: Private to the authenticated owner. Replaced in place under the `nutrition:` lock with an expected revision and the idempotency ledger; never written by a calculation, only by an athlete's save. Removed with the account. RLS, Data API revocation, and runtime-role provisioning through `gym_pulse_private.secure_table`.

**Migration source**: 047.

### Table: `public.stretch_libraries`

**Purpose**: The stretch moves and routines one athlete wrote, as one document. One row per athlete, read and replaced whole and never queried by field. The app owns the bundled stretching catalog; this table holds only what the athlete added to it.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | Authenticated owner; primary key | Account |
| `revision` | `bigint` | not null; `1` | Optimistic revision; advances on every replace | Operational |
| `content` | `jsonb` | not null | `{ "moves": [...], "routines": [...] }`: at most 50 moves and 30 routines of at most 30 items, validated by the service | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Last save instant | Health |

**Current constraints and indexes**

- PK `user_id`; FK `user_id → auth.users(id) ON DELETE CASCADE`. No secondary index: every read and write is by owner.
- Checks: `revision > 0`; `content` is a JSON object of at most 262,144 bytes as text. The shape of the moves and routines (ids, names, doses, the caps, and "an own move a routine names is in the same document") is enforced by the service, because the document is always written whole through it.

**Ownership/lifecycle**: Private to the authenticated owner. Replaced in place under the `stretch-library:` lock with an expected revision and the idempotency ledger, in one transaction. No row means the empty library at revision 0. Nothing else reads it: it is not counted in any stat and is not in the data export. Removed with the account. RLS, Data API revocation, and runtime-role provisioning through `gym_pulse_private.secure_table`.

**Migration source**: 050.

### Table: `public.weeks_off`

**Purpose**: The Monday-to-Sunday weeks an athlete took off. One row per athlete and week. While a row exists, that week's untouched scheduled workouts are finalized as skipped and write no participation row.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `week_start` | `date` | not null | The week's Monday | Health |
| `created_at` | `timestamptz` | not null; `now()` | When the week was first taken off | Operational |

**Current constraints and indexes**

- PK `(user_id, week_start)`; FK `user_id → auth.users(id) ON DELETE CASCADE`. No secondary index: every read and write is by owner and week.
- Check: `week_start` is a Monday (`EXTRACT(ISODOW FROM week_start) = 1`). "Not before the current week" and "at most 8 weeks ahead" depend on the athlete's timezone and are enforced by the service.

**Ownership/lifecycle**: Private to the authenticated owner. Inserted and deleted under the `schedule:` lock, which orders it against the lazy finalization that reads it. The insert also marks that week's unresolved missed workouts skipped in the same transaction. Rows are never updated. A past week's row is kept so history stays explainable. Removed with the account. RLS, Data API revocation, and runtime-role provisioning through `gym_pulse_private.secure_table`.

**Migration source**: 051.

### Table: `public.exercise_notes`

**Purpose**: The athlete's one short private note per exercise, such as "seat height 4". The note belongs to the exercise itself and is shown wherever that exercise comes up; it is separate from the prescription `notes` columns on `exercises`, `program_exercises`, and `scheduled_sets`.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `exercise_key` | `text` | not null | The exercise's name trimmed, whitespace collapsed, lowercased; derived by the API | Health |
| `exercise_name` | `text` | not null | The name as last saved | Health |
| `note` | `text` | not null | The athlete's note | Health |
| `created_at` | `timestamptz` | not null; `now()` | When the note was first saved | Operational |
| `updated_at` | `timestamptz` | not null; `now()` | When the note was last saved | Operational |

**Current constraints and indexes**

- PK `(user_id, exercise_key)`; FK `user_id → auth.users(id) ON DELETE CASCADE`. No secondary index: every read and write is by owner.
- Checks: `exercise_key` and `exercise_name` 1–120 characters; `note` 1–200 characters. The key's derivation from the name and the limit of 500 notes per athlete are enforced by the API.

**Ownership/lifecycle**: Private to the authenticated owner. A save upserts the row and replaces `exercise_name` and `note` (last write wins; no revision, no idempotency record). Clearing a note deletes the row. No other table references it, and it references no exercise row, so deleting or renaming an exercise leaves the note untouched. Removed with the account. RLS, Data API revocation, and runtime-role provisioning through `gym_pulse_private.secure_table`.

**Migration source**: 052.

### Table: `public.weekly_changes`

**Purpose**: The athlete's answer to one change the app proposed for a week, such as "Back squat 185 to 190" or a lighter week. One row per answer, so an undo knows what to restore and another device does not offer the change again. It holds no reason, score, or Apple Health value.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null; `gen_random_uuid()` | Resource identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `week_start` | `date` | not null | Monday of the week the change is for | Health |
| `kind` | `text` | not null | What changes: `lift_target`, or `lighter_week` (063) | Operational |
| `status` | `text` | not null | `accepted`, `skipped`, or `undone` | Health |
| `program_workout_id` | `uuid` | nullable | The unit that held the exercise | Operational |
| `program_exercise_id` | `uuid` | nullable | The program exercise the change is about | Operational |
| `catalog_id` | `uuid` | nullable | Catalog exercise at answer time | Operational |
| `exercise_name` | `text` | not null | Snapshot of the exercise's name; empty for a lighter week | Health |
| `from_reps` | `integer` | nullable | Target reps before; null for a lighter week | Health |
| `from_weight` | `numeric(9,2)` | nullable | Target weight before, in the athlete's unit | Health |
| `to_reps` | `integer` | nullable | Target reps proposed; null for a lighter week | Health |
| `to_weight` | `numeric(9,2)` | nullable | Target weight proposed | Health |
| `workouts` | `jsonb` | nullable | Lighter week only: an array of the workouts it changed, each with its date and, per exercise, the sets it had and kept. `[]` when skipped | Health |
| `removed_sets` | `jsonb` | nullable | Lighter week only: the removed `scheduled_sets` rows as they were, so an undo can put them back. Never returned by the API | Health |
| `revision` | `bigint` | not null; `1` | Optimistic revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | When the athlete answered | Operational |
| `updated_at` | `timestamptz` | not null; `now()` | Latest mutation instant | Operational |

**Current constraints and indexes**

- PK `id`; FK `user_id → auth.users(id) ON DELETE CASCADE`; `program_workout_id → program_workouts(id)`, `program_exercise_id → program_exercises(id)`, and `catalog_id → exercise_catalog(id)`, all `ON DELETE SET NULL`. Same-owner program references are checked in DAO SQL.
- Checks: `week_start` is a Monday; `kind` in the two values; `weekly_changes_kind_shape_check` (063): a lift has both reps and neither JSON column, and a lighter week has no reps, weight, or program and catalog reference and both JSON columns as arrays; `status` in the three values; reps 1–100; a weight is null or above 0; revision positive. "Current or next week" and the limit on one step depend on the request and are enforced by the API.
- Unique `idx_weekly_changes_one_answer(user_id, week_start, program_exercise_id) WHERE status <> 'undone'`: one answer per exercise and week, which may be given again after an undo.
- Unique `idx_weekly_changes_one_lighter_week(user_id, week_start) WHERE kind = 'lighter_week' AND status <> 'undone'` (063): one lighter week answer per week, which may be given again after an undo.
- `idx_weekly_changes_user_week(user_id, week_start, created_at)` for the owner's range read; `idx_weekly_changes_program_workout` and `idx_weekly_changes_program_exercise` for the set-null lookups when program rows are deleted.

**Ownership/lifecycle**: Private to the authenticated owner. Inserted and undone under the `program:` then `schedule:` locks, in the same transaction as the targets they write. A program save that rewrites a unit deletes its exercise rows and so clears `program_exercise_id`; the same transaction points the answers of the running week at the new rows. A lighter week row is written in the same transaction that deletes the sets it names; an undo, or a program save that lays one of its workouts out again, inserts them back where they still fit and marks the row `undone`. `removed_sets` is read with `jsonb_populate_recordset(NULL::scheduled_sets, ...)` and an explicit column list, so a column added to `scheduled_sets` later is simply not restored. A row is never deleted on its own. Removed with the account. RLS, Data API revocation, and runtime-role provisioning through `gym_pulse_private.secure_table`.

**Migration source**: 062, 063.

### Table: `public.criteria_training_blocks`

**Purpose**: Owner-scoped athlete-authored block, optionally associated with an owned program without changing its schedule.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Resource identity | Operational |
| `user_id` | `uuid` | not null | Authenticated owner | Account |
| `program_id` | `uuid` | nullable | Optional program association | Operational |
| `name` | `text` | not null | Athlete-authored name | Health |
| `purpose` | `text` | nullable | Optional athlete purpose | Health |
| `status` | `text` | not null; `'active'` | Lifecycle state | Health |
| `current_stage_order` | `smallint` | not null; `1` | Current stage position | Health |
| `revision` | `bigint` | not null; `1` | Optimistic aggregate revision | Operational |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Health |
| `updated_at` | `timestamptz` | not null; `now()` | Latest aggregate mutation instant | Health |

**Current constraints and indexes**

- PK `id`; application-generated UUID with no database default.
- FK `user_id → auth.users(id) ON DELETE CASCADE`; `program_id → programs(id) ON DELETE SET NULL`. Same-owner program association is checked in DAO SQL.
- Checks: name 1–120; non-null purpose 1–500; status `active|completed|archived`; current stage 1–12; revision positive.
- Indexes `idx_criteria_training_blocks_user_status_updated(user_id, status, updated_at DESC, id DESC)` and `idx_criteria_training_blocks_program(program_id) WHERE program_id IS NOT NULL`.

**Ownership/lifecycle**: Private to the authenticated owner, directly or through its block.
Account deletion removes the owned record and any composition children; RLS is enabled without direct-client
policies and existing Data API roles have table privileges revoked.

**Migration source**: 019.

### Table: `public.criteria_training_stages`

**Purpose**: Ordered athlete-authored definition; qualification criteria are recorded facts, not medical guidance.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Resource identity | Operational |
| `block_id` | `uuid` | not null | Composition owner block | Operational |
| `stage_order` | `smallint` | not null | One-based stage position | Health |
| `name` | `text` | not null | Athlete-authored name | Health |
| `instructions` | `text` | nullable | Athlete-authored instructions | Health |
| `load_level` | `text` | not null | Recorded load category | Health |
| `target_count` | `integer` | nullable | Optional repetition/count target | Health |
| `target_duration_minutes` | `smallint` | nullable | Optional duration target | Health |
| `target_intensity_percent` | `smallint` | nullable | Optional intensity target | Health |
| `required_qualifying_exposures` | `smallint` | not null | Qualifying exposure threshold | Health |

**Current constraints and indexes**

- PK `id`; FK `block_id → criteria_training_blocks(id) ON DELETE CASCADE`. UUID has no database default.
- Unique `(block_id, stage_order)` and `(block_id, id)`; the latter supports same-block composite references.
- Checks: stage order 1–12; name 1–120; non-null instructions 1–1000; load `easy|demanding`; optional count 1–10000, duration 1–1440, intensity 1–100; required exposures 1–20.
- The service enforces 2–12 contiguous stages; SQL bounds alone do not enforce minimum stage count or that current_stage_order exists.

**Ownership/lifecycle**: Private to the authenticated owner, directly or through its block.
Account deletion removes the owned record and any composition children; RLS is enabled without direct-client
policies and existing Data API roles have table privileges revoked.

**Migration source**: 019.

### Table: `public.criteria_training_exposures`

**Purpose**: Performed facts and next-morning response for one stage belonging to the same block.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Resource identity | Operational |
| `block_id` | `uuid` | not null | Composition owner block | Operational |
| `stage_id` | `uuid` | not null | Stage within this block | Operational |
| `performed_on` | `date` | not null | Local exposure date | Health |
| `activity_label` | `text` | not null | Athlete activity description | Health |
| `load_level` | `text` | not null | Recorded load category | Health |
| `performed_count` | `integer` | nullable | Optional performed count | Health |
| `duration_minutes` | `smallint` | nullable | Performed duration | Health |
| `performed_intensity_percent` | `smallint` | nullable | Optional performed intensity | Health |
| `session_outcome` | `text` | not null | Athlete-reported session outcome | Health |
| `next_morning_response` | `text` | nullable | Baseline or above-baseline response | Health |
| `notes` | `text` | nullable | Optional athlete notes | Health |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Health |
| `next_morning_recorded_at` | `timestamptz` | nullable | Response recording instant | Health |

**Current constraints and indexes**

- PK `id`; FK `block_id → criteria_training_blocks(id) ON DELETE CASCADE`; composite FK `(block_id, stage_id) → criteria_training_stages(block_id, id) ON DELETE CASCADE`. UUID has no database default.
- Checks: activity label 1–120; load `easy|demanding`; optional count 1–10000, duration 1–1440, intensity 1–100; outcome `completed_as_planned|modified|stopped`; response `baseline|above_baseline`; non-null notes 1–1000.
- Indexes `idx_criteria_training_exposures_block_created(block_id, created_at DESC, id DESC)` and `idx_criteria_training_exposures_stage_qualifying(stage_id, session_outcome, next_morning_response)`.
- Qualification is derived from completed-as-planned plus baseline response, not persisted in a separate column. Date eligibility/current-stage/response timing rules are service/DAO behavior.

**Ownership/lifecycle**: Private to the authenticated owner, directly or through its block.
Account deletion removes the owned record and any composition children; RLS is enabled without direct-client
policies and existing Data API roles have table privileges revoked.

**Migration source**: 019.

### Table: `public.criteria_training_transitions`

**Purpose**: Append-only explicit stage movement, completion, or archival audit record.

| Column | Type | Null/default | Meaning | Sensitivity |
|---|---|---|---|---|
| `id` | `uuid` | not null | Resource identity | Operational |
| `block_id` | `uuid` | not null | Composition owner block | Operational |
| `action` | `text` | not null | Explicit transition action | Health |
| `from_stage_id` | `uuid` | nullable | Source stage within block | Operational |
| `to_stage_id` | `uuid` | nullable | Destination stage within block | Operational |
| `reason` | `text` | nullable | Required for regression; optional otherwise | Health |
| `created_at` | `timestamptz` | not null; `now()` | Creation instant | Health |

**Current constraints and indexes**

- PK `id`; FK `block_id → criteria_training_blocks(id) ON DELETE CASCADE`; nullable composite `(block_id, from_stage_id)` and `(block_id, to_stage_id)` reference stages with default NO ACTION. UUID has no database default.
- Checks: action `advance|regress|complete|archive`; non-null reason 1–500; regression requires non-null reason.
- Index `idx_criteria_training_transitions_block_created(block_id, created_at, id)` supports ordered audit history.
- Explicit transitions preserve exposure/history; criteria completion never advances a stage automatically.

**Ownership/lifecycle**: Private to the authenticated owner, directly or through its block.
Account deletion removes the owned record and any composition children; RLS is enabled without direct-client
policies and existing Data API roles have table privileges revoked.

**Migration source**: 019.

## 7. Schema count reconciliation

The physical counts below count only supported `auth.users` columns and application-defined public
columns:

| Domain | Tables | Physical columns |
|---|---:|---:|
| Managed identity | 1 | 1 supported column |
| Profile/settings/body | 4 | 29 |
| Catalog and legacy template/log/plan | 8 | 75 |
| Starter and user programs | 6 | 69 |
| Scheduled execution/history/workflow | 6 | 72 |
| Sport activity | 1 | 16 |
| Health exports | 1 | 8 |
| Program generation | 1 | 7 |
| Mobility sessions | 1 | 13 |
| Knee Kit days | 1 | 11 |
| Workout imports | 1 | 15 (plus `day_logs.import_id`) |
| Nutrition, food logging, and saved meals | 8 | 89 |
| Criteria-based training blocks | 4 | 41 |
| **Total** | **43** | **447** |

The count is derived from the final state after migration 041, not the sum of every historical
`CREATE`/`ALTER` statement.

## 8. Relationship and deletion policy

### Current FK action matrix

| Parent | Child/reference | Delete action | Historical effect |
|---|---|---|---|
| `auth.users` | `user_profiles`, `training_profiles`, `programs`, `scheduled_workouts`, `workout_sessions`, `day_participation`, `idempotency_records`, `legacy_adoptions`, six legacy roots, `sport_activities`, `mobility_sessions`, `workout_imports`, `knee_kit_days`, `criteria_training_blocks`, `user_foods`, `food_entries`, `saved_meals`, `prep_batches`, `prep_draft_generations`, `nutrition_profiles`, `stretch_libraries`, `weeks_off`, `exercise_notes`, `weekly_changes`, `sport_activity_health_sessions` | Cascade | Removes all application-owned data |
| `food_catalog` | `food_entries`, `saved_meal_items`, `prep_batch_items` | Restrict | Catalog rows are never deleted; entries, meal items, and batch items keep their reference |
| `user_foods` | `food_entries` | Restrict | Own foods are archived, never deleted |
| `user_foods` | `saved_meal_items` | No action, deferred | A held own food cannot be deleted on its own; the identity cascade removes meal and food together |
| `saved_meals` | `saved_meal_items` | Cascade | Removes the meal's composition; logged entries are untouched |
| `saved_meals` | `prep_batches` (`source_meal_id`) | Set null | A batch keeps its own copy of the name, heading, and items when its meal is deleted |
| `user_foods` | `prep_batch_items` | No action, deferred | Same rule as a meal item: the identity cascade removes batch and food together |
| `prep_batches` | `prep_batch_items` | Cascade | Removes the batch's composition; logged entries are untouched |
| `program_workouts`, `program_exercises`, `exercise_catalog` | `weekly_changes` | Set null | Keeps the athlete's answer as history without its program or catalog link |
| `workout_templates` | `exercises` | Cascade | Removes mutable template composition |
| `workout_templates` | `day_logs`, `weekly_plans`, `plan_overrides` | Set null | Keeps log/plan row but loses template provenance |
| `exercises` | `exercise_overrides` | Cascade | Removes legacy aggregate detail |
| `exercises` | `set_logs` | Set null | Keeps performed snapshots |
| `day_logs` | `exercise_overrides`, legacy `set_logs` | Cascade | Removes complete legacy log detail |
| `exercise_catalog` | template/starter/program/scheduled exercise references | Set null | Keeps local snapshots |
| `starter_programs` | `starter_workouts` | Cascade | Deletes a catalog version and composition |
| `starter_programs` | `programs` | Set null | Keeps user copy |
| `starter_workouts` | `starter_exercises` | Cascade | Deletes catalog composition |
| `programs` | `program_workouts` | Cascade | Deletes mutable program composition |
| `programs` | `scheduled_workouts` | Set null | Keeps dated snapshot |
| `programs` | `legacy_adoptions` | Cascade | Removes adoption marker with target |
| `program_workouts` | `program_exercises` | Cascade | Deletes mutable program composition |
| `program_workouts` | `scheduled_workouts` | Set null | Keeps dated snapshot |
| `program_exercises` | `scheduled_sets` | Set null | Keeps dated target snapshot |
| `scheduled_workouts` | `scheduled_sets` | Cascade | Removes planned composition |
| `scheduled_workouts` | `workout_sessions` | Set null | Keeps performed session |
| `scheduled_workouts` | `sport_activities` | Set null | Keeps the completed sport activity; the session loses its link |
| `sport_activities` | `sport_activity_health_sessions` | Cascade | Detaches the log's Apple Health sessions; an import of one is listed again |
| `scheduled_sets` | `set_logs` | Set null | Keeps performed result snapshot |
| `workout_sessions` | session `set_logs` | Cascade | Removes complete performed session detail |
| `programs` | `criteria_training_blocks` | Set null | Keeps athlete-authored block |
| `criteria_training_blocks` | stages, exposures, transitions | Cascade | Removes composed record |
| `criteria_training_stages` | exposures via composite same-block FK | Cascade | Removes stage exposure detail |
| `criteria_training_stages` | transition from/to composite same-block FK | No action | Preserves transition references; individual stage deletion is not supported |

### Current ownership and future identity boundary

Every current user-owned root references `auth.users(id)` with cascade deletion; migration 017
closed the six legacy-root FK gaps. Child ownership is inherited through composition parents.
A future identity-boundary decision may introduce an app-owned `app_users` root so application
migrations no longer create the local compatibility stub for provider-managed `auth.users`.
The current runtime does not delete the managed auth row directly.

### Snapshot rule

Delete actions follow a deliberate distinction:

- **Composition** cascades because a child has no independent meaning.
- **Provenance** sets null because the snapshot remains authoritative.
- **User/account ownership** cascades or is explicitly deleted because account deletion is
  irreversible.

The snapshot chain is:

```text
starter program (versioned catalog)
  → program exercise (user-owned snapshot)
    → scheduled set (dated target snapshot)
      → set_logs (performed target/actual snapshot)
```

The current schema correctly snapshots name, category, modality, and targets in the newer layers.
Legacy `exercise_overrides` still cascades with an exercise and is therefore not a durable historical
snapshot; `set_logs` is the preferred per-set history.

## 9. API-to-persistence traceability

| API/product surface | Writes | Reads/derives | Classification |
|---|---|---|---|
| Settings | `user_settings` | `user_settings` or application defaults | Authoritative singleton |
| Profile | `user_profiles`; avatar bytes in Supabase Storage | Profile row plus stored URL | DB + external object |
| Training profile | `training_profiles` | Same row | Authoritative revisioned singleton |
| Starter programs | Migrations only | `starter_programs/workouts/exercises` | Versioned catalog |
| Programs | `programs/workouts/exercises` | Nested program snapshot | Authoritative revisioned aggregate |
| Schedule | `scheduled_workouts/sets` | Joins latest performed results from sessions/set logs | Dated target snapshot |
| Workout sessions | `workout_sessions`, `set_logs` | Session plus performed sets | Authoritative performed history |
| Participation | Internal service writes `day_participation` | Streaks and participation list | Server-derived durable fact |
| Exercise catalog | Migrations only | `exercise_catalog` | Curated catalog |
| Templates | `workout_templates`, `exercises` | Aggregate counts/previews | Legacy authoritative aggregate |
| Logs | `day_logs`, `exercise_overrides`, legacy `set_logs` | Full date-oriented log | Compatibility model |
| Exercise history/records | None | Union set logs through day logs and sessions | Derived |
| Weekly plan | `weekly_plans`, `plan_overrides` | Raw recurring/override rows | Compatibility model |
| Stats | None | Union logs, sessions, sets, participation; settings goal | Derived, no stats table |
| Body weight | `body_weights` | Measurements ordered by date | Authoritative health series |
| Sport activities | `sport_activities`, participation, idempotency | Independent completed sport records | Authoritative activity + durable participation |
| Mobility sessions | `mobility_sessions` | Owner range list, get, delete; nothing else reads it | Authoritative write-once fact; never counted |
| Stretch library | `stretch_libraries`, idempotency | Owner read by primary key; nothing else reads it | Athlete-authored revisioned document; never counted, bundled catalog stays in the app |
| Exercise notes | `exercise_notes` | Owner list of every note; only the data export also reads it | Idempotent by owner and exercise key, last write wins; never counted |
| Weeks off | `weeks_off`, `scheduled_workouts` resolution | Owner list by week range; finalization checks the workout's week | Idempotent by week; never counted; a week off skips untouched workouts instead of leaving misses |
| Weekly changes | `weekly_changes`, `scheduled_sets`, `program_exercises`, idempotency | Owner list by week range; the data export also reads it | Athlete's answers to proposed targets; the API holds no rule and no health value; an accepted one writes plan targets, never a log |
| Workout imports | `workout_imports`, `day_logs`, `set_logs` | Owner list, commit, delete; imported days read as ordinary day logs | Write-once batch owning the day logs it created |
| Knee Kit days | `knee_kit_days`, idempotency | Owner range list oldest first and whole-day replacement; only the data export also reads it | Authoritative revisioned per-day fact; never counted, no guidance computed |
| Nutrition | `nutrition_days`, `nutrition_targets` | Days in range plus the targets that applied | Authoritative revisioned per-day totals and target history |
| Food logging | `food_catalog`, `user_foods`, `food_entries`, `food_barcode_misses`, `nutrition_days` | Search and barcode lookups, recents, day entries with the day as their sum | Shared published facts; owner-scoped entries with snapshot values; same-transaction rollup |
| Macro calculator | `nutrition_profiles`, idempotency | Owner read by primary key; the data export also reads it | Athlete-saved input with the targets computed at save; templates rebuilt on read, never stored |
| Saved meals | `saved_meals`, `saved_meal_items`, idempotency; logging writes `food_entries` and `nutrition_days` | Owner list with current food facts; the data export also reads it | Athlete-authored revisioned list; values never stored; logged entries carry no link back |
| Meal prep | `prep_batches`, `prep_batch_items`, idempotency; adding reads `saved_meals` and `saved_meal_items`; a portion log writes `food_entries` and `nutrition_days` | Owner prep list (open batches, ten newest finished) with current food facts and the shopping list derived from it; the data export also reads it | Athlete-authored revisioned copy of a saved meal; values never stored; logged entries carry no link back |
| Criteria training blocks | Blocks, stages, exposures, transitions, idempotency | Authoritative progress and pending response counts | Athlete-authored record; no automatic plan mutation |
| Account deletion | All user-owned roots, avatar storage, then auth provider | None | Retryable destructive workflow |

### Legacy/session coexistence

- `day_logs` is date-addressed compatibility data. Its contract is singular per user/date.
- `workout_sessions` is UUID-addressed current training history. Multiple rows may share a date.
- `set_logs` is shared, but the `set_logs_parent_check` requires exactly one parent.
- Stats, volume, records, and exercise history union both roots.
- A row must never be attached to both roots, and a single real workout must not be written into both
  domains unless the product explicitly intends two independently counted workouts.
- Deprecating legacy writes requires a separate app/API contract migration; it is not a schema-only
  cleanup.

## 10. Access patterns and index design

### Current named-index inventory

| Table | Named index | Current use |
|---|---|---|
| `workout_templates` | `idx_templates_user(user_id)` | User template list |
| `workout_templates` | `idx_templates_user_type(user_id, type_id)` | Type-filtered template list |
| `exercises` | `idx_exercises_template(template_id)` | Ordered child load/cascade |
| `day_logs` | `idx_logs_user_date(user_id, date)` | Week/date lookup and delete |
| `exercise_overrides` | `idx_overrides_log(day_log_id)` | Log detail/cascade |
| `body_weights` | `idx_body_weights_user(user_id)` | User series; unique user/date also helps |
| `exercise_catalog` | `idx_exercise_catalog_category(category)` | Category filter |
| `weekly_plans` | `idx_weekly_plans_user(user_id)` | Weekly-plan load |
| `plan_overrides` | `idx_plan_overrides_user_date(user_id, date)` | Date-range load |
| `set_logs` | `idx_setlogs_log(day_log_id)` | Legacy log detail/cascade |
| `set_logs` | `idx_setlogs_exercise(exercise_id)` | Exercise history/records filter |
| `set_logs` | `idx_setlogs_session_operation(workout_session_id, operation_key)` partial unique | Extra-set retry identity |
| `set_logs` | `idx_setlogs_required_result(workout_session_id, scheduled_set_id)` partial unique | Required-set upsert identity |
| `programs` | `idx_programs_user(user_id)` | User program list/activation |
| `programs` | `idx_programs_one_active_per_user(user_id)` partial unique | One active program invariant |
| `scheduled_workouts` | `idx_scheduled_workouts_user_date(user_id, date)` | Date-range schedule and regeneration |
| `scheduled_workouts` | `uq_scheduled_workouts_unit_slot(program_workout_id, slot_date)` partial | One filled session per program unit per layout date |
| `scheduled_workouts` | `idx_scheduled_workouts_program_planned(program_id, date)` partial | Replacing or removing a program's planned sessions |
| `workout_sessions` | `idx_workout_sessions_user_date(user_id, date)` | Date-range session list |
| `day_participation` | `idx_day_participation_user_date(user_id, date)` | Date-range participation/streak |
| `sport_activities` | `idx_sport_activities_user_date` | Owner/date/creation/ID history order |
| `sport_activities` | `ux_sport_activities_user_source_external(user_id, source, external_id)` partial unique | One activity per imported health workout |
| `sport_activities` | `ux_sport_activities_scheduled_workout(scheduled_workout_id)` partial unique | One activity per scheduled sport session; schedule-side link lookup |
| `sport_activity_health_sessions` | `idx_sport_activity_health_sessions_activity(sport_activity_id)` | The sessions of each listed activity; cascade on delete |
| `health_exports` | `ux_health_exports_workout(user_id, workout_kind, workout_id, source)` unique | One Health export per finished workout and origin |
| `health_exports` | `idx_health_exports_user_exported(user_id, exported_at DESC, id DESC)` | Owner export history |
| `program_generations` | `idx_program_generations_user_date(user_id, local_date, status)` | Daily program-draft count per athlete |
| `mobility_sessions` | `ux_mobility_sessions_user_operation(user_id, operation_key)` unique | Create retry identity |
| `mobility_sessions` | `idx_mobility_sessions_user_date(user_id, date DESC, created_at DESC, id DESC)` | Owner range reads newest first |
| `workout_imports` | `ux_workout_imports_user_operation(user_id, operation_key)` unique | Commit retry identity |
| `workout_imports` | `idx_workout_imports_user_created(user_id, created_at DESC, id DESC)` | Owner list newest first |
| `day_logs` | `idx_day_logs_import(import_id) WHERE import_id IS NOT NULL` | Import removal |
| `weekly_changes` | `idx_weekly_changes_one_answer` unique (partial), `idx_weekly_changes_user_week(user_id, week_start, created_at)`, two program reference indexes | One open answer per exercise and week; week-range read; set-null lookups |
| `knee_kit_days` | `ux_knee_kit_days_user_date(user_id, date)` unique | One record per athlete and date; oldest-first range read |
| `nutrition_days` | `ux_nutrition_days_user_date(user_id, date)` unique | One day per athlete and date; oldest-first range read |
| `nutrition_targets` | `ux_nutrition_targets_user_effective(user_id, effective_from)` unique | One target per effective date; current-target lookup and range read |
| `food_catalog` | `ux_food_catalog_source_id(source, source_id)` unique | One row per outside food; upsert identity |
| `food_catalog` | `ix_food_catalog_gtin(gtin)` partial | Barcode lookup from the catalog |
| `food_catalog` | `ix_food_catalog_search` GIN | Catalog text search when the outside source is unavailable |
| `user_foods` | `ix_user_foods_user_active(user_id)` partial | Owner's active foods for search |
| `user_foods` | `ix_user_foods_user_gtin(user_id, gtin)` partial | Owner-first barcode lookup |
| `food_entries` | `ix_food_entries_user_date(user_id, date, logged_at)` | Day entries oldest first; rollup sum |
| `food_entries` | `ix_food_entries_user_logged(user_id, logged_at DESC)` | 30-day recents |
| `saved_meals` | `ux_saved_meals_user_name(user_id, lower(name))` unique | One name per athlete ignoring case; owner list and count |
| `saved_meal_items` | `ux_saved_meal_items_position(meal_id, position)` unique | Item order; 20-item cap with the position check |
| `saved_meal_items` | `ux_saved_meal_items_food_serving(meal_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label)` unique | A food and serving once per meal |
| `saved_meal_items` | `ix_saved_meal_items_user_food(user_food_id)` partial | Referencing side of the own-food key |
| `prep_draft_generations` | `ix_prep_draft_generations_user_date(user_id, local_date, status)` | Daily Claude-written prep draft count per athlete |
| `prep_batches` | `ix_prep_batches_user_open(user_id, created_at, id)` partial | Open batches oldest first; count for the limit of 20 |
| `prep_batches` | `ix_prep_batches_user_finished(user_id, finished_at DESC, id)` partial | Ten most recently finished batches |
| `prep_batches` | `ix_prep_batches_source_meal(source_meal_id)` partial | Referencing side of the saved-meal key |
| `prep_batch_items` | `ux_prep_batch_items_position(batch_id, position)` unique | Item order; 20-item cap with the position check |
| `prep_batch_items` | `ux_prep_batch_items_food_serving(batch_id, COALESCE(catalog_food_id, user_food_id), serving_g, serving_label)` unique | A food and serving once per batch |
| `prep_batch_items` | `ix_prep_batch_items_user_food(user_food_id)` partial | Referencing side of the own-food key |
| `criteria_training_blocks` | `idx_criteria_training_blocks_user_status_updated` | Owner/status bounded summary pages |
| `criteria_training_blocks` | `idx_criteria_training_blocks_program` | Nullable program association/set-null |
| `criteria_training_exposures` | `idx_criteria_training_exposures_block_created` | Latest exposure history |
| `criteria_training_exposures` | `idx_criteria_training_exposures_stage_qualifying` | Stage qualification count |
| `criteria_training_transitions` | `idx_criteria_training_transitions_block_created` | Ordered transition audit |

PostgreSQL also creates indexes for every primary key and unique constraint. Several named indexes
are left-prefix duplicates of unique indexes (`body_weights`, `weekly_plans`, `plan_overrides`,
`day_participation`, and legacy `set_logs` parent lookup). They are not removed in this scope;
`pg_stat_user_indexes` and `EXPLAIN (ANALYZE, BUFFERS)` must prove redundancy first.

### Critical query-path audit

| Access path | Current support | Target |
|---|---|---|
| Templates by user/type/subtype, newest update | User/type index; subtype and ordering may sort/filter | Consider `(user_id, type_id, subtype_id, updated_at DESC, id)` only if measured |
| Logs by user/date range | `idx_logs_user_date` | Restore uniqueness on same key |
| Body weights by user, date descending | Unique `(user_id,date)` can scan backward | Drop redundant user-only index only after evidence |
| Programs by user, created order | User index + sort | `(user_id, created_at, id)` when lists grow/paginate |
| Schedule by user/date | `idx_scheduled_workouts_user_date` | Add `created_at,id` tiebreakers if keyset pagination is added |
| Missed workout recovery | User/date index then status/order filter | Partial `(user_id, sequence_position, date, id) WHERE status='missed'` if the path becomes hot |
| Sessions by user/date | `idx_workout_sessions_user_date` | Add `(user_id,date,created_at,id)` for deterministic pagination |
| Session sets | Partial indexes do not cover every parent scan | Add `set_logs(workout_session_id, logged_at, id)` |
| Scheduled-workout extra sets | Joins session by `scheduled_workout_id` without an index | Add `workout_sessions(scheduled_workout_id) WHERE scheduled_workout_id IS NOT NULL` |
| Set-null/cascade on `scheduled_set_id` | No child index beginning with scheduled set | Add `set_logs(scheduled_set_id) WHERE scheduled_set_id IS NOT NULL` |
| Idempotency replay | Unique `(user_id,scope,operation_key)` | Keep; add expiry cleanup index |
| Idempotency cleanup | No supporting index/job | Add `idempotency_records(expires_at) WHERE expires_at IS NOT NULL` |
| Participation streak | Unique user/date; query groups local date | Keep until plan evidence shows need for `(user_id,local_date)` |
| Catalog/starter filters | Small system catalog | Do not add GIN/JSON indexes without scale evidence |
| Exercise history/records | Set-log exercise index plus parent joins | Measure; consider history projection only after query plans show need |

Current sports history uses `(date DESC, created_at DESC, id DESC)` under owner/date bounds.
Training-block summaries use status-filtered offset pages ordered by `(updated_at DESC, id DESC)`,
with a limit-plus-one query; full block detail loads ordered stages, exposures, and transitions.
Exposure and transition histories inside one block are not separately paginated; growth remains
a review trigger. Release-safety PR 18 merged at d96d764 on October 5, 2026, enforcing the
shared inclusive 366-day range limit and exact scoped mutation replay. Deployment and hosted
acceptance remain separate gates. Qualification uses the stage/outcome/response index.

### Missing FK index audit

PostgreSQL does not automatically index referencing columns. The target migration should prioritize
FKs used for joins, cascades, or `SET NULL`, not add every possible index blindly.

High-value missing child-side indexes:

- `workout_sessions(scheduled_workout_id)` and `set_logs(workout_session_id)`.
- `set_logs(scheduled_set_id)`.
- `scheduled_workouts(program_id)` and `scheduled_workouts(program_workout_id)`.
- `scheduled_sets(program_exercise_id)` if program deletion/set-null plans show scans.
- `legacy_adoptions(program_id)`.
- `day_logs(template_id)` and plan/template provenance FKs if template deletion becomes expensive.

Lower-value catalog provenance FKs (`catalog_id`, `source_starter_exercise_id`) should be added only
when deletion/maintenance plans demonstrate table scans at material size.

### Pagination and ordering

**Current**

- Schedule, session, participation, log, and plan reads use date ranges.
- Template, program, body-weight, and catalog lists are not paginated.
- Most queries include deterministic domain order, but some omit an ID tiebreaker.

**Target**

- Bound date-range endpoints to a documented maximum (recommended 366 days) or paginate.
- Use keyset cursors containing every sort key, such as `(date, created_at, id)`.
- Body weight uses `(date, id)` descending; programs use `(created_at, id)`.
- Never introduce deep `OFFSET` pagination for growing history tables.
- Collections remain ordered and return `[]`, not `null`, after the separate contract cleanup.

## 11. Integrity, transactions, and concurrency

### Durable invariant placement

| Invariant | Current location | Target |
|---|---|---|
| Owned lookup is scoped to authenticated UUID | DAO joins/filters plus validated identity FKs | Keep; cross-row ownership remains a DAO obligation |
| One active program/user | Partial unique index + advisory lock | Keep both |
| Program/session/workout revisions are positive | DB checks | Keep |
| Stale mutation is rejected | Conditional `UPDATE ... WHERE revision` or row lock | Keep |
| One performed result per required scheduled set/session | Partial unique index | Keep |
| Extra-set retry key is unique/session | Partial unique index | Require non-null key for session rows |
| Set log has exactly one parent | DB check | Keep |
| Required versus extra scheduled-set shape | DB check | Keep |
| Template exercise strength/cardio shape | Service only | Add DB check |
| Scheduled exercise target shape | Partial DB check + service | Strengthen DB check |
| Singular legacy day log/user/date | Contract/service assumes; DB missing | Restore unique constraint, P0 |
| Settings/body weight valid ranges | Service only | Add DB checks |
| Lifecycle status/timestamps agree | Service only | Add checks after existing-data audit |

### Current transaction boundaries

| Workflow | Atomic work |
|---|---|
| Template create/replace | Template row and complete exercise composition |
| Day-log create/replace | Log, aggregates, and performed sets |
| Weekly plan replace | Delete old weekdays and insert replacement |
| Training-profile mutation | Profile/revision update and exact replay response |
| Program create/replace | Active-program switch, complete workout/exercise composition and exact replay response |
| Legacy adoption | Owned legacy read, active-program switch, future-week snapshots, adoption marker and replay response; fresh keys reload current original-week resources |
| Schedule materialize | Program revision check, all scheduled snapshots, idempotency record |
| Schedule regenerate | Lock domains, reject active session, delete only unstarted work, insert replacement, idempotency |
| Schedule recovery | Copy missed snapshot and idempotency record |
| Session required/extra set mutation | Lock session, validate revision/ownership, write set, advance session and store replay response |
| Scheduled required/extra set mutation | Lock schedule, create/reuse session, write set, update workout outcome and store exact replay response |
| Scheduled finalization/session completion | Finalized outcome, participation preservation and exact replay response commit or roll back together |
| Plan transition | Profile, active program, future schedule, idempotency |
| Sport creation | Activity, optional scheduled sport session completion (explicit id or import auto-match), participation preservation, idempotency response |
| Sport link and unlink | Locked activity and session rows, link change, session completion or reopening (unlink to missed also records the scheduled date's opportunity), idempotency response |
| Training-block mutation | Owned locked aggregate, exposure/response/transition, revision, idempotency response |
| Account deletion | All application-owned roots and composition children; provider identity is separate |

Database transactions contain database work only. Account deletion and avatar upload serialize
privacy-sensitive operations using a per-user session advisory lock on a dedicated connection pool.
That lock spans external storage/Auth calls; it is distinct from the short transaction-scoped
program, schedule, sport, and training-block advisory locks.

### Lock order

Cross-domain planning workflows acquire transaction-scoped advisory locks in this order:

1. `program:<user UUID>`
2. `schedule:<user UUID>`
3. `sport-activity:<user UUID>`
4. Resource row locks (`programs`, `workout_sessions`, `scheduled_workouts`, idempotency rows) as
   needed

Sport creation takes `schedule:` and then `sport-activity:` on every request, because linking an
activity updates `scheduled_workouts`; it never takes `program:`.

Every new workflow touching both domains must preserve that order. Single-session set changes lock
the owned session row directly. Avoid waiting on network I/O inside a transaction.

Nutrition day saves, food-entry writes, saved-meal writes (create, change, delete, log), and
prep-batch writes (add, change, remove, log a portion) share
the `nutrition:<user UUID>` lock, so an entry rollup, a meal log, a portion log, and a typed save for the same
athlete never interleave, and the saved-meal count and name checks and the open-batch count are exact.
A portion log writes its entries, the day's totals, and the batch's count in that one transaction,
so two phones logging the last portion both land and the count stops at zero. Outside food sources are called
before any transaction opens.

Knee Kit day saves take only the `knee-kit:<user UUID>` lock, which serializes the idempotency
check, the revision check, and the write for one athlete. They touch no other domain, so the lock
has no ordering relationship with the locks above.

### Optimistic revisions

- Revision starts at 1; singleton creation accepts expected revision 0.
- A successful logical mutation increments the authoritative aggregate revision exactly once.
- Child set upserts also increment the performed-set revision.
- A stale revision returns the current actual revision/resource where available.
- Bulk snapshot replacement and parent revision advancement occur in the same transaction.
- Direct SQL maintenance must not bypass revision semantics without an explicit repair plan.

### Idempotency

- Key namespace: `(user_id, scope, operation_key)`.
- The first accepted request stores a canonical request hash and authoritative response.
- Same key + same hash replays the response without reapplying side effects.
- Same key + different hash is a conflict.
- Record creation is committed in the same transaction as the mutation.
- Performed required sets additionally upsert by `(workout_session_id, scheduled_set_id)`.
- Extra sets additionally deduplicate by `(workout_session_id, operation_key)`.

**Target retention**: set `expires_at` to 30 days for completed operation records, delete expired rows
in small batches, and retain forever only when an explicit business workflow requires it.

### Isolation and retry

The code uses PostgreSQL's default `READ COMMITTED` isolation plus explicit row/advisory locks and
unique constraints. Retry serialization/deadlock errors only at the service boundary with bounded
backoff and the same idempotency key. Do not blindly retry validation, ownership, revision, or
payload-hash conflicts.

## 12. Account deletion and retention

### Current deletion flow

1. The service serializes account deletion and avatar writes with a per-user session advisory lock.
2. One transaction explicitly deletes every application-owned root, including sports, mobility sessions, Knee Kit days, and
   training blocks; composition children cascade. Global exercise and starter catalogs remain.
3. After commit, avatar deletion removes the bounded owner paths.
4. Supabase Auth Admin deletion runs last, so an auth response lost after deletion cannot strand
   remaining application-held personal data. An already missing provider identity is accepted.
5. Any database, avatar, Auth, or locking failure surfaces `ACCOUNT_DELETION_INCOMPLETE`; the client
   can retry. HTTP 204 means the configured deletion steps succeeded, rather than a hidden failure.
6. Active-user middleware checks the authoritative identity after JWT verification; a missing user
   receives 401, and an unavailable identity check receives 503 without authorizing access.

### Current risks

- Migration 006 creates a minimal `auth.users` compatibility stub locally; production Supabase owns
  that schema and the runtime delegates identity deletion to Auth Admin.
- A JWT can remain cryptographically valid after identity deletion; the active-user check and
  identity FKs prevent treating signature validity alone as authority.
- Provider failure is visible and retryable, but no durable background deletion job/tombstone exists.
  Until Auth deletion succeeds, the identity still exists; after a partial app-data deletion,
  retries must finish the provider work. Durable autonomous completion remains a target.
- Backup copies are not selectively rewritten; they age out with backup retention.

### Target deletion workflow

1. Insert an operational `account_deletion_jobs`/tombstone row outside the user's cascade tree.
2. Middleware rejects all application-data requests for that UUID while deletion is pending.
3. Delete application data transactionally and record completion.
4. Delete the Supabase Auth user via the Admin API; retry transient failure from the durable job.
5. Retain the deny tombstone until at least the maximum JWT lifetime has elapsed after auth deletion.
6. Delete avatar objects or verify provider cascade/ownership before considering the workflow done.
7. Store only error codes and retry metadata in the job, not tokens or response bodies.

Proposed operational fields:

| Field | Type/rule |
|---|---|
| `user_id` | UUID primary key |
| `status` | `pending|data_deleted|auth_deleted|failed` |
| `requested_at`, `updated_at` | `timestamptz`, not null |
| `attempts` | non-negative integer |
| `next_attempt_at` | nullable `timestamptz`, indexed when pending |
| `deny_until` | nullable `timestamptz` after auth deletion |
| `last_error_code` | nullable bounded text; no secrets |

This target needs a separate security-reviewed specification and migration.

### Retention matrix

| Data | Retention | Deletion |
|---|---|---|
| Profiles/settings/body/training/workouts | Until account deletion | Hard delete |
| Historical snapshots | Until account deletion | Hard delete with owner |
| Exercise catalog | Indefinite while referenced/product-supported | Deprecate rather than rewrite history |
| Starter program versions | Indefinite after publication | Mark inactive; remove only after provenance review |
| Idempotency responses | Target 30 days | Scheduled batch cleanup; immediate account cascade |
| Deletion tombstones (target; no current table) | Through auth deletion + max token lifetime | Scheduled cleanup |
| App MMKV cache/outbox | Device-local session lifetime | Clear on sign-out/account deletion |
| Backups/PITR | Infrastructure retention | Age out; not selectively mutated |

## 13. Security and privacy design

### Data access

**Current architecture**: the mobile client uses Supabase only for authentication. All application
data travels through the Go API. The API validates JWT signature, issuer, audience, expiry, and UUID
subject before attaching identity to the request.

**Production database roles**

| Role | Status | Privileges |
|---|---|---|
| Schema owner (`postgres` on Supabase, `DATABASE_MIGRATE_URL`) | Current | Owns every table and the private `gym_pulse_private` schema; used only by `./migrate` (`cmd/migrate`, the release pre-deploy step) and by development/test server startup. No request traffic |
| `gym_pulse_api` (`DATABASE_URL`, `DATABASE_LOCK_URL`) | Current (026) | `USAGE` on `public` and `auth`; `SELECT`, `INSERT`, `UPDATE`, `DELETE` on the 30 application tables; `SELECT` on `auth.users`; one permissive RLS policy per table. No superuser, `BYPASSRLS`, `CREATEROLE`, `CREATEDB`, ownership, `CREATE` on `public`, or access to `schema_migrations`. It may call `gym_pulse_private.schema_version()` (048), which returns only the ledger's version and dirty flag for the startup check |
| `gym_pulse_readonly` | Target | Explicit read access for approved operational diagnostics; audited |
| Supabase `anon`/`authenticated` | Current (016) | No application-table privileges because clients do not use the Data API |
| Supabase service-role key | Current | Server secret for Auth Admin/Storage only; never shipped to the app |

### Runtime role and RLS strategy (026)

The API connects as `gym_pulse_api`, which does not own the tables, so owner bypass no longer
applies to request traffic. RLS stays **enabled and not forced** on every application table, and
migration 026 creates one unconditional permissive policy per table:

```sql
CREATE POLICY gym_pulse_api_access ON public.<table>
    AS PERMISSIVE FOR ALL TO gym_pulse_api USING (true) WITH CHECK (true);
```

Ownership is still enforced in DAO SQL (every owned query carries the authenticated UUID); the
policy only makes rows reachable for the role that the API already authorizes. `anon`,
`authenticated`, and `service_role` have no policy and no grants, so nothing changes for the Data
API. Two alternatives were rejected:

- **`BYPASSRLS` on the runtime role**: granting it needs a superuser, which hosted Supabase does
  not expose to the project owner, and it would hide a table that was created without a policy.
- **Keep requests on the owner role**: every injection or bug in request SQL would carry DDL and
  ownership; this was the main structural gap left after the 2026-10 security sweep.

Operational rules:

- Every migration that creates a table ends with
  `SELECT gym_pulse_private.secure_table('public.<table>');` (migration 044). The helper enables
  RLS, revokes `anon`, `authenticated`, and `service_role`, and grants `gym_pulse_api` DML plus the
  `gym_pulse_api_access` policy. It lives in a private schema no client role can use and runs as
  the caller. Tables from 033 and earlier carry the same SQL inline.
  `internal/dao/supabase_security_migration_test.go` fails when a table is neither listed in 026,
  given its own policy, nor passed to the helper; migration 026 itself raises when any existing
  table is left unprovisioned.
- Migrations from 043 on are re-runnable and single-transaction (`ON CONFLICT`, `IF [NOT] EXISTS`,
  `CREATE OR REPLACE`, drop-before-create for policies and constraints, no `BEGIN`/`COMMIT` or
  `CONCURRENTLY`). `internal/dbmigrate/lint_test.go` enforces it; the CI round-trip job applies,
  fully rolls back, and re-applies every migration and compares the catalog. The authoring rules
  live in `docs/RELEASE_RUNBOOK.md` "Writing a migration".
- `internal/dao/runtime_role_integration_test.go` connects as `gym_pulse_api` and proves it can
  read every application table and `auth.users.id` and is denied DDL, `TRUNCATE`, the ledger, and
  the helper.
- Migration 026 creates the role `NOLOGIN` when absent so local and CI databases need no operator
  step. Production creates it ahead of time with `LOGIN` and a credential; the migration never
  alters an existing role or contains a credential.
- `scripts/validate-supabase-security.sh` asserts the role exists, holds no privileged attribute or
  membership, owns nothing, cannot `CREATE` in `public`, has exactly DML plus a permissive `ALL`
  policy on every application table, cannot reach `schema_migrations`, and can only read
  `auth.users`.
- Rollout order and the `auth.users` grant fallback live in `docs/RELEASE_RUNBOOK.md`.

### Supabase Data API and RLS

**P0 environment verification**

- Prefer disabling the Data API for this database or excluding the application schema from exposed
  schemas.
- Revoke default and existing application-table privileges from `anon` and `authenticated`.
- If any application table remains exposed, enable RLS and define explicit policies; grants decide
  object reachability and RLS decides row reachability.
- Do not add a parallel direct-client data path without a new cross-repository architecture
  decision.
- If views are later exposed, use security-invoker behavior where supported and review privileges.

Migrations 016, 018, 019, and 025 enable RLS without direct-client policies on all 30 application
tables in `public`. Migration 016 revokes public-schema table/sequence/function privileges from
existing `anon`, `authenticated`, and `service_role` roles, revokes PUBLIC function execution, and
sets default revocations for eligible migration owners. Migrations 018/019 explicitly revoke the
new table privileges too. RLS is enabled but not forced; request traffic runs as `gym_pulse_api`
through the explicit policies described above, and migrations run as the owner. Hosted role
inheritance, exposed schemas, default owners, applied migration version, and direct REST/GraphQL
denial still need environment verification. Checked-in hardening is not proof that it has been
deployed.

### Data protection

- Require TLS for database, API, Auth, and Storage traffic.
- Require provider encryption at rest and encrypted backups.
- Do not log JWTs, secrets, service-role keys, request bodies containing health notes, or raw
  idempotency response bodies.
- Treat body weights, goals, workout history, notes, and participation as private health/activity
  data even though GymPulse is not currently a regulated medical-record system.
- Store secrets only in server environment/secret management. `.env` is ignored; `.env.example`
  contains placeholders only.
- Prefer data minimization over column-level encryption. If a future requirement needs searchable
  encrypted fields, create a separate threat model and key-rotation design.

### Ownership checks

- Resource lookup uses both resource ID and authenticated user ID, or joins through an owned parent.
- Missing and foreign owned IDs intentionally return the same not-found behavior.
- Cross-row inserts use `INSERT ... SELECT` through owned parents rather than trusting child UUIDs.
- System catalog rows are globally readable through the API but not user-writable.

## 14. Capacity, maintenance, and operations

### Growth model

Expected relative growth:

1. `set_logs` — largest; sets per workout × workouts per user.
2. `workout_sessions`, `scheduled_sets`, `scheduled_workouts`.
3. `day_logs` while legacy clients remain.
4. `idempotency_records` without cleanup.
5. Programs/templates/settings/catalogs — comparatively small.

Do not partition by default. Reconsider partitioning when a table approaches roughly 100 million
rows, vacuum/index maintenance becomes material, or query plans prove partition pruning would help.
`set_logs` partitioning is non-trivial because current uniqueness and parent relationships cross
legacy/session domains; design it separately with actual data distribution.

### Connection management

**Current**: `pgxpool.NewWithConfig` uses validated configurable pool limits. Main-pool defaults
are max 10/min 1; the dedicated session-advisory-lock pool defaults to max 4/min 0. Both use
30-minute max lifetime, 5-minute max idle time, and 1-minute health checks. Budget both pools
across all replicas plus migration/operations connections. Session-level lock connections require
a direct or session-mode database URL; transaction pooling is unsuitable for that lock pool.
The repository does not establish a runtime-role `statement_timeout` or measured provider capacity.

**Target**

- Validate configured main and lock `MaxConns` across every replica against provider capacity;
  load-test acquisition latency and privacy-operation concurrency before increasing them.
- Tune the existing minimum connections only when measured cold-start latency justifies them.
- Tune the existing lifetime/idle limits and consider jitter from connection-churn evidence.
- Use context deadlines on every query and short transaction; set a conservative
  `statement_timeout` for the runtime role.
- Match pgx prepared-statement mode to any external pooler. Transaction-mode poolers may require
  unnamed/disabled statement caching.
- Monitor active/idle/waiting connections and pool acquisition latency before raising limits.

### Query diagnostics

- Enable and retain `pg_stat_statements` when the hosted plan supports it.
- Review total time, mean time, calls, rows, and buffer behavior for top queries.
- Use `EXPLAIN (ANALYZE, BUFFERS)` on a safe staging copy or bounded production read, never on an
  unbounded destructive statement.
- Alert on slow-query rate, lock waits, deadlocks, connection saturation, replication/PITR lag, and
  failed migrations.
- Inspect `pg_stat_user_indexes` before adding/removing indexes.

### Vacuum and statistics

- Keep autovacuum enabled.
- Watch dead tuples and last auto-vacuum/analyze for `set_logs`, sessions, schedules, and idempotency.
- After a large backfill, run targeted `ANALYZE`.
- Tune per-table autovacuum thresholds only from observed churn; do not copy generic values blindly.
- Batch expiry/deletion to avoid long transactions and vacuum spikes.

### Backup and recovery targets

These are **Target objectives requiring provider verification**, not current claims:

| Objective | Target |
|---|---|
| Encryption | At rest and in transit |
| Point-in-time recovery | At least 7 days when supported |
| Backup retention | At least 30 days for daily recoverable backups |
| RPO | ≤ 15 minutes |
| RTO | ≤ 4 hours |
| Restore exercise | Quarterly into an isolated environment |
| Migration backup | Confirm recoverable point before high-risk backfill/cutover |

A backup is not accepted as evidence until a restore test proves schema, row counts, ownership
constraints, and representative API reads.

### Health signals

Minimum operational dashboard:

- database connections used/available and pgx pool wait time;
- p50/p95/p99 query duration by DAO operation;
- deadlocks, lock waits, statement timeouts, and transaction age;
- table/index size and row estimates for high-growth tables;
- dead tuples, autovacuum/analyze freshness;
- idempotency-record count/expired backlog;
- account deletion jobs pending/failed (after target implementation);
- migration version and failed/dirty state;
- backup/PITR freshness and last successful restore drill.

## 15. Target schema evolution roadmap

Unimplemented items remain targets. Items already shipped in migrations are explicitly identified;
environment verification and future proposals remain separate from as-built schema.

### P0 — Restore the singular legacy log contract

**Problem**: Migration 012 removed unique `(user_id,date)` while current endpoints and error mapping
still require one legacy log per user/date.

**Rollout**

1. **Inspect**: report duplicates grouped by `(user_id,date)`; do not auto-delete health data.
2. **Repair**: if duplicates exist, merge with a reviewed product rule or quarantine for manual
   resolution. Validate child overrides/set logs.
3. **Expand/validate**: create a unique index concurrently on `(user_id,date)`.
4. **Attach**: add the named unique constraint using the validated index.
5. **Verify**: concurrent create test, GET/PUT/DELETE determinism, duplicate error mapping, migration
   up/down behavior on a disposable database.

**Compatibility**: additive protection; old/new API clients already assume the rule.

**Roll-forward**: repair data and recreate the index. Do not drop the guard as a rollback.

### P0 — Verify deployed Supabase Data API isolation

**Current support**: migrations 016/018/019/025 provide RLS and privilege revocation; migration 026
provisions the least-privilege `gym_pulse_api` runtime role and its policies.
**Remaining gap**: applied versions, hosted role inheritance/default grants, exposed schemas, and
whether deployments actually connect as `gym_pulse_api` cannot be proved from source. The mobile architecture does not use direct application-data access.

**Rollout**

1. Inventory exposed schemas, grants, RLS flags, policies, and runtime database role.
2. Disable Data API or remove application schemas from exposure.
3. Revoke `anon`/`authenticated` grants and default privileges.
4. If exposure must remain, enable RLS and add deny-by-default/explicit policies before grants.
5. Exercise mobile flows through the Go API and verify direct REST/GraphQL table access is denied.

**Compatibility**: no supported client uses direct application data access.

### P0 — Make account deletion durable

**Current support**: partial failure is surfaced, deletion is serialized with avatar operations,
authoritative identity is checked, and all roots have identity FKs.
**Remaining gap**: provider failure requires an authenticated retry; no durable background job
or pending-deletion deny tombstone exists.

**Rollout**: specify and add deletion job/tombstone storage, deny middleware, retry worker or
operational processor, avatar cleanup, metrics, and terminal cleanup. Deploy denial support before
changing deletion choreography.

**Compatibility**: preserve HTTP 204 and client sign-out while making backend completion observable.

### Completed in schema — Legacy ownership FKs (017)

The six legacy roots now have validated cascade FKs to `auth.users(id)`. Migration 017 uses
`NOT VALID` installation followed by validation in the same migration; orphan rows fail deployment
and require reviewed reconciliation before rerunning. It does not perform automatic backfill or
prove a production rollout. Verify deployed constraints and deletion-race acceptance. Explicit
account-data deletes are still necessary to delete application data before deleting the provider
identity; do not remove them merely because cascade protection exists.

### P1 — Add durable domain checks

Candidate checks after existing-data audit:

- `user_settings.weight_unit IN ('lb','kg')`, `weekly_goal BETWEEN 1 AND 7`.
- `body_weights.weight > 0`.
- Template/starter/program/scheduled exercise targets are positive and modality-consistent.
- `set_logs.set_index > 0`, non-negative numeric values, completed rows have reps or duration, and
  session rows have an operation key.
- Program starter ID/version are both null or both non-null.
- Finalized schedule/session states agree with their timestamps.
- `exercise_overrides.skipped NOT NULL DEFAULT false` and unique `(day_log_id,exercise_id)`.
- Idempotency status 100–599, positive resource revision, and expiry after creation.

Use `NOT VALID` + validation for check/FK constraints when supported. Unique and `NOT NULL` changes
need preflight queries, backfill, and staged locks.

### P1 — Add high-value indexes and expiry

Add concurrently when production size warrants:

```sql
create index concurrently ... on set_logs (workout_session_id, logged_at, id)
where workout_session_id is not null;

create index concurrently ... on workout_sessions (scheduled_workout_id)
where scheduled_workout_id is not null;

create index concurrently ... on set_logs (scheduled_set_id)
where scheduled_set_id is not null;

create index concurrently ... on idempotency_records (expires_at)
where expires_at is not null;
```

Set 30-day expiry for new idempotency records before enabling batch cleanup. Validate query plans and
cascade/set-null operations.

### P1 — Separate migration execution from API startup

1. Add a release migration job using the same migration source and a dedicated migrator role.
2. Deploy it before API code requiring the expanded schema.
3. Keep application startup compatibility checks but remove automatic DDL only after the release
   path is proven.
4. Run non-transactional operations such as `CREATE INDEX CONCURRENTLY` in explicitly supported
   migration steps.

### P2 — Bound and paginate growing reads

Define maximum date ranges, cursor shapes, deterministic ID tiebreakers, and compatible response
metadata in a cross-repository contract. Deploy additive API fields before app adoption.

### P2 — Remove proven redundant indexes

After sufficient `pg_stat_user_indexes` history and plan comparison, evaluate user-only indexes that
duplicate unique/composite left prefixes. Drop one at a time with rollback SQL and observe latency.

### P3 — Retire legacy persistence

Only after supported mobile versions stop writing legacy logs/plans:

1. stop new legacy writes behind a contract/version gate;
2. reconcile/deduplicate legacy and session history;
3. switch all stats/history reads to the session model;
4. retain compatibility reads for the documented window;
5. archive or migrate rows;
6. remove legacy endpoints/tables in a later breaking release.

### P3 — Partition only from measured need

At roughly 100 million rows or measured maintenance/query pressure, design partitioning for
`set_logs`/sessions with:

- actual row/date/user distribution;
- partition key and pruning evidence;
- global uniqueness replacement;
- FK and cascade behavior;
- online backfill/dual-write or logical-copy plan;
- retention and per-partition vacuum/index policy;
- rollback/roll-forward and old-version compatibility.

## 16. Migration safety standard

Every future schema change must document:

1. **Preflight**: existing invalid/orphan/duplicate row queries and row counts.
2. **Expand**: additive nullable columns, indexes, or not-valid constraints usable by old code.
3. **Backfill**: bounded batches, stable order, resumability, rate limit, and progress metric.
4. **Validate**: constraint validation, query plans, invariant queries, and PostgreSQL-backed tests.
5. **Cutover**: new writes first, then reads; API support before dependent app behavior.
6. **Contract**: only after old code cannot encounter removed fields/behavior.
7. **Cleanup**: later removal of compatibility columns/indexes/code.
8. **Failure**: prefer roll-forward. Down SQL is for disposable/local recovery unless data-loss
   consequences are explicitly acceptable.

Do not combine a large backfill, blocking constraint validation, and application cutover in one
startup migration.

## 17. Validation and drift control

### Mandatory static check

From the API repository root:

```bash
./scripts/validate-database-design.sh
```

It compares migration-created tables and exact table/column pairs to the physical catalog, verifies
all named migration indexes appear, and reconciles the declared inventory with migration-derived
counts. It supports the current unquoted CREATE/ADD COLUMN syntax; it is not a SQL engine and does
not prove types, defaults, constraints, RLS, grants, or DROP/RENAME effects. Those require source
review and optionally a live catalog comparison. It never connects to a database.

### Repository evidence

```bash
go test ./...
golangci-lint run
```

`scripts/smoke-toggle.sh` is not triggered by this documentation-only change because
`docs/CONTRACTS.md` and observable behavior are unchanged.

### Optional live catalog check

On a disposable migrated database or read-only environment:

```sql
select table_schema, table_name, column_name, data_type, is_nullable, column_default
from information_schema.columns
where table_schema in ('public', 'auth')
order by table_schema, table_name, ordinal_position;

select schemaname, tablename, indexname, indexdef
from pg_indexes
where schemaname in ('public', 'auth')
order by schemaname, tablename, indexname;
```

Report one of:

- **Pass**: static validation passes and the live catalog matches migration-derived current state.
- **Drift**: documentation, migrations, or live catalog differ; reconcile intentionally before new
  schema work.
- **Environment unavailable**: static validation passes; live verification is explicitly skipped.

### Definition of complete

- All 37 current tables and 378 supported columns are cataloged.
- All current named indexes, keys, checks, and delete actions are described.
- Every API persistence surface is traceable.
- Every user-owned root has a current and target ownership/deletion outcome.
- Current facts and target recommendations are visibly distinct.
- The drift script and repository gates pass, or an unavailable gate is reported.

## 18. Migration provenance

| Migration | Durable effect |
|---|---|
| 001 | `workout_templates` and user/type indexes |
| 002 | Template `exercises` |
| 003 | `day_logs`, original user/date uniqueness, lookup index |
| 004 | `exercise_overrides` |
| 005 | `user_settings` |
| 006 | `auth.users` compatibility root and `user_profiles` |
| 007 | `body_weights` |
| 008 | `exercise_catalog` and curated seed |
| 009 | Catalog/cardio fields on template exercises |
| 010 | `weekly_plans` and `plan_overrides` |
| 011 | Legacy per-set `set_logs` |
| 012 | Goal-based profile/program/schedule/session/participation/idempotency model; shared set-log parent; drops day-log date uniqueness |
| 013 | Baseline versioned starter programs |
| 014 | One-active-program partial unique index |
| 015 | Settings palette |
| 016 | RLS and Data API/PUBLIC privilege revocations, including eligible default privileges |
| 017 | Six validated legacy ownership FKs to `auth.users(id)` |
| 018 | Independent sports, indexed owner/date history, RLS and role revocation |
| 019 | Criteria blocks, stages, exposures, transitions, constraints/indexes, RLS and role revocation |
| 023 | Settings palette gains `mossChartreuse` |
| 024 | Settings palette gains `voltLime`, `oliveCitrine`, `slateMint` |
| 025 | `health_exports` write-once ledger, RLS and role revocation |
| 026 | `gym_pulse_api` runtime role: DML grants, default DML for future tables, `gym_pulse_api_access` policies on all 30 application tables, `auth.users` read |
| 027 | Planned sport sessions: `kind` and sport snapshot columns on `program_workouts` and `scheduled_workouts`, `sport_activities.scheduled_workout_id` link with partial unique index |
| 028 | `sport_activities.perceived_effort` (1–10, optional) |
| 029 | `nutrition_days` and `nutrition_targets`, RLS and role revocation, runtime-role grant and policy |
| 030 | `food_catalog`, `user_foods`, `food_entries`, `food_barcode_misses`; `nutrition_days.source` gains `foods`; RLS and role revocation, runtime-role grants and policies |
| 031 | `program_generations` daily-limit ledger, RLS and role revocation, runtime-role grant and policy |
| 032 | `exercise_catalog` programming metadata (`pattern`, `muscle_group`, `equipment_required`, `impact`), seed for all rows, checks, `idx_exercise_catalog_pattern` |
| 033 | `mobility_sessions` recorded stretching (write-once, row-level operation key), RLS and role revocation, runtime-role grant and policy |
| 034 | `exercise_catalog.sub_pattern` (nullable, checked) seeded for isolation and push entries; four power entries (Box Jump, Broad Jump, Medicine Ball Slam, Push Press) |
| 037 | `knee_kit_days` daily knee checklist and pain log (one revisioned row per athlete and date), RLS and role revocation, runtime-role grant and policy. 035 and 036 are reserved by other open branches |
| 038 | `workout_imports` CSV import batches (write-once, row-level operation key), `day_logs.import_id` with cascade and partial index, RLS and role revocation, runtime-role grant and policy |
| 040 | `saved_meals` and `saved_meal_items` (athlete-saved lists of foods; no stored values), unique name and item indexes, RLS and role revocation, runtime-role grants and policies |
| 041 | Nullable `section` (four fixed day headings) on `food_entries` and `saved_meals`; no default, no backfill, no index |
| 042 | Settings palette gains `irisViolet`; column default becomes `voltLime`; no stored row changes |
| 045 | `program_workouts.weekdays`, `programs.scheduled_through`, `scheduled_workouts.slot_date`, a weekday check, a partial unique slot index, and a planned-by-program index; no backfill and no row rewrite |
| 046 | Data repair, no schema change: removes untouched future `scheduled_workouts` rows of a program whose `program_workout_id` is null (their workout was deleted under the older contract) and sets the active program's `scheduled_through` to the athlete's today, so the next read refills from tomorrow; past, started, and today's rows stay |
| 047 | `nutrition_profiles` (one saved macro calculator plan per athlete), checks, `secure_table` provisioning; new table only |
| 048 | No table change: `gym_pulse_private.schema_version()`, a `SECURITY DEFINER` function returning the migration ledger's `version` and `dirty`, executable by `gym_pulse_api` only; the server calls it at startup and refuses a schema that is behind or dirty |
| 049 | `exercises.duration_seconds` (seconds per set of a hold or stretch, 1–3600) and `workout_templates.warmup_routine_id` / `cooldown_routine_id` (the stretching routines the athlete chose for a saved workout; 1–64 character slugs, `NULL` for the automatic pick). Additive; no row rewritten |
| 050 | `stretch_libraries` (one JSONB document of the athlete's own stretch moves and routines per athlete, revisioned), `secure_table` provisioning; `program_workouts.warmup_routine_id` / `cooldown_routine_id` with the slug checks 049 gave `workout_templates`. Additive; no row rewritten |
| 051 | `weeks_off` (one row per athlete and Monday-started week taken off, Monday check), `secure_table` provisioning. Additive; no row rewritten |
| 052 | `exercise_notes` (one short private note per athlete and exercise key, length checks), `secure_table` provisioning. Additive; no row rewritten |
| 055 | `user_settings.custom_colors` (nullable JSONB, the athlete's own colour set) with an object-and-size check. Additive; no row rewritten, palette unchanged |
| 057 | `program_workouts.week_targets` (nullable JSONB, a sport unit's planned minutes for named weeks) and `sport_intensity`; `scheduled_workouts.sport_intensity` (snapshot); `sport_activities.setting` (`indoor` or `outdoor`), each with its check. Additive; no row rewritten |
| 058 | Data only, no schema change. Removes the `day_participation` credit a sauna (an unlinked `other` activity named "Sauna") gave a day with nothing else on it; a day left with neither opportunity nor participation is deleted. Ends with a postcondition check |
| 059 | Data only, no schema change. Removes the `day_participation` credit an unlinked Apple Health import (`source` `apple_health`, no `scheduled_workout_id`) gave a day with nothing else on it; a day left with neither opportunity nor participation is deleted. Ends with a postcondition check |
| 061 | `sport_activity_health_sessions` (the Apple Health sessions attached to a sport log), `secure_table` provisioning; `sport_activities.started_at` (nullable). Additive; no row rewritten and no credit changed |
| 062 | `weekly_changes` (the athlete's accepted, skipped, and undone answers to a week's proposed targets), checks, one-answer unique index, `secure_table` provisioning. Additive; no row rewritten |
| 063 | `weekly_changes` may be a lighter week: `kind` allows `lighter_week`, the lift's reps become nullable, `workouts` and `removed_sets` (JSONB), a shape check per kind, one-lighter-week unique index. Additive; no row rewritten |
| 064 | `prep_batches` and `prep_batch_items` (a batch of portions copied from a saved meal; no stored values), state checks, open, finished, source-meal, and item indexes, `secure_table` provisioning. Additive; no row rewritten |
| 065 | `prep_draft_generations` daily-limit ledger for Claude-written prep drafts (no request text, target, or draft), date index, `secure_table` provisioning |

## 19. Decision summary

| Decision | Chosen design | Rejected simpler alternative |
|---|---|---|
| Public identity | Keep UUIDs | Key migration has no measured benefit |
| Historical data | Typed relational snapshots + nullable provenance | Current-source joins would rewrite history |
| API boundary | Go API only for application data | Direct Data API duplicates authorization/business rules |
| Legacy support | Dual roots during compatibility | Immediate removal breaks installed clients |
| Concurrency | Short transactions, advisory/row locks, revisions, unique guards | Last-write-wins risks lost updates/duplicates |
| Indexing | Access-pattern and plan driven | Index-every-column adds write/storage cost |
| Partitioning | Defer until measured large-table threshold | Early partitioning adds complexity without evidence |
| Idempotency | Durable response replay with target 30-day expiry | Permanent storage retains private payloads unnecessarily |
| Schema rollout | Release job; expand/backfill/validate/cutover/cleanup | Startup DDL cannot safely own long migrations |
| Authorization defense | Disable/revoke unused Data API; RLS on anything exposed | Trusting project defaults is not a security boundary |
| Runtime database role | Non-owner `gym_pulse_api` with DML grants and unconditional permissive policies; owner connection migrates only | `BYPASSRLS` needs a superuser on Supabase and hides a missing policy; owner-as-runtime gives request SQL DDL rights |

## 20. References

- `migrations/*.up.sql` — physical schema history
- `internal/dao/*.go` — query, transaction, lock, and ownership behavior
- `docs/CONTRACTS.md` — client-facing API truth
- `gym-pulse-app/types/index.ts` — client contract consumption
- [PostgreSQL constraints](https://www.postgresql.org/docs/current/ddl-constraints.html)
- [PostgreSQL indexes](https://www.postgresql.org/docs/current/indexes.html)
- [PostgreSQL explicit locking](https://www.postgresql.org/docs/current/explicit-locking.html)
- [Supabase: Securing your API](https://supabase.com/docs/guides/api/securing-your-api)
- [Supabase: User management](https://supabase.com/docs/guides/auth/managing-user-data)
- [Supabase: Securing your data](https://supabase.com/docs/guides/database/secure-data)
