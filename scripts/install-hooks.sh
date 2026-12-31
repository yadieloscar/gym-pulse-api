#!/usr/bin/env bash
#
# Turns on this repository's Git hooks (scripts/hooks) for this clone and all
# of its worktrees. Run once. A branch that has no scripts/hooks has no hooks.

set -euo pipefail

cd "$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
git config core.hooksPath scripts/hooks
echo "Git hooks on: core.hooksPath = scripts/hooks (pre-push refuses a push without a passing ./scripts/gate.sh)"
