# GymPulse API Agent Guide

## Natural-language routing

The user does not need to name a skill. Infer the applicable workflows from the requested outcome
and apply the skill rules below. Explicit `$skill-name` mentions are optional overrides. When Codex
starts from the parent `gym-pulse` directory, the workspace router performs this classification.
See `docs/CODEX_PLAYBOOK.md` for practical prompt examples.

Use `$gym-pulse-engineering-lead` for complex, ambiguous, high-risk, or multi-lane work. The lead owns
architecture, selects the applicable engineering workflows, delegates only when efficient, integrates
specialist evidence, and decides readiness.

Use `$gym-pulse-api-engineering` for non-trivial backend planning, implementation, debugging,
refactoring, or review. It applies the design, API, Go, PostgreSQL, security, testing, and independent
review strategy that complements the automated quality gates.

For Go source or test changes and Go code reviews, also read and apply
`.agents/skills/google-go-style/SKILL.md`. It supplies Google's coding standards alongside the
repository's architecture and contract requirements.

Use `$gym-pulse-cross-repo-delivery` when work may affect the Expo app, API contract compatibility,
deployment sequencing, or end-to-end acceptance. Keep the two repositories on separate branches and
PRs, and link their dependency explicitly. Coordinated specifications share one stable feature ID;
their local numeric Spec Kit directory prefixes may differ.

Use subagents only when independent analysis, implementation, or review lanes are likely to save time
or improve evidence. Keep focused, sequential, and overlapping-file work with the primary agent.

Read `.specify/memory/constitution.md` and `docs/SPEC_WORKFLOW.md` before non-trivial planning,
implementation, or feature resumption. Reuse specs for focused fixes, amend them for changed intent,
and use the full Spec Kit cycle for new non-trivial scope. Apply specialists at the stage where their
expertise affects decisions. Documentation-only work uses direct edits and documentation validation.

## Verification

For documentation/workflow-only changes, validate the edited skills, links, mirrored guidance, and
`git diff --check`; run the parent context lint when available. The application gates below apply
when code, dependencies, configuration, or executable behavior changes.

Before every push of such a change, run the gate on the committed result and push only when it
passes:

```bash
./scripts/gate.sh
```

The gate runs every step of every job in `.github/workflows/ci.yml`: the `ci` job (secret scan, Swagger
drift, database design, contract drift, lint, build, govulncheck, tests, the 90% coverage gate), the
`container-scan` job (image build and Trivy), and the `smoke` job (a migrated database with the
runtime role, the security validator, smoke, the DAO integration suite, the migration checks). It
needs Docker running, uses its own Compose project and free ports, fails on a missing tool instead
of skipping, and writes a record for the commit. It fails when `ci.yml` and the script list
different steps, so change both together. `ci.yml` and the gate boot the same stack,
`scripts/ci/docker-compose.smoke.yml`. Report anything the gate did not run as unverified.

Turn the Git hooks on once per clone with `./scripts/install-hooks.sh`. The pre-push hook then
refuses a branch push whose head commit has no passing gate record, unless the pushed commits change
only Markdown files. Never use `git push --no-verify`. The gate posts its result to the commit as
the `local-gate` status, which is the check to read on a pull request while GitHub Actions cannot
run.

While working, the single commands are faster:

```bash
golangci-lint run # when available; mirrors the CI lint policy
go test ./...
./scripts/validate-database-design.sh # any migration or docs/DATABASE_DESIGN.md change
./scripts/smoke-toggle.sh # handler, validator, middleware, or contract changes
GYMPULSE_TEST_DATABASE_URL=<owner url> GYMPULSE_TEST_RUNTIME_DATABASE_URL=<gym_pulse_api url> \
  go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate -count=1 # DAO or migration changes; -p 1 keeps the migration re-run off the DAO tests' tables
```

`go test ./...` does not exercise the DAO against PostgreSQL. Every DB-backed DAO test is behind
the `integration` build tag and needs `GYMPULSE_TEST_DATABASE_URL`; CI runs the whole tagged suite
(no `-run` filter) in the `smoke` job. Run it locally for any DAO, transaction, or migration change,
and put new database-backed tests in `//go:build integration` files.

`internal/dbmigrate` holds the migration rules: its plain tests lint every file (pairing, one
transaction per file, and re-runnable SQL from 043 on), and its integration tests round-trip all
migrations on a scratch database and re-run each strict migration. Follow
`docs/RELEASE_RUNBOOK.md` "Writing a migration" for any new migration.

`./scripts/validate-database-design.sh` needs no database: it compares the tables, columns, and
named indexes in `docs/DATABASE_DESIGN.md` against `migrations/*.up.sql` as exact sets. Run it in
the same change that touches a migration, because that document is a manually maintained inventory
and this is the only thing that keeps it honest. CI enforces it in the `ci` job.

`./scripts/validate-supabase-security.sh` asserts row-level security and Data API privileges against
a live migrated schema, so it needs `DATABASE_URL` and `psql`. Run it for migration, RLS, grant, or
Supabase-exposure changes — against a local stack, or via `make acceptance` from the parent
workspace. CI enforces it in the `smoke` job, where a migrated database already exists.

Add `go test -race ./...` for concurrency or shared-state changes, `govulncheck ./...` for dependency
or security-sensitive changes when available, and targeted fuzz or PostgreSQL integration tests when
the changed boundary warrants them. A green linter and test suite are evidence, not proof of sound
design; complete the skill's design assessment and final review.

## Boundaries

- `docs/CONTRACTS.md` is client-facing truth and changes with the code it describes.
- Preserve authentication, ownership, idempotency, revisions, and stable error shapes.
- Follow handler → service → DAO separation and Google Go style.
- Pass `context.Context` first for database, network, and concurrent calls.
- Keep errors lowercase, wrap causes with `%w`, and never expose secrets or user data.
- Preserve explicit transaction invariants, migration compatibility, cancellation, and goroutine
  ownership; avoid speculative abstractions and concurrency.
