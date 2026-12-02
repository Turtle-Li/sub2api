#!/usr/bin/env bash
set -euo pipefail

# Sync all collectible card WebP assets to Tencent Cloud COS (backed by Tencent CDN).
# Usage:
#   COS_BUCKET=ttswitch-1309919944 COS_REGION=ap-shanghai COS_PREFIX=public/sub2api-cards \
#   CDN_BASE_URL=https://download.totools.cn/public/sub2api-cards \
#   ./scripts/sync-card-assets-to-cos.sh [--dry-run] [--version 1]
#
# Requirements:
#   - coscli (https://cloud.tencent.com/document/product/436/63143) or tccli + valid credentials.
#   - Never store credentials in this repository.

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ASSETS_DIR="${ROOT_DIR}/frontend/src/assets/cards"
IMAGE_VERSION="${IMAGE_VERSION:-1}"
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --version)
      IMAGE_VERSION="$2"
      shift 2
      ;;
    *)
      echo "Unknown argument: $1" >&2
      exit 1
      ;;
  esac
done

COS_BUCKET="${COS_BUCKET:-}"
COS_REGION="${COS_REGION:-ap-shanghai}"
COS_PREFIX="${COS_PREFIX:-public/sub2api-cards}"
COS_PREFIX="${COS_PREFIX#/}"
COS_PREFIX="${COS_PREFIX%/}"
CDN_BASE_URL="${CDN_BASE_URL:-}"

if [[ ! -d "${ASSETS_DIR}" ]]; then
  echo "Card assets directory not found: ${ASSETS_DIR}" >&2
  exit 1
fi

FILE_COUNT=$(find "${ASSETS_DIR}" -maxdepth 1 -name '*.webp' | wc -l | tr -d ' ')
TOTAL_SIZE=$(du -sh "${ASSETS_DIR}" | awk '{print $1}')
echo "Found ${FILE_COUNT} WebP card assets (${TOTAL_SIZE}) in ${ASSETS_DIR}"
echo "Target COS path: cos://${COS_BUCKET:-<COS_BUCKET>}/${COS_PREFIX}/v${IMAGE_VERSION}/"

if [[ ${DRY_RUN} -eq 1 ]]; then
  echo "[dry-run] Cache-Control: public, max-age=31536000, immutable"
  echo "[dry-run] Content-Type: image/webp"
  if [[ -n "${CDN_BASE_URL}" ]]; then
    echo "[dry-run] Admin card_assets_base_url => ${CDN_BASE_URL%/}"
  fi
  exit 0
fi

if [[ -z "${COS_BUCKET}" ]]; then
  echo "Error: COS_BUCKET is required (e.g. COS_BUCKET=ttswitch-1309919944)." >&2
  exit 1
fi

if command -v coscli >/dev/null 2>&1; then
  coscli sync "${ASSETS_DIR}/" "cos://${COS_BUCKET}/${COS_PREFIX}/v${IMAGE_VERSION}/" \
    --include '.*\.webp$' \
    --meta "Cache-Control:public, max-age=31536000, immutable#Content-Type:image/webp" \
    -r
else
  echo "Error: coscli not found. Install coscli or configure Tencent Cloud COS CLI before uploading." >&2
  exit 1
fi

echo "Sync complete!"
if [[ -n "${CDN_BASE_URL}" ]]; then
  echo "Set Admin -> Rewards -> Card Collection -> card_assets_base_url to:"
  echo "  ${CDN_BASE_URL%/}"
fi
