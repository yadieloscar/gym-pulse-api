# Tasks: Add an exercise during an off-plan workout

**Feature ID**: `gympulse-add-exercise-off-plan` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

- [X] T001 Model: `exercise_id` optional on `CreateSetLogRequest`; `exercise_name`, `exercise_category`, `exercise_modality`; the name limit.
- [X] T002 Service: clean the name, check the three fields, refuse a repeated name and set index, keep the superset agreement rule for added exercises; a set with an id ignores the fields.
- [X] T003 DAO: store a set without an id from the values sent, after the saved workout's sets in the order sent.
- [X] T004 `X-GymPulse-Contract` on every response, exposed through CORS; the constant checked against `docs/CONTRACTS.md`.
- [X] T005 Unit tests: the rules, the released request shape, the replay hash, the header on 200, 422, and 500.
- [X] T006 Integration test: storage, order, replay, the saved workout unchanged, history and records, update, a foreign exercise id.
- [X] T007 `docs/CONTRACTS.md` (contract 1.30.0), `docs/DATABASE_DESIGN.md`, regenerated swagger, smoke step 12c, `CLAUDE.md`.
- [X] T008 `./scripts/smoke.sh` against the API running on a scratch PostgreSQL 16.

## Evidence

2026-12-29, branch `claude/focused-hypatia-jusu76`:

| Check | Result |
| --- | --- |
| `go test ./...` | Passed |
| `golangci-lint run` (v2.11.4, Go 1.26.12) | Passed, 0 issues |
| `./scripts/validate-database-design.sh` | Passed: 49 tables, 529 columns |
| `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate` on a scratch PostgreSQL 16 migrated to 063 | Passed |
| `swag init` (v1.16.4) | Regenerated, committed |
| `./scripts/smoke.sh` against the API on the same database, running as the `gym_pulse_api` role | Passed: 62 checks, step 12c included |
| `./scripts/smoke-toggle.sh` | Not run: it needs Docker, which this machine does not have. `smoke.sh` was run directly against a locally started API with JWKS unset, which is what the toggle arranges. |
