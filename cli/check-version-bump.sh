#!/usr/bin/env bash
set -euo pipefail

# Enforce two release invariants for the TTAPI CLI:
# 1. cli/VERSION, cli/internal/commands/root.go (var Version), and
#    backend/internal/handler/cli_release.go (CLILatestVersionFallback) always match.
# 2. Whenever CLI source/skill files change relative to BASE_REF, cli/VERSION
#    must be bumped to a strictly higher Semver so every client detects the update.

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

BASE_REF="${1:-}"
if [ -z "$BASE_REF" ]; then
  if git rev-parse --verify --quiet fork/main >/dev/null; then
    BASE_REF="fork/main"
  elif git rev-parse --verify --quiet HEAD~1 >/dev/null; then
    BASE_REF="HEAD~1"
  fi
fi

semver_valid() {
  [[ "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
}

semver_gt() {
  local IFS=.
  local a=($1) b=($2)
  for i in 0 1 2; do
    local ai=$((10#${a[i]:-0}))
    local bi=$((10#${b[i]:-0}))
    if (( ai > bi )); then return 0; fi
    if (( ai < bi )); then return 1; fi
  done
  return 1
}

CURRENT_VER="$(tr -d '[:space:]' < cli/VERSION)"
if ! semver_valid "$CURRENT_VER"; then
  echo "ERROR: cli/VERSION has invalid semver: '$CURRENT_VER'" >&2
  exit 1
fi

ROOT_GO_VER="$(sed -n 's/^var Version = "\([^"]*\)"$/\1/p' cli/internal/commands/root.go | head -n 1)"
BACKEND_VER="$(sed -n 's/^[[:space:]]*CLILatestVersionFallback = "\([^"]*\)"$/\1/p' backend/internal/handler/cli_release.go | head -n 1)"

if [ "$ROOT_GO_VER" != "$CURRENT_VER" ] || [ "$BACKEND_VER" != "$CURRENT_VER" ]; then
  echo "ERROR: CLI version mismatch across files:" >&2
  echo "  cli/VERSION:                              $CURRENT_VER" >&2
  echo "  cli/internal/commands/root.go:            $ROOT_GO_VER" >&2
  echo "  backend/internal/handler/cli_release.go:  $BACKEND_VER" >&2
  exit 1
fi

if [ -z "$BASE_REF" ]; then
  echo "OK: CLI version synced at $CURRENT_VER (no base ref for diff check)"
  exit 0
fi

# Collect CLI source/skill changes in commits since BASE_REF plus working tree.
CHANGED_FILES="$(
  {
    git diff --name-only "$BASE_REF"...HEAD -- cli/cmd cli/internal cli/skills cli/go.mod cli/go.sum 2>/dev/null || true
    git diff --name-only -- cli/cmd cli/internal cli/skills cli/go.mod cli/go.sum 2>/dev/null || true
    git diff --cached --name-only -- cli/cmd cli/internal cli/skills cli/go.mod cli/go.sum 2>/dev/null || true
  } | sort -u | grep -v '^$' || true
)"

if [ -z "$CHANGED_FILES" ]; then
  echo "OK: CLI version synced at $CURRENT_VER (no CLI source changes since $BASE_REF)"
  exit 0
fi

BASE_VER="$(git show "$BASE_REF:cli/VERSION" 2>/dev/null | tr -d '[:space:]' || true)"
if [ -z "$BASE_VER" ]; then
  echo "OK: CLI version synced at $CURRENT_VER (no cli/VERSION in $BASE_REF)"
  exit 0
fi

if ! semver_valid "$BASE_VER"; then
  echo "ERROR: $BASE_REF:cli/VERSION has invalid semver: '$BASE_VER'" >&2
  exit 1
fi

if ! semver_gt "$CURRENT_VER" "$BASE_VER"; then
  echo "ERROR: CLI files changed since $BASE_REF, but cli/VERSION was not bumped ($BASE_VER -> $CURRENT_VER)." >&2
  echo "Bump cli/VERSION (e.g. patch version) together with cli/internal/commands/root.go and backend/internal/handler/cli_release.go." >&2
  echo "Changed CLI files:" >&2
  echo "$CHANGED_FILES" | sed 's/^/  - /' >&2
  exit 1
fi

echo "OK: CLI version bumped $BASE_VER -> $CURRENT_VER and synced across all 3 sources."
