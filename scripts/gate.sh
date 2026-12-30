#!/usr/bin/env bash
#
# Local gate: runs every step of the `ci` job in .github/workflows/ci.yml on
# this machine and writes a record of the result for the current commit.
#
#   ./scripts/gate.sh
#
# Rules (specs/049-local-test-automation):
#   - Every step runs, even after a failure, so one run shows everything.
#   - A missing tool is a failure. Nothing is skipped.
#   - Tool versions come from ci.yml, so the gate and CI cannot drift apart.
#   - The first step fails when ci.yml gains or loses a step this script
#     does not know about.
#
# Environment:
#   GATE_BASE_REF  branch the change is compared with (default origin/main)
#
# The record is written to <git common dir>/gate-records/<commit>.json, which
# every worktree of this repository shares and Git never tracks.
# For a commit with no uncommitted changes the result is also posted to
# GitHub as the commit status `local-gate` (scripts/gate-status.sh).

set -uo pipefail

repo_root="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
cd "$repo_root" || exit 1

repository="gym-pulse-api"
ci_file=".github/workflows/ci.yml"
ci_job="ci"
base_ref="${GATE_BASE_REF:-origin/main}"

commit="$(git rev-parse HEAD)"
dirty=false
[ -n "$(git status --porcelain)" ] && dirty=true

records_dir="$(git rev-parse --path-format=absolute --git-common-dir)/gate-records"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/gate-${repository}.XXXXXX")"
trap 'rm -rf "$work_dir"' EXIT

# Versions CI pins, read from ci.yml.
ci_version() { grep -oE "$1" "$ci_file" | head -1 | sed -E 's/.*[@ ]//'; }
swag_version="$(ci_version 'swag/cmd/swag@v[0-9.]+')"
govulncheck_version="$(ci_version 'vuln/cmd/govulncheck@v[0-9.]+')"
golangci_version="$(grep -A3 'golangci/golangci-lint-action' "$ci_file" | grep -oE 'version: v[0-9.]+' | sed 's/version: //')"

# ---- step runner -----------------------------------------------------------

step_names=()
step_results=()
step_seconds=()
failed=0

run_step() {
  local name="$1"
  shift
  local log="$work_dir/step-${#step_names[@]}.log"
  local start=$SECONDS
  local status
  printf '...  %s\n' "$name"
  # Not inside `if`: `set -e` is ignored in a tested command, and each step
  # must stop at its first failing line.
  (set -euo pipefail; "$@") >"$log" 2>&1
  status=$?
  local took=$((SECONDS - start))
  if [ "$status" -eq 0 ]; then
    printf 'ok   %s (%ss)\n' "$name" "$took"
    step_results+=("passed")
  else
    printf 'FAIL %s (%ss)\n' "$name" "$took"
    sed 's/^/     | /' "$log"
    step_results+=("failed")
    failed=1
  fi
  step_names+=("$name")
  step_seconds+=("$took")
}

need() {
  command -v "$1" >/dev/null 2>&1 && return 0
  printf 'missing tool: %s\n%s\n' "$1" "$2"
  return 1
}

# ---- steps, named as in ci.yml ---------------------------------------------

# Steps of the `ci` job this script runs, in order.
covered_steps=(
  "Secret scan"
  "Regenerate docs"
  "Fail if docs are out of date"
  "Database design drift gate"
  "Contract drift gate"
  "Lint"
  "Build"
  "Reachable vulnerability scan"
  "Test (with coverage)"
  "Coverage gate (>=90% package statement coverage)"
)
# Steps that only prepare the CI machine. The gate gets the same pinned
# versions with `go run <tool>@<version>`.
setup_only_steps=(
  "Install swag"
  "Install govulncheck"
)

step_parity() {
  local in_ci in_gate
  in_ci="$(awk -v job="$ci_job:" '
    /^  [A-Za-z_-]+:$/ { current = $1 }
    current == job && /^      - name: / { sub(/^      - name: /, ""); print }
  ' "$ci_file" | sort)"
  in_gate="$(printf '%s\n' "${covered_steps[@]}" "${setup_only_steps[@]}" | sort)"
  if [ "$in_ci" != "$in_gate" ]; then
    echo "The steps in $ci_file (job $ci_job) and scripts/gate.sh differ."
    echo "Lines marked < are only in ci.yml, > only in the gate:"
    diff <(printf '%s\n' "$in_ci") <(printf '%s\n' "$in_gate")
    return 1
  fi
  [ -n "$swag_version" ] && [ -n "$govulncheck_version" ] && [ -n "$golangci_version" ] || {
    echo "Could not read a pinned tool version from $ci_file."
    return 1
  }
  echo "steps match; swag $swag_version, govulncheck $govulncheck_version, golangci-lint $golangci_version"
}

step_secret_scan() {
  need gitleaks "Install it with: brew install gitleaks"
  git rev-parse --verify --quiet "$base_ref" >/dev/null || {
    echo "Base ref $base_ref not found. Run: git fetch origin"
    return 1
  }
  # CI scans the commits of the pull request; locally that is base..HEAD.
  gitleaks git --no-banner --redact --log-opts="$base_ref..HEAD" .
}

step_regenerate_docs() {
  go run "github.com/swaggo/swag/cmd/swag@$swag_version" init -g cmd/server/main.go --output docs
}

step_docs_current() {
  git diff --exit-code docs/ || {
    echo "Swagger docs are out of date. Run 'swag init -g cmd/server/main.go --output docs' and commit the result."
    return 1
  }
}

step_database_design() {
  ./scripts/validate-database-design.sh
}

step_contract_drift() {
  git rev-parse --verify --quiet "$base_ref" >/dev/null || {
    echo "Base ref $base_ref not found. Run: git fetch origin"
    return 1
  }
  local contract_touching contracts_updated
  contract_touching="$(git diff "$base_ref"...HEAD -- internal/model internal/handler \
    | grep -cE '^[+-].*(validate:|json:"|writeJSON)' || true)"
  contracts_updated="$(git diff --name-only "$base_ref"...HEAD | grep -c 'docs/CONTRACTS.md' || true)"
  echo "contract-touching lines: $contract_touching; CONTRACTS.md updated: $contracts_updated"
  if [ "$contract_touching" -gt 0 ] && [ "$contracts_updated" -eq 0 ]; then
    echo "This change touches validator rules, JSON fields, or response shapes but not docs/CONTRACTS.md."
    return 1
  fi
}

step_lint() {
  need golangci-lint "Install version $golangci_version: https://golangci-lint.run/docs/welcome/install/"
  local installed
  installed="$(golangci-lint --version)"
  case "$installed" in
    *"version ${golangci_version#v} "*) ;;
    *)
      echo "golangci-lint $golangci_version is required (ci.yml); found: $installed"
      return 1
      ;;
  esac
  golangci-lint run
}

step_build() {
  go build ./...
}

step_vulnerabilities() {
  go run "golang.org/x/vuln/cmd/govulncheck@$govulncheck_version" ./...
}

step_test() {
  go test ./... -coverprofile="$work_dir/coverage.out" -covermode=atomic
  go tool cover -func="$work_dir/coverage.out" | tail -20
}

step_coverage() {
  # Same packages, threshold, and statement-weighted measure as ci.yml.
  local fail=0 pkg profile pct
  for pkg in service middleware handler router config; do
    profile="$work_dir/coverage-$pkg.out"
    go test "./internal/$pkg" -coverprofile="$profile" -covermode=atomic
    pct="$(go tool cover -func="$profile" | awk '$1 == "total:" {gsub("%","",$3); print $3}')"
    printf '  %-12s  %s%%\n' "$pkg" "$pct"
    awk -v v="$pct" 'BEGIN{exit !(v+0 >= 90)}' || {
      echo "  below 90%"
      fail=1
    }
  done
  [ "$fail" = "0" ]
}

# ---- run -------------------------------------------------------------------

started_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
run_start=$SECONDS
printf 'Local gate: %s at %s%s\n\n' "$repository" "${commit:0:12}" "$([ "$dirty" = true ] && echo ' (uncommitted changes)')"

run_step "Gate matches ci.yml" step_parity
run_step "Secret scan" step_secret_scan
run_step "Regenerate docs" step_regenerate_docs
run_step "Fail if docs are out of date" step_docs_current
run_step "Database design drift gate" step_database_design
run_step "Contract drift gate" step_contract_drift
run_step "Lint" step_lint
run_step "Build" step_build
run_step "Reachable vulnerability scan" step_vulnerabilities
run_step "Test (with coverage)" step_test
run_step "Coverage gate (>=90% package statement coverage)" step_coverage

# ---- record ----------------------------------------------------------------

json() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }

result="passed"
[ "$failed" -eq 0 ] || result="failed"

mkdir -p "$records_dir"
record="$records_dir/$commit.json"
[ "$dirty" = true ] && record="$records_dir/$commit-dirty.json"

{
  printf '{\n'
  printf '  "repository": "%s",\n' "$repository"
  printf '  "commit": "%s",\n' "$commit"
  printf '  "matches_commit": %s,\n' "$([ "$dirty" = true ] && echo false || echo true)"
  printf '  "base_ref": "%s",\n' "$(json "$base_ref")"
  printf '  "result": "%s",\n' "$result"
  printf '  "started_at": "%s",\n' "$started_at"
  printf '  "duration_seconds": %s,\n' "$((SECONDS - run_start))"
  printf '  "go": "%s",\n' "$(json "$(go env GOVERSION 2>/dev/null)")"
  printf '  "steps": [\n'
  for i in "${!step_names[@]}"; do
    printf '    {"name": "%s", "result": "%s", "seconds": %s}%s\n' \
      "$(json "${step_names[$i]}")" "${step_results[$i]}" "${step_seconds[$i]}" \
      "$([ "$i" -lt $((${#step_names[@]} - 1)) ] && echo ,)"
  done
  printf '  ],\n'
  printf '  "not_run": [\n'
  printf '    {"name": "container-scan job (image build and Trivy)", "reason": "not part of the local gate yet"},\n'
  printf '    {"name": "smoke job (migrated database, security validator, smoke, integration suites)", "reason": "not part of the local gate yet"}\n'
  printf '  ],\n'
  printf '  "not_verified": [\n'
  printf '    "Railway deploy and production smoke",\n'
  printf '    "Supabase dashboard settings",\n'
  printf '    "The app against this API on a physical phone"\n'
  printf '  ]\n'
  printf '}\n'
} >"$record"

printf '\n'
if [ "$dirty" = true ]; then
  printf 'Uncommitted changes: this result does not match any commit.\n'
fi
printf 'Not run here: container-scan job, smoke job.\n'
printf 'Record: %s\n' "$record"
if [ "$dirty" = false ]; then
  # Shown on the pull request as the `local-gate` check. A commit that is not
  # on GitHub yet gets its status from the pre-push hook, after the push.
  ./scripts/gate-status.sh "$commit" || true
fi
if [ "$failed" -eq 0 ]; then
  printf 'Gate PASSED for %s\n' "${commit:0:12}"
else
  printf 'Gate FAILED for %s\n' "${commit:0:12}"
fi
exit "$failed"
