#!/usr/bin/env bash
set -euo pipefail

# Enforce two release invariants for the TTAPI CLI:
# 1. cli/VERSION, cli/internal/commands/root.go (var Version), and
#    backend/internal/handler/cli_release.go (CLILatestVersionFallback) always match.
# 2. Whenever CLI source/skill files change relative to BASE_REF, cli/VERSION
#    must be bumped to a strictly higher Semver so every client detects the update.

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

paths=(cli/ backend/internal/handler/cli_release.go)
BASE_REF="${1:-}"
if [[ -z "$BASE_REF" ]]; then
  # Dirty release inputs belong to the next release, not the previous commit.
  # Do not let a bump already in HEAD excuse a new local edit.
  dirty=$(git status --porcelain --untracked-files=all -- "${paths[@]}")
  if [[ -n "$dirty" ]]; then
    BASE_REF=HEAD
  elif git rev-parse --verify --quiet 'fork/main^{commit}' >/dev/null && [[ $(git rev-parse fork/main) != $(git rev-parse HEAD) ]]; then
    BASE_REF=fork/main
  else
    BASE_REF=HEAD^1
  fi
fi
BASE_COMMIT=$(git rev-parse --verify --end-of-options "${BASE_REF}^{commit}") || {
  echo "ERROR: missing CLI baseline $BASE_REF; use a full checkout" >&2
  exit 1
}
BASE=$(git merge-base "$BASE_COMMIT" HEAD) || {
  echo "ERROR: no merge base for $BASE_REF; fetch full history" >&2
  exit 1
}

semver_valid() {
  [[ "$1" =~ ^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$ ]]
}

semver_gt() {
  local IFS=.
  local -a a b
  read -ra a <<< "$1"
  read -ra b <<< "$2"
  for i in 0 1 2; do
    local ai=$((10#${a[i]:-0}))
    local bi=$((10#${b[i]:-0}))
    if (( ai > bi )); then return 0; fi
    if (( ai < bi )); then return 1; fi
  done
  return 1
}

CURRENT_VER=$(cat cli/VERSION)
if ! semver_valid "$CURRENT_VER"; then
  echo "ERROR: cli/VERSION has invalid semver: '$CURRENT_VER'" >&2
  exit 1
fi

ROOT_GO_VER="$(sed -n 's/^var Version = "\([^"]*\)"$/\1/p' cli/internal/commands/root.go)"
BACKEND_VER="$(sed -n 's/^[[:space:]]*CLILatestVersionFallback = "\([^"]*\)"$/\1/p' backend/internal/handler/cli_release.go)"

if [ "$ROOT_GO_VER" != "$CURRENT_VER" ] || [ "$BACKEND_VER" != "$CURRENT_VER" ]; then
  echo "ERROR: CLI version mismatch across files:" >&2
  echo "  cli/VERSION:                              $CURRENT_VER" >&2
  echo "  cli/internal/commands/root.go:            $ROOT_GO_VER" >&2
  echo "  backend/internal/handler/cli_release.go:  $BACKEND_VER" >&2
  exit 1
fi

# Keep separate commands: a successful final sort must not mask a failed Git read.
committed=$(git diff --name-only "$BASE" HEAD -- "${paths[@]}")
staged=$(git diff --name-only --cached HEAD -- "${paths[@]}")
working=$(git diff --name-only -- "${paths[@]}")
untracked=$(git ls-files --others --exclude-standard -- "${paths[@]}")
CHANGED_FILES=$(printf '%s\n' "$committed" "$staged" "$working" "$untracked" | sed '/^$/d' | sort -u)
if [[ -z "$CHANGED_FILES" ]]; then
  echo "OK: CLI version synced at $CURRENT_VER (no CLI changes since $BASE_REF)"
  exit 0
fi
BASE_VER=$(git show "$BASE:cli/VERSION")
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
