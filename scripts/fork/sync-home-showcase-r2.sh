#!/usr/bin/env bash
# Sync frontend homepage showcase & CLI showcase assets to a Cloudflare R2 bucket.
#
# All endpoint/bucket/credential inputs come strictly from runtime environment
# variables (compatible with `infra-vault run-item-env` or an owner shell);
# never hardcode production bucket names, domains, or keys in this script.
#
# Required env vars:
#   R2_ENDPOINT             e.g. https://<account_id>.r2.cloudflarestorage.com
#   R2_BUCKET               Target R2 bucket name
#   AWS_ACCESS_KEY_ID       R2 S3 API Access Key ID
#   AWS_SECRET_ACCESS_KEY   R2 S3 API Secret Access Key
#
# Optional env vars:
#   R2_KEY_PREFIX           Optional prefix inside the bucket (default: empty)
#   CACHE_CONTROL           default: public, max-age=31536000, immutable
#
# Usage:
#   bash scripts/fork/sync-home-showcase-r2.sh --dry-run
#   bash scripts/fork/sync-home-showcase-r2.sh
set -euo pipefail

DRY_RUN=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    -h|--help)
      sed -n '2,22p' "$0"
      exit 0
      ;;
    *)
      echo "Unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

command -v aws >/dev/null 2>&1 || {
  echo "ERROR: aws CLI is required (install via: brew install awscli)" >&2
  exit 1
}

: "${R2_ENDPOINT:?R2_ENDPOINT is required (e.g. https://<account_id>.r2.cloudflarestorage.com)}"
: "${R2_BUCKET:?R2_BUCKET is required}"
: "${AWS_ACCESS_KEY_ID:?AWS_ACCESS_KEY_ID is required}"
: "${AWS_SECRET_ACCESS_KEY:?AWS_SECRET_ACCESS_KEY is required}"

REPO_ROOT="$(git rev-parse --show-toplevel)"
HOME_DIR="${REPO_ROOT}/frontend/src/assets/home-showcase"
CLI_DIR="${REPO_ROOT}/frontend/src/assets/cli-showcase"
PREFIX="${R2_KEY_PREFIX:-}"
PREFIX="${PREFIX#/}"
PREFIX="${PREFIX%/}"
CACHE_CONTROL="${CACHE_CONTROL:-public, max-age=31536000, immutable}"

if [ ! -d "$HOME_DIR" ] || [ ! -d "$CLI_DIR" ]; then
  echo "ERROR: showcase asset directories not found under ${REPO_ROOT}/frontend/src/assets" >&2
  exit 1
fi

build_dest() {
  local sub="$1"
  if [ -n "$PREFIX" ]; then
    printf 's3://%s/%s/%s/' "$R2_BUCKET" "$PREFIX" "$sub"
  else
    printf 's3://%s/%s/' "$R2_BUCKET" "$sub"
  fi
}

sync_dir() {
  local src="$1"
  local sub="$2"
  local dest
  dest="$(build_dest "$sub")"
  echo "==> Syncing ${sub} -> ${dest}"
  local args=(
    s3 sync "$src" "$dest"
    --endpoint-url "$R2_ENDPOINT"
    --region auto
    --cache-control "$CACHE_CONTROL"
    --no-progress
    --exclude ".DS_Store"
  )
  if [ "$DRY_RUN" -eq 1 ]; then
    args+=(--dryrun)
  fi
  AWS_DEFAULT_REGION=auto AWS_EC2_METADATA_DISABLED=true aws "${args[@]}"
}

sync_dir "$HOME_DIR" "home-showcase"
sync_dir "$CLI_DIR" "cli-showcase"

echo "==> Done (dry_run=${DRY_RUN})."
