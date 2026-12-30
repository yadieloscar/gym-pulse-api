# Plan: Local test automation (slice 1)

No Go code, migration, or contract change.

- `scripts/gate.sh`: bash, no arguments. A small runner executes each step in a subshell with
  `set -e`, keeps its output in a temp file, prints it only on failure, and never stops early.
- Step names are the `- name:` values of the `ci` job. The first step compares the script's list with
  `ci.yml` (awk over the job's steps) and fails on any difference. `Install swag` and
  `Install govulncheck` are listed as setup-only: the gate runs those tools with
  `go run <module>@<version>`, with the version read from `ci.yml`.
- `golangci-lint` is the installed binary; its version must equal the one in `ci.yml`.
- Secret scan: CI's gitleaks action scans the pull request's commits; the gate runs
  `gitleaks git` over `origin/main..HEAD`.
- Contract drift gate: the same grep as `ci.yml`, against `origin/main` (`GATE_BASE_REF` overrides).
- Coverage profiles go to the temp directory, not the checkout.
- Record: JSON written with `printf` under `<git common dir>/gate-records/`.
- The `container-scan` and `smoke` jobs are recorded as not run until slice 3.

## Slice 2

- `scripts/gate-status.sh`: reads the record, takes `owner/name` from the origin URL, and posts with
  `gh api repos/<slug>/statuses/<commit>`. Exit 3 means GitHub does not have the commit yet.
- `scripts/hooks/pre-push`: reads the pushed refs from stdin. For each branch it finds the commits
  the push adds (since the remote's commit, or since the default branch for a new branch), lets a
  Markdown-only push through, and otherwise wants `"result": "passed"` and `"matches_commit": true`
  in the head commit's record. After an allowed push a detached loop tries the status six times, ten
  seconds apart.
- `scripts/install-hooks.sh`: `git config core.hooksPath scripts/hooks`. The setting is shared by all
  worktrees of the clone; the path is relative, so each worktree runs its own branch's hook.
