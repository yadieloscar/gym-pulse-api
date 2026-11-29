# Implementation Plan: Custom colours

**Feature ID**: `gympulse-custom-colours` | **Spec**: [spec.md](spec.md)

## Constitution check

I contract 1.22.0 in `docs/CONTRACTS.md` in the same change; II the settings queries stay scoped
by the authenticated `user_id`, the table's primary key; III additive migration 055, one nullable
column, no row rewritten; IV tests named in the spec's acceptance table, service coverage stays
above 90%; V the existing handler → service → DAO path, no new route, dependency, or concurrency.

## Design assessment

| Area | Decision |
| --- | --- |
| Contract | `custom_colors` on `GET` and `PUT /api/v1/settings`. 422 `VALIDATION_ERROR`, `field: "body"`, as for every other settings rule. |
| Identity | Unchanged: `middleware.MustGetUserID`; there is no id to guess. |
| Validation | Struct tags on `model.ThemeColors` (`required,len=7,hexcolor`) and `model.CustomColors` (`required_without`). Upper-casing in the service after validation. |
| Persistence | `user_settings.custom_colors JSONB NULL`. The partial update stays one statement: `COALESCE($8::jsonb, user_settings.custom_colors)`, so an omitted set is kept and a concurrent update of another field cannot revert it. |
| Backstop | Check: null, or a JSON object of at most 1024 bytes. The shape is validated by the API; the check stops a non-object or an oversized value written any other way. |
| Schema choice | JSONB instead of eight text columns: the value is read and written whole, never queried by colour, and one appearance may be absent. |
| Compatibility | Additive. `UserSettings` always serialises the key (no `omitempty`) because its presence is how the app knows the server stores sets. |
| Privacy | Colours are not sensitive; nothing new is logged. |

## Files

`migrations/055_settings_custom_colors.{up,down}.sql`, `internal/model/types.go`,
`internal/dao/settings_dao.go`, `internal/service/settings_svc.go`, `internal/handler/settings.go`
(godoc), tests beside each, `docs/CONTRACTS.md`, `docs/DATABASE_DESIGN.md`, generated swagger,
`scripts/smoke.sh` step 2c.

## Verification

`go test ./...`, `golangci-lint run`, `./scripts/validate-database-design.sh`, the tagged
integration suite and the migration round trip against a scratch PostgreSQL 16, and the `smoke`
job in CI.
