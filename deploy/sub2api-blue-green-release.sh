#!/usr/bin/env bash

# The caller owns the shared maintenance lock.  Keeping the lock outside this
# helper lets one cutover retain it across database promotion, Redis promotion,
# application start, and the Caddy switch.

set -Eeuo pipefail

APP_DIR="${APP_DIR:-/opt/sub2api}"
OLD_CONTAINER="${OLD_CONTAINER:-sub2api}"
NEW_CONTAINER="${NEW_CONTAINER:-sub2api-green}"
NEW_IMAGE="${NEW_IMAGE:-}"
NETWORK="${NETWORK:-${SUB2API_RUNTIME_GUARD_NETWORK:-sub2api_default}}"
DATA_VOLUME="${DATA_VOLUME:-${SUB2API_RUNTIME_GUARD_DATA_VOLUME:-sub2api_sub2api_data}}"
APP_PORT="${APP_PORT:-8080}"
CADDY_CONTAINER="${CADDY_CONTAINER:-${SUB2API_CADDY_CONTAINER:-sub2api-caddy}}"
CADDYFILE="${CADDYFILE:-$APP_DIR/Caddyfile}"
CADDY_CONFIG_PATH="${CADDY_CONFIG_PATH:-/etc/caddy/Caddyfile}"
CADDY_STARTUP_HOST_PATH="${SUB2API_CADDY_STARTUP_HOST_PATH:-}"
IMAGE_ROUTE_CONTRACT_VERIFIER="${SUB2API_IMAGE_ROUTE_CONTRACT_VERIFIER:-${APP_DIR}/scripts/verify_image_route_contract.py}"
IMAGE_ROUTE_API_HOST="${SUB2API_IMAGE_ROUTE_API_HOST:-api.turtleligpt.com}"
CADDY_TRANSACTION_PATH="${APP_DIR}/.gcp-tw-caddy-transaction.env"
CADDY_CUSTOMER_HOST_TRANSACTION_PATH="${APP_DIR}/.cf-opt-totools-caddy.env"
CADDY_SWITCH_TRANSACTION_PATH="${APP_DIR}/.sub2api-blue-green-caddy-transaction.env"
CADDY_UPSTREAM_FROM="${CADDY_UPSTREAM_FROM:-$OLD_CONTAINER:$APP_PORT}"
CADDY_UPSTREAM_TO="${CADDY_UPSTREAM_TO:-$NEW_CONTAINER:$APP_PORT}"
RUN_BACKUP="${RUN_BACKUP:-true}"
PULL_IMAGE="${PULL_IMAGE:-true}"
PRECREATE_ONLY="${PRECREATE_ONLY:-false}"
ROUTER_PREPARE_ONLY="${SUB2API_ROUTER_PREPARE_ONLY:-false}"
HEALTH_ATTEMPTS="${HEALTH_ATTEMPTS:-60}"
HEALTH_INTERVAL_SECONDS="${HEALTH_INTERVAL_SECONDS:-3}"
DRAIN_INTERVAL_SECONDS="${DRAIN_INTERVAL_SECONDS:-60}"
DRAIN_ACTIVE_WINDOW_SECONDS="${DRAIN_ACTIVE_WINDOW_SECONDS:-${DRAIN_MAX_WAIT_SECONDS:-600}}"
DRAIN_RETRY_DELAY_SECONDS="${DRAIN_RETRY_DELAY_SECONDS:-3600}"
DRAIN_MAX_RUNTIME_SECONDS="${DRAIN_MAX_RUNTIME_SECONDS:-0}"
DRAIN_LOG_FILE="${DRAIN_LOG_FILE:-/var/log/sub2api-drain-$NEW_CONTAINER.log}"
DRAIN_NOHUP_FILE="${DRAIN_NOHUP_FILE:-/var/log/sub2api-drain-$NEW_CONTAINER.nohup}"
DRAIN_PID_FILE="${DRAIN_PID_FILE:-/var/run/sub2api-drain-$NEW_CONTAINER.pid}"
REMOVE_EXISTING_NEW_CONTAINER="${REMOVE_EXISTING_NEW_CONTAINER:-true}"
ALLOW_ISOLATED_OLD_CONTAINER="${ALLOW_ISOLATED_OLD_CONTAINER:-false}"
# Internal recovery selector used by the server coordinator when Caddy has
# already been switched and must be restored. Hard upstream/Caddy-view checks
# remain strict; image-route evidence and payment readiness become warnings.
ROUTE_CONTRACT_WARN_ONLY="${SUB2API_RELEASE_ROUTE_CONTRACT_WARN_ONLY:-false}"
DUAL_NODE_RUNTIME_ENABLED="${SUB2API_DUAL_NODE_RUNTIME_ENABLED:-false}"
# A real authenticated request is an optional release gate. Production enables
# it after provisioning the root-only probe key; rollback calls explicitly
# disable it so an upstream outage cannot block recovery.
REAL_REQUEST_PROBE_ENABLED="${SUB2API_RELEASE_REAL_REQUEST_PROBE_ENABLED:-false}"
REAL_REQUEST_PROBE_SCRIPT="${SUB2API_RELEASE_REAL_REQUEST_PROBE_SCRIPT:-${APP_DIR}/scripts/sub2api-real-request-probe.sh}"
REAL_REQUEST_PROBE_KEY_FILE="${SUB2API_RELEASE_REAL_REQUEST_PROBE_KEY_FILE:-${APP_DIR}/secrets/release-probe-api-key}"
REAL_REQUEST_PROBE_MODEL="${SUB2API_RELEASE_REAL_REQUEST_PROBE_MODEL:-gpt-5.6-sol}"
# Forward releases normalize and verify the production ingress contract. A
# rollback may target a generation created before this contract existed, so
# the server coordinator can narrowly disable only the target-env identity
# check while retaining every ordinary rollback safety gate.
REQUEST_BODY_CONTRACT_ENFORCED="${SUB2API_RELEASE_REQUEST_BODY_CONTRACT_ENFORCED:-true}"
# This narrow mode validates the externally supplied dependency/runtime files
# and exits before any Docker or Caddy lifecycle operation.  The server
# coordinator uses it before discarding a stale stopped external target.
VALIDATE_EXTERNAL_RUNTIME_ONLY="${VALIDATE_EXTERNAL_RUNTIME_ONLY:-false}"
# A server-release coordinator keeps a durable local transaction alongside the
# Caddy transaction.  Once the live reload has been attempted, only that
# coordinator may decide whether the old generation can take back traffic: it
# first drains request admission and checks refund rollback readiness.
SERVER_WRAPPER_OWNS_CADDY_RECOVERY="${SUB2API_SERVER_WRAPPER_OWNS_CADDY_RECOVERY:-false}"
CADDY_SWITCH_RECOVERY_ACTION="${SUB2API_CADDY_SWITCH_RECOVERY_ACTION:-normal}"

# An unset mode retains legacy local behavior.  An explicitly blank or unknown
# mode is invalid rather than silently allowing local dependency use.
DEPENDENCY_MODE="${SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE-local}"
EXTERNAL_RUNTIME_ENV_FILE="${SUB2API_EXTERNAL_RUNTIME_ENV_FILE:-}"
EXTERNAL_CA_FILE="${SUB2API_EXTERNAL_CA_FILE:-}"
# Migration-only application override. "preserve" copies the active
# container's setting exactly; true/false deliberately replace it in the new
# generation. This keeps the Phase-A -> normal-final transition inside the
# audited blue-green transaction instead of requiring an ad-hoc docker create.
FIXED_EGRESS_COMPATIBILITY_MODE="${SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE:-preserve}"
# Rollback is invoked with OLD_CONTAINER/NEW_CONTAINER swapped so the helper
# can move Caddy back to the previous generation.  In that shape, `preserve`
# must copy the *rollback target* (the original old generation), not the
# currently failed source.  This internal, narrowly validated selector keeps
# the exact absent-versus-explicit compatibility setting intact.
FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER="${SUB2API_RELEASE_FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER:-}"
PROCESS_MODE_OVERRIDE="${SUB2API_RELEASE_PROCESS_MODE:-preserve}"
PROCESS_MODE_PRESERVE_SOURCE_CONTAINER="${SUB2API_RELEASE_PROCESS_MODE_PRESERVE_SOURCE_CONTAINER:-}"
REQUIRE_HEALTHY_WORKER_FOR_GATEWAY="${SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER:-true}"
WORKER_CONTAINER="${SUB2API_WORKER_CONTAINER:-sub2api-worker}"
TRAFFIC_STATE_FILE="${SUB2API_TRAFFIC_STATE_FILE_HOST:-${SUB2API_TRAFFIC_STATE_FILE:-/var/lib/sub2api/runtime/traffic-state}}"
BACKGROUND_STATE_DIR="${SUB2API_BACKGROUND_STATE_DIR_HOST:-/var/lib/sub2api/runtime/background}"
if [ -n "${SUB2API_BACKGROUND_STATE_DIR_HOST:-}" ]; then
  BACKGROUND_STATE_FILE="${BACKGROUND_STATE_DIR}/${NEW_CONTAINER}"
else
  # Preserve the legacy per-file override while standardizing new host-side
  # configuration on SUB2API_BACKGROUND_STATE_DIR_HOST.
  BACKGROUND_STATE_FILE="${SUB2API_BACKGROUND_STATE_FILE:-${BACKGROUND_STATE_DIR}/${NEW_CONTAINER}}"
fi
HEALTH_TOKEN_FILE="${SUB2API_INTERNAL_HEALTH_TOKEN_FILE:-${APP_DIR}/secrets/internal-health-token}"
CONTAINER_TRAFFIC_STATE_PATH="/run/sub2api-runtime/traffic-state"
CONTAINER_BACKGROUND_STATE_PATH="/run/sub2api-runtime/background-state"
CONTAINER_HEALTH_TOKEN_PATH="/run/sub2api-runtime/health-token"
UNIFIED_PAYMENT_VAULT_VOLUME="${SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME:-}"
FEISHU_MODE="${SUB2API_FEISHU_ENABLED:-preserve}"
FEISHU_ENABLED=false
OPS_FEISHU_ALERTS_MODE="${SUB2API_OPS_FEISHU_ALERTS_ENABLED:-preserve}"
OPS_FEISHU_ALERTS_ENABLED=false
FEISHU_VAULT_MOUNT_ARGS=()
SHOP_DAYPASS_ENABLED="${SHOP_DAYPASS_ENABLED:-false}"
SHOP_DAYPASS_PRODUCT_ID="${SHOP_DAYPASS_PRODUCT_ID:-0}"
DAYPASS_VAULT_MOUNT_ARGS=()
DAYPASS_VAULT_HELPER="${APP_DIR}/scripts/sub2api-daypass-vault-container.sh"
# Existing approved enrollment is Alipay sandbox. A method expansion must be
# explicit in the public runtime configuration, never an application default.
UNIFIED_PAYMENT_PAYMENT_METHODS="${UNIFIED_PAYMENT_PAYMENT_METHODS:-alipay}"
APPROVED_UNIFIED_PAYMENT_WEBHOOK_URL="https://api.turtleligpt.com/api/v1/payment/webhook/unified"
# Older managed blocks predate this optional field. Supply the pinned public
# destination at release time so their candidate containers still receive it.
UNIFIED_PAYMENT_WEBHOOK_URL="${UNIFIED_PAYMENT_WEBHOOK_URL:-$APPROVED_UNIFIED_PAYMENT_WEBHOOK_URL}"
IMAGE_UPSCALE_ENABLED="${IMAGE_UPSCALE_ENABLED:-false}"
IMAGE_UPSCALE_ALIYUN_ENABLED="${IMAGE_UPSCALE_ALIYUN_ENABLED:-false}"
IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET="${IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET:-}"
IMAGE_UPSCALE_COLAB_ENABLED="${IMAGE_UPSCALE_COLAB_ENABLED:-false}"
IMAGE_UPSCALE_COLAB_BASE_URL="${IMAGE_UPSCALE_COLAB_BASE_URL:-}"
IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF="${IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF:-}"
IMAGE_UPSCALE_COLAB_AGENT_SOCKET="${IMAGE_UPSCALE_COLAB_AGENT_SOCKET:-}"
IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS="${IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS:-90}"
IMAGE_UPSCALE_COLAB_MAX_CONCURRENT="${IMAGE_UPSCALE_COLAB_MAX_CONCURRENT:-1}"
IMAGE_UPSCALE_COLAB_MAX_QUEUE="${IMAGE_UPSCALE_COLAB_MAX_QUEUE:-8}"
IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS="${IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS:-90}"
IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH="${IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH:-true}"
IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED="${IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED:-true}"
IMAGE_UPSCALE_CENTRAL_MAX_QUEUE="${IMAGE_UPSCALE_CENTRAL_MAX_QUEUE:-32}"
IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS="${IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS:-12}"
IMAGE_UPSCALE_BASE_URL="${IMAGE_UPSCALE_BASE_URL:-https://hcmac-mini.tailfc4ed7.ts.net}"
IMAGE_UPSCALE_API_KEY_VAULT_REF="${IMAGE_UPSCALE_API_KEY_VAULT_REF:-vault://secret/data/infrastructure/office-mini-upscale-api-public-key-20260928#api_key}"
IMAGE_UPSCALE_VAULT_AGENT_SOCKET="${IMAGE_UPSCALE_VAULT_AGENT_SOCKET:-/run/sub2api-upscale-vault/public.sock}"
IMAGE_UPSCALE_REQUEST_TIMEOUT_SECONDS="${IMAGE_UPSCALE_REQUEST_TIMEOUT_SECONDS:-30}"
IMAGE_UPSCALE_JOB_TIMEOUT_SECONDS="${IMAGE_UPSCALE_JOB_TIMEOUT_SECONDS:-900}"
IMAGE_UPSCALE_POLL_INTERVAL_MS="${IMAGE_UPSCALE_POLL_INTERVAL_MS:-500}"
IMAGE_UPSCALE_RETRY_MAX="${IMAGE_UPSCALE_RETRY_MAX:-3}"
IMAGE_UPSCALE_MAX_CONCURRENT="${IMAGE_UPSCALE_MAX_CONCURRENT:-1}"
IMAGE_UPSCALE_MAX_QUEUE="${IMAGE_UPSCALE_MAX_QUEUE:-8}"
IMAGE_UPSCALE_MAX_RESULT_BYTES="${IMAGE_UPSCALE_MAX_RESULT_BYTES:-134217728}"
IMAGE_UPSCALE_VAULT_VOLUME="${SUB2API_IMAGE_UPSCALE_VAULT_VOLUME:-sub2api_image_upscale_vault}"
IMAGE_UPSCALE_VAULT_HELPER="${APP_DIR}/scripts/sub2api-image-upscale-vault-container.sh"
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
UNIFIED_PAYMENT_OVERRIDE_CONFIGURED=false
if [ "${UNIFIED_PAYMENT_ENABLED+x}" = x ]; then
  UNIFIED_PAYMENT_OVERRIDE_CONFIGURED=true
fi
URL_ALLOWLIST_OVERRIDE_CONFIGURED=false

TEMP_FILES=()
TEMP_FILE=""
RUNTIME_ENV_FILE=""
EXTERNAL_VALUES_FILE=""
FIXED_EGRESS_EXPECTED_PRESENT=""
FIXED_EGRESS_EXPECTED_VALUE=""
CADDY_RW_PID=""
CADDY_SWITCH_OWNED=false
RUNTIME_OVERRIDE_KEYS=(
  SUB2API_TRAFFIC_STATE_FILE SUB2API_BACKGROUND_STATE_FILE SUB2API_INTERNAL_HEALTH_TOKEN_FILE
)
PASSTHROUGH_ENV_KEYS=()
RELEASE_SOURCE_ENV_FILE=""
REQUEST_BODY_MIN_BYTES=134217728
REQUEST_BODY_OVERRIDE_KEYS=(
  SERVER_MAX_REQUEST_BODY_SIZE GATEWAY_MAX_BODY_SIZE GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES
)
UNIFIED_PAYMENT_ENV_KEYS=(
  UNIFIED_PAYMENT_ENABLED UNIFIED_PAYMENT_PAYMENT_METHODS UNIFIED_PAYMENT_BASE_URL UNIFIED_PAYMENT_ENVIRONMENT
  UNIFIED_PAYMENT_ORGANIZATION_ID UNIFIED_PAYMENT_PRODUCT_ID UNIFIED_PAYMENT_APP_ID
  UNIFIED_PAYMENT_REQUEST_KEY_ID UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF
  UNIFIED_PAYMENT_VAULT_AGENT_SOCKET UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON
  UNIFIED_PAYMENT_RETURN_URL UNIFIED_PAYMENT_WEBHOOK_URL
)
IMAGE_UPSCALE_COLAB_ENV_KEYS=(
  IMAGE_UPSCALE_COLAB_ENABLED IMAGE_UPSCALE_COLAB_BASE_URL IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF
  IMAGE_UPSCALE_COLAB_AGENT_SOCKET IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS IMAGE_UPSCALE_COLAB_MAX_CONCURRENT
  IMAGE_UPSCALE_COLAB_MAX_QUEUE IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH
  IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED IMAGE_UPSCALE_CENTRAL_MAX_QUEUE IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS
)
IMAGE_UPSCALE_ENV_KEYS=(
  IMAGE_UPSCALE_ALIYUN_ENABLED IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET
  "${IMAGE_UPSCALE_COLAB_ENV_KEYS[@]}"
  IMAGE_UPSCALE_ENABLED IMAGE_UPSCALE_BASE_URL IMAGE_UPSCALE_API_KEY_VAULT_REF IMAGE_UPSCALE_VAULT_AGENT_SOCKET
  IMAGE_UPSCALE_REQUEST_TIMEOUT_SECONDS IMAGE_UPSCALE_JOB_TIMEOUT_SECONDS IMAGE_UPSCALE_POLL_INTERVAL_MS
  IMAGE_UPSCALE_RETRY_MAX IMAGE_UPSCALE_MAX_CONCURRENT IMAGE_UPSCALE_MAX_QUEUE IMAGE_UPSCALE_MAX_RESULT_BYTES
)
SHANGHAI_DELIVERY_ENV_KEYS=(
  BATCH_IMAGE_SHANGHAI_DELIVERY_URL BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS
)
SHANGHAI_DELIVERY_OVERRIDE=false
SHANGHAI_VIDEO_FETCH_ENV_KEYS=(
  BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID
)
SHANGHAI_VIDEO_FETCH_OVERRIDE=false
DISPATCH_CONTROL_ENV_KEYS=(
  DISPATCH_HMAC_SECRET DISPATCH_VIDEO_ACCOUNT_ID
)
DISPATCH_CONTROL_OVERRIDE=false
for key in "${DISPATCH_CONTROL_ENV_KEYS[@]}"; do
  if [ "${!key+x}" = x ] && [ -n "${!key}" ]; then
    DISPATCH_CONTROL_OVERRIDE=true
  fi
done
DIGITAL_HUMAN_ENV_KEYS=(
  DIGITAL_HUMAN_COLAB_TOKEN DIGITAL_HUMAN_MODAL_TOKEN DIGITAL_HUMAN_RUNNINGHUB_API_KEY DIGITAL_HUMAN_PPIO_API_KEY DIGITAL_HUMAN_AI302_API_KEY DIGITAL_HUMAN_VIDU_API_KEY DIGITAL_HUMAN_HEYGEN_API_KEY
  DIGITAL_HUMAN_TOKYO_INGEST_ENABLED DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL DIGITAL_HUMAN_TOKYO_INGEST_SECRET
)
DIGITAL_HUMAN_OVERRIDE=false
DIGITAL_HUMAN_REVOKE_KEYS=()
for key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
  if [ "${!key+x}" = x ] && [ -n "${!key}" ]; then
    DIGITAL_HUMAN_OVERRIDE=true
  fi
done
URL_ALLOWLIST_ENV_KEYS=(
  SECURITY_URL_ALLOWLIST_ENABLED
  SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP
  SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS
  SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS
)
APPROVED_URL_ALLOWLIST_ENABLED=false
APPROVED_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=true
APPROVED_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=true
APPROVED_URL_ALLOWLIST_UPSTREAM_HOSTS='api.openai.com,api.anthropic.com,api.kimi.com,api.moonshot.ai,api.moonshot.cn,open.bigmodel.cn,api.minimaxi.com,api.minimax.io,opencode.ai,generativelanguage.googleapis.com,cloudcode-pa.googleapis.com,*.openai.azure.com,100.121.157.55:18000'
for key in "${URL_ALLOWLIST_ENV_KEYS[@]}"; do
  if [ "${!key+x}" = x ]; then
    URL_ALLOWLIST_OVERRIDE_CONFIGURED=true
  fi
done
PAYMENT_VAULT_MOUNT_ARGS=()
IMAGE_UPSCALE_VAULT_MOUNT_ARGS=()
IMAGE_UPSCALE_VAULT_REQUIRED=false

log() {
  printf '%s %s\n' "$(date -Is)" "$*"
}

die() {
  log "ERROR: $*" >&2
  exit 1
}

release_memory_check() {
  local stage="$1" policy="${APP_DIR}/.sub2api-release-memory.json"
  local helper="${APP_DIR}/scripts/sub2api-memory-pressure.py"
  # An opted-in forward release has to pass both checks. Recovery and a
  # stopped precreate must remain available, even during memory pressure.
  [ "$ALLOW_ISOLATED_OLD_CONTAINER" = false ] && [ "$ROUTE_CONTRACT_WARN_ONLY" = false ] \
    && [ "$PRECREATE_ONLY" = false ] || return 0
  [ -e "$policy" ] || [ -L "$policy" ] || return 0
  if [ "$stage" = before-start ] && container_running "$NEW_CONTAINER"; then
    return 0
  fi
  [ ! -L "$helper" ] && [ -f "$helper" ] && [ "$(stat -c '%u:%g:%a' "$helper")" = '0:0:750' ] \
    || die "release memory helper is missing or not a root:root regular file with mode 0750"
  local default_retry=0 max_seconds interval max_attempts attempt rc
  if [ "${SUB2API_ROUTER_PREPARE_ONLY:-false}" = true ]; then
    default_retry=60
  fi
  max_seconds="${SUB2API_BLUE_GREEN_MEMORY_GATE_RETRY_MAX_SECONDS:-$default_retry}"
  interval="${SUB2API_MEMORY_GATE_RETRY_INTERVAL_SECONDS:-10}"
  case "$max_seconds" in ''|*[!0-9]*) max_seconds=0 ;; esac
  case "$interval" in ''|*[!0-9]*|0) interval=10 ;; esac
  max_attempts=$(( max_seconds / interval + 1 ))
  for ((attempt = 1; attempt <= max_attempts; attempt++)); do
    rc=0
    timeout 7s /usr/bin/python3 -I -B "$helper" check "$stage" "$policy" || rc=$?
    if [ "$rc" -eq 0 ]; then
      return 0
    fi
    if [ "$rc" -ne 1 ] || [ "$attempt" -ge "$max_attempts" ]; then
      die "release memory gate refused ${stage}; existing traffic was not switched"
    fi
    log "memory gate (${stage}) transiently refused (attempt ${attempt}/${max_attempts}); retrying in ${interval}s"
    sleep "$interval"
  done
  die "release memory gate refused ${stage}; existing traffic was not switched"
}

caddy_namespace_remount() {
  local container_pid="$1" access_mode="$2"
  case "$CADDY_CONFIG_PATH" in
    /*) ;;
    *) return 1 ;;
  esac
  case "$access_mode" in
    rw|ro) ;;
    *) return 1 ;;
  esac
  # nsenter preserves the release service environment, whose PATH may omit
  # /bin. Execute the mount tool from the entered Caddy namespace explicitly:
  # a missing or non-executable target tool then fails this safety operation
  # before a startup-file write can proceed.
  nsenter -t "$container_pid" -m -- \
    /bin/mount -n -o "remount,$access_mode,bind" "$CADDY_CONFIG_PATH" "$CADDY_CONFIG_PATH"
}

remount_caddy_startup_read_only() {
  local container_pid="${CADDY_RW_PID:-}"
  [ -n "$container_pid" ] || return 0
  if caddy_namespace_remount "$container_pid" ro >/dev/null 2>&1; then
    CADDY_RW_PID=""
    return 0
  fi
  return 1
}

cleanup() {
  local exit_status=$? file restore_status=0 recovery_status=0 recovery_attempted=false
  trap - EXIT
  set +e
  if ! remount_caddy_startup_read_only; then
    log "ERROR: could not restore the Caddy startup bind read-only before recovery" >&2
    restore_status=1
  fi
  if [ "$CADDY_SWITCH_OWNED" = true ] && [ -e "$CADDY_SWITCH_TRANSACTION_PATH" ]; then
    if caddy_switch_requires_server_wrapper_recovery; then
      log "retained Caddy upstream switch after a live reload attempt; server-release coordinator must run the guarded refund recovery before restoration" >&2
    else
      recovery_attempted=true
      restore_caddy_switch
      recovery_status=$?
      if [ "$recovery_status" -eq 0 ]; then
        log "restored interrupted Caddy upstream switch before exit"
      else
        restore_status="$recovery_status"
        log "ERROR: automatic Caddy restoration failed; transaction retained at $CADDY_SWITCH_TRANSACTION_PATH" >&2
      fi
    fi
  fi
  # restore_caddy_switch re-enters sync_caddy_startup_file. If that nested
  # recovery fails at its final remount, CADDY_RW_PID remains set; make one
  # final best-effort safety pass before the process exits.
  if ! remount_caddy_startup_read_only; then
    restore_status=1
    log "ERROR: Caddy startup bind may still be read-write after recovery" >&2
  fi
  for file in "${TEMP_FILES[@]:-}"; do
    [ -n "$file" ] || continue
    rm -f -- "$file"
  done
  if [ "$exit_status" -eq 0 ] && { [ "$recovery_attempted" = true ] || [ "$restore_status" -ne 0 ]; }; then
    exit_status=1
  fi
  exit "$exit_status"
}
trap cleanup EXIT

new_temp_file() {
  TEMP_FILE="$(mktemp)"
  chmod 600 "$TEMP_FILE"
  TEMP_FILES+=("$TEMP_FILE")
}

container_exists() {
  docker inspect "$1" >/dev/null 2>&1
}

container_status() {
  docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$1" 2>/dev/null || true
}

container_running() {
  docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null | grep -qx true
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

require_bool() {
  case "$2" in
    true|false) ;;
    *) die "$1 must be true or false" ;;
  esac
}

require_positive_integer() {
  case "$2" in
    ''|*[!0-9]*) die "$1 must be a positive integer" ;;
  esac
  [ "$2" -gt 0 ] || die "$1 must be a positive integer"
}

require_docker_name() {
  case "$2" in
    ''|*[!A-Za-z0-9_.-]*) die "$1 contains unsupported characters" ;;
  esac
}

validate_unified_payment_runtime() {
	local key value profile
	if [ "${UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64:-}" != "" ]; then
		die "UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64 is forbidden; use the memory-only Vault agent"
	fi
	[ "$UNIFIED_PAYMENT_OVERRIDE_CONFIGURED" = true ] || return 0
	require_bool UNIFIED_PAYMENT_ENABLED "$UNIFIED_PAYMENT_ENABLED"
	# A complete profile may be staged with the runtime gateway disabled while
	# the central binding is registered. An old deployment that supplies only
	# the disabled switch remains compatible and gets no socket volume.
	if [ "$UNIFIED_PAYMENT_ENABLED" = false ] && [ -z "${UNIFIED_PAYMENT_BASE_URL:-}" ]; then
		return 0
	fi
	for key in "${UNIFIED_PAYMENT_ENV_KEYS[@]}"; do
    value="${!key-}"
    [ -n "$value" ] || die "$key is required when unified payment is enabled"
    case "$value" in *$'\n'*|*$'\r'*) die "$key contains unsupported characters" ;; esac
  done
	case "$UNIFIED_PAYMENT_PAYMENT_METHODS" in
		alipay|wechat_pay|alipay,wechat_pay|wechat_pay,alipay) ;;
		*) die "UNIFIED_PAYMENT_PAYMENT_METHODS is invalid" ;;
	esac
	[ "$UNIFIED_PAYMENT_BASE_URL" = "https://pay.totools.cn" ] \
		|| die "UNIFIED_PAYMENT_BASE_URL does not match the approved unified payment service"
	case "$UNIFIED_PAYMENT_ENVIRONMENT" in
		sandbox)
			profile=sandbox
			[ "$UNIFIED_PAYMENT_APP_ID" = "app.sub2.sandbox" ] \
				|| die "UNIFIED_PAYMENT_APP_ID does not match the approved Sub2 sandbox app"
			[ "$UNIFIED_PAYMENT_REQUEST_KEY_ID" = "sub2.request.sandbox.v1" ] \
				|| die "UNIFIED_PAYMENT_REQUEST_KEY_ID does not match the approved Sub2 sandbox key"
			[ "$UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF" = "vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64" ] \
				|| die "UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF does not match the approved sandbox Vault field"
			;;
		live)
			profile=live
			[ "$UNIFIED_PAYMENT_APP_ID" = "app.sub2.live" ] \
				|| die "UNIFIED_PAYMENT_APP_ID does not match the approved Sub2 live app"
			[ "$UNIFIED_PAYMENT_REQUEST_KEY_ID" = "sub2.request.live.v1" ] \
				|| die "UNIFIED_PAYMENT_REQUEST_KEY_ID does not match the approved Sub2 live key"
			[ "$UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF" = "vault://secret/data/sub2api/unified-payment/live#request_private_key_base64" ] \
				|| die "UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF does not match the approved live Vault field"
			;;
		*) die "UNIFIED_PAYMENT_ENVIRONMENT must be sandbox or live" ;;
	esac
	[ "$UNIFIED_PAYMENT_ORGANIZATION_ID" = "84fc3e66-e959-4bc8-8d78-6f8c3d3483fb" ] \
		|| die "UNIFIED_PAYMENT_ORGANIZATION_ID does not match the approved Sub2 $profile scope"
	[ "$UNIFIED_PAYMENT_PRODUCT_ID" = "00da03c5-bc5c-4edb-9d4c-c77da0e969d5" ] \
		|| die "UNIFIED_PAYMENT_PRODUCT_ID does not match the approved Sub2 $profile scope"
	[ "$UNIFIED_PAYMENT_VAULT_AGENT_SOCKET" = "$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH/public.sock" ] \
		|| die "UNIFIED_PAYMENT_VAULT_AGENT_SOCKET does not match the mounted agent socket"
  [ "$UNIFIED_PAYMENT_RETURN_URL" = "https://www.turtleligpt.com/payment/result" ] \
    || die "UNIFIED_PAYMENT_RETURN_URL does not match the approved Sub2 result page"
  [ "$UNIFIED_PAYMENT_WEBHOOK_URL" = "$APPROVED_UNIFIED_PAYMENT_WEBHOOK_URL" ] \
    || die "UNIFIED_PAYMENT_WEBHOOK_URL does not match the approved Sub2 webhook endpoint"
	require_docker_name SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME "$UNIFIED_PAYMENT_VAULT_VOLUME"
	[ "$UNIFIED_PAYMENT_VAULT_VOLUME" = "$APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME" ] \
		|| die "SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME does not match the approved Sub2 volume"
  validate_unified_payment_webhook_keys "$UNIFIED_PAYMENT_ENVIRONMENT" "$UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON" \
    || die "UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON is invalid"
	if [ "$UNIFIED_PAYMENT_ENABLED" = true ]; then
		PAYMENT_VAULT_MOUNT_ARGS=(
			--mount "type=volume,source=$UNIFIED_PAYMENT_VAULT_VOLUME,target=$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH,readonly"
		)
	fi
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

validate_image_upscale_runtime() {
	local value sidecar_image ready_action=ready-auto
	require_bool IMAGE_UPSCALE_ALIYUN_ENABLED "$IMAGE_UPSCALE_ALIYUN_ENABLED"
	[ "${IMAGE_UPSCALE_ALIYUN_CREDENTIALS+x}" != x ] || die "raw Aliyun image credentials are forbidden"
	case "$IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET" in
		''|"$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/aliyun/public.sock") ;;
		*) die "invalid host Aliyun agent socket" ;;
	esac
	if [ "$IMAGE_UPSCALE_ALIYUN_ENABLED" = true ]; then
		[ "$IMAGE_UPSCALE_ENABLED" = true ] || die "Aliyun fallback requires Mini upscaling"
		ready_action=ready-aliyun-auto
	fi
	require_bool IMAGE_UPSCALE_COLAB_ENABLED "$IMAGE_UPSCALE_COLAB_ENABLED"
	[ "${IMAGE_UPSCALE_COLAB_TOKEN+x}" != x ] || die "raw Colab image upscale token is forbidden"
	case "$IMAGE_UPSCALE_COLAB_AGENT_SOCKET" in
		''|"$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/colab/public.sock"|"$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/public.sock") ;;
		*) die "invalid Colab image upscale agent socket" ;;
	esac
	if [ "$IMAGE_UPSCALE_COLAB_ENABLED" = true ]; then
		[ "$IMAGE_UPSCALE_ENABLED" = true ] || die "Colab upscaling requires Mini upscaling"
		require_bool IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH "$IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH"
		require_bool IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED "$IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED"
		case "$IMAGE_UPSCALE_COLAB_BASE_URL" in
			https://*) ;;
			*) die "IMAGE_UPSCALE_COLAB_BASE_URL must be an HTTPS origin" ;;
		esac
		case "$IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF" in
			vault://secret/data/*#*) ;;
			*) die "IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF must be a valid Vault reference" ;;
		esac
		for value in "$IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS" "$IMAGE_UPSCALE_COLAB_MAX_CONCURRENT" "$IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS" "$IMAGE_UPSCALE_CENTRAL_MAX_QUEUE"; do
			case "$value" in ''|*[!0-9]*|0) die "Colab image upscale positive numeric configuration is invalid" ;; esac
		done
		for value in "$IMAGE_UPSCALE_COLAB_MAX_QUEUE" "$IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS"; do
			case "$value" in ''|*[!0-9]*) die "Colab image upscale bounded numeric configuration is invalid" ;; esac
		done
		[ "$IMAGE_UPSCALE_COLAB_MAX_CONCURRENT" -le 4 ] || die "IMAGE_UPSCALE_COLAB_MAX_CONCURRENT exceeds the pool limit"
		[ "$IMAGE_UPSCALE_COLAB_MAX_QUEUE" -le 64 ] || die "IMAGE_UPSCALE_COLAB_MAX_QUEUE exceeds the local bound"
		[ "$IMAGE_UPSCALE_CENTRAL_MAX_QUEUE" -le 128 ] || die "IMAGE_UPSCALE_CENTRAL_MAX_QUEUE exceeds the local bound"
		[ "$IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS" -le 120 ] || die "IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS exceeds the bound"
	fi
	require_bool IMAGE_UPSCALE_ENABLED "$IMAGE_UPSCALE_ENABLED"
	IMAGE_UPSCALE_VAULT_REQUIRED=false
	if [ "$IMAGE_UPSCALE_ENABLED" = true ]; then
		[ "$IMAGE_UPSCALE_BASE_URL" = "https://hcmac-mini.tailfc4ed7.ts.net" ] \
			|| die "IMAGE_UPSCALE_BASE_URL does not match the approved Office Mini gateway"
		[ "$IMAGE_UPSCALE_VAULT_AGENT_SOCKET" = "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/public.sock" ] \
			|| die "IMAGE_UPSCALE_VAULT_AGENT_SOCKET does not match the mounted agent socket"
		for value in "$IMAGE_UPSCALE_REQUEST_TIMEOUT_SECONDS" "$IMAGE_UPSCALE_JOB_TIMEOUT_SECONDS" \
			"$IMAGE_UPSCALE_POLL_INTERVAL_MS" "$IMAGE_UPSCALE_MAX_CONCURRENT" "$IMAGE_UPSCALE_MAX_RESULT_BYTES"; do
			case "$value" in ''|*[!0-9]*|0) die "image upscale positive numeric configuration is invalid" ;; esac
		done
		for value in "$IMAGE_UPSCALE_RETRY_MAX" "$IMAGE_UPSCALE_MAX_QUEUE"; do
			case "$value" in ''|*[!0-9]*) die "image upscale bounded numeric configuration is invalid" ;; esac
		done
		[ "$IMAGE_UPSCALE_MAX_CONCURRENT" -le 2 ] || die "IMAGE_UPSCALE_MAX_CONCURRENT exceeds the gateway limit"
		[ "$IMAGE_UPSCALE_MAX_QUEUE" -le 64 ] || die "IMAGE_UPSCALE_MAX_QUEUE exceeds the local bound"
	fi
	if [ "$IMAGE_UPSCALE_ENABLED" = true ] || [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ]; then
		[ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ] \
			|| die "Batch Image COS Vault references are required for the shared Vault sidecar"
		[ "$IMAGE_UPSCALE_API_KEY_VAULT_REF" = "vault://secret/data/infrastructure/office-mini-upscale-api-public-key-20260928#api_key" ] \
			|| die "IMAGE_UPSCALE_API_KEY_VAULT_REF does not match the approved Vault field"
		require_docker_name SUB2API_IMAGE_UPSCALE_VAULT_VOLUME "$IMAGE_UPSCALE_VAULT_VOLUME"
		[ "$IMAGE_UPSCALE_VAULT_VOLUME" = "$APPROVED_IMAGE_UPSCALE_VAULT_VOLUME" ] \
			|| die "SUB2API_IMAGE_UPSCALE_VAULT_VOLUME does not match the approved Sub2 volume"
		docker volume inspect "$IMAGE_UPSCALE_VAULT_VOLUME" >/dev/null 2>&1 \
			|| die "image upscale Vault socket volume is missing"
		[ -f "$IMAGE_UPSCALE_VAULT_HELPER" ] && [ ! -L "$IMAGE_UPSCALE_VAULT_HELPER" ] \
			&& [ -x "$IMAGE_UPSCALE_VAULT_HELPER" ] \
			|| die "image upscale Vault helper is missing or unsafe"
		[ "$(realpath -e -- "$IMAGE_UPSCALE_VAULT_HELPER")" = "$IMAGE_UPSCALE_VAULT_HELPER" ] \
			|| die "image upscale Vault helper must be canonical"
		sidecar_image="$(docker inspect sub2api-upscale-vault --format '{{.Config.Image}}' 2>/dev/null)" \
			|| die "image upscale Vault agent is missing"
		SUB2API_IMAGE_UPSCALE_VAULT_CONTAINER_ALLOW_NON_ROOT_FOR_TESTS="${SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS:-0}" \
			bash "$IMAGE_UPSCALE_VAULT_HELPER" "$ready_action" "$sidecar_image" >/dev/null \
			|| die "image upscale Vault agent failed hardened readiness verification"
		if [ "$IMAGE_UPSCALE_COLAB_ENABLED" = true ] \
			&& [ "$IMAGE_UPSCALE_COLAB_AGENT_SOCKET" = "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/colab/public.sock" ] \
			&& [ "${SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS:-0}" != 1 ]; then
			systemctl is-active --quiet sub2api-image-upscale-colab-credential.service \
				|| die "Colab image upscale host credential service is not active"
			docker exec sub2api-upscale-vault /app/sub2api-vault-agent check \
				--public-socket "$IMAGE_UPSCALE_COLAB_AGENT_SOCKET" >/dev/null 2>&1 \
				|| die "Colab image upscale host credential socket failed readiness check"
		fi
		IMAGE_UPSCALE_VAULT_REQUIRED=true
		IMAGE_UPSCALE_VAULT_MOUNT_ARGS=(
			--mount "type=volume,source=$IMAGE_UPSCALE_VAULT_VOLUME,target=$CONTAINER_IMAGE_UPSCALE_VAULT_PATH,readonly"
		)
	fi
}

resolve_image_delivery_rollback_profile() {
  # The rollback target already exists. Check its exact image profile, not the
  # desired flags that may have caused this release to fail.
  [ "$ROUTE_CONTRACT_WARN_ONLY" = true ] && [ "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" = "$NEW_CONTAINER" ] || return 0
  local key value inspect_env
  inspect_env="$(docker inspect "$NEW_CONTAINER" --format '{{range .Config.Env}}{{println .}}{{end}}')" \
    || die "rollback image delivery target environment is unavailable"
  for key in IMAGE_UPSCALE_ALIYUN_ENABLED IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET "${IMAGE_UPSCALE_COLAB_ENV_KEYS[@]}" "${SHANGHAI_DELIVERY_ENV_KEYS[@]}" "${SHANGHAI_VIDEO_FETCH_ENV_KEYS[@]}"; do
    if ! value="$(printf '%s\n' "$inspect_env" | awk -v key="$key" '
      index($0, key "=") == 1 { value = substr($0, length(key) + 2); count++ }
      END { if (count > 1) exit 1; if (count == 1) print "present:" value }
    ')"; then die "rollback image delivery profile is ambiguous"; fi
    if [ -n "$value" ]; then
      printf -v "$key" '%s' "${value#present:}"
    else
      case "$key" in
        IMAGE_UPSCALE_ALIYUN_ENABLED) IMAGE_UPSCALE_ALIYUN_ENABLED=false ;;
        IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET) IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET='' ;;
        IMAGE_UPSCALE_COLAB_ENABLED) IMAGE_UPSCALE_COLAB_ENABLED=false ;;
        IMAGE_UPSCALE_COLAB_BASE_URL) IMAGE_UPSCALE_COLAB_BASE_URL='' ;;
        IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF) IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF='' ;;
        IMAGE_UPSCALE_COLAB_AGENT_SOCKET) IMAGE_UPSCALE_COLAB_AGENT_SOCKET='' ;;
        IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS) IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS=90 ;;
        IMAGE_UPSCALE_COLAB_MAX_CONCURRENT) IMAGE_UPSCALE_COLAB_MAX_CONCURRENT=1 ;;
        IMAGE_UPSCALE_COLAB_MAX_QUEUE) IMAGE_UPSCALE_COLAB_MAX_QUEUE=8 ;;
        IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS) IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS=90 ;;
        IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH) IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH=true ;;
        IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED) IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED=true ;;
        IMAGE_UPSCALE_CENTRAL_MAX_QUEUE) IMAGE_UPSCALE_CENTRAL_MAX_QUEUE=32 ;;
        IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS) IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS=12 ;;
        *) unset "$key" ;;
      esac
    fi
  done
}

validate_shanghai_delivery_runtime() {
  local key count=0 video_count=0
  for key in "${SHANGHAI_DELIVERY_ENV_KEYS[@]}"; do
    if [ "${!key+x}" = x ]; then count=$((count + 1)); fi
  done
  for key in "${SHANGHAI_VIDEO_FETCH_ENV_KEYS[@]}"; do
    if [ "${!key+x}" = x ]; then video_count=$((video_count + 1)); fi
  done
  if [ "$count" -ne 0 ]; then
    [ "$count" -eq "${#SHANGHAI_DELIVERY_ENV_KEYS[@]}" ] || die "incomplete Shanghai image delivery profile"
    SHANGHAI_DELIVERY_OVERRIDE=true
    require_bool BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS "$BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS"
    python3 - "$BATCH_IMAGE_SHANGHAI_DELIVERY_URL" "$BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID" \
      "$BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS" "${IMAGE_UPSCALE_ALIYUN_ENABLED}" <<'PY' || die "invalid Shanghai image delivery profile"
import ipaddress
import re
import sys

url, canary, all_users, aliyun = sys.argv[1:]
if not re.fullmatch(r"0|[1-9][0-9]{0,18}", canary) or int(canary) > 2**63 - 1:
    sys.exit(1)
if not url:
    sys.exit(0 if canary == "0" and all_users == "false" else 1)
match = re.fullmatch(r"http://(100\.[0-9]+\.[0-9]+\.[0-9]+):18486", url)
try:
    allowed = match and ipaddress.IPv4Address(match[1]) in ipaddress.IPv4Network("100.64.0.0/10")
except ValueError:
    allowed = False
sys.exit(0 if allowed and aliyun == "true" and (all_users == "false" or canary == "0") else 1)
PY
  fi
  [ "$video_count" -ne 0 ] || return 0
  [ "$video_count" -eq "${#SHANGHAI_VIDEO_FETCH_ENV_KEYS[@]}" ] || die "incomplete Shanghai video fetch profile"
  SHANGHAI_VIDEO_FETCH_OVERRIDE=true
  require_bool BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED "$BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED"
  python3 - "${BATCH_IMAGE_SHANGHAI_DELIVERY_URL:-}" "$BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED" \
    "$BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID" <<'PY' || die "invalid Shanghai video fetch profile"
import ipaddress
import re
import sys

url, enabled, canary = sys.argv[1:]
if not re.fullmatch(r"0|[1-9][0-9]{0,18}", canary) or int(canary) > 2**63 - 1:
    sys.exit(1)
if enabled == "true" and canary != "0":
    sys.exit(1)
if enabled == "false" and canary == "0":
    sys.exit(0)
match = re.fullmatch(r"http://(100\.[0-9]+\.[0-9]+\.[0-9]+):18486", url)
try:
    allowed = match and ipaddress.IPv4Address(match[1]) in ipaddress.IPv4Network("100.64.0.0/10")
except ValueError:
    allowed = False
sys.exit(0 if allowed else 1)
PY
}

validate_absolute_path() {
  local label="$1"
  local path="$2"
  case "$path" in
    /*) ;;
    *) die "$label must be an absolute path" ;;
  esac
  case "$path" in
    *$'\n'*|*$'\r'*) die "$label must not contain a line break" ;;
    *,*) die "$label must not contain a comma" ;;
    *'|'*) die "$label must not contain a pipe" ;;
  esac
}

validate_canonical_file_path() {
  local label="$1"
  local path="$2"
  local canonical_path

  validate_absolute_path "$label" "$path"
  canonical_path="$(realpath -e -- "$path")" \
    || die "$label must resolve to an existing canonical file"
  [ "$canonical_path" = "$path" ] \
    || die "$label must not traverse a symlink or contain a non-canonical path"
}


validate_runtime_file() {
  local label="$1" path="$2" expected_uid="$3" expected_gid="$4" expected_mode="$5"
  validate_canonical_file_path "$label" "$path"
  [ -f "$path" ] && [ ! -L "$path" ] || die "$label must be a regular non-symlink file"
  [ "$(stat -c '%u' "$path")" = "$expected_uid" ] || die "$label has an unexpected owner"
  [ "$(stat -c '%g' "$path")" = "$expected_gid" ] || die "$label has an unexpected group"
  [ "$(stat -c '%a' "$path")" = "$expected_mode" ] || die "$label has an unexpected mode"
}

validate_runtime_files() {
  validate_runtime_file SUB2API_TRAFFIC_STATE_FILE "$TRAFFIC_STATE_FILE" 0 0 644
  validate_runtime_file SUB2API_BACKGROUND_STATE_FILE "$BACKGROUND_STATE_FILE" 0 0 644
  validate_runtime_file SUB2API_INTERNAL_HEALTH_TOKEN_FILE "$HEALTH_TOKEN_FILE" 1000 1000 600
}


write_unified_payment_overrides() {
  local output_file="$1"
  local key value
  [ "$UNIFIED_PAYMENT_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${UNIFIED_PAYMENT_ENV_KEYS[@]}"; do
    value="${!key-}"
    printf '%s=%s\n' "$key" "$value" >>"$output_file"
  done
}

write_image_upscale_overrides() {
	local output_file="$1"
	local key value
	for key in "${IMAGE_UPSCALE_ENV_KEYS[@]}"; do
		value="${!key-}"
		if [ "$key" = IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET ] && [ -z "$value" ]; then continue; fi
		case "$key" in
			IMAGE_UPSCALE_COLAB_*|IMAGE_UPSCALE_CENTRAL_*)
				if [ "$IMAGE_UPSCALE_COLAB_ENABLED" != true ]; then continue; fi
				if [ "$key" = IMAGE_UPSCALE_COLAB_AGENT_SOCKET ] && [ -z "$value" ]; then continue; fi
				;;
		esac
		printf '%s=%s\n' "$key" "$value" >>"$output_file"
	done
}

write_batch_image_delivery_cos_overrides() {
  local output_file="$1" key
  [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
    printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
  done
}

validate_url_allowlist_runtime() {
  local key
  [ "$URL_ALLOWLIST_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${URL_ALLOWLIST_ENV_KEYS[@]}"; do
    [ "${!key+x}" = x ] \
      || die "all SECURITY_URL_ALLOWLIST_* release settings must be provided together"
  done
  require_bool SECURITY_URL_ALLOWLIST_ENABLED "$SECURITY_URL_ALLOWLIST_ENABLED"
  require_bool SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP "$SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP"
  require_bool SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS "$SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS"
  [ -n "$SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS" ] \
    || die "SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS must not be empty"
  python3 - "$SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS" <<'PY' \
    || die "SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS must be a comma-separated host[:port] list"
import ipaddress
import re
import sys

items = [item.strip() for item in sys.argv[1].split(",")]
if not items or any(not item for item in items) or len(items) != len(set(items)):
    raise SystemExit(1)
for item in items:
    if any(ch.isspace() for ch in item) or any(ch in item for ch in "/@?#\\") or "://" in item:
        raise SystemExit(1)
    host = item
    port = None
    if item.count(":") == 1:
        possible_host, possible_port = item.rsplit(":", 1)
        if possible_port.isdigit():
            host, port = possible_host, int(possible_port)
    elif item.count(":") > 1:
        raise SystemExit(1)
    if port is not None and not 1 <= port <= 65535:
        raise SystemExit(1)
    candidate = host[2:] if host.startswith("*.") else host
    if not candidate:
        raise SystemExit(1)
    try:
        ipaddress.ip_address(candidate)
    except ValueError:
        if len(candidate) > 253 or not all(
            re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?", label)
            for label in candidate.split(".")
        ):
            raise SystemExit(1)
PY
  [ "$SECURITY_URL_ALLOWLIST_ENABLED" = "$APPROVED_URL_ALLOWLIST_ENABLED" ] \
    || die "SECURITY_URL_ALLOWLIST_ENABLED does not match the reviewed production policy"
  [ "$SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP" = "$APPROVED_URL_ALLOWLIST_ALLOW_INSECURE_HTTP" ] \
    || die "SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP does not match the reviewed production policy"
  [ "$SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS" = "$APPROVED_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS" ] \
    || die "SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS does not match the reviewed production policy"
  [ "$SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS" = "$APPROVED_URL_ALLOWLIST_UPSTREAM_HOSTS" ] \
    || die "SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS does not match the reviewed production policy"
}

write_url_allowlist_overrides() {
  local output_file="$1" key
  [ "$URL_ALLOWLIST_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${URL_ALLOWLIST_ENV_KEYS[@]}"; do
    printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
  done
}

container_matches_url_allowlist_env() {
  local inspect_env="$1" key expected_value actual_value
  [ "$URL_ALLOWLIST_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${URL_ALLOWLIST_ENV_KEYS[@]}"; do
    expected_value="${!key}"
    actual_value="$(awk -v expected_key="$key" '
      index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
      END { if (count != 1) exit 1; print value }
    ' "$inspect_env")" || return 1
    [ "$actual_value" = "$expected_value" ] || return 1
  done
}

container_matches_unified_payment_env() {
  local inspect_env="$1"
  local key expected_value actual_value
  ! grep -q '^UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64=' "$inspect_env" || return 1
  [ "$UNIFIED_PAYMENT_OVERRIDE_CONFIGURED" = true ] || return 0
  for key in "${UNIFIED_PAYMENT_ENV_KEYS[@]}"; do
    expected_value="${!key-}"
    if ! actual_value="$(awk -v expected_key="$key" '
      index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
      END { if (count != 1) exit 1; print value }
    ' "$inspect_env")"; then
      return 1
    fi
    [ "$actual_value" = "$expected_value" ] || return 1
  done
}

container_matches_image_upscale_env() {
	local inspect_env="$1"
	local key expected_value actual_value configured_count
	! grep -Eq '^IMAGE_UPSCALE_(API_KEY|ALIYUN_CREDENTIALS|COLAB_TOKEN)=' "$inspect_env" || return 1
	configured_count="$(awk '
		/^IMAGE_UPSCALE_[A-Z0-9_]*=/ { count += 1 }
		END { print count + 0 }
	' "$inspect_env")"
	# A rollback target created before this feature has no upscale variables at
	# all. It is equivalent to the disabled default, but a partial configuration
	# is never accepted.
	if [ "$IMAGE_UPSCALE_ENABLED" = false ] && [ "$configured_count" -eq 0 ]; then
		return 0
	fi
	for key in "${IMAGE_UPSCALE_ENV_KEYS[@]}"; do
		# Pre-fallback containers are equivalent only to explicit fallback-off.
		if [ "$key" = IMAGE_UPSCALE_ALIYUN_ENABLED ] && [ "$IMAGE_UPSCALE_ALIYUN_ENABLED" = false ] && ! grep -q "^${key}=" "$inspect_env"; then continue; fi
		expected_value="${!key-}"
		if [ "$key" = IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET ] && [ -z "$expected_value" ] && ! grep -q "^${key}=" "$inspect_env"; then continue; fi
		case "$key" in
			IMAGE_UPSCALE_COLAB_*|IMAGE_UPSCALE_CENTRAL_*)
				if [ "$IMAGE_UPSCALE_COLAB_ENABLED" = false ] && ! grep -q "^${key}=" "$inspect_env"; then continue; fi
				if [ "$key" = IMAGE_UPSCALE_COLAB_AGENT_SOCKET ] && [ -z "$expected_value" ] && ! grep -q "^${key}=" "$inspect_env"; then continue; fi
				;;
		esac
		if ! actual_value="$(awk -v expected_key="$key" '
			index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
			END { if (count != 1) exit 1; print value }
		' "$inspect_env")"; then
			return 1
		fi
		[ "$actual_value" = "$expected_value" ] || return 1
	done
}

container_matches_shanghai_delivery_env() {
  local inspect_env="$1" key actual_value
  if [ "$SHANGHAI_DELIVERY_OVERRIDE" = true ]; then
    for key in "${SHANGHAI_DELIVERY_ENV_KEYS[@]}"; do
      actual_value="$(awk -v key="$key" '
        index($0, key "=") == 1 { value = substr($0, length(key) + 2); count++ }
        END { if (count != 1) exit 1; print value }
      ' "$inspect_env")" || return 1
      [ "$actual_value" = "${!key}" ] || return 1
    done
  fi
  if [ "$SHANGHAI_VIDEO_FETCH_OVERRIDE" = true ]; then
    for key in "${SHANGHAI_VIDEO_FETCH_ENV_KEYS[@]}"; do
      actual_value="$(awk -v key="$key" '
        index($0, key "=") == 1 { value = substr($0, length(key) + 2); count++ }
        END { if (count != 1) exit 1; print value }
      ' "$inspect_env")" || return 1
      [ "$actual_value" = "${!key}" ] || return 1
    done
  fi
}

container_matches_fixed_egress_compatibility_env() {
  local inspect_env="$1"
  local actual_count actual_value

  actual_count="$(awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
    index($0, expected_key "=") == 1 {
      count += 1
    }
    END { print count + 0 }
  ' "$inspect_env")"
  if [ "$FIXED_EGRESS_EXPECTED_PRESENT" = false ]; then
    [ "$actual_count" -eq 0 ]
    return
  fi
  [ "$FIXED_EGRESS_EXPECTED_PRESENT" = true ] || return 1
  [ "$actual_count" -eq 1 ] || return 1
  actual_value="$(awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
    index($0, expected_key "=") == 1 {
      print substr($0, length(expected_key) + 2)
    }
  ' "$inspect_env")"
  [ "$actual_value" = "$FIXED_EGRESS_EXPECTED_VALUE" ]
}

container_matches_process_mode_env() {
  local actual
  actual="$(grep '^SUB2API_PROCESS_MODE=' "$1" || [ "$?" -eq 1 ])" || return 1
  [ "$actual" = "$PROCESS_MODE_EXPECTED_ENV" ]
}

resolve_process_mode_expectation() {
  local source_container inspect_env
  if [ "$PROCESS_MODE_OVERRIDE" != preserve ]; then
    PROCESS_MODE_EXPECTED_ENV="SUB2API_PROCESS_MODE=$PROCESS_MODE_OVERRIDE"
    return
  fi
  # The legacy rollback selector already identifies the preserved generation
  # in callers that have not supplied the dedicated process-mode selector.
  source_container="${PROCESS_MODE_PRESERVE_SOURCE_CONTAINER:-$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER}"
  if [ -z "$source_container" ]; then
    source_container="$OLD_CONTAINER"
    if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] && ! container_exists "$OLD_CONTAINER"; then
      source_container="$NEW_CONTAINER"
    fi
  fi
  new_temp_file
  inspect_env="$TEMP_FILE"
  docker inspect "$source_container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env" \
    || die "could not inspect process mode from source container $source_container"
  PROCESS_MODE_EXPECTED_ENV="$(grep '^SUB2API_PROCESS_MODE=' "$inspect_env" || [ "$?" -eq 1 ])" \
    || die "could not read process mode from source container $source_container"
  case "$PROCESS_MODE_EXPECTED_ENV" in
    ''|SUB2API_PROCESS_MODE=all|SUB2API_PROCESS_MODE=gateway) ;;
    *) die "source container must have zero or one SUB2API_PROCESS_MODE entry, with role all or gateway" ;;
  esac
}

require_gateway_worker() {
  local inspect_env
  if [ "$PROCESS_MODE_EXPECTED_ENV" != 'SUB2API_PROCESS_MODE=gateway' ] \
    || [ "$PRECREATE_ONLY" = true ] || [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] \
    || [ "$ROUTE_CONTRACT_WARN_ONLY" = true ] || [ "$REQUIRE_HEALTHY_WORKER_FOR_GATEWAY" = false ]; then
    return 0
  fi
  new_temp_file
  inspect_env="$TEMP_FILE"
  if [ "$WORKER_CONTAINER" = "$OLD_CONTAINER" ] || [ "$WORKER_CONTAINER" = "$NEW_CONTAINER" ] \
    || [ "$(docker inspect "$WORKER_CONTAINER" --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}' 2>/dev/null)" != 'running healthy' ] \
    || ! docker inspect "$WORKER_CONTAINER" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env" \
    || [ "$(grep '^SUB2API_PROCESS_MODE=' "$inspect_env")" != 'SUB2API_PROCESS_MODE=worker' ]; then
    die "gateway release requires a healthy single-replica Worker ($WORKER_CONTAINER); start or repair it first with sub2api-worker-release.sh"
  fi
}

resolve_fixed_egress_compatibility_expectation() {
  local old_env_file old_count source_container

  if [ "$FIXED_EGRESS_COMPATIBILITY_MODE" != preserve ]; then
    FIXED_EGRESS_EXPECTED_PRESENT=true
    FIXED_EGRESS_EXPECTED_VALUE="$FIXED_EGRESS_COMPATIBILITY_MODE"
    return 0
  fi
  source_container="${FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER:-$OLD_CONTAINER}"
  case "$source_container" in
    "$OLD_CONTAINER"|"$NEW_CONTAINER") ;;
    *) die "fixed-egress preserve source must be the old or new release container" ;;
  esac
  if ! container_exists "$source_container"; then
    if [ -n "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" ]; then
      die "cannot preserve fixed-egress compatibility mode because source container $source_container is missing"
    fi
    die "cannot preserve fixed-egress compatibility mode because old container $OLD_CONTAINER is missing"
  fi
  new_temp_file
  old_env_file="$TEMP_FILE"
  docker inspect "$source_container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$old_env_file"
  old_count="$(awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
    index($0, expected_key "=") == 1 { count += 1 }
    END { print count + 0 }
  ' "$old_env_file")"
  case "$old_count" in
    0)
      FIXED_EGRESS_EXPECTED_PRESENT=false
      FIXED_EGRESS_EXPECTED_VALUE=""
      ;;
    1)
      FIXED_EGRESS_EXPECTED_PRESENT=true
      FIXED_EGRESS_EXPECTED_VALUE="$(awk -v expected_key=SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE '
        index($0, expected_key "=") == 1 {
          print substr($0, length(expected_key) + 2)
        }
      ' "$old_env_file")"
      case "$FIXED_EGRESS_EXPECTED_VALUE" in
        true|false) ;;
        *) die "source container has an invalid SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE value" ;;
      esac
      ;;
    *)
      die "old container has duplicate SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE entries; refusing preserve release"
      ;;
  esac
}

release_mounts_match() {
  container_matches_daypass_runtime "$1" "$2" || return 1
  runtime_mounts_match "$DATA_VOLUME" "$BACKGROUND_STATE_FILE" "${UNIFIED_PAYMENT_ENABLED:-false}" \
    "$IMAGE_UPSCALE_VAULT_REQUIRED" "$FEISHU_ENABLED" "$SHOP_DAYPASS_ENABLED" <"$2"
}

container_matches_local_compatibility_container() {
  local container="$1" inspect_env inspect_mounts
  new_temp_file
  inspect_env="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env"
  container_matches_fixed_egress_compatibility_env "$inspect_env" || return 1
  container_matches_process_mode_env "$inspect_env" || return 1
  container_matches_feishu_env "$inspect_env" || return 1
  container_matches_url_allowlist_env "$inspect_env" || return 1
  container_matches_release_overrides "$inspect_env" || return 1
  new_temp_file
  inspect_mounts="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Mounts}}{{if eq .Type "volume"}}{{printf "%s|%s|%s|%t\n" .Type .Name .Destination .RW}}{{else}}{{printf "%s|%s|%s|%t\n" .Type .Source .Destination .RW}}{{end}}{{end}}' >"$inspect_mounts"
  release_mounts_match "$container" "$inspect_mounts"
}

container_matches_batch_image_delivery_cos_env() {
  local inspect_env="$1" key expected_value actual_value configured_count

  # Delivery enablement is owned by config.yaml. An inherited environment
  # override would take precedence through Viper AutomaticEnv and can silently
  # disable a release whose mounted configuration enables delivery.
  ! grep -q '^BATCH_IMAGE_DELIVERY_ENABLED=' "$inspect_env" || return 1
  for key in "${BATCH_IMAGE_DELIVERY_COS_RAW_ENV_KEYS[@]}"; do
    ! grep -q "^${key}=" "$inspect_env" || return 1
  done
  if [ "$BATCH_IMAGE_DELIVERY_COS_OVERRIDE_CONFIGURED" = false ]; then
    configured_count="$(awk '
      /^BATCH_IMAGE_DELIVERY_COS_(ACCESS_KEY_VAULT_REF|SECRET_ACCESS_KEY_VAULT_REF|VAULT_AGENT_SOCKET)=/ { count += 1 }
      END { print count + 0 }
    ' "$inspect_env")"
    [ "$configured_count" -eq 0 ] && return 0
    # docker-compose supplies this complete empty profile by default. It is
    # equivalent to the absent disabled state, but partial/altered entries
    # must never become an implicit credential configuration.
    [ "$configured_count" -eq "${#BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}" ] || return 1
    for key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
      if ! actual_value="$(awk -v expected_key="$key" '
        index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
        END { if (count != 1) exit 1; print value }
      ' "$inspect_env")"; then
        return 1
      fi
      case "$key" in
        BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF|BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF)
          [ -z "$actual_value" ] || return 1
          ;;
        BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET)
          [ "$actual_value" = "$CONTAINER_IMAGE_UPSCALE_VAULT_PATH/public.sock" ] || return 1
          ;;
      esac
    done
    return 0
  fi
  for key in "${BATCH_IMAGE_DELIVERY_COS_ENV_KEYS[@]}"; do
    expected_value="${!key}"
    if ! actual_value="$(awk -v expected_key="$key" '
      index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
      END { if (count != 1) exit 1; print value }
    ' "$inspect_env")"; then
      return 1
    fi
    [ "$actual_value" = "$expected_value" ] || return 1
  done
}

# Notification configuration contains only the public enable switch. Secret
# webhook material is available through a separate read-only socket mount.
resolve_feishu_expectation() {
  local source_container inspect_env count
  case "$FEISHU_MODE" in true|false|preserve) ;; *) die "SUB2API_FEISHU_ENABLED must be true or false" ;; esac
  case "$OPS_FEISHU_ALERTS_MODE" in true|false|preserve) ;; *) die "SUB2API_OPS_FEISHU_ALERTS_ENABLED must be true or false" ;; esac
  if [ "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" = "$NEW_CONTAINER" ] && [ "$REMOVE_EXISTING_NEW_CONTAINER" = false ]; then
    # Rollback/recovery reuses the historical target container as-is; never
    # reject it because a forward release explicitly toggled Ops Feishu alerts.
    OPS_FEISHU_ALERTS_MODE=preserve
  fi
  if [ "$FEISHU_MODE" = preserve ] || [ "$OPS_FEISHU_ALERTS_MODE" = preserve ]; then
    source_container="${FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER:-$OLD_CONTAINER}"
    case "$source_container" in "$OLD_CONTAINER"|"$NEW_CONTAINER") ;; *) die "invalid Feishu preserve source" ;; esac
    if ! container_exists "$source_container"; then
      # Runtime recovery may intentionally retain only the validated running
      # target. Preserve that target's setting; never infer enabled from absence.
      [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] && [ -z "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" ] \
        || die "Feishu preserve source is missing"
      source_container="$NEW_CONTAINER"
      container_exists "$source_container" || die "Feishu recovery target is missing"
    fi
    new_temp_file
    inspect_env="$TEMP_FILE"
    docker inspect "$source_container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env"
  fi
  if [ "$FEISHU_MODE" = preserve ]; then
    count="$(awk '/^SUB2API_FEISHU_ENABLED=/ { n++ } END { print n+0 }' "$inspect_env")"
    case "$count" in
      0) FEISHU_ENABLED=false ;;
      1) FEISHU_ENABLED="$(sed -n 's/^SUB2API_FEISHU_ENABLED=//p' "$inspect_env")" ;;
      *) die "duplicate Feishu enable switch in existing runtime" ;;
    esac
  else
    FEISHU_ENABLED="$FEISHU_MODE"
  fi
  require_bool SUB2API_FEISHU_ENABLED "$FEISHU_ENABLED"
  if [ "$FEISHU_ENABLED" = true ]; then
    FEISHU_VAULT_MOUNT_ARGS=(--mount "type=volume,source=$FEISHU_VAULT_VOLUME,target=$CONTAINER_FEISHU_VAULT_PATH,readonly")
  fi
  case "$OPS_FEISHU_ALERTS_MODE" in true|false|preserve) ;; *) die "SUB2API_OPS_FEISHU_ALERTS_ENABLED must be true or false" ;; esac
  if [ "$OPS_FEISHU_ALERTS_MODE" = preserve ]; then
    local ops_feishu_count
    ops_feishu_count="$(awk '/^SUB2API_OPS_FEISHU_ALERTS_ENABLED=/ { n++ } END { print n+0 }' "$inspect_env" 2>/dev/null || echo 0)"
    case "$ops_feishu_count" in
      0) OPS_FEISHU_ALERTS_ENABLED=false ;;
      1) OPS_FEISHU_ALERTS_ENABLED="$(sed -n 's/^SUB2API_OPS_FEISHU_ALERTS_ENABLED=//p' "$inspect_env")" ;;
      *) die "duplicate Ops Feishu enable switch in existing runtime" ;;
    esac
  else
    OPS_FEISHU_ALERTS_ENABLED="$OPS_FEISHU_ALERTS_MODE"
  fi
  require_bool SUB2API_OPS_FEISHU_ALERTS_ENABLED "$OPS_FEISHU_ALERTS_ENABLED"
}

validate_daypass_runtime() {
  local sidecar_image
  require_bool SHOP_DAYPASS_ENABLED "$SHOP_DAYPASS_ENABLED"
  [[ "$SHOP_DAYPASS_PRODUCT_ID" =~ ^[0-9]+$ ]] || die "invalid day-pass SKU"
  [ "${SHOP_DAYPASS_BEARER+x}" != x ] || die "raw day-pass bearer is forbidden"
  [ "${DAYPASS_SHOP_BEARER+x}" != x ] || die "raw day-pass bearer is forbidden"
  if [ "$SHOP_DAYPASS_ENABLED" = true ]; then
    [[ "$SHOP_DAYPASS_PRODUCT_ID" =~ ^[1-9][0-9]*$ ]] || die "day-pass SKU is required"
    [ -x "$DAYPASS_VAULT_HELPER" ] && [ ! -L "$DAYPASS_VAULT_HELPER" ] || die "day-pass agent helper is missing"
    sidecar_image="$(docker inspect sub2api-daypass-vault --format '{{.Config.Image}}')" || die "day-pass agent is missing"
    bash "$DAYPASS_VAULT_HELPER" ready-auto "$sidecar_image" >/dev/null || die "day-pass agent is locked or invalid"
    DAYPASS_VAULT_MOUNT_ARGS=(--mount "type=volume,source=$DAYPASS_VAULT_VOLUME,target=$CONTAINER_DAYPASS_VAULT_PATH,readonly")
  fi
}

container_matches_daypass_runtime() {
  local container="$1" mounts_file="$2" enabled flags product count
  flags="$(docker inspect "$container" --format '{{json .Config.Env}}' | python3 -c '
import json, re, sys
try:
    environment = json.load(sys.stdin)
except (TypeError, ValueError):
    raise SystemExit(1)
if not isinstance(environment, list) or any(not isinstance(item, str) for item in environment):
    raise SystemExit(1)
for name in ("SHOP_DAYPASS_BEARER", "DAYPASS_SHOP_BEARER"):
    if any(item == name or item.startswith(name + "=") for item in environment):
        raise SystemExit(1)
def one(name, default):
    matches = [item[len(name)+1:] for item in environment if item.startswith(name+"=")]
    if name in environment or len(matches) > 1:
        raise SystemExit(1)
    return matches[0] if matches else default
enabled = one("SHOP_DAYPASS_ENABLED", "false")
product = one("SHOP_DAYPASS_PRODUCT_ID", "0")
if enabled not in ("true", "false") or not re.fullmatch(r"[0-9]+", product):
    raise SystemExit(1)
if enabled == "true" and not re.fullmatch(r"[1-9][0-9]*", product):
    raise SystemExit(1)
print(enabled + "|" + product)
')" || return 1
  IFS='|' read -r enabled product <<<"$flags"
  [ "$enabled" = "$SHOP_DAYPASS_ENABLED" ] || return 1
  count="$(awk -F '|' -v target="$CONTAINER_DAYPASS_VAULT_PATH" '$3==target {n++} END {print n+0}' "$mounts_file")"
  if [ "$enabled" = true ]; then
    [ "$product" = "$SHOP_DAYPASS_PRODUCT_ID" ] || return 1
    [ "$count" = 1 ] || return 1
    grep -qxF "volume|$DAYPASS_VAULT_VOLUME|$CONTAINER_DAYPASS_VAULT_PATH|false" "$mounts_file" || return 1
  else
    [ "$count" = 0 ] || return 1
  fi
}

container_matches_feishu_env() {
  local inspect_env="$1" count actual
  ! grep -q '^SUB2API_FEISHU_WEBHOOK_URL=' "$inspect_env" || return 1
  count="$(awk '/^SUB2API_FEISHU_ENABLED=/ { n++ } END { print n+0 }' "$inspect_env")"
  case "$count" in
    0) [ "$FEISHU_ENABLED" = false ] || return 1 ;;
    1)
      actual="$(sed -n 's/^SUB2API_FEISHU_ENABLED=//p' "$inspect_env")"
      [ "$actual" = "$FEISHU_ENABLED" ] || return 1
      ;;
    *) return 1 ;;
  esac
  count="$(awk '/^SUB2API_OPS_FEISHU_ALERTS_ENABLED=/ { n++ } END { print n+0 }' "$inspect_env")"
  case "$count" in
    0) [ "$OPS_FEISHU_ALERTS_ENABLED" = false ] ;;
    1)
      actual="$(sed -n 's/^SUB2API_OPS_FEISHU_ALERTS_ENABLED=//p' "$inspect_env")"
      [ "$actual" = "$OPS_FEISHU_ALERTS_ENABLED" ]
      ;;
    *) return 1 ;;
  esac
}

# Opt in by name, not by copying the host environment. Keep existing managed
# profiles (including credentials, dependency endpoints and fences) separate.
validate_release_overrides() {
  local names="${SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS:-}" key value seen=,
  if [ -n "$names" ]; then
    [[ "$names" =~ ^[A-Z][A-Z0-9_]*(,[A-Z][A-Z0-9_]*)*$ ]] || die "invalid release passthrough key list"
    IFS=, read -r -a PASSTHROUGH_ENV_KEYS <<<"$names"
    for key in "${PASSTHROUGH_ENV_KEYS[@]}"; do
      case "$key" in
        SUB2API_RELEASE_*|*PASS*|*PWD*|*SECRET*|*KEY*|*TOKEN*|*CREDENTIAL*|*BEARER*|*WEBHOOK*|*VAULT*|*SOCKET*|*AUTH*|*COOKIE*|*PRIVATE*|*DSN*|*SIGNATURE*|*HMAC*)
          die "forbidden release passthrough key" ;;
        SERVER_MAX_REQUEST_BODY_SIZE|GATEWAY_MAX_BODY_SIZE|GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES|SERVER_WORKER_HEALTH_ADDR|SERVER_WRAPPER_*|SERVER_RELEASE_*|BATCH_IMAGE_DELIVERY_*|BATCH_IMAGE_SHANGHAI_*|DIGITAL_HUMAN_COLAB_AGENT_*|DIGITAL_HUMAN_TOKYO_INGEST_*|LIBRARY_LOCAL_DIR)
          die "release passthrough cannot replace a managed setting" ;;
        FEATURE_*|APP_FEATURE_*|SUB2API_FEATURE_*|GATEWAY_*|SERVER_*|DIGITAL_HUMAN_*|VIDEO_STUDIO_*|CC_VIDEO_*|MEDIA_*|CANVAS_*|CLI_*|BATCH_IMAGE_*|BILLING_*|CONCURRENCY_*|RATE_LIMIT_*|PRICING_*|DASHBOARD_*|OPS_*|LOG_*|GEMINI_*|IDEMPOTENCY_*|USAGE_CLEANUP_*|LIBRARY_*) ;;
        *) die "unsupported release passthrough namespace" ;;
      esac
      [[ "$seen" != *",$key,"* ]] || die "duplicate release passthrough key"
      seen+="$key,"
      value="${!key-}"
      case "$value" in ''|*$'\r'*|*$'\n'*) die "missing or invalid release passthrough value for $key" ;; esac
    done
  fi
  for key in "${REQUEST_BODY_OVERRIDE_KEYS[@]}"; do
    if [ -n "${!key:-}" ]; then validate_body_limit "$key" "${!key}"; fi
  done
  if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = false ] && [ "$ROUTE_CONTRACT_WARN_ONLY" = false ]; then
    validate_pool_settings gateway
  fi
  # Validate managed Digital Human credentials before touching Docker/Caddy.
  # Never echo credential values in logs or errors.
  for key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
    if [ "${!key+x}" = x ] && [ -n "${!key}" ]; then
      value="${!key}"
      case "$value" in
        *$'\r'*|*$'\n'*) die "invalid digital human credential value for $key" ;;
      esac
    fi
  done
  local dh_revoke="${SUB2API_DIGITAL_HUMAN_REVOKE_KEYS:-}" dh_seen=, dh_allowed
  if [ -n "$dh_revoke" ]; then
    [[ "$dh_revoke" =~ ^[A-Z][A-Z0-9_]*(,[A-Z][A-Z0-9_]*)*$ ]] || die "invalid digital human revoke key list"
    IFS=, read -r -a DIGITAL_HUMAN_REVOKE_KEYS <<<"$dh_revoke"
    for key in "${DIGITAL_HUMAN_REVOKE_KEYS[@]}"; do
      dh_allowed=false
      for allowed_key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
        if [ "$key" = "$allowed_key" ]; then
          dh_allowed=true
          break
        fi
      done
      [ "$dh_allowed" = true ] || die "unsupported digital human revoke key: $key"
      [[ "$dh_seen" != *",$key,"* ]] || die "duplicate digital human revoke key: $key"
      dh_seen+="$key,"
      if [ "${!key+x}" = x ] && [ -n "${!key}" ]; then
        die "digital human credential $key cannot be both overridden and revoked"
      fi
    done
  fi
}

validate_body_limit() {
  local value="$2"
  [[ "$value" =~ ^(0|[1-9][0-9]{0,18})$ ]] || die "invalid byte limit for $1"
  # Compare equal-length decimal strings before arithmetic to avoid overflow.
  # shellcheck disable=SC2071
  if [ "${#value}" -eq 19 ] && [[ "$value" > 9223372036854775807 ]]; then
    die "invalid byte limit for $1"
  fi
}

# Pin the same expectations for creation and reuse. The historical fallback
# has its own profile; never impose a failed forward release's new settings.
resolve_release_overrides() {
  local key value inherited historical=false source="${FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER:-$OLD_CONTAINER}"
  case "$source" in
    "$OLD_CONTAINER"|"$NEW_CONTAINER") ;;
    *) die "fixed-egress preserve source must be the old or new release container" ;;
  esac
  if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] || [ "$ROUTE_CONTRACT_WARN_ONLY" = true ]; then
    historical=true
    source="$NEW_CONTAINER"
    PASSTHROUGH_ENV_KEYS=()
    DIGITAL_HUMAN_OVERRIDE=false
    DIGITAL_HUMAN_REVOKE_KEYS=()
  fi
  new_temp_file
  RELEASE_SOURCE_ENV_FILE="$TEMP_FILE"
  docker inspect "$source" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$RELEASE_SOURCE_ENV_FILE" \
    || die "cannot read release source environment"
  for key in "${POOL_OVERRIDE_KEYS[@]}"; do
    inherited="$(awk -v k="$key" 'index($0, k "=") == 1 { n++; v=substr($0,length(k)+2) }
      END { if (n>1) exit 1; print v }' "$RELEASE_SOURCE_ENV_FILE")" || die "duplicate source pool setting for $key"
    value="${!key:-$inherited}"
    if [ "$historical" = true ]; then value="$inherited"; fi
    printf -v "$key" '%s' "$value"
  done
  # Cross-check partial overrides against the values inherited from this slot.
  validate_pool_settings gateway
  for key in "${REQUEST_BODY_OVERRIDE_KEYS[@]}"; do
    inherited="$(awk -v k="$key" 'index($0, k "=") == 1 { n++; v=substr($0,length(k)+2) }
      END { if (n>1) exit 1; print v }' "$RELEASE_SOURCE_ENV_FILE")" || die "duplicate source byte limit for $key"
    value="${!key:-$inherited}"
    if [ "$historical" = true ]; then value="$inherited"; fi
    value="${value:-$REQUEST_BODY_MIN_BYTES}"
    validate_body_limit "$key" "$value"
    if [ "$value" -lt "$REQUEST_BODY_MIN_BYTES" ]; then value="$REQUEST_BODY_MIN_BYTES"; fi
    printf -v "$key" '%s' "$value"
  done
  # Compute one canonical expected state (present/absent + exact value) for ALL
  # managed Digital Human credential keys so runtime env generation and
  # candidate container reuse verification enforce the exact same full set
  # (covering overridden keys, inherited sibling keys, revoked keys, and
  # historical rollbacks). Never echo credential values in logs or errors.
  local dh_inherited_present dh_inherited_value dh_expected_present dh_expected_value
  for key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
    dh_inherited_present=false
    dh_inherited_value=""
    if grep -q "^${key}=" "$RELEASE_SOURCE_ENV_FILE"; then
      dh_inherited_value="$(awk -v k="$key" 'index($0, k "=") == 1 { n++; v=substr($0,length(k)+2) }
        END { if (n!=1) exit 1; print v }' "$RELEASE_SOURCE_ENV_FILE")" \
        || die "duplicate source digital human credential for $key"
      dh_inherited_present=true
    fi
    dh_expected_present="$dh_inherited_present"
    dh_expected_value="$dh_inherited_value"
    if [ "$historical" != true ]; then
      if [ "${#DIGITAL_HUMAN_REVOKE_KEYS[@]}" -gt 0 ] \
        && [[ ",$(IFS=,; printf '%s' "${DIGITAL_HUMAN_REVOKE_KEYS[*]}")," == *",$key,"* ]]; then
        dh_expected_present=false
        dh_expected_value=""
      elif [ "$DIGITAL_HUMAN_OVERRIDE" = true ] && [ -n "${!key:-}" ]; then
        dh_expected_present=true
        dh_expected_value="${!key}"
      fi
    fi
    printf -v "DIGITAL_HUMAN_EXPECTED_PRESENT_${key}" '%s' "$dh_expected_present"
    printf -v "DIGITAL_HUMAN_EXPECTED_VALUE_${key}" '%s' "$dh_expected_value"
  done
  local ingest_enabled="${DIGITAL_HUMAN_EXPECTED_VALUE_DIGITAL_HUMAN_TOKYO_INGEST_ENABLED:-false}"
  local ingest_url="${DIGITAL_HUMAN_EXPECTED_VALUE_DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL:-}"
  local ingest_secret="${DIGITAL_HUMAN_EXPECTED_VALUE_DIGITAL_HUMAN_TOKYO_INGEST_SECRET:-}"
  case "$ingest_enabled" in true|false|1|0) ;; *) die "invalid Tokyo ingest switch" ;; esac
  if [[ "$ingest_enabled" == true || "$ingest_enabled" == 1 ]]; then
    [[ "$ingest_url" =~ ^https://[a-zA-Z0-9.-]+(:[0-9]+)?/?$ ]] || die "invalid Tokyo ingest origin"
    [[ ${#ingest_secret} -ge 32 && "$ingest_secret" != *[[:space:]]* ]] || die "invalid Tokyo ingest credential"
  fi
}

make_runtime_env_file() {
  local output_file line key

  new_temp_file
  output_file="$TEMP_FILE"
  while IFS= read -r line || [ -n "$line" ]; do
    key="${line%%=*}"
    case "$key" in SUB2API_RELEASE_*) continue ;; esac
    if [[ ",${SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS:-}," == *",$key,"* ]]; then continue; fi
	case "$key" in
      DATABASE_MAX_OPEN_CONNS|DATABASE_MAX_IDLE_CONNS|DATABASE_CONN_MAX_LIFETIME_MINUTES|DATABASE_CONN_MAX_IDLE_TIME_MINUTES|REDIS_POOL_SIZE|REDIS_MIN_IDLE_CONNS)
        continue
        ;;
      SHOP_DAYPASS_ENABLED|SHOP_DAYPASS_PRODUCT_ID)
        continue
        ;;
      SHOP_DAYPASS_BEARER|DAYPASS_SHOP_BEARER)
        die "raw day-pass bearer is forbidden"
        ;;
      SUB2API_FEISHU_ENABLED|SUB2API_OPS_FEISHU_ALERTS_ENABLED)
        continue
        ;;
      SUB2API_FEISHU_WEBHOOK_URL)
        die "raw Feishu webhook environment is forbidden; use the bot credential agent"
        ;;
	  UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64)
		continue
		;;
	  IMAGE_UPSCALE_API_KEY|IMAGE_UPSCALE_ALIYUN_CREDENTIALS|IMAGE_UPSCALE_COLAB_TOKEN)
		die "raw image upscale bearer environment is forbidden; use the dedicated Vault agent"
		;;
	  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID|BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY)
		die "raw Batch Image COS credential environment is forbidden; use the dedicated Vault agent"
		;;
	  BATCH_IMAGE_DELIVERY_ENABLED)
		continue
		;;
	  IMAGE_UPSCALE_ALIYUN_ENABLED|IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET|IMAGE_UPSCALE_COLAB_ENABLED|IMAGE_UPSCALE_COLAB_BASE_URL|IMAGE_UPSCALE_COLAB_TOKEN_VAULT_REF|IMAGE_UPSCALE_COLAB_AGENT_SOCKET|IMAGE_UPSCALE_COLAB_REQUEST_TIMEOUT_SECONDS|IMAGE_UPSCALE_COLAB_MAX_CONCURRENT|IMAGE_UPSCALE_COLAB_MAX_QUEUE|IMAGE_UPSCALE_COLAB_COOLDOWN_SECONDS|IMAGE_UPSCALE_COLAB_PREFER_FOR_BATCH|IMAGE_UPSCALE_CENTRAL_DISPATCH_ENABLED|IMAGE_UPSCALE_CENTRAL_MAX_QUEUE|IMAGE_UPSCALE_COLAB_MIN_SAVING_SECONDS|IMAGE_UPSCALE_ENABLED|IMAGE_UPSCALE_BASE_URL|IMAGE_UPSCALE_API_KEY_VAULT_REF|IMAGE_UPSCALE_VAULT_AGENT_SOCKET|IMAGE_UPSCALE_REQUEST_TIMEOUT_SECONDS|IMAGE_UPSCALE_JOB_TIMEOUT_SECONDS|IMAGE_UPSCALE_POLL_INTERVAL_MS|IMAGE_UPSCALE_RETRY_MAX|IMAGE_UPSCALE_MAX_CONCURRENT|IMAGE_UPSCALE_MAX_QUEUE|IMAGE_UPSCALE_MAX_RESULT_BYTES)
		continue
		;;
	  BATCH_IMAGE_SHANGHAI_DELIVERY_URL|BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID|BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS)
		[ "$SHANGHAI_DELIVERY_OVERRIDE" = false ] || continue
		;;
	  BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED|BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID)
		[ "$SHANGHAI_VIDEO_FETCH_OVERRIDE" = false ] || continue
		;;
	  DISPATCH_HMAC_SECRET|DISPATCH_VIDEO_ACCOUNT_ID)
		[ "$DISPATCH_CONTROL_OVERRIDE" = false ] || continue
		;;
	  DIGITAL_HUMAN_COLAB_TOKEN|DIGITAL_HUMAN_MODAL_TOKEN|DIGITAL_HUMAN_RUNNINGHUB_API_KEY|DIGITAL_HUMAN_PPIO_API_KEY|DIGITAL_HUMAN_AI302_API_KEY|DIGITAL_HUMAN_VIDU_API_KEY|DIGITAL_HUMAN_HEYGEN_API_KEY|DIGITAL_HUMAN_TOKYO_INGEST_ENABLED|DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL|DIGITAL_HUMAN_TOKYO_INGEST_SECRET)
		# All managed Digital Human credentials are emitted below from the
		# single resolved expected-state table computed in resolve_release_overrides.
		continue
		;;
	  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF|BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF|BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET)
		continue
		;;
	  UNIFIED_PAYMENT_ENABLED|UNIFIED_PAYMENT_PAYMENT_METHODS|UNIFIED_PAYMENT_BASE_URL|UNIFIED_PAYMENT_ENVIRONMENT|UNIFIED_PAYMENT_ORGANIZATION_ID|UNIFIED_PAYMENT_PRODUCT_ID|UNIFIED_PAYMENT_APP_ID|UNIFIED_PAYMENT_REQUEST_KEY_ID|UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF|UNIFIED_PAYMENT_VAULT_AGENT_SOCKET|UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON|UNIFIED_PAYMENT_RETURN_URL|UNIFIED_PAYMENT_WEBHOOK_URL)
		[ "$UNIFIED_PAYMENT_OVERRIDE_CONFIGURED" = true ] && continue
		;;
	  SUB2API_TRAFFIC_STATE_FILE|SUB2API_BACKGROUND_STATE_FILE|SUB2API_INTERNAL_HEALTH_TOKEN_FILE)
		continue
		;;
	  SERVER_MAX_REQUEST_BODY_SIZE|GATEWAY_MAX_BODY_SIZE|GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES)
		continue
		;;
	  CODEX_TURN_STATE_PANEL_URL|CODEX_TURN_STATE_PANEL_TOKEN_FILE)
		continue
		;;
      SECURITY_URL_ALLOWLIST_ENABLED|SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP|SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS|SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS)
        [ "$URL_ALLOWLIST_OVERRIDE_CONFIGURED" = true ] && continue
        ;;
	  SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE)
		[ "$FIXED_EGRESS_COMPATIBILITY_MODE" = preserve ] || continue
		;;
      SUB2API_PROCESS_MODE|SUB2API_NO_SUPERVISOR)
        continue
        ;;
	  DATABASE_HOST|DATABASE_PORT|DATABASE_USER|DATABASE_PASSWORD|DATABASE_DBNAME|DATABASE_SSLMODE|REDIS_HOST|REDIS_PORT|REDIS_USERNAME|REDIS_PASSWORD|REDIS_DB|REDIS_ENABLE_TLS|PGSSLROOTCERT)
		[ "$DEPENDENCY_MODE" = external ] && continue
		;;
	esac
	printf '%s\n' "$line" >>"$output_file"
  done <"$RELEASE_SOURCE_ENV_FILE"
  printf 'SUB2API_NO_SUPERVISOR=1\n' >>"$output_file"
  if [ -n "$PROCESS_MODE_EXPECTED_ENV" ]; then
    printf '%s\n' "$PROCESS_MODE_EXPECTED_ENV" >>"$output_file"
  fi
  if [ "$DEPENDENCY_MODE" = external ]; then
	write_external_overrides "$output_file"
  fi
  for key in "${POOL_OVERRIDE_KEYS[@]}"; do
    if [ -n "${!key}" ]; then printf '%s=%s\n' "$key" "${!key}" >>"$output_file"; fi
  done
  for key in "${REQUEST_BODY_OVERRIDE_KEYS[@]}" ${PASSTHROUGH_ENV_KEYS[@]+"${PASSTHROUGH_ENV_KEYS[@]}"}; do
    printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
  done
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
	{
	  printf 'SUB2API_TRAFFIC_STATE_FILE=%s\n' "$CONTAINER_TRAFFIC_STATE_PATH"
	  printf 'SUB2API_BACKGROUND_STATE_FILE=%s\n' "$CONTAINER_BACKGROUND_STATE_PATH"
	  printf 'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=%s\n' "$CONTAINER_HEALTH_TOKEN_PATH"
	} >>"$output_file"
  fi
  if [ "$FIXED_EGRESS_COMPATIBILITY_MODE" != preserve ]; then
	printf 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=%s\n' "$FIXED_EGRESS_COMPATIBILITY_MODE" >>"$output_file"
  fi
	write_unified_payment_overrides "$output_file"
	write_image_upscale_overrides "$output_file"
	if [ "$SHANGHAI_DELIVERY_OVERRIDE" = true ]; then
	  for key in "${SHANGHAI_DELIVERY_ENV_KEYS[@]}"; do
		printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
	  done
	fi
	if [ "$SHANGHAI_VIDEO_FETCH_OVERRIDE" = true ]; then
	  for key in "${SHANGHAI_VIDEO_FETCH_ENV_KEYS[@]}"; do
		printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
	  done
	fi
	if [ "$DISPATCH_CONTROL_OVERRIDE" = true ]; then
	  for key in "${DISPATCH_CONTROL_ENV_KEYS[@]}"; do
		if [ -n "${!key:-}" ]; then
		  printf '%s=%s\n' "$key" "${!key}" >>"$output_file"
		fi
	  done
	fi
	local dh_present_var dh_value_var
	for key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
	  dh_present_var="DIGITAL_HUMAN_EXPECTED_PRESENT_${key}"
	  dh_value_var="DIGITAL_HUMAN_EXPECTED_VALUE_${key}"
	  if [ "${!dh_present_var:-false}" = true ]; then
	    printf '%s=%s\n' "$key" "${!dh_value_var-}" >>"$output_file"
	  fi
	done
	write_batch_image_delivery_cos_overrides "$output_file"
  write_url_allowlist_overrides "$output_file"
  printf 'SUB2API_FEISHU_ENABLED=%s\nSUB2API_OPS_FEISHU_ALERTS_ENABLED=%s\n' "$FEISHU_ENABLED" "$OPS_FEISHU_ALERTS_ENABLED" >>"$output_file"
  printf 'SHOP_DAYPASS_ENABLED=%s\nSHOP_DAYPASS_PRODUCT_ID=%s\n' "$SHOP_DAYPASS_ENABLED" "$SHOP_DAYPASS_PRODUCT_ID" >>"$output_file"
  RUNTIME_ENV_FILE="$output_file"
}

container_matches_release_overrides() {
  local inspect_env="$1" key actual_value
  local -a keys=()
  if grep -q '^SUB2API_RELEASE_' "$inspect_env"; then return 1; fi
  if [ "$REQUEST_BODY_CONTRACT_ENFORCED" = true ]; then keys+=("${REQUEST_BODY_OVERRIDE_KEYS[@]}"); fi
  for key in "${POOL_OVERRIDE_KEYS[@]}"; do
    if [ -n "${!key}" ]; then
      keys+=("$key")
    elif grep -q "^${key}=" "$inspect_env"; then
      return 1
    fi
  done
  for key in ${keys[@]+"${keys[@]}"} ${PASSTHROUGH_ENV_KEYS[@]+"${PASSTHROUGH_ENV_KEYS[@]}"}; do
    actual_value="$(awk -v k="$key" 'index($0,k "=") == 1 { n++; v=substr($0,length(k)+2) }
      END { if (n!=1) exit 1; print v }' "$inspect_env")" || return 1
    [ "$actual_value" = "${!key}" ] || return 1
  done
  # Compare the full resolved set of managed Digital Human credentials silently
  # (never echo values): verifies presence, absence, uniqueness, and exact match
  # for overridden, inherited sibling, and revoked keys alike.
  local dh_present_var dh_value_var
  for key in "${DIGITAL_HUMAN_ENV_KEYS[@]}"; do
    dh_present_var="DIGITAL_HUMAN_EXPECTED_PRESENT_${key}"
    dh_value_var="DIGITAL_HUMAN_EXPECTED_VALUE_${key}"
    if [ "${!dh_present_var:-false}" = true ]; then
      actual_value="$(awk -v k="$key" 'index($0,k "=") == 1 { n++; v=substr($0,length(k)+2) }
        END { if (n!=1) exit 1; print v }' "$inspect_env")" || return 1
      [ "$actual_value" = "${!dh_value_var-}" ] || return 1
    else
      if grep -q "^${key}=" "$inspect_env"; then
        return 1
      fi
    fi
  done
}

container_matches_external_runtime() {
  local container="$1"
  local expected_restart="$2"
  local expected_running="$3"
  local actual expected_value actual_value key
  local inspect_env inspect_networks inspect_mounts network_count

  [ "$(docker inspect "$container" --format '{{.Config.Image}}')" = "$NEW_IMAGE" ] || return 1
  [ "$(docker inspect "$container" --format '{{.HostConfig.RestartPolicy.Name}}')" = "$expected_restart" ] || return 1
  actual="$(docker inspect "$container" --format '{{.State.Running}}')"
  [ "$actual" = "$expected_running" ] || return 1

  new_temp_file
  inspect_networks="$TEMP_FILE"
  docker inspect "$container" --format '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' >"$inspect_networks"
  network_count="$(awk 'NF { count += 1 } END { print count + 0 }' "$inspect_networks")"
  [ "$network_count" -eq 1 ] || return 1
  grep -qxF "$NETWORK" "$inspect_networks" || return 1

  new_temp_file
  inspect_mounts="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Mounts}}{{if eq .Type "volume"}}{{printf "%s|%s|%s|%t\n" .Type .Name .Destination .RW}}{{else}}{{printf "%s|%s|%s|%t\n" .Type .Source .Destination .RW}}{{end}}{{end}}' >"$inspect_mounts"
  release_mounts_match "$container" "$inspect_mounts" || return 1

  new_temp_file
  inspect_env="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env"
  container_matches_unified_payment_env "$inspect_env" || return 1
  container_matches_image_upscale_env "$inspect_env" || return 1
  container_matches_shanghai_delivery_env "$inspect_env" || return 1
  container_matches_batch_image_delivery_cos_env "$inspect_env" || return 1
  container_matches_feishu_env "$inspect_env" || return 1
  container_matches_fixed_egress_compatibility_env "$inspect_env" || return 1
  container_matches_process_mode_env "$inspect_env" || return 1
  container_matches_url_allowlist_env "$inspect_env" || return 1
  container_matches_release_overrides "$inspect_env" || return 1
  for key in "${EXTERNAL_OVERRIDE_KEYS[@]}"; do
    if [ "$key" = PGSSLROOTCERT ]; then
      expected_value="$CONTAINER_PG_CA_PATH"
    else
      expected_value="$(external_value "$key")"
    fi
    if ! actual_value="$(awk -v expected_key="$key" '
      index($0, expected_key "=") == 1 {
        count += 1
        value = substr($0, length(expected_key) + 2)
      }
      END {
        if (count != 1) exit 1
        print value
      }' "$inspect_env")"; then
      return 1
    fi
    [ "$actual_value" = "$expected_value" ] || return 1
  done
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
  for key in "${RUNTIME_OVERRIDE_KEYS[@]}"; do
	case "$key" in
	  SUB2API_TRAFFIC_STATE_FILE) expected_value="$CONTAINER_TRAFFIC_STATE_PATH" ;;
	  SUB2API_BACKGROUND_STATE_FILE) expected_value="$CONTAINER_BACKGROUND_STATE_PATH" ;;
	  SUB2API_INTERNAL_HEALTH_TOKEN_FILE) expected_value="$CONTAINER_HEALTH_TOKEN_PATH" ;;
	esac
	if ! actual_value="$(awk -v expected_key="$key" '
	  index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
	  END { if (count != 1) exit 1; print value }
	' "$inspect_env")"; then
	  return 1
	fi
	[ "$actual_value" = "$expected_value" ] || return 1
  done
  fi
}

container_matches_local_runtime() {
  local container="$1" expected_running="$2"
  local inspect_env inspect_mounts inspect_networks key expected_value actual_value
  local network_count

  [ "$(docker inspect "$container" --format '{{.Config.Image}}')" = "$NEW_IMAGE" ] || return 1
  [ "$(docker inspect "$container" --format '{{.State.Running}}')" = "$expected_running" ] || return 1

  new_temp_file
  inspect_networks="$TEMP_FILE"
  docker inspect "$container" --format '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' >"$inspect_networks"
  network_count="$(awk 'NF { count += 1 } END { print count + 0 }' "$inspect_networks")"
  [ "$network_count" -eq 1 ] || return 1
  grep -qxF "$NETWORK" "$inspect_networks" || return 1

  new_temp_file
  inspect_mounts="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Mounts}}{{if eq .Type "volume"}}{{printf "%s|%s|%s|%t\n" .Type .Name .Destination .RW}}{{else}}{{printf "%s|%s|%s|%t\n" .Type .Source .Destination .RW}}{{end}}{{end}}' >"$inspect_mounts"
  release_mounts_match "$container" "$inspect_mounts" || return 1

  new_temp_file
  inspect_env="$TEMP_FILE"
  docker inspect "$container" --format '{{range .Config.Env}}{{println .}}{{end}}' >"$inspect_env"
  container_matches_unified_payment_env "$inspect_env" || return 1
  container_matches_image_upscale_env "$inspect_env" || return 1
	container_matches_shanghai_delivery_env "$inspect_env" || return 1
  container_matches_batch_image_delivery_cos_env "$inspect_env" || return 1
  container_matches_feishu_env "$inspect_env" || return 1
  container_matches_fixed_egress_compatibility_env "$inspect_env" || return 1
  container_matches_process_mode_env "$inspect_env" || return 1
  container_matches_url_allowlist_env "$inspect_env" || return 1
  container_matches_release_overrides "$inspect_env" || return 1
  for key in "${RUNTIME_OVERRIDE_KEYS[@]}"; do
	case "$key" in
	  SUB2API_TRAFFIC_STATE_FILE) expected_value="$CONTAINER_TRAFFIC_STATE_PATH" ;;
	  SUB2API_BACKGROUND_STATE_FILE) expected_value="$CONTAINER_BACKGROUND_STATE_PATH" ;;
	  SUB2API_INTERNAL_HEALTH_TOKEN_FILE) expected_value="$CONTAINER_HEALTH_TOKEN_PATH" ;;
	esac
	actual_value="$(awk -v expected_key="$key" '
	  index($0, expected_key "=") == 1 { count += 1; value = substr($0, length(expected_key) + 2) }
	  END { if (count != 1) exit 1; print value }
	' "$inspect_env")" || return 1
	[ "$actual_value" = "$expected_value" ] || return 1
  done
}

create_external_target() {
  local restart_policy="$1"
  local env_file
  make_runtime_env_file
  env_file="$RUNTIME_ENV_FILE"
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
	docker create \
      --name "$NEW_CONTAINER" \
      --network "$NETWORK" \
      --env-file "$env_file" \
      --mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
      "${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
      "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
      --mount "type=bind,source=$EXTERNAL_CA_FILE,target=$CONTAINER_PG_CA_PATH,readonly" \
	  --mount "type=bind,source=$EXTERNAL_CA_FILE,target=$CONTAINER_REDIS_CA_PATH,readonly" \
	  --mount "type=bind,source=$TRAFFIC_STATE_FILE,target=$CONTAINER_TRAFFIC_STATE_PATH,readonly" \
	  --mount "type=bind,source=$BACKGROUND_STATE_FILE,target=$CONTAINER_BACKGROUND_STATE_PATH,readonly" \
	  --mount "type=bind,source=$HEALTH_TOKEN_FILE,target=$CONTAINER_HEALTH_TOKEN_PATH,readonly" \
      --restart "$restart_policy" \
      "$NEW_IMAGE" >/dev/null
  else
	docker create \
    --name "$NEW_CONTAINER" \
    --network "$NETWORK" \
    --env-file "$env_file" \
    --mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
    "${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
    "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
    --mount "type=bind,source=$EXTERNAL_CA_FILE,target=$CONTAINER_PG_CA_PATH,readonly" \
	--mount "type=bind,source=$EXTERNAL_CA_FILE,target=$CONTAINER_REDIS_CA_PATH,readonly" \
    --restart "$restart_policy" \
    "$NEW_IMAGE" >/dev/null
  fi
}

create_local_target() {
  local env_file
  make_runtime_env_file
  env_file="$RUNTIME_ENV_FILE"
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
	docker run -d \
      --name "$NEW_CONTAINER" \
      --network "$NETWORK" \
      --env-file "$env_file" \
	  --mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
	  "${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
      "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
	  --mount "type=bind,source=$TRAFFIC_STATE_FILE,target=$CONTAINER_TRAFFIC_STATE_PATH,readonly" \
	  --mount "type=bind,source=$BACKGROUND_STATE_FILE,target=$CONTAINER_BACKGROUND_STATE_PATH,readonly" \
	  --mount "type=bind,source=$HEALTH_TOKEN_FILE,target=$CONTAINER_HEALTH_TOKEN_PATH,readonly" \
      --restart unless-stopped \
      "$NEW_IMAGE" >/dev/null
  else
	docker run -d \
    --name "$NEW_CONTAINER" \
    --network "$NETWORK" \
    --env-file "$env_file" \
	--mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
	"${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
    "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
    --restart unless-stopped \
    "$NEW_IMAGE" >/dev/null
  fi
}

caddy_config_contains() {
  local path="$1" text="$2"
  docker exec -e CADDY_CHECK_PATH="$path" -e CADDY_CHECK_TEXT="$text" \
    "$CADDY_CONTAINER" sh -c 'grep -qF "$CADDY_CHECK_TEXT" "$CADDY_CHECK_PATH"'
}

verify_image_route_contract_file() {
  local config_path="$1"
  assert_image_route_verifier \
    || {
      log "ERROR: image route contract verifier is missing or unsafe: $IMAGE_ROUTE_CONTRACT_VERIFIER" >&2
      return 1
    }
  docker exec "$CADDY_CONTAINER" caddy adapt \
    --config "$config_path" --adapter caddyfile \
    | "$IMAGE_ROUTE_CONTRACT_VERIFIER" --host "$IMAGE_ROUTE_API_HOST" >/dev/null \
    || {
      log "ERROR: Caddy image route contract failed for $config_path" >&2
      return 1
    }
}

verify_image_route_contract_active() {
  assert_image_route_verifier \
    || {
      log "ERROR: image route contract verifier is missing or unsafe: $IMAGE_ROUTE_CONTRACT_VERIFIER" >&2
      return 1
    }
  docker exec "$CADDY_CONTAINER" sh -c \
    'wget -Y off -qO- http://127.0.0.1:2019/config/ 2>/dev/null || curl --noproxy "*" -fsS http://127.0.0.1:2019/config/' \
    | "$IMAGE_ROUTE_CONTRACT_VERIFIER" --host "$IMAGE_ROUTE_API_HOST" >/dev/null \
    || {
      log "ERROR: active Caddy image route contract failed" >&2
      return 1
    }
}

assert_image_route_verifier() {
  [ -f "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ ! -L "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ -x "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    || return 1
  # The release helper is root-only in production. Keep the exact metadata
  # check here so a symlink or writable verifier cannot become a release gate;
  # non-root unit tests stop at the root check before reaching this branch.
  [ "$(id -u)" -eq 0 ] || return 1
  [ "$(stat -c '%u:%g:%a' "$IMAGE_ROUTE_CONTRACT_VERIFIER")" = '0:0:750' ]
}

warn_image_route_contract_file() {
  local config_path="$1"
  if ! verify_image_route_contract_file "$config_path"; then
    log "WARNING: image route contract could not be verified for ${config_path}; continuing rollback/recovery" >&2
  fi
}

warn_image_route_contract_active() {
  if ! verify_image_route_contract_active; then
    log "WARNING: active Caddy image route contract could not be verified; continuing rollback/recovery" >&2
  fi
}

route_contract_check_file() {
  local config_path="$1"
  if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] || [ "$ROUTE_CONTRACT_WARN_ONLY" = true ]; then
    # Runtime fallback is a recovery action. Preserve the hard upstream and
    # Caddy-view checks, but do not let a newly introduced route gate prevent
    # traffic from returning to the known working generation.
    warn_image_route_contract_file "$config_path"
  else
    verify_image_route_contract_file "$config_path"
  fi
}

route_contract_check_active() {
  if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] || [ "$ROUTE_CONTRACT_WARN_ONLY" = true ]; then
    warn_image_route_contract_active
  else
    verify_image_route_contract_active
  fi
}

caddy_active_config_contains() {
  local text="$1"
  docker exec -e CADDY_CHECK_TEXT="$text" "$CADDY_CONTAINER" sh -c \
    '(wget -Y off -qO- http://127.0.0.1:2019/config/ 2>/dev/null || curl --noproxy "*" -fsS http://127.0.0.1:2019/config/) | grep -qF "$CADDY_CHECK_TEXT"'
}

write_file_preserving_inode() {
  python3 - "$1" "$2" <<'PY'
import os
import sys

source_path, destination_path = sys.argv[1:]
with open(source_path, "rb") as source:
    intended = source.read()
with open(destination_path, "rb") as destination:
    original = destination.read()

def write_all(payload: bytes) -> None:
    descriptor = os.open(destination_path, os.O_WRONLY | os.O_TRUNC | os.O_CLOEXEC)
    try:
        view = memoryview(payload)
        written = 0
        while written < len(view):
            written += os.write(descriptor, view[written:])
        os.fsync(descriptor)
    finally:
        os.close(descriptor)

try:
    write_all(intended)
except BaseException:
    write_all(original)
    raise
PY
}

sync_caddy_startup_file() {
  local container_pid target_path
  container_pid="$(docker inspect "$CADDY_CONTAINER" --format '{{.State.Pid}}')" || return 1
  case "$container_pid" in
    ''|*[!0-9]*)
      log "ERROR: could not resolve $CADDY_CONTAINER host PID" >&2
      return 1
      ;;
  esac
  if [ "$container_pid" -le 1 ]; then
    log "ERROR: $CADDY_CONTAINER host PID is invalid" >&2
    return 1
  fi
  case "$CADDY_CONFIG_PATH" in
    /*) ;;
    *)
      log "ERROR: Caddy startup config path must be absolute" >&2
      return 1
      ;;
  esac
  if [ -n "$CADDY_STARTUP_HOST_PATH" ]; then
    case "$CADDY_STARTUP_HOST_PATH" in
      /*) ;;
      *)
        log "ERROR: Caddy startup host path override must be absolute" >&2
        return 1
        ;;
    esac
    target_path="$CADDY_STARTUP_HOST_PATH"
  else
    target_path="/proc/$container_pid/root$CADDY_CONFIG_PATH"
  fi
  if [ ! -f "$target_path" ] || [ -L "$target_path" ]; then
    log "ERROR: Caddy startup config is missing through container mount namespace" >&2
    return 1
  fi

  caddy_namespace_remount "$container_pid" rw || {
      log "ERROR: could not temporarily unlock Caddy startup config bind" >&2
      return 1
    }
  CADDY_RW_PID="$container_pid"
  if ! python3 - "$CADDYFILE" "$target_path" <<'PY'
import os
import sys

source_path, target_path = sys.argv[1:]
with open(source_path, "rb") as source:
    intended = source.read()
with open(target_path, "rb") as target:
    original = target.read()

def write_all(payload: bytes) -> None:
    descriptor = os.open(target_path, os.O_WRONLY | os.O_TRUNC | os.O_CLOEXEC)
    try:
        view = memoryview(payload)
        written = 0
        while written < len(view):
            written += os.write(descriptor, view[written:])
        os.fsync(descriptor)
    finally:
        os.close(descriptor)

try:
    write_all(intended)
except Exception:
    write_all(original)
    raise
PY
  then
    caddy_namespace_remount "$container_pid" ro >/dev/null 2>&1 || true
    log "ERROR: could not synchronize Caddy startup config" >&2
    return 1
  fi
  caddy_namespace_remount "$container_pid" ro || {
      log "ERROR: could not restore read-only Caddy startup config bind" >&2
      return 1
    }
  CADDY_RW_PID=""
}

file_sha() {
  sha256sum "$1" | awk '{print $1}'
}

caddy_switch_state_value() {
  local key="$1"
  awk -F= -v key="$key" '
    $1 == key { count += 1; value = substr($0, length(key) + 2) }
    END {
      if (count != 1 || value == "") exit 1
      print value
    }
  ' "$CADDY_SWITCH_TRANSACTION_PATH"
}

caddy_switch_optional_state_value() {
  local key="$1"
  awk -F= -v key="$key" '
    $1 == key { count += 1; value = substr($0, length(key) + 2) }
    END {
      if (count > 1) exit 1
      if (count == 1) print value
    }
  ' "$CADDY_SWITCH_TRANSACTION_PATH"
}

load_caddy_switch_transaction() {
  local metadata expected_uid
  [ -f "$CADDY_SWITCH_TRANSACTION_PATH" ] && [ ! -L "$CADDY_SWITCH_TRANSACTION_PATH" ] \
    || {
      log "ERROR: invalid Caddy switch transaction file" >&2
      return 1
    }
  expected_uid="$(id -u)" || return 1
  metadata="$(stat -c '%u:%a' "$CADDY_SWITCH_TRANSACTION_PATH")" || return 1
  [ "$metadata" = "$expected_uid:600" ] \
    || {
      log "ERROR: unsafe Caddy switch transaction metadata: $metadata" >&2
      return 1
    }

  switch_caddyfile="$(caddy_switch_state_value CADDYFILE)" || return 1
  switch_backup="$(caddy_switch_state_value BACKUP_PATH)" || return 1
  switch_candidate="$(caddy_switch_state_value CANDIDATE_PATH)" || return 1
  switch_before_sha="$(caddy_switch_state_value BEFORE_SHA)" || return 1
  switch_after_sha="$(caddy_switch_state_value AFTER_SHA)" || return 1
  switch_upstream_from="$(caddy_switch_state_value UPSTREAM_FROM)" || return 1
  switch_upstream_to="$(caddy_switch_state_value UPSTREAM_TO)" || return 1
  # Transactions written before the coordinator-owned exposure protocol do
  # not have these fields. They retain the historical helper-owned recovery
  # behavior so an upgrade cannot strand a pre-existing safe transaction.
  switch_recovery_owner="$(caddy_switch_optional_state_value RECOVERY_OWNER)" || return 1
  switch_live_reload_attempted="$(caddy_switch_optional_state_value LIVE_RELOAD_ATTEMPTED)" || return 1
  [ -n "$switch_recovery_owner" ] || switch_recovery_owner=helper
  [ -n "$switch_live_reload_attempted" ] || switch_live_reload_attempted=false

  [ "$switch_caddyfile" = "$CADDYFILE" ] || return 1
  case "$switch_backup" in
    "$CADDYFILE".bak-blue-green-*) ;;
    *) return 1 ;;
  esac
  case "$switch_candidate" in
    "$CADDYFILE".after-blue-green-*) ;;
    *) return 1 ;;
  esac
  case "$switch_upstream_from:$switch_upstream_to" in
    *$'\n'*|*$'\r'*|*'|'*) return 1 ;;
  esac
  [[ "$switch_upstream_from" =~ ^[A-Za-z0-9_.-]+:[0-9]+$ \
    && "$switch_upstream_to" =~ ^[A-Za-z0-9_.-]+:[0-9]+$ ]] || return 1
  [[ "$switch_before_sha" =~ ^[0-9a-f]{64}$ \
    && "$switch_after_sha" =~ ^[0-9a-f]{64}$ ]] || return 1
  case "$switch_recovery_owner" in
    helper|server-wrapper) ;;
    *) return 1 ;;
  esac
  case "$switch_live_reload_attempted" in
    true|false) ;;
    *) return 1 ;;
  esac
  [ -f "$switch_backup" ] && [ ! -L "$switch_backup" ] \
    && [ -f "$switch_candidate" ] && [ ! -L "$switch_candidate" ] || return 1
  [ "$(file_sha "$switch_backup")" = "$switch_before_sha" \
    ] && [ "$(file_sha "$switch_candidate")" = "$switch_after_sha" ] || return 1
}

persist_caddy_switch_transaction() {
  local transaction_caddyfile="$1"
  local transaction_backup="$2"
  local transaction_candidate="$3"
  local transaction_before_sha="$4"
  local transaction_after_sha="$5"
  local transaction_upstream_from="$6"
  local transaction_upstream_to="$7"
  local transaction_recovery_owner="$8"
  local transaction_live_reload_attempted="$9"
  local temporary

  temporary="$(mktemp "${CADDY_SWITCH_TRANSACTION_PATH}.XXXXXX")" || return 1
  {
    printf 'CADDYFILE=%s\n' "$transaction_caddyfile"
    printf 'BACKUP_PATH=%s\n' "$transaction_backup"
    printf 'CANDIDATE_PATH=%s\n' "$transaction_candidate"
    printf 'BEFORE_SHA=%s\n' "$transaction_before_sha"
    printf 'AFTER_SHA=%s\n' "$transaction_after_sha"
    printf 'UPSTREAM_FROM=%s\n' "$transaction_upstream_from"
    printf 'UPSTREAM_TO=%s\n' "$transaction_upstream_to"
    printf 'RECOVERY_OWNER=%s\n' "$transaction_recovery_owner"
    printf 'LIVE_RELOAD_ATTEMPTED=%s\n' "$transaction_live_reload_attempted"
  } >"$temporary"
  chmod 0600 "$temporary" || {
    rm -f -- "$temporary"
    return 1
  }
  mv -f -- "$temporary" "$CADDY_SWITCH_TRANSACTION_PATH" || {
    rm -f -- "$temporary"
    return 1
  }
}

publish_caddy_switch_transaction() {
  local before_sha after_sha recovery_owner
  [ ! -e "$CADDY_SWITCH_TRANSACTION_PATH" ] && [ ! -L "$CADDY_SWITCH_TRANSACTION_PATH" ] \
    || return 1
  before_sha="$(file_sha "$caddy_backup")" || return 1
  after_sha="$(file_sha "$caddy_candidate")" || return 1
  recovery_owner=helper
  if [ "$SERVER_WRAPPER_OWNS_CADDY_RECOVERY" = true ]; then
    recovery_owner=server-wrapper
  fi
  persist_caddy_switch_transaction \
    "$CADDYFILE" "$caddy_backup" "$caddy_candidate" \
    "$before_sha" "$after_sha" "$CADDY_UPSTREAM_FROM" "$CADDY_UPSTREAM_TO" \
    "$recovery_owner" false || return 1
  CADDY_SWITCH_OWNED=true
  load_caddy_switch_transaction
}

mark_caddy_switch_live_reload_attempted() {
  load_caddy_switch_transaction || return 1
  [ "$switch_live_reload_attempted" = false ] || return 1
  persist_caddy_switch_transaction \
    "$switch_caddyfile" "$switch_backup" "$switch_candidate" \
    "$switch_before_sha" "$switch_after_sha" "$switch_upstream_from" "$switch_upstream_to" \
    "$switch_recovery_owner" true || return 1
  load_caddy_switch_transaction
}

caddy_switch_requires_server_wrapper_recovery() {
  load_caddy_switch_transaction || return 1
  [ "$switch_recovery_owner" = server-wrapper ] \
    && [ "$switch_live_reload_attempted" = true ]
}

commit_caddy_switch_transaction() {
  load_caddy_switch_transaction || return 1
  rm -f -- "$CADDY_SWITCH_TRANSACTION_PATH" || return 1
  CADDY_SWITCH_OWNED=false
  rm -f -- "$switch_candidate"
}

restore_caddy_switch() {
  local rollback_config
  load_caddy_switch_transaction || return 1
  write_file_preserving_inode "$switch_backup" "$CADDYFILE" || return 1
  sync_caddy_startup_file || return 1
  rollback_config="/tmp/sub2api-release-rollback-$NEW_CONTAINER.Caddyfile"
  docker cp "$CADDYFILE" "$CADDY_CONTAINER:$rollback_config" || return 1
  docker exec "$CADDY_CONTAINER" caddy validate --config "$rollback_config" --adapter caddyfile \
    || return 1
  # The backup is the configuration being restored. A route-contract mismatch
  # must remain visible, but it cannot prevent Caddy from returning to the last
  # known serving upstream or leave the transaction half-recovered.
  warn_image_route_contract_file "$rollback_config"
  docker exec "$CADDY_CONTAINER" caddy reload --force --config "$rollback_config" --adapter caddyfile \
    || return 1
  [ "$(file_sha "$CADDYFILE")" = "$switch_before_sha" ] || return 1
  caddy_config_contains "$CADDY_CONFIG_PATH" "$switch_upstream_from" || return 1
  caddy_active_config_contains "$switch_upstream_from" || return 1
  warn_image_route_contract_file "$CADDY_CONFIG_PATH"
  warn_image_route_contract_active
  if caddy_config_contains "$CADDY_CONFIG_PATH" "$switch_upstream_to" \
    || caddy_active_config_contains "$switch_upstream_to"; then
    return 1
  fi
  rm -f -- "$CADDY_SWITCH_TRANSACTION_PATH" || return 1
  CADDY_SWITCH_OWNED=false
  rm -f -- "$switch_candidate"
  return 0
}

[ "$CADDY_SWITCH_RECOVERY_ACTION" = restore-after-refund-gate ] \
  || [ -n "$NEW_IMAGE" ] \
  || die "set NEW_IMAGE, for example NEW_IMAGE=weishaw/sub2api:0.1.138"
case "$DEPENDENCY_MODE" in
  local|external) ;;
  *) die "SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE must be local or external" ;;
esac
require_bool PRECREATE_ONLY "$PRECREATE_ONLY"
require_bool SUB2API_ROUTER_PREPARE_ONLY "$ROUTER_PREPARE_ONLY"
require_bool REMOVE_EXISTING_NEW_CONTAINER "$REMOVE_EXISTING_NEW_CONTAINER"
require_bool ALLOW_ISOLATED_OLD_CONTAINER "$ALLOW_ISOLATED_OLD_CONTAINER"
require_bool SUB2API_RELEASE_ROUTE_CONTRACT_WARN_ONLY "$ROUTE_CONTRACT_WARN_ONLY"
payment_contract="$(dirname -- "${BASH_SOURCE[0]}")/sub2api-unified-payment-contract.sh"
[ -f "$payment_contract" ] && [ -r "$payment_contract" ] && [ ! -L "$payment_contract" ] \
  || die "unified payment contract helper is missing or unsafe"
# shellcheck source=sub2api-unified-payment-contract.sh
. "$payment_contract"
validate_unified_payment_readiness_settings
if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] || [ "$ROUTE_CONTRACT_WARN_ONLY" = true ]; then
  SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=warn
fi
require_bool RUN_BACKUP "$RUN_BACKUP"
require_bool PULL_IMAGE "$PULL_IMAGE"
require_bool SUB2API_DUAL_NODE_RUNTIME_ENABLED "$DUAL_NODE_RUNTIME_ENABLED"
require_bool SUB2API_RELEASE_REAL_REQUEST_PROBE_ENABLED "$REAL_REQUEST_PROBE_ENABLED"
require_bool SUB2API_RELEASE_REQUEST_BODY_CONTRACT_ENFORCED "$REQUEST_BODY_CONTRACT_ENFORCED"
require_bool VALIDATE_EXTERNAL_RUNTIME_ONLY "$VALIDATE_EXTERNAL_RUNTIME_ONLY"
require_bool SUB2API_SERVER_WRAPPER_OWNS_CADDY_RECOVERY "$SERVER_WRAPPER_OWNS_CADDY_RECOVERY"
require_bool SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER "$REQUIRE_HEALTHY_WORKER_FOR_GATEWAY"
require_docker_name SUB2API_WORKER_CONTAINER "$WORKER_CONTAINER"
case "$PROCESS_MODE_OVERRIDE" in
  preserve|all|gateway) ;;
  *) die "SUB2API_RELEASE_PROCESS_MODE must be preserve, all, or gateway; worker cannot serve a traffic slot" ;;
esac
case "$PROCESS_MODE_PRESERVE_SOURCE_CONTAINER" in
  ''|"$OLD_CONTAINER"|"$NEW_CONTAINER") ;;
  *) die "process-mode preserve source must be the old or new release container" ;;
esac
case "$CADDY_SWITCH_RECOVERY_ACTION" in
  normal|restore-after-refund-gate) ;;
  *) die "SUB2API_CADDY_SWITCH_RECOVERY_ACTION must be normal or restore-after-refund-gate" ;;
esac
case "$IMAGE_ROUTE_API_HOST" in
  ''|*[!A-Za-z0-9.-]*|.*|*..*|*.) die "SUB2API_IMAGE_ROUTE_API_HOST must be a simple DNS name" ;;
esac
if [ "$ROUTE_CONTRACT_WARN_ONLY" = true ]; then
  # Warning-only route evidence is an internal rollback mode. Requiring the
  # preserved source and all non-mutating flags prevents an ambient environment
  # variable from weakening an ordinary release.
  [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ] || [ -n "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" ] \
    || die "route-contract warning mode is reserved for rollback/recovery"
  [ "$PRECREATE_ONLY" = false ] \
    || die "route-contract warning mode cannot precreate a target"
  [ "$RUN_BACKUP" = false ] \
    || die "route-contract warning mode cannot run a backup"
  [ "$PULL_IMAGE" = false ] \
    || die "route-contract warning mode cannot pull an image"
  [ "$REMOVE_EXISTING_NEW_CONTAINER" = false ] \
    || die "route-contract warning mode cannot remove a target"
  [ "$FIXED_EGRESS_COMPATIBILITY_MODE" = preserve ] \
    || die "route-contract warning mode must preserve the rollback source compatibility setting"
fi
if [ -n "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER" ]; then
  require_docker_name SUB2API_RELEASE_FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER \
    "$FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER"
fi
case "$FIXED_EGRESS_COMPATIBILITY_MODE" in
  preserve|true|false) ;;
  *) die "SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE must be preserve, true, or false" ;;
esac
require_positive_integer HEALTH_ATTEMPTS "$HEALTH_ATTEMPTS"
require_positive_integer HEALTH_INTERVAL_SECONDS "$HEALTH_INTERVAL_SECONDS"
require_positive_integer APP_PORT "$APP_PORT"
require_docker_name OLD_CONTAINER "$OLD_CONTAINER"
require_docker_name NEW_CONTAINER "$NEW_CONTAINER"
require_docker_name CADDY_CONTAINER "$CADDY_CONTAINER"
require_docker_name NETWORK "$NETWORK"
require_docker_name DATA_VOLUME "$DATA_VOLUME"
for command_name in awk chmod cp date docker grep id mktemp mv nsenter perl python3 \
    realpath rm sha256sum stat; do
  require_cmd "$command_name"
done
validate_url_allowlist_runtime
if [ "$CADDY_SWITCH_RECOVERY_ACTION" = restore-after-refund-gate ]; then
  [ "$SERVER_WRAPPER_OWNS_CADDY_RECOVERY" = true ] \
    || die "guarded Caddy restoration requires the server-release coordinator"
  [ "$PRECREATE_ONLY" = false ] \
    && [ "$RUN_BACKUP" = false ] \
    && [ "$PULL_IMAGE" = false ] \
    && [ "$REMOVE_EXISTING_NEW_CONTAINER" = false ] \
    || die "guarded Caddy restoration cannot create, pull, back up, or remove a target"
  [ "$(id -u)" -eq 0 ] || die "blue-green release must run as root"
  cd "$APP_DIR"
  [ ! -e "$CADDY_TRANSACTION_PATH" ] && [ ! -L "$CADDY_TRANSACTION_PATH" ] \
    && [ ! -e "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
    && [ ! -L "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
    || die "Caddy transactions overlap; refusing guarded restoration"
  container_exists "$CADDY_CONTAINER" \
    || die "cannot restore the Caddy upstream switch: container $CADDY_CONTAINER is missing"
  [ -f "$CADDYFILE" ] && [ ! -L "$CADDYFILE" ] \
    || die "cannot restore the Caddy upstream switch: invalid Caddyfile"
  load_caddy_switch_transaction \
    || die "guarded Caddy restoration found an invalid transaction"
  [ "$switch_recovery_owner" = server-wrapper ] \
    && [ "$switch_live_reload_attempted" = true ] \
    || die "guarded Caddy restoration requires a wrapper-owned live-reload transaction"
  [ "$switch_upstream_from" = "$CADDY_UPSTREAM_FROM" ] \
    && [ "$switch_upstream_to" = "$CADDY_UPSTREAM_TO" ] \
    || die "guarded Caddy restoration transaction does not match the requested old/new upstreams"
  log "restoring retained Caddy upstream switch after server refund-readiness gate"
  restore_caddy_switch \
    || die "guarded Caddy restoration failed; transaction is retained for canonical recovery"
  log "guarded Caddy upstream restoration completed"
  exit 0
fi
if [ "$REAL_REQUEST_PROBE_ENABLED" = true ]; then
  [ -f "$REAL_REQUEST_PROBE_SCRIPT" ] && [ ! -L "$REAL_REQUEST_PROBE_SCRIPT" ] \
    || die "real request probe script is missing or is a symlink: $REAL_REQUEST_PROBE_SCRIPT"
  [ "$(realpath -e -- "$REAL_REQUEST_PROBE_SCRIPT")" = "$REAL_REQUEST_PROBE_SCRIPT" ] \
    || die "real request probe script must be canonical: $REAL_REQUEST_PROBE_SCRIPT"
  [ -x "$REAL_REQUEST_PROBE_SCRIPT" ] \
    || die "real request probe script is not executable: $REAL_REQUEST_PROBE_SCRIPT"
  [ "$(stat -c '%u:%g:%a' "$REAL_REQUEST_PROBE_SCRIPT")" = '0:0:750' ] \
    || die "real request probe script must be root-owned mode 0750"
  [ -f "$REAL_REQUEST_PROBE_KEY_FILE" ] && [ ! -L "$REAL_REQUEST_PROBE_KEY_FILE" ] \
    || die "real request probe key file is missing or is a symlink: $REAL_REQUEST_PROBE_KEY_FILE"
  [ "$(realpath -e -- "$REAL_REQUEST_PROBE_KEY_FILE")" = "$REAL_REQUEST_PROBE_KEY_FILE" ] \
    || die "real request probe key file must be canonical: $REAL_REQUEST_PROBE_KEY_FILE"
  [ "$(stat -c '%u:%g:%a' "$REAL_REQUEST_PROBE_KEY_FILE")" = '0:0:600' ] \
    || die "real request probe key file must be root-owned mode 0600"
fi
mount_contract="$(dirname -- "${BASH_SOURCE[0]}")/sub2api-runtime-mount-contract.sh"
[ -f "$mount_contract" ] && [ -r "$mount_contract" ] && [ ! -L "$mount_contract" ] \
  || die "runtime mount contract helper is missing or unsafe"
# shellcheck source=sub2api-runtime-mount-contract.sh
. "$mount_contract"
pool_contract="$(dirname -- "${BASH_SOURCE[0]}")/sub2api-pool-contract.sh"
[ -f "$pool_contract" ] && [ -r "$pool_contract" ] && [ ! -L "$pool_contract" ] \
  || die "pool contract helper is missing or unsafe"
# shellcheck source=sub2api-pool-contract.sh
. "$pool_contract"
validate_release_overrides
validate_unified_payment_runtime
validate_batch_image_delivery_cos_runtime
resolve_image_delivery_rollback_profile
validate_image_upscale_runtime
validate_shanghai_delivery_runtime
validate_daypass_runtime
if [ "$DEPENDENCY_MODE" = external ]; then
  external_contract="$(dirname -- "${BASH_SOURCE[0]}")/sub2api-external-runtime-contract.sh"
  [ -r "$external_contract" ] && [ ! -L "$external_contract" ] \
    || die "external runtime contract helper is missing or unsafe: $external_contract"
  # shellcheck source=sub2api-external-runtime-contract.sh
  . "$external_contract"
  EXTERNAL_OVERRIDE_KEYS=("${EXTERNAL_ENV_KEYS[@]}" PGSSLROOTCERT)
  load_external_runtime_env
  validate_external_ca_file
fi
if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
  validate_runtime_files
fi
if [ "$VALIDATE_EXTERNAL_RUNTIME_ONLY" = true ]; then
  [ "$DEPENDENCY_MODE" = external ] \
    || die "VALIDATE_EXTERNAL_RUNTIME_ONLY requires external dependency mode"
  log "external runtime contract validated; exiting before Docker or Caddy lifecycle actions"
  exit 0
fi

[ "$(id -u)" -eq 0 ] || die "blue-green release must run as root"
cd "$APP_DIR"
[ ! -e "$CADDY_SWITCH_TRANSACTION_PATH" ] || {
  [ ! -e "$CADDY_TRANSACTION_PATH" ] && [ ! -L "$CADDY_TRANSACTION_PATH" ] \
    && [ ! -e "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
    && [ ! -L "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
    || die "Caddy transactions overlap; refusing automatic recovery"
  container_exists "$CADDY_CONTAINER" \
    || die "cannot recover the Caddy upstream switch: container $CADDY_CONTAINER is missing"
  [ -f "$CADDYFILE" ] && [ ! -L "$CADDYFILE" ] \
    || die "cannot recover the Caddy upstream switch: invalid Caddyfile"
  load_caddy_switch_transaction \
    || die "retained Caddy upstream switch transaction is invalid"
  if caddy_switch_requires_server_wrapper_recovery; then
    die "retained Caddy upstream switch may have exposed the candidate; run sub2api-server-release.sh --recover-retained-caddy-exposure so refund readiness is checked before Caddy restoration"
  fi
  log "recovering retained Caddy upstream switch transaction"
  if restore_caddy_switch; then
    die "recovered the interrupted Caddy upstream switch; rerun the release from a clean state"
  fi
  die "retained Caddy upstream switch could not be recovered automatically"
}
if [ "$ALLOW_ISOLATED_OLD_CONTAINER" != true ] && [ "$ROUTE_CONTRACT_WARN_ONLY" != true ]; then
  # A retained switch transaction is handled above before this gate. That
  # ordering is intentional: recovery must remain possible even if the new
  # companion verifier was not installed before a process was interrupted.
  [ -f "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ ! -L "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    && [ -x "$IMAGE_ROUTE_CONTRACT_VERIFIER" ] \
    || die "image route contract verifier is missing or unsafe: $IMAGE_ROUTE_CONTRACT_VERIFIER"
  [ "$(stat -c '%u:%g:%a' "$IMAGE_ROUTE_CONTRACT_VERIFIER")" = '0:0:750' ] \
    || die "image route contract verifier must be root:root mode 0750: $IMAGE_ROUTE_CONTRACT_VERIFIER"
fi
[ ! -L "$CADDY_SWITCH_TRANSACTION_PATH" ] \
  || die "refusing a symlink Caddy upstream switch transaction"
[ ! -e "$CADDY_TRANSACTION_PATH" ] && [ ! -L "$CADDY_TRANSACTION_PATH" ] \
  || die "unfinished GCP Taiwan Caddy listener transaction exists; commit or rollback it before a blue-green release"
[ ! -e "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] && [ ! -L "$CADDY_CUSTOMER_HOST_TRANSACTION_PATH" ] \
  || die "unfinished customer Host Caddy transaction exists; commit or rollback it before a blue-green release"
container_exists "$CADDY_CONTAINER" || die "Caddy container $CADDY_CONTAINER does not exist"
[ -f "$CADDYFILE" ] && [ ! -L "$CADDYFILE" ] || die "invalid Caddyfile: $CADDYFILE"
if grep -qF 'sub2api-release-proxy:8080' "$CADDYFILE"; then
  [ "$ROUTER_PREPARE_ONLY" = true ] && [ "$SERVER_WRAPPER_OWNS_CADDY_RECOVERY" = true ] \
    && [ "$PRECREATE_ONLY" = false ] && [ "$DUAL_NODE_RUNTIME_ENABLED" = true ] \
    && [ "$ALLOW_ISOLATED_OLD_CONTAINER" = false ] && [ "$ROUTE_CONTRACT_WARN_ONLY" = false ] \
    || die "router-mode candidates must be prepared by sub2api-server-release.sh"
elif [ "$ROUTER_PREPARE_ONLY" = true ]; then
  die "release router is not configured in Caddy"
fi
if [ "$ALLOW_ISOLATED_OLD_CONTAINER" = true ]; then
  [ "$PRECREATE_ONLY" = false ] \
    || die "isolated-old recovery cannot precreate a target"
  [ "$RUN_BACKUP" = false ] \
    || die "isolated-old recovery cannot run a backup"
  [ "$PULL_IMAGE" = false ] \
    || die "isolated-old recovery cannot pull an image"
  [ "$REMOVE_EXISTING_NEW_CONTAINER" = false ] \
    || die "isolated-old recovery cannot remove the target container"
  [ "$NEW_CONTAINER" != "$OLD_CONTAINER" ] \
    || die "isolated-old recovery requires distinct old and new containers"
  if container_exists "$OLD_CONTAINER" && container_running "$OLD_CONTAINER"; then
    die "isolated-old recovery requires $OLD_CONTAINER to be stopped before the Caddy switch"
  fi
  container_exists "$NEW_CONTAINER" \
    || die "isolated-old recovery requires an existing target container: $NEW_CONTAINER"
  container_running "$NEW_CONTAINER" \
    || die "isolated-old recovery requires a running target container: $NEW_CONTAINER"
else
  container_exists "$OLD_CONTAINER" || die "old container $OLD_CONTAINER does not exist"
  container_running "$OLD_CONTAINER" || die "old container $OLD_CONTAINER is not running; refusing to release"
fi
resolve_release_overrides
resolve_fixed_egress_compatibility_expectation
resolve_process_mode_expectation
require_gateway_worker
resolve_feishu_expectation
if [ "$FEISHU_ENABLED" = true ]; then
  docker volume inspect "$FEISHU_VAULT_VOLUME" >/dev/null 2>&1 || die "Feishu socket volume is missing"
fi
docker network inspect "$NETWORK" >/dev/null 2>&1 || die "Docker network $NETWORK does not exist"
# Caddy resolves the candidate by container name on the shared network. A
# Caddy recreated from a compose file that predates a network migration would
# fail only at switch time, so reject it before a candidate is created.
if container_exists "$CADDY_CONTAINER"; then
  docker inspect "$CADDY_CONTAINER" --format '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}' \
    | grep -qxF "$NETWORK" \
    || die "Caddy container $CADDY_CONTAINER is not attached to Docker network $NETWORK"
fi
docker volume inspect "$DATA_VOLUME" >/dev/null 2>&1 || die "Docker volume $DATA_VOLUME does not exist"
if [ "${UNIFIED_PAYMENT_ENABLED:-false}" = true ]; then
  docker volume inspect "$UNIFIED_PAYMENT_VAULT_VOLUME" >/dev/null 2>&1 \
    || die "Docker volume $UNIFIED_PAYMENT_VAULT_VOLUME does not exist"
fi

release_memory_check before-start

if [ "$DEPENDENCY_MODE" = external ]; then
  if container_exists "$NEW_CONTAINER"; then
    if [ "$PRECREATE_ONLY" = true ]; then
      container_matches_external_runtime "$NEW_CONTAINER" no false \
        || die "existing external precreated target does not match the requested image, dependency configuration, data volume, or read-only CA mounts"
    elif container_running "$NEW_CONTAINER"; then
      container_matches_external_runtime "$NEW_CONTAINER" unless-stopped true \
        || die "running external target does not match the requested image, dependency configuration, data volume, or read-only CA mounts"
    else
      container_matches_external_runtime "$NEW_CONTAINER" no false \
        || die "stopped external target does not match the requested precreated configuration; refusing to reuse or remove it"
    fi
  else
    if [ "$PRECREATE_ONLY" != true ] && [ "$RUN_BACKUP" = true ]; then
      log "running backup before release"
      bash scripts/backup.sh
    fi
    if [ "$PULL_IMAGE" = true ]; then
      log "pulling $NEW_IMAGE"
      docker pull "$NEW_IMAGE"
    fi
    if [ "$PRECREATE_ONLY" = true ]; then
      log "precreating external target $NEW_CONTAINER from $NEW_IMAGE without starting it"
      create_external_target no
      container_matches_external_runtime "$NEW_CONTAINER" no false \
        || die "new external precreated target failed configuration verification"
    else
      log "creating external target $NEW_CONTAINER from $NEW_IMAGE"
      create_external_target no
      container_matches_external_runtime "$NEW_CONTAINER" no false \
        || die "new external target failed configuration verification before start"
    fi
  fi

  if [ "$PRECREATE_ONLY" = true ]; then
    log "external target $NEW_CONTAINER is precreated, stopped, and verified; Caddy was not changed"
    exit 0
  fi
  if ! container_running "$NEW_CONTAINER"; then
    container_matches_external_runtime "$NEW_CONTAINER" no false \
      || die "external target changed after preflight; refusing to start it"
    docker update --restart unless-stopped "$NEW_CONTAINER" >/dev/null
    docker start "$NEW_CONTAINER" >/dev/null
  fi
else
  # This branch intentionally retains the existing local release semantics.
  if container_exists "$NEW_CONTAINER"; then
    status="$(container_status "$NEW_CONTAINER")"
    if [ "$PRECREATE_ONLY" = true ]; then
      container_running "$NEW_CONTAINER" && die "cannot precreate because $NEW_CONTAINER is already running"
      [ "$REMOVE_EXISTING_NEW_CONTAINER" = true ] || die "$NEW_CONTAINER already exists with status $status"
      [ "$NEW_CONTAINER" != "$OLD_CONTAINER" ] || die "refusing to remove active old container $OLD_CONTAINER"
      log "removing existing inactive $NEW_CONTAINER with status $status"
      docker rm "$NEW_CONTAINER" >/dev/null
    elif [ "$status" = healthy ] || [ "$status" = running ]; then
	  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
		container_matches_local_runtime "$NEW_CONTAINER" true \
		  || die "running local target does not match the requested image or dual-node runtime contract"
	  else
	container_matches_local_compatibility_container "$NEW_CONTAINER" \
		  || die "running local target does not match the requested fixed-egress, Feishu, or ingress configuration"
	  fi
      log "$NEW_CONTAINER already exists with status $status; reusing it"
    else
      [ "$REMOVE_EXISTING_NEW_CONTAINER" = true ] || die "$NEW_CONTAINER already exists with status $status"
      [ "$NEW_CONTAINER" != "$OLD_CONTAINER" ] || die "refusing to remove active old container $OLD_CONTAINER"
      log "removing existing inactive $NEW_CONTAINER with status $status"
      docker rm "$NEW_CONTAINER" >/dev/null
    fi
  fi
  if ! container_exists "$NEW_CONTAINER"; then
    if [ "$PRECREATE_ONLY" != true ] && [ "$RUN_BACKUP" = true ]; then
      log "running backup before release"
      bash scripts/backup.sh
    fi
    if [ "$PULL_IMAGE" = true ]; then
      log "pulling $NEW_IMAGE"
      docker pull "$NEW_IMAGE"
    fi
    if [ "$PRECREATE_ONLY" = true ]; then
      make_runtime_env_file
      env_file="$RUNTIME_ENV_FILE"
      if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
		log "precreating local target $NEW_CONTAINER from $NEW_IMAGE without starting it"
		docker create --name "$NEW_CONTAINER" --network "$NETWORK" --env-file "$env_file" \
		  --mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
		  "${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
          "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
		  --mount "type=bind,source=$TRAFFIC_STATE_FILE,target=$CONTAINER_TRAFFIC_STATE_PATH,readonly" \
		  --mount "type=bind,source=$BACKGROUND_STATE_FILE,target=$CONTAINER_BACKGROUND_STATE_PATH,readonly" \
		  --mount "type=bind,source=$HEALTH_TOKEN_FILE,target=$CONTAINER_HEALTH_TOKEN_PATH,readonly" \
		  --restart no "$NEW_IMAGE" >/dev/null
		container_matches_local_runtime "$NEW_CONTAINER" false \
		  || die "local precreated target failed dual-node runtime verification"
      else
		log "precreating local target $NEW_CONTAINER from $NEW_IMAGE without starting it"
		docker create --name "$NEW_CONTAINER" --network "$NETWORK" --env-file "$env_file" \
		  --mount "type=volume,source=$DATA_VOLUME,target=/app/data" \
		  "${PAYMENT_VAULT_MOUNT_ARGS[@]+${PAYMENT_VAULT_MOUNT_ARGS[@]}}" \
          "${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]+${IMAGE_UPSCALE_VAULT_MOUNT_ARGS[@]}}" \
    "${FEISHU_VAULT_MOUNT_ARGS[@]+${FEISHU_VAULT_MOUNT_ARGS[@]}}" \
    "${DAYPASS_VAULT_MOUNT_ARGS[@]+${DAYPASS_VAULT_MOUNT_ARGS[@]}}" \
		  --restart no "$NEW_IMAGE" >/dev/null
		container_matches_local_compatibility_container "$NEW_CONTAINER" \
		  || die "local precreated target failed fixed-egress or Feishu configuration verification"
      fi
    else
      log "starting $NEW_CONTAINER from $NEW_IMAGE"
      create_local_target
	  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
		container_matches_local_runtime "$NEW_CONTAINER" true \
		  || die "new local target failed dual-node runtime verification"
	  else
		container_matches_local_compatibility_container "$NEW_CONTAINER" \
		  || die "new local target failed fixed-egress or Feishu configuration verification"
	  fi
    fi
  else
    log "$NEW_CONTAINER is present; skipping create"
  fi
  if [ "$PRECREATE_ONLY" = true ]; then
    container_running "$NEW_CONTAINER" && die "local precreated target is unexpectedly running"
    log "local target $NEW_CONTAINER is precreated and stopped; Caddy was not changed"
    exit 0
  fi
fi

for attempt in $(seq 1 "$HEALTH_ATTEMPTS"); do
  status="$(container_status "$NEW_CONTAINER")"
  log "health attempt=$attempt container=$NEW_CONTAINER status=$status"
  [ "$status" = healthy ] && break
  sleep "$HEALTH_INTERVAL_SECONDS"
done
status="$(container_status "$NEW_CONTAINER")"
[ "$status" = healthy ] || {
  docker logs --tail=120 "$NEW_CONTAINER" || true
  die "$NEW_CONTAINER did not become healthy"
}
log "checking app health inside $NEW_CONTAINER"
docker exec "$NEW_CONTAINER" sh -c "wget -Y off -qO- http://127.0.0.1:$APP_PORT/health >/dev/null || curl --noproxy '*' -fsS http://127.0.0.1:$APP_PORT/health >/dev/null"

# Only gateway/all processes can occupy a validated traffic slot.
check_unified_payment_readiness "$NEW_CONTAINER" "$APP_PORT"

if [ "$REAL_REQUEST_PROBE_ENABLED" = true ]; then
  log "running authenticated real-request probe against $NEW_CONTAINER"
  "$REAL_REQUEST_PROBE_SCRIPT" "$NEW_CONTAINER" "$REAL_REQUEST_PROBE_KEY_FILE" "$REAL_REQUEST_PROBE_MODEL" \
    || die "authenticated real-request probe failed; Caddy was not changed"
fi

if [ "$ROUTER_PREPARE_ONLY" = true ]; then
  # The wrapper holds the lock and will run the same before-switch memory
  # check at each HAProxy stage. Neither Caddy nor any proxy is mutated here.
  log "prepared healthy standby ${NEW_CONTAINER}; Caddy and HAProxy unchanged"
  exit 0
fi

if grep -qF "$CADDY_UPSTREAM_TO" "$CADDYFILE"; then
  log "host Caddyfile already points at $CADDY_UPSTREAM_TO; requiring a fully converged prior switch"
  caddy_active_config_contains "$CADDY_UPSTREAM_TO" \
    || die "host Caddyfile points at target but active Caddy does not; no safe rollback transaction exists"
  caddy_config_contains "$CADDY_CONFIG_PATH" "$CADDY_UPSTREAM_TO" \
    || die "host Caddyfile points at target but startup Caddy does not; no safe rollback transaction exists"
  if caddy_active_config_contains "$CADDY_UPSTREAM_FROM" \
    || caddy_config_contains "$CADDY_CONFIG_PATH" "$CADDY_UPSTREAM_FROM"; then
    die "Caddy contains both old and target upstreams; refusing an ambiguous release"
  fi
  route_contract_check_file "$CADDY_CONFIG_PATH" \
    || die "startup Caddy image route contract failed; no safe release"
  route_contract_check_active \
    || die "active Caddy image route contract failed; no safe release"
else
  grep -qF "$CADDY_UPSTREAM_FROM" "$CADDYFILE" \
    || die "$CADDY_UPSTREAM_FROM not found in $CADDYFILE"
  stamp="$(date +%Y%m%d-%H%M%S)"
  caddy_backup="$(mktemp "${CADDYFILE}.bak-blue-green-${stamp}.XXXXXX")"
  caddy_candidate="$(mktemp "${CADDYFILE}.after-blue-green-${stamp}.XXXXXX")"
  cp -a "$CADDYFILE" "$caddy_backup"
  perl -0pe "s/\\Q$CADDY_UPSTREAM_FROM\\E/$CADDY_UPSTREAM_TO/g" \
    "$CADDYFILE" >"$caddy_candidate"
  [ "$(file_sha "$CADDYFILE")" = "$(file_sha "$caddy_backup")" ] \
    || die "Caddyfile changed while the blue-green candidate was prepared"

  container_release_caddy="/tmp/sub2api-release-$NEW_CONTAINER.Caddyfile"
  docker cp "$caddy_candidate" "$CADDY_CONTAINER:$container_release_caddy"
  docker exec "$CADDY_CONTAINER" caddy validate --config "$container_release_caddy" --adapter caddyfile \
    || die "Caddy candidate validation failed before any live mutation"
  route_contract_check_file "$container_release_caddy" \
    || die "Caddy candidate image route contract failed before any live mutation"
  release_memory_check before-switch
  publish_caddy_switch_transaction \
    || die "could not publish the Caddy upstream recovery transaction"

  log "switching Caddy upstream $CADDY_UPSTREAM_FROM -> $CADDY_UPSTREAM_TO"
  write_file_preserving_inode "$caddy_candidate" "$CADDYFILE" \
    || die "could not update host Caddyfile; recovery transaction retained"
  log "synchronizing Caddy startup file seen inside container"
  sync_caddy_startup_file \
    || die "could not synchronize Caddy startup file; automatic restoration will run"
  # Persist this phase before invoking the live reload. Caddy can apply the
  # configuration and still return a failing status (or the process can be
  # interrupted immediately after the call), so a wrapper-owned transaction
  # must retain evidence for the refund-readiness coordinator from this point.
  mark_caddy_switch_live_reload_attempted \
    || die "could not persist the live Caddy reload attempt; automatic restoration will run"
  docker exec "$CADDY_CONTAINER" caddy reload --config "$container_release_caddy" --adapter caddyfile \
    || die "Caddy reload failed; recovery transaction retained"

  log "verifying active and startup Caddy point only at $CADDY_UPSTREAM_TO"
  caddy_active_config_contains "$CADDY_UPSTREAM_TO" \
    || die "active Caddy did not contain the target; automatic restoration will run"
  caddy_config_contains "$CADDY_CONFIG_PATH" "$CADDY_UPSTREAM_TO" \
    || die "startup Caddy did not contain the target; automatic restoration will run"
  if caddy_active_config_contains "$CADDY_UPSTREAM_FROM" \
    || caddy_config_contains "$CADDY_CONFIG_PATH" "$CADDY_UPSTREAM_FROM"; then
    die "Caddy retained the old upstream; automatic restoration will run"
  fi
  route_contract_check_file "$CADDY_CONFIG_PATH" \
    || die "startup Caddy image route contract failed; automatic restoration will run"
  route_contract_check_active \
    || die "active Caddy image route contract failed; automatic restoration will run"
  [ "$(file_sha "$CADDYFILE")" = "$switch_after_sha" ] \
    || die "host Caddyfile hash drifted after reload; automatic restoration will run"
  commit_caddy_switch_transaction \
    || die "Caddy switch passed but its recovery transaction could not be committed"
  log "Caddy upstream switch committed; rollback backup retained at $caddy_backup"
fi

log "starting drain monitor for $OLD_CONTAINER"
nohup env \
  APP_DIR="$APP_DIR" \
  DRAIN_CONTAINER="$OLD_CONTAINER" \
  ACTIVE_CONTAINER="$NEW_CONTAINER" \
  REQUIRED_CADDY_UPSTREAM="$CADDY_UPSTREAM_TO" \
  FORBIDDEN_CADDY_UPSTREAM="$CADDY_UPSTREAM_FROM" \
  CADDY_CONTAINER="$CADDY_CONTAINER" \
  CADDY_ACTIVE_CONFIG_PATH="$CADDY_CONFIG_PATH" \
  INTERVAL_SECONDS="$DRAIN_INTERVAL_SECONDS" \
  ACTIVE_WINDOW_SECONDS="$DRAIN_ACTIVE_WINDOW_SECONDS" \
  RETRY_DELAY_SECONDS="$DRAIN_RETRY_DELAY_SECONDS" \
  MAX_RUNTIME_SECONDS="$DRAIN_MAX_RUNTIME_SECONDS" \
  STOP_DRAIN_CONTAINER=true \
  LOG_FILE="$DRAIN_LOG_FILE" \
  PID_FILE="$DRAIN_PID_FILE" \
  scripts/sub2api-drain-monitor.sh >"$DRAIN_NOHUP_FILE" 2>&1 &
echo $! >"$DRAIN_PID_FILE"
log "release switched; drain monitor pid=$(cat "$DRAIN_PID_FILE") log=$DRAIN_LOG_FILE"
