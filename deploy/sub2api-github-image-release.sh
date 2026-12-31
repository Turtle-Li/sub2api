#!/usr/bin/env bash

# Receive one zstd-compressed Docker archive from the restricted GitHub Actions
# SSH account, verify the exact transport digest and immutable build labels,
# load it into Docker, and hand it to the existing blue-green release helper.
# No source checkout, dependency download, or compilation occurs on the
# production host.

set -Eeuo pipefail

CUTOVER_ARGS=()
if [ "${1:-}" = --force-cutover ]; then
  # The restricted GitHub SSH trigger still passes exactly three fixed
  # arguments. Only a direct privileged operator can request this override.
  [ "$(id -u)" -eq 0 ] && [[ "${2:-}" =~ ^INC-[A-Za-z0-9][A-Za-z0-9._-]{0,58}$ ]] \
    || { echo '--force-cutover requires root and an INC-<incident-id> argument' >&2; exit 2; }
  CUTOVER_ARGS=(--force-cutover "$2")
  shift 2
fi
if [ "$#" -ne 3 ]; then
  echo "Usage: sub2api-github-image-release.sh COMMIT VERSION ARCHIVE_DIGEST" >&2
  exit 2
fi

COMMIT="$1"
VERSION="$2"
EXPECTED_ARCHIVE_DIGEST="$3"

CONFIG_FILE="${SUB2API_AUTODEPLOY_CONFIG_FILE:-/etc/sub2api-autodeploy.env}"
if [ -r "$CONFIG_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$CONFIG_FILE"
  set +a
fi

APP_DIR="${SUB2API_APP_DIR:-/opt/sub2api}"
RELEASE_HELPER="${SUB2API_SERVER_RELEASE_HELPER:-${APP_DIR}/scripts/sub2api-server-release.sh}"
UPLOAD_ROOT="${SUB2API_GITHUB_IMAGE_UPLOAD_ROOT:-/var/lib/sub2api-autodeploy/incoming}"
LOG_ROOT="${SUB2API_RELEASE_LOG_DIR:-/var/log/sub2api-release}"
LOCK_FILE="${SUB2API_GITHUB_IMAGE_LOCK_FILE:-/var/lock/sub2api-github-image.lock}"
MAX_UPLOAD_BYTES="${SUB2API_GITHUB_IMAGE_MAX_BYTES:-1073741824}"
POST_LOAD_SETTLE_MAX_SECONDS="${SUB2API_GITHUB_IMAGE_POST_LOAD_SETTLE_MAX_SECONDS:-120}"
POST_LOAD_SETTLE_INTERVAL_SECONDS="${SUB2API_GITHUB_IMAGE_POST_LOAD_SETTLE_INTERVAL_SECONDS:-2}"
MEMORY_PRESSURE_PROC_FILE="${SUB2API_MEMORY_PRESSURE_PROC_FILE:-/proc/pressure/memory}"
MEMORY_MEMINFO_PROC_FILE="${SUB2API_MEMORY_MEMINFO_PROC_FILE:-/proc/meminfo}"
MEMORY_POLICY_FILE="${SUB2API_MEMORY_POLICY_FILE:-${APP_DIR}/.sub2api-release-memory.json}"
PUBLIC_HEALTH_URL="${SUB2API_PUBLIC_HEALTH_URL:-https://www.turtleligpt.com/health}"
PRODUCTION_REPO_URL="${SUB2API_AUTODEPLOY_PRODUCTION_REPO_URL:-}"
EXPECTED_SOURCE="${SUB2API_GITHUB_IMAGE_SOURCE:-${PRODUCTION_REPO_URL%.git}}"

SHORT_COMMIT="${COMMIT:0:8}"
RUN_ID="gha-$(date '+%Y%m%d-%H%M%S')-${SHORT_COMMIT}-$$"
LOG_DIR="${LOG_ROOT}/${RUN_ID}"
LOAD_LOG="${LOG_DIR}/image-load.log"
INCOMING_IMAGE="sub2api:github-${COMMIT}"
RELEASE_IMAGE="sub2api:auto-$(date '+%Y%m%d-%H%M%S')-${SHORT_COMMIT}"
ARCHIVE=""
IMAGE_LOAD_ATTEMPTED=false

timestamp() {
  date '+%Y-%m-%d %H:%M:%S'
}

log() {
  printf '[%s] %s\n' "$(timestamp)" "$*"
}

die() {
  log "ERROR: $*" >&2
  log "Server logs: ${LOG_DIR}" >&2
  exit 1
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

wait_for_post_load_memory_psi() {
  if [ "$POST_LOAD_SETTLE_MAX_SECONDS" -eq 0 ]; then
    return 0
  fi
  if [ ! -r "$MEMORY_PRESSURE_PROC_FILE" ] && [ ! -r "$MEMORY_MEMINFO_PROC_FILE" ]; then
    return 0
  fi

  python3 - "$MEMORY_PRESSURE_PROC_FILE" "$POST_LOAD_SETTLE_MAX_SECONDS" "$POST_LOAD_SETTLE_INTERVAL_SECONDS" "$MEMORY_MEMINFO_PROC_FILE" "$MEMORY_POLICY_FILE" <<'PY' || true
import json
import re
import sys
import time
from pathlib import Path

proc_file = Path(sys.argv[1])
max_seconds = int(sys.argv[2])
interval = int(sys.argv[3])
meminfo_file = Path(sys.argv[4])
policy_file = Path(sys.argv[5])
max_some = 5.0
max_full = 1.0


def read_psi():
    if not proc_file.is_file():
        return None
    psi = {}
    for line in proc_file.read_text(encoding="ascii").splitlines():
        match = re.fullmatch(
            r"(some|full) avg10=([0-9.]+) avg60=[0-9.]+ avg300=[0-9.]+ total=[0-9]+",
            line,
        )
        if match is None or match[1] in psi:
            return None
        psi[match[1]] = float(match[2])
    if psi.keys() != {"some", "full"}:
        return None
    return psi


def read_before_start_floor():
    try:
        if policy_file.is_symlink() or not policy_file.is_file():
            return None
        policy = json.loads(policy_file.read_text(encoding="utf-8"))
        floor = policy.get("before-start") if isinstance(policy, dict) else None
        if type(floor) is int and floor > 0:
            return float(floor)
    except (OSError, ValueError):
        return None
    return None


def read_mem_available_mib():
    try:
        if not meminfo_file.is_file():
            return None
        for line in meminfo_file.read_text(encoding="ascii").splitlines():
            fields = line.split()
            if len(fields) == 3 and fields[0] == "MemAvailable:" and fields[2] == "kB":
                return int(fields[1]) / 1024.0
    except (OSError, ValueError):
        return None
    return None


def psi_elevated(psi):
    return psi is not None and (psi["some"] >= max_some or psi["full"] >= max_full)


def mem_low(avail, floor):
    return floor is not None and avail is not None and avail < floor


def status_detail(psi, avail, floor):
    parts = []
    if psi is not None:
        parts.append(f"some={psi['some']:.2f}%, full={psi['full']:.2f}%")
    if floor is not None and avail is not None:
        parts.append(f"avail={avail:.1f}MiB/{floor:.0f}MiB")
    return ", ".join(parts)


floor = read_before_start_floor()
try:
    current_psi = read_psi()
except OSError:
    current_psi = None
current_avail = read_mem_available_mib() if floor is not None else None

if not psi_elevated(current_psi) and not mem_low(current_avail, floor):
    sys.exit(0)

start = time.monotonic()
deadline = start + max_seconds
print(
    f"Waiting up to {max_seconds}s for post-load memory PSI to settle "
    f"({status_detail(current_psi, current_avail, floor)})",
    flush=True,
)
while True:
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        elapsed = time.monotonic() - start
        print(
            f"Post-load memory PSI remained elevated after {elapsed:.1f}s "
            f"({status_detail(current_psi, current_avail, floor)}); "
            "deferring to release memory gate",
            flush=True,
        )
        sys.exit(0)
    time.sleep(min(interval, remaining))
    try:
        current_psi = read_psi()
    except OSError:
        current_psi = None
    current_avail = read_mem_available_mib() if floor is not None else None
    if current_psi is None and current_avail is None:
        sys.exit(0)
    if not psi_elevated(current_psi) and not mem_low(current_avail, floor):
        elapsed = time.monotonic() - start
        print(
            f"Post-load memory PSI settled after {elapsed:.1f}s "
            f"({status_detail(current_psi, current_avail, floor)})",
            flush=True,
        )
        sys.exit(0)
PY
}

cleanup() {
  local exit_code=$?
  trap - EXIT INT TERM
  if [ -n "$ARCHIVE" ] && [ -f "$ARCHIVE" ]; then
    rm -f "$ARCHIVE"
  fi
  if [ "$IMAGE_LOAD_ATTEMPTED" = "true" ]; then
    docker image rm "$INCOMING_IMAGE" >/dev/null 2>&1 || true
  fi
  exit "$exit_code"
}
trap cleanup EXIT INT TERM

case "$COMMIT" in
  *[!0-9a-f]*|'') die "invalid commit" ;;
esac
[ "${#COMMIT}" -eq 40 ] || die "commit must be a full 40-character SHA"
case "$VERSION" in
  ''|*[!0-9A-Za-z._+-]*) die "invalid version" ;;
esac
[ "${#VERSION}" -le 64 ] || die "version is too long"
case "$EXPECTED_ARCHIVE_DIGEST" in
  sha256:*) ;;
  *) die "archive digest must use sha256" ;;
esac
archive_digest_hex="${EXPECTED_ARCHIVE_DIGEST#sha256:}"
case "$archive_digest_hex" in
  *[!0-9a-f]*|'') die "invalid archive digest" ;;
esac
[ "${#archive_digest_hex}" -eq 64 ] || die "archive digest must contain 64 hex characters"
case "$MAX_UPLOAD_BYTES" in
  ''|*[!0-9]*) die "SUB2API_GITHUB_IMAGE_MAX_BYTES must be a positive integer" ;;
esac
[ "$MAX_UPLOAD_BYTES" -gt 0 ] || die "SUB2API_GITHUB_IMAGE_MAX_BYTES must be positive"
case "$POST_LOAD_SETTLE_MAX_SECONDS" in
  ''|*[!0-9]*) die "SUB2API_GITHUB_IMAGE_POST_LOAD_SETTLE_MAX_SECONDS must be a non-negative integer" ;;
esac
case "$POST_LOAD_SETTLE_INTERVAL_SECONDS" in
  ''|*[!0-9]*) die "SUB2API_GITHUB_IMAGE_POST_LOAD_SETTLE_INTERVAL_SECONDS must be a positive integer" ;;
esac
[ "$POST_LOAD_SETTLE_INTERVAL_SECONDS" -gt 0 ] || die "SUB2API_GITHUB_IMAGE_POST_LOAD_SETTLE_INTERVAL_SECONDS must be positive"
case "$EXPECTED_SOURCE" in
  https://github.com/*) ;;
  *) die "SUB2API_GITHUB_IMAGE_SOURCE must be an https://github.com URL" ;;
esac
case "$EXPECTED_SOURCE" in
  *$'\n'*|*$'\r'*|*' '*) die "SUB2API_GITHUB_IMAGE_SOURCE must not contain whitespace" ;;
esac

for command_name in docker flock head python3 sha256sum tar wc zstd; do
  require_cmd "$command_name"
done
[ -x "$RELEASE_HELPER" ] || die "release helper is missing or not executable: ${RELEASE_HELPER}"

mkdir -p "$UPLOAD_ROOT" "$LOG_DIR"
exec 9>"$LOCK_FILE"
flock -n 9 || die "another GitHub image upload or release is already running"

ARCHIVE="$(mktemp "${UPLOAD_ROOT}/image.XXXXXX.tar.zst")"
log "Receiving GitHub-built image for ${COMMIT} (maximum ${MAX_UPLOAD_BYTES} bytes)"
head -c "$((MAX_UPLOAD_BYTES + 1))" >"$ARCHIVE"
archive_bytes="$(wc -c <"$ARCHIVE" | tr -d '[:space:]')"
[ "$archive_bytes" -gt 0 ] || die "image archive is empty"
[ "$archive_bytes" -le "$MAX_UPLOAD_BYTES" ] || die "image archive exceeds the configured size limit"
actual_archive_digest="sha256:$(sha256sum "$ARCHIVE" | awk '{print $1}')"
[ "$actual_archive_digest" = "$EXPECTED_ARCHIVE_DIGEST" ] \
  || die "archive digest mismatch: expected ${EXPECTED_ARCHIVE_DIGEST}, got ${actual_archive_digest}"
zstd -t --quiet "$ARCHIVE" || die "image archive failed zstd validation"

if ! zstd -dc -- "$ARCHIVE" \
  | tar -xOf - manifest.json \
  | python3 -c '
import json
import sys

expected = sys.argv[1]
manifest = json.load(sys.stdin)
if len(manifest) != 1:
    raise SystemExit("archive must contain exactly one image")
tags = manifest[0].get("RepoTags") or []
if tags != [expected]:
    raise SystemExit(f"archive tag mismatch: {tags!r}")
' "$INCOMING_IMAGE"; then
  die "Docker archive manifest validation failed"
fi

log "Loading validated Docker archive"
IMAGE_LOAD_ATTEMPTED=true
if ! zstd -dc -- "$ARCHIVE" | docker image load >"$LOAD_LOG" 2>&1; then
  tail -100 "$LOAD_LOG" >&2 || true
  die "docker image load failed"
fi

# Docker/containerd may reserialize image metadata during both save and load,
# so daemon-local image/config IDs are diagnostic values, not transport
# identities. The archive digest above protects the exact uploaded bytes.
actual_image_id="$(docker image inspect "$INCOMING_IMAGE" --format '{{.Id}}' 2>/dev/null || true)"
case "$actual_image_id" in
  sha256:*) ;;
  *) die "loaded image ID is invalid: ${actual_image_id:-missing}" ;;
esac
actual_image_id_hex="${actual_image_id#sha256:}"
case "$actual_image_id_hex" in
  *[!0-9a-f]*|'') die "loaded image ID is invalid: ${actual_image_id}" ;;
esac
[ "${#actual_image_id_hex}" -eq 64 ] || die "loaded image ID must contain 64 hex characters"
[ "$(docker image inspect "$INCOMING_IMAGE" --format '{{.Architecture}}')" = "amd64" ] \
  || die "image architecture is not amd64"
[ "$(docker image inspect "$INCOMING_IMAGE" --format '{{.Os}}')" = "linux" ] \
  || die "image operating system is not linux"
[ "$(docker image inspect "$INCOMING_IMAGE" --format '{{index .Config.Labels "org.opencontainers.image.source"}}')" = "$EXPECTED_SOURCE" ] \
  || die "image source label does not match ${EXPECTED_SOURCE}"
[ "$(docker image inspect "$INCOMING_IMAGE" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')" = "$COMMIT" ] \
  || die "image revision label does not match ${COMMIT}"
[ "$(docker image inspect "$INCOMING_IMAGE" --format '{{index .Config.Labels "org.opencontainers.image.version"}}')" = "$VERSION" ] \
  || die "image version label does not match ${VERSION}"

docker tag "$INCOMING_IMAGE" "$RELEASE_IMAGE"

# Release the uploaded compressed archive immediately after docker image load
# succeeds so its disk space and page cache do not linger into the blue-green
# memory gate or dual-slot startup window.
if [ -n "$ARCHIVE" ] && [ -f "$ARCHIVE" ]; then
  rm -f "$ARCHIVE"
  ARCHIVE=""
fi

cat >"${LOG_DIR}/candidate.env" <<EOF
run_id=${RUN_ID}
source_commit=${COMMIT}
version=${VERSION}
archive_digest=${EXPECTED_ARCHIVE_DIGEST}
loaded_image_id=${actual_image_id}
incoming_image=${INCOMING_IMAGE}
release_image=${RELEASE_IMAGE}
archive_bytes=${archive_bytes}
EOF

wait_for_post_load_memory_psi

log "Archive digest and image identity verified; starting blue-green release with ${RELEASE_IMAGE}"
if ! "$RELEASE_HELPER" ${CUTOVER_ARGS[@]+"${CUTOVER_ARGS[@]}"} \
  --prebuilt "$RELEASE_IMAGE" "$COMMIT" "$VERSION" "$PUBLIC_HEALTH_URL" "$RUN_ID"; then
  die "blue-green release rejected or rolled back the GitHub-built image"
fi

docker image rm "$INCOMING_IMAGE" >>"${LOG_DIR}/image-cleanup.log" 2>&1 || true
IMAGE_LOAD_ATTEMPTED=false
log "GitHub-built release completed without production-side compilation: ${RELEASE_IMAGE}"
