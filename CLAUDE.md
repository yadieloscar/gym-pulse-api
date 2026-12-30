# CLAUDE.md (Go API)

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Run every step of every CI job locally (needs Docker) and record the result for the commit.
# Required before a push; see AGENTS.md.
./scripts/gate.sh

# Run unit tests
go test -v ./...

# Run unit tests with coverage profile
go test -coverprofile=coverage.out ./...

# Display coverage function breakdown
go tool cover -func=coverage.out

# Run the DB-backed DAO integration suite. `go test ./...` does not run it: every
# test that needs PostgreSQL is behind the `integration` build tag. Point the URL
# at a disposable database with the migrations applied (the API applies them on
# boot; see docker-compose.yml in the parent workspace).
# GYMPULSE_TEST_RUNTIME_DATABASE_URL is the gym_pulse_api login (scripts/ci/runtime-role.sql).
GYMPULSE_TEST_DATABASE_URL='postgres://gympulse:gympulse@127.0.0.1:15432/gympulse?sslmode=disable' \
GYMPULSE_TEST_RUNTIME_DATABASE_URL='postgres://gym_pulse_api:gym_pulse_api@127.0.0.1:15432/gympulse?sslmode=disable' \
  go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate -count=1 -timeout=5m
```

`-p 1` runs the two packages one after the other. The migration tests re-run each strict migration
on the shared test database, and a migration that alters a table (045 does) can deadlock with a DAO
test running at the same moment. CI runs the two packages as separate steps.

`go test ./...` covers unit, handler, router, and static DAO source-inspection tests only. The
DAO's transactional behavior is verified by the integration suite above, which CI runs in the
`smoke` job against the migrated smoke database. Any new DAO test that talks to PostgreSQL goes in
a `//go:build integration` file so it runs there instead of silently skipping.

## Go Development Conventions

Follow the Google Go Style Guide at all times:
Read `.agents/skills/google-go-style/SKILL.md` for the reusable standards workflow and official
sources. The conventions below include GymPulse-specific requirements.

- **Receiver Names:** Use 1-2 letter lowercase receiver names (e.g. `s` for Service, `r` for Repository/DAO, `h` for Handler). Avoid generic names like `this` or `self`.
- **Context Handling:** Pass `context.Context` as the first parameter to functions that make network, DB, or concurrent calls. Name the parameter `ctx`.
- **Error Formatting:** Error strings must be lowercase and have no trailing punctuation.
- **Error Wrapping:** Wrap external database or API errors with `fmt.Errorf("doing action: %w", err)` to preserve context.
- **Imports Grouping:** Group imports into standard library, third-party libraries, and internal project packages, separated by empty lines.
- **Keyed Struct Fields:** Always use keyed struct fields when initializing structs (e.g. `model.DayLog{Date: date}`).
- **JSON Slices:** Use `nil` slices for JSON elements where `null` is acceptable; use empty slices (`[]Type{}`) for endpoints that must return an empty list `[]`.

## Testing Conventions

- **TDD / Unit Testing:** Write unit tests alongside implementation. Mock internal DAOs manually using structs and function variables (defined in `mocks_test.go`).
- **Coverage Target:** Core business logic packages (`internal/service/` and `internal/middleware/`) must target and maintain >90% test coverage.

## Contracts & delivery workflow

- **`docs/CONTRACTS.md` is the client-facing source of truth** for request/response shapes and validator rules. If you change a `validate:` tag, `json:` field, or response shape, update CONTRACTS.md in the same commit — CI rejects PRs that don't.
- Every response carries `X-GymPulse-Contract`, the value of `middleware.ContractVersion`. When a
  change raises the contract version, raise that constant and the `Contract version:` line in
  CONTRACTS.md together; a test fails when they differ or when the document names a newer version.
- Run `./scripts/smoke-toggle.sh` after any handler/validator/middleware change (4 wire-level contract assertions, ~10s).
- Read `.specify/memory/constitution.md` and `docs/SPEC_WORKFLOW.md` to route and resume work.
  Reuse specs for fixes, amend them for changed intent, and use the full cycle for new scope.
- Cross-repository features share a stable feature ID and link their app/API specifications; local
  numeric directory prefixes may differ.
- Product and implementation artifacts live under `specs/<number>-<feature>/` in this repository.
