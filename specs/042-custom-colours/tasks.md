# Tasks: Custom colours

**Feature ID**: `gympulse-custom-colours` | **Spec**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

- [X] T001 Migration 055 (up and down): `user_settings.custom_colors` with its check.
- [X] T002 Model `ThemeColors`, `CustomColors`, `Normalize`; the field on `UserSettings` and `UpdateUserSettingsRequest`.
- [X] T003 `SettingsDAO.Get` and `Patch` read and write the column in the existing single statement.
- [X] T004 `SettingsService.Update` upper-cases a valid set.
- [X] T005 Unit tests: model validation, normalisation, migration text, service, handler over the real service.
- [X] T006 Integration tests: round trip, first write, check constraint.
- [X] T007 `docs/CONTRACTS.md` (contract 1.22.0), `docs/DATABASE_DESIGN.md`, regenerated swagger, smoke step 2c.
- [ ] T008 `./scripts/smoke-toggle.sh` against a running stack (CI `smoke` job runs it).

## Evidence

2026-11-28, branch `feat/custom-colours`:

| Check | Result |
| --- | --- |
| `go test ./...` | Passed |
| `golangci-lint run` | Passed, 0 issues |
| Service and middleware coverage | 91.7% and 93.2% |
| `./scripts/validate-database-design.sh` | Passed: 47 tables, 496 columns |
| `go test -p 1 -race -tags=integration ./internal/dao ./internal/dbmigrate` on a scratch PostgreSQL 16 migrated to 055 | Passed |
| `swag init` | Regenerated, committed |
| `./scripts/smoke-toggle.sh` | Not run locally (no dev stack running); step 2c is syntax-checked only and runs in CI |
| `scripts/validate-supabase-security.sh` | Not run (no `psql` on this machine); no table was added |

The requirement-to-test table is in [spec.md](spec.md), Acceptance.
