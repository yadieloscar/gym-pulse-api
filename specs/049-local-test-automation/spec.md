# Feature Specification: Local test automation

**Feature Branch**: `spec/049-local-test-automation`

**Feature ID**: `gympulse-local-test-automation`

**Sibling Spec**: `../gym-pulse-app/specs/080-local-test-automation/spec.md`

**Created**: 2026-12-25

**Status**: Slice 1 (the gate) built. Slices 2 to 6 are not started; four owner decisions are open
(see the end).

**Input**: GitHub Actions is not running (the account's billing blocks every job), so nothing checks
a change unless a person or an agent runs the checks by hand. Each run so far picked its checks from
memory, and the list in `AGENTS.md` was shorter than the list in `ci.yml`.

Research and the full draft for both repositories: the parent workspace's
`docs/briefs/2026-12-25-local-test-automation.md`.

## Goal

One command runs every check CI ran, the same way, on the developer's Mac, and says pass or fail for
the current commit. The result says plainly what it did not check.

## User stories

### US1. One gate (P1, slice 1, built)

The owner or an agent runs `./scripts/gate.sh` and gets a pass or fail that means the same as a
green `ci` job.

- Given a checkout, when the gate runs, then every step of the `ci` job in `ci.yml` runs locally.
- Given a required tool is missing, then the gate fails and names the tool. It never skips a step.
- Given one step fails, then the later steps still run, the failing step's output is printed, and
  the gate fails.
- Given `ci.yml` gains, loses, or renames a step, then the gate fails until the script is updated.

### US2. A result tied to a commit (P1, record in slice 1, status in slice 2)

- Given the gate finishes, then it writes a record: commit, each step with its result and time, what
  was not run, and the fixed list of things no local run can check.
- Given uncommitted changes, then the record is marked as matching no commit.
- Slice 2: the result is posted to the commit as a status named `local-gate`.

### US3. No unchecked push (P1, slice 2)

A push of a commit with no passing record is refused by a pre-push hook.

### Later slices

- Slice 3: the gate also runs the `container-scan` and `smoke` jobs: a migrated database with the
  runtime role, two seeded users, the security validator, smoke, and both integration suites.
- Slice 5: date-dependent tests run across seven weekdays; a test that passes only on a rerun is
  flagged.
- Slice 6: a nightly run against `origin/main`.

## Requirements

- **FR-001** One script, `scripts/gate.sh`, with no arguments.
- **FR-002** The script lists the `ci` job's step names and fails when they differ from `ci.yml`.
- **FR-003** A missing tool, a failing step, or an unreadable `ci.yml` is a failure.
- **FR-004** `swag` and `govulncheck` run at the versions pinned in `ci.yml` (`go run <tool>@<version>`). The
  installed `golangci-lint` must be the version in `ci.yml`.
- **FR-005** The record is JSON at `<git common dir>/gate-records/<commit>.json`, shared by every
  worktree and never tracked. A run with uncommitted changes writes `<commit>-dirty.json`.
- **FR-012** Every record ends with the list of things that were not verified.
- **FR-013** `AGENTS.md` names the gate as the required command before a push.

## Success criteria

- **SC-001** The gate finishes in under 10 minutes on the owner's Mac.
- **SC-002** A commit that fails a `ci` step also fails the gate.
- **SC-005** When Actions runs again, `ci` and the gate agree on the same commit.

## Not in this spec

Fixing GitHub billing, another CI service, automated deploys, physical-device checks, real
VoiceOver, and production checks.

## Open decisions for the owner

1. Refuse an unchecked push with a hook, or keep it a rule agents follow?
2. The full gate on every push, or a fast gate on push and the full gate before a merge?
3. The first simulator flows (app).
4. A nightly run now, or after the earlier slices are stable?
