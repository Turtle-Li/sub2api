#!/usr/bin/env bash

# Recover the currently selected Sub2API runtime after a host or Docker
# restart.  This is deliberately a narrow, Type=oneshot repair path: it
# never builds or pulls an image, and delegates every Caddy switch to the
# existing blue-green helper which owns the bind-mount/startup-file safety
# protocol.

set -Eeuo pipefail

# Use the same root-owned configuration file as the release helpers.  systemd
# supplies it as an EnvironmentFile too, while sourcing it here makes a manual
# invocation resolve the same non-secret settings.
CONFIG_FILE="${SUB2API_RUNTIME_GUARD_CONFIG_FILE:-/etc/sub2api-autodeploy.env}"
if [ -r "$CONFIG_FILE" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$CONFIG_FILE"
  set +a
fi

APP_DIR="${SUB2API_APP_DIR:-/opt/sub2api}"
CADDYFILE="${SUB2API_RUNTIME_GUARD_CADDYFILE:-${APP_DIR}/Caddyfile}"
CADDY_TRANSACTION_PATH="${APP_DIR}/.gcp-tw-caddy-transaction.env"
CADDY_CUSTOMER_HOST_TRANSACTION_PATH="${APP_DIR}/.cf-opt-totools-caddy.env"
CADDY_SWITCH_TRANSACTION_PATH="${APP_DIR}/.sub2api-blue-green-caddy-transaction.env"
CADDY_CONTAINER="${SUB2API_CADDY_CONTAINER:-sub2api-caddy}"
CADDY_CONFIG_PATH="${SUB2API_RUNTIME_GUARD_CADDY_CONFIG_PATH:-/etc/caddy/Caddyfile}"
IMAGE_ROUTE_CONTRACT_VERIFIER="${SUB2API_IMAGE_ROUTE_CONTRACT_VERIFIER:-${APP_DIR}/scripts/verify_image_route_contract.py}"
IMAGE_ROUTE_API_HOST="${SUB2API_IMAGE_ROUTE_API_HOST:-api.turtleligpt.com}"
POSTGRES_CONTAINER="${SUB2API_RUNTIME_GUARD_POSTGRES_CONTAINER:-sub2api-postgres}"
REDIS_CONTAINER="${SUB2API_RUNTIME_GUARD_REDIS_CONTAINER:-sub2api-redis}"
# An unset mode retains the legacy local-dependency behavior. An explicitly
# blank or unknown value is rejected rather than touching the wrong runtime.
DEPENDENCY_MODE="${SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE-local}"
BLUE_GREEN_SCRIPT="${SUB2API_RUNTIME_GUARD_BLUE_GREEN_SCRIPT:-${APP_DIR}/scripts/sub2api-blue-green-release.sh}"
NODE_STATE_SCRIPT="${SUB2API_NODE_STATE_SCRIPT:-${APP_DIR}/scripts/sub2api-node-state.sh}"
PUBLIC_HEALTH_URL="${SUB2API_PUBLIC_HEALTH_URL:-https://www.turtleligpt.com/health}"
PUBLIC_HEALTH_RESOLVE="${SUB2API_PUBLIC_HEALTH_RESOLVE:-}"
STATE_DIR="${SUB2API_RUNTIME_GUARD_STATE_DIR:-/var/lib/sub2api-runtime-guard}"
FAILURE_FILE="${STATE_DIR}/last-failure.env"

# The retry controls cover container health, the Caddy admin API, and the
# fallback's in-container health endpoint.  Cooldown starts only after the
# active slot failed its own restart, so a healthy active slot always wins.
RETRY_ATTEMPTS="${SUB2API_RUNTIME_GUARD_RETRY_ATTEMPTS:-20}"
RETRY_INTERVAL_SECONDS="${SUB2API_RUNTIME_GUARD_RETRY_INTERVAL_SECONDS:-3}"
COOLDOWN_SECONDS="${SUB2API_RUNTIME_GUARD_COOLDOWN_SECONDS:-300}"
PUBLIC_HEALTH_ATTEMPTS="${SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_ATTEMPTS:-3}"
PUBLIC_HEALTH_INTERVAL_SECONDS="${SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_INTERVAL_SECONDS:-3}"
PUBLIC_HEALTH_MAX_TIME_SECONDS="${SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_MAX_TIME_SECONDS:-20}"
APP_PORT="${SUB2API_RUNTIME_GUARD_APP_PORT:-8080}"
DUAL_NODE_RUNTIME_ENABLED="${SUB2API_DUAL_NODE_RUNTIME_ENABLED:-false}"
RUNTIME_GUARD_NETWORK="${SUB2API_RUNTIME_GUARD_NETWORK:-sub2api_default}"
RUNTIME_GUARD_DATA_VOLUME="${SUB2API_RUNTIME_GUARD_DATA_VOLUME:-sub2api_sub2api_data}"
EXTERNAL_RUNTIME_ENV_FILE="${SUB2API_EXTERNAL_RUNTIME_ENV_FILE:-}"
EXTERNAL_CA_FILE="${SUB2API_EXTERNAL_CA_FILE:-}"
TRAFFIC_STATE_FILE="${SUB2API_TRAFFIC_STATE_FILE_HOST:-${SUB2API_TRAFFIC_STATE_FILE:-/var/lib/sub2api/runtime/traffic-state}}"
BACKGROUND_STATE_DIR="${SUB2API_BACKGROUND_STATE_DIR_HOST:-/var/lib/sub2api/runtime/background}"
HEALTH_TOKEN_FILE="${SUB2API_INTERNAL_HEALTH_TOKEN_FILE:-${APP_DIR}/secrets/internal-health-token}"
CONTAINER_PG_CA_PATH="/etc/sub2api-db-ca/ca.crt"
CONTAINER_REDIS_CA_PATH="/etc/ssl/certs/sub2api-db-ca.pem"
CONTAINER_TRAFFIC_STATE_PATH="/run/sub2api-runtime/traffic-state"
CONTAINER_BACKGROUND_STATE_PATH="/run/sub2api-runtime/background-state"
CONTAINER_HEALTH_TOKEN_PATH="/run/sub2api-runtime/health-token"
# These names and targets are the fixed blue-green release contract. They are
# intentionally not configurable here: accepting another Vault volume or
# target would let an unreviewed container satisfy recovery verification.
APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME="sub2api_unified_payment_vault"
CONTAINER_UNIFIED_PAYMENT_VAULT_PATH="/run/sub2api-payment-vault"
APPROVED_IMAGE_UPSCALE_VAULT_VOLUME="sub2api_image_upscale_vault"
CONTAINER_IMAGE_UPSCALE_VAULT_PATH="/run/sub2api-upscale-vault"
IMAGE_UPSCALE_VAULT_HELPER="${APP_DIR}/scripts/sub2api-image-upscale-vault-container.sh"
APPROVED_FEISHU_VAULT_VOLUME="sub2api_feishu_vault"
CONTAINER_FEISHU_VAULT_PATH="/run/sub2api-feishu-vault"
APPROVED_DAYPASS_VAULT_VOLUME="sub2api_daypass_vault"
CONTAINER_DAYPASS_VAULT_PATH="/run/sub2api-daypass-vault"
DAYPASS_VAULT_HELPER="${APP_DIR}/scripts/sub2api-daypass-vault-container.sh"
REFUND_ROLLBACK_READINESS_PATH="/internal/refund-rollback-readiness"
BATCH_IMAGE_DELIVERY_COS_ENV_KEYS=(
  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET
)
BATCH_IMAGE_DELIVERY_COS_RAW_ENV_KEYS=(
  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY
)
BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED=false
for batch_image_delivery_cos_key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
  if [ "${!batch_image_delivery_cos_key+x}" = x ]; then
    BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED=true
  fi
done
BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="${BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF:-}"
BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="${BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF:-}"
BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="${BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET:-}"

ACTIVE_CONTAINER=""
ACTIVE_UPSTREAM=""
FALLBACK_CONTAINER=""
FALLBACK_IMAGE=""
# The runtime guard must never promote a historical Phase-A (legacy writer)
# container after the normal-final fixed-egress fences are enabled.  We derive
# the effective mode from the currently selected container rather than from
# the release override (which is intentionally `preserve` in the shared
# config).  An absent setting is the normal/fenced mode and is represented as
# `false`.
ACTIVE_FIXED_EGRESS_MODE=""
ACTIVE_PROCESS_MODE=""
# A successful fallback readiness gate leaves shared admission drained until
# the historical generation has passed every post-switch verification. Keep
# the prior value in memory so only that verified handoff can re-admit it.
REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE=""
LOCAL_RECONCILIATION_RESULT=""
EXTERNAL_ENV_KEYS=(
  DATABASE_HOST DATABASE_PORT DATABASE_USER DATABASE_PASSWORD DATABASE_DBNAME DATABASE_SSLMODE
  REDIS_HOST REDIS_PORT REDIS_USERNAME REDIS_PASSWORD REDIS_DB REDIS_ENABLE_TLS
)
EXTERNAL_OVERRIDE_KEYS=("${EXTERNAL_ENV_KEYS[@]}" PGSSLROOTCERT)
RUNTIME_OVERRIDE_KEYS=(
  SUB2API_TRAFFIC_STATE_FILE SUB2API_BACKGROUND_STATE_FILE SUB2API_INTERNAL_HEALTH_TOKEN_FILE
)

timestamp() {
  date '+%Y-%m-%d %H:%M:%S'
}

log() {
  printf '[%s] %s\n' "$(timestamp)" "$*"
}

die() {
  log "ERROR: $*" >&2
  exit 1
}

RUNTIME_GUARD_SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MAINTENANCE_LOCK_HELPER="${RUNTIME_GUARD_SCRIPT_DIR}/sub2api-maintenance-lock.sh"
[ -r "$MAINTENANCE_LOCK_HELPER" ] && [ ! -L "$MAINTENANCE_LOCK_HELPER" ] \
  || die "maintenance lock helper is missing or unsafe: ${MAINTENANCE_LOCK_HELPER}"
# shellcheck disable=SC1090,SC1091 # Installed alongside this root-owned executable.
. "$MAINTENANCE_LOCK_HELPER"
MAINTENANCE_LOCK_FILE="${SUB2API_MAINTENANCE_LOCK_FILE:-$SUB2API_MAINTENANCE_LOCK_DEFAULT_FILE}"
if ! sub2api_maintenance_lock_validate_configured_path "$MAINTENANCE_LOCK_FILE"; then
  die "unsafe maintenance lock: ${SUB2API_MAINTENANCE_LOCK_ERROR}"
fi

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

require_positive_integer() {
  case "$2" in
    ''|*[!0-9]*) die "$1 must be a positive integer" ;;
  esac
  [ "$2" -gt 0 ] || die "$1 must be a positive integer"
}

require_non_negative_integer() {
  case "$2" in
    ''|*[!0-9]*) die "$1 must be a non-negative integer" ;;
  esac
}

require_bool() {
  case "$2" in
    true|false) ;;
    *) die "$1 must be true or false" ;;
  esac
}

validate_health_resolve() {
  local value="$1" url="$2" host port address extra octet url_authority url_host url_port
  local -a octets
  [ -n "$value" ] || return 0
  case "$value" in
    -*|*$'\n'*|*$'\r'*|*' '*) die "SUB2API_PUBLIC_HEALTH_RESOLVE contains unsupported characters" ;;
  esac
  IFS=: read -r host port address extra <<<"$value"
  [ -n "$host" ] && [ -n "$port" ] && [ -n "$address" ] && [ -z "$extra" ] \
    || die "SUB2API_PUBLIC_HEALTH_RESOLVE must be HOST:PORT:IPV4"
  case "$host" in
    *[!A-Za-z0-9.-]*|.*|*..*|*.) die "SUB2API_PUBLIC_HEALTH_RESOLVE has an invalid host" ;;
  esac
  require_positive_integer SUB2API_PUBLIC_HEALTH_RESOLVE_PORT "$port"
  [ "$port" -le 65535 ] || die "SUB2API_PUBLIC_HEALTH_RESOLVE port is out of range"
  IFS=. read -r -a octets <<<"$address"
  [ "${#octets[@]}" -eq 4 ] || die "SUB2API_PUBLIC_HEALTH_RESOLVE must use IPv4"
  for octet in "${octets[@]}"; do
    case "$octet" in ''|*[!0-9]*) die "SUB2API_PUBLIC_HEALTH_RESOLVE must use IPv4" ;; esac
    [ "$octet" -le 255 ] || die "SUB2API_PUBLIC_HEALTH_RESOLVE must use IPv4"
  done
  case "$url" in
    https://*) url_port=443 ;;
    http://*) url_port=80 ;;
    *) die "SUB2API_PUBLIC_HEALTH_URL must use http or https when an origin override is configured" ;;
  esac
  url_authority="${url#*://}"
  url_authority="${url_authority%%/*}"
  case "$url_authority" in
    *@*|'') die "SUB2API_PUBLIC_HEALTH_URL has an invalid authority" ;;
    *:*)
      url_host="${url_authority%%:*}"
      url_port="${url_authority##*:}"
      ;;
    *) url_host="$url_authority" ;;
  esac
  [ "$url_host" = "$host" ] && [ "$url_port" = "$port" ] \
    || die "SUB2API_PUBLIC_HEALTH_RESOLVE host/port must match SUB2API_PUBLIC_HEALTH_URL"
}

container_exists() {
  docker inspect "$1" >/dev/null 2>&1
}

container_field() {
  docker inspect "$1" --format "$2" 2>/dev/null || true
}

container_running() {
  [ "$(container_field "$1" '{{.State.Running}}')" = "true" ]
}

container_health() {
  container_field "$1" '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}'
}

container_is_healthy() {
  container_running "$1" && [ "$(container_health "$1")" = "healthy" ]
}

container_image() {
  container_field "$1" '{{.Config.Image}}'
}

container_oom_killed() {
  [ "$(container_field "$1" '{{.State.OOMKilled}}')" = "true" ]
}

container_exit_code() {
  container_field "$1" '{{.State.ExitCode}}'
}

validate_external_file_path() {
  local label="$1" path="$2" canonical_path
  case "$path" in /*) ;; *) die "$label must be an absolute path" ;; esac
  case "$path" in
    *$'\n'*|*$'\r'*|*,*|*'|'*) die "$label contains an unsupported path character" ;;
  esac
  canonical_path="$(realpath -e -- "$path")" \
    || die "$label must resolve to an existing canonical file"
  [ "$canonical_path" = "$path" ] \
    || die "$label must not traverse a symlink or contain a non-canonical path"
}

external_value() {
  local key="$1"
  sed -n "/^$key=/ { s/^$key=//; p; q; }" "$EXTERNAL_RUNTIME_ENV_FILE"
}

load_external_runtime_env() {
  local line key value seen_keys
  seen_keys='|'
  validate_external_file_path SUB2API_EXTERNAL_RUNTIME_ENV_FILE "$EXTERNAL_RUNTIME_ENV_FILE"
  [ -f "$EXTERNAL_RUNTIME_ENV_FILE" ] && [ ! -L "$EXTERNAL_RUNTIME_ENV_FILE" ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must be a regular non-symlink file"
  [ "$(stat -c '%u' "$EXTERNAL_RUNTIME_ENV_FILE")" = 0 ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must be owned by root"
  [ "$(stat -c '%a' "$EXTERNAL_RUNTIME_ENV_FILE")" = 600 ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must have mode 0600"

  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      ''|\#*) continue ;;
      *$'\r'*) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains a carriage return" ;;
      *=*) ;;
      *) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE has an invalid entry" ;;
    esac
    key="${line%%=*}"
    value="${line#*=}"
    case "$key" in
      DATABASE_HOST|DATABASE_PORT|DATABASE_USER|DATABASE_PASSWORD|DATABASE_DBNAME|DATABASE_SSLMODE|REDIS_HOST|REDIS_PORT|REDIS_USERNAME|REDIS_PASSWORD|REDIS_DB|REDIS_ENABLE_TLS) ;;
      PGSSLROOTCERT) die "PGSSLROOTCERT is managed from SUB2API_EXTERNAL_CA_FILE" ;;
      *) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains an unsupported key" ;;
    esac
    case "$seen_keys" in
      *"|${key}|"*) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains a duplicate key" ;;
    esac
    seen_keys="${seen_keys}${key}|"
    [ -n "$value" ] || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains an empty required setting"
  done <"$EXTERNAL_RUNTIME_ENV_FILE"

  for key in "${EXTERNAL_ENV_KEYS[@]}"; do
    [ -n "$(external_value "$key")" ] \
      || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE is missing a required setting"
  done
  [ "$(external_value DATABASE_SSLMODE)" = verify-full ] \
    || die "DATABASE_SSLMODE must be verify-full in external dependency mode"
  [ "$(external_value REDIS_ENABLE_TLS)" = true ] \
    || die "REDIS_ENABLE_TLS must be true in external dependency mode"
  for key in DATABASE_PORT REDIS_PORT REDIS_DB; do
    case "$(external_value "$key")" in
      ''|*[!0-9]*) die "$key must be numeric in external dependency mode" ;;
    esac
  done
}

validate_external_ca_file() {
  local mode group_permissions other_permissions
  validate_external_file_path SUB2API_EXTERNAL_CA_FILE "$EXTERNAL_CA_FILE"
  [ -f "$EXTERNAL_CA_FILE" ] && [ ! -L "$EXTERNAL_CA_FILE" ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be a regular non-symlink file"
  [ "$(stat -c '%u' "$EXTERNAL_CA_FILE")" = 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be owned by root"
  mode="$(stat -c '%a' "$EXTERNAL_CA_FILE")"
  case "$mode" in ''|*[!0-9]*) die "could not read SUB2API_EXTERNAL_CA_FILE mode" ;; esac
  other_permissions=$((10#$mode % 10))
  group_permissions=$((10#$mode / 10 % 10))
  [ $((group_permissions & 2)) -eq 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must not be group-writable"
  [ $((other_permissions & 2)) -eq 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must not be other-writable"
  [ $((other_permissions & 4)) -ne 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be readable by container UID 1000"
}

validate_runtime_file() {
  local label="$1" path="$2" expected_uid="$3" expected_gid="$4" expected_mode="$5"
  validate_external_file_path "$label" "$path"
  [ -f "$path" ] && [ ! -L "$path" ] || die "$label must be a regular non-symlink file"
  [ "$(stat -c '%u' "$path")" = "$expected_uid" ] || die "$label has an unexpected owner"
  [ "$(stat -c '%g' "$path")" = "$expected_gid" ] || die "$label has an unexpected group"
  [ "$(stat -c '%a' "$path")" = "$expected_mode" ] || die "$label has an unexpected mode"
}

validate_runtime_files_for_container() {
  local container_name="$1"
  [ "$DUAL_NODE_RUNTIME_ENABLED" = true ] || return 0
  validate_runtime_file SUB2API_TRAFFIC_STATE_FILE "$TRAFFIC_STATE_FILE" 0 0 644
  validate_runtime_file SUB2API_BACKGROUND_STATE_FILE "${BACKGROUND_STATE_DIR}/${container_name}" 0 0 644
  validate_runtime_file SUB2API_INTERNAL_HEALTH_TOKEN_FILE "$HEALTH_TOKEN_FILE" 1000 1000 600
}

environment_value_once() {
  local environment="$1" key="$2"
  printf '%s\n' "$environment" | awk -v expected_key="$key" '
    index($0, expected_key "=") == 1 {
      count += 1
      value = substr($0, length(expected_key) + 2)
    }
    END {
      if (count != 1) exit 1
      print value
    }'
}

parse_batch_image_delivery_cos_vault_reference() {
  local reference="$1" expected_field="$2" body path field component
  local -a components

  case "$reference" in
    vault://*) ;;
    *) return 1 ;;
  esac
  case "$reference" in
    *[[:space:]]*) return 1 ;;
  esac
  body="${reference#vault://}"
  path="${body%%#*}"
  field="${body#*#}"
  [ "$field" != "$body" ] || return 1
  [ "${field#*#}" = "$field" ] || return 1
  case "$path" in
    ''|/*|*/|*//* ) return 1 ;;
  esac
  IFS=/ read -r -a components <<<"$path"
  for component in "${components[@]}"; do
    case "$component" in
      ''|.|..|*[!A-Za-z0-9_.-]*) return 1 ;;
    esac
    [ "${#component}" -le 128 ] || return 1
  done
  [ "$field" = "$expected_field" ] || return 1
  printf '%s\n' "$path"
}

validate_batch_image_delivery_cos_runtime() {
  local key access_path secret_path

  for key in "${BATCH_IMAGE_DELIVERY_COS_RAW_ENV_KEYS[@]}"; do
    [ "${!key+x}" != x ] \
      || die "$key is forbidden; use the dedicated memory-only Vault agent"
  done
  [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
    [ -n "${!key-}" ] \
      || die "$key is required together with the Batch Image COS Vault profile"
  done
  [ "$BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET" = "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/public.sock" ] \
    || die "BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET does not match the mounted agent socket"
  access_path="$(parse_batch_image_delivery_cos_vault_reference "$BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF" access_key_id)" \
    || die "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF is invalid"
  secret_path="$(parse_batch_image_delivery_cos_vault_reference "$BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF" secret_access_key)" \
    || die "BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF is invalid"
  [ "$access_path" = "$secret_path" ] \
    || die "Batch Image COS Vault references must use the same path"
}

batch_image_delivery_cos_configured_from_environment() {
  local environment_json="$1"

  printf '%s' "$environment_json" | python3 -c '
import json
import re
import sys

try:
    environment = json.load(sys.stdin)
except (TypeError, ValueError):
    raise SystemExit(1)

if not isinstance(environment, list) or any(not isinstance(item, str) for item in environment):
    raise SystemExit(1)

config_owned_names = (
    "BATCH_IMAGE_DELIVERY_ENABLED",
)
for name in config_owned_names:
    if any(item == name or item.startswith(name + "=") for item in environment):
        raise SystemExit(1)

raw_names = (
    "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID",
    "BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY",
)
for name in raw_names:
    if any(item == name or item.startswith(name + "=") for item in environment):
        raise SystemExit(1)

names = (
    "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF",
    "BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF",
    "BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET",
)
values = {}
for name in names:
    matches = []
    for item in environment:
        if item == name:
            raise SystemExit(1)
        if item.startswith(name + "="):
            matches.append(item[len(name) + 1:])
    if len(matches) > 1:
        raise SystemExit(1)
    if matches:
        values[name] = matches[0]

if not values:
    print("false")
    raise SystemExit(0)
if len(values) != len(names):
    raise SystemExit(1)

access = values[names[0]]
secret = values[names[1]]
socket = values[names[2]]
if access == "" and secret == "" and socket == "/run/sub2api-upscale-vault/public.sock":
    print("false")
    raise SystemExit(0)

pattern = re.compile(r"vault://([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*)#([A-Za-z0-9_-]+)$")
access_match = pattern.fullmatch(access)
secret_match = pattern.fullmatch(secret)
if (
    not access_match
    or not secret_match
    or access_match.group(1) != secret_match.group(1)
    or access_match.group(2) != "access_key_id"
    or secret_match.group(2) != "secret_access_key"
    or socket != "/run/sub2api-upscale-vault/public.sock"
):
    raise SystemExit(1)
if any(part in ("", ".", "..") or len(part) > 128 for part in access_match.group(1).split("/")):
    raise SystemExit(1)
print("true")
'
}

# Docker's line-oriented template output cannot distinguish an environment
# value containing a newline from a second environment entry. Read the raw
# JSON array for feature controls so a malformed value cannot create a false
# enabled feature or evade the one-entry rule.
runtime_feature_flags_from_environment() {
  local environment_json="$1"

  printf '%s' "$environment_json" | python3 -c '
import json
import re
import sys

try:
    environment = json.load(sys.stdin)
except (TypeError, ValueError):
    raise SystemExit(1)

if not isinstance(environment, list) or any(not isinstance(item, str) for item in environment):
    raise SystemExit(1)

for forbidden in (
    "UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64",
    "IMAGE_UPSCALE_API_KEY",
    "IMAGE_UPSCALE_ALIYUN_CREDENTIALS",
    "IMAGE_UPSCALE_COLAB_TOKEN",
    "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID",
    "BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY",
    "SUB2API_FEISHU_WEBHOOK_URL",
    "SHOP_DAYPASS_BEARER",
    "DAYPASS_SHOP_BEARER",
):
    if any(item == forbidden or item.startswith(forbidden + "=") for item in environment):
        raise SystemExit(1)

def enabled(name):
    matches = []
    for item in environment:
        if item == name:
            raise SystemExit(1)
        if item.startswith(name + "="):
            matches.append(item[len(name) + 1:])
    if not matches:
        return "false"
    if len(matches) != 1 or matches[0] not in ("true", "false"):
        raise SystemExit(1)
    return matches[0]

payment = enabled("UNIFIED_PAYMENT_ENABLED")
upscale = enabled("IMAGE_UPSCALE_ENABLED")
aliyun = enabled("IMAGE_UPSCALE_ALIYUN_ENABLED")
colab = enabled("IMAGE_UPSCALE_COLAB_ENABLED")
if aliyun == "true" and upscale != "true":
    raise SystemExit(1)
if colab == "true" and upscale != "true":
    raise SystemExit(1)
feishu = enabled("SUB2API_FEISHU_ENABLED")
daypass = enabled("SHOP_DAYPASS_ENABLED")
products = [item[len("SHOP_DAYPASS_PRODUCT_ID="):] for item in environment if item.startswith("SHOP_DAYPASS_PRODUCT_ID=")]
if "SHOP_DAYPASS_PRODUCT_ID" in environment or len(products) > 1:
    raise SystemExit(1)
product = products[0] if products else "0"
if not re.fullmatch(r"[0-9]+", product) or (daypass == "true" and not re.fullmatch(r"[1-9][0-9]*", product)):
    raise SystemExit(1)
print(f"{payment}|{upscale}|{feishu}|{daypass}|{product}|{aliyun}")
'
}

mount_target_is_absent() {
  local mounts="$1" target="$2"
  printf '%s\n' "$mounts" | awk -F '|' -v expected_target="$target" '
    $3 == expected_target { found = 1 }
    END { exit found }
  '
}

mount_target_count() {
  local mounts="$1" target="$2"
  printf '%s\n' "$mounts" | awk -F '|' -v expected_target="$target" '
    $3 == expected_target { count += 1 }
    END { print count + 0 }
  '
}

fixed_egress_mode_for_container() {
  local container_name="$1" environment mode_count mode_value

  environment="$(docker inspect "$container_name" --format '{{range .Config.Env}}{{println .}}{{end}}' 2>/dev/null)" \
    || return 1
  mode_count="$(printf '%s\n' "$environment" | awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
    index($0, expected_key "=") == 1 { count += 1 }
    END { print count + 0 }
  ')"
  case "$mode_count" in
    0)
      printf 'false\n'
      return 0
      ;;
    1)
      mode_value="$(printf '%s\n' "$environment" | awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
        index($0, expected_key "=") == 1 { print substr($0, length(expected_key) + 2) }
      ')"
      case "$mode_value" in
        true|false)
          printf '%s\n' "$mode_value"
          return 0
          ;;
        *)
          log "container has an invalid fixed-egress compatibility mode: ${container_name}" >&2
          return 1
          ;;
      esac
      ;;
    *)
      log "container has duplicate fixed-egress compatibility mode entries: ${container_name}" >&2
      return 1
      ;;
  esac
}

fixed_egress_mode_matches_active() {
  local container_name="$1" container_mode

  container_mode="$(fixed_egress_mode_for_container "$container_name")" || return 1
  [ -n "$ACTIVE_FIXED_EGRESS_MODE" ] || return 1
  if [ "$container_mode" != "$ACTIVE_FIXED_EGRESS_MODE" ]; then
    log "rejecting fallback with a different fixed-egress compatibility mode: container=${container_name} mode=${container_mode} expected=${ACTIVE_FIXED_EGRESS_MODE}" >&2
    return 1
  fi
  return 0
}

process_mode_for_container() {
  local inspect_env mode
  inspect_env="$(docker inspect "$1" --format '{{range .Config.Env}}{{println .}}{{end}}')" || return 1
  mode="$(grep '^SUB2API_PROCESS_MODE=' <<<"$inspect_env" || [ "$?" -eq 1 ])" || return 1
  case "$mode" in
    ''|SUB2API_PROCESS_MODE=all) printf 'all\n' ;;
    SUB2API_PROCESS_MODE=gateway) printf 'gateway\n' ;;
    *) return 1 ;;
  esac
}

process_mode_matches_active() {
  local candidate="$1" mode
  mode="$(process_mode_for_container "$candidate")" || return 1
  [ -n "$ACTIVE_PROCESS_MODE" ] && [ "$mode" = "$ACTIVE_PROCESS_MODE" ]
}

application_runtime_matches() {
  local container_name="$1" networks mounts environment environment_json feature_flags
  local network_count mount_count expected_mount_count unified_payment_enabled image_upscale_enabled feishu_enabled
  local batch_image_delivery_cos_configured vault_socket_required sidecar_image
  local aliyun_enabled ready_action=ready-auto extra_feature_value unified_payment_mount_count image_upscale_mount_count
  local key expected_value actual_value daypass_enabled daypass_product
  container_exists "$container_name" || return 1
  [ "$(container_field "$container_name" '{{.HostConfig.RestartPolicy.Name}}')" = unless-stopped ] || return 1
  networks="$(docker inspect "$container_name" --format '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}')" || return 1
  mounts="$(docker inspect "$container_name" --format '{{range .Mounts}}{{if eq .Type "volume"}}{{printf "%s|%s|%s|%t\n" .Type .Name .Destination .RW}}{{else}}{{printf "%s|%s|%s|%t\n" .Type .Source .Destination .RW}}{{end}}{{end}}')" || return 1
  environment="$(docker inspect "$container_name" --format '{{range .Config.Env}}{{println .}}{{end}}')" || return 1
  environment_json="$(docker inspect "$container_name" --format '{{json .Config.Env}}')" || return 1
  feature_flags="$(runtime_feature_flags_from_environment "$environment_json")" || return 1
  IFS='|' read -r unified_payment_enabled image_upscale_enabled feishu_enabled daypass_enabled daypass_product aliyun_enabled extra_feature_value <<<"$feature_flags"
  case "$aliyun_enabled" in true) ready_action=ready-aliyun-auto ;; false) ;; *) return 1 ;; esac
  if [ "$aliyun_enabled" = true ]; then
    local aliyun_agent_socket
    aliyun_agent_socket="$(printf '%s\n' "$environment" | awk '
      /^IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET=/ { value=substr($0, index($0,"=")+1); count++ }
      END { if (count > 1) exit 1; print value }
    ')" || return 1
    [ "$aliyun_agent_socket" = "${IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET:-}" ] || return 1
  fi
  [ -z "${extra_feature_value:-}" ] || return 1
  case "$unified_payment_enabled" in true|false) ;; *) return 1 ;; esac
  case "$image_upscale_enabled" in true|false) ;; *) return 1 ;; esac
  case "$feishu_enabled" in true|false) ;; *) return 1 ;; esac
  case "$daypass_enabled" in true|false) ;; *) return 1 ;; esac
  [ "$daypass_enabled" = "${SHOP_DAYPASS_ENABLED:-false}" ] || return 1
  batch_image_delivery_cos_configured="$(batch_image_delivery_cos_configured_from_environment "$environment_json")" || return 1
  case "$batch_image_delivery_cos_configured" in true|false) ;; *) return 1 ;; esac
  if [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ]; then
    [ "$batch_image_delivery_cos_configured" = true ] || return 1
    for key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
      actual_value="$(environment_value_once "$environment" "$key")" || return 1
      [ "$actual_value" = "${!key}" ] || return 1
    done
  else
    [ "$batch_image_delivery_cos_configured" = false ] || return 1
  fi

  network_count="$(printf '%s\n' "$networks" | awk 'NF { count += 1 } END { print count + 0 }')"
  [ "$network_count" -eq 1 ] && printf '%s\n' "$networks" | grep -qxF "$RUNTIME_GUARD_NETWORK" || return 1
  mount_count="$(printf '%s\n' "$mounts" | awk 'NF { count += 1 } END { print count + 0 }')"
  expected_mount_count=1
  printf '%s\n' "$mounts" | grep -qxF "volume|$RUNTIME_GUARD_DATA_VOLUME|/app/data|true" || return 1
  if [ "$DEPENDENCY_MODE" = external ]; then
    expected_mount_count=$((expected_mount_count + 2))
    printf '%s\n' "$mounts" | grep -qxF "bind|$EXTERNAL_CA_FILE|$CONTAINER_PG_CA_PATH|false" || return 1
    printf '%s\n' "$mounts" | grep -qxF "bind|$EXTERNAL_CA_FILE|$CONTAINER_REDIS_CA_PATH|false" || return 1
    for key in "${EXTERNAL_OVERRIDE_KEYS[@]}"; do
      if [ "$key" = PGSSLROOTCERT ]; then
        expected_value="$CONTAINER_PG_CA_PATH"
      else
        expected_value="$(external_value "$key")"
      fi
      actual_value="$(environment_value_once "$environment" "$key")" || return 1
      [ "$actual_value" = "$expected_value" ] || return 1
    done
  fi
  if [ "$unified_payment_enabled" = true ]; then
    expected_mount_count=$((expected_mount_count + 1))
    printf '%s\n' "$mounts" | grep -qxF \
      "volume|$APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME|$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH|false" || return 1
  elif [ "$DEPENDENCY_MODE" = local ] && [ "$DUAL_NODE_RUNTIME_ENABLED" = false ]; then
    # The default local/non-dual Compose topology keeps the public socket
    # volume mounted while payment is disabled. Permit only that exact dormant
    # mount; the feature flag remains authoritative and no socket is consumed.
    unified_payment_mount_count="$(mount_target_count "$mounts" "$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH")"
    case "$unified_payment_mount_count" in
      0) ;;
      1)
        expected_mount_count=$((expected_mount_count + 1))
        printf '%s\n' "$mounts" | grep -qxF \
          "volume|$APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME|$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH|false" || return 1
        ;;
      *) return 1 ;;
    esac
  else
    mount_target_is_absent "$mounts" "$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH" || return 1
  fi
  vault_socket_required=false
  if [ "$image_upscale_enabled" = true ]; then
    vault_socket_required=true
    [ "$(environment_value_once "$environment" IMAGE_UPSCALE_BASE_URL)" = "https://hcmac-mini.tailfc4ed7.ts.net" ] || return 1
    [ "$(environment_value_once "$environment" IMAGE_UPSCALE_API_KEY_VAULT_REF)" = "vault://secret/data/infrastructure/office-mini-upscale-api-public-key-20260928#api_key" ] || return 1
    [ "$(environment_value_once "$environment" IMAGE_UPSCALE_VAULT_AGENT_SOCKET)" = "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/public.sock" ] || return 1
  fi
  if [ "$batch_image_delivery_cos_configured" = true ]; then
    vault_socket_required=true
  fi
  if [ "$vault_socket_required" = true ]; then
    [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ] || return 1
    expected_mount_count=$((expected_mount_count + 1))
    printf '%s\n' "$mounts" | grep -qxF \
      "volume|$APPROVED_IMAGE_UPSCALE_VAULT_VOLUME|$CONTAINER_IMAGE_UPSCALE_VAULT_PATH|false" || return 1
	[ -f "$IMAGE_UPSCALE_VAULT_HELPER" ] && [ ! -L "$IMAGE_UPSCALE_VAULT_HELPER" ] \
		&& [ -x "$IMAGE_UPSCALE_VAULT_HELPER" ] || return 1
	[ "$(realpath -e -- "$IMAGE_UPSCALE_VAULT_HELPER")" = "$IMAGE_UPSCALE_VAULT_HELPER" ] || return 1
	sidecar_image="$(docker inspect sub2api-upscale-vault --format '{{.Config.Image}}' 2>/dev/null)" || return 1
	SUB2API_IMAGE_UPSCALE_VAULT_CONTAINER_ALLOW_NON_ROOT_FOR_TESTS="${SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS:-0}" \
		bash "$IMAGE_UPSCALE_VAULT_HELPER" "$ready_action" "$sidecar_image" >/dev/null || return 1
  elif [ "$DEPENDENCY_MODE" = local ] && [ "$DUAL_NODE_RUNTIME_ENABLED" = false ]; then
    image_upscale_mount_count="$(mount_target_count "$mounts" "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH")"
    case "$image_upscale_mount_count" in
      0) ;;
      1)
        expected_mount_count=$((expected_mount_count + 1))
        printf '%s\n' "$mounts" | grep -qxF \
          "volume|$APPROVED_IMAGE_UPSCALE_VAULT_VOLUME|$CONTAINER_IMAGE_UPSCALE_VAULT_PATH|false" || return 1
        ;;
      *) return 1 ;;
    esac
  else
    mount_target_is_absent "$mounts" "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH" || return 1
  fi
  if [ "$feishu_enabled" = true ]; then
    expected_mount_count=$((expected_mount_count + 1))
    printf '%s\n' "$mounts" | grep -qxF \
      "volume|$APPROVED_FEISHU_VAULT_VOLUME|$CONTAINER_FEISHU_VAULT_PATH|false" || return 1
  else
    mount_target_is_absent "$mounts" "$CONTAINER_FEISHU_VAULT_PATH" || return 1
  fi
  if [ "$daypass_enabled" = true ]; then
    expected_mount_count=$((expected_mount_count + 1))
    printf '%s\n' "$mounts" | grep -qxF "volume|$APPROVED_DAYPASS_VAULT_VOLUME|$CONTAINER_DAYPASS_VAULT_PATH|false" || return 1
    [ "$(mount_target_count "$mounts" "$CONTAINER_DAYPASS_VAULT_PATH")" = 1 ] || return 1
    [ "$daypass_product" = "${SHOP_DAYPASS_PRODUCT_ID:-0}" ] || return 1
    [ -x "$DAYPASS_VAULT_HELPER" ] && [ ! -L "$DAYPASS_VAULT_HELPER" ] || return 1
    sidecar_image="$(docker inspect sub2api-daypass-vault --format '{{.Config.Image}}')" || return 1
    bash "$DAYPASS_VAULT_HELPER" ready-auto "$sidecar_image" >/dev/null || return 1
  else
    mount_target_is_absent "$mounts" "$CONTAINER_DAYPASS_VAULT_PATH" || return 1
  fi
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
    expected_mount_count=$((expected_mount_count + 3))
    printf '%s\n' "$mounts" | grep -qxF "bind|$TRAFFIC_STATE_FILE|$CONTAINER_TRAFFIC_STATE_PATH|false" || return 1
    printf '%s\n' "$mounts" | grep -qxF "bind|${BACKGROUND_STATE_DIR}/${container_name}|$CONTAINER_BACKGROUND_STATE_PATH|false" || return 1
    printf '%s\n' "$mounts" | grep -qxF "bind|$HEALTH_TOKEN_FILE|$CONTAINER_HEALTH_TOKEN_PATH|false" || return 1
    for key in "${RUNTIME_OVERRIDE_KEYS[@]}"; do
      case "$key" in
        SUB2API_TRAFFIC_STATE_FILE) expected_value="$CONTAINER_TRAFFIC_STATE_PATH" ;;
        SUB2API_BACKGROUND_STATE_FILE) expected_value="$CONTAINER_BACKGROUND_STATE_PATH" ;;
        SUB2API_INTERNAL_HEALTH_TOKEN_FILE) expected_value="$CONTAINER_HEALTH_TOKEN_PATH" ;;
      esac
      actual_value="$(environment_value_once "$environment" "$key")" || return 1
      [ "$actual_value" = "$expected_value" ] || return 1
    done
  else
    for key in "${RUNTIME_OVERRIDE_KEYS[@]}"; do
      if printf '%s\n' "$environment" | grep -q "^${key}="; then
        return 1
      fi
    done
  fi
  [ "$mount_count" -eq "$expected_mount_count" ] || return 1
  return 0
}

runtime_state_mount_matches() {
  local container_name="$1" label="$2" host_path="$3" container_path="$4"
  local host_identity container_identity host_value container_value

  host_identity="$(stat -c '%d:%i' "$host_path")" || return 1
  container_identity="$(docker exec \
    -e "SUB2API_RUNTIME_STATE_PATH=${container_path}" \
    "$container_name" \
    sh -c 'stat -c "%d:%i" "$SUB2API_RUNTIME_STATE_PATH"')" || return 1
  if [ "$host_identity" != "$container_identity" ]; then
    log "${label} bind mount inode is stale: container=${container_name} host=${host_identity} container_view=${container_identity}" >&2
    return 1
  fi

  host_value="$(tr -d '\r\n' <"$host_path")" || return 1
  container_value="$(docker exec \
    -e "SUB2API_RUNTIME_STATE_PATH=${container_path}" \
    "$container_name" \
    sh -c 'tr -d "\r\n" <"$SUB2API_RUNTIME_STATE_PATH"')" || return 1
  if [ "$host_value" != "$container_value" ]; then
    log "${label} bind mount content is stale: container=${container_name}" >&2
    return 1
  fi
  return 0
}

running_container_runtime_state_matches() {
  local container_name="$1"
  [ "$DUAL_NODE_RUNTIME_ENABLED" = true ] || return 0
  container_running "$container_name" || return 1
  runtime_state_mount_matches \
    "$container_name" traffic-state "$TRAFFIC_STATE_FILE" "$CONTAINER_TRAFFIC_STATE_PATH" \
    || return 1
  runtime_state_mount_matches \
    "$container_name" background-state "${BACKGROUND_STATE_DIR}/${container_name}" "$CONTAINER_BACKGROUND_STATE_PATH" \
    || return 1
}

verify_application_runtime_before_lifecycle() (
  # The validators deliberately use die() so strict callers get precise
  # diagnostics. Isolate them in a subshell so lifecycle callers can convert
  # validation failure into a transaction result and persist cooldown state.
  local container_name="$1"
  if [ "$DEPENDENCY_MODE" = external ]; then
    load_external_runtime_env
    validate_external_ca_file
  fi
  validate_runtime_files_for_container "$container_name"
  application_runtime_matches "$container_name" || {
    log "application runtime verification failed before lifecycle action: ${container_name}" >&2
    return 1
  }
  return 0
)

unique_upstream_from_file() {
  local config_file="$1"
  local matches
  local count

  [ -r "$config_file" ] || return 1
  matches="$(grep -oE 'sub2api(-(blue|green|release-proxy))?:8080' "$config_file" | sort -u || true)"
  count="$(printf '%s\n' "$matches" | awk 'NF { count += 1 } END { print count + 0 }')"
  [ "$count" -eq 1 ] || return 1
  printf '%s\n' "$matches"
}

unique_upstream_from_text() {
  local config_text="$1"
  local matches
  local count

  matches="$(printf '%s\n' "$config_text" | grep -oE 'sub2api(-(blue|green|release-proxy))?:8080' | sort -u || true)"
  count="$(printf '%s\n' "$matches" | awk 'NF { count += 1 } END { print count + 0 }')"
  [ "$count" -eq 1 ] || return 1
  printf '%s\n' "$matches"
}

caddy_admin_config() {
  docker exec "$CADDY_CONTAINER" sh -c \
    'wget -Y off -qO- http://127.0.0.1:2019/config/ 2>/dev/null || curl --noproxy "*" -fsS http://127.0.0.1:2019/config/'
}

caddy_startup_config() {
  docker exec \
    -e "CADDY_CHECK_PATH=${CADDY_CONFIG_PATH}" \
    "$CADDY_CONTAINER" \
    sh -c 'cat "$CADDY_CHECK_PATH"'
}

image_route_verifier_is_safe() {
  [ -f "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ ! -L "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ -x "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    || return 1
  # Production runs this guard as root. Keep the warning-only route check from
  # executing a writable helper, while non-root test harnesses retain their
  # normal portability without requiring GNU stat.
  [ "$(id -u)" -ne 0 ] \
    || [ "$(stat -c '%u:%g:%a' "$IMAGE_ROUTE_CONTRACT_VERIFIER")" = '0:0:750' ]
}

verify_image_route_contract_active_config() {
  local config_text="$1"
  image_route_verifier_is_safe \
    || {
      log "image route contract verifier is missing or unsafe: ${IMAGE_ROUTE_CONTRACT_VERIFIER}" >&2
      return 1
    }
  printf '%s\n' "$config_text" \
    | "$IMAGE_ROUTE_CONTRACT_VERIFIER" --host "$IMAGE_ROUTE_API_HOST" >/dev/null \
    || {
      log "active Caddy image route contract failed" >&2
      return 1
    }
}

verify_image_route_contract_startup() {
  image_route_verifier_is_safe \
    || {
      log "image route contract verifier is missing or unsafe: ${IMAGE_ROUTE_CONTRACT_VERIFIER}" >&2
      return 1
    }
  docker exec "$CADDY_CONTAINER" caddy adapt \
    --config "$CADDY_CONFIG_PATH" --adapter caddyfile \
    | "$IMAGE_ROUTE_CONTRACT_VERIFIER" --host "$IMAGE_ROUTE_API_HOST" >/dev/null \
    || {
      log "Caddy startup image route contract failed" >&2
      return 1
    }
}

warn_image_route_contract_active_config() {
  local config_text="$1"
  if ! verify_image_route_contract_active_config "$config_text"; then
    log "WARNING: active Caddy image route contract could not be verified; runtime recovery will continue" >&2
  fi
}

warn_image_route_contract_startup() {
  if ! verify_image_route_contract_startup; then
    log "WARNING: Caddy startup image route contract could not be verified; runtime recovery will continue" >&2
  fi
}

app_internal_health() {
  local container_name="$1"

  docker exec \
    -e "SUB2API_GUARD_APP_PORT=${APP_PORT}" \
    "$container_name" \
    sh -c 'wget -Y off -qO- "http://127.0.0.1:${SUB2API_GUARD_APP_PORT}/health" >/dev/null || curl --noproxy "*" -fsS "http://127.0.0.1:${SUB2API_GUARD_APP_PORT}/health" >/dev/null' \
    >/dev/null
}

runtime_traffic_state_file_metadata() {
  stat -c '%u:%g:%a' "$TRAFFIC_STATE_FILE" 2>/dev/null \
    || stat -f '%u:%g:%Lp' "$TRAFFIC_STATE_FILE"
}

runtime_traffic_state_file_is_safe() {
  local metadata

  [ "$DUAL_NODE_RUNTIME_ENABLED" = true ] || {
    log "historical fallback requires dual-node runtime traffic admission for refund rollback safety" >&2
    return 1
  }
  case "$TRAFFIC_STATE_FILE" in
    /*) ;;
    *)
      log "runtime traffic-state path must be absolute: ${TRAFFIC_STATE_FILE}" >&2
      return 1
      ;;
  esac
  [ -f "$TRAFFIC_STATE_FILE" ] && [ ! -L "$TRAFFIC_STATE_FILE" ] || {
    log "runtime traffic-state file is missing or unsafe: ${TRAFFIC_STATE_FILE}" >&2
    return 1
  }
  metadata="$(runtime_traffic_state_file_metadata)" || {
    log "could not inspect runtime traffic-state file: ${TRAFFIC_STATE_FILE}" >&2
    return 1
  }
  if [ "$(id -u)" -eq 0 ]; then
    [ "$metadata" = '0:0:644' ] || {
      log "runtime traffic-state file has unexpected metadata: ${TRAFFIC_STATE_FILE}" >&2
      return 1
    }
  else
    # Hermetic tests run as the developer user. Production reaches this path
    # only through the root-owned runtime-guard service.
    [ "${SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS:-0}" = 1 ] \
      && [ "${metadata##*:}" = 644 ] || {
      log "runtime traffic-state file is not available to the runtime guard" >&2
      return 1
    }
  fi
  return 0
}

read_runtime_traffic_state() {
  local state

  runtime_traffic_state_file_is_safe || return 1
  state="$(tr -d '\r\n' <"$TRAFFIC_STATE_FILE")" || return 1
  case "$state" in
    accepting|draining) printf '%s\n' "$state" ;;
    *)
      log "runtime traffic-state file has an invalid value" >&2
      return 1
      ;;
  esac
}

write_runtime_traffic_state() {
  local state="$1"

  case "$state" in
    accepting|draining) ;;
    *)
      log "refusing unsupported runtime traffic state: ${state}" >&2
      return 1
      ;;
  esac
  runtime_traffic_state_file_is_safe || return 1
  # The candidate's single-file bind mount pins this inode. The maintenance
  # lock held by the guard serializes this in-place update with node-state.
  printf '%s\n' "$state" >"$TRAFFIC_STATE_FILE" \
    && chmod 644 "$TRAFFIC_STATE_FILE"
}

active_internal_get_2xx() {
  local path="$1"
  local response

  case "$path" in
    /internal/livez|"$REFUND_ROLLBACK_READINESS_PATH") ;;
    *)
      log "refusing unsupported active internal refund probe path" >&2
      return 1
      ;;
  esac
  # The canonical production image is Alpine/BusyBox and does not install
  # curl. BusyBox wget fails on a non-2xx response, so both an unavailable
  # active candidate and a pending entitlement reservation fail closed. The
  # health token stays inside the application namespace.
  if ! response="$(docker exec \
    -e "SUB2API_RUNTIME_GUARD_REFUND_GATE_PATH=${path}" \
    -e "SUB2API_RUNTIME_GUARD_REFUND_GATE_PORT=${APP_PORT}" \
    -e "SUB2API_RUNTIME_GUARD_REFUND_GATE_TOKEN_PATH=${CONTAINER_HEALTH_TOKEN_PATH}" \
    "$ACTIVE_CONTAINER" \
    sh -ceu '
      token="$(cat "$SUB2API_RUNTIME_GUARD_REFUND_GATE_TOKEN_PATH")"
      [ -n "$token" ]
      wget -Y off -q -T 10 -O - \
        --header="X-Monitor-Token: ${token}" \
        "http://127.0.0.1:${SUB2API_RUNTIME_GUARD_REFUND_GATE_PORT}${SUB2API_RUNTIME_GUARD_REFUND_GATE_PATH}"
    ')"; then
    log "active candidate internal refund probe is unreachable or rejected: ${path}" >&2
    return 1
  fi
  printf '%s' "$response"
}

active_in_flight_requests() {
  local response in_flight

  response="$(active_internal_get_2xx /internal/livez)" || return 1
  in_flight="$(printf '%s\n' "$response" | awk '
    match($0, /"in_flight_requests"[[:space:]]*:[[:space:]]*[0-9][0-9]*/) {
      value = substr($0, RSTART, RLENGTH)
      sub(/^.*:[[:space:]]*/, "", value)
      print value
      exit
    }
  ')"
  case "$in_flight" in
    ''|*[!0-9]*)
      log "active liveness response omitted a valid in-flight request count" >&2
      return 1
      ;;
  esac
  printf '%s\n' "$in_flight"
}

active_refund_rollback_ready() {
  local response

  response="$(active_internal_get_2xx "$REFUND_ROLLBACK_READINESS_PATH")" || return 1
  if ! printf '%s' "$response" | python3 -c '
import json
import sys

value = json.load(sys.stdin)
if type(value) is not dict or value.get("ready") is not True:
    raise SystemExit(1)
pending = value.get("entitlement_reserved_reviewed_pending_count")
if type(pending) is not int or pending != 0:
    raise SystemExit(1)
'; then
    log "active candidate refund rollback readiness response is not valid zero-pending JSON: ${REFUND_ROLLBACK_READINESS_PATH}" >&2
    return 1
  fi
}

wait_for_active_requests_to_drain() {
  local attempt=1 in_flight

  while [ "$attempt" -le "$RETRY_ATTEMPTS" ]; do
    in_flight="$(active_in_flight_requests)" || return 1
    if [ "$in_flight" -eq 0 ]; then
      return 0
    fi
    if [ "$attempt" -lt "$RETRY_ATTEMPTS" ]; then
      sleep "$RETRY_INTERVAL_SECONDS"
    fi
    attempt=$((attempt + 1))
  done
  log "active candidate requests did not drain before historical fallback: in_flight=${in_flight}" >&2
  return 1
}

restore_traffic_after_failed_refund_fallback_gate() {
  local prior_state="$1"

  if write_runtime_traffic_state "$prior_state"; then
    log "refund rollback gate retained Caddy on ${ACTIVE_CONTAINER}; restored traffic admission to ${prior_state}"
    return 0
  fi
  log "ERROR: refund rollback gate failed and traffic admission could not be restored; ${ACTIVE_CONTAINER} remains fenced for manual recovery" >&2
  return 1
}

restore_traffic_after_failed_active_isolation() {
  local prior_state="${REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE:-}"

  [ -n "$prior_state" ] || return 0
  # Do not reopen traffic if a failed stop left the selected generation or
  # Caddy direction uncertain. A live candidate with all three Caddy views
  # still selected is safe to return to its pre-gate admission state.
  if ! container_running "$ACTIVE_CONTAINER" \
    || ! verify_caddy_matches "$ACTIVE_UPSTREAM" \
    || ! verify_caddy_startup_file "$ACTIVE_UPSTREAM"; then
    log "WARNING: active isolation failed after refund readiness; leaving traffic admission draining for manual recovery" >&2
    return 0
  fi
  if write_runtime_traffic_state "$prior_state"; then
    REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE=""
    log "active isolation failed while Caddy remains on ${ACTIVE_CONTAINER}; restored traffic admission to ${prior_state}"
    return 0
  fi
  log "ERROR: active isolation failed and traffic admission could not be restored; ${ACTIVE_CONTAINER} remains fenced for manual recovery" >&2
  return 1
}

admit_traffic_after_verified_refund_fallback() {
  local prior_state="${REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE:-}"

  [ -n "$prior_state" ] || return 0
  # A retained local release transaction is authoritative for final traffic
  # admission. `recover-local` has already made its selected old generation
  # active and accepted; do not overwrite that durable finalization with the
  # state that preceded this transient fallback gate.
  if [ "$LOCAL_RECONCILIATION_RESULT" != NO_LOCAL_RECOVERY ]; then
    REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE=""
    log "historical fallback ${FALLBACK_CONTAINER} finalized retained local release state: ${LOCAL_RECONCILIATION_RESULT}"
    return 0
  fi
  if ! write_runtime_traffic_state "$prior_state"; then
    log "ERROR: historical fallback was verified but traffic admission could not be restored; ${FALLBACK_CONTAINER} remains fenced for manual recovery" >&2
    return 1
  fi
  REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE=""
  log "historical fallback ${FALLBACK_CONTAINER} is verified; restored traffic admission to ${prior_state}"
  return 0
}

gate_active_refund_rollback_before_fallback() {
  local prior_state

  REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE=""
  if ! runtime_traffic_state_file_is_safe; then
    return 1
  fi
  if ! container_running "$ACTIVE_CONTAINER"; then
    log "active candidate is not running for refund rollback readiness: ${ACTIVE_CONTAINER}" >&2
    return 1
  fi
  [ -n "$ACTIVE_PROCESS_MODE" ] || return 1
  if ! running_container_runtime_state_matches "$ACTIVE_CONTAINER"; then
    log "active candidate runtime-state bind is stale; refusing historical fallback: ${ACTIVE_CONTAINER}" >&2
    return 1
  fi
  prior_state="$(read_runtime_traffic_state)" || return 1
  if ! write_runtime_traffic_state draining; then
    return 1
  fi
  log "drained new requests from ${ACTIVE_CONTAINER} before checking reviewed refund reservations"
  if ! wait_for_active_requests_to_drain; then
    restore_traffic_after_failed_refund_fallback_gate "$prior_state" || true
    return 1
  fi
  if ! active_refund_rollback_ready; then
    restore_traffic_after_failed_refund_fallback_gate "$prior_state" || true
    return 1
  fi
  REFUND_FALLBACK_GATE_PRIOR_TRAFFIC_STATE="$prior_state"
  log "refund rollback readiness passed for ${ACTIVE_CONTAINER}; continuing with historical fallback"
  return 0
}

wait_for_container_health() {
  local container_name="$1"
  local description="$2"
  local attempt=1

  while [ "$attempt" -le "$RETRY_ATTEMPTS" ]; do
    if container_is_healthy "$container_name"; then
      return 0
    fi
    log "waiting for ${description}: attempt=${attempt}/${RETRY_ATTEMPTS} status=$(container_health "$container_name")"
    if [ "$attempt" -lt "$RETRY_ATTEMPTS" ]; then
      sleep "$RETRY_INTERVAL_SECONDS"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

wait_for_app_ready() {
  local container_name="$1"
  local attempt=1

  while [ "$attempt" -le "$RETRY_ATTEMPTS" ]; do
    if container_is_healthy "$container_name" && app_internal_health "$container_name"; then
      return 0
    fi
    log "waiting for ${container_name} health and internal /health: attempt=${attempt}/${RETRY_ATTEMPTS} status=$(container_health "$container_name")"
    if [ "$attempt" -lt "$RETRY_ATTEMPTS" ]; then
      sleep "$RETRY_INTERVAL_SECONDS"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

wait_for_caddy_admin() {
  local attempt=1
  local active_config

  while [ "$attempt" -le "$RETRY_ATTEMPTS" ]; do
    if container_running "$CADDY_CONTAINER" \
      && active_config="$(caddy_admin_config 2>/dev/null)" \
      && [ -n "$active_config" ]; then
      return 0
    fi
    log "waiting for Caddy admin API: attempt=${attempt}/${RETRY_ATTEMPTS}"
    if [ "$attempt" -lt "$RETRY_ATTEMPTS" ]; then
      sleep "$RETRY_INTERVAL_SECONDS"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

wait_for_public_health() {
  local attempt=1
  local -a curl_args=(-fsS --noproxy '*' --max-time "$PUBLIC_HEALTH_MAX_TIME_SECONDS")
  if [ -n "$PUBLIC_HEALTH_RESOLVE" ]; then
    curl_args+=(--resolve "$PUBLIC_HEALTH_RESOLVE")
  fi

  while [ "$attempt" -le "$PUBLIC_HEALTH_ATTEMPTS" ]; do
    if curl "${curl_args[@]}" "$PUBLIC_HEALTH_URL" >/dev/null; then
      return 0
    fi
    log "waiting for public health endpoint: attempt=${attempt}/${PUBLIC_HEALTH_ATTEMPTS} url=${PUBLIC_HEALTH_URL}"
    if [ "$attempt" -lt "$PUBLIC_HEALTH_ATTEMPTS" ]; then
      sleep "$PUBLIC_HEALTH_INTERVAL_SECONDS"
    fi
    attempt=$((attempt + 1))
  done
  return 1
}

ensure_dependency() {
  local container_name="$1"
  local description="$2"

  container_exists "$container_name" || die "${description} container is missing: ${container_name}"
  if ! container_running "$container_name"; then
    log "starting stopped ${description} container ${container_name}"
    docker start "$container_name" >/dev/null || die "could not start ${description} container ${container_name}"
  fi
  if wait_for_container_health "$container_name" "$description"; then
    return 0
  fi

  log "restarting unhealthy ${description} container ${container_name}"
  docker restart "$container_name" >/dev/null \
    || die "could not restart ${description} container ${container_name}"
  wait_for_container_health "$container_name" "$description" \
    || die "${description} did not become healthy after restart: ${container_name}"
}

ensure_caddy() {
  container_exists "$CADDY_CONTAINER" || die "Caddy container is missing: ${CADDY_CONTAINER}"
  if ! container_running "$CADDY_CONTAINER"; then
    log "starting stopped Caddy container ${CADDY_CONTAINER}"
    docker start "$CADDY_CONTAINER" >/dev/null || die "could not start Caddy container ${CADDY_CONTAINER}"
  fi
  if wait_for_caddy_admin; then
    return 0
  fi

  log "restarting Caddy container after its admin API remained unavailable: ${CADDY_CONTAINER}"
  docker restart "$CADDY_CONTAINER" >/dev/null || die "could not restart Caddy container ${CADDY_CONTAINER}"
  wait_for_caddy_admin || die "Caddy is not running with a readable admin configuration after restart"
}

verify_caddy_matches() {
  local expected_upstream="$1"
  local host_upstream
  local active_config
  local admin_upstream

  if ! host_upstream="$(unique_upstream_from_file "$CADDYFILE")"; then
    log "Caddyfile must contain exactly one sub2api upstream: ${CADDYFILE}" >&2
    return 1
  fi
  if ! active_config="$(caddy_admin_config)"; then
    log "could not read the Caddy admin configuration" >&2
    return 1
  fi
  if ! admin_upstream="$(unique_upstream_from_text "$active_config")"; then
    log "Caddy admin configuration must contain exactly one sub2api upstream" >&2
    return 1
  fi
  if [ "$host_upstream" != "$expected_upstream" ] || [ "$admin_upstream" != "$expected_upstream" ]; then
    log "Caddy host/admin mismatch: host=${host_upstream} admin=${admin_upstream} expected=${expected_upstream}" >&2
    return 1
  fi
  # Route-contract evidence is useful telemetry, but it must not block a
  # container/Caddy self-heal. The upstream and config-view checks above remain
  # the hard recovery invariants.
  warn_image_route_contract_active_config "$active_config"
  return 0
}

verify_caddy_startup_file() {
  local expected_upstream="$1"
  local startup_config
  local startup_upstream

  if ! startup_config="$(caddy_startup_config)"; then
    log "could not read Caddy startup file ${CADDY_CONFIG_PATH}" >&2
    return 1
  fi
  if ! startup_upstream="$(unique_upstream_from_text "$startup_config")"; then
    log "Caddy startup file must contain exactly one sub2api upstream" >&2
    return 1
  fi
  if [ "$startup_upstream" != "$expected_upstream" ]; then
    log "Caddy startup file mismatch: startup=${startup_upstream} expected=${expected_upstream}" >&2
    return 1
  fi
  warn_image_route_contract_startup
  return 0
}

write_failure_state() {
  local reason="$1"
  local failed_container="${2:-$ACTIVE_CONTAINER}"
  local temporary_file

  mkdir -p "$STATE_DIR"
  umask 077
  temporary_file="$(mktemp "${STATE_DIR}/.last-failure.XXXXXX")"
  printf 'failed_at_epoch=%s\nactive_container=%s\nreason=%s\n' \
    "$(date +%s)" "$failed_container" "$reason" >"$temporary_file"
  mv -f "$temporary_file" "$FAILURE_FILE"
}

clear_failure_state() {
  local failed_container

  if [ -r "$FAILURE_FILE" ]; then
    failed_container="$(sed -n 's/^active_container=//p' "$FAILURE_FILE" | head -n 1)"
    if [ -n "$failed_container" ] &&
       [ -n "${ACTIVE_CONTAINER:-}" ] &&
       [ "$failed_container" != "$ACTIVE_CONTAINER" ]; then
      log "preserving failure evidence for previously isolated container: ${failed_container}"
      return 0
    fi
  fi
  rm -f "$FAILURE_FILE"
}

cooldown_is_active() {
  local failed_container
  local failed_at
  local now_epoch
  local elapsed

  [ "$COOLDOWN_SECONDS" -gt 0 ] || return 1
  [ -r "$FAILURE_FILE" ] || return 1
  failed_container="$(sed -n 's/^active_container=//p' "$FAILURE_FILE" | head -n 1)"
  [ "$failed_container" = "$ACTIVE_CONTAINER" ] || return 1
  failed_at="$(sed -n 's/^failed_at_epoch=//p' "$FAILURE_FILE" | head -n 1)"
  case "$failed_at" in
    ''|*[!0-9]*) return 1 ;;
  esac
  now_epoch="$(date +%s)"
  elapsed=$((now_epoch - failed_at))
  if [ "$elapsed" -lt "$COOLDOWN_SECONDS" ]; then
    log "runtime recovery is cooling down for another $((COOLDOWN_SECONDS - elapsed))s; leaving the failed active slot isolated"
    return 0
  fi
  return 1
}

try_restore_active() {
  local status

  if ! container_exists "$ACTIVE_CONTAINER"; then
    log "active container is absent: ${ACTIVE_CONTAINER}"
    return 1
  fi

  status="$(container_health "$ACTIVE_CONTAINER")"
  if ! container_running "$ACTIVE_CONTAINER"; then
    verify_application_runtime_before_lifecycle "$ACTIVE_CONTAINER" || return 1
    log "recovering stopped active container ${ACTIVE_CONTAINER}"
    docker start "$ACTIVE_CONTAINER" >/dev/null || return 1
  elif [ "$status" = "unhealthy" ]; then
    verify_application_runtime_before_lifecycle "$ACTIVE_CONTAINER" || return 1
    log "restarting unhealthy active container ${ACTIVE_CONTAINER}"
    docker restart "$ACTIVE_CONTAINER" >/dev/null || return 1
  fi

  if wait_for_app_ready "$ACTIVE_CONTAINER"; then
    return 0
  fi

  # A merely-starting container gets its configured startup window first.  If
  # it still cannot serve internal health, make one explicit same-slot restart
  # before considering any historical image.
  if container_running "$ACTIVE_CONTAINER"; then
    verify_application_runtime_before_lifecycle "$ACTIVE_CONTAINER" || return 1
    log "active container did not recover; retrying one explicit restart: ${ACTIVE_CONTAINER}"
    docker restart "$ACTIVE_CONTAINER" >/dev/null || return 1
    if wait_for_app_ready "$ACTIVE_CONTAINER"; then
      return 0
    fi
  fi
  return 1
}

isolate_active_container() {
  if ! container_exists "$ACTIVE_CONTAINER"; then
    log "active container is already absent and therefore isolated: ${ACTIVE_CONTAINER}"
    return 0
  fi
  if container_running "$ACTIVE_CONTAINER"; then
    log "stopping failed active container before any fallback starts: ${ACTIVE_CONTAINER}"
    docker stop "$ACTIVE_CONTAINER" >/dev/null || return 1
  fi
  if container_running "$ACTIVE_CONTAINER"; then
    log "failed active container remained running after isolation attempt: ${ACTIVE_CONTAINER}" >&2
    return 1
  fi
  return 0
}

fallback_candidates() {
  case "$ACTIVE_CONTAINER" in
    sub2api-blue)
      printf '%s\n' sub2api-green sub2api
      ;;
    sub2api-green)
      printf '%s\n' sub2api-blue sub2api
      ;;
    sub2api)
      printf '%s\n' sub2api-green sub2api-blue
      ;;
    *)
      return 1
      ;;
  esac
}

running_inactive_apps() {
  local candidate

  for candidate in sub2api-blue sub2api-green sub2api; do
    [ "$candidate" = "$ACTIVE_CONTAINER" ] && continue
    if container_exists "$candidate" && container_running "$candidate"; then
      printf '%s\n' "$candidate"
    fi
  done
}

select_known_good_fallback() {
  local candidate
  local image

  FALLBACK_CONTAINER=""
  FALLBACK_IMAGE=""
  while IFS= read -r candidate; do
    [ -n "$candidate" ] || continue
    if ! container_exists "$candidate"; then
      log "historical fallback candidate is absent: ${candidate}"
      continue
    fi
    # A running historical app could be a connection drain or an unexpected
    # queue consumer.  Do not create another concurrently healthy app while
    # recovery is in progress; an operator must resolve that state explicitly.
    if container_running "$candidate"; then
      log "refusing fallback while historical candidate is still running: ${candidate}" >&2
      return 1
    fi
    if container_oom_killed "$candidate"; then
      log "rejecting OOM-killed historical candidate: ${candidate}"
      continue
    fi
    if [ "$(container_exit_code "$candidate")" != "0" ]; then
      log "rejecting non-zero-exit historical candidate: ${candidate}"
      continue
    fi
    image="$(container_image "$candidate")"
    if [ -z "$image" ]; then
      log "rejecting historical candidate without its image reference: ${candidate}"
      continue
    fi
    if ! fixed_egress_mode_matches_active "$candidate"; then
      log "rejecting historical fallback with an incompatible fixed-egress mode: ${candidate}"
      continue
    fi
    if ! process_mode_matches_active "$candidate"; then
      log "rejecting historical fallback with an incompatible process mode: ${candidate}"
      continue
    fi
    FALLBACK_CONTAINER="$candidate"
    FALLBACK_IMAGE="$image"
    log "selected last known good fallback: container=${FALLBACK_CONTAINER} image=${FALLBACK_IMAGE}"
    return 0
  done < <(fallback_candidates)
  return 1
}

start_fallback() {
  fixed_egress_mode_matches_active "$FALLBACK_CONTAINER" || return 1
  process_mode_matches_active "$FALLBACK_CONTAINER" || return 1
  verify_application_runtime_before_lifecycle "$FALLBACK_CONTAINER" || return 1
  log "starting historical fallback ${FALLBACK_CONTAINER}"
  docker start "$FALLBACK_CONTAINER" >/dev/null || return 1
  if wait_for_app_ready "$FALLBACK_CONTAINER"; then
    if running_container_runtime_state_matches "$FALLBACK_CONTAINER"; then
      return 0
    fi
    log "fallback runtime-state bind is stale after start; stopping it before any Caddy switch: ${FALLBACK_CONTAINER}" >&2
  fi
  log "fallback did not become healthy; stopping it before trying no further candidates: ${FALLBACK_CONTAINER}" >&2
  docker stop "$FALLBACK_CONTAINER" >/dev/null || true
  return 1
}

switch_caddy_to_fallback() {
  local fallback_upstream="${FALLBACK_CONTAINER}:${APP_PORT}"

  [ -x "$BLUE_GREEN_SCRIPT" ] || {
    log "blue-green script is missing or not executable: ${BLUE_GREEN_SCRIPT}" >&2
    return 1
  }

  # The active container was stopped above. The helper sees an already healthy,
  # existing NEW_CONTAINER, so it only performs its audited Caddy host-file,
  # bind-mount startup-file, validation, reload, and admin checks. Preserve the
  # fallback's exact compatibility entry; this also works when the selected
  # old container is absent and there is no source env to inspect.
  if ! env \
    APP_DIR="$APP_DIR" \
    CADDY_CONTAINER="$CADDY_CONTAINER" \
    CADDYFILE="$CADDYFILE" \
    CADDY_CONFIG_PATH="$CADDY_CONFIG_PATH" \
    OLD_CONTAINER="$ACTIVE_CONTAINER" \
    NEW_CONTAINER="$FALLBACK_CONTAINER" \
    NEW_IMAGE="$FALLBACK_IMAGE" \
    CADDY_UPSTREAM_FROM="$ACTIVE_UPSTREAM" \
    CADDY_UPSTREAM_TO="$fallback_upstream" \
    SUB2API_IMAGE_ROUTE_CONTRACT_VERIFIER="$IMAGE_ROUTE_CONTRACT_VERIFIER" \
    SUB2API_IMAGE_ROUTE_API_HOST="$IMAGE_ROUTE_API_HOST" \
    RUN_BACKUP=false \
    PULL_IMAGE=false \
    REMOVE_EXISTING_NEW_CONTAINER=false \
    ALLOW_ISOLATED_OLD_CONTAINER=true \
    SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=preserve \
    SUB2API_RELEASE_FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER="$FALLBACK_CONTAINER" \
    SUB2API_RELEASE_PROCESS_MODE=preserve \
    SUB2API_RELEASE_PROCESS_MODE_PRESERVE_SOURCE_CONTAINER="$FALLBACK_CONTAINER" \
    SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER=false \
    SUB2API_OPS_FEISHU_ALERTS_ENABLED=preserve \
    HEALTH_ATTEMPTS="$RETRY_ATTEMPTS" \
    HEALTH_INTERVAL_SECONDS="$RETRY_INTERVAL_SECONDS" \
    bash "$BLUE_GREEN_SCRIPT"; then
    return 1
  fi
  return 0
}

fence_fallback_if_caddy_still_uses_failed_active() {
  # A helper failure may have rolled Caddy fully back to the failed active
  # upstream.  Only in that conclusive state is it safe to stop the fallback;
  # if any Caddy view is ambiguous, leave state untouched and fail closed on
  # the next timer run instead of guessing which container serves traffic.
  if verify_caddy_matches "$ACTIVE_UPSTREAM" \
    && verify_caddy_startup_file "$ACTIVE_UPSTREAM"; then
    log "Caddy still uses the failed active upstream; stopping inactive fallback ${FALLBACK_CONTAINER}"
    docker stop "$FALLBACK_CONTAINER" >/dev/null \
      || log "WARNING: could not stop inactive fallback ${FALLBACK_CONTAINER}" >&2
  fi
}

isolate_unverified_fallback() {
  if container_exists "$FALLBACK_CONTAINER" && container_running "$FALLBACK_CONTAINER"; then
    log "stopping unverified fallback: ${FALLBACK_CONTAINER}" >&2
    docker stop "$FALLBACK_CONTAINER" >/dev/null || return 1
  fi
  if container_running "$FALLBACK_CONTAINER"; then
    log "unverified fallback remained running after isolation attempt: ${FALLBACK_CONTAINER}" >&2
    return 1
  fi
  return 0
}

verify_fallback_switch() {
  local fallback_upstream="${FALLBACK_CONTAINER}:${APP_PORT}"

  fixed_egress_mode_matches_active "$FALLBACK_CONTAINER" || return 1
  process_mode_matches_active "$FALLBACK_CONTAINER" || return 1
  if container_running "$ACTIVE_CONTAINER"; then
    log "failed active container unexpectedly restarted during fallback: ${ACTIVE_CONTAINER}" >&2
    return 1
  fi
  if ! container_is_healthy "$FALLBACK_CONTAINER"; then
    log "fallback lost health after Caddy switch: ${FALLBACK_CONTAINER}" >&2
    return 1
  fi
  if ! running_container_runtime_state_matches "$FALLBACK_CONTAINER"; then
    log "fallback runtime-state bind is stale after Caddy switch: ${FALLBACK_CONTAINER}" >&2
    return 1
  fi
  verify_caddy_matches "$fallback_upstream" || return 1
  verify_caddy_startup_file "$fallback_upstream" || return 1
  wait_for_public_health || return 1
  return 0
}

reconcile_local_release_state() {
  local container_name="$1" result
  LOCAL_RECONCILIATION_RESULT=""
  [ -x "$NODE_STATE_SCRIPT" ] || {
    log "node state helper is missing or not executable: ${NODE_STATE_SCRIPT}" >&2
    return 1
  }
  result="$(env SUB2API_NODE_STATE_LOCK_HELD=1 "$NODE_STATE_SCRIPT" recover-local)" \
    || return 1
  LOCAL_RECONCILIATION_RESULT="$result"
  if [ "$result" != NO_LOCAL_RECOVERY ]; then
    log "node runtime state reconciled after interrupted local release: ${result}"
  fi
  running_container_runtime_state_matches "$container_name" || {
    log "container-visible runtime state does not match the host after reconciliation: ${container_name}" >&2
    return 1
  }
}

acquire_maintenance_lock() {
  # The helper validates and opens a root-owned 0600 regular file below a
  # private root-owned 0700 parent before this non-blocking flock runs.
  if ! sub2api_maintenance_lock_open "$MAINTENANCE_LOCK_FILE"; then
    log "unsafe maintenance lock: ${SUB2API_MAINTENANCE_LOCK_ERROR}" >&2
    return 1
  fi
  if ! flock -n 8; then
    log "maintenance lock is held; exiting without runtime changes"
    return 75
  fi
  return 0
}

case "$DEPENDENCY_MODE" in
  local|external) ;;
  *) die "SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE must be local or external (got: ${DEPENDENCY_MODE})" ;;
esac

for command_name in docker curl flock grep sort awk sed mktemp mkdir mv rm sleep date tr id stat chmod python3 realpath; do
  require_cmd "$command_name"
done
require_positive_integer SUB2API_RUNTIME_GUARD_RETRY_ATTEMPTS "$RETRY_ATTEMPTS"
require_non_negative_integer SUB2API_RUNTIME_GUARD_RETRY_INTERVAL_SECONDS "$RETRY_INTERVAL_SECONDS"
require_non_negative_integer SUB2API_RUNTIME_GUARD_COOLDOWN_SECONDS "$COOLDOWN_SECONDS"
require_positive_integer SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_ATTEMPTS "$PUBLIC_HEALTH_ATTEMPTS"
require_non_negative_integer SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_INTERVAL_SECONDS "$PUBLIC_HEALTH_INTERVAL_SECONDS"
require_positive_integer SUB2API_RUNTIME_GUARD_PUBLIC_HEALTH_MAX_TIME_SECONDS "$PUBLIC_HEALTH_MAX_TIME_SECONDS"
validate_health_resolve "$PUBLIC_HEALTH_RESOLVE" "$PUBLIC_HEALTH_URL"
require_bool SUB2API_DUAL_NODE_RUNTIME_ENABLED "$DUAL_NODE_RUNTIME_ENABLED"
require_positive_integer SUB2API_RUNTIME_GUARD_APP_PORT "$APP_PORT"
[ "$APP_PORT" = "8080" ] || die "SUB2API_RUNTIME_GUARD_APP_PORT must remain 8080 for the Caddy upstream contract"
case "$IMAGE_ROUTE_API_HOST" in
  ''|*[!A-Za-z0-9.-]*|.*|*..*|*.) die "SUB2API_IMAGE_ROUTE_API_HOST must be a simple DNS name" ;;
esac
case "$CADDY_CONFIG_PATH" in
  /*) ;;
  *) die "SUB2API_RUNTIME_GUARD_CADDY_CONFIG_PATH must be an absolute path" ;;
esac
if [ "$DEPENDENCY_MODE" = external ] || [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
  require_cmd realpath
  require_cmd stat
fi
validate_batch_image_delivery_cos_runtime
if [ "$DEPENDENCY_MODE" = external ]; then
  load_external_runtime_env
  validate_external_ca_file
fi

if acquire_maintenance_lock; then
  :
else
  lock_status=$?
  # A release, database cutover, or another guard owns the global maintenance
  # boundary. Lock contention is expected and therefore a successful no-op;
  # an unsafe path is a security failure and must remain visible to systemd.
  [ "$lock_status" -eq 75 ] && exit 0
  exit "$lock_status"
fi

[ ! -e "$CADDY_TRANSACTION_PATH" ] && [ ! -L "$CADDY_TRANSACTION_PATH" ] \
  || die "unfinished GCP Taiwan Caddy listener transaction exists; runtime recovery is fenced until commit or rollback"
[ ! -e "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] && [ ! -L "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
  || die "unfinished customer Host Caddy transaction exists; runtime recovery is fenced until commit or rollback"
[ ! -e "$CADDY_SWITCH_TRANSACTION_PATH" ] && [ ! -L "$CADDY_SWITCH_TRANSACTION_PATH" ] \
  || die "unfinished blue-green Caddy upstream transaction exists; runtime recovery is fenced until the release helper recovers it"
[ ! -e "${APP_DIR}/.sub2api-caddy-config-release-transaction.env" ] \
  && [ ! -L "${APP_DIR}/.sub2api-caddy-config-release-transaction.env" ] \
  || die "unfinished Caddy configuration publication exists; runtime recovery is fenced"

if ! ACTIVE_UPSTREAM="$(unique_upstream_from_file "$CADDYFILE")"; then
  die "Caddyfile must contain exactly one supported active upstream: ${CADDYFILE}"
fi
if [ "$ACTIVE_UPSTREAM" = 'sub2api-release-proxy:8080' ]; then
  # shellcheck disable=SC1091 # Installed beside the root-owned runtime guard.
  . "${RUNTIME_GUARD_SCRIPT_DIR}/sub2api-release-router.sh"
  [ "$DUAL_NODE_RUNTIME_ENABLED" = true ] && [ "$DEPENDENCY_MODE" = external ] \
    || die "release-router recovery requires the external runtime and background fence"
  sub2api_router idle || die "interrupted router release requires guarded operator recovery; no slot restarted or promoted"
  ACTIVE_CONTAINER="$(sub2api_router selected)" || die "cannot verify the exclusive release-router slot"
else
  ACTIVE_CONTAINER="${ACTIVE_UPSTREAM%:8080}"
fi
case "$ACTIVE_CONTAINER" in
  sub2api|sub2api-blue|sub2api-green) ;;
  *) die "unsupported active container parsed from Caddyfile: ${ACTIVE_CONTAINER}" ;;
esac

if container_exists "$ACTIVE_CONTAINER"; then
  ACTIVE_FIXED_EGRESS_MODE="$(fixed_egress_mode_for_container "$ACTIVE_CONTAINER")" \
    || die "active container has an invalid fixed-egress compatibility mode"
  ACTIVE_PROCESS_MODE="$(process_mode_for_container "$ACTIVE_CONTAINER")" \
    || die "active container has an invalid or duplicate process mode"
  verify_application_runtime_before_lifecycle "$ACTIVE_CONTAINER" \
    || die "active application runtime does not match the configured runtime contract"
else
  # If the Caddy-selected generation disappeared, recovery has no trustworthy
  # source generation.  Treat the absent mode as the strict normal-final mode
  # and reject any legacy (`true`) candidate below; an operator can explicitly
  # recreate a Phase-A generation if that is truly intended.
  ACTIVE_FIXED_EGRESS_MODE=false
  log "Caddy-selected active container is absent; deferring runtime contract validation to recovery candidates: ${ACTIVE_CONTAINER}"
fi

case "$DEPENDENCY_MODE" in
  local)
    log "runtime dependency mode=local; verifying local PostgreSQL and Redis containers"
    ensure_dependency "$POSTGRES_CONTAINER" PostgreSQL
    ensure_dependency "$REDIS_CONTAINER" Redis
    ;;
  external)
    log "runtime dependency mode=external; skipping local PostgreSQL and Redis container inspection and lifecycle actions"
    ;;
esac
ensure_caddy
verify_caddy_matches "$ACTIVE_UPSTREAM" \
  || die "host Caddyfile and Caddy admin configuration are not consistent"
verify_caddy_startup_file "$ACTIVE_UPSTREAM" \
  || die "host Caddyfile and Caddy startup configuration are not consistent"
if [ "$ACTIVE_UPSTREAM" = 'sub2api-release-proxy:8080' ]; then
  sub2api_router_verify_caddy "$CADDYFILE" "$CADDY_CONTAINER" "$CADDY_CONFIG_PATH" \
    || die "release-router Caddy wiring is not verified"
fi

ACTIVE_RUNTIME_STATE_INVALID=false
if container_is_healthy "$ACTIVE_CONTAINER"; then
  wait_for_public_health || die "public health endpoint is unavailable while the active container is healthy"
  if reconcile_local_release_state "$ACTIVE_CONTAINER"; then
    clear_failure_state
    log "active container is already healthy: ${ACTIVE_CONTAINER}"
    exit 0
  fi
  write_failure_state 'active-runtime-state-drift'
  isolate_active_container \
    || die "could not isolate healthy container with stale runtime-state binds"
  ACTIVE_RUNTIME_STATE_INVALID=true
fi

if [ "$ACTIVE_RUNTIME_STATE_INVALID" != true ] && cooldown_is_active; then
  # A prior recovery attempt already proved this same selected slot bad and
  # isolated it. If an external actor restarted it but it is still unhealthy,
  # re-establish the fence without entering another restart loop.
  if container_exists "$ACTIVE_CONTAINER" && container_running "$ACTIVE_CONTAINER"; then
    isolate_active_container \
      || die "could not keep failed active container isolated during recovery cooldown"
  fi
  exit 1
fi

if [ "$ACTIVE_RUNTIME_STATE_INVALID" != true ] && try_restore_active; then
  verify_caddy_matches "$ACTIVE_UPSTREAM" \
    || die "Caddy changed while the active container was being recovered"
  verify_caddy_startup_file "$ACTIVE_UPSTREAM" \
    || die "Caddy startup file changed while the active container was being recovered"
  wait_for_public_health || die "public health endpoint is unavailable after active-container recovery"
  if reconcile_local_release_state "$ACTIVE_CONTAINER"; then
    clear_failure_state
    log "active container recovered in place: ${ACTIVE_CONTAINER}"
    exit 0
  fi
  write_failure_state 'recovered-active-runtime-state-drift'
  isolate_active_container \
    || die "could not isolate recovered active container with stale runtime-state binds"
  ACTIVE_RUNTIME_STATE_INVALID=true
fi

if [ "$ACTIVE_UPSTREAM" = 'sub2api-release-proxy:8080' ]; then
  # Automatic historical selection could re-admit a generation intentionally
  # isolated in an emergency. Only same-slot repair is automatic here.
  write_failure_state 'release-router-selected-slot-not-recoverable'
  die "selected router slot did not recover in place; historical fallback requires explicit guarded recovery"
fi

if [ -z "$ACTIVE_PROCESS_MODE" ]; then
  gate_active_refund_rollback_before_fallback \
    || die "historical fallback is blocked by active refund readiness; retaining the active Caddy direction for reconciliation"
  die "historical fallback cannot establish the prior active slot's process role"
fi

# A previous release may still have its old color draining.  Only after the
# selected active slot has exhausted same-slot recovery do we promote that one
# already-healthy old color.  More than one running inactive app is ambiguous
# and therefore fails closed.
running_inactive="$(running_inactive_apps)"
running_inactive_count="$(printf '%s\n' "$running_inactive" | awk 'NF { count += 1 } END { print count + 0 }')"
if [ "$running_inactive_count" -gt 0 ]; then
  [ "$running_inactive_count" -eq 1 ] \
    || die "multiple inactive application containers are running; refusing automatic recovery"
  FALLBACK_CONTAINER="$(printf '%s\n' "$running_inactive" | awk 'NF { print; exit }')"
  FALLBACK_IMAGE="$(container_image "$FALLBACK_CONTAINER")"
  [ -n "$FALLBACK_IMAGE" ] \
    || die "running inactive fallback has no image reference: ${FALLBACK_CONTAINER}"
  verify_application_runtime_before_lifecycle "$FALLBACK_CONTAINER" \
    || die "running inactive fallback does not match the configured runtime contract: ${FALLBACK_CONTAINER}"
  fixed_egress_mode_matches_active "$FALLBACK_CONTAINER" \
    || die "running inactive fallback has an incompatible fixed-egress mode: ${FALLBACK_CONTAINER}"
  process_mode_matches_active "$FALLBACK_CONTAINER" \
    || die "running inactive fallback has an incompatible process mode: ${FALLBACK_CONTAINER}"
  if ! container_is_healthy "$FALLBACK_CONTAINER" \
    || ! app_internal_health "$FALLBACK_CONTAINER"; then
    die "running inactive fallback is not healthy: ${FALLBACK_CONTAINER}"
  fi
  if ! running_container_runtime_state_matches "$FALLBACK_CONTAINER"; then
    isolate_unverified_fallback \
      || log "WARNING: could not isolate running fallback with stale runtime state: ${FALLBACK_CONTAINER}" >&2
    write_failure_state 'running-fallback-runtime-state-drift' "$FALLBACK_CONTAINER"
    die "running inactive fallback has stale runtime-state binds: ${FALLBACK_CONTAINER}"
  fi
  if ! gate_active_refund_rollback_before_fallback; then
    die "historical fallback is blocked by active refund readiness; retaining the active Caddy direction for reconciliation"
  fi
  if ! isolate_active_container; then
    restore_traffic_after_failed_active_isolation || true
    die "could not isolate failed active container before promoting ${FALLBACK_CONTAINER}"
  fi
  log "promoting already-running healthy historical fallback: ${FALLBACK_CONTAINER}"
  if ! switch_caddy_to_fallback; then
    fence_fallback_if_caddy_still_uses_failed_active
    write_failure_state 'running-fallback-caddy-switch-failed'
    die "could not promote running historical fallback"
  fi
  if ! verify_fallback_switch; then
    # The fallback may already be the only container Caddy can reach.  Do not
    # stop it merely because a post-switch probe was transiently unavailable;
    # only fence it when every Caddy view conclusively reverted to the failed
    # active upstream.  Leaving an ambiguous target running is safer than
    # turning a serving (or recoverable) target into a guaranteed outage.
    fence_fallback_if_caddy_still_uses_failed_active
    write_failure_state 'running-fallback-verification-failed' "$FALLBACK_CONTAINER"
    die "running historical fallback failed post-switch verification"
  fi
  if ! reconcile_local_release_state "$FALLBACK_CONTAINER"; then
    fence_fallback_if_caddy_still_uses_failed_active
    write_failure_state 'running-fallback-reconciliation-failed' "$FALLBACK_CONTAINER"
    die "could not reconcile node state after running fallback promotion"
  fi
  if ! admit_traffic_after_verified_refund_fallback; then
    write_failure_state 'running-fallback-traffic-admission-restore-failed' "$FALLBACK_CONTAINER"
    die "could not restore traffic admission after running fallback promotion"
  fi
  if [ "$ACTIVE_RUNTIME_STATE_INVALID" != true ]; then
    clear_failure_state
  else
    log "fallback recovered traffic while preserving active runtime-state drift evidence"
  fi
  log "runtime fallback verified: active=${FALLBACK_CONTAINER} image=${FALLBACK_IMAGE}"
  exit 0
fi

if ! select_known_good_fallback; then
  if [ "$ACTIVE_RUNTIME_STATE_INVALID" = true ]; then
    write_failure_state 'active-runtime-state-drift-no-known-good-fallback'
  else
    write_failure_state 'no-known-good-fallback'
  fi
  die "no stopped, non-OOM, zero-exit historical fallback is available"
fi

if ! gate_active_refund_rollback_before_fallback; then
  die "historical fallback is blocked by active refund readiness; retaining the active Caddy direction for reconciliation"
fi

if ! isolate_active_container; then
  restore_traffic_after_failed_active_isolation || true
  write_failure_state 'could-not-isolate-active'
  die "could not isolate failed active container; fallback was not started"
fi

if ! start_fallback; then
  write_failure_state 'fallback-did-not-become-healthy'
  die "historical fallback did not become healthy"
fi

if ! switch_caddy_to_fallback; then
  fence_fallback_if_caddy_still_uses_failed_active
  write_failure_state 'caddy-switch-failed'
  die "blue-green Caddy synchronization failed; failed active remains stopped"
fi

if ! verify_fallback_switch; then
  # Caddy may have committed the fallback before a later health probe failed.
  # Keep that target available unless all Caddy views prove an automatic
  # rollback to the failed active; stopping it unconditionally can leave Caddy
  # pointed at a stopped container.
  fence_fallback_if_caddy_still_uses_failed_active
  write_failure_state 'fallback-verification-failed' "$FALLBACK_CONTAINER"
  die "fallback switch verification failed; failed active remains stopped"
fi

if ! reconcile_local_release_state "$FALLBACK_CONTAINER"; then
  fence_fallback_if_caddy_still_uses_failed_active
  write_failure_state 'fallback-reconciliation-failed' "$FALLBACK_CONTAINER"
  die "could not reconcile node state after fallback promotion"
fi

if ! admit_traffic_after_verified_refund_fallback; then
  write_failure_state 'fallback-traffic-admission-restore-failed' "$FALLBACK_CONTAINER"
  die "could not restore traffic admission after fallback promotion"
fi

if [ "$ACTIVE_RUNTIME_STATE_INVALID" != true ]; then
  clear_failure_state
else
  log "fallback recovered traffic while preserving active runtime-state drift evidence"
fi
log "runtime fallback verified: active=${FALLBACK_CONTAINER} image=${FALLBACK_IMAGE}"
