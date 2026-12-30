# Tasks: Local test automation

## Slice 1: the gate

- [x] T001 `scripts/gate.sh`: runner, the ten `ci` steps, tool versions from `ci.yml` (FR-001, FR-003, FR-004)
- [x] T002 Step list checked against `ci.yml` (FR-002)
- [x] T003 Record per commit, dirty marker, not-run and not-verified lists (FR-005, FR-012)
- [x] T004 `AGENTS.md` and `CLAUDE.md` name the gate (FR-013)
- [x] T005 A passing run on a clean commit (2026-12-25, b71f0ca, after gitleaks was installed)

## Later slices (not started)

- [x] T006 Slice 2: `local-gate` commit status and pre-push hook (FR-006, FR-017, FR-018)
- [x] T007 Slice 3: `container-scan` and `smoke` jobs in the gate; shared Compose file; per-run smoke temp files (FR-007, FR-019, FR-020)
- [ ] T008 Slice 5: weekday sweep and flake flag
- [ ] T009 Slice 6: nightly run
- [x] T010 Fix: the hook and the status read the whole-run result only; a failed run with passing steps was let through and posted as success (found 2026-12-30 on this branch's first committed run)
