# GymPulse API

Go REST API backend for GymPulse, a mobile fitness tracking app. Handles workout template management, daily workout logging, and stats/streak calculations.

## Tech Stack

- **Go 1.26.12+** with [chi](https://github.com/go-chi/chi) router
- **PostgreSQL** (Supabase-hosted) via [pgx](https://github.com/jackc/pgx)
- **Supabase Auth** — JWT validation only (no auth logic in the API)
- **Deployed on** [Railway](https://railway.app)

## Architecture

```
handler → service → DAO → database
```

- **handler/** — HTTP concerns: parse request, call service, write response
- **service/** — Business logic and validation
- **dao/** — SQL queries and transaction boundaries, accepts/returns model structs
- **model/** — Shared data structures across layers
- **middleware/** — Auth (JWT), CORS, request logging

## Getting Started

### Prerequisites

- Go 1.26.12+
- PostgreSQL (or a Supabase project)

### Setup

```bash
cp .env.example .env
# Keep ENVIRONMENT explicit and fill in DATABASE_URL and SUPABASE_JWT_SECRET
```

### Run

```bash
go run ./cmd/server
```

Server starts on `http://localhost:8080`. Migrations run automatically on startup.

### Verify

```bash
curl http://localhost:8080/health
# → {"status":"ok"}
```

## API Surface

The API covers health/readiness, account/profile/settings, templates and the exercise catalog,
legacy logs and plans, body weight and statistics, training profiles and programs, scheduled
workouts and sessions, participation, and plan transitions.

`docs/CONTRACTS.md` is the client-facing source of truth for routes, payloads, validation, statuses,
stable errors, idempotency, and revisions. Generated Swagger is available from `/docs/` while the
server is running. Route registration lives in `internal/router/router.go`; avoid duplicating a
manually maintained endpoint inventory here.

All application endpoints require `Authorization: Bearer <supabase_jwt>`. `/health`, `/ready`, and
generated documentation are operational surfaces outside the authenticated application API.

## Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `DATABASE_URL` | Yes | — | PostgreSQL connection for requests. In staging/production this connects as the least-privilege `gym_pulse_api` role (DML plus RLS policies only) |
| `DATABASE_LOCK_URL` | Staging/production | `DATABASE_URL` in development/test | Direct or session-mode PostgreSQL connection for session advisory locks; Supavisor transaction mode (`:6543`) is rejected |
| `DATABASE_MIGRATE_URL` | `./migrate` in staging/production | `DATABASE_URL` in development/test | Schema-owner connection for migrations; must be direct or session-mode (`:6543` rejected) and TLS like the other database URLs. Staging/production servers never migrate: `./migrate` (`cmd/migrate`) runs as the pre-deploy step. Development/test servers migrate at startup with it |
| `SUPABASE_URL` | Staging/production | — | Canonical Supabase project URL used to derive the production JWT issuer and JWKS endpoint |
| `SUPABASE_SERVICE_ROLE_KEY` | Staging/production | — | Server-only credential for avatar and auth-user deletion |
| `SUPABASE_JWT_SECRET` | Development/test | — | Legacy local HMAC token validation; production uses JWKS derived from `SUPABASE_URL` |
| `SUPABASE_JWT_AUDIENCE` | Staging/production | — | Expected access-token audience, normally `authenticated` |
| `PORT` | No | `8080` | Server port |
| `ALLOWED_ORIGINS` | Staging/production | `*` in development/test | Explicit HTTPS CORS origins (comma-separated) |
| `ALLOWED_USER_IDS` | No | — (everyone) | Comma-separated Supabase user ids allowed to use `/api/v1/*`; others get `403 ACCOUNT_NOT_ALLOWED`. Use it to keep a pre-launch deployment private |
| `ENVIRONMENT` | Yes | Binary: —; production image: `production` | Explicitly select `development`, `test`, `staging`, or `production`; blank values fail startup |
| `LOG_LEVEL` | No | `info` | `debug`, `info`, `warn`, `error` |
| `USDA_FDC_API_KEY` | No (warned in staging/production) | — | USDA FoodData Central key for live food search and barcode lookup; empty means catalog-only search (`incomplete: true`) |
| `FOOD_SOURCE_USER_AGENT` | No | `GymPulse/1.0 (...)` | Identifying `User-Agent` Open Food Facts requires on product reads |
| `USDA_FDC_BASE_URL` | No | `https://api.nal.usda.gov` | Override for tests and staging |
| `OPEN_FOOD_FACTS_BASE_URL` | No | `https://world.openfoodfacts.org` | Override for tests and staging (`https://world.openfoodfacts.net` is their staging host) |
| `PROGRAM_GENERATION_PROVIDER` | No | `rules` | `rules` builds program drafts in-process (deterministic, no key, no daily limit); `model` uses the Claude adapter and needs `ANTHROPIC_API_KEY`, otherwise it falls back to `rules` with a warning |
| `ANTHROPIC_API_KEY` | No | — | Server-only key for the program `model` provider and for Claude-written prep drafts; unused otherwise |
| `PROGRAM_GENERATION_MODEL` | No | `claude-opus-5-5` | Claude model id used for program drafts |
| `PROGRAM_GENERATION_DAILY_LIMIT` | No | `5` | Succeeded drafts per athlete per local day |
| `PROGRAM_GENERATION_TIMEOUT` | No | `45s` | Wall-clock bound for one generation call; the API answers `503 GENERATION_UNAVAILABLE` past it |
| `ANTHROPIC_BASE_URL` | No | SDK default | Override for tests and staging only |
| `PREP_DRAFT_PROVIDER` | No | `engine` | Who writes a prep draft: `engine` (the service's own engine, no key, no daily limit) or `claude` (needs `ANTHROPIC_API_KEY`, otherwise the engine writes with a warning). A key alone turns nothing on. Every number in a draft is the service's either way |
| `PREP_DRAFT_MODEL` | No | `claude-opus-5-6` | Claude model id used for prep drafts; this model needs 30-day data retention on the Anthropic account |
| `PREP_DRAFT_DAILY_LIMIT` | No | `10` | Claude-written prep drafts per athlete per local day; past it the engine writes the draft |
| `PREP_DRAFT_TIMEOUT` | No | `30s` | Wall-clock bound for one provider call; past it the engine writes the draft |
