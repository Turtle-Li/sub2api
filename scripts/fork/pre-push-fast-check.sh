#!/usr/bin/env bash
# Fast local pre-push incremental check to catch common CI failures (lint, unit
# tests on touched packages, migration guard, frontend typecheck, workflow tests)
# in ~30-90 seconds before pushing to fork/main.
set -euo pipefail

BASE_REF="${1:-fork/main}"
REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

if ! git rev-parse --verify "${BASE_REF}" >/dev/null 2>&1; then
  echo "Base ref '${BASE_REF}' not found; pass an explicit base ref, e.g. HEAD~1" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf -- "$TMP_DIR"' EXIT
RAW_PATHS="${TMP_DIR}/raw.nul"
SORTED_PATHS="${TMP_DIR}/sorted.nul"

# Explicit step-by-step Git discovery (never hidden inside process substitution)
# so any Git or sort error aborts immediately instead of silently skipping checks.
{
  git diff -z --no-renames --name-only "${BASE_REF}...HEAD"
  git diff -z --no-renames --name-only
  git diff -z --no-renames --name-only --cached
  git ls-files -z --others --exclude-standard
} > "$RAW_PATHS"
sort -zu "$RAW_PATHS" > "$SORTED_PATHS"

CHANGED_PATHS=()
while IFS= read -r -d '' rel; do
  [ -n "$rel" ] && CHANGED_PATHS+=("$rel")
done < "$SORTED_PATHS"

if [ "${#CHANGED_PATHS[@]}" -eq 0 ]; then
  echo "No changed files compared to ${BASE_REF}."
  exit 0
fi

echo "==> Pre-push fast check against ${BASE_REF} (${#CHANGED_PATHS[@]} touched path(s))"

CANDIDATE_GO_DIRS=()
need_migration=0
need_frontend=0
need_deploy=0
need_arch_guard=0

for rel in "${CHANGED_PATHS[@]}"; do
  case "$rel" in
    backend/*.go)
      dir_rel="$(dirname "${rel#backend/}")"
      if [ "$dir_rel" = "." ]; then
        CANDIDATE_GO_DIRS+=(".")
      else
        CANDIDATE_GO_DIRS+=("./${dir_rel}")
      fi
      ;;
  esac
  case "$rel" in
    backend/migrations/*)
      need_migration=1
      ;;
  esac
  case "$rel" in
    frontend/*)
      need_frontend=1
      ;;
  esac
  case "$rel" in
    .github/workflows/*|deploy/*|Dockerfile|scripts/fork/*)
      need_deploy=1
      ;;
  esac
  case "$rel" in
    backend/*|cli/*|deploy/*|services/sub2-ext/*|AGENTS.md|*/AGENTS.md|docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)
      need_arch_guard=1
      ;;
  esac
done

if [ "${#CANDIDATE_GO_DIRS[@]}" -gt 0 ]; then
  UNIQUE_GO_DIRS_FILE="${TMP_DIR}/go_dirs.txt"
  printf '%s\n' "${CANDIDATE_GO_DIRS[@]}" | sort -u > "$UNIQUE_GO_DIRS_FILE"

  TESTABLE_GO_PKGS=()
  while IFS= read -r dir; do
    [ -n "$dir" ] || continue
    dir_fs="backend/${dir#./}"
    if [ ! -d "$dir_fs" ]; then
      continue
    fi
    GO_LIST_OUT="${TMP_DIR}/go_list.json"
    GO_LIST_ERR="${TMP_DIR}/go_list.err"
    set +e
    (cd backend && go list -tags=unit -e -json "$dir") >"$GO_LIST_OUT" 2>"$GO_LIST_ERR"
    go_list_rc=$?
    set -e
    if [ "$go_list_rc" -ne 0 ]; then
      echo "ERROR: go list failed for ${dir} (rc=${go_list_rc}):" >&2
      cat "$GO_LIST_ERR" >&2
      exit 1
    fi
    pkg_status="$(
      python3 - "$GO_LIST_OUT" "$dir" <<'PY'
import json, sys
raw = open(sys.argv[1], encoding="utf-8").read().strip()
pkg_dir = sys.argv[2]
if not raw:
    sys.exit(f"go list returned empty output for {pkg_dir}")
obj = json.loads(raw)
err = obj.get("Error")
if err:
    msg = err.get("Err", "") if isinstance(err, dict) else str(err)
    if "no Go files" in msg or "build constraints exclude all Go files" in msg:
        print("SKIP")
        sys.exit(0)
    sys.exit(f"go list error for {pkg_dir}: {msg}")
print("TEST")
PY
    )"
    if [ "$pkg_status" = "TEST" ]; then
      TESTABLE_GO_PKGS+=("$dir")
    fi
  done < "$UNIQUE_GO_DIRS_FILE"

  if [ "${#TESTABLE_GO_PKGS[@]}" -gt 0 ]; then
    echo "==> Checking ${#TESTABLE_GO_PKGS[@]} changed Go package(s): ${TESTABLE_GO_PKGS[*]}"
    (
      cd backend
      go test -tags=unit -count=1 "${TESTABLE_GO_PKGS[@]}"
      if command -v golangci-lint >/dev/null 2>&1; then
        golangci-lint run "${TESTABLE_GO_PKGS[@]}"
      else
        echo "WARN: golangci-lint not installed locally; running go vet instead" >&2
        go vet -tags=unit "${TESTABLE_GO_PKGS[@]}"
      fi
    )
  fi
fi

if [ "$need_migration" -eq 1 ]; then
  echo "==> Checking fork migration governance"
  PYTHONDONTWRITEBYTECODE=1 python3 scripts/fork/check_fork_migrations.py --ci-check
fi

if [ "$need_frontend" -eq 1 ]; then
  echo "==> Running frontend lint:check & typecheck"
  pnpm --dir frontend run lint:check
  pnpm --dir frontend run typecheck
fi

if [ "$need_deploy" -eq 1 ]; then
  echo "==> Running workflow & deployment contract tests"
  PYTHONDONTWRITEBYTECODE=1 python3 deploy/tests/github-aws-runner-ssh-workflow-test.py -v
  PYTHONDONTWRITEBYTECODE=1 python3 -m unittest -v \
    deploy.tests.test_backend_ci_gate \
    deploy.tests.test_resolve_standby_input \
    scripts/fork/test_go_ci_test_runner.py
  /bin/sh deploy/tests/docker-runtime-resources-test.sh
  /bin/bash deploy/tests/standby-receive-release-test.sh
fi

if [ "$need_arch_guard" -eq 1 ]; then
  echo "==> Running cross-layer architecture guard tests"
  (
    cd backend
    go test -count=1 ./internal/server/routes -run '^TestArchitectureGuard'
  )
fi

echo "==> Pre-push fast check passed."
