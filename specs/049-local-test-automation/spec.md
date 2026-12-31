# Feature Specification: Local test automation

**Feature Branch**: `spec/049-local-test-automation`

**Feature ID**: `gympulse-local-test-automation`

**Sibling Spec**: `../gym-pulse-app/specs/080-local-test-automation/spec.md`

**Created**: 2026-12-25

**Status**: Slices 1 (the gate), 2 (commit status, pre-push hook) and 3 (image scan and smoke job in
the gate) built. Slices 5 and 6 are not started.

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

- Given a checkout, when the gate runs, then every step of every job in `ci.yml` runs locally.
- Given a required tool is missing, then the gate fails and names the tool. It never skips a step.
- Given one step fails, then the later steps still run, the failing step's output is printed, and
  the gate fails.
- Given `ci.yml` gains, loses, or renames a step, then the gate fails until the script is updated.

### US2. A result tied to a commit (P1, built)

- Given the gate finishes, then it writes a record: commit, each step with its result and time, what
  was not run, and the fixed list of things no local run can check.
- Given uncommitted changes, then the record is marked as matching no commit.
- Given a commit that is on GitHub, then the result is posted to it as a status named
  `local-gate`: success or failure, with the count of steps.

### US3. No unchecked push (P1, slice 2, built)

- Given the hooks are installed, when a branch is pushed whose head commit has no passing record,
  then the push is refused and the message names the command to run.
- Given the record for the head commit failed, or was made with uncommitted changes, then the push
  is refused and the message says which.
- Given the pushed commits change only Markdown files, then the push is allowed without a record.
- Given an allowed push, then the `local-gate` status is posted to the commit shortly after.
- Given a branch is deleted, or a tag is pushed, then the hook does nothing.

### US4. The whole workflow, not only the `ci` job (P2, slice 3, built)

- Given Docker is running, when the gate runs, then it also builds the production image, scans it
  with the Trivy version CI uses, boots the stack CI boots (database with the runtime role, the
  image's `./migrate`, the API as the runtime role), seeds two users, and runs the security
  validator, smoke, the DAO integration suite, and the migration checks.
- Given Docker is missing or stopped, then those steps fail and say so.
- Given the development stack or another gate run is up, then this run uses its own Compose project
  and its own free ports, and removes its containers, volume, and image when it ends.
- Given the Mac has no `psql`, then the security validator uses the one inside the database
  container.

### Later slices

- Slice 5: date-dependent tests run across seven weekdays; a test that passes only on a rerun is
  flagged.
- Slice 6: a nightly run against `origin/main`.

## Requirements

- **FR-001** One script, `scripts/gate.sh`, with no arguments.
- **FR-002** The script lists every job's step names and fails when they differ from `ci.yml`.
- **FR-003** A missing tool, a failing step, or an unreadable `ci.yml` is a failure.
- **FR-004** `swag` and `govulncheck` run at the versions pinned in `ci.yml` (`go run <tool>@<version>`). The
  installed `golangci-lint` must be the version in `ci.yml`.
- **FR-005** The record is JSON at `<git common dir>/gate-records/<commit>.json`, shared by every
  worktree and never tracked. A run with uncommitted changes writes `<commit>-dirty.json`.
- **FR-006** `scripts/hooks/pre-push` refuses a branch push without a passing, clean record for the
  head commit, except when the pushed commits change only `*.md` files. `scripts/install-hooks.sh`
  turns it on with `core.hooksPath`; a branch without `scripts/hooks` has no hook.
- **FR-021** The hook and the status script read the run's own result line, never a step's. A failed
  run is refused and posted as a failure however many of its steps passed.
- **FR-017** `scripts/gate-status.sh [commit]` posts the record as the commit status `local-gate`.
  The gate calls it; the hook calls it again in the background after the push, because GitHub
  rejects a status for a commit it does not have yet. A record with uncommitted changes is never
  posted.
- **FR-018** `git push --no-verify` skips the hook. Agents do not use it; the owner may.
- **FR-007** The smoke stack is one file, `scripts/ci/docker-compose.smoke.yml`, booted by both
  `ci.yml` and the gate. The gate fails if `ci.yml` stops using it.
- **FR-019** The Trivy version is written in `ci.yml` and read by the gate.
- **FR-020** `scripts/smoke.sh` keeps its response files in a directory of its own run.
- **FR-012** Every record ends with the list of things that were not verified.
- **FR-013** `AGENTS.md` names the gate as the required command before a push.

## Success criteria

- **SC-001** The gate finishes in under 10 minutes on the owner's Mac.
- **SC-002** A commit that fails a `ci` step also fails the gate.
- **SC-005** When Actions runs again, `ci` and the gate agree on the same commit.

## Not in this spec

Fixing GitHub billing, another CI service, automated deploys, physical-device checks, real
VoiceOver, and production checks.

## Owner decisions

1. Decided 2026-12-30: a hook refuses an unchecked push.
2. Decided 2026-12-30: the full gate on every push.
3. Open: the first simulator flows (app).
4. Open: a nightly run now, or after the earlier slices are stable?
