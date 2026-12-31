# API Contracts (hand-maintained, for the client)

> This is the **client-facing source of truth** for `/api/v1/*` request bodies,
> validator rules, and response shapes. `swagger.yaml` is auto-generated and
> sometimes lags reality; this file is curated for the people writing the
> Expo app and is what `scripts/smoke.sh` asserts against.
>
> **Update rules**: if you change a `validate:` tag, a `json:` field name, or a
> response shape, update this file in the same commit and re-run
> `scripts/smoke.sh`.

## Conventions

Contract version: **1.32.0**

- Every response, an error included, carries `X-GymPulse-Contract: <version>`,
  the version of this document the server implements (since contract 1.30.0,
  and exposed to browser clients). A client reads it to decide whether a
  request shape that an older server would refuse is safe to send, and treats
  a response without the header as older than 1.30.0. Most additions are
  still detected the way their section says (a key on a response, or a 404
  without the error envelope); the header is for a change that only widens
  what a request may carry, such as "Exercises added during the workout"
  under "Logs". `internal/middleware.ContractVersion` holds the value, and a
  test fails when it differs from the line above or from the newest version
  this document names.
- Base: `http://localhost:8080` (dev) / Railway prod URL.
- Auth: all `/api/v1/*` endpoints require `Authorization: Bearer <jwt>`.
  Production validates the configured issuer and audience using bounded JWKS
  retrieval. Issuer and JWKS are derived from the canonical `SUPABASE_URL`, and
  explicit legacy overrides must match that project. Development may use
  legacy HMAC with `SUPABASE_JWT_SECRET`.
- Production accepts only expiring `RS256` RSA or `ES256` P-256 tokens whose
  JWKS algorithm exactly matches the token, and `sub` must be a UUID.
- `exp`, `nbf`, and `iat` are checked with 30 seconds of clock-skew leeway so a
  device or host a few seconds off does not get a spurious `401`.
- After signature and claim validation, every `/api/v1/*` request verifies
  that the JWT subject still exists in `auth.users`. A deleted identity is
  rejected even while its previously issued access token remains unexpired.
  A server process trusts a confirmed identity for up to 30 seconds, so an
  identity deleted directly in Supabase Auth may keep access for that long;
  deletion through `DELETE /api/v1/account` takes effect on the next request
  to the process that served it, and within 30 seconds on any other process.
- Every authentication failure is
  `401 { "error": "<message>", "code": "AUTHENTICATION_REQUIRED" }` with a
  `WWW-Authenticate` challenge (RFC 6750): `Bearer realm="gym-pulse"` when no
  bearer token was presented, and
  `Bearer realm="gym-pulse", error="invalid_token"` when one was presented but
  failed validation or its subject no longer exists. Clients branch on `code`
  and the challenge, never on the message text. A transient identity-check
  failure is `503 AUTHENTICATION_UNAVAILABLE` and must not sign the user out.
  The same `503` is returned when the issuer's signing keys cannot be read and
  the token's key is not already held: the token was not judged, so it is not a
  `401`. A key already held stays trusted for up to one hour of such an outage.
- Contract 1.10.0 (additive): a deployment may set `ALLOWED_USER_IDS` to keep
  itself private. A valid token whose `sub` is not on that list gets
  `403 { "error": "<message>", "code": "ACCOUNT_NOT_ALLOWED" }` on every
  `/api/v1/*` route, including `DELETE /api/v1/account`. The session is valid,
  so the client must not sign the user out or retry; it shows that the account
  has no access. With the variable unset, every verified user is allowed.
- All bodies are JSON, snake_case. **The client must not camelCase anything.**
- Browser preflight accepts `GET`, `POST`, `PUT`, `PATCH`, `DELETE`, and
  `OPTIONS`, including `Authorization`, `Content-Type`, and `Idempotency-Key`.
  `X-Request-ID` and `X-GymPulse-Contract` are exposed to browser clients. The
  server generates `X-Request-ID` for every request as 32 lowercase hex
  characters, for support correlation; a client-supplied `X-Request-ID` is
  ignored.
- JSON bodies are limited to 1 MiB and exactly one JSON value. Oversized bodies
  return `413 REQUEST_TOO_LARGE` with `details.max_bytes: 1048576`; malformed or
  trailing JSON returns `400 BAD_REQUEST`.
- Every response carries `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  and `Referrer-Policy: no-referrer`; `/api/v1/*` responses add
  `Cache-Control: no-store`. Staging and production also send
  `Strict-Transport-Security: max-age=31536000; includeSubDomains`. The Swagger UI at `/docs/*` is not served in
  staging or production; this document is the contract.
- Every authenticated route is rate limited **per authenticated user** and
  returns `429 { "error": "too many requests, retry shortly", "code": "RATE_LIMITED" }`
  when exceeded. All authenticated requests share 600 per minute. The costliest
  endpoints have tighter limits on top: `PUT /api/v1/profile/avatar` and `DELETE /api/v1/account`
  allow 10 requests per minute; `POST /api/v1/schedule/materialize`,
  `/schedule/regenerate`, `/schedule/recover`, `/plan-transitions/preview`,
  and `/plan-transitions/apply` allow 30 per minute; `GET /api/v1/export`,
  `/export/workout-sets`, `POST /api/v1/imports/preview`, and
  `POST /api/v1/imports` share 6 per minute;
  `POST /api/v1/nutrition/prep/drafts` allows 12 per minute. Clients should
  back off rather than retry immediately.
- Validation failures return `422 { "error": "<message>", "code": "VALIDATION_ERROR", "details": {...} }`;
  the **whole struct is validated** so partial PUTs that omit `required` fields
  will 422 even if you only intend to change one field. See "gotchas" below.

---

## Operational checks

### `GET /health`

Process liveness. Returns `200 {"status":"ok"}` while the HTTP process is
running; it does not query dependencies.

### `GET /ready`

Database-backed readiness. Returns `200 {"status":"ready"}` when PostgreSQL
responds within the bounded readiness timeout. Otherwise returns
`503 {"status":"unavailable"}`. Neither endpoint requires authentication.

---

## Settings

### `GET /api/v1/settings`
Response 200:
```json
{ "weight_unit": "lb" | "kg", "weekly_goal": 1..7, "palette": "obsidianEmber" | "abyssCerulean" | "mossChartreuse" | "voltLime" | "oliveCitrine" | "slateMint" | "irisViolet" }
```
An account that has never saved settings reads the defaults
`{ "weight_unit": "lb", "weekly_goal": 5, "palette": "voltLime", "custom_colors": null, "saved_colors": [] }`.

Contract 1.22.0 (additive) adds `custom_colors`, the athlete's one saved colour
set. It is always present in the response: `null` until the athlete saves one,
otherwise
```json
{
  "active": true,
  "dark":  { "accent": "#FF4FA3", "background": "#0E1320", "surface": "#1A2233", "text": "#F4F6FB" },
  "light": null
}
```
- `active` says whether the app shows this set in place of `palette`. `palette`
  is unchanged by a colour set and is what the app returns to when `active` is
  `false`; the colours stay stored.
- `dark` and `light` are the four colours picked for each appearance. At least
  one is an object; the other may be `null`, and the app derives it. The app
  derives every other colour from the four.
- A server older than 1.22.0 omits the key. A client treats a missing key as
  "this server does not store colour sets" and keeps the set on the device.
- The server stores the colours as given. It does not judge readability; the
  client checks contrast before it saves and again before it draws.

Contract 1.23.0 (additive) adds `saved_colors`: up to 24 colours the athlete
saved to reuse while building their colour set, in the order saved, for
example `["#FFE600", "#0E1320"]`. It is always present: `[]` until the athlete
saves one. Each is `#` and six upper-case hex digits, with no repeats. A server
older than 1.23.0 omits the key; a client treats a missing key as "this server
does not store saved colours" and keeps them on the device.

Contract 1.9.0 (additive) adds the palette value `irisViolet` and changes the
default palette from `obsidianEmber` to `voltLime`. Stored palettes are not
rewritten: an account that already saved any setting keeps the palette it has.
All seven values stay valid, including `mossChartreuse`, `oliveCitrine`, and
`slateMint`, which current app builds no longer offer. A client must tolerate
a palette name it does not know (a newer build may have stored it) and fall
back to its own default for display.

### `PUT /api/v1/settings`
Body is partial; omitted fields preserve their current values:
```json
{ "weight_unit": "lb" | "kg", "weekly_goal": 1..7, "palette": "obsidianEmber" | "abyssCerulean" | "mossChartreuse" | "voltLime" | "oliveCitrine" | "slateMint" | "irisViolet" }
```
Old two-field clients remain compatible and preserve the server palette.
Palette-only updates preserve weight unit and weekly goal. Response 200 is the
full authoritative settings object.

Contract 1.22.0 (additive): the body may also carry `custom_colors` in the
shape `GET` returns. It replaces the whole stored set; a body that omits it or
sends `null` keeps the stored set, so older clients never clear it, and there
is no request that deletes a set (send `"active": false` to stop using it).
Rules, each `422 VALIDATION_ERROR` with `details.field = "body"` and nothing
stored: at least one of `dark` and `light` is an object; an object has all of
`accent`, `background`, `surface`, and `text`; each is `#` and six hex digits
(no three-digit form, no alpha, no names). `active` defaults to `false` when
omitted. Colours are stored and returned in upper case. A first write that
carries only `custom_colors` stores the defaults for the other fields.

Contract 1.23.0 (additive): the body may also carry `saved_colors`, a list
that replaces the whole stored list; `[]` clears it, and a body that omits it
or sends `null` keeps it. Rules, each `422 VALIDATION_ERROR` with
`details.field = "body"` and nothing stored: at most 24 entries; each is `#`
and six hex digits. Colours are stored upper case, and a repeat (after upper
casing) is dropped, keeping the first. A first write that carries only
`saved_colors` stores the defaults for the other fields.

`irisViolet` is accepted since contract 1.9.0. A first write that omits a
field stores that field's default (`lb`, `5`, `voltLime`). Any other palette
name is `422 VALIDATION_ERROR` with `details.field = "body"`.

---

## Profile

### `GET /api/v1/profile`
Response 200:
```json
{
  "id": "<uuid>",
  "display_name": "string|null",
  "avatar_url": "string|null",
  "onboarding_completed": false
}
```
`avatar_url` (contract 1.11.0): the avatar bucket is private. For a photo uploaded
through `PUT /api/v1/profile/avatar`, every profile response carries a signed
Supabase Storage link that works for one hour and is then refused. The same link
is returned for up to 30 minutes, so an image cache keeps working; after that a
new one is issued. Clients show it, never store it as the photo's address, and
read the profile again for a fresh link (a cached profile may hold an expired
one). `null` means no photo, or that a link could not be made right now; the
profile is still returned. An external `https://` URL set through
`PUT /api/v1/profile` is returned unchanged.

Omitting `onboarding_completed` preserves it. `true` completes onboarding;
`false` is rejected with 422 and onboarding cannot be reset through this API.
Unrelated display-name or avatar URL changes never complete onboarding.

### `PUT /api/v1/profile/avatar`

Authenticated `multipart/form-data` with exactly one `file` part containing a
JPEG or PNG of at most 5 MiB. Under the per-user cross-replica lock, the server
loads the current profile and uploads to the inactive bounded slot:
`<user_uuid>/avatar-0` or `<user_uuid>/avatar-1`. It then persists a stable,
versioned reference to that object (never served to clients; the response
carries a signed link, see `GET /api/v1/profile`). The previous active object is never overwritten before
the database update commits. After any database-write error, the new object is
never deleted. A detached read that positively confirms its exact URL turns the
response into success. An unresolved read or one that still shows the old URL
returns an error, because the original autocommit may still complete afterward.
Avatar replacement never deletes any supported avatar object, including after
normal success or positive error confirmation. This preserves compatibility
with generic `PUT /api/v1/profile`, which may repoint `avatar_url` to a
previously issued supported URL. Replacement safely overwrites only the
inactive slot selected from the current database URL. The legacy object and
both slots—at most three objects—remain accessible until account deletion
explicitly removes all three. Response 200 is the full profile snapshot with
the new URL.
Missing/multiple files → 400; oversized → 413; unsupported bytes → 415;
storage failure → 502; unconfigured storage → 503.

### `PUT /api/v1/profile`
Body — **all fields optional** (uses `omitempty`):
```json
{
  "display_name": "string (2-50 chars)",
  "avatar_url": "string (must be an https:// URL)",
  "onboarding_completed": true
}
```
`avatar_url` may be an external `https://` URL, or a link this API issued for one
of the caller's own avatar objects (stored as its stable reference, so a signed
link sent back does not expire in the database). A link to another account's
avatar object is `422 VALIDATION_ERROR` with `details.field = "avatar_url"`.

---

## Goal-based training

These resources use UUID identity. Dates are filters and snapshot attributes,
never mutation URLs. Every owned-resource lookup is scoped to the authenticated
user; a missing or foreign UUID returns the same `404` shape.

All mutations below require `Idempotency-Key: <stable client operation key>`
and an equal non-empty `operation_key` JSON field. During the API-first mobile
migration window, training-profile PUT and custom-program POST/PUT also accept
an omitted JSON field when the header is present; the server normalizes the
header into the request before validation and hashing. New clients always send
both locations, and mismatched values are rejected.
The identical key and identical JSON payload returns the originally stored
status/body. Reusing a key with a different payload returns:
```json
{
  "error": "idempotency key was already used with a different payload",
  "code": "IDEMPOTENCY_CONFLICT",
  "details": { "operation_key": "op-uuid-or-client-stable-string" }
}
```
Revisioned mutation bodies also carry `expected_revision` (`0` only when
creating a singleton training profile, otherwise ≥1). A stale revision returns:
```json
{
  "error": "resource revision conflict",
  "code": "REVISION_CONFLICT",
  "details": { "expected_revision": 3, "actual_revision": 4 },
  "resource": { "id": "<uuid>", "revision": 4 }
}
```
A skip or unskip that does not apply to the workout's current outcome returns:
```json
{
  "error": "workout cannot be skipped",
  "code": "RESOLUTION_CONFLICT",
  "details": { "status": "completed", "resolution": null },
  "resource": { "id": "<uuid>", "revision": 5 }
}
```
A sport activity recorded against a scheduled sport session that is already
completed returns:
```json
{
  "error": "sport session is already completed",
  "code": "SPORT_SESSION_CONFLICT",
  "details": { "status": "completed" },
  "resource": { "id": "<uuid>", "kind": "sport", "status": "completed", "revision": 2 }
}
```
Link and unlink add `details.reason` (`activity_linked`, `session_completed`,
`not_linked`).
An Apple Health session that cannot be attached to a log, or an import that
cannot be changed as one, returns (contract 1.26.0):
```json
{
  "error": "health session is already attached to another activity",
  "code": "HEALTH_SESSION_CONFLICT",
  "details": { "reason": "session_attached" },
  "resource": { "id": "<uuid>", "sport_id": "volleyball", "source": "manual" }
}
```
`reason` and `resource` are `session_attached` with the log that has the
session, `session_counted` with the planned session its import completed, or
`activity_imported` with the imported activity.
A weekly change that no longer fits returns `WEEKLY_CHANGE_CONFLICT` with a
`details.reason` (see "Weekly changes").
All six conflicts are HTTP 409. Standard errors are `401 AUTHENTICATION_REQUIRED`,
`404 NOT_FOUND`, and `422 VALIDATION_ERROR`; all have the top-level
`{"error":"string","code":"CODE","details":{}}` shape.

All inclusive `from`/`to` ranges in this section may contain at most 366
calendar dates. A larger range returns `422 VALIDATION_ERROR` with
`details.field = "range"` before repository access or schedule generation.

### Training profile

#### `GET /api/v1/training-profile`

Response 200:
```json
{
  "primary_goal": "general_health|strength|hypertrophy|conditioning|power|body_composition",
  "available_days": [1, 3, 5],
  "usual_activity": "sedentary|light|moderate|high",
  "experience": "beginner|intermediate|advanced",
  "equipment": ["bodyweight|bands|dumbbells|barbell|machines|cardio_machine|full_gym"],
  "session_duration_minutes": 60,
  "timezone": "America/New_York",
  "preferences": {},
  "revision": 1,
  "created_at": "<RFC3339>",
  "updated_at": "<RFC3339>"
}
```

No saved profile returns `404 NOT_FOUND`; clients then create it with revision
0. `available_days` contains 1..7 unique ISO weekdays (Monday=1), duration is
20..120, equipment values are unique, and `timezone` must be an IANA name.

#### `PUT /api/v1/training-profile`

Partial body; omitted profile fields retain their value. The merged complete
profile is validated. First creation must still supply every profile field.
```json
{
  "primary_goal": "strength",
  "available_days": [1, 3, 5],
  "usual_activity": "moderate",
  "experience": "intermediate",
  "equipment": ["barbell", "dumbbells"],
  "session_duration_minutes": 60,
  "timezone": "America/New_York",
  "preferences": {},
  "expected_revision": 0,
  "operation_key": "profile-create-123"
}
```
Response 200 is the full training-profile shape at its authoritative revision.

### Starter programs

#### `GET /api/v1/starter-programs`

Optional filters: `primary_goal`, `available_days` (1..7),
`available_weekdays` (comma-separated unique ISO weekdays, at most 7), `usual_activity`,
`experience`, `equipment` (comma-separated canonical values, at most 32), and
`session_duration_minutes` (20..120). A non-numeric or non-positive
`available_days` or `session_duration_minutes`, a weekday outside 1..7, or a
list above its cap → 422 `VALIDATION_ERROR`. Matching goal and constraints rank first;
the response remains a catalog, not medical advice. Response 200:
```json
{
  "starter_programs": [{
    "id": "<uuid>", "slug": "strength-3-day", "version": 2,
    "name": "Three-day Strength", "description": "string",
    "primary_goal": "strength", "min_days": 3, "max_days": 4,
    "experience": ["beginner", "intermediate"],
    "equipment": ["barbell"], "duration_minutes": 60,
    "rationale": "string", "roadmap": {},
    "workouts": [{
      "id": "<uuid>", "name": "Full Body A", "preferred_weekday": 1,
      "sequence_position": 1,
      "exercises": [{
        "id": "<uuid>", "catalog_id": "<uuid|null>",
        "name": "Back Squat", "category": "legs", "modality": "strength",
        "exercise_order": 1, "target_sets": 3, "target_reps": 5,
        "target_weight": null, "target_duration_seconds": null,
        "rest_seconds": 180, "notes": null
      }]
    }]
  }]
}
```
The list is `[]`, never `null`. Catalog versions are immutable; choosing one
copies it and later starter updates never change a user program.

### Programs

#### `GET /api/v1/programs`

Response 200: `{ "programs": [Program] }`, where `Program` is:
```json
{
  "id": "<uuid>", "starter_program_id": "<uuid|null>",
  "starter_version": 2, "name": "My Strength Plan", "primary_goal": "strength",
  "roadmap": {}, "active": true, "revision": 1,
  "workouts": [{
    "id": "<uuid>", "kind": "exercises", "name": "Full Body A", "preferred_weekday": 1,
    "weekdays": [1, 5], "sequence_position": 1,
    "warmup_routine_id": "knee-kit", "cooldown_routine_id": null,
    "week_targets": [],
    "exercises": [{
      "id": "<uuid>", "catalog_id": "<uuid|null>",
      "source_starter_exercise_id": "<uuid|null>", "name": "Back Squat",
      "category": "legs", "modality": "strength", "exercise_order": 1,
      "target_sets": 3, "target_reps": 5, "target_weight": null,
      "target_duration_seconds": null, "rest_seconds": 180, "notes": null,
      "superset_group": null
    }]
  }, {
    "id": "<uuid>", "kind": "sport", "name": "Long ride", "preferred_weekday": 6,
    "weekdays": [6], "sequence_position": 2,
    "warmup_routine_id": null, "cooldown_routine_id": null,
    "sport": {
      "sport_id": "cycling", "sport_name": "Cycling",
      "target_duration_minutes": 90, "target_distance_meters": 40000, "notes": null,
      "intensity": "easy (omitted when unset)"
    },
    "week_targets": [
      { "week_start": "2026-12-07", "target_duration_minutes": 75, "recovery": false },
      { "week_start": "2026-12-28", "target_duration_minutes": 60, "recovery": true }
    ],
    "exercises": []
  }],
  "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```
Planned sport sessions (contract 1.2.0): every program unit carries `kind`,
`exercises` (the default when omitted on write) or `sport`. An `exercises`
unit has at least one exercise and no `sport`. A `sport` unit has a `sport`
target and no exercises: `sport_id` is a lowercase slug of at most 64
characters, `sport_name` is trimmed and 1–80 characters (`other` requires a
custom name), `target_duration_minutes` is 1–1,440, optional
`target_distance_meters` is 1–1,000,000 and allowed only for `cycling`,
`running`, `swimming`, and `other`, and optional `notes` is trimmed and at most
2,000 characters. Violations return `422 VALIDATION_ERROR` with
`details.field = "workouts"`. Starter programs, `from-starter`, and
`adopt-legacy` produce `exercises` units only.

One active program on fixed weekdays (contract 1.10.0, additive): every program
unit carries `weekdays`, the ISO weekdays (Monday=1) it sits on. The schedule
places each unit on each of its weekdays and nowhere else, every week; the
athlete's `available_days` never move a placed unit, and two units may share a
weekday. `weekdays` is **always an array** in every program and starter
response, so its presence tells a client that this contract is supported. It is
`[]` while the unit is **unplaced**.

- On write, `weekdays` holds 1–7 unique values from 1–7 (returned sorted). An
  omitted field or an empty list means unplaced, so a program can be sent back
  exactly as it was read. A program's units are all placed or all unplaced;
  anything else is `422 VALIDATION_ERROR` with `details.field = "workouts"`.
- A program saved without `weekdays` (a client older than 1.10.0, a starter
  copy) is unplaced. The server places it **once**, the first time a session
  would be created for it: walking forward from that operation's start date,
  it deals the units in `sequence_position` order onto the available days
  until every unit and every day has been used (a program with fewer units
  than days repeats units inside the week; one with more units than days puts
  several on one day). The result is stored and returned as `weekdays`.
  Placement does not change the program `revision`.
- `preferred_weekday` remains in responses and is the first weekday of a
  placed unit.
- Starting a program is `POST /api/v1/plan-transitions/apply`; see "Schedule
  and scheduled workouts". The released-client behaviors that change are
  listed there.

Chosen stretching routines on a program workout (contract 1.16.0, additive):
every `exercises` unit may carry `warmup_routine_id` and `cooldown_routine_id`,
the stretching routine the athlete chose to open and close that workout. The
rule is the one saved workouts follow (see "Templates"): the API stores the
slug (1–64 characters, lowercase letters, digits, and single hyphens) and does
not look it up, so it may name a routine the app bundles (`knee-kit`) or one of
the athlete's own (`my-…`, see "Stretch library"). `null` means the app picks
by body area.

- Every program and starter response carries **both keys on every unit**,
  `null` when unset. Their presence tells a client that this contract is
  supported; a server older than 1.16.0 returns units without them and ignores
  them on write.
- `POST /api/v1/programs` stores what each unit carries; an omitted key is
  `null`.
- `PUT /api/v1/programs/{id}`: for a unit the program already has (named by
  its `id`), a key that is **absent keeps the stored choice**, so a client
  older than 1.16.0 does not clear it. `null` or `""` clears it. A unit the
  request adds stores what it carries.
- A value that is not a slug, or any routine on a `sport` unit, is
  `422 VALIDATION_ERROR` with `details.field = "workouts"`. A unit saved as
  `sport` drops a choice it stored as an `exercises` unit.
- Starter units and units copied by `from-starter` and `adopt-legacy` have
  both `null`. A generated draft does not carry the keys.
- The choice lives on the unit, not on a dated session. A scheduled workout
  does not carry it; a client reads it through the session's
  `program_workout_id`. Saving a program that changes only these fields
  advances the program `revision` and changes no scheduled workout's sets,
  status, or revision.

Supersets and circuits (contract 1.25.0, additive): an exercise may carry
`superset_group`, a whole number from 1 to 20 or `null`. Exercises of one
workout that carry the same number are one group: the athlete does them in
alternation and rests after the round. The API stores and returns the number
and computes nothing from it; it does not tell a superset from a circuit.

- The same field is on a program exercise, a saved-workout exercise
  ("Templates"), every required set of a dated workout
  (`ScheduledWorkout.required_sets[]`, repeated on each set of the exercise),
  and an off-plan set log ("Logs").
- **Every read returns the key**, `null` when the exercise is not grouped. Its
  presence tells a client that this contract is supported; a server older than
  1.25.0 returns no key and ignores it on write.
- The members of a group must be **next to each other** in the workout's order
  and number **two to six**. Members that are apart, or a seventh member, are
  `422 VALIDATION_ERROR` (`details.field` is `workouts` for a program,
  `exercises` for a saved workout, `required_sets` for a dated workout), as is
  a number outside 1 to 20. A group of **one** is accepted and saved as `null`.
- The numbers are labels, not an order, and a number means nothing outside its
  own workout.
- `POST` and `PUT /api/v1/programs` and `/api/v1/templates` replace the whole
  exercise list, so an exercise sent **without the key is saved as not
  grouped**. A client older than 1.25.0 that saves a program or a saved
  workout therefore clears the groups in what it saves.
- A program's groups are copied to its dated workouts when they are laid out.
  A program edit that changes only groups re-lays the untouched dated workouts,
  as an edit to sets does; a workout the athlete has started keeps its logged
  sets and takes the edited groups.
- No rest field is added. Each exercise keeps its own `rest_seconds`.

Week-by-week sport targets (contract 1.24.0, additive): a `sport` unit may
carry `week_targets`, a planned duration for named weeks, so a session can grow
from week to week and a week can be marked as a recovery week. The unit keeps
its one base `sport.target_duration_minutes`; a week without an entry uses it.

```json
{ "week_start": "2026-12-28", "target_duration_minutes": 60, "recovery": true }
```

- `week_start` is the `YYYY-MM-DD` **Monday** of a Monday-to-Sunday week.
  `target_duration_minutes` is 1–1,440. `recovery` (default `false`) says the
  week is short on purpose; the API stores and returns it and computes nothing
  from it. A unit holds at most 104 entries, one per week. They are returned
  oldest week first, whatever order they were sent in.
- Every program and starter response carries `week_targets` on **every unit**,
  always an array, `[]` when the unit has none. Its presence tells a client
  that this contract is supported; a server older than 1.24.0 returns units
  without it and ignores it on write.
- `POST /api/v1/programs` stores the entries each unit carries; an omitted key
  is none.
- `PUT /api/v1/programs/{id}`: for a unit the program already has (named by
  its `id`), a key that is **absent or `null` keeps the stored entries**, so a
  client older than 1.24.0 does not erase them. `[]` clears them. A unit the
  request adds stores what it carries.
- An entry on an `exercises` unit, a `week_start` that is not a Monday, a
  repeated week, a duration out of range, or more than 104 entries is
  `422 VALIDATION_ERROR` with `details.field = "workouts"`. A unit saved as
  `exercises` drops the entries it stored as a `sport` unit.
- A scheduled sport session snapshots, as `sport.target_duration_minutes`, the
  entry for the week of its layout date, or the base target when that week has
  no entry. Every path that creates sessions follows this rule: the rolling
  fill, materialize, regenerate, plan transitions (preview and apply), and
  program saves. A session moved into another week keeps the target of the
  week it was laid out in.
- Saving the active program with changed entries re-snapshots that unit's
  planned, unstarted sessions dated today or later, each from its own week,
  under the program-save rules below. Completed, missed, and past sessions do
  not change. There is no route that edits one dated sport session: editing
  one week is a program save that changes that week's entry.
- Starter units, units copied by `from-starter` and `adopt-legacy`, and
  generated drafts have no entries.

The same contract adds optional `sport.intensity`, whose only value is
`"easy"`: the session is meant to stay easy. It is omitted when unset; `""` is
read as unset; any other value is `422 VALIDATION_ERROR` with
`details.field = "workouts"`. A scheduled sport session snapshots it as
`sport.intensity`. The API computes nothing from it and returns no flag when a
logged `perceived_effort` is high; a client may compare the two.

Program size limits: a program has at most 14 workouts, an `exercises` unit at
most 50 exercises, and `target_sets` is 1–20. `POST /api/v1/programs` and
`PUT /api/v1/programs/{id}` reject anything larger with `422 VALIDATION_ERROR`
and `details.field = "workouts"`. `roadmap` is limited to 16,384 bytes of
compact JSON; a larger one is `422 VALIDATION_ERROR` with
`details.field = "roadmap"`. `adopt-legacy` clamps a legacy template's
set count to 20.

#### `GET /api/v1/programs/{id}`

Response 200: one full `Program`. Foreign/missing ID → 404.

#### `POST /api/v1/programs`

Creates a custom owned program. Body is `name`, `primary_goal`, `operation_key`, optional
`roadmap`, optional `active`, and one or more `workouts` using the nested shape above but omitting
server IDs/source fields. Response 201: full `Program`.

`active` (contract 1.10.0) defaults to `true`, which makes the new program the
active one and deactivates the previous one, as before. `"active": false`
**saves the program without starting it**: the active program and every
scheduled workout are unchanged, and the program starts later through a plan
transition. Creating a program never creates scheduled workouts.

Since 1.10.0, creating an **active** program that replaces another (here and in
`from-starter`) also deletes the replaced program's planned, unstarted
scheduled workouts dated **after today**, so two programs never share the
future. The new program gets its sessions from the client's next
`plan-transitions/apply`, `schedule/regenerate`, or `schedule/materialize`
call; without one, the next schedule read fills it starting tomorrow.

#### `POST /api/v1/programs/from-starter`

```json
{
  "starter_program_id": "<uuid>", "starter_version": 2,
  "name": "optional override", "operation_key": "choose-starter-123"
}
```
`operation_key` must equal the `Idempotency-Key` header. Response 201: the
owned copied `Program`. A matching replay returns the exact originally stored
response. Creating the active copy atomically deactivates the user's previously
active program. Unknown ID/version → 404; key/payload mismatch → 409.

#### `PUT /api/v1/programs/{id}`

Full replacement body: `name`, `primary_goal`, `roadmap`, `active`, `workouts`,
`expected_revision`, and `operation_key`. Response 200: full authoritative `Program`.

Units keep their identity (contract 1.10.0). A unit whose `id` names a unit of
this program is updated in place; a unit without an `id`, or with an `id` this
program does not own, is inserted as new; a stored unit the body omits is
deleted. A client that sends no unit `id` therefore replaces every unit, as
before.

Saving the **active** program updates its scheduled workouts in the same
transaction, for sessions that are `planned`, not started, and dated **today
or later** in the training-profile timezone:

| Unit in the saved body | Its future sessions |
| --- | --- |
| Removed | Deleted |
| `weekdays` changed | Deleted and laid out again on the new weekdays |
| Name, kind, sport target, `week_targets`, exercises, or `sequence_position` changed | Kept on their dates; name and targets re-snapshotted (a sport session's duration from the entry for its own week), `revision` + 1 |
| New | Laid out on its weekdays |
| Unchanged | Untouched, so a session moved with `/move` keeps its date |

These changes apply to planned, unstarted sessions dated **today or later**
(since 1.12.1; before that, after today), so a workout added to today's
weekday is on today. Sessions that are finished, missed, or dated before
today never change, and a unit with a started session today does not get a
second one.

A session the athlete has **started and not finished** takes a change to its
unit's name, order, or exercises too (since 1.13.1): every required set with a
performed set, done or not, stays as it is and keeps its `id` and `set_index`;
every other required set is replaced by the edited workout's sets. A kept set
moves to its exercise's `exercise_order` in the edited workout, matched by
`exercise_name`; a kept set whose exercise the edit removed is placed after
the edited exercises. The session's `revision` increases, so a client holding
the earlier revision gets `REVISION_CONFLICT` on its next write and should
read the session again. A started session is not moved or removed when its
unit's weekdays change or the unit is removed. If the saved active program has no `weekdays` (an older client),
the server places it at once from tomorrow, so the week is never left empty; a
following `schedule/regenerate` yields the same schedule. A body with
`active: true` for a program that was not active starts it from tomorrow: the
planned, unstarted sessions of the other programs dated after today are
removed and the program is laid out from tomorrow through 56 days after today
in the same transaction. `active: false` for the active program removes its
own planned, unstarted sessions dated after today. Saving an inactive program
changes no scheduled workout. A plan transition remains the way to start a
program with a preview.

A client older than 1.10.0 that echoes unit `id` values but sends no
`weekdays` keeps the weekdays already stored for those units; if such a save
also adds a unit, the whole week is placed again across the available days.

#### `DELETE /api/v1/programs/{id}` (contract 1.10.0)

Removes a saved program and its planned, unstarted scheduled workouts dated
today or later. Response 204. The active program cannot be removed:
`409 CONFLICT` with the program in `resource`. Finished, in-progress, missed, and past workouts stay in history with their
snapshots and a null `program_id`;
a training block that named the program keeps its history with a null
`program_id`. Foreign/missing ID → 404, including a repeated delete.

#### `GET /api/v1/programs/{id}/recap` (contract 1.20.0)

Sums up one program the athlete owns, active or not: weeks on target, workouts
done, and how its main lifts moved. Additive in contract 1.20.0. Read-only: no
idempotency key, no revision, nothing is written, and one database round trip.
The recap is computed from the program's scheduled workouts on every read and
is never stored, so it reflects a past workout logged later.

Response 200:
```json
{
  "program_id": "<uuid>", "name": "Push Pull Legs", "active": false,
  "first_date": "2026-09-07", "last_date": "2026-10-30",
  "weeks": { "total": 8, "on_target": 6 },
  "workouts_done": 21,
  "lifts": [{
    "name": "Back Squat", "days": 8,
    "first": { "weight": 185, "reps": 5, "date": "2026-09-07" },
    "last":  { "weight": 205, "reps": 5, "date": "2026-10-26" }
  }]
}
```

- A program has no stored start or end. `first_date` and `last_date` are the
  dates of its first and last scheduled workout dated today or earlier; both
  are `null` when it has none, and every count is then 0. "Today" is judged in
  the training profile's timezone, or UTC without one. A program ends when the
  athlete starts another (`plan-transitions/apply`); `active: false` with a
  `last_date` is a finished program, and an active program's recap covers it
  so far.
- `weeks.total` counts each Monday-to-Sunday week from `first_date` to
  `last_date` in which the program had at least one scheduled workout, except
  a week off (contract 1.17.0) that is not on target and a week that is not
  over yet and is not on target. A week off that reached the target counts.
  The number of weeks off is never returned.
- A week is on target when the athlete's `participated` days in it (as in
  `GET /participation`, counted only from the program's first scheduled date to
  its last) are at least the week's target. The target is the number of
  distinct weekdays in the program's `workouts[].weekdays`, and never more than
  the number of dates the program had a scheduled workout in that week, so the
  week a program starts or ends in is held only to the days it had. A program
  whose units have no weekdays uses that number of dates.
- `workouts_done` counts the program's scheduled workouts with status
  `completed` or `incomplete`, sport sessions included. Missed, skipped, and
  planned workouts are not counted and no total of them is returned.
- `lifts` holds at most five lifts, `[]` when there are none. A lift is an
  exercise name (case and outer spaces ignored) with at least one completed
  set with a weight above 0 and positive reps, logged in a workout session of
  this program that is not discarded. Off-plan sets are not included.
  Estimates are never returned. `first` and `last` are the heaviest such set
  (equal weight: more reps) on the first and on the last day the lift was
  done; they are equal when `days` is 1. Lifts are ordered by `days`
  descending, then by name. `last.weight` may be below `first.weight`.

A malformed id is `400 BAD_REQUEST`. A missing, foreign, or deleted program is
`404 NOT_FOUND`; a deleted program has no recap because its workouts no longer
name it. A server older than 1.20.0 does not have this route and answers 404
without the JSON error envelope; clients treat that as "not available yet".

#### `POST /api/v1/programs/adopt-legacy`

```json
{ "operation_key": "adopt-legacy-123", "expected_revision": 0 }
```
Idempotently copies only owned, non-rest weekly template assignments to one
program and the next Monday-through-Sunday week strictly after the athlete's
current local date. Assignment order follows ISO weekday; repeated template
assignments remain distinct workouts. Strength targets and duration-based
cardio targets are preserved as detached snapshots. It never deletes or updates
legacy rows. No adoptable assignment returns 404. Response 200 is
`{"program":Program,"schedule":[ScheduledWorkout],"adopted":true}`. Repeating
that same operation key returns that exact response. A later adoption request
with a new operation key returns the same authoritative resources with
`adopted:false` and creates no duplicate program or schedule. Fresh operation
keys reload the current owned program and schedule for the original adoption
week, including regenerated replacements; renamed or deactivated programs and
corrected workouts therefore reflect their current revisions. Each operation's
subsequent same-key retries still return its own exact committed response,
including when those resources have changed again.

### Program generation

GymPulse builds one unsaved program draft from the athlete's answers (the saved
or proposed training profile plus the optional steers below). Generation is
read-only with respect to programs, schedules, and the profile; the draft
exists only in the response. The athlete reviews it in the app and saves it,
unchanged, through `POST /api/v1/programs`.

Two providers serve the same route. The default, `rules`, is a deterministic
engine inside the API: no provider call, no daily limit, nothing about the
athlete leaves the process, and equal answers give an identical draft. The
`model` provider (`PROGRAM_GENERATION_PROVIDER=model` with `ANTHROPIC_API_KEY`)
sends the answers to the configured Claude model, keeps a per-athlete daily
count, and honours the free-text `request`. `provider` in both answers says
which served; `enabled` is `false` only when `model` is configured without a
key and the app hides its entry points then.

#### `GET /api/v1/program-generation`

Response 200:
```json
{ "enabled": true, "provider": "rules", "limit": 5, "remaining_today": 5, "resets_at": null }
```
With `provider: "rules"` the limit never applies: `remaining_today` equals
`limit` and `resets_at` is `null`. With `provider: "model"`, `remaining_today`
counts succeeded and in-progress drafts in the athlete's current local day
(saved training-profile timezone) against `limit` and `resets_at` is the next
local midnight; without a training profile `remaining_today` equals `limit`
and `resets_at` is `null`.

#### `POST /api/v1/program-generation`

Optional body:
```json
{
  "request": "no deadlifts",
  "secondary_goals": ["conditioning"],
  "avoid": ["hinge", "vertical_push"],
  "focus": "upper",
  "variant": 1,
  "proposed_profile": {
    "primary_goal": "strength", "available_days": [1, 3, 5],
    "usual_activity": "moderate", "experience": "intermediate",
    "equipment": ["barbell"], "session_duration_minutes": 60,
    "timezone": "America/New_York", "preferences": {}
  }
}
```
`request` is one optional steer, trimmed, 1..200 characters; a blank or longer
value returns `422 VALIDATION_ERROR` with `details.field = "request"`.
`secondary_goals` is optional: up to two valid training goals other than the
primary (duplicates collapse; the primary itself, an unknown goal, or a third
goal returns `422 VALIDATION_ERROR` with `details.field = "secondary_goals"`).
The primary goal sets the draft's structure; a secondary goal steers at most
about a third of it. `avoid` (optional, at most 6 distinct catalog movement
patterns: `squat`, `hinge`, `lunge`, `horizontal_push`, `vertical_push`,
`horizontal_pull`, `vertical_pull`, `carry`, `core`, `explosive`, `locomotion`,
`isolation`) keeps those patterns out of the draft; `focus` (optional: `upper`,
`lower`, or `core`) gives that area about two thirds of the lifting slots;
`variant` (optional integer 0..1000) rotates the exercise chosen within each
pattern so "try another" yields a different, equally valid draft. Unknown values
return `422 VALIDATION_ERROR` naming `avoid`, `focus`, or `variant`. The `rules`
provider ignores `request`; the `model` provider ignores `avoid`, `focus`, and
`variant`. `proposed_profile` is optional and uses the plan-transition preview shape; when
present it replaces the saved profile for this request only (onboarding builds a
draft before the profile is saved), is validated like `PUT /training-profile`,
and is never stored. The body may be omitted or `{}`. The route takes no
`Idempotency-Key` (the `rules` provider is deterministic by construction; the
`model` provider is not). It is rate limited to 5 requests per minute per
athlete (`429 RATE_LIMITED`).

Response 200:
```json
{
  "draft": {
    "name": "Three-day upper lower", "primary_goal": "hypertrophy",
    "roadmap": { "origin": "generated", "model": "gympulse-rules-v1", "request": null },
    "workouts": [{
      "kind": "exercises", "name": "Upper A", "preferred_weekday": 1, "sequence_position": 1,
      "exercises": [{
        "catalog_id": "<uuid>", "name": "Barbell Bench Press", "category": "push",
        "modality": "strength", "exercise_order": 1, "target_sets": 4, "target_reps": 8,
        "target_weight": null, "target_duration_seconds": null, "rest_seconds": 120, "notes": null
      }]
    }]
  },
  "rationale": "string, at most 500 characters",
  "request": "no deadlifts|null",
  "secondary_goals": ["conditioning"],
  "provider": "rules",
  "avoid": ["hinge", "vertical_push"],
  "focus": "upper",
  "remaining_today": 5,
  "resets_at": "<RFC3339>"
}
```
`draft` is the `POST /api/v1/programs` body without `operation_key` and
without server ids. Every draft the API returns satisfies: 1 to
`min(available_days, 6)` workouts, each `kind: exercises` with 3 to 8
exercises; every `catalog_id` resolves to an exercise-catalog entry and is
unique within its workout, with `name`, `category`, and `modality` copied from
the catalog; strength exercises carry `target_reps` (1..50) and a null
duration, cardio exercises carry `target_duration_seconds` (30..3600) and null
reps; `target_sets` 1..10; `rest_seconds` 0..600; `target_weight` always null;
`primary_goal` equals the profile's; `name` 1..80 characters; `preferred_weekday`
is assigned from the profile's sorted available days. A generated answer that
cannot be repaired into that shape is never returned. With the `rules`
provider every exercise carries `notes`: for strength work the rep range and
effort in athlete words ("8 to 12 reps, leave 1 to 2 in reserve."), for cardio
the intensity ("Easy pace, you can talk."); `target_reps` is the lower bound of
the range. Strength, hypertrophy, and power drafts with two or more days
alternate heavier and moderate days; full-body days alternate two fixed sets
(A and B); the rationale ends with one progression sentence.

Errors:

- `422 VALIDATION_ERROR` with `details.field = "training_profile"` when no
  profile is saved and none is proposed, or `details.field =
  "proposed_profile.<field>"` when the proposed profile is invalid; no provider
  call is made. With `details.field = "avoid"` and the message "Those limits
  leave too little to build a workout from; drop one and try again." when the
  `rules` provider cannot fill three exercises for some workout.
- `429 GENERATION_LIMIT_REACHED` (`model` provider only) when the athlete
  already received `limit` drafts in the current local day:
  ```json
  { "error": "daily program generation limit reached", "code": "GENERATION_LIMIT_REACHED",
    "details": { "limit": 5, "resets_at": "<RFC3339>" } }
  ```
  No provider call is made.
- `503 GENERATION_UNAVAILABLE` with `details.reason` `"disabled"` (`model`
  provider configured without a key) or `"unavailable"` (provider error,
  timeout after 45 seconds, refusal, or a draft that failed validation):
  ```json
  { "error": "program generation is unavailable", "code": "GENERATION_UNAVAILABLE",
    "details": { "reason": "unavailable" } }
  ```
  The attempt does not count toward the daily limit and nothing is stored.

With the `rules` provider nothing leaves the API. With the `model` provider
only the training-profile fields (`primary_goal`, `available_days`,
`usual_activity`, `experience`, `equipment`, `session_duration_minutes`),
`secondary_goals`, the exercise catalog, and `request` are sent. The athlete's
identity, timezone, history, body metrics, nutrition, and health data never
leave the API either way.

### Schedule and scheduled workouts

#### `GET /api/v1/schedule?from=YYYY-MM-DD&to=YYYY-MM-DD`

Both bounds are required and inclusive and follow the shared 366-date maximum.
Response 200:
```json
{ "scheduled_workouts": [ScheduledWorkout] }
```
`ScheduledWorkout` is:
```json
{
  "id": "<uuid>", "kind": "exercises|sport", "program_id": "<uuid|null>",
  "program_workout_id": "<uuid|null>", "date": "2026-07-20",
  "name": "Full Body A", "sequence_position": 1,
  "sport": {
    "sport_id": "cycling", "sport_name": "Cycling",
    "target_duration_minutes": 90, "target_distance_meters": 40000, "notes": null,
    "intensity": "easy (omitted when unset)",
    "sport_activity_id": "<uuid> (present once completed)",
    "performed_date": "2026-07-20 (present once completed)"
  },
  "status": "planned|in_progress|completed|incomplete|missed",
  "finalized_at": "<RFC3339|null>",
  "resolution": "skipped|recovered (omitted when unresolved)",
  "resolved_at": "<RFC3339> (omitted when unresolved)", "revision": 3,
  "required_sets": [{
    "id": "<uuid>", "program_exercise_id": "<uuid|null>",
    "catalog_id": "<uuid|null>", "exercise_name": "Back Squat",
    "exercise_category": "legs", "exercise_modality": "strength",
    "exercise_order": 1, "set_index": 1, "target_reps": 5,
    "target_weight": null, "target_duration_seconds": null,
    "rest_seconds": 180, "notes": null, "superset_group": null, "checked": false,
    "performed_set_id": null, "actual_reps": null,
    "actual_weight": null, "actual_duration_seconds": null
  }],
  "extra_sets": [PerformedSet],
  "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```
Exercise name/category/modality and targets are immutable snapshots. Nullable
program/catalog IDs are provenance only and deletion never erases history.
`sport` is present only when `kind` is `sport` (contract 1.2.0). A scheduled
sport session snapshots its sport target at generation (its
`target_duration_minutes` is the unit's entry for that week when it has one,
and `intensity` is copied when set; contract 1.24.0, see "Programs"), has empty
`required_sets`, and only ever holds `planned`, `completed`, or `missed`. It
becomes `completed` when a sport activity is recorded against it (see "Sport
activities"), and `sport.sport_activity_id` and `sport.performed_date` then
name that activity and its date. Materialize, regenerate, plan transitions,
skip, and unskip treat sport sessions exactly like workouts. `complete`, set
check, target edit, extra set, and a `PATCH` carrying non-empty
`required_sets` answer `422 VALIDATION_ERROR` with `details.field = "kind"` on
a sport session; a `PATCH` with only `name` is accepted. `schedule/recover`
selects exercise workouts only, and health exports never apply to sport
sessions.
`resolution` records how the athlete resolved a missed workout: `skipped`
(undoable) or `recovered` (a copy was planned through recover). It is
meaningful only when `status` is `missed`; clients treat a missed workout as
unresolved when the field is absent. It never changes `status`, participation,
streaks, records, volume, or history. If a correction changes the outcome to
`completed` or `incomplete`, `resolution` and `resolved_at` are cleared.

Rolling schedule (contract 1.10.0): for an athlete with an active program and a
training profile, a `GET /api/v1/schedule` whose range reaches today or later
first makes sure that program has scheduled workouts from today through
**56 days ahead**, with no request from the client. The fill is idempotent and
safe under concurrent reads: the database allows one session per program unit
per layout date. It never creates a session dated before today, and never
creates again a session the athlete moved, skipped, or deleted. If the athlete
was away longer than the filled range, the dates that passed unfilled stay
empty; they are not reported as `missed`. A date may hold more than one
scheduled workout.

#### `POST /api/v1/schedule/materialize`

```json
{
  "program_id": "<uuid>", "from": "2026-07-20", "to": "2026-07-26",
  "operation_key": "materialize-week-123", "expected_revision": 4
}
```
Response 201: `{ "scheduled_workouts": [ScheduledWorkout] }`. A matching replay
returns the exact stored result and cannot advance the program sequence twice.
Since contract 1.10.0 the sessions come from the program's `weekdays` (an
unplaced program is placed first, from `from`), and a date that already holds
the unit's session is returned as stored rather than duplicated. Clients on
1.10.0 do not need this route: starting a program fills its schedule.

#### `POST /api/v1/schedule/regenerate`

Preview body:
```json
{
  "program_id": "<uuid>", "from": "2026-07-27", "to": "2026-08-09",
  "apply": false, "operation_key": "regen-preview-123", "expected_revision": 4
}
```
Response 200:
```json
{
  "preview_token": "opaque", "retained_from": "2026-07-27",
  "retained_to": "2026-07-29", "replaced_from": "2026-07-30",
  "replaced_to": "2026-08-09", "scheduled_workouts": [ScheduledWorkout]
}
```
Apply repeats the body with `apply:true` and `preview_token`. It atomically
replaces only unstarted future work. Any active session → 409
`ACTIVE_SESSION_CONFLICT` with the authoritative session in `resource`.
A matching apply replay returns the exact originally stored response.
Since contract 1.10.0 the sessions come from the program's `weekdays` (an
unplaced program is placed first, from `from`). Clients on 1.10.0 do not need
this route: saving the active program updates its schedule. Regenerate deletes
by date, so a session moved into the range with `/move` from a slot outside
it is removed and not laid out again; do not combine the two.

#### `POST /api/v1/plan-transitions/preview`

Previews the start of a program, optionally together with a
primary-goal/profile change. It is read-only and authenticated. Preview then
apply is the **one way a program starts** (contract 1.10.0).
```json
{
  "proposed_profile": {
    "primary_goal": "strength", "available_days": [1, 3, 5],
    "usual_activity": "moderate", "experience": "intermediate",
    "equipment": ["barbell"], "session_duration_minutes": 60,
    "timezone": "America/New_York", "preferences": {}
  },
  "program_id": "<owned-program-uuid|null>",
  "starter_program_id": "<starter-uuid|null>", "starter_version": 2,
  "from": "2026-07-20", "to": "2026-08-02"
}
```
Since contract 1.10.0, `proposed_profile` and `to` are optional:

- Without `proposed_profile` the stored training profile is used and is not
  changed. With neither a proposed nor a stored profile the request is
  `422 VALIDATION_ERROR` with `details.field = "available_days"`.
- `to` only bounds the returned `scheduled_workouts`; it defaults to `from` +
  27 days. It never limits what apply replaces.

The target is the named `program_id`; else the named starter; else **the
athlete's active program**; else the highest-ranked goal-matching starter. A
profile change that names no program therefore keeps the program the athlete
follows.

Response 200 contains `preview_token`, `proposed_profile` (null when none was
sent), the full `target_program` with its `weekdays`, nullable
`recommended_starter_program` (a suggestion; never applied unless named),
nullable `first_affected_date`, `scheduled_workouts`, and since 1.10.0:

```json
{
  "start_date": "2026-07-20",
  "replaces_program": { "id": "<uuid>", "name": "Three-day Strength" },
  "off_availability": [
    { "program_workout_id": "<uuid|null>", "name": "Pull", "weekdays": [6] }
  ]
}
```

`start_date` is the later of `from` and today in the profile timezone: no
session is ever created in the past. `replaces_program` is the active program
this start would replace, or null when there is none or the target is already
active. `off_availability` is **always an array**: the target's units that sit
on weekdays outside the profile's `available_days`, each with only those
weekdays. `first_affected_date` is null when the target is already the active,
placed program, because nothing would change. `scheduled_workouts` follow the
target's `weekdays`; a target without them is placed across the profile's
`available_days` from `start_date` for the preview.

#### `POST /api/v1/plan-transitions/apply`

Repeats the exact preview request and adds `preview_token`, `operation_key`, and
`expected_profile_revision`; the operation key must match `Idempotency-Key`.
`expected_profile_revision` is used only when `proposed_profile` is sent.
The server verifies the opaque preview, then in one transaction:

1. saves the profile, when one is proposed;
2. if the target is already the active program and already has `weekdays`:
   changes **no** program and **no** scheduled workout;
3. otherwise stores the target's placement if it had none, makes it the only
   active program, deletes every planned, unstarted scheduled workout dated on
   or after `start_date` (whatever `to` says, so two programs never share the
   future), and fills the target's sessions from `start_date` through at
   least 56 days after today.

Scheduled workouts that are in progress, finished, or missed are never
changed, and an active workout session does not block a start. A stale preview
or profile revision returns 409; the preview goes stale when the athlete's
local date changes or the target program is saved. `scheduled_workouts` in the
response are the target's stored sessions between `start_date` and `to`.

A retry with the same `operation_key` and body is answered from the stored
record **before** the preview is checked, so a retry after a lost response
never reports a stale preview. The replay returns the program that start made
active as `target_program`, its stored sessions as `scheduled_workouts`,
`off_availability: []`, and null `recommended_starter_program` and
`replaces_program`. The same key with a different body is
`409 IDEMPOTENCY_CONFLICT`.

Behavior that changes for a client older than contract 1.10.0, by design:

- A profile change with no `program_id` or `starter_program_id` keeps an
  active program instead of replacing it with a starter.
- Once a program is placed, its weeks no longer rotate: each unit stays on its
  weekdays.

#### `POST /api/v1/scheduled-workouts/{id}/move` (contract 1.10.0)

```json
{ "date": "2026-07-25", "expected_revision": 3, "operation_key": "move-123" }
```
Moves one scheduled workout or sport session to another date. `operation_key`
must equal `Idempotency-Key`. Only that session's `date` and `revision` change;
the program's `weekdays` do not, its original date is not refilled, and the
target date may already hold another session. Response 200 is the full
`ScheduledWorkout`; a matching replay returns the exact stored response.

- The session must be `planned`, not started, and dated today or later.
  Otherwise: `409 CONFLICT` with the current session in `resource`.
- A stale `expected_revision` → `409 REVISION_CONFLICT` with the current
  session in `resource`.
- `date` must be from today through 56 days ahead in the profile timezone:
  otherwise `422 VALIDATION_ERROR` with `details.field = "date"`.
- Foreign/missing ID → 404.

#### `POST /api/v1/schedule/recover`

```json
{ "date": "2026-07-21", "operation_key": "recover-123" }
```
The workout copy and its idempotency record are committed atomically. A matching
replay returns the exact originally stored recovered workout.
Explicitly creates a new planned occurrence on the requested date from the
earliest unresolved missed workout (no `resolution`), ordered by
`sequence_position` then `date`, on or before the requested date. In the same
transaction the source is marked `resolution: "recovered"` and its revision
increments, so it is never selected again. The missed historical occurrence is
not moved and its outcome is not rewritten. Response 201 is the new
`ScheduledWorkout`; no unresolved missed workout returns 404.

#### `PATCH /api/v1/scheduled-workouts/{id}`

Body contains optional `name` and full `required_sets`, plus `operation_key` and
`expected_revision`. Response 200: full `ScheduledWorkout`. The edit affects
only this date snapshot. Historical or finalized workouts are immutable and
return 409. This API does not expose a scheduled-workout delete route.

Since contract 1.25.0 each set may carry `superset_group` (see "Programs",
"Supersets and circuits"). Every set of one `exercise_order` must carry the
same value, and the group rules apply to the exercises in `exercise_order`;
a violation is 422 with `details.field: "required_sets"`. A set sent without
the key is saved as not grouped.

#### `PUT /api/v1/scheduled-workouts/{id}/sets/{set_id}`

```json
{
  "operation_key": "check-set-123", "expected_revision": 3,
  "actual_reps": 5, "actual_weight": 185,
  "duration_seconds": null, "completed": true
}
```
Response 200: authoritative `ScheduledWorkout`. Before finalization zero checked
sets is `planned`, some is `in_progress`; extra sets never alter this count.
The returned required set restores its nullable `actual_reps`, `actual_weight`,
and `actual_duration_seconds` from the performed set. Required-set changes,
their lazy workout-session creation, status, revision, and exact replay record
commit together. A finalized workout accepts dated-record corrections and
re-derives only its scheduled outcome; its day participation remains immutable.

#### `PATCH /api/v1/scheduled-workouts/{id}/sets/{set_id}/target`

```json
{
  "target_reps": 3, "target_weight": 200,
  "target_duration_seconds": null, "rest_seconds": 180, "notes": null,
  "operation_key": "target-edit-123", "expected_revision": 4
}
```
Updates one dated scheduled-set target without replacing set identity or
changing the program/template. Response 200 is the authoritative workout.
Revision conflicts return 409. Finalized workouts accept target corrections;
the finalized outcome and participation do not change.

#### `POST /api/v1/scheduled-workouts/{id}/extra-sets`

```json
{
  "operation_key": "extra-set-123", "expected_revision": 4,
  "exercise_id": "<uuid|null>", "exercise_name": "Push-Up",
  "exercise_category": "push", "exercise_modality": "strength",
  "set_index": 1, "actual_reps": 20, "actual_weight": null,
  "duration_seconds": null, "completed": true
}
```
Response 201: authoritative `ScheduledWorkout`; the returned set always has
`is_extra:true` and `scheduled_set_id:null`. The set, session/live status,
workout revision, and exact replay record commit together. Finalized workouts
reject extra sets with 409. `exercise_id` may reference an owned legacy
exercise. For migration compatibility, a recognized global catalog UUID in
that field is accepted but detached to `null`; immutable exercise snapshots
remain authoritative, and new clients send `null` for catalog-derived sets.

#### `POST /api/v1/scheduled-workouts/{id}/exercises/{exercise_order}/swap` (contract 1.14.0)

```json
{
  "operation_key": "swap-123", "expected_revision": 4,
  "exercise_name": "Push-Up", "exercise_category": "push"
}
```
Replaces one exercise of this dated workout with another, for this date only.
`exercise_order` is the position the workout's `required_sets` carry. A set
that was ticked and then unticked has no performed result (`checked` false)
and counts as open here and for skip. Only
sets without a performed result change: they keep their `id`, reps, duration,
rest, and notes, take the new name and category, lose `program_exercise_id`,
and lose `target_weight`. When some sets of the exercise were already
performed, those stay as they are and the open sets become a new exercise
directly after them, numbered from `set_index` 1; later exercises move one
position down. The program, the saved workout, and other dates do not change.
The swapped sets keep their `superset_group` (contract 1.25.0), so the
replacement takes the same place in a superset.
Response 200: authoritative `ScheduledWorkout`, revision increased by one.

Errors: 400 for a non-positive `exercise_order`; 404 when the workout is not
owned or has no exercise at that position; 409 `REVISION_CONFLICT` for a stale
revision and 409 for a finished workout; 422 `VALIDATION_ERROR` when a field
is missing, when every set of the exercise is already performed
(`details.field: "exercise_order"`), or for a sport session
(`details.field: "kind"`).

#### `POST /api/v1/scheduled-workouts/{id}/exercises/{exercise_order}/skip` (contract 1.14.0)

```json
{ "operation_key": "skip-exercise-123", "expected_revision": 4 }
```
Removes the sets of one exercise that have no performed result, for this date
only. Performed sets stay. When the exercise had no performed set, later
exercises move one position up. A workout keeps at least one set: skipping the
only remaining work answers 422 (`details.field: "exercise_order"`); skip the
workout instead. Response 200: authoritative `ScheduledWorkout`. The other
errors match the swap route.

Since contract 1.25.0, when a skip leaves a superset with sets of only one
exercise, those sets are returned with `superset_group: null`: an exercise
left alone is an ordinary exercise. A skipped member that keeps performed
sets still counts as a member. Removing a set never changes a group.

A server older than 1.14.0 has neither route and answers 404 without the JSON
error envelope; clients treat that as "not available yet".

#### `POST /api/v1/scheduled-workouts/{id}/exercises/{exercise_order}/remove-set` (contract 1.21.0)

```json
{ "operation_key": "remove-set-123", "expected_revision": 4 }
```
Removes the last set of one exercise, for this date only. Additive in contract
1.21.0. The set must have no performed result: when the exercise's last set is
already logged the answer is 422 (`details.field: "exercise_order"`). An
exercise keeps at least one set: removing its only set answers 422
(`details.field: "exercise_order"`); skip the exercise instead. The other sets
keep their numbers and no exercise changes position. Response 200:
authoritative `ScheduledWorkout`. The other errors match the swap route (404
unknown workout or exercise, 409 stale revision or finished workout with the
current workout, 422 sport session).

A server older than 1.21.0 does not have this route and answers 404 without
the JSON error envelope; clients treat that as "not available yet".

#### `POST /api/v1/scheduled-workouts/{id}/skip`

```json
{ "operation_key": "skip-<id>-<revision>", "expected_revision": 3 }
```
Marks the athlete's own missed workout `resolution: "skipped"`. Response 200:
full `ScheduledWorkout` with the revision incremented. Skipping an already
skipped workout returns 200 unchanged. A workout whose outcome is not `missed`,
or that is `recovered`, returns `409 RESOLUTION_CONFLICT` with the
authoritative workout as `resource`. Another athlete's workout returns 404.

#### `POST /api/v1/scheduled-workouts/{id}/unskip`

Same body. Clears a skip so the workout is unresolved again. Response 200: full
`ScheduledWorkout` without `resolution`, revision incremented. Any workout that
is not skipped and not recovered returns 200 unchanged; a `recovered` workout
returns `409 RESOLUTION_CONFLICT`. For both skip and unskip, `expected_revision`
is checked first, so a stale revision returns `REVISION_CONFLICT` even when the
operation would be a no-op. A source stays `recovered` even if its planned copy
is later removed by regenerate or a plan transition; the sequence moves on.

#### `DELETE /api/v1/scheduled-workouts/{id}`

No body. Permanently removes the athlete's own past or finalized scheduled
workout. Response 204. In one transaction it deletes the workout, its required
sets, every workout session linked to it (with their performed sets), and its
Apple Health export record, then recomputes that date's participation from
what remains: the day keeps a scheduled opportunity only if another scheduled
workout is on it, and counts as participated only if another completed or
incomplete scheduled workout, a completed workout session, or a sport activity
other than a sauna or an unlinked Apple Health import (see "Sport activities") remains. A day left with neither is removed, so stats and the day streak no
longer count the deleted workout. A linked sport activity stays in history,
unlinked. The workout already written to Apple Health stays on the device.

Today's or a future workout that is not finalized returns `409 CONFLICT` with
the authoritative workout as `resource`; the plan edits, skips, or regenerates
those instead. A workout with an active linked session returns
`409 ACTIVE_SESSION_CONFLICT`. A missing or another athlete's workout returns
404, so a repeated delete is also 404.

#### `POST /api/v1/scheduled-workouts/{id}/complete`

```json
{ "operation_key": "complete-workout-123", "expected_revision": 5 }
```
Response 200: finalized `ScheduledWorkout`. All required sets → `completed`,
some → `incomplete`, none → `missed`. Clients cannot submit a status directly.
The workout outcome, any active linked session, day participation, and exact
replay response commit in one transaction, so replicas and retries cannot
observe a partial completion.

### Workout sessions

#### `GET /api/v1/workout-sessions?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response 200: `{ "workout_sessions": [WorkoutSession] }`. Multiple UUIDs may
share a date. `WorkoutSession` is:
```json
{
  "id": "<uuid>", "scheduled_workout_id": "<uuid|null>",
  "date": "2026-07-20", "name": "Evening accessories",
  "status": "draft|active|completed|discarded", "notes": null,
  "started_at": "<RFC3339|null>", "completed_at": "<RFC3339|null>",
  "revision": 2,
  "sets": [{
    "id": "<uuid>", "scheduled_set_id": "<uuid|null>",
    "exercise_id": "<uuid|null>", "is_extra": true,
    "exercise_name": "Push-Up", "exercise_category": "push",
    "exercise_modality": "strength", "set_index": 1,
    "target_reps": null, "target_weight": null, "actual_reps": 20,
    "actual_weight": null, "duration_seconds": null, "completed": true,
    "operation_key": "extra-set-123", "revision": 1
  }],
  "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

#### `POST /api/v1/workout-sessions`

```json
{
  "scheduled_workout_id": "<uuid|null>", "date": "2026-07-20",
  "name": "Off-plan workout", "notes": null,
  "operation_key": "session-123", "expected_revision": 0
}
```
Response 201: full `WorkoutSession`. Null `scheduled_workout_id` is off-plan and
never rewrites the plan. A foreign scheduled workout ID → 404. Session creation
and its exact replay response commit together.

#### `GET /api/v1/workout-sessions/{id}`

Response 200: full `WorkoutSession`.

#### `PATCH /api/v1/workout-sessions/{id}`

Optional `name`, `notes`, and `status`, plus required `operation_key` and
`expected_revision`. Response 200: full authoritative session. Only a
current-day unfinalized draft may become `discarded`; a past session linked to
a scheduled workout is removed by deleting that workout.
When the session becomes completed, the session revision, participation, and
exact replay response commit in one transaction.

### Participation

#### `GET /api/v1/participation?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response 200:
```json
{
  "participation": [{
    "id": "<uuid>", "date": "2026-07-20",
    "scheduled_opportunity": true, "participated": true,
    "finalized_at": "<RFC3339>", "timezone": "America/New_York",
    "local_date": "2026-07-20", "revision": 1
  }]
}
```
Participation is server-derived and has no public write route. Any performed set
on a scheduled day yields `participated:true`, even when the planned workout is
missed. Zero performed sets yields false. Rest/unscheduled dates are neutral and
omitted. Finalized timezone/date basis is immutable. A scheduled day left untouched
in a week off (contract 1.17.0) is also neutral and omitted.

Completing an off-plan workout preserves participation for that local date but
does not rewrite a missed scheduled outcome. Stats, record, history, and volume
queries union legacy day logs with UUID workout sessions; an off-plan session is
counted as its own performed workout while weekly participation remains date-based.

A workout logged in GymPulse counts its date whether or not it was finished
(spec 006 Amendment A1). When the range is read, a date is `participated:true`
if its stored outcome says so, or if it holds a legacy day log other than rest,
or a workout session that was not discarded and is completed or has a set
marked done. Such a date is returned even when nothing stored an outcome for
it: `scheduled_opportunity` is false, `id` is stable for the user and date,
`revision` is 1, and `timezone` is the profile's. A stored
`scheduled_opportunity` is never changed by this. Removing the log or the last
done set removes the credit on the next read. The program recap's weeks on
target count the same dates. The response shape is unchanged.

### Weeks off (contract 1.17.0)

A week off is one Monday-to-Sunday week the athlete chose not to train. It is
named by its Monday, `week_start`. Additive in contract 1.17.0; older clients
never call these routes.

What a week off changes on the server:

- A scheduled workout in that week that is left untouched is still finalized
  as `status: "missed"`, but with `resolution: "skipped"` and `resolved_at`
  set, so it never waits for a choice. `POST /scheduled-workouts/{id}/unskip`
  works on it as on any skipped workout.
- That finalization writes no participation row, so the day is neutral in
  `GET /participation`, like a rest day.
- A workout the athlete does perform in the week is finalized and counted
  exactly as in any other week.
- Planned workouts stay `planned` until their date passes. Nothing is deleted
  or moved, and the schedule keeps filling.

`GET /api/v1/stats` is unchanged: `streak_weeks` and `streak_days` do not know
about weeks off. Clients that show a weeks-on-target streak leave a week off
out of it: the week neither counts nor ends the streak, unless the athlete
reached their target in it anyway.

Taking and ending a week are idempotent by `week_start`. They take no body, no
`operation_key`, and no `Idempotency-Key`, and there is no revision.

**Detecting an older server.** A server older than 1.17.0 does not have these
routes and answers 404 without the JSON error envelope; clients treat that as
"not available yet".

#### `GET /api/v1/weeks-off?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response 200, the weeks off whose `week_start` is within `from`..`to`
inclusive, oldest first; `[]` when there are none:
```json
{ "weeks_off": [{ "week_start": "2026-11-23", "created_at": "<RFC3339>" }] }
```
Both `from` and `to` are required, `to` must not be before `from`, and the range
is at most 731 inclusive days, so one request covers a year of streak history
and the weeks ahead. Otherwise `422 VALIDATION_ERROR` with `field` `from`, `to`,
or `range`.

#### `PUT /api/v1/weeks-off/{week_start}`

No body. Marks the week off and returns it. Response 200:
```json
{ "week_start": "2026-11-23", "created_at": "<RFC3339>" }
```
A week that is already off returns 200 with the stored week unchanged. In the
same transaction every `missed` workout of that week with no resolution becomes
`resolution: "skipped"`, with its revision incremented.

`422 VALIDATION_ERROR` with `field: "week_start"` when `week_start` is not
`YYYY-MM-DD`, is not a Monday, is before the athlete's current week, or is more
than 8 weeks after it. The current week is judged in the training profile's
timezone, or in UTC when the athlete has no training profile. A saved timezone
the server cannot load returns `422` with `field: "timezone"`.

#### `DELETE /api/v1/weeks-off/{week_start}`

No body. Ends the week off. Response 204, also when the week was not off.
Workouts already finalized as skipped stay skipped; the rest of the week's
workouts are treated as in any other week from then on. Validation is the same
as for `PUT`, without the 8-week limit: a week before the athlete's current
week cannot be ended (`422`, `field: "week_start"`).

### Weekly changes (contract 1.28.0; a lighter week in 1.29.0)

A weekly change is the athlete's answer to one change the app proposed for a
week: the lift, the target before, the target after, and `accepted`,
`skipped`, or `undone`. The API decides nothing: it holds no rule, no
threshold, and no reason. The app proposes, the athlete answers, and the API
stores the answer and applies the accepted ones. Additive in contract 1.28.0;
older clients never call these routes.

There is no field for a reason, a readiness score, or any Apple Health value. A
field this contract does not name is ignored and never stored or logged.

What an accepted change writes, in one transaction:

- Every unchecked set of the exercise in the week's `planned`, unstarted
  workouts dated today or later takes the new `target_reps` and
  `target_weight`. Each changed workout's `revision` increases.
- The program exercise takes the new reps, and the new weight only when the
  program already names one. A program that names no weight keeps naming none.
  The program's `revision` increases when it changes.
- Workouts of later weeks that are already laid out follow the program, except
  sets whose target the athlete edited.

A later program save keeps the week's answers: they follow the exercise (same
unit, then same `catalog_id`, else the same name), and an accepted weight the
program does not hold is written to the week's open workouts again while the
reps are still the accepted ones. An answer whose exercise left the program
stays as history with `program_exercise_id: null`.

A change that no longer fits answers `409`, and the whole request then changes
nothing:
```json
{
  "error": "this week's target changed",
  "code": "WEEKLY_CHANGE_CONFLICT",
  "details": { "reason": "target_changed", "program_exercise_id": "<uuid>" }
}
```

| `details.reason` | Meaning |
|---|---|
| `target_changed` | `from` is not what the program and every open set of the week hold now |
| `already_started` | a workout of the week with this exercise has started |
| `not_planned` | no unstarted workout of the week holds the exercise, or (on undo) it left the program |
| `already_answered` | the exercise already has an answer for the week that was not undone |
| `week_over` | undo only: the week has ended |

Read the schedule and the program again after a change; the responses below do
not repeat them.

**A lighter week (contract 1.29.0, additive).** A change of `kind:
"lighter_week"` is fewer sets in the week's unstarted program workouts, at the
same weights. The app decides when to propose it and how many sets each
exercise keeps; the API holds neither rule. An accepted one writes, in the same
transaction as the rest of the request:

- In each workout it names, the last sets of each named exercise are removed,
  down to `keep`. Weights, reps, rest, groups, and order stay. Each named
  workout's `revision` increases.
- The program does not change, and neither does any other workout.

An exercise of a dated workout is named by its `exercise_order`. Every exercise
of one superset or circuit must be named and keep the same number of sets.

A workout that no longer fits answers the same `409 WEEKLY_CHANGE_CONFLICT`,
with `details.scheduled_workout_id` and `details.program_exercise_id: null`:

| `details.reason` | Meaning for a lighter week |
|---|---|
| `target_changed` | the workout's `revision` is not `expected_revision`, or an exercise holds another number of sets than `sets` |
| `already_started` | the workout has started; on undo, every workout it changed has started |
| `not_planned` | the workout is not a planned program workout of the week dated today or later |
| `already_answered` | the week already has a lighter week answer that was not undone |
| `week_over` | undo only: the week has ended |

A lift change for the same week still works beside it, in the same request or
another one.

A program save that lays a changed workout out again ends the lighter week: the
sets still removed elsewhere in the week are put back and the answer reads
`undone`. The API cannot cut the new workout, because it does not know how many
sets to keep; the app may propose a lighter week again. A new program replaces
the week's workouts, and the answer stays as history.

**Detecting an older server.** A server older than 1.28.0 does not have these
routes and answers 404 without the JSON error envelope; clients treat that as
"not available yet". A server older than 1.29.0 sends no `kinds` on `GET` and
refuses `kind: "lighter_week"` with `422`; clients send that kind only when
`kinds` names it.

#### `GET /api/v1/weekly-changes?from=YYYY-MM-DD&to=YYYY-MM-DD[&kinds=lift_target,lighter_week]`

Response 200, the answers of weeks whose `week_start` is within `from`..`to`
inclusive, oldest first; `[]` when there are none. `kinds` is the
comma-separated kinds to read. Without it only `lift_target` answers are
returned, so a client older than 1.29.0 never receives a kind it cannot read;
an unknown kind is `422` with `field: "kinds"`. The response's `kinds` are the
kinds this server accepts on `POST`:
```json
{
  "weekly_changes": [{
    "id": "<uuid>", "week_start": "2026-12-21", "kind": "lift_target",
    "status": "accepted" | "skipped" | "undone",
    "program_workout_id": "<uuid>" | null, "program_exercise_id": "<uuid>" | null,
    "catalog_id": "<uuid>" | null, "exercise_name": "Back squat",
    "from": { "target_reps": 5, "target_weight": 185 | null },
    "to": { "target_reps": 5, "target_weight": 190 | null },
    "revision": 1, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
  }],
  "kinds": ["lift_target", "lighter_week"]
}
```
A `lighter_week` answer has the same fields with no lift in them
(`program_workout_id`, `program_exercise_id`, and `catalog_id` are `null`,
`exercise_name` is `""`, and `from` and `to` hold `target_reps: 0`), plus
`workouts`, what it changed, in date order. `workouts` is absent on a lift and
on a skipped lighter week:
```json
{
  "id": "<uuid>", "week_start": "2026-12-21", "kind": "lighter_week", "status": "accepted",
  "workouts": [{
    "scheduled_workout_id": "<uuid>", "date": "2026-12-23",
    "exercises": [{ "exercise_order": 1, "exercise_name": "Back squat", "sets": 3, "keep": 2 }]
  }],
  "revision": 1, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```
Both bounds are required, `to` must not be before `from`, and the range is at
most 366 inclusive days. Otherwise `422 VALIDATION_ERROR` with `field` `from`,
`to`, or `range`.

#### `POST /api/v1/weekly-changes`

Requires `Idempotency-Key` equal to `operation_key`.
```json
{
  "operation_key": "weekly-2026-12-21-ab12", "week_start": "2026-12-21",
  "changes": [{
    "kind": "lift_target", "answer": "accepted" | "skipped",
    "program_exercise_id": "<uuid>",
    "from": { "target_reps": 5, "target_weight": null },
    "to": { "target_reps": 5, "target_weight": 190 }
  }]
}
```
A lighter week is one more item of `changes`, at most one per request. Accepted,
it names each workout, the revision the app read, and for each exercise the
sets it has and the sets it keeps; skipped, it names nothing more:
```json
{ "kind": "lighter_week", "answer": "accepted",
  "workouts": [{
    "scheduled_workout_id": "<uuid>", "expected_revision": 4,
    "exercises": [{ "exercise_order": 1, "sets": 3, "keep": 2 }]
  }] }
```
```json
{ "kind": "lighter_week", "answer": "skipped" }
```

Response 201: `{ "weekly_changes": [WeeklyChange] }`, one per answer in request
order. All or nothing. A skipped answer is stored and writes no target. The same
key with the same body replays the stored response; with another body it is
`409 IDEMPOTENCY_CONFLICT`. An exercise or a workout that is missing or not the
athlete's is `404 NOT_FOUND`.

`422 VALIDATION_ERROR` with `field`:

- `week_start`: not `YYYY-MM-DD`, or not the Monday of the athlete's current or
  next week, judged in the training profile's timezone (UTC without one).
- `changes`: empty, or more than 40.
- `kind`, `answer`, `program_exercise_id`: an unknown value, or the same exercise
  twice.
- `from`, `to`: `target_reps` outside 1 to 100, or `target_weight` that is
  neither `null` nor above 0.
- `to`: equal to `from`, removing a weight, or a weight that differs from `from`
  by more than 25% and more than 10 units. The last is a guard against a broken
  client, not a training rule.

- For a lighter week: `kind` (a second one in the request), `program_exercise_id`
  (present), `workouts` (none when accepted, any when skipped, or more than 14),
  `scheduled_workout_id` (missing, or twice), `expected_revision` (missing),
  `exercises` (none, more than 40, or half a superset), `exercise_order` (below
  1, or twice in a workout), `sets` (outside 2 to 20), and `keep` (below 1, not
  below `sets`, uneven within a superset, or a request that removes more than
  half of the sets it names, rounded up). The last is a guard against a broken
  client, not a training rule.

Weights carry no unit of their own; they are in `settings.weight_unit`, rounded
to two decimals.

#### `POST /api/v1/weekly-changes/{id}/undo`

Requires `Idempotency-Key` equal to `operation_key`. Body:
`{ "operation_key": "<string>", "expected_revision": 1 }`. Response 200: the
`WeeklyChange`, now `undone`.

Undoing an accepted change restores the earlier target in the week's and later
weeks' unstarted workouts and in the program, only where the value is still the
one the change wrote. After an undo the exercise may be answered again for the
week. A stale `expected_revision` is `409 REVISION_CONFLICT` with the stored
change; a missing or foreign id is `404 NOT_FOUND`.

Undoing an accepted lighter week puts the removed sets back into its workouts
that are still planned and have not started; a started or finished workout stays
as it was done. A set returns only where its exercise is still at that place,
never over a set that is already there, and with the reps and weight the
exercise's kept sets hold now. Each restored workout's `revision` increases.
When every workout it changed has started, the answer is
`409 WEEKLY_CHANGE_CONFLICT` with `already_started`. After an undo the week may
be answered again.

### Exercise notes (contract 1.19.0)

An exercise note is the athlete's one short private note for an exercise, such
as "seat height 4" or "narrow grip". It belongs to the exercise itself, so the
same note comes back wherever that exercise appears: saved workouts, programs,
and scheduled workouts. It is separate from the prescription `notes` on a
template, program, or scheduled set, which are written while planning and are
unchanged. Additive in contract 1.19.0; older clients never call these routes.

**How an exercise is identified.** By its name. The server derives
`exercise_key` from `exercise_name`: trim it, collapse each run of whitespace
to one space, lowercase it. `"Leg press"`, `" LEG  press "`, and `"leg press"`
are one exercise. Renaming an exercise starts a fresh note, and two exercises
with the same name share one. Clients match a note to an exercise by deriving
the same key from the name they show.

**Idempotency.** A save replaces the whole note, so it is idempotent by
athlete and exercise. It takes no `operation_key` and no `Idempotency-Key`,
and there is no revision: the last save to reach the server wins. A client may
queue a save while offline and send it again safely.

**Privacy.** Notes are private to the authenticated athlete and removed with
the account. Error responses name the field at fault and never repeat the
text.

**Detecting an older server.** A server older than 1.19.0 does not have these
routes and answers 404 without the JSON error envelope; clients treat that as
"not available yet" and keep the note on the device.

#### `ExerciseNote`

```json
{ "exercise_key": "leg press", "exercise_name": "Leg press",
  "note": "seat height 4", "updated_at": "<RFC3339>" }
```
`exercise_name` is the name as last saved, trimmed with whitespace collapsed.
`note` is 1 to 200 characters; it is `""` only in the answer to a save that
cleared the note.

#### `GET /api/v1/exercise-notes`

Response 200, all of the athlete's notes ordered by `exercise_key`; `[]` when
there are none. An athlete keeps at most 500 notes, so the list is not paged:
```json
{ "exercise_notes": [ExerciseNote] }
```

#### `PUT /api/v1/exercise-notes`

Saves, edits, or clears the note for one exercise.
```json
{ "exercise_name": "Leg press", "note": "seat height 4" }
```
- `exercise_name`: required, 1 to 120 characters after trimming and collapsing
  whitespace.
- `note`: trimmed at both ends; line breaks inside are kept. At most 200
  characters. Empty (or missing, or only whitespace) **clears** the note.

Response 200 with the `ExerciseNote` as it now stands. Saving over an existing
note replaces its text and its `exercise_name`. Clearing deletes the stored
note and returns 200 with `"note": ""` and the current time as `updated_at`,
also when there was no note; the exercise then no longer appears in the list.

`422 VALIDATION_ERROR` with `details.field`:
- `exercise_name` when it is missing, blank, or longer than 120 characters;
- `note` when it is longer than 200 characters;
- `exercise_name` when the athlete already keeps 500 notes and this exercise
  has none. Editing or clearing an existing note still works at the limit.

A body that is not JSON returns `400 BAD_REQUEST`.

### Sport activities

Sport activities are completed athlete-owned sports, separate from structured
workout sessions. All collection dates are inclusive and a range may span at
most 366 days. Results are ordered by `date`, `created_at`, then `id`, newest first.

#### `GET /api/v1/sport-activities?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response 200 is a JSON array. An athlete with no activities receives `[]`.

#### `POST /api/v1/sport-activities`

Requires `Idempotency-Key` equal to `operation_key`.

```json
{
  "date": "2026-08-02",
  "sport_id": "basketball",
  "sport_name": "Basketball",
  "duration_minutes": 60,
  "notes": "Pickup game",
  "operation_key": "sport-create-123"
}
```

`date` may be omitted and then defaults to today in the athlete's saved
training-profile timezone. Future dates are rejected. `sport_id` is a lowercase
slug of at most 64 characters. `sport_name` is trimmed and 1–80 characters;
the `other` identifier requires a custom name. Duration is a whole number from
1 through 1,440 minutes. Notes are optional, trimmed, and at most 2,000 characters.

Imported health workouts (contract 1.1.0) add optional fields:

```json
{
  "date": "2026-10-11",
  "sport_id": "running",
  "sport_name": "Running",
  "duration_minutes": 42,
  "operation_key": "hk:9B3C2E1A-6F0D-4A51-9C7E-2B1F0D8E4A77",
  "source": "apple_health",
  "external_id": "9B3C2E1A-6F0D-4A51-9C7E-2B1F0D8E4A77",
  "distance_meters": 8120,
  "energy_kcal": 512
}
```

`source` is `manual` (default when omitted) or `apple_health`. `external_id` is
the health store's identity for the workout, trimmed and 1–128 characters; it is
required when `source` is not `manual` and rejected when it is. `distance_meters`
is 1–1,000,000, `energy_kcal` is 1–20,000, and `avg_heart_rate_bpm` is 30–250;
each is optional and stored only when supplied. Zero is rejected. Measurements
are display facts and never feed records, volume, or distribution.

Planned sport sessions (contract 1.2.0) add optional `scheduled_workout_id`.
When present it must name an owned scheduled sport session (a missing or
foreign id is the shared 404; an exercise workout is `422` on
`scheduled_workout_id`) for the same `sport_id` (`422` on `sport_id`) that is
not yet completed (`409 SPORT_SESSION_CONFLICT` with the authoritative session
as `resource`). The session may be `planned` or `missed`; the activity `date`
is the performed date and may differ from the scheduled date. In one
transaction the activity is created with the link, the session becomes
`completed` with any skip cleared and its revision incremented, and
participation is credited to the activity date. The scheduled date's
participation row is left as finalization wrote it. An imported activity
(`source` not `manual`) sent without `scheduled_workout_id` fulfils the
open session for the same sport and date whose `target_duration_minutes` is
closest to the activity's duration, then the lowest `sequence_position`; a
session planned for more than three times the activity's duration is skipped
(contract 1.3.0). A manual activity never links on its own. An import
duplicate (same `source` and `external_id`) returns 200 and never links.
GymPulse never changes a link on its own after it is made; the athlete changes
it with link and unlink below.

Contract 1.3.0 adds optional `perceived_effort`, a whole number from 1 (very
easy) to 10 (maximal) given after the session; it is returned when set and
never feeds records, volume, distribution, or participation. Out-of-range values
return `422` on `perceived_effort`.

A sauna earns no training day. An activity with `sport_id` `"other"`, a
`sport_name` of "Sauna" (any case, spaces around it ignored), and no
`scheduled_workout_id` is stored and listed like any other activity, but its
date gets no participation and is left out of the weekly count, the week
streak, and the participation recompute after a workout delete. A sauna
recorded against a planned sport session still completes that session and
counts. Request and response shapes are unchanged. Migration 058 removes the
credit earlier saunas were given on days with nothing else on them.

An Apple Health import earns no training day unless it is tied to a planned
sport session. An activity with `source` `"apple_health"` and no
`scheduled_workout_id` is stored and listed like any other activity, but its
date gets no participation and is left out of the weekly count, the week
streak, and the participation recompute after a workout delete. It counts in
three cases: the import matches an open planned session of its sport on its
date (the existing match on create), the request carries a
`scheduled_workout_id`, or the athlete ties it later with
`POST /sport-activities/{id}/link`, which now credits the activity's date.
`POST /sport-activities/{id}/unlink` removes that credit when nothing else on
the date earns one. An activity typed in GymPulse (`source` `"manual"`) counts
as before. Request and response shapes are unchanged. Migration 059 removes
the credit earlier imports gave days with nothing else on them.

Contract 1.24.0 adds optional `setting`, `"indoor"` or `"outdoor"`: where the
session took place. It is accepted for any `source`, returned when set, and
included in the data export (`null` when unset). It is a display fact and never
feeds records, volume, distribution, or participation. Any other value returns
`422` on `setting`.

Contract 1.26.0 lets the athlete turn a session recorded in Apple Health into
a log. A `manual` activity may carry two more optional fields:

```json
{
  "date": "2026-12-08", "sport_id": "volleyball", "sport_name": "Volleyball",
  "duration_minutes": 92, "operation_key": "sport-create-456",
  "started_at": "2026-12-08T18:30:00-08:00",
  "health_sessions": [
    { "source": "apple_health", "external_id": "9B3C2E1A-6F0D-4A51-9C7E-2B1F0D8E4A77" }
  ]
}
```

`started_at` is an RFC 3339 time with an offset and not in the future; it is
accepted for any `source`, returned in UTC when set, and never decides which
date counts. `health_sessions` holds at most five sessions, because a watch and
a ring can record the same game; repeats are dropped, `source` must be
`apple_health`, and `external_id` is trimmed and 1–128 characters. It is
rejected on an import. Any other value returns `422` on `started_at` or
`health_sessions`.

The log, its sessions, a `scheduled_workout_id`, and participation commit
together. The log is an ordinary `manual` activity, so its date counts. While a
session is attached, the activity an import made of it is kept but left out of
`GET /sport-activities` and the data export. A session never imported may be
attached too: when its import arrives later it answers 200 with the log, writes
nothing, and completes no planned session. A session another log has returns
`409 HEALTH_SESSION_CONFLICT` with `reason: "session_attached"`; one whose
import completed a planned session returns `session_counted`, because it already
counts. The rule for unattached imports above is unchanged.

Every activity in a response carries `health_sessions`, `[]` when it has none.
A server older than 1.26.0 omits the key, ignores it on write, and has neither
of the two routes below.

#### `PUT /api/v1/sport-activities/{id}/health-sessions` (contract 1.26.0)

```json
{ "health_sessions": [{ "source": "apple_health", "external_id": "9B3C…" }] }
```

Makes the list the whole set attached to an owned `manual` activity; `[]`
detaches every session, and a missing key is `422`. Nothing else about the
activity changes, and neither does any date's participation. A detached session
that was imported is listed again and does not count. Response 200 is the
activity. The request is idempotent and the last write wins, so it takes no
operation key. Conflicts are those above; an imported activity returns
`409 HEALTH_SESSION_CONFLICT` with `reason: "activity_imported"`.

#### `DELETE /api/v1/sport-activities/{id}` (contract 1.26.0)

Deletes an owned `manual` activity and answers 204 with no body. Its sessions
are detached, a planned session it completed reopens exactly as unlink does, and
its date loses participation unless something else on the date earns it. An
imported activity returns `409 HEALTH_SESSION_CONFLICT` with
`reason: "activity_imported"`, because the next import would bring it back. A
missing, foreign, or already deleted activity returns the shared 404, so a
client retrying a delete treats 404 as done.

#### `POST /api/v1/sport-activities/{id}/link` (contract 1.3.0)

```json
{ "scheduled_workout_id": "<uuid>", "expected_revision": 2, "operation_key": "link-123" }
```

Requires `Idempotency-Key` equal to `operation_key`; `expected_revision` is the
session's. Links an owned unlinked activity to an owned open (`planned` or
`missed`) sport session of the same sport and completes the session exactly as
recording against it would, without crediting participation again. Response
200 is `{ "sport_activity": SportActivity, "scheduled_workout": ScheduledWorkout }`.
A missing or foreign activity or session returns the shared 404; an exercise
workout returns `422` on `kind`; a different sport returns `422` on `sport_id`;
a stale revision returns `409 REVISION_CONFLICT`; an import attached to a log
returns `409 HEALTH_SESSION_CONFLICT`; an already linked activity or
a completed session returns `409 SPORT_SESSION_CONFLICT` with
`details.reason` `activity_linked` or `session_completed` and the session as
`resource`. A verbatim retry replays the stored response.

#### `POST /api/v1/sport-activities/{id}/unlink` (contract 1.3.0)

```json
{ "expected_revision": 3, "operation_key": "unlink-123" }
```

`expected_revision` is the linked session's. Clears the link. The session
returns to `planned` with `finalized_at` cleared (omitted) when its date is today or later
in the athlete's timezone, otherwise to `missed` (still finalized, any skip
cleared), and that scheduled date counts as a missed opportunity. The activity
and its own date's participation are unchanged. Response 200 is the same pair.
An unlinked activity returns `409 SPORT_SESSION_CONFLICT` with
`details.reason: "not_linked"`; a stale revision returns `409 REVISION_CONFLICT`.

Response 201 is the authoritative activity. `source` is always present;
`external_id`, measurements, `perceived_effort`, `setting`, and
`scheduled_workout_id` appear only when set:

```json
{
  "id": "<uuid>", "date": "2026-08-02",
  "sport_id": "basketball", "sport_name": "Basketball",
  "duration_minutes": 60, "notes": "Pickup game",
  "source": "manual", "scheduled_workout_id": "<uuid> (when linked)",
  "started_at": "<RFC3339> (when known)", "health_sessions": [],
  "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

Creation, any session completion, and date participation commit atomically. An identical idempotent retry
returns the original activity with 201; a changed payload returns 409
`IDEMPOTENCY_CONFLICT`. When an imported workout's `source` and `external_id`
already exist for the athlete, the existing activity is returned with 200 and
nothing is written or re-credited, whatever the `operation_key`. Multiple
activities may share a date, but weekly progress counts the date once. A sport
preserves participation on a missed planned date without changing the
planned-workout result. It does not increase `total_workouts`, workout
distribution, or lifted volume.

#### `GET /api/v1/sport-activities/{id}`

Response 200 is the owned activity. A missing or foreign UUID returns the same
404 `NOT_FOUND` response. Sport activities have no edit route in v1; a wrong
log is deleted and logged again. Account deletion removes them all.

### Mobility sessions (contract 1.5.0)

A mobility session is one finished stretching routine. Routines are bundled in
the app; the API stores what was performed as facts and does not check
`routine_id` against a catalog. Entries are never counted: stats
(`this_week`, `streak_weeks`, totals), participation, records, exercise
history, volume, distribution, plan, schedule, sport activities, and health
exports ignore them, so a rest day with only stretching stays out of
participation. Entries cannot be edited; the owner may delete one. Additive in
contract 1.5.0; older clients never call these routes.

#### `GET /api/v1/mobility-sessions?from=YYYY-MM-DD&to=YYYY-MM-DD`

Both dates are required and inclusive; `from` after `to` or a range longer
than 366 days returns `422 VALIDATION_ERROR`. Response 200 is a JSON array of
`MobilitySession` ordered by `date`, `created_at`, then `id`, newest first. An
athlete with no entries in the range receives `[]`.

#### `POST /api/v1/mobility-sessions`

Requires `Idempotency-Key` equal to `operation_key` (otherwise `422` on
`Idempotency-Key`).

```json
{
  "date": "2026-11-03",
  "routine_id": "hips-and-hamstrings",
  "routine_name": "Hips and hamstrings",
  "context": "cooldown",
  "duration_seconds": 540,
  "moves_completed": 7,
  "moves_total": 8,
  "content_version": "2026.11.1",
  "operation_key": "mobility-create-123"
}
```

| Field | Rule |
|---|---|
| `date` | Optional `YYYY-MM-DD`; omitted means today in the athlete's saved training-profile timezone. Future dates are rejected. |
| `routine_id` | Lowercase slug (`a-z`, `0-9`, single hyphens between parts), 1–64 characters. |
| `routine_name` | Trimmed, 1–80 characters. |
| `context` | `warmup`, `cooldown`, `rest_day`, or `anytime`. |
| `duration_seconds` | Whole number 1–7,200. |
| `moves_completed` | Whole number 1–100, at most `moves_total`. |
| `moves_total` | Whole number 1–100. |
| `content_version` | Trimmed, 1–32 characters. |
| `operation_key` | Trimmed, 1–128 characters. |

A violation returns `422 VALIDATION_ERROR` with `details.field` naming the
field (`moves_completed` when it exceeds `moves_total`). An athlete without a
training profile receives the shared `404 NOT_FOUND`, as for sport activities.

Response 201 is the stored `MobilitySession`:

```json
{
  "id": "<uuid>", "date": "2026-11-03",
  "routine_id": "hips-and-hamstrings", "routine_name": "Hips and hamstrings",
  "context": "cooldown", "duration_seconds": 540,
  "moves_completed": 7, "moves_total": 8,
  "content_version": "2026.11.1", "operation_key": "mobility-create-123",
  "created_at": "<RFC3339>"
}
```

An identical retry with the same `operation_key` returns **200** with the
original entry unchanged (same `id` and `created_at`), including a retry that
omits `date` and arrives after local midnight. The same key with a different
body returns `409 IDEMPOTENCY_CONFLICT`. Keys are scoped to the athlete. Once an
entry is deleted its key is free again, so a later create with that key records
a new entry.

#### `GET /api/v1/mobility-sessions/{id}`

Response 200 is the owned entry. A missing or foreign UUID returns the shared
`404 NOT_FOUND`; a malformed id returns `400 BAD_REQUEST`.

#### `DELETE /api/v1/mobility-sessions/{id}` → 204

Removes the owned entry. A repeat delete, or a missing or foreign id, returns
`404 NOT_FOUND`. Account deletion removes every entry.

### Stretch library (contract 1.16.0)

The stretch library is everything one athlete wrote for stretching: their own
moves, and their own routines built from those moves and from the moves the app
bundles. It is one document per athlete, read and replaced whole. The API does
not know the bundled catalog: it never supplies or suggests a move or routine,
and it does not check a `move_id` that is not the athlete's own. Nothing here
is counted: stats, streaks, records, volume, participation, and the data export
ignore the library. A finished routine is recorded as before through
`POST /api/v1/mobility-sessions`, whose `routine_id` accepts an own routine's
id. Additive in contract 1.16.0; older clients never call these routes.

**Detecting an older server.** A server older than 1.16.0 does not have this
route and answers `404` without the JSON error envelope (no `code`). A client
must treat that as "own stretches are not available" rather than as an error.

`StretchLibrary`:

```json
{
  "revision": 2,
  "moves": [
    { "id": "my-couch-stretch", "name": "Couch stretch", "cue": "Hips forward, ribs down",
      "areas": "Hips, quads", "mode": "hold", "sided": true, "hold_seconds": 45, "reps": null },
    { "id": "my-leg-swings", "name": "Leg swings", "cue": "", "areas": "",
      "mode": "reps", "sided": true, "hold_seconds": null, "reps": 12 }
  ],
  "routines": [
    { "id": "my-evening", "name": "Evening", "items": [
      { "move_id": "my-couch-stretch", "hold_seconds": null, "reps": null },
      { "move_id": "cat-cow", "hold_seconds": null, "reps": 8 }
    ] }
  ],
  "updated_at": "<RFC3339>"
}
```

Every key is always present. `moves`, `routines`, and each routine's `items`
are arrays, never `null`, in the order they were saved. `hold_seconds` and
`reps` are `null` when unset.

#### `GET /api/v1/stretching/library` → `200 StretchLibrary`

An athlete who never saved a library receives
`{ "revision": 0, "moves": [], "routines": [], "updated_at": null }`.

#### `PUT /api/v1/stretching/library` → `200 StretchLibrary`

Replaces the whole library. Requires `Idempotency-Key` equal to
`operation_key` (otherwise `422` on `Idempotency-Key`).

```json
{
  "expected_revision": 2,
  "operation_key": "stretch-library-save-123",
  "moves": [ /* every Move the athlete keeps */ ],
  "routines": [ /* every Routine the athlete keeps */ ]
}
```

| Field | Rule |
|---|---|
| `expected_revision` | Whole number 0 or greater: the `revision` the client last read. `0` creates the library (an omitted value is read as `0`). |
| `operation_key` | Trimmed, 1–128 characters. |
| `moves` | Required array of at most 50 `Move`; `[]` removes every move. Ids are unique. |
| `routines` | Required array of at most 30 `Routine`; `[]` removes every routine. Ids are unique. |

`Move`:

| Field | Rule |
|---|---|
| `id` | Lowercase slug (`a-z`, `0-9`, single hyphens between parts), 4–64 characters, starting with `my-`. The client makes it. |
| `name` | Trimmed, 1–60 characters. |
| `cue` | Trimmed, 0–200 characters. |
| `areas` | Trimmed, 0–60 characters of free text. |
| `mode` | `hold` or `reps`. |
| `sided` | Boolean; `true` when the move is done once per side. Omitted is `false`. |
| `hold_seconds` | Required whole number 5–600 when `mode` is `hold`; must be `null` or omitted when `mode` is `reps`. |
| `reps` | Required whole number 1–100 when `mode` is `reps`; must be `null` or omitted when `mode` is `hold`. |

`Routine`:

| Field | Rule |
|---|---|
| `id` | Same rule as a move `id`. Move ids and routine ids are separate sets. |
| `name` | Trimmed, 1–60 characters. |
| `items` | 1–30 items, in the order they are performed. |
| `items[].move_id` | Lowercase slug, 1–64 characters. One that starts with `my-` must be the `id` of a move in this same body. Any other is a bundled move and is not checked. |
| `items[].hold_seconds` | `null`, omitted, or a whole number 5–600. |
| `items[].reps` | `null`, omitted, or a whole number 1–100. At most one of `hold_seconds` and `reps` is set on an item; it replaces the move's own dose in this routine. |

Any rule that fails returns `422 VALIDATION_ERROR` with `details.field`
`moves` or `routines` (an item fault is reported on `routines`), and
`details.index` giving the zero-based position of the move or routine at
fault when one entry is the cause. `operation_key` and `expected_revision`
faults name those fields. Nothing is stored.

Response 200 is the stored `StretchLibrary` at `expected_revision + 1`, with
text trimmed. The first save returns `revision` 1 and is also `200`.

- A stale `expected_revision` returns `409 REVISION_CONFLICT` with
  `details.expected_revision`, `details.actual_revision`, and the current
  `StretchLibrary` under `resource` (the empty revision-0 library when none
  was ever saved). Nothing changes.
- An identical retry with the same `operation_key` returns `200` with the
  answer stored the first time, at the revision it had then. The same key
  with a different body returns `409 IDEMPOTENCY_CONFLICT`. Keys are scoped to
  the athlete.
- The write, the revision check, and the idempotency record are one
  transaction.
- Removing a move or routine here does not change a saved workout or program
  unit that names it in `warmup_routine_id` or `cooldown_routine_id`, nor a
  recorded mobility session; the client decides what to show for an id it no
  longer has.
- Another athlete never sees or changes this library. Account deletion
  removes it.

### Knee Kit days (contract 1.7.0)

A Knee Kit day is one athlete's daily knee checklist and pain log for one local
calendar date: the checklist items they ticked, an optional morning and
activity pain score, and two warning flags. The checklist content is bundled in
the app; the API stores item ids as facts and does not check them against a
catalog. The API never diagnoses and computes no guidance, traffic light, or
streak: the app derives those from the range read. Days are never counted:
stats (`this_week`, `streak_weeks`, totals), participation, records, exercise
history, volume, distribution, plan, schedule, day status, sport activities,
mobility sessions, and health exports ignore them. Additive in contract 1.7.0;
older clients never call these routes. Neither route carries a route-specific
rate limit, as for nutrition days.

`KneeKitDay`:

```json
{
  "id": "<uuid>", "date": "2026-11-14",
  "completed_items": ["isometric-hold", "morning-check"],
  "morning_pain": 3, "activity_pain": null,
  "sharp_pain": false, "limping": false,
  "revision": 1, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

`completed_items` is always an array (`[]` when nothing is ticked), stored and
returned **sorted ascending by id**, not in request order: it is a set.
`morning_pain` and `activity_pain` are always present, `null` when not logged.

#### `GET /api/v1/knee-kit/days?from=YYYY-MM-DD&to=YYYY-MM-DD`

Both dates are required and inclusive; a malformed date, `from` after `to`, or
a range longer than 366 days returns `422 VALIDATION_ERROR` (the same rule and
error shape as nutrition days). Response `200` is `{ "days": [KneeKitDay] }`,
oldest first; `days` is `[]` when the athlete has none in the range. The read
does not need a training profile.

#### `PUT /api/v1/knee-kit/days/{date}`

Creates or **fully replaces** the athlete's record for one date. Requires
`Idempotency-Key` equal to `operation_key` (otherwise `422` on
`Idempotency-Key`). `date` is `YYYY-MM-DD` and may not be after the athlete's
local today in their saved training-profile timezone; an athlete without a
training profile receives the shared `404 NOT_FOUND`, as for nutrition days.

```json
{
  "completed_items": ["morning-check", "isometric-hold"],
  "morning_pain": 3,
  "activity_pain": null,
  "sharp_pain": false,
  "limping": false,
  "expected_revision": 0,
  "operation_key": "knee-day:2026-11-14:<uuid>"
}
```

| Field | Rule |
|---|---|
| `date` (path) | `YYYY-MM-DD`, a real calendar date, not after the athlete's local today. |
| `completed_items` | Required array; may be `[]`; absent or `null` is rejected. At most 12 entries, each a lowercase slug (`a-z`, `0-9`, single hyphens between parts) of 1–64 characters, no duplicates. Order is not significant. |
| `morning_pain`, `activity_pain` | Optional whole number 0–10; omitted or `null` means not logged. |
| `sharp_pain`, `limping` | Optional boolean; omitted means `false`. |
| `expected_revision` | Required whole number, 0 or greater: `0` when the client believes no record exists for the date, otherwise the stored `revision`. |
| `operation_key` | Trimmed, 1–128 characters. |

A violation returns `422 VALIDATION_ERROR` with `details.field` naming the
field (`date`, `completed_items`, `morning_pain`, `activity_pain`,
`expected_revision`, or `operation_key`). A value of the wrong JSON type (a
fractional pain score, a non-boolean flag, a non-array `completed_items`) is
`400 BAD_REQUEST`.

Response `201` with the stored `KneeKitDay` when the record was created
(`revision` 1), `200` when an existing record was replaced (`revision`
incremented by one). Every field is replaced: a pain value left out becomes
`null` and a flag left out becomes `false`. There is no delete-by-empty: a save
with no items, no pain values, and both flags false is still stored, because
the athlete unticked things. A record is removed only by account deletion.

A stale `expected_revision` returns `409 REVISION_CONFLICT` with
`details.expected_revision`, `details.actual_revision`, and the stored day
under `resource`; `actual_revision` is `0` and `resource` is omitted when no
record exists. An identical retry with the same `operation_key` replays the
original status and body, even after the day has since changed; the same items
in a different order are the same payload. The same key with a different date
or body returns `409 IDEMPOTENCY_CONFLICT`. Keys are scoped to the athlete.

### Health exports

Health exports remember the health-store identity the device received when it
wrote a finished GymPulse workout to Apple Health, so the same workout is never
written twice across retries, reinstalls, or devices. The service never talks
to a health store; the device writes and then records.

A finished workout is a planned workout finalized with a `completed` or
`incomplete` outcome (`workout_kind: scheduled_workout`, the scheduled workout
id) or an off-plan log (`workout_kind: day_log`, the log id). A missed planned
workout, a rest log, and an imported log (`import_id` set) never export and
answer the shared 404. Deleting the
workout (`DELETE /api/v1/scheduled-workouts/{id}` or `DELETE /api/v1/logs/{date}`)
deletes its export record; the service cannot remove the copy in Apple Health.

#### `PUT /api/v1/health-exports/{workout_kind}/{workout_id}`

Requires `Idempotency-Key` equal to `operation_key`.

```json
{
  "source": "apple_health",
  "external_id": "B5D7E9C2-3F44-4B1A-9E0D-7C6A2F1B8D10",
  "exported_at": "2026-10-13T18:42:00Z",
  "operation_key": "hk-export-<workout_id>"
}
```

`source` is `apple_health`. `external_id` is trimmed and 1–128 characters.
`exported_at` is optional RFC3339 and defaults to now; a future value is
clamped to now.

Response 201 is the record, including the workout's local `date`:

```json
{
  "id": "<uuid>", "workout_kind": "scheduled_workout", "workout_id": "<uuid>",
  "date": "2026-10-13", "source": "apple_health",
  "external_id": "B5D7E9C2-3F44-4B1A-9E0D-7C6A2F1B8D10",
  "exported_at": "<RFC3339>", "created_at": "<RFC3339>"
}
```

A verbatim idempotent retry replays 201. The same identity under any
`operation_key` returns the stored record with 200 and writes nothing. A
different identity for a workout that already has one returns 409
`HEALTH_EXPORT_CONFLICT` with the stored record under `resource`. A missing,
foreign, or not-finished workout returns the shared 404 `NOT_FOUND`. Recording
never changes the workout, participation, records, or volume.

#### `GET /api/v1/health-exports?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response 200: `{ "health_exports": [HealthExport] }` for owned exports whose
workout date falls in the inclusive range (at most 366 days), newest workout
date first, then `exported_at`. An athlete with no exports receives `[]`.

### Criteria-based training blocks

Training blocks are private records of criteria the athlete chooses. They do
not diagnose, prescribe treatment, or provide return-to-play clearance. They
never update programs, schedules, workouts, sport activities, participation,
streaks, volume, or records. An optional owned `program_id` is context only.

All mutations require an `operation_key` UUID equal to the `Idempotency-Key`
header. Except create, they also require `expected_revision`. A verbatim retry
replays the original full aggregate; a changed operation payload returns 409
`IDEMPOTENCY_CONFLICT`. A stale revision returns 409 `REVISION_CONFLICT` with
the current aggregate under `resource`. Every nested identifier is ownership
scoped; a missing or foreign resource returns the same 404 `NOT_FOUND` shape.

#### `GET /api/v1/training-blocks?status=active&limit=20&offset=0`

`status` is `active`, `completed`, `archived`, or `all` (default `active`).
`limit` defaults to 20 and is bounded from 1 through 100; `offset` is zero or
greater. Summaries are ordered by `updated_at`, then `id`, newest first.

```json
{
  "training_blocks": [{
    "id": "<uuid>", "name": "Return to spiking", "status": "active",
    "revision": 3,
    "current_stage": { "id": "<uuid>", "stage_order": 1, "name": "Controlled contacts", "load_level": "easy", "required_qualifying_exposures": 2 },
    "current_stage_progress": { "required_qualifying_exposures": 2, "qualifying_exposures": 1, "criteria_complete": false },
    "pending_next_morning_count": 1, "updated_at": "<RFC3339>"
  }],
  "next_offset": null
}
```

#### `POST /api/v1/training-blocks`

Creates 2–12 immutable ordered stages. `name` is 1–120 characters; optional
`purpose` is at most 500. Stage names are 1–120, instructions at most 1,000,
`load_level` is `easy` or `demanding`, count is 1–10,000, duration is 1–1,440
minutes, intensity is 1–100 percent, and required qualifying exposures are
1–20. Optional targets may be omitted. Response 201 is the full aggregate at
stage one, active, revision 1, with empty exposure and transition arrays.

#### `GET /api/v1/training-blocks/{block_id}`

Response 200 is the full aggregate: ordered `stages`, newest-first `exposures`,
oldest-first `transitions`, and authoritative current-stage progress.

#### `POST /api/v1/training-blocks/{block_id}/exposures`

```json
{
  "performed_on": "2026-08-04", "activity_label": "Volleyball hitting",
  "load_level": "demanding", "performed_count": 20,
  "duration_minutes": 15, "performed_intensity_percent": 70,
  "session_outcome": "completed_as_planned", "notes": "Controlled setting",
  "expected_revision": 1, "operation_key": "<uuid>"
}
```

The local date cannot be future in the saved training-profile timezone. An
active block accepts an exposure only for its current stage. The response is
the revision-incremented aggregate with `next_morning_response` absent and
`qualifies:false`.

#### `POST /api/v1/training-blocks/{block_id}/exposures/{exposure_id}/next-morning`

Body fields are `response` (`baseline` or `above_baseline`), revision, and
operation key. A response can be recorded once. `qualifies` is server-derived
and true only for `completed_as_planned` plus `baseline`; the client never sends
it. Modified, stopped, pending, and above-baseline exposures remain visible but
do not qualify.

#### `POST /api/v1/training-blocks/{block_id}/transitions`

`action` is `advance`, `regress`, `complete`, or `archive`. Advance requires
sufficient authoritative evidence and moves exactly one stage. Regression
requires an earlier `to_stage_id` and a 1–500 character `reason`. Completion
requires sufficient evidence at the final stage. Archive is explicit and may
follow active or completed state. Each success appends transition history,
increments the block revision once, and returns the full aggregate. No action
is automatic and no individual history record has an edit or delete route.

---

## Exercise catalog (read-only v1)

### `GET /api/v1/exercises` (optional `?category=<type_id>`)
Response 200 — **wraps the array under an `exercises` key** (same wrapper
convention as `/stats/distribution`):
```json
{
  "exercises": [
    { "id": "<uuid>", "name": "Barbell Bench Press", "category": "push",
      "modality": "strength", "mechanic": "compound", "sort_order": 1,
      "pattern": "horizontal_push", "muscle_group": "chest",
      "equipment_required": ["barbell"], "impact": "low", "sub_pattern": null }
  ]
}
```
- `modality`: `"strength" | "cardio"`. `mechanic`: `"compound" | "isolation"`,
  **null for cardio entries** — client prefill keys off these two fields.
- Programming metadata (migration 032, used by the program engine): `pattern`
  (`squat`, `hinge`, `lunge`, `horizontal_push`, `vertical_push`,
  `horizontal_pull`, `vertical_pull`, `carry`, `core`, `explosive`,
  `locomotion`, `isolation`), `muscle_group` (`chest`, `back`, `shoulders`,
  `arms`, `quads`, `hamstrings`, `glutes`, `calves`, `core`, `full_body`),
  `equipment_required` (non-empty subset of the training-profile equipment
  values; `["bodyweight"]` means always available), `impact` (`low` | `high`),
  and `sub_pattern` (migration 034; `incline_push`, `chest_isolation`,
  `shoulder_isolation`, `rear_delt`, `triceps`, `biceps`, `quad_isolation`,
  `hamstring_isolation`, `glute_isolation`, `calf`, or `null`).
- Unknown `category` → 422 `VALIDATION_ERROR`. Valid categories are the
  workout type ids (push, pull, legs, upper, lower, full, core, cardio, …).
- Catalog is seeded by migration (118 entries; migration 054 added Machine Low Row; migration 053 added 34 machine, cable, and Smith
  entries); no write endpoints in v1. Clients must not assume a fixed count.

---

## Templates

### `GET /api/v1/templates` → `TemplateSummary[]`
### `POST /api/v1/templates`
Body:
```json
{
  "name": "string (1-200)",
  "type_id": "string (required)",
  "subtype_id": "string (required)",
  "exercises": [
    { "name": "string (1-100)", "sort_order": 1, "sets": 4, "reps": 8,
      "catalog_id": "uuid (optional)", "duration_minutes": 20, "intensity": "easy|moderate|hard",
      "duration_seconds": 30, "superset_group": "1..20 | null (optional)" }
  ],
  "warmup_routine_id": "warmup-lower | null (optional)",
  "cooldown_routine_id": "hips-hamstrings | null (optional)"
}
```
**Exercise shape rule (enforced server-side, 422 on violation):** each
exercise is exactly one of strength (`sets` + `reps`), timed (`sets` +
`duration_seconds`, a hold or stretch; contract 1.13.0), or cardio
(`duration_minutes`). `duration_seconds` is 1..3600 seconds **per set** and
cannot be combined with `reps` or `duration_minutes`. `intensity` is only
valid alongside `duration_minutes`. `catalog_id` is optional; free-text
`name`-only exercises (legacy payloads) keep working unchanged.

A timed exercise is strength work for logging: its sets are logged with
`duration_seconds` and no `actual_reps`, and `exercise_modality` stays
`strength`. A program unit copied from such an exercise carries
`modality: "strength"`, `target_reps: null`, and `target_duration_seconds`;
`POST` and `PUT /api/v1/programs` accept that shape, and its scheduled sets
are checked off with `duration_seconds`.

**Chosen stretching routines (contract 1.13.0, additive).**
`warmup_routine_id` and `cooldown_routine_id` name the stretching routine the
athlete chose to open and close this workout. Routines are bundled in the app;
the API stores the slug (1..64 characters, lowercase letters, digits, and
single hyphens) and does not look it up. `null` means the app picks by body
area, as it did before 1.13.0. `GET /api/v1/templates/{id}`, `POST`, and `PUT`
always return both keys, `null` when unset; a client may use their presence to
detect contract 1.13.0. 422 `VALIDATION_ERROR` with `details.field` naming the
field when a value is not a slug.

**Supersets and circuits (contract 1.25.0, additive).** An exercise may carry
`superset_group`; the rules are under "Programs", "Supersets and circuits",
applied to the exercises in list order, with `details.field = "exercises"`.
`GET /api/v1/templates/{id}`, `POST`, and `PUT` return the key on every
exercise, `null` when not grouped, and so does the `template.exercises[]` of a
day log. An exercise sent without the key is saved as not grouped.

### `PUT /api/v1/templates/{id}` — same body as POST.

A routine key that is **absent** from the PUT body keeps the stored choice, so
a client older than 1.13.0 does not clear it. `null` or `""` clears the choice.
Exercises are still replaced as a whole list.
### `DELETE /api/v1/templates/{id}` → 204.

---

## Logs

### `GET /api/v1/logs?week=YYYY-WW` → `DayLog[]`
### `POST /api/v1/logs`
Body:
```json
{
  "date": "YYYY-MM-DD (required)",
  "type_id": "string (required)",
  "subtype_id": "string (required)",
  "template_id": "uuid|null",
  "overrides": [
    { "exercise_id": "uuid", "sets": 4, "reps": 8, "weight": 0 }
  ],
  "set_logs": [
    { "exercise_id": "uuid (or absent, see below)", "set_index": 1, "target_reps": 8, "target_weight": 135,
      "actual_reps": 8, "actual_weight": 135, "duration_seconds": null, "completed": true,
      "superset_group": "1..20 | null (optional)" },
    { "exercise_name": "Cable Curl", "exercise_category": "pull", "exercise_modality": "strength",
      "set_index": 1, "actual_reps": 12, "actual_weight": 30, "completed": true }
  ],
  "session_notes": "string|null",
  "operation_key": "string (optional)"
}
```

**Optional idempotency (offline finish).** A client that may deliver the same
finish more than once (an offline outbox, a retry after a lost response) sends
`Idempotency-Key: <stable client operation key>` and an equal `operation_key`
body field. The identical key and identical JSON payload returns the
originally stored `201` body, including the original `id` and `logged_at`,
and never creates a second log. Reusing the key with a different payload
returns `409 IDEMPOTENCY_CONFLICT` (same shape as goal-based training). A key
in only one location, or different values in the two locations, returns
`422 VALIDATION_ERROR` with `details.field = "Idempotency-Key"`. Omitting both
keeps the legacy, non-idempotent create, so released clients are unaffected.
Replay is checked after request validation, so a replay must still be a valid
request (the template must still be owned, and the date not in the future).

`set_logs` is the per-set history behind the active workout player.
`set_index` is 1-based (≥ 1). A `completed: true` set must include `actual_reps`
or `duration_seconds` (a cardio set, or a timed hold or stretch) → 422 otherwise. `target_*` snapshot the plan at
session start; `actual_*` are what was performed. `overrides` (per-exercise
aggregates: notes/skipped) and `set_logs` coexist.
An `exercise_id` must belong to the authenticated user and, for a templated
log, to that template; invalid or foreign references return 422 without writing
any part of the log. Immutable exercise name/category/modality snapshots are
derived server-side so released clients keep their existing payload shape.

Since contract 1.25.0 a set log may carry `superset_group` (1 to 20), the
group its exercise was done in, so a past workout still shows its groups after
the saved workout changes. Every set of one `exercise_id` must carry the same
value, or the answer is 422 (`details.field = "set_logs"`); a log's sets carry
no exercise order, so adjacency and group size are not checked here. Every
returned set log carries the key, `null` when not grouped. The value is part
of the payload an `Idempotency-Key` replay compares.

**Exercises added during the workout (contract 1.30.0, additive).** A set log
may leave out `exercise_id` (or send `null`). It then belongs to an exercise
the athlete added to this workout only, which is not on the saved workout,
and must carry its own snapshot:

- `exercise_name`: required; trimmed, each run of whitespace collapsed to one
  space, then 1 to 120 characters. It is stored as cleaned.
- `exercise_category`: required; a workout type id other than `rest` (the
  catalog exercise's category, or the workout's `type_id` for a typed name).
- `exercise_modality`: required; `strength` or `cardio`.

Sets with the same name, compared without case, are one exercise: each
`set_index` may appear once, and they must agree on `superset_group`. Any of
these broken → 422 `VALIDATION_ERROR` with `details.field = "set_logs"`, and
nothing is written. The other set rules apply unchanged (a completed set
records `actual_reps` or `duration_seconds`; none on a rest day). A log with
or without `template_id` may carry them, on `POST` and on `PUT`. The saved
workout does not change.

A set that does send `exercise_id` is unchanged: its snapshot comes from the
saved exercise, and any `exercise_name`, `exercise_category`, or
`exercise_modality` sent with it is ignored, so a client may send back a set
log as it read it. The cleaned values are what an `Idempotency-Key` replay
compares.

A read returns these sets with `exercise_id: null` and the snapshot, after
the saved workout's sets and in the order they were sent, so a client groups
them by `exercise_name` and keeps the order the athlete added them in. They
count in lift records, the lift's history, volume, and the export like any
other set stored by name.

A server older than 1.30.0 requires `exercise_id` and answers 422 for the
whole log. A client sends such a set only to a server whose
`X-GymPulse-Contract` is 1.30.0 or later (see "Conventions").

### `GET|PUT|DELETE /api/v1/logs/{date}` — `date` is `YYYY-MM-DD`.

`GET` returns the full `DayLog` including a `set_logs[]` array (flat; group by
`exercise_id` client-side).

Since contract 1.6.0 (additive), every `DayLog` and weekly `DayLog` summary
carries `import_id` (`null` unless the log was created by a workout import,
see "Workout history import"), and each set log carries the immutable
`exercise_name`, `exercise_category`, and `exercise_modality` snapshot.
`exercise_id` is `null` when the set has no saved-workout exercise (an
imported set with no single saved-workout exercise of the same name, a set
whose exercise was later deleted, or a set of an exercise added during the
workout); clients group such sets by `exercise_name`. Set logs are ordered by
when they were performed, then `exercise_id` and `set_index`.

**PUT also replaces the day's workout** when any of `type_id`, `subtype_id`,
`template_id` are present:
- `template_id` given → it is **authoritative**: ownership checked (404 if
  not yours), `type_id`/`subtype_id` derive from the template, anything sent
  in the body is ignored.
- type-only replacement requires BOTH `type_id` and `subtype_id` (valid ids) → 422 otherwise.
- For an ordinary partial update, omitted `overrides`, `set_logs`, and
  `session_notes` preserve their existing values. A present collection
  replaces the named collection; `[]` or `null` explicitly clears it.
- A present `session_notes` replaces the notes. `""` and `null` clear them and
  are stored canonically as `null`.
- Replacing the workout clears omitted `overrides` and `set_logs`, because
  exercise detail from the old workout is incompatible. Collections supplied
  with the replacement become the new detail. Omitted notes remain unchanged.
- Replacing a day to `type_id: "rest"` while sending `overrides` → 422
  (rest days carry no overrides, mirroring POST).
- Rest day + non-empty `set_logs` → 422.

`DELETE` permanently removes the athlete's log for that date, including past
dates, with its overrides, set logs, and Apple Health export record. Response
204. A date with no log (or another athlete's) → 404, so a repeated delete is
also 404. A malformed date → 422. The workout already written to Apple Health
stays on the device.

### `GET /api/v1/exercises/history?ids=<uuid,uuid>` → `ExerciseHistory[]`
For each requested exercise id, returns the completed sets from the **most
recent day** that exercise was performed — powers "last time you did X" hints.
One round-trip for a whole workout. Unknown ids are simply omitted; a malformed
id or more than 100 ids → 422.
```json
[
  { "exercise_id": "uuid", "date": "2026-06-10",
    "sets": [ { "set_index": 1, "actual_reps": 8, "actual_weight": 135, "completed": true } ] }
]
```

### `GET /api/v1/exercises/records?ids=<uuid,uuid>` → `ExerciseRecord[]`
Per requested exercise, the all-time bests from completed weighted sets:
heaviest weight (ties broken by more reps) and best estimated 1RM
(Epley: `weight × (1 + reps/30)`). Exercises with no weighted sets are omitted;
a malformed id → 422. The client compares this to the just-finished session to
detect PRs, and shows "top lifts".
```json
[
  { "exercise_id": "uuid",
    "max_weight": 185, "max_weight_reps": 1, "max_weight_date": "2026-06-05",
    "best_e1rm": 196.3, "e1rm_weight": 155, "e1rm_reps": 8, "e1rm_date": "2026-06-10" }
]
```

### `GET /api/v1/exercises/progression?ids=<uuid,uuid>&weeks=N` → `ExerciseProgression[]` (contract 1.15.0)
Per requested exercise, the heaviest completed weighted set of each week, for
the Progress trend. One request replaces reading every week's logs. Read-only:
no idempotency key and no revision.

- `ids` follows `/exercises/records`: comma-separated exercise UUIDs, at most
  100. A malformed id or more than 100 ids → 422 `VALIDATION_ERROR` with
  `details.field: "ids"`. Empty `ids` → `[]`. A repeated id is answered once.
- `weeks` defaults to 12 and allows 1 to 52. Anything else (0, 53, a
  non-integer) → 422 `VALIDATION_ERROR` with `details.field: "weeks"`. Unlike
  `/stats/volume`, a value above 52 is refused, not capped.
- The window is the current week and the `N-1` weeks before it. Weeks start on
  Monday, and "the current week" is decided on the server clock, exactly as
  `/stats/volume` decides it.
- The sets are the ones `/exercises/records` reads: completed sets with a
  weight and positive reps, from day logs and from workout sessions that are
  not discarded. Estimates are never returned.
- The heaviest set of a week wins. Equal weight → the set with more reps.
  Equal weight and reps → the earlier date.
- Exercises come back in the order requested, each with `weeks` oldest first.
  A week with no such set has no entry (the series is **not** continuous). An
  exercise with no such set in the window, an unknown id, and an id owned by
  another athlete are omitted. The list is `[]`, never `null`.
- `week_start` is the Monday of the week and `date` is the day the set was
  lifted, both `YYYY-MM-DD`.
```json
[
  { "exercise_id": "uuid",
    "weeks": [
      { "week_start": "2026-08-31", "max_weight": 205, "max_weight_reps": 5, "date": "2026-09-02" }
    ] }
]
```
A server older than 1.15.0 does not have this route and answers 404 without the
JSON error envelope; clients treat that as "not available yet".

### `GET /api/v1/exercises/lift-records?weeks=N` → `LiftRecord[]` (contract 1.27.0)
The best set of **every** strength lift the athlete has done, across planned,
off-plan, and imported workouts. One request answers for the Records page,
Progress, and the finish screen, and can be kept on the device. Read-only: no
idempotency key and no revision. `/exercises/records` and
`/exercises/progression` are unchanged; they match a saved-workout exercise id
only, so they miss planned sets, and sets whose saved workout was edited later.

- `weeks` follows `/exercises/progression`: default 12, 1 to 52, anything else
  → 422 `VALIDATION_ERROR` with `details.field: "weeks"`.
- A set counts when it is completed, is strength and not cardio, and has reps
  or a duration above zero, from day logs and from workout sessions that are
  not discarded. Stretching, checklists, sauna, and sport never appear.
- `kind` is `weight` once the lift has any set with a weight above zero and
  reps; otherwise `reps` when any set has reps; otherwise `time`.
- Better means heavier, then more reps at that weight; or more reps; or
  longer. Equal is not better, so the earliest day keeps the record. Estimates
  are never returned.
- `record`, `previous`, and `other_best` share one shape. `weight` and `reps`
  are set for `weight`, `reps` for `reps`, `duration_seconds` for `time`; the
  rest are `null`. `scheduled_workout_id` is the planned workout the set was
  done in, `null` for an off-plan or imported workout.
- `previous` is the best set from a day before the record's day, the one it
  replaced. `null` means the record is the first mark and beat nothing.
- `other_best` is the best set from any **other** workout, earlier or later,
  or `null`. A client judging a planned workout whose sets may already be
  stored compares with `other_best` when `record.scheduled_workout_id` is that
  workout, and with `record` otherwise.
- `weeks` are the best sets of each week in the window, measured by `kind`,
  oldest first; a week without one is left out. Each is the `record` shape plus
  `week_start` (the Monday).
- Sets of one catalog exercise are one lift, whatever name they were logged
  under. A set with no catalog exercise joins the one its name is used for;
  when that name is used for two, or for none, the name is the lift.
- `name` is the name last logged. Sending `catalog_id` and every one of
  `names` (lower case, at most 20) to `/exercises/sessions` gives the lift's
  history, whose `heaviest` is the `weight` record. `names` leaves out a name
  that another catalog exercise also uses.
- Newest record first, then by name. The list is `[]`, never `null`.
```json
[
  { "name": "Bench Press", "catalog_id": "uuid", "names": ["bench press"], "kind": "weight",
    "record": { "weight": 190, "reps": 3, "duration_seconds": null, "date": "2026-12-08", "scheduled_workout_id": "uuid" },
    "previous": { "weight": 185, "reps": 5, "duration_seconds": null, "date": "2026-12-01", "scheduled_workout_id": null },
    "other_best": { "weight": 185, "reps": 5, "duration_seconds": null, "date": "2026-12-01", "scheduled_workout_id": null },
    "weeks": [ { "week_start": "2026-12-07", "weight": 190, "reps": 3, "duration_seconds": null, "date": "2026-12-08", "scheduled_workout_id": "uuid" } ] }
]
```
A server older than 1.27.0 does not have this route and answers 404 without the
JSON error envelope; clients treat that as "not available yet".

### `GET /api/v1/exercises/sessions` → `ExerciseSessionsPage` (contract 1.18.0)
One lift's past sessions, newest first, for the exercise history page. Unlike
`/exercises/history`, `/exercises/records`, and `/exercises/progression`, this
route also reads planned (program) workouts, whose sets carry no saved-workout
exercise id. Read-only: no idempotency key and no revision.

Query:

- The lift is named by `exercise_id` (a saved-workout exercise UUID),
  `catalog_id` (an exercise catalog UUID), `name`, or any mix. At least one is
  required → otherwise 422 `VALIDATION_ERROR` with
  `details.field: "exercise_id"`. A malformed UUID → 422 naming its field.
  `name` is trimmed, matched without case against the name stored with each
  set, and at most 200 characters → otherwise 422 with `details.field: "name"`.
  Since contract 1.27.0 `name` may be sent up to 20 times and a set matches any
  of them; more → 422 with `details.field: "name"`. An older server reads the
  first one only.
- A set belongs to the lift when it matches **any** identity given: its
  `exercise_id` is the one sent; its saved-workout exercise or its planned set
  points at `catalog_id`; or its stored name equals a `name`. Clients send every
  identity they hold so planned work, off-plan work, and imported history
  appear together.
- `limit` is the number of days per page: default 20, 1 to 50. Anything else →
  422 with `details.field: "limit"`.
- `before` (`YYYY-MM-DD`, optional) keeps days strictly earlier than it. A
  malformed date → 422 with `details.field: "before"`.

Response:

```json
{
  "sessions": [
    { "date": "2026-09-05",
      "sets": [ { "actual_reps": 5, "actual_weight": 205, "duration_seconds": null } ] }
  ],
  "next_before": "2026-09-05",
  "heaviest": { "date": "2026-09-05", "weight": 205, "reps": 5 }
}
```

- One entry per calendar day the lift was performed, newest first. A day with
  more than one workout is one entry. `sets` are the completed sets only, in
  the order they were logged, from day logs and from workout sessions that are
  not discarded; a day with no completed set of the lift has no entry.
  `actual_reps`, `actual_weight`, and `duration_seconds` are each `null` when
  the set has none (a bodyweight set has no weight; a timed hold has only a
  duration).
- `next_before` is the value to send as `before` for the next page, and `null`
  on the last page. `sessions` is `[]`, never `null`.
- `heaviest` is the heaviest completed set with a weight and positive reps in
  the lift's **whole** history, not only this page: equal weight → more reps,
  then the earlier date. It is `null` when the lift has no such set. It is a
  set the athlete lifted, never an estimate.
- An unknown lift, and an id owned by another athlete, return the empty page:
  `{ "sessions": [], "next_before": null, "heaviest": null }`.

A server older than 1.18.0 does not have this route and answers 404 without the
JSON error envelope; clients treat that as "not available yet".

---

## Weekly plan

### `GET /api/v1/plan?from=YYYY-MM-DD&to=YYYY-MM-DD`
Response 200 (window defaults to today ±4 weeks; applies to overrides only):
```json
{
  "weekly":    [ { "weekday": 1, "template_id": "uuid|null", "rest": false } ],
  "overrides": [ { "date": "2026-06-15", "template_id": null, "rest": true } ]
}
```
- `weekday` is ISO: 1=Monday … 7=Sunday. Missing weekday = unplanned.
- **Effective plan for a date = override ?? weekly[isoWeekday] — resolved
  CLIENT-side.** The API stores, never resolves.
- `rest: true` ⇔ `template_id: null` (enforced, 422).

### `PUT /api/v1/plan/weekly`
Body `{ "days": [{weekday, template_id|null, rest}] }` — **full replace**,
sparse allowed. Duplicate weekdays → 422; foreign/unknown template → 404.
Response 200 echoes the stored plan.

### `PUT /api/v1/plan/overrides/{date}` → 204
Body `{ "template_id": "uuid|null", "rest": bool }` — upsert one-day override.

### `DELETE /api/v1/plan/overrides/{date}` → 204 (404 if no override)
Date falls back to the recurring weekly plan.

---

## Stats

### `GET /api/v1/stats` (alias `/stats/summary`)
Response 200:
```json
{ "current_streak": 0, "longest_streak": 0, "weekly_goal": 5, "total_workouts": 0 }
```

**Counting semantics:** `rest`-type day logs are logged intent, not workouts.
They are excluded from `this_week.completed`, the week streak, the day
streak, and `total_workouts` (this matches the client mock's behavior). A sport
activity contributes its local date to `this_week.completed` and the week streak,
at most once per date, but is not included in `total_workouts`.
For goal-based training, the participation streak counts consecutive finalized
scheduled opportunities with participation. Incomplete and completed outcomes
count; a finalized missed opportunity without off-plan participation resets it.
Rest and unscheduled dates are skipped rather than breaking the streak, and an
unfinalized current opportunity does not yet extend or reset it.

### `GET /api/v1/stats/distribution`
Response 200 — **wraps the array under a `types` key**:
```json
{ "types": [ { "type_id": "upper", "count": 3, "subtypes": [{ "subtype_id": "hypertrophy", "count": 3 }] } ] }
```
`types` may be `null` for a new user. The client must unwrap and coerce:
```ts
const safe = Array.isArray(resp?.types) ? resp.types : [];
```

### `GET /api/v1/stats/volume?weeks=N` → `WeeklyVolume[]`
Total lifted volume (Σ `actual_weight × actual_reps` over completed sets) per
week for the last `N` weeks (default 8, max 52, `N<1` → 422), **oldest first**.
The series is **continuous** — weeks with no logged volume are returned as `0`,
so the chart has no gaps. `week_start` is the Monday of each week.
```json
[ { "week_start": "2026-06-08", "volume": 0 }, { "week_start": "2026-06-15", "volume": 5400 } ]
```

> ⚠️ Drift gotcha: WorkoutSplit.tsx originally crashed on `.reduce` because the
> hook assigned the whole `{types: [...]}` object to a `TypeDistribution[]`
> state and the runtime threw. `scripts/smoke.sh` step 4 asserts this shape.

---

## Body weight

### `POST /api/v1/body/weight`
Body:
```json
{ "date": "YYYY-MM-DD", "weight": 180.0, "unit": "lb" | "kg" }
```
Validator: `weight gt=0`, `unit oneof=lb kg`.

### `GET /api/v1/body/weight` → `BodyWeight[]` (may be `null`; same coercion rule).
### `DELETE /api/v1/body/weight/{id}` → 204.

---

## Nutrition

Nutrition is the athlete's own daily totals and the daily target they chose.
GymPulse stores totals only: no food, meal, or portion data, and it never
computes or changes a target. All dates are the athlete's local calendar dates
in their saved training-profile timezone; the two `PUT` routes and `GET
/api/v1/nutrition/target` return the shared `404 NOT_FOUND` for an athlete
with no training profile, while the range read does not need one. Both mutations require
`Idempotency-Key` equal to `operation_key`; an identical retry replays the
original status and body, and a changed payload returns `409
IDEMPOTENCY_CONFLICT`. Energy is whole kilocalories (0–20,000); macros are
grams with at most one decimal (0–2,000). Validation failures are `422` with
`details.field` naming the offending field.

### `PUT /api/v1/nutrition/days/{date}`

Saves, replaces, or removes the athlete's totals for one date. `date` is
`YYYY-MM-DD` and may not be after the athlete's local today.

```json
{
  "energy_kcal": 2150,
  "protein_g": 162.5,
  "carbs_g": 230,
  "fat_g": 70,
  "source": "manual",
  "expected_revision": 0,
  "operation_key": "nutrition-day:2026-10-25:<uuid>"
}
```

Every value is optional. `source` is `manual` (default when omitted) or
`apple_health`. A stored day may also carry `source: "foods"`, meaning its
totals are the sum of its food entries (see "Food logging"); clients never send
that value.

An **athlete save** (`manual`) carries `expected_revision`: `0` when no entry
exists for the date, otherwise the stored revision. A stale value returns `409
REVISION_CONFLICT` with the stored day under `resource` (`actual_revision` is
`0` when the day no longer exists). A save over an `apple_health` day converts
it to `manual`. A save with all four values absent removes the day and returns
`204`; with no day to remove it also returns `204` and writes nothing. Removal
carries `expected_revision` like any athlete save.

A **Health save** (`apple_health`) carries no `expected_revision` (one that is
sent is ignored) and must carry at least one value. It creates the day or
replaces an existing `apple_health` day. Over a `manual` or `foods` day it
returns the stored day unchanged with `200` and writes nothing: the athlete's
entry wins.

A **typed save or remove on a `foods` day** is refused with `409
DAY_HAS_FOOD_ENTRIES` and the stored day under `resource`; change or remove the
entries instead (`POST /days/{date}/entries` with `quick_add` adds typed totals
beside them).

Response `201` on create, `200` on replace or on an ignored Health save:

```json
{
  "id": "<uuid>", "date": "2026-10-25",
  "energy_kcal": 2150, "protein_g": 162.5, "carbs_g": 230, "fat_g": 70,
  "source": "manual", "revision": 1,
  "logged_at": "<RFC3339>", "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

Absent values are omitted from the response. Saving never changes body weight,
participation, workouts, records, or volume.

### `GET /api/v1/nutrition/days?from=YYYY-MM-DD&to=YYYY-MM-DD`

Response `200`: `{ "days": [NutritionDay], "targets": [NutritionTarget] }`.
`days` holds the owned days inside the inclusive range (at most 366 days),
oldest first. `targets` holds the target in effect on `from` (the latest
`effective_from` on or before it, if any) plus every target whose
`effective_from` falls inside the range, oldest first, so a client resolves each
day's target as the latest `effective_from` on or before that day. Both are
`[]` when empty.

### `GET /api/v1/nutrition/target`

Response `200` is the target in effect on the athlete's local today. No saved
target returns the shared `404 NOT_FOUND`.

```json
{
  "id": "<uuid>", "effective_from": "2026-10-25",
  "protein_g": 150, "energy_kcal": null, "carbs_g": null, "fat_g": null,
  "revision": 1, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

Optional target values are always present and `null` when unset.

### `PUT /api/v1/nutrition/target`

```json
{
  "effective_from": "2026-10-25",
  "protein_g": 150,
  "energy_kcal": 2200,
  "carbs_g": null,
  "fat_g": null,
  "expected_revision": 0,
  "operation_key": "nutrition-target:<uuid>"
}
```

`protein_g` is required and greater than zero; `energy_kcal` (1–20,000),
`carbs_g`, and `fat_g` are optional. `effective_from` defaults to the athlete's
local today and may not be in the future. `expected_revision` is the current
target's revision, `0` when none exists; a stale value returns `409
REVISION_CONFLICT` with the current target under `resource`. Saving for an
`effective_from` that already has a target replaces that row; a different date
adds one and earlier targets are kept for the days they covered. Values
identical to the current target with the same `effective_from` return it
unchanged.

Response `201` on create, `200` on replace or unchanged; the body is the saved
target.

---

## Food logging

Food logging adds foods to a day. Facts come from USDA FoodData Central first
and Open Food Facts when a barcode is not found there; the API makes those
calls with server-held credentials and keeps a copy of every food it returns in
a shared catalog, so repeat lookups never leave GymPulse. A food the athlete
creates from a label is private (`source: "own"`). Every entry stores the values
it was logged with; a day's totals (`nutrition_days`, `source: "foods"`) are the
sum of its entries and are rewritten in the same transaction as every entry
change. Mutations require `Idempotency-Key` equal to `operation_key` (the header
alone on body-less deletes); a verbatim retry replays the original status and
body. Dates follow "Nutrition": local calendar dates, never after local today.
Search and barcode lookups are limited to 60 per athlete per minute (`429
RATE_LIMITED`).

### `Food`

```json
{
  "id": "<uuid>", "source": "usda",
  "name": "Greek yogurt, plain, nonfat", "brand": "Kirkland Signature",
  "barcode": "0096619123452",
  "servings": [{ "label": "1 container (170 g)", "grams": 170 }, { "label": "100 g", "grams": 100 }],
  "per_100g": { "energy_kcal": 59, "protein_g": 10.2, "carbs_g": 3.6, "fat_g": 0.4 },
  "attribution": null, "revision": null, "archived": false
}
```

`source` is `usda`, `open_food_facts`, or `own`. Nullable keys are always
present. `servings` always includes `100 g`. `attribution` is set only for Open
Food Facts (`{ "name": "Open Food Facts", "url": "https://world.openfoodfacts.org/product/<code>", "license": "ODbL" }`)
and must be shown wherever that food is displayed. `revision` and `archived`
are set only for `own` foods. `barcode` is the 13-digit form when the GTIN fits
it, otherwise 14 digits.

### `GET /api/v1/nutrition/foods/search?q=<text>&limit=25`

`q` is 2–100 characters; `limit` is 1–25 (default 25). Response `200`:
`{ "foods": [Food], "incomplete": false }`. The athlete's own foods come first,
then USDA matches in source order, then catalog foods, de-duplicated. `foods`
is `[]` when nothing matches. `incomplete: true` means USDA could not be asked
(no key, timeout, `429`, `5xx`) and only stored foods are listed.

### `GET /api/v1/nutrition/foods/barcode/{code}`

`code` is 8, 12, 13, or 14 digits (spaces and hyphens allowed) with a valid GS1
check digit, otherwise `422` on `code`. Equivalent forms match the same product.
Order: the athlete's own food with that barcode → catalog → USDA (Branded,
exact GTIN match) → Open Food Facts. Response `200 Food`. `404 NOT_FOUND` when
no source has a usable product; a miss is remembered for seven days. When the
Open Food Facts budget (shared by every athlete, 12 reads a minute) is spent
before the code could be asked, the `404` carries
`details.retry_after_seconds` and nothing is remembered.

### `GET /api/v1/nutrition/foods/recent`

Response `200`: `{ "foods": [RecentFood] }`, up to 20 foods logged in the last
30 days, most often then most recently first, `[]` when none. Quick adds are
excluded.

```json
{ "food": { "...": "Food" }, "last_serving": { "label": "1 container (170 g)", "grams": 170 }, "last_amount": 1.5, "times_logged": 6, "last_logged_at": "<RFC3339>" }
```

### `POST /api/v1/nutrition/foods` → `201 Food`

Creates a private food from a label, typed per serving.

```json
{
  "name": "Whey isolate", "brand": "Acme", "barcode": "096619123452",
  "serving": { "label": "1 scoop", "grams": 30 },
  "energy_kcal": 120, "protein_g": 24, "carbs_g": 3, "fat_g": 1.5,
  "operation_key": "user-food:<uuid>"
}
```

`name` 1–200, `brand` ≤ 120 (optional), `barcode` optional (same rules as the
lookup; `422` on `barcode`), serving label 1–60, serving grams 0–5,000 with one
decimal, `energy_kcal` 0–20,000, macros 0–2,000 with one decimal. The response
is a `Food` with `source: "own"`, `revision: 1`, the typed serving plus `100 g`,
and `per_100g` derived from the label.

### `PUT /api/v1/nutrition/foods/{id}` → `200 Food`

Same body plus `expected_revision` (the food's current revision, ≥ 1). Stale →
`409 REVISION_CONFLICT` with the food under `resource`. Existing entries keep
the values they were logged with.

### `DELETE /api/v1/nutrition/foods/{id}?expected_revision=<n>` → `204`

Archives the food (`Idempotency-Key` header is the operation key). An archived
food no longer appears in search or barcode lookups and cannot start a new
entry, but existing entries and recents still resolve it. Unknown, foreign, and
malformed ids are the shared `404`.

### `GET /api/v1/nutrition/days/{date}/entries`

Response `200`: `{ "day": NutritionDay | null, "entries": [FoodEntry] }`,
entries oldest first, `[]` when none.

```json
{
  "id": "<uuid>", "date": "2026-10-27", "kind": "food",
  "food": { "id": "<uuid>", "source": "usda", "name": "Greek yogurt, plain, nonfat", "brand": "Kirkland Signature" },
  "serving": { "label": "1 container (170 g)", "grams": 170 }, "amount": 1.5,
  "energy_kcal": 150, "protein_g": 26, "carbs_g": 9.2, "fat_g": 1,
  "section": "breakfast",
  "revision": 1, "logged_at": "<RFC3339>", "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

`section` (contract 1.8.0, additive) is the day heading the athlete put the
entry under: `breakfast`, `lunch`, `dinner`, `snacks`, or `null` for none. It
is always present. A heading is a label only: it changes no value and no total,
carries no time or target, and the API never infers one. Entries logged before
1.8.0 or by an older client have `null`. Entries are still listed oldest first;
grouping is the client's.

A `quick_add` entry has `food`, `serving`, and `amount` null and omits absent
values. Entry values are `per_100g × grams × amount / 100`, energy rounded to a
whole kcal and macros to one decimal.

### `POST /api/v1/nutrition/days/{date}/entries` → `201`

```json
{ "food": { "id": "<uuid>" }, "serving": { "label": "1 container (170 g)", "grams": 170 }, "amount": 1.5, "operation_key": "food-entry:<uuid>" }
```

or `{ "quick_add": { "energy_kcal": 600, "protein_g": 40 }, "operation_key": "..." }`.
Exactly one of `food` or `quick_add`. With `food`, `serving` must be one of the
food's servings or a grams-only serving `{ "label": "<n> g", "grams": n }`, and
`amount` is 0.1–50 with at most two decimals. `quick_add` needs at least one
value and follows the day-total bounds. `logged_at` is optional (default now).
Optional `section` (contract 1.8.0) puts the entry, food or quick add, under
one of the four headings; absent or `null` means none, and any other value is
`422` on `section`. An unknown, foreign, or archived food is the shared `404`.

Response: `{ "entry": FoodEntry, "day": NutritionDay, "converted": [FoodEntry] }`.
When the date already held typed totals (`manual` or `apple_health`) and no
entries, those totals become one `quick_add` entry, returned under `converted`,
so nothing the athlete saved disappears. `day.source` is `foods` from then on
and its `revision` advances on every entry change.

### `PUT /api/v1/nutrition/entries/{id}` → `200`

`{ "serving": {...}, "amount": 2, "expected_revision": 1, "operation_key": "..." }`
for a food entry (values are recomputed from the food's current facts), or
`{ "quick_add": {...}, "expected_revision": 1, "operation_key": "..." }` for a
quick add. Mixing the shapes is `422`. Stale → `409 REVISION_CONFLICT` with the
entry under `resource`. Response `{ "entry": FoodEntry, "day": NutritionDay }`.

The entry keeps its `section`; this route neither reads nor changes it.

### `PUT /api/v1/nutrition/entries/{id}/section` → `200` (contract 1.8.0)

`{ "section": "lunch", "expected_revision": 2, "operation_key": "..." }` moves
the entry under another heading; `"section": null` removes the heading. Only
`section`, `revision`, and `updated_at` change: unlike the route above, the
entry's serving, amount, and values are not recomputed, and the day's totals
and revision are untouched. Stale → `409 REVISION_CONFLICT` with the entry
under `resource`; an unknown heading is `422` on `section`; unknown, foreign,
and malformed ids are the shared `404`. Response
`{ "entry": FoodEntry, "day": NutritionDay }` with the day as it stands.

### `DELETE /api/v1/nutrition/entries/{id}?expected_revision=<n>` → `200`

`Idempotency-Key` header is the operation key. Response `{ "day": NutritionDay | null }`;
`day` is `null` when the last entry was removed and the day's totals with it.

### Codes

`VALIDATION_ERROR` (`details.field` ∈ `q`, `limit`, `code`, `date`, `name`,
`brand`, `barcode`, `serving`, `amount`, `food`, `quick_add`, `energy_kcal`,
`protein_g`, `carbs_g`, `fat_g`, `section`, `expected_revision`,
`operation_key`, `Idempotency-Key`), `NOT_FOUND`, `IDEMPOTENCY_CONFLICT`,
`REVISION_CONFLICT`, `DAY_HAS_FOOD_ENTRIES` (on `PUT /days/{date}` only), `RATE_LIMITED`.

### Configuration

`USDA_FDC_API_KEY` (free key from FoodData Central; empty means degraded,
catalog-only search and a startup warning in staging and production),
`FOOD_SOURCE_USER_AGENT` (identifying agent Open Food Facts requires; defaults
to `GymPulse/1.0 (...)`), `USDA_FDC_BASE_URL` and `OPEN_FOOD_FACTS_BASE_URL`
(test and staging overrides). Keys never appear in logs or responses.

## Saved meals

Saved meals (contract 1.8.0, additive) let an athlete save foods they log
together as a named meal and log it again in one request. A meal is only a
name and an ordered list of foods, each with a serving and an amount. It stores
no energy or macro values: `items[].energy_kcal` and the other three, and
`totals`, are computed on every read from each food's current facts. GymPulse
supplies, suggests, and shares no meals. Logging a meal creates one ordinary
`FoodEntry` per item; the entries carry no link to the meal, so the entry
routes under "Food logging" apply to them unchanged and changing or deleting a
meal never changes a day already logged. Older clients never call these routes.
Mutations require `Idempotency-Key` equal to `operation_key` (the header alone
on the body-less delete); a verbatim retry replays the original status and body.

### `SavedMeal`

```json
{
  "id": "<uuid>", "name": "Usual breakfast", "section": "breakfast",
  "items": [
    {
      "food": { "...": "Food" },
      "serving": { "label": "1 cup (81 g)", "grams": 81 }, "amount": 1,
      "available": true,
      "energy_kcal": 307, "protein_g": 10.7, "carbs_g": 54.8, "fat_g": 5.3
    }
  ],
  "totals": { "energy_kcal": 307, "protein_g": 10.7, "carbs_g": 54.8, "fat_g": 5.3 },
  "revision": 1, "last_logged_at": null,
  "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

`items` has 1–20 entries in the saved order and each carries the full `Food`
(including `attribution` for Open Food Facts, and `archived: true` for an own
food archived after it was added). Item values are `per_100g × grams × amount /
100`, energy to a whole kcal and macros to one decimal, the same rule as an
entry; `totals` is their sum. When a food's current facts cannot be shown the
item has `available: false` and omits its four values, and `totals` is `null`.
`section` is the day heading the meal remembers (`breakfast`, `lunch`,
`dinner`, `snacks`, or `null`); its entries are logged under it unless the log
names another. `revision` advances when the name, heading, or items change;
logging the meal sets `last_logged_at` and does not advance it.

A saved item keeps its serving's label and weight. On every read and on a log
as saved, the label is matched to the food's current servings and the food's
own weight is used, so the list and the log always agree and a serving the
athlete re-weighed ("1 scoop" from 30 g to 32 g) follows the food. When the
food no longer has a serving with that label, the saved label and weight are
used as they are. `items[].serving` is the serving that will be logged.

### `GET /api/v1/nutrition/meals`

Response `200`: `{ "meals": [SavedMeal] }`, most recently logged first, then
most recently saved; `[]` when none. At most 50.

### `POST /api/v1/nutrition/meals` → `201 SavedMeal`

```json
{
  "name": "Usual breakfast", "section": "breakfast",
  "items": [
    { "food": { "id": "<uuid>" }, "serving": { "label": "1 cup (81 g)", "grams": 81 }, "amount": 1 }
  ],
  "operation_key": "saved-meal:<uuid>"
}
```

`name` is trimmed, 1–60 characters, and unique among the athlete's saved meals
ignoring case (`422` on `name`). `items` holds 1–20 foods. Each item needs a
`food.id` from search, barcode, recent, or create; a `serving` that is one of
the food's servings or a grams-only serving `{ "label": "<n> g", "grams": n }`
with `grams` 0.1–5,000; and an `amount` of 0.1–50 with at most two decimals.
Serving weights are stored to one decimal. The same food and serving may
appear once (compared after that rounding); the same food with two different
servings is allowed.
Optional `section` is one of the four headings; absent or `null` means the
meal remembers none (`422` on `section` otherwise). `expected_revision` must
be absent. A fault in one item is `422` with
`details.field: "items"` and `details.index` set to the item's zero-based
position; a food that is unknown, another athlete's, or archived gets one
shared message. An athlete may hold 50 saved meals; one more is
`409 SAVED_MEAL_LIMIT_REACHED` with `details.limit: 50`.

### `PUT /api/v1/nutrition/meals/{id}` → `200 SavedMeal`

Same body plus `expected_revision` (the meal's current revision, ≥ 1). Replaces
the name, the heading (absent clears it), and the whole item list. Stale → `409 REVISION_CONFLICT` with the
stored meal under `resource`. A food the meal already holds may stay after the
athlete archives it; an archived food cannot be added. Unknown, foreign, and
malformed ids are the shared `404`.

### `DELETE /api/v1/nutrition/meals/{id}?expected_revision=<n>` → `204`

Deletes the meal (`Idempotency-Key` header is the operation key). Entries it
logged stay on their days. Stale → `409 REVISION_CONFLICT`; unknown, foreign,
and malformed ids are the shared `404`.

### `POST /api/v1/nutrition/days/{date}/meal-logs` → `201`

```json
{ "meal": { "id": "<uuid>" }, "operation_key": "meal-log:<uuid>" }
```

Logs the saved meal to `date` (a local calendar date, never after local today)
as one food entry per item, in item order, each with the food's facts at that
moment. All entries and the day's totals change in one transaction, or nothing
changes. Optional `items` (same shape and rules as on save) replaces the saved
items for this log only, for a different amount or a food left out, and never
changes the saved meal; an archived own food is accepted only when the saved
meal holds it. Override servings are new input and must match the food's
current servings exactly, as on save. Optional `section` puts every entry of
this log under that heading; absent or `null` uses the meal's own heading, or
none when it has none. `logged_at` is optional (default now).

Response: `{ "entries": [FoodEntry], "day": NutritionDay, "converted": [FoodEntry] }`.
`converted` follows `POST /days/{date}/entries`: typed totals already on the
date (`manual` or `apple_health`, no entries) become one `quick_add` entry
first. An item that cannot be logged is `422` on `items` with `details.index`
and nothing is logged. An unknown or foreign meal is the shared `404`. To undo
a log, delete the returned entries with `DELETE /entries/{id}`.

### Codes

`VALIDATION_ERROR` (`details.field` ∈ `name`, `section`, `items` (with
`details.index` when one item is at fault), `date`, `meal`, `expected_revision`,
`operation_key`, `Idempotency-Key`), `NOT_FOUND`, `IDEMPOTENCY_CONFLICT`,
`REVISION_CONFLICT`, `SAVED_MEAL_LIMIT_REACHED`.

---

## Meal prep

Meal prep (contract 1.31.0, additive) lets an athlete plan to cook a saved
meal in a batch, see what to buy for the batches not cooked yet, and log one
portion at a time while the service counts what is left. A batch is a copy of
a saved meal's name, heading, and items taken when the batch is added, plus a
number of portions; changing or deleting the meal afterwards never changes the
batch. Like a saved meal it stores no energy or macro values: every value is
computed on each read from the foods' current facts. GymPulse supplies no
batches and plans no days. Logging a portion creates one ordinary `FoodEntry`
per item; the entries carry no link to the batch, so the entry routes under
"Food logging" apply to them unchanged and changing or removing a batch never
changes a day already logged. A server older than 1.31.0 has none of these
routes (`404` without the error envelope); a client calls them only when
`X-GymPulse-Contract` is 1.31.0 or later. Mutations require `Idempotency-Key`
equal to `operation_key` (the header alone on the body-less delete); a
verbatim retry replays the original status and body.

### `PrepBatch`

```json
{
  "id": "<uuid>", "name": "Chicken and rice", "section": "lunch",
  "state": "to_cook", "portions": 5, "portions_left": 5,
  "cooked_at": null, "finished_at": null, "note": null,
  "source_meal_id": "<uuid>",
  "items": [
    {
      "food": { "...": "Food" },
      "serving": { "label": "100 g", "grams": 100 }, "amount": 1.5,
      "available": true,
      "energy_kcal": 248, "protein_g": 46.5, "carbs_g": 0, "fat_g": 5.4,
      "batch_amount": 7.5, "batch_grams": 750
    }
  ],
  "totals": { "energy_kcal": 248, "protein_g": 46.5, "carbs_g": 0, "fat_g": 5.4 },
  "revision": 1, "created_at": "<RFC3339>", "updated_at": "<RFC3339>"
}
```

`state` follows the data and is never sent: `to_cook` while `cooked_at` is
`null`, `ready` once cooked with `portions_left` above 0, `finished` once
cooked with `portions_left` 0 (`finished_at` is set exactly then). `portions`
is 1–30; `portions_left` is 0 to `portions` and equals `portions` while the
batch is still to cook. `items` (1–20, the meal's order) and `totals` describe
**one portion** and follow the `SavedMeal` item rules, including
`available: false` with no values and `totals: null` when a food's facts
cannot be shown, and the serving matched by label to the food's current
servings. `batch_amount` is `amount × portions` (two decimals) and
`batch_grams` is `serving.grams × amount × portions` (one decimal): what the
whole batch needs. `section` is the heading copied from the meal (or `null`),
`note` is the athlete's own text (or `null`), and `source_meal_id` is the meal
the batch was made from, `null` once that meal is deleted. `revision` advances
on every change to the batch, a logged portion included.

### `GET /api/v1/nutrition/prep`

```json
{
  "to_cook": [PrepBatch], "ready": [PrepBatch], "finished": [PrepBatch],
  "shopping": [
    { "food": { "...": "Food" }, "grams": 750,
      "serving": { "label": "100 g", "grams": 100 }, "servings": 7.5 }
  ],
  "drafts": { "enabled": false, "request": false, "limit": 0, "remaining_today": 0, "resets_at": null }
}
```

`to_cook` and `ready` are oldest first; `finished` holds the 10 most recently
finished, newest first (older ones are kept and exported, only not listed).
Every list is `[]` when empty, never `null`. `shopping` is what the batches in
`to_cook` need, one line per food, ordered by food name: `grams` is the sum of
`batch_grams` (one decimal). `serving` and `servings` (the sum of
`batch_amount`, two decimals) are present only when every item of that food
uses one serving; otherwise the line has `grams` alone. Cooked batches add
nothing to `shopping`. `drafts` says whether this server builds prep drafts;
in 1.31.0 it is always the value above, and from 1.32.0 it is the
`DraftsOffer` under "Prep drafts".

### `POST /api/v1/nutrition/prep/batches` → `201 PrepBatch`

```json
{ "meal": { "id": "<uuid>" }, "portions": 5, "note": "Freeze two", "operation_key": "prep-batch:<uuid>" }
```

Adds a batch of the athlete's saved meal `meal.id`, to cook, with every
portion left. `portions` is a whole number 1–30. Optional `note` is trimmed,
at most 600 characters; blank or `null` stores none. An unknown or foreign
meal is the shared `404`. An athlete may hold 20 batches that are not
finished; one more is `409 PREP_BATCH_LIMIT_REACHED` with `details.limit: 20`.

### `PUT /api/v1/nutrition/prep/batches/{id}` → `200 PrepBatch`

```json
{ "cooked": true, "expected_revision": 1, "operation_key": "prep-batch:<uuid>" }
```

Changes only the fields sent; at least one of `cooked`, `portions`,
`portions_left`, `note` is required (`422` on `cooked` otherwise), with
`expected_revision` (the batch's current revision, ≥ 1). They apply in this
order:

- `cooked: true` marks a batch that is to cook as cooked, with every portion
  left. `cooked: false` puts a cooked or finished batch back to cook: the
  cooked and finished times clear and every portion is left again. Sending the
  value the batch already has changes nothing by itself.
- `portions` (1–30) is accepted only while the batch is still to cook (after
  `cooked` is applied) and sets `portions_left` to the same number; on a
  cooked batch it is `422` on `portions`.
- `portions_left` (0 to `portions`) is accepted only once the batch is cooked;
  `0` finishes it and a value above 0 on a finished batch brings it back to
  `ready`. On a batch to cook, or out of range, it is `422` on
  `portions_left`.
- `note` replaces the note; `null` or blank clears it. An absent `note` keeps
  the note.

A change that brings a finished batch back counts against the limit of 20
(`409 PREP_BATCH_LIMIT_REACHED`). Stale → `409 REVISION_CONFLICT` with the
stored batch under `resource`. Unknown, foreign, and malformed ids are the
shared `404`. A batch's name, heading, and items cannot be changed: remove it
and add another.

### `DELETE /api/v1/nutrition/prep/batches/{id}?expected_revision=<n>` → `204`

Removes the batch in any state (`Idempotency-Key` header is the operation
key). Entries its portions logged stay on their days. Stale →
`409 REVISION_CONFLICT`; unknown, foreign, and malformed ids are the shared
`404`.

### `POST /api/v1/nutrition/days/{date}/prep-logs` → `201`

```json
{ "batch": { "id": "<uuid>" }, "operation_key": "prep-log:<uuid>" }
```

Logs **one portion** of the batch to `date` (a local calendar date, never
after local today) as one food entry per item, in item order, each with the
food's facts at that moment, and lowers `portions_left` by one. The entries,
the day's totals, and the batch change in one transaction, or nothing changes.
A batch still to cook is marked cooked by its first log. The portion that
takes `portions_left` to 0 finishes the batch. A log against a batch with
none left is still accepted: the entries are logged and `portions_left` stays
0, never below. Optional `section` puts every entry of this log under that
heading; absent or `null` uses the batch's own heading, or none when it has
none. `logged_at` is optional (default now). The request carries no items: a
portion is logged as the batch holds it, and the returned entries can be
changed with the entry routes.

Response: `{ "entries": [FoodEntry], "day": NutritionDay, "converted": [FoodEntry], "batch": PrepBatch }`.
`converted` follows `POST /days/{date}/entries`: typed totals already on the
date (`manual` or `apple_health`, no entries) become one `quick_add` entry
first; `[]` otherwise. `batch` is the batch after the log. An item whose food
cannot be logged is `422` on `items` with `details.index` and nothing is
logged or counted. An unknown or foreign batch is the shared `404`. To undo a
log, delete the returned entries with `DELETE /entries/{id}` and set
`portions_left` back with `PUT /prep/batches/{id}`; the service does not link
the two.

### Codes

`VALIDATION_ERROR` (`details.field` ∈ `meal`, `portions`, `portions_left`,
`cooked`, `note`, `batch`, `section`, `items` (with `details.index`), `date`,
`expected_revision`, `operation_key`, `Idempotency-Key`), `NOT_FOUND`,
`IDEMPOTENCY_CONFLICT`, `REVISION_CONFLICT`, `PREP_BATCH_LIMIT_REACHED`.

### Prep drafts

Prep drafts (contract 1.32.0, additive) build a proposed prep for the
athlete's own daily target: one meal for each heading asked for, each sized to
that heading's share of the day, with what to buy. A draft is a proposal: the
route stores nothing, and nothing is saved until the athlete accepts it. A
server older than 1.32.0 has neither route (`404` without the error
envelope); a client calls them only when `X-GymPulse-Contract` is 1.32.0 or
later.

**Who writes a draft.** Two writers exist. `claude` is a model provider the
server calls only when it is turned on (`PREP_DRAFT_PROVIDER=claude` with
`ANTHROPIC_API_KEY`);
it chooses the foods, names the meal, and writes the cooking note. `engine` is
the service's own rule set, the one behind the macro calculator's meal
templates; it is the writer when no provider is configured and the stand-in
whenever the provider cannot be used. **Every number in a draft is computed by
the service** from the food catalog, whoever wrote it: the provider proposes
foods and rough weights, and the service sets the weights, computes every
value, and keeps a proposed meal only when it lands within one tenth of its
heading's calories and protein. Text from the provider that states a
nutrition number, or holds a link, is not returned. A draft is never refused
because the provider failed: the same request returns the engine's draft with
`fallback_reason` set.

**What leaves the server.** A request to the provider carries the number of
days, each heading's share (calories, protein, carbohydrate, fat), the
preferred foods, the exclusions, the athlete's `request` text, and the pantry
(public food facts). It never carries the athlete's identity, body
measurements, age, sex, goal, history, logged food, saved meals, own foods, or
any health data. `request` is sent to the provider and then discarded: the
service neither stores nor logs it.

#### `DraftsOffer`

The `drafts` object on `GET /api/v1/nutrition/prep` and on every draft:

| Field | Type | Meaning |
|---|---|---|
| `enabled` | bool | this server builds prep drafts (always `true` from 1.32.0) |
| `request` | bool | a `request` in words can be used by the next draft: a provider is configured and today's limit is not reached |
| `limit` | int | drafts the provider may write for the athlete in one local day; `0` when the engine is the only writer |
| `remaining_today` | int | of `limit`, how many are left today; `0` when the engine is the only writer |
| `resets_at` | RFC3339 \| null | the athlete's next local midnight, present only when a provider is configured and `remaining_today` is `0` |

Only a draft with at least one meal from the provider counts against the day;
a provider failure, and every engine draft, does not. With `remaining_today`
at `0` drafts keep working: the engine writes them.

#### `POST /api/v1/nutrition/prep/drafts` → `200 Draft`

```json
{
  "days": 5,
  "sections": ["lunch", "dinner"],
  "preferred_proteins": ["chicken_breast"],
  "preferred_carbs": ["white_rice"],
  "exclusions": ["dairy"],
  "request": "nothing spicy, I only have a rice cooker",
  "variant": 0
}
```

| Field | Type | Rule |
|---|---|---|
| `days` | int | required, 1 to 7; every meal is drafted with this many portions |
| `sections` | string[] | required, 1 to 4 of `breakfast`, `lunch`, `dinner`, `snacks`, each at most once |
| `preferred_proteins` | string[] | optional, at most 20; selectable food ids with role `protein` from `GET /api/v1/nutrition/calculator/options` |
| `preferred_carbs` | string[] | optional, at most 20; selectable food ids with role `carb` |
| `exclusions` | string[] | optional; the calculator's exclusion tags (`rice`, `dairy`, `nuts`, `gluten`, `eggs`, `red_meat`) |
| `request` | string | optional, at most 200 characters after trimming; used only by the provider |
| `variant` | int | optional, 0 to 99, default 0; another number asks for another draft of the same request |

The route takes no `Idempotency-Key`: it stores nothing. It allows 12
requests per athlete per minute (`429 RATE_LIMITED`). It can take as long
as the provider's deadline (`PREP_DRAFT_TIMEOUT`, 30 seconds by default) plus
a few seconds; a client waits at least that long before giving up.

The draft is sized to the athlete's **current daily target** ("Nutrition"),
which must carry calories and protein. Calories and protein are used as they
are. Carbohydrate and fat take the calories that remain, in the proportion the
target gives them; a macro the target does not carry is filled in for sizing
only and named in `sized_to.derived`: fat from the saved calculated plan
("Macro calculator") when there is one, otherwise 30% of calories (the middle
of the 20% to 35% range of the Dietary Guidelines for Americans), and
carbohydrate from what then remains. Each heading's share of the day is the
macro calculator's own meal split (protein 25% each; carbohydrate 25% / 20% /
35% / 20% and fat 30% / 30% / 10% / 30% for breakfast / lunch / snacks /
dinner). The target itself is never changed.

```json
{
  "written_by": "claude",
  "fallback_reason": null,
  "request_used": true,
  "days": 5,
  "reason": "Two bowls that reheat well in a rice cooker.",
  "sized_to": { "energy_kcal": 2640, "protein_g": 180, "carbs_g": 300, "fat_g": 80, "derived": [] },
  "day": { "energy_kcal": 1262, "protein_g": 91.3, "carbs_g": 118.4, "fat_g": 46.2 },
  "meals": [
    {
      "section": "lunch",
      "name": "Chicken and rice bowl",
      "portions": 5,
      "note": "Cook the rice first. Keeps 4 days in the fridge.",
      "items": [SavedMealItem],
      "totals": { "energy_kcal": 631, "protein_g": 45.6, "carbs_g": 59.2, "fat_g": 23.1 },
      "share": { "energy_kcal": 636, "protein_g": 45 }
    }
  ],
  "unfilled": [],
  "shopping": [ { "food": { "...": "Food" }, "grams": 750, "serving": { "label": "1 oz", "grams": 28.35 }, "servings": 26.5 } ],
  "drafts": { "enabled": true, "request": true, "limit": 10, "remaining_today": 9, "resets_at": null }
}
```

| Field | Meaning |
|---|---|
| `written_by` | `claude` when at least one meal is the provider's; otherwise `engine` |
| `fallback_reason` | `null` for a `claude` draft; for an `engine` draft why: `not_configured` (no provider on this server), `unavailable` (the provider failed, timed out, declined, or proposed nothing usable), `limit_reached` (today's limit) |
| `request_used` | the `request` text reached the writer; `false` for every engine draft and when no text was sent |
| `days` | as requested |
| `reason` | at most 300 characters, the provider's one or two sentences on why this draft; `null` for an engine draft or when the text was not usable |
| `sized_to` | the day the meals were sized to; `derived` lists `carbs_g` and/or `fat_g` when the target did not carry them (`[]` otherwise) |
| `day` | the sum of one portion of every meal in the draft |
| `meals` | in heading order (breakfast, lunch, dinner, snacks), one per filled heading |
| `meals[].name` | 1 to 60 characters |
| `meals[].note` | at most 600 characters; `null` for an engine meal or when the provider's note was not usable |
| `meals[].items` | `SavedMealItem` values ("Saved meals") for **one portion**, each naming a catalog food, one of its servings, and an amount; every item is `available` |
| `meals[].totals` | one portion, the sum of its items; within one tenth of `share` for calories and for protein |
| `meals[].share` | the heading's share of `sized_to` |
| `unfilled` | requested headings no writer could fill within the tolerance; `[]` normally |
| `shopping` | the `shopping` lines of "Meal prep" for every meal at `days` portions |
| `drafts` | the `DraftsOffer` after this draft |

In a `claude` draft a single meal may still be the engine's, when the
provider's meal for that heading was unusable; that meal has `note: null`. A
draft's items use only foods of the pantry (the foods listed by
`GET /api/v1/nutrition/calculator/options`), never an athlete's own foods.

`422 VALIDATION_ERROR` with `details.field`: `days`, `sections`,
`preferred_proteins`, `preferred_carbs`, `exclusions` (an unknown tag, or the
foods left after the exclusions cannot reach the target), `request`,
`variant`, or `target` (no current daily target, a target without calories,
protein that leaves no calories for anything else, or a target no meal of the
pantry comes near). A provider failure is never an error response.

#### `POST /api/v1/nutrition/prep/drafts/accept` → `201`

```json
{
  "meals": [
    {
      "name": "Chicken and rice bowl",
      "section": "lunch",
      "portions": 5,
      "note": "Cook the rice first. Keeps 4 days in the fridge.",
      "items": [
        { "food": { "id": "<uuid>" }, "serving": { "label": "1 oz", "grams": 28.35 }, "amount": 5.5 }
      ]
    }
  ],
  "operation_key": "prep-draft:<uuid>"
}
```

Saves each meal as a saved meal and adds one batch to cook from it, all in one
transaction: every meal and batch is stored, or none is. `meals` holds 1 to 4
entries; each follows `POST /api/v1/nutrition/meals` for `name`, `section`,
and `items` (1 to 20 items, catalog or own foods, the same serving rules) and
`POST /api/v1/nutrition/prep/batches` for `portions` (1 to 30) and `note` (at
most 600 characters). The request is what the athlete kept, so it may differ
from the draft: a meal dropped, portions changed, an item swapped or resized.
The service does not check it against a draft and does not re-check the
tolerance: once accepted, these are the athlete's own meals.

A name another saved meal of the athlete already has (compared without case)
is not a conflict: the meal is saved as `"<name> 2"`, then `"<name> 3"`, and
so on, shortening the name where needed to stay within 60 characters. Both
limits are judged for the whole request before anything is written.
`Idempotency-Key` must equal `operation_key`; a verbatim retry replays the
original `201` and body.

Response: `{ "meals": [SavedMeal], "batches": [PrepBatch] }`, in request
order, `batches[i]` made from `meals[i]` (`source_meal_id`), each batch
`to_cook` with `portions_left` equal to `portions`.

Errors: `422 VALIDATION_ERROR` with `details.field` `operation_key`,
`Idempotency-Key`, or `meals`. A fault inside one meal adds `details.meal`
(its zero-based position in `meals`), and a fault in one of its items also
adds `details.index` (the item's zero-based position). `409
SAVED_MEAL_LIMIT_REACHED` when the meals would pass 50 saved meals; `409
PREP_BATCH_LIMIT_REACHED` when the batches would pass 20 not finished; `409
IDEMPOTENCY_CONFLICT` when the key was used for a different request.

---

## Macro calculator

Contract 1.11.0 (additive); template items became loggable in 1.12.0 (additive, see
`NutritionPlan`). A calculator the athlete runs on their own numbers:
estimated resting and maintenance energy (Mifflin-St Jeor and an activity
multiplier), a target after the athlete's chosen adjustment, protein, fat, and
carbohydrate targets, an optional training/rest carbohydrate split, and a
four-meal template built from a fixed list of USDA foods. Every value is an
estimate. Nothing here changes the nutrition target, a day, an entry, or a
saved meal, and a saved plan's numbers change only when the athlete saves
again. Clients that predate 1.11.0 are unaffected; a client may probe
`GET /api/v1/nutrition/calculator/options` and hide the calculator on a `404`
that is not `NOT_FOUND`.

All four routes require authentication and are scoped to the caller. Validation failures are `422
VALIDATION_ERROR` with `details.field`. Every number is a whole number unless stated.

### `CalculatorInput`

| Field | Type | Rules |
| --- | --- | --- |
| `unit_system` | string | `imperial` or `metric`; required |
| `weight` | number | lb 66–660 or kg 30–300; at most one decimal; required |
| `height` | number | total in 48–96 or cm 122–244; at most one decimal; required |
| `age_years` | integer | 18–100; required |
| `sex` | string | `male` or `female`; required |
| `strength_days` | integer | 0–7; `0` when omitted |
| `cardio_days` | integer | 0–7; `0` when omitted |
| `activity_level` | string | optional override: `light`, `moderate`, `very` |
| `goal` | string | `fat_loss`, `recomp`, `maintenance`, `muscle_gain`; required |
| `calorie_adjustment_kcal` | integer | optional; inside the goal's range; defaults to the goal's default |
| `protein_g_per_lb` | number | optional; 0.70–1.10, two decimals; default 0.95 (`fat_loss`, `recomp`) or 0.85 |
| `fat_g_per_lb` | number | optional; 0.25–0.45, two decimals; default 0.33 |
| `carb_cycling` | boolean | optional; default `false` |
| `preferred_proteins` | string[] | optional; food ids with role `protein`; at most 20 |
| `preferred_carbs` | string[] | optional; food ids with role `carb`; at most 20 |
| `exclusions` | string[] | optional; exclusion tags; at most 20 |
| `meal_choices` | object[] | optional; at most one per `slot` (1–4): `{ "slot": 2, "protein": "<food>", "carb": "<food>", "fat": "<food>" }`, each food optional, of the matching role, and not excluded |

Unknown JSON fields are ignored, as elsewhere. Duplicate list entries are collapsed; a preferred
food that carries an excluded tag is ignored.

### `NutritionPlan`

```json
{
  "input": { "...": "the CalculatorInput with every default resolved; activity_level is null when not overridden" },
  "activity": { "suggested_level": "moderate", "level": "moderate", "multiplier": 1.55 },
  "bmr_kcal": 1783,
  "tdee_kcal": 2763,
  "calorie_adjustment_kcal": 0,
  "target_kcal": 2763,
  "macros": {
    "protein": { "g": 153, "kcal": 612, "pct": 22 },
    "carbs":   { "g": 405, "kcal": 1620, "pct": 59 },
    "fat":     { "g": 59,  "kcal": 531, "pct": 19 }
  },
  "carb_cycling": null,
  "notices": [],
  "meal_templates": [
    {
      "day_type": "standard",
      "energy_kcal": 2763, "protein_g": 153, "carbs_g": 405, "fat_g": 59,
      "meals": [
        {
          "slot": 1, "name": "Breakfast",
          "target": { "energy_kcal": 722, "protein_g": 39, "carbs_g": 101, "fat_g": 18 },
          "items": [
            {
              "food": "eggs", "name": "Eggs, whole, hard-boiled", "role": "protein",
              "amount": 2, "unit": "count", "grams": 100,
              "energy_kcal": 155, "protein_g": 12.6, "carbs_g": 1.1, "fat_g": 10.6,
              "source": "usda", "fdc_id": 173424,
              "catalog_food_id": "<uuid>", "serving": { "label": "100 g", "grams": 100 }
            },
            { "food": "egg_whites", "name": "Egg whites", "role": "protein", "amount": 3, "unit": "count", "grams": 99, "...": "..." },
            { "food": "oats", "name": "Oats, dry", "role": "carb", "amount": 1.75, "unit": "cup", "grams": 141.8, "...": "..." }
          ],
          "provided": { "energy_kcal": 743, "protein_g": 42.1, "carbs_g": 97.8, "fat_g": 20 }
        }
      ],
      "provided": { "energy_kcal": 2705, "protein_g": 156.7, "carbs_g": 400.7, "fat_g": 61.1 }
    }
  ]
}
```

- `pct` values are shares of `4·protein + 4·carbs + 9·fat` and sum to 100.
- `carb_cycling` is `null`, or
  `{ "training_days": 5, "rest_days": 2, "training": { "energy_kcal", "protein_g", "carbs_g", "fat_g" }, "rest": { ... }, "weekly_average_kcal": 2763 }`.
  When present, `meal_templates` holds `training` then `rest`; otherwise one `standard` template.
- `notices` is a list of codes, never `null`: `carbs_floor` (protein and fat alone meet or exceed
  the target; carbohydrate is 0), `below_bmr` (the target is under resting energy),
  `cycling_not_applied` (cycling was requested with 0 or 7 training days).
- Item energy is the food's published USDA energy for that weight, so `provided.energy_kcal` can
  differ slightly from 4/4/9 of the provided grams.
- Item `amount` is in `unit` (`oz`, `g`, `cup`, `count`) at the food's step; `grams` is the weight
  used for the item's values, which have one decimal. `provided` is the sum of the items. Since 1.12.0 an item's values are computed exactly as a food entry's are (weight to one decimal, per-100 g facts to one decimal), so a logged portion matches the template to the digit.
- Meal energy targets are `4·protein + 4·carbs + 9·fat` of the meal's gram targets.
- Each item carries `catalog_food_id` and `serving` (contract 1.12.0, additive) so the app can log
  the portion or save the meal through the food routes without a new write route:
  `"catalog_food_id": "<uuid>", "serving": { "label": "99.2 g", "grams": 99.2 }`. `catalog_food_id`
  is the food's id in the shared food catalog (the same row a food search returns for that USDA
  record); logging `{ "food": { "id": catalog_food_id }, "serving": serving, "amount": 1 }` with
  `POST /api/v1/nutrition/days/{date}/entries` gives exactly the item's values. `catalog_food_id`
  is `null` when the catalog could not be reached; the plan is still served and the client hides
  its log and save actions. Foods in `GET /calculator/options` carry `catalog_food_id` too.

### `GET /api/v1/nutrition/calculator/options` → `200`

```json
{
  "goals": [ { "id": "fat_loss", "min_adjustment_kcal": -500, "max_adjustment_kcal": -300, "default_adjustment_kcal": -400, "default_protein_g_per_lb": 0.95 } ],
  "activity_levels": [ { "id": "light", "multiplier": 1.375, "min_sessions": 0, "max_sessions": 3 } ],
  "protein_g_per_lb": { "min": 0.7, "max": 1.1, "step": 0.05 },
  "fat_g_per_lb": { "min": 0.25, "max": 0.45, "step": 0.01, "default": 0.33 },
  "limits": {
    "imperial": { "weight": { "min": 66, "max": 660 }, "height": { "min": 48, "max": 96 } },
    "metric": { "weight": { "min": 30, "max": 300 }, "height": { "min": 122, "max": 244 } },
    "age_years": { "min": 18, "max": 100 }
  },
  "exclusions": [ "rice", "dairy", "nuts", "gluten", "eggs", "red_meat" ],
  "foods": [ { "id": "chicken_breast", "name": "Chicken breast, grilled", "role": "protein", "tags": [], "unit": "oz", "step": 0.5, "selectable": true, "source": "usda", "fdc_id": 171534, "per_100g": { "energy_kcal": 151, "protein_g": 30.5, "carbs_g": 0, "fat_g": 3.17 } } ],
  "meals": [ { "slot": 1, "name": "Breakfast" } ]
}
```

`per_100g` carries USDA's published values unrounded. `limits` are the accepted weight and height
per unit system (pounds and total inches, kilograms and centimetres) and age. `selectable` is `false` for a companion food (egg whites) that appears only beside another food.
`max_sessions` is `null` on the last level.

### `POST /api/v1/nutrition/calculate` → `200 NutritionPlan`

Body: `CalculatorInput`. Stores nothing about the athlete; needs no `Idempotency-Key`. (Since
1.12.0 the first plan served by a process writes the 18 template foods to the shared food catalog,
the same published USDA rows a food search stores.)

### `PUT /api/v1/nutrition/profile` → `201` created, `200` replaced

Body: `CalculatorInput` plus `expected_revision` (0 when no plan is saved) and `operation_key`
(1–128 characters, equal to the `Idempotency-Key` header). The service recomputes the targets from
the input; the client sends no computed number. Response: `SavedNutritionPlan`, the
`NutritionPlan` plus `"revision"`, `"created_at"`, `"updated_at"`.

- Stale `expected_revision` → `409 REVISION_CONFLICT` with the stored plan under `resource`
  (no `resource` when nothing is saved and `expected_revision` was above 0).
- Same key, same body → the original status and body; same key, different body →
  `409 IDEMPOTENCY_CONFLICT`.
- Saving never changes the nutrition target, days, entries, or saved meals.

### `GET /api/v1/nutrition/plan` → `200 SavedNutritionPlan`

The stored input and the targets computed when it was saved, with templates built from those
targets. No saved plan → the shared `404 NOT_FOUND`.

### Data export

`nutrition.calculator_profile`: `null`, or the stored input fields plus `bmr_kcal`, `tdee_kcal`,
`target_kcal`, `protein_g`, `carbs_g`, `fat_g`, and `updated_at`. `schema_version` is unchanged.

### Codes

`VALIDATION_ERROR` (`details.field` ∈ the `CalculatorInput` field names,
`expected_revision`, `operation_key`, `Idempotency-Key`), `NOT_FOUND`,
`IDEMPOTENCY_CONFLICT`, `REVISION_CONFLICT`.

---

## Workout history import

Workout history import (contract 1.6.0, additive) brings an athlete's history
over from a Strong or Hevy CSV export. The file is parsed by the API, never
stored, and becomes one day log per new calendar date: `type_id: "other"`,
`subtype_id: "general"`, no template, `import_id` set, every set `completed`.
The day's `session_notes` hold the source workout names and notes. Supported
layouts are the exact header sets in
`specs/026-workout-history-import/spec.md`; anything else is rejected.

Rules shared by preview and commit:

- A date that already holds any day log (recorded in GymPulse or imported
  earlier) is skipped whole and counted in `days_already_present`; an import
  never modifies an existing log. Importing the same file twice adds nothing.
- Dates after today in the athlete's training-profile timezone (UTC when none)
  are skipped and counted in `days_skipped_future`. Export times carry no
  timezone and are read as written in that timezone.
- Warm-up sets (Strong `W`, Hevy `warmup`) are skipped and counted. Drop and
  failure sets import as ordinary sets. Strong `Rest Timer` and `Note` rows are
  ignored. A set with neither reps nor seconds is skipped and counted in
  `empty_sets_skipped`. Distance and RPE are not stored; kept sets that had a
  distance are counted in `sets_losing_distance`.
- Weights are converted to the athlete's `settings.weight_unit`
  (1 lb = 0.45359237 kg, rounded to 0.01). The file's unit comes from its
  header or rows; the legacy Strong layout states none, so the preview reports
  `source_weight_unit: null` and the commit must send one.
- Exercise names resolve to the catalog (alias table, exact name,
  `Movement (Equipment)` → `Equipment Movement`, then the movement alone) and
  take its name, category, and modality. Other names are unmatched: `keep`
  imports them under their own name with category `other`; `skip` drops their
  sets. A set links to a saved-workout exercise (`exercise_id`) only when
  exactly one of the athlete's saved-workout exercises has its resolved or
  source name, so records and "last time" include it.
- Imports write no participation, scheduled workouts, templates, or health
  export records. Imported days count toward total workouts, weekly volume,
  and the weekly goal like any off-plan log.
- Limits: file ≤ 10 MiB (`413 REQUEST_TOO_LARGE`, `details.max_bytes`),
  ≤ 100,000 rows and ≤ 5,000 dates (`422 IMPORT_TOO_LARGE`, `details.max_rows`
  or `details.max_days`).

File errors are `422` with one of these codes; nothing is written:

| Code | When | `details` |
| --- | --- | --- |
| `IMPORT_UNRECOGNIZED` | Header is not a supported layout | `expected` (where each export lives) |
| `IMPORT_INVALID_ROW` | Unreadable CSV row, date, number, set order, or set type; weight above 99,999.99 | `line`, `reason` |
| `IMPORT_TOO_LARGE` | Row or date limit exceeded | `max_rows` or `max_days` |
| `IMPORT_UNIT_REQUIRED` | Commit of a file that states no unit, without `source_weight_unit` | `field` |

Both POST routes take `multipart/form-data` with exactly one `file` part
(otherwise `400 BAD_REQUEST`); other fields are at most 256 bytes.

### `POST /api/v1/imports/preview` → `200 ImportPreview`

Fields: `file`, optional `source_weight_unit` (`lb`|`kg`). Writes nothing.

```json
{
  "source": "strong",
  "source_weight_unit": "kg",
  "weight_unit": "lb",
  "file_first_date": "2023-01-02", "file_last_date": "2025-03-24",
  "file_workout_count": 214,
  "keep": { "workout_count": 210, "day_count": 208, "set_count": 4310,
            "first_date": "2023-01-02", "last_date": "2025-03-24" },
  "skip": { "workout_count": 209, "day_count": 207, "set_count": 4102,
            "first_date": "2023-01-02", "last_date": "2025-03-24" },
  "days_already_present": 3,
  "days_skipped_future": 0,
  "warmup_sets_skipped": 388,
  "empty_sets_skipped": 2,
  "sets_losing_distance": 14,
  "matched_exercise_count": 31,
  "unmatched_exercises": [ { "name": "Cable Kickback", "set_count": 208 } ]
}
```

`keep` and `skip` are what a commit with that `unmatched` choice writes;
their `first_date`/`last_date` are `null` when nothing would be written.
`unmatched_exercises` is in file order and `[]` when every name matched.

### `POST /api/v1/imports` → `201 WorkoutImport`

Requires `Idempotency-Key` equal to the `operation_key` field. Fields: `file`,
`unmatched` (`keep`|`skip`), `operation_key` (1–128 characters), and
`source_weight_unit` when the file states no unit. All days commit in one
transaction or none do.

```json
{
  "id": "<uuid>", "source": "strong", "source_weight_unit": "kg",
  "weight_unit": "lb", "unmatched": "keep",
  "first_date": "2023-01-02", "last_date": "2025-03-24",
  "workout_count": 210, "day_count": 208, "set_count": 4310,
  "created_at": "<RFC3339>"
}
```

The identical file and options under the same key replay the stored import
with `200`; the same key with a different file or options is
`409 IDEMPOTENCY_CONFLICT`. A file with nothing new to import is
`422 VALIDATION_ERROR` with `details.field = "file"`. A day that gained a log
between preview and commit is `409 CONFLICT`; preview again.

### `GET /api/v1/imports` → `200 { "imports": [WorkoutImport] }`

Newest first; `[]` when there are none.

### `DELETE /api/v1/imports/{id}` → `204`

Removes the import and every day log it created, with their set logs,
including changes made to those days since. Other logs are untouched. A
missing or foreign id, or a repeated delete, is `404 NOT_FOUND`.

## Data export

Data export (contract 1.4.0) lets the athlete take everything they authored or
performed out of GymPulse. Both endpoints are read-only, scoped to the
authenticated user, and read every section from one repeatable-read snapshot,
so a workout finished during the export appears whole or not at all. They
share a per-user limit of 6 requests per minute (`429 RATE_LIMITED`). Both
responses carry `Content-Disposition: attachment;
filename="gympulse-export-YYYY-MM-DD.<json|csv>"` (UTC date of `exported_at`).
A read failure answers the standard JSON error with no attachment header.

### `GET /api/v1/export` → `200 DataExport`

```json
{
  "schema_version": 1,
  "exported_at": "2026-11-03T14:05:06Z",
  "profile": { "display_name": "Sam" | null, "created_at": "RFC3339" } | null,
  "settings": { "weight_unit": "lb" | "kg", "weekly_goal": 5 } | null,
  "training_profile": {
    "primary_goal": "strength", "available_days": [1, 3, 5],
    "usual_activity": "moderate", "experience": "beginner",
    "equipment": ["barbell"], "session_duration_minutes": 45, "timezone": "UTC"
  } | null,
  "workouts": [{
    "id": "uuid", "source": "session" | "day_log", "date": "YYYY-MM-DD",
    "name": "Push day", "status": "draft" | "active" | "completed" | "logged" | "rest",
    "planned": true, "notes": "text" | null,
    "started_at": "RFC3339" | null, "completed_at": "RFC3339" | null,
    "sets": [{
      "exercise_name": "Bench Press", "exercise_category": "push",
      "exercise_modality": "strength" | "cardio", "set_index": 1,
      "target_reps": 5 | null, "target_weight": 80 | null,
      "actual_reps": 5 | null, "actual_weight": 82.5 | null,
      "duration_seconds": 600 | null, "completed": true, "extra": false
    }],
    "exercises": [{
      "exercise_name": "Squat", "actual_sets": 3 | null, "actual_reps": 5 | null,
      "actual_weight": 100 | null, "notes": "text" | null, "skipped": false
    }]
  }],
  "templates": [{
    "id": "uuid", "name": "Upper A", "type_id": "strength", "subtype_id": "general",
    "created_at": "RFC3339", "updated_at": "RFC3339",
    "warmup_routine_id": null, "cooldown_routine_id": null,
    "exercises": [{ "name": "Row", "sets": 3 | null, "reps": 8 | null, "weight": 60 | null,
      "rest_seconds": 90 | null, "duration_minutes": null, "duration_seconds": null,
      "intensity": null, "notes": null, "superset_group": 1 | null }]
  }],
  "sport_activities": [{
    "id": "uuid", "date": "YYYY-MM-DD", "sport_id": "tennis", "sport_name": "Tennis",
    "duration_minutes": 60, "perceived_effort": 7 | null, "distance_meters": null,
    "energy_kcal": null, "avg_heart_rate_bpm": null,
    "setting": "indoor" | "outdoor" | null,
    "source": "manual" | "apple_health", "notes": null,
    "started_at": "RFC3339" | null, "health_session_ids": ["9B3C2E1A-…"]
  }],
  "body_weights": [{ "date": "YYYY-MM-DD", "weight": 80.4, "unit": "lb" | "kg" }],
  "nutrition": {
    "days": [{ "date": "YYYY-MM-DD", "energy_kcal": 2400 | null, "protein_g": 140.5 | null,
      "carbs_g": null, "fat_g": null, "source": "manual" | "apple_health" | "foods" }],
    "targets": [{ "effective_from": "YYYY-MM-DD", "protein_g": 150, "energy_kcal": null,
      "carbs_g": null, "fat_g": null }],
    "food_entries": [{ "date": "YYYY-MM-DD", "kind": "food" | "quick_add",
      "food_name": "Oats" | null, "serving_label": "1 bowl" | null, "serving_g": 250 | null,
      "amount": 1 | null, "energy_kcal": 400 | null, "protein_g": 30 | null,
      "carbs_g": 50 | null, "fat_g": 8 | null, "logged_at": "RFC3339" }],
    "own_foods": [{ "name": "Oats", "brand": null, "serving_label": "1 bowl", "serving_g": 250,
      "energy_kcal": 400, "protein_g": 30, "carbs_g": 50, "fat_g": 8, "archived": false }]
  },
  "knee_kit_days": [{ "date": "YYYY-MM-DD", "completed_items": ["morning-check"],
    "morning_pain": 3 | null, "activity_pain": null, "sharp_pain": false, "limping": false }],
  "exercise_notes": [{ "exercise_name": "Leg press", "note": "seat height 4", "updated_at": "RFC3339" }],
  "weekly_changes": [{ "week_start": "YYYY-MM-DD", "exercise_name": "Back squat",
    "status": "accepted" | "skipped" | "undone",
    "from": { "target_reps": 5, "target_weight": 185 | null },
    "to": { "target_reps": 5, "target_weight": 190 | null },
    "created_at": "RFC3339", "updated_at": "RFC3339" }]
}
```

- Every collection is `[]`, never `null`. A section the athlete never created
  (`profile`, `settings`, `training_profile`) is `null`.
- `workouts` combines goal-based sessions (`source: "session"`) and legacy day
  logs (`source: "day_log"`), oldest date first. Discarded sessions are left
  out. `planned` is true when the session fulfilled a scheduled workout. A
  legacy day log has `status` `logged` (or `rest` for a rest day), `started_at`
  `null`, and `completed_at` set to when it was logged; its `exercises` carries
  per-exercise summaries recorded before sets were logged one by one (always
  `[]` for sessions).
- Set and template weights carry no unit of their own; they are in
  `settings.weight_unit`. Body weights carry the unit they were entered in.
- Sets are ordered by planned exercise order, then exercise name, then
  `set_index`.
- `schema_version` increases only when a field is removed or changes meaning.
  New fields and sections are additive and keep the version; readers must
  ignore unknown fields.
- `knee_kit_days` (added in contract 1.7.0, additive, `schema_version` still
  1) holds every Knee Kit day oldest first; `completed_items` is sorted and
  `[]` when nothing was ticked. Exports made by an older API omit the key.
- `exercise_notes` (added in contract 1.19.0, additive, `schema_version` still
  1) holds every exercise note, ordered by exercise name ignoring case; `[]`
  when none. Exports made by an older API omit the key.
- `weekly_changes` (added in contract 1.28.0, additive, `schema_version` still
  1) holds every answer to a weekly change, oldest week first; `[]` when none.
  Exports made by an older API omit the key. Since contract 1.29.0 each entry
  has `kind`, and a lighter week has `workouts` (what each exercise kept) with
  an empty `exercise_name` and zero targets.
- `nutrition.saved_meals` (added in contract 1.8.0, additive, `schema_version`
  still 1) holds every saved meal in the order saved:
  `{ "name": "Usual breakfast", "section": "breakfast", "items": [{ "food_name": "Oats", "serving_label": "1 cup (81 g)", "serving_g": 81, "amount": 1 }] }`.
  It carries no values; `[]` when none. Exports made by an older API omit the
  key.
- `nutrition.prep_batches` (added in contract 1.31.0, additive, `schema_version`
  still 1) holds every prep batch, finished ones included, oldest first:
  `{ "name": "Chicken and rice", "section": "lunch", "state": "ready", "portions": 5, "portions_left": 3, "cooked_at": "RFC3339", "finished_at": null, "note": null, "created_at": "RFC3339", "items": [{ "food_name": "Rice", "serving_label": "100 g", "serving_g": 100, "amount": 1.5 }] }`.
  `items` is one portion. It carries no values; `[]` when none. Exports made
  by an older API omit the key.
- `templates[].warmup_routine_id`, `templates[].cooldown_routine_id`, and
  `templates[].exercises[].duration_seconds` (added in contract 1.13.0,
  additive, `schema_version` still 1). Exports made by an older API omit the
  keys.
- `nutrition.calculator_profile` (added in contract 1.11.0, additive,
  `schema_version` still 1) is `null`, or the saved macro calculator input
  (the `CalculatorInput` fields with defaults resolved) plus `bmr_kcal`,
  `tdee_kcal`, `target_kcal`, `protein_g`, `carbs_g`, `fat_g`, and
  `updated_at`. Exports made by an older API omit the key.
- `nutrition.food_entries[].section` (added in contract 1.8.0, additive) is the
  entry's day heading or `null`.
- Programs, the schedule, weekly plans, criteria-based training blocks, and
  Health export receipts are not in version 1.

### `GET /api/v1/export/workout-sets` → `200 text/csv; charset=utf-8`

One RFC 4180 row per recorded set from the same snapshot, oldest workout first,
for spreadsheets and other training apps. Columns, in order:

```text
date,workout_name,workout_source,workout_status,planned,exercise_name,
exercise_category,exercise_modality,set_index,target_reps,target_weight,
actual_reps,actual_weight,weight_unit,duration_seconds,completed,extra,workout_notes
```

- A workout with no sets still has one row with empty set columns, so its date
  and notes survive. Rest-day logs are left out.
- Empty cells mean no value. `weight_unit` is filled only on rows that carry a
  weight. Booleans are `true`/`false`.
- Athlete-authored text that starts with `=`, `+`, `-`, `@`, tab, or carriage
  return is prefixed with `'` so spreadsheets do not evaluate it as a formula.
- Columns are only ever appended.

---

## Account

### `DELETE /api/v1/account` → 204

**Irreversible.** Explicitly batch-deletes the complete bounded Storage object
set—legacy `<authenticated_user_uuid>/avatar` plus
`<authenticated_user_uuid>/avatar-0` and
`<authenticated_user_uuid>/avatar-1`—every user-owned application row in one
database transaction, and the Supabase auth user.
Deletion and avatar mutation share a cross-replica PostgreSQL advisory lock.
The lock uses a dedicated direct or session-mode database connection; Supavisor
transaction mode cannot preserve the session-level lock across statements.
Within it, the server deletes application rows, the avatar, and finally the
auth identity. Auth deletion is deliberately last: if the provider accepts the
delete but its response is lost, no application-held personal data is stranded
after the user loses the ability to authenticate. Avatar upload rechecks the
auth identity inside the same lock before touching Storage. Production
requires configured Supabase admin credentials.

`204` means every required server-side step completed. Missing avatar objects
and already-deleted auth users count as success, so the operation can be
retried safely after a partial failure. A Storage, database, or Auth failure
returns:

```json
{
  "error": "account deletion temporarily unavailable",
  "code": "ACCOUNT_DELETION_INCOMPLETE"
}
```

Status is `503`. The client must remain on the deletion flow and offer a retry;
only after `204` may it sign out, cancel notifications, and clear all
user-scoped local data. A cryptographically valid, unexpired JWT may call only
this deletion endpoint after its auth row is gone, allowing final cleanup to
be retried; every other API route still rejects that identity with `401`.

---

## Auth contract for the client

JWT must have:
- `sub`: a v4 UUID — this becomes the `userID` everywhere.
- `kid` header: required when `SUPABASE_JWKS_URL` is set (asymmetric path).
  HMAC path (no JWKS) doesn't require it.

A cryptographically valid token whose `sub` no longer exists returns:

```json
{
  "error": "authentication required",
  "code": "AUTHENTICATION_REQUIRED"
}
```

Status is `401`; the client must clear its session. If the server cannot verify
identity existence because PostgreSQL is unavailable, it fails closed with:

```json
{
  "error": "authentication service temporarily unavailable",
  "code": "AUTHENTICATION_UNAVAILABLE"
}
```

Status is `503`; the client may retry and must not treat this as a terminal
sign-out.

Local dev tip: see `scripts/smoke.sh` for how to mint a short-lived HMAC token
that the API will accept.

---

## Common gotchas (the ones that have bitten us in this repo)

| You did | API says | Why | Fix |
|---|---|---|---|
| `PUT /settings {weekly_goal: 5}` | `invalid settings` | the validator runs on the **whole struct**, `weight_unit` is `required` | always send both fields |
| `PUT /settings {weekly_goal: 2}` | `invalid settings` | old `min=3` rule | rebuild the local API container |
| `GET /stats/distribution` then `.reduce` | `reduce is not a function` | handler returns `null` for empty | coerce client-side or use `useStats`'s guard |
| `POST /templates` from onboarding before signup | 401 | not authenticated | buffer in MMKV, drain in `_layout.tsx` |
| edits to `internal/model/*.go` don't take effect | container still has old binary | docker layer cache reused stale binary | `docker compose up -d --build api` |
