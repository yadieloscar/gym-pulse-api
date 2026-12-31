#!/usr/bin/env bash
#
# Local gate: runs every step of every job in .github/workflows/ci.yml (`ci`,
# `container-scan`, `smoke`) on this machine and writes a record of the result
# for the current commit. Needs Docker for the image scan and the smoke stack.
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
#   GATE_KEEP_LOGS set to keep every step's output, passing ones too
#
# The smoke stack gets its own Compose project and two free ports per run, so
# it never touches the development stack or another gate run.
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
base_ref="${GATE_BASE_REF:-origin/main}"

commit="$(git rev-parse HEAD)"
dirty=false
[ -n "$(git status --porcelain)" ] && dirty=true

records_dir="$(git rev-parse --path-format=absolute --git-common-dir)/gate-records"
work_dir="$(mktemp -d "${TMPDIR:-/tmp}/gate-${repository}.XXXXXX")"

# The smoke stack of this run: the Compose file CI uses, under a project name
# and host ports that belong to this run alone.
compose_file="scripts/ci/docker-compose.smoke.yml"
compose_project="gate-smoke-$$"
image_tag="gym-pulse-api:gate-$$"
free_port() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
export SMOKE_DB_PORT SMOKE_API_PORT
SMOKE_DB_PORT="$(free_port)"
SMOKE_API_PORT="$(free_port)"
smoke_compose() { docker compose -p "$compose_project" -f "$compose_file" "$@"; }

cleanup() {
  if command -v docker >/dev/null 2>&1; then
    smoke_compose down -v --remove-orphans >/dev/null 2>&1
    docker image rm "$image_tag" >/dev/null 2>&1
  fi
  if [ -n "${GATE_KEEP_LOGS:-}" ]; then
    echo "Step output kept in $work_dir"
  else
    rm -rf "$work_dir"
  fi
}
trap cleanup EXIT

# Versions CI pins, read from ci.yml.
ci_version() { grep -oE "$1" "$ci_file" | head -1 | sed -E 's/.*[@ ]//'; }
swag_version="$(ci_version 'swag/cmd/swag@v[0-9.]+')"
govulncheck_version="$(ci_version 'vuln/cmd/govulncheck@v[0-9.]+')"
golangci_version="$(grep -A3 'golangci/golangci-lint-action' "$ci_file" | grep -oE 'version: v[0-9.]+' | sed 's/version: //')"
trivy_version="$(grep -A12 'aquasecurity/trivy-action' "$ci_file" | grep -oE 'version: v[0-9.]+' | sed 's/version: //')"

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

# Every named step of ci.yml as "<job>/<step name>", in order.
covered_steps=(
  "ci/Secret scan"
  "ci/Regenerate docs"
  "ci/Fail if docs are out of date"
  "ci/Database design drift gate"
  "ci/Contract drift gate"
  "ci/Lint"
  "ci/Build"
  "ci/Reachable vulnerability scan"
  "ci/Test (with coverage)"
  "ci/Coverage gate (>=90% package statement coverage)"
  "container-scan/Build production image"
  "container-scan/Scan production image"
  "smoke/Boot API with JWKS disabled (HMAC test path)"
  "smoke/Seed smoke auth user"
  "smoke/Supabase data-API security gate"
  "smoke/Run smoke"
  "smoke/PostgreSQL DAO integration suite"
  "smoke/Migration round-trip and re-run checks"
  "smoke/Tear down"
)
# Steps that only prepare the CI machine. The gate gets the same pinned
# versions with `go run <tool>@<version>`.
setup_only_steps=(
  "ci/Install swag"
  "ci/Install govulncheck"
)

step_parity() {
  local in_ci in_gate
  in_ci="$(awk '
    /^jobs:/ { in_jobs = 1; next }
    in_jobs && /^  [A-Za-z_-]+:$/ { job = $1; sub(/:$/, "", job) }
    in_jobs && /^      - name: / { sub(/^      - name: /, ""); print job "/" $0 }
  ' "$ci_file" | sort)"
  in_gate="$(printf '%s\n' "${covered_steps[@]}" "${setup_only_steps[@]}" | sort)"
  if [ "$in_ci" != "$in_gate" ]; then
    echo "The steps in $ci_file and scripts/gate.sh differ."
    echo "Lines marked < are only in ci.yml, > only in the gate:"
    diff <(printf '%s\n' "$in_ci") <(printf '%s\n' "$in_gate")
    return 1
  fi
  [ -n "$swag_version" ] && [ -n "$govulncheck_version" ] && [ -n "$golangci_version" ] && [ -n "$trivy_version" ] || {
    echo "Could not read a pinned tool version from $ci_file."
    return 1
  }
  grep -q -- "-f $compose_file up" "$ci_file" || {
    echo "$ci_file no longer boots $compose_file, so the gate and CI would run different stacks."
    return 1
  }
  echo "steps match; swag $swag_version, govulncheck $govulncheck_version, golangci-lint $golangci_version, trivy $trivy_version"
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

# ---- container-scan job ----------------------------------------------------

need_docker() {
  need docker "Install Docker Desktop and start it."
  docker info >/dev/null 2>&1 || {
    echo "Docker is installed but its daemon is not running. Start Docker."
    return 1
  }
}

step_image_build() {
  need_docker
  # No layer cache, like a fresh CI machine: the image runs `apk upgrade`, and
  # a cached copy of that layer keeps old packages that the scan then reports.
  docker build --no-cache --quiet --tag "$image_tag" .
}

step_image_scan() {
  need_docker
  # CI runs the Trivy action at this version. Same scan here, from Trivy's own
  # image, so the Mac needs no Trivy install. The cache volume keeps the
  # vulnerability database between runs.
  docker run --rm --quiet \
    -v /var/run/docker.sock:/var/run/docker.sock \
    -v gate-trivy-cache:/root/.cache/ \
    -v "$repo_root":/src:ro -w /src \
    "aquasec/trivy:${trivy_version#v}" image \
    --no-progress --format table --exit-code 1 --severity HIGH,CRITICAL "$image_tag"
}

# ---- smoke job -------------------------------------------------------------

owner_url="postgres://gympulse:gympulse@127.0.0.1:$SMOKE_DB_PORT/gympulse?sslmode=disable"
runtime_url="postgres://gym_pulse_api:gym_pulse_api@127.0.0.1:$SMOKE_DB_PORT/gympulse?sslmode=disable"

step_smoke_boot() {
  need_docker
  smoke_compose up -d --build
  local code=""
  for _ in $(seq 1 30); do
    code="$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$SMOKE_API_PORT/health" || true)"
    [ "$code" = "200" ] && break
    sleep 2
  done
  [ "$code" = "200" ] || {
    echo "The API did not become healthy on port $SMOKE_API_PORT."
    smoke_compose logs --tail 40 db migrate api
    return 1
  }
  echo "API healthy on port $SMOKE_API_PORT, database on port $SMOKE_DB_PORT"
}

step_smoke_seed() {
  smoke_compose exec -T db psql -U gympulse -d gympulse -v ON_ERROR_STOP=1 \
    -c "INSERT INTO auth.users (id) VALUES ('00000000-0000-0000-0000-000000000001'), ('00000000-0000-0000-0000-000000000002') ON CONFLICT (id) DO NOTHING;"
}

step_smoke_security() {
  if command -v psql >/dev/null 2>&1; then
    DATABASE_URL="$owner_url" ./scripts/validate-supabase-security.sh
    return
  fi
  # No psql on this machine: give the validator the one inside the database
  # container. The validator itself runs unchanged.
  mkdir -p "$work_dir/bin"
  cat >"$work_dir/bin/psql" <<SHIM
#!/usr/bin/env bash
exec docker compose -p "$compose_project" -f "$repo_root/$compose_file" exec -T db psql "\$@"
SHIM
  chmod +x "$work_dir/bin/psql"
  PATH="$work_dir/bin:$PATH" DATABASE_URL="postgres://gympulse:gympulse@localhost:5432/gympulse" \
    ./scripts/validate-supabase-security.sh
}

step_smoke_run() {
  API="http://localhost:$SMOKE_API_PORT" ./scripts/smoke.sh
}

step_smoke_dao() {
  GYMPULSE_TEST_DATABASE_URL="$owner_url" GYMPULSE_TEST_RUNTIME_DATABASE_URL="$runtime_url" \
    go test -race -tags=integration ./internal/dao -count=1 -timeout=5m
}

step_smoke_migrations() {
  GYMPULSE_TEST_DATABASE_URL="$owner_url" \
    go test -tags=integration ./internal/dbmigrate -count=1 -timeout=5m
}

step_smoke_teardown() {
  smoke_compose down -v --remove-orphans
  docker image rm "$image_tag"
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
run_step "Build production image" step_image_build
run_step "Scan production image" step_image_scan
run_step "Boot API with JWKS disabled (HMAC test path)" step_smoke_boot
run_step "Seed smoke auth user" step_smoke_seed
run_step "Supabase data-API security gate" step_smoke_security
run_step "Run smoke" step_smoke_run
run_step "PostgreSQL DAO integration suite" step_smoke_dao
run_step "Migration round-trip and re-run checks" step_smoke_migrations
run_step "Tear down" step_smoke_teardown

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
  printf '  "not_run": [],\n'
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
