#!/usr/bin/env bash
#
# Posts the local gate's result for a commit to GitHub as a commit status
# named `local-gate`, so a pull request shows it next to the other checks.
#
#   ./scripts/gate-status.sh [commit]     (default: HEAD)
#
# Reads the record scripts/gate.sh wrote. A record made with uncommitted
# changes is never posted. Exit codes: 0 posted, 3 the commit is not on GitHub
# yet (push first), 1 anything else.

set -uo pipefail

repo_root="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
cd "$repo_root" || exit 1

commit="$(git rev-parse --verify --quiet "${1:-HEAD}^{commit}")" || {
  echo "gate-status: unknown commit ${1:-HEAD}"
  exit 1
}
record="$(git rev-parse --path-format=absolute --git-common-dir)/gate-records/$commit.json"

command -v gh >/dev/null 2>&1 || {
  echo "gate-status: missing tool: gh (brew install gh)"
  exit 1
}
[ -f "$record" ] || {
  echo "gate-status: no gate record for ${commit:0:12}. Run ./scripts/gate.sh on that commit."
  exit 1
}
grep -q '^  "matches_commit": true,$' "$record" || {
  echo "gate-status: the record for ${commit:0:12} was made with uncommitted changes."
  exit 1
}

# owner/name from the origin URL (https or ssh form).
slug="$(git remote get-url origin | sed -E 's#(git@|https://)github\.com[:/]##; s#\.git$##')"

total="$(grep -c '{"name": .*"result": ' "$record")"
passed="$(grep -c '{"name": .*"result": "passed"' "$record")"
# The whole-run result is the one line indented by two spaces; each step has
# a "result" of its own, further in.
if grep -q '^  "result": "passed",$' "$record"; then
  state="success"
  description="$passed of $total ci steps passed on the developer's Mac"
else
  state="failure"
  description="$((total - passed)) of $total ci steps failed on the developer's Mac"
fi

if out="$(gh api "repos/$slug/statuses/$commit" \
  -f state="$state" -f context="local-gate" -f description="$description" 2>&1)"; then
  echo "gate-status: posted $state for ${commit:0:12} ($description)"
  exit 0
fi
case "$out" in
  *"No commit found"*)
    echo "gate-status: ${commit:0:12} is not on GitHub yet; the status is posted after the push."
    exit 3
    ;;
esac
echo "gate-status: GitHub refused the status: $out"
exit 1
