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

## Slice 3

- `scripts/ci/docker-compose.smoke.yml`: the YAML that was inline in `ci.yml`, moved to a file. Host
  ports come from `SMOKE_DB_PORT` and `SMOKE_API_PORT` (defaults 15432 and 8080, as before).
- `ci.yml`: boots that file; the Trivy action gets `version: v0.70.0`, the value it already used by
  default.
- `scripts/gate.sh`: step names carry their job (`smoke/Run smoke`) so all three jobs are compared
  with `ci.yml`. Each run picks two free ports and the Compose project `gate-smoke-<pid>`; an exit
  trap removes the project, its volume, and the image tag `gym-pulse-api:gate-<pid>`.
- Image scan: `docker run aquasec/trivy:<version> image --exit-code 1 --severity HIGH,CRITICAL`,
  with the Docker socket mounted and a named volume for Trivy's database.
- Security validator: with no `psql` on the host, a shim on `PATH` forwards `psql` to
  `docker compose exec -T db psql`; the validator script is unchanged.
- `scripts/smoke.sh`: `/tmp/smoke.*` becomes `$SMOKE_TMP/smoke.*`, a `mktemp -d` directory removed on
  exit.
