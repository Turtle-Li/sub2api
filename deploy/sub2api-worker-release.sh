#!/usr/bin/env bash

# The Worker never participates in a Caddy or HAProxy transaction.
set -Eeuo pipefail
umask 077

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
APP_DIR="${SUB2API_APP_DIR:-${APP_DIR:-/opt/sub2api}}"
WORKER_CONTAINER="${SUB2API_WORKER_CONTAINER:-sub2api-worker}"
WORKER_HEALTH_ADDR="${SUB2API_WORKER_HEALTH_ADDR:-127.0.0.1:18089}"
HOLD_LOCK="${SUB2API_WORKER_RELEASE_HOLD_LOCK:-true}"
MAINTENANCE_LOCK_WAIT_SECONDS="${SUB2API_MAINTENANCE_LOCK_WAIT_SECONDS-15}"
HEALTH_ATTEMPTS="${SUB2API_WORKER_RELEASE_HEALTH_ATTEMPTS:-45}"
HEALTH_INTERVAL="${SUB2API_WORKER_RELEASE_HEALTH_INTERVAL_SECONDS:-2}"
NETWORK="${NETWORK:-${SUB2API_RUNTIME_GUARD_NETWORK:-sub2api_default}}"
DATA_VOLUME="${DATA_VOLUME:-${SUB2API_RUNTIME_GUARD_DATA_VOLUME:-sub2api_sub2api_data}}"
DEPENDENCY_MODE="${SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE-local}"
# Read by the shared external runtime contract.
# shellcheck disable=SC2034
EXTERNAL_RUNTIME_ENV_FILE="${SUB2API_EXTERNAL_RUNTIME_ENV_FILE:-}"
EXTERNAL_CA_FILE="${SUB2API_EXTERNAL_CA_FILE:-}"
HEALTH_TOKEN_FILE="${SUB2API_INTERNAL_HEALTH_TOKEN_FILE:-}"
WORKER_BACKGROUND_FILE="${SUB2API_WORKER_BACKGROUND_STATE_FILE:-}"
TOKEN_PATH=/run/sub2api-runtime/health-token
BACKGROUND_PATH=/run/sub2api-runtime/background-state
ROLLBACK_NAME="${WORKER_CONTAINER}-rollback-$$"
TEMP_FILES=()
old_id="" old_running="" old_restart="" rollback_armed=false

log() { printf '[worker-release] %s\n' "$*"; }
die() { log "ERROR: $*" >&2; exit 1; }

require_name() {
  [[ "$2" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || die "$1 must be a Docker name"
}

valid_health_addr() {
  local addr="$1" port
  [[ "$addr" =~ ^(127\.0\.0\.1|localhost|\[::1\]):([0-9]{1,5})$ ]] || return 1
  port="${BASH_REMATCH[2]}"
  [ "$((10#$port))" -ge 1 ] && [ "$((10#$port))" -le 65535 ]
}

new_temp_file() {
  TEMP_FILE="$(mktemp)" || die "could not allocate a private runtime file"
  TEMP_FILES+=("$TEMP_FILE")
}

validate_canonical_file_path() {
  local label="$1" path="$2"
  case "$path" in
    /*) ;;
    *) die "$label must be an absolute path" ;;
  esac
  case "$path" in
    *$'\n'*|*$'\r'*|*,*|*'|'*) die "$label contains unsupported path characters" ;;
  esac
  [ "$(realpath -e -- "$path")" = "$path" ] \
    && [ -f "$path" ] && [ ! -L "$path" ] || die "$label must be a canonical regular file"
}

reject_gateway_state_file() {
  local path="$1"
  local gateway_dir="${SUB2API_BACKGROUND_STATE_DIR_HOST:-/var/lib/sub2api/runtime/background}"
  local traffic_file="${SUB2API_TRAFFIC_STATE_FILE_HOST:-${SUB2API_TRAFFIC_STATE_FILE:-/var/lib/sub2api/runtime/traffic-state}}"
  case "$path" in "${gateway_dir%/}/"*) die "Worker mounts must not reuse a Gateway slot fence" ;; esac
  if [ "$path" -ef "$traffic_file" ] || { [ -n "${SUB2API_BACKGROUND_STATE_FILE:-}" ] && [ "$path" -ef "$SUB2API_BACKGROUND_STATE_FILE" ]; }; then
    die "Worker mounts must not reuse Gateway traffic or background state"
  fi
}

inspect() { docker inspect --type container --format "$2" "$1"; }

container_names() { docker ps -a --format '{{.Names}}'; }

one_env_value() {
  awk -v key="$2" 'index($0, key "=") == 1 { n++; v = substr($0, length(key) + 2) }
    END { if (n != 1) exit 1; print v }' "$1"
}

capture_container_env() {
  # Reject multiline or malformed entries: Docker env-files are line-based.
  inspect "$1" '{{json .Config.Env}}' | python3 -c '
import json, re, sys
rows = json.load(sys.stdin) or []
for row in rows:
    if not re.match(r"^[A-Za-z_][A-Za-z_0-9]*=", row) or "\n" in row or "\r" in row:
        sys.exit("container has an unsupported environment entry")
    print(row)
' >"$2"
}

stop_worker() {
  local container="$1" running
  docker update --restart=no "$container" >/dev/null || return 1
  running="$(inspect "$container" '{{.State.Running}}')" || return 1
  case "$running" in
    true) docker stop --time 45 "$container" >/dev/null || return 1 ;;
    false) ;;
    *) return 1 ;;
  esac
  [ "$(inspect "$container" '{{.State.Running}} {{.HostConfig.RestartPolicy.Name}}')" = 'false no' ]
}

readyz() {
  local output
  output="$(docker exec "$1" wget -Y off -S -T 5 -O /dev/null "http://$2/internal/readyz" 2>&1)" || return 1
  awk '/^[[:space:]]*HTTP\// { n++; code=$2 } END { exit !(n == 1 && code == 200) }' <<<"$output"
}

wait_ready() {
  local container="$1" addr="$2" attempt
  for ((attempt=1; attempt<=HEALTH_ATTEMPTS; attempt++)); do
    if [ "$(inspect "$container" '{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}')" = 'true healthy' ] \
      && readyz "$container" "$addr"; then
      return 0
    fi
    [ "$attempt" -eq "$HEALTH_ATTEMPTS" ] || sleep "$HEALTH_INTERVAL"
  done
  return 1
}

# The release operator supplies the target binary's reviewed capability. A
# read-only PG service can replace a freshly attested active requirement.
# Enforcement activates once DISPATCH_CAPABILITY_GATE_ENFORCED=true or any
# dispatch capability variable is configured so routine rollbacks before
# enabling dynamic dispatch are never blocked unexpectedly.
guard_registry_rollback() {
  local enforced="${DISPATCH_CAPABILITY_GATE_ENFORCED:-false}"
  local target="${DISPATCH_ROLLBACK_CAPABILITY:-}" required="${DISPATCH_ACTIVE_REQUIRED_CAPABILITY:-}"
  if [ "$enforced" != "true" ] && [ -z "${DISPATCH_PG_SERVICE:-}" ] && [ -z "$target" ] && [ -z "$required" ]; then
    log "INFO: registry capability rollback gate not configured; skipping (set DISPATCH_CAPABILITY_GATE_ENFORCED=true once dynamic dispatch is enabled)" >&2
    return 0
  fi
  if [ -n "${DISPATCH_PG_SERVICE:-}" ]; then
    required="$(PGSERVICE="$DISPATCH_PG_SERVICE" PGCONNECT_TIMEOUT=5 PGOPTIONS='-c default_transaction_read_only=on -c statement_timeout=5000' \
      psql -X -qAt -v ON_ERROR_STOP=1 -c 'SELECT COALESCE((SELECT r.required_capability FROM video_model_registry_pointer p JOIN video_model_registry_revisions r ON r.id=p.active_revision_id WHERE p.singleton), 0)')" || return 1
  fi
  if [[ ! "$required" =~ ^[0-9]{1,9}$ || ! "$target" =~ ^[0-9]{1,9}$ ]] || (( 10#$target < 10#$required )); then
    log "CAPABILITY_GATE_BLOCKED: missing or incompatible registry rollback evidence (target=${target:-unset}, required=${required:-unset})" >&2
    return 1
  fi
}

restore_previous_worker() {
  if [ -n "$old_id" ]; then guard_registry_rollback || return 1; fi
  local names current_id backup_owner
  names="$(container_names)" || return 1
  if grep -qxF "$WORKER_CONTAINER" <<<"$names"; then
    current_id="$(inspect "$WORKER_CONTAINER" '{{.Id}}')" || return 1
    if [ "$current_id" != "$old_id" ]; then
      # A create request can succeed even if its response is lost. Remove only
      # a replacement bearing this operation's identity, and only after stop.
      [ "$(inspect "$current_id" '{{index .Config.Labels "com.sub2api.worker-release"}}')" = "$operation_id" ] \
        || return 1
      stop_worker "$current_id" && docker rm "$current_id" >/dev/null || return 1
    fi
  fi
  [ -n "$old_id" ] || return 0
  backup_owner="$(inspect "$old_id" '{{.Name}}')" || return 1
  case "$backup_owner" in
    "/$ROLLBACK_NAME") docker rename "$old_id" "$WORKER_CONTAINER" || return 1 ;;
    "/$WORKER_CONTAINER") ;;
    *) return 1 ;;
  esac
  docker update --restart="$old_restart" "$old_id" >/dev/null || return 1
  if [ "$old_running" = true ]; then
    if [ "$(inspect "$old_id" '{{.State.Running}}')" != true ]; then
      docker start "$old_id" >/dev/null || return 1
    fi
    wait_ready "$old_id" "$old_health_addr" || return 1
  fi
  log "restored previous Worker $WORKER_CONTAINER (running=$old_running, restart=$old_restart)"
}

cleanup() {
  local rc=$? file
  trap - EXIT
  trap '' INT TERM HUP
  if [ "$rollback_armed" = true ]; then
    if ! restore_previous_worker; then
      log "ERROR: Worker recovery was not verified; inspect $WORKER_CONTAINER and $ROLLBACK_NAME before retrying. Gateway slots were not changed." >&2
    fi
    [ "$rc" -ne 0 ] || rc=1
  fi
  for file in "${TEMP_FILES[@]:-}"; do
    [ -z "$file" ] || rm -f -- "$file"
  done
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# The narrow Worker Wire root (including NewWorkerDispatchRuntime) uses
# PostgreSQL/Redis, not Gateway Vault clients. Drop whole dependent profiles:
# Shanghai delivery, for example, cannot validate without Aliyun + COS.
gateway_only_env_key() {
  case "$1" in
    BATCH_IMAGE_DELIVERY_*|BATCH_IMAGE_SHANGHAI_*|IMAGE_UPSCALE_*|UNIFIED_PAYMENT_*|\
    SUB2API_FEISHU_*|SUB2API_OPS_FEISHU_*|SHOP_DAYPASS_*|DAYPASS_SHOP_*|\
    SUB2API_RELEASE_*|*_VAULT_*|*_AGENT_SOCKET) return 0 ;;
    *) return 1 ;;
  esac
}

verify_new_worker() {
  local id="$1" env_file="$2" expected_mounts="$3" actual key value
  [ "$(inspect "$id" '{{.Image}} {{.HostConfig.NetworkMode}} {{.HostConfig.RestartPolicy.Name}} {{.Config.StopTimeout}}')" = "$image_id $NETWORK unless-stopped 45" ] \
    && [ "$(inspect "$id" '{{json .Config.Cmd}}')" = '["/app/sub2api","--mode=worker"]' ] \
    && [ "$(inspect "$id" '{{json .Config.Entrypoint}}')" = '["/app/docker-entrypoint.sh"]' ] \
    || return 1
  actual="$(inspect "$id" '{{json .HostConfig.PortBindings}} {{.HostConfig.PublishAllPorts}}')" || return 1
  case "$actual" in 'null false'|'{} false') ;; *) return 1 ;; esac
  actual="$(inspect "$id" '{{range .Mounts}}{{.Type}}|{{if eq .Type "volume"}}{{.Name}}{{else}}{{.Source}}{{end}}|{{.Destination}}|{{.RW}}{{println}}{{end}}' | awk 'NF' | LC_ALL=C sort)" || return 1
  [ "$actual" = "$expected_mounts" ] || return 1
  capture_container_env "$id" "$env_file" || return 1
  # Also reject profiles supplied by the image itself before starting it.
  local line
  while IFS= read -r line; do
    if gateway_only_env_key "${line%%=*}"; then return 1; fi
  done <"$env_file"
  for key in "${POOL_OVERRIDE_KEYS[@]}"; do
    value="$(one_env_value "$env_file" "$key")" || return 1
    [ "$value" = "${!key}" ] || return 1
  done
  [ "$(one_env_value "$env_file" SUB2API_PROCESS_MODE)" = worker ] \
    && [ "$(one_env_value "$env_file" SUB2API_NO_SUPERVISOR)" = 1 ] \
    && [ "$(one_env_value "$env_file" SUB2API_WORKER_HEALTH_ADDR)" = "$WORKER_HEALTH_ADDR" ] \
    && ! grep -q '^SERVER_WORKER_HEALTH_ADDR=' "$env_file" \
    && ! grep -q '^SUB2API_TRAFFIC_STATE_FILE=' "$env_file" || return 1
  if [ -n "$HEALTH_TOKEN_FILE" ]; then
    [ "$(one_env_value "$env_file" SUB2API_INTERNAL_HEALTH_TOKEN_FILE)" = "$TOKEN_PATH" ] || return 1
  else
    ! grep -q '^SUB2API_INTERNAL_HEALTH_TOKEN_FILE=' "$env_file" || return 1
  fi
  if [ -n "$WORKER_BACKGROUND_FILE" ]; then
    [ "$(one_env_value "$env_file" SUB2API_BACKGROUND_STATE_FILE)" = "$BACKGROUND_PATH" ] || return 1
  else
    ! grep -q '^SUB2API_BACKGROUND_STATE_FILE=' "$env_file" || return 1
  fi
  if [ "$DEPENDENCY_MODE" = external ]; then
    for key in "${EXTERNAL_ENV_KEYS[@]}"; do
      value="$(one_env_value "$env_file" "$key")" || return 1
      [ "$value" = "$(external_value "$key")" ] || return 1
    done
    [ "$(one_env_value "$env_file" PGSSLROOTCERT)" = "$CONTAINER_PG_CA_PATH" ] || return 1
  fi
  inspect "$id" '{{json .Config.Healthcheck}}' | python3 -c '
import json, sys
health = json.load(sys.stdin) or {}
expected = dict(Test=["CMD-SHELL", sys.argv[1]], Interval=15000000000, Timeout=5000000000, StartPeriod=15000000000, Retries=3)
sys.exit(not all(health.get(k) == v for k, v in expected.items()))
' "$health_cmd"
}

select_default_source() {
  local slot="" status caddyfile="$APP_DIR/Caddyfile"
  local node_state="${SUB2API_NODE_STATE_SCRIPT:-$APP_DIR/scripts/sub2api-node-state.sh}"
  if [ -f "$caddyfile" ] && [ ! -L "$caddyfile" ]; then
    if grep -qF 'sub2api-release-proxy:8080' "$caddyfile"; then
      if [ -r "$SCRIPT_DIR/sub2api-release-router.sh" ] && [ ! -L "$SCRIPT_DIR/sub2api-release-router.sh" ]; then
        # shellcheck source=sub2api-release-router.sh
        . "$SCRIPT_DIR/sub2api-release-router.sh"
        if sub2api_router idle; then slot="$(sub2api_router selected)" || slot=""; fi
      fi
    elif [ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
      && [ ! -L "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ]; then
      slot="$(grep -oE 'sub2api(-(blue|green))?:8080' "$caddyfile" | sort -u)" || slot=""
      slot="${slot%:8080}"
    fi
  elif [ -x "$node_state" ] && status="$("$node_state" status 2>/dev/null)" \
    && [[ "$status" =~ ^traffic=[a-z-]+\ active_container=(sub2api|sub2api-blue|sub2api-green)\ background=[a-z-]+$ ]]; then
    slot="${BASH_REMATCH[1]}"
  fi
  case "$slot" in
    sub2api|sub2api-blue|sub2api-green)
      if [ "$(inspect "$slot" '{{.State.Running}}' 2>/dev/null)" = true ]; then
        printf '%s\n' "$slot"
        return 0
      fi ;;
  esac
  if [ -n "$old_id" ]; then
    printf '%s\n' "$WORKER_CONTAINER"
    return 0
  fi
  return 1
}

worker_status() {
  local running health image token
  running="$(inspect "$old_id" '{{.State.Running}}')"
  health="$(inspect "$old_id" '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}')"
  image="$(inspect "$old_id" '{{.Config.Image}}')"
  log "container=$WORKER_CONTAINER exists=true running=$running health=$health image=$image SUB2API_PROCESS_MODE=worker"
  [ "$running" = true ] || return 0
  token="$(grep '^SUB2API_INTERNAL_HEALTH_TOKEN_FILE=' "$old_env" || [ "$?" -eq 1 ])" || return 1
  case "$token" in
    ''|"SUB2API_INTERNAL_HEALTH_TOKEN_FILE=$TOKEN_PATH") ;;
    *) die "Worker status token path does not match the managed mount" ;;
  esac
  local rc=0
  log '/internal/readyz:'
  docker exec "$old_id" wget -Y off -q -T 5 -O - "http://$old_health_addr/internal/readyz" || rc=1
  log '/internal/worker-status:'
  if [ -n "$token" ]; then
    # Read and use the secret inside the container, without passing its value
    # to Docker exec or exposing wget diagnostics for the authenticated call.
    docker exec --user 1000:1000 "$old_id" sh -c '
      token=$(cat "$1") || exit 1
      [ -n "$token" ] || exit 1
      exec wget -Y off -q -T 5 -O - --header "X-Sub2API-Health-Token: $token" "$2"
    ' sh "$TOKEN_PATH" "http://$old_health_addr/internal/worker-status" 2>/dev/null || rc=1
  else
    docker exec "$old_id" wget -Y off -q -T 5 -O - "http://$old_health_addr/internal/worker-status" || rc=1
  fi
  [ "$rc" -eq 0 ] || die "one or more Worker status probes failed"
}

case "${1:-}:$#" in
  --sync:2|--sync:3|--stop:1|--status:1) ;;
  *) die "usage: $0 --sync IMAGE [SOURCE_CONTAINER] | --stop | --status" ;;
esac
[ "$(id -u)" -eq 0 ] || die "Worker release must run as root"
case "$HOLD_LOCK" in true|false) ;; *) die "SUB2API_WORKER_RELEASE_HOLD_LOCK must be true or false" ;; esac
require_name SUB2API_WORKER_CONTAINER "$WORKER_CONTAINER"
case "$WORKER_CONTAINER" in
  sub2api|sub2api-blue|sub2api-green) die "a traffic slot name cannot be used for the Worker" ;;
esac
valid_health_addr "$WORKER_HEALTH_ADDR" || die "SUB2API_WORKER_HEALTH_ADDR must be 127.0.0.1, [::1] or localhost with a valid port"
if [ "$HOLD_LOCK" = true ]; then
  if ! [[ "$MAINTENANCE_LOCK_WAIT_SECONDS" =~ ^(0|[1-9][0-9]{0,2})$ ]] \
    || [ "$MAINTENANCE_LOCK_WAIT_SECONDS" -gt 120 ]; then
    die "SUB2API_MAINTENANCE_LOCK_WAIT_SECONDS must be an integer between 0 and 120"
  fi
  lock_helper="$SCRIPT_DIR/sub2api-maintenance-lock.sh"
  [ -r "$lock_helper" ] && [ ! -L "$lock_helper" ] || die "maintenance lock helper is missing or unsafe"
  # shellcheck source=sub2api-maintenance-lock.sh
  . "$lock_helper"
  lock_file="${SUB2API_MAINTENANCE_LOCK_FILE:-$SUB2API_MAINTENANCE_LOCK_DEFAULT_FILE}"
  sub2api_maintenance_lock_open "$lock_file" || die "unsafe maintenance lock: $SUB2API_MAINTENANCE_LOCK_ERROR"
  if [ "$MAINTENANCE_LOCK_WAIT_SECONDS" -eq 0 ]; then
    flock -n 8 || die "production maintenance or runtime recovery is already running"
  else
    flock -w "$MAINTENANCE_LOCK_WAIT_SECONDS" 8 || die "production maintenance or runtime recovery is already running"
  fi
fi

names="$(container_names)" || die "could not list Docker containers"
while IFS= read -r name; do
  case "$name" in
    "$WORKER_CONTAINER"-rollback-*)
      if [ "$1" != --status ]; then
        die "retained Worker rollback container $name requires manual reconciliation before $1"
      fi
      log "retained_rollback=$name" ;;
  esac
done <<<"$names"
if grep -qxF "$WORKER_CONTAINER" <<<"$names"; then
  old_id="$(inspect "$WORKER_CONTAINER" '{{.Id}}')" || die "could not inspect existing Worker"
  [ -n "$old_id" ] || die "existing Worker has no container ID"
  new_temp_file
  old_env="$TEMP_FILE"
  capture_container_env "$old_id" "$old_env" || die "could not inspect existing Worker environment"
  [ "$(one_env_value "$old_env" SUB2API_PROCESS_MODE)" = worker ] \
    || die "refusing to operate on $WORKER_CONTAINER: not an unambiguous Worker"
  if [ "$1" != --stop ]; then
    if grep -q '^SUB2API_WORKER_HEALTH_ADDR=' "$old_env"; then
      old_health_addr="$(one_env_value "$old_env" SUB2API_WORKER_HEALTH_ADDR)" \
        && valid_health_addr "$old_health_addr" || die "existing Worker has an invalid or duplicate health address"
    else
      old_health_addr=127.0.0.1:18089
    fi
  fi
fi
case "$1" in
  --status)
    if [ -n "$old_id" ]; then worker_status; else log "container=$WORKER_CONTAINER exists=false"; fi
    exit 0 ;;
  --stop)
    if [ -n "$old_id" ]; then
      stop_worker "$old_id" || die "could not prove Worker stopped with restart disabled"
    fi
    log "container=$WORKER_CONTAINER running=false"
    exit 0 ;;
esac

pool_contract="$SCRIPT_DIR/sub2api-pool-contract.sh"
[ -f "$pool_contract" ] && [ -r "$pool_contract" ] && [ ! -L "$pool_contract" ] \
  || die "pool contract helper is missing or unsafe"
# shellcheck source=sub2api-pool-contract.sh
. "$pool_contract"
# --sync owns a separate budget, even when the release environment also sets
# Gateway overrides. Check it before stopping the existing Worker.
DATABASE_MAX_OPEN_CONNS="${SUB2API_WORKER_DATABASE_MAX_OPEN_CONNS-8}"
DATABASE_MAX_IDLE_CONNS="${SUB2API_WORKER_DATABASE_MAX_IDLE_CONNS-2}"
DATABASE_CONN_MAX_LIFETIME_MINUTES="${SUB2API_WORKER_DATABASE_CONN_MAX_LIFETIME_MINUTES-30}"
DATABASE_CONN_MAX_IDLE_TIME_MINUTES="${SUB2API_WORKER_DATABASE_CONN_MAX_IDLE_TIME_MINUTES-5}"
REDIS_POOL_SIZE="${SUB2API_WORKER_REDIS_POOL_SIZE-16}"
REDIS_MIN_IDLE_CONNS="${SUB2API_WORKER_REDIS_MIN_IDLE_CONNS-2}"
validate_pool_settings worker

image="$2"
case "$image" in ''|-*|*[!a-zA-Z0-9._:/@-]*|*:latest) die "use a pinned, locally loaded Worker image, never :latest" ;; esac
case "${image##*/}" in *:*) ;; *) die "supply a release tag, digest, or sha256 image ID, not an implicit :latest" ;; esac
image_id="$(docker image inspect --format '{{.Id}}' "$image")" || die "Worker image is not available locally"
[[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]] || die "could not pin the Worker image ID"
[[ "$HEALTH_ATTEMPTS" =~ ^[1-9][0-9]{0,3}$ && "$HEALTH_INTERVAL" =~ ^[1-9][0-9]{0,2}$ ]] || die "invalid Worker health wait settings"
require_name NETWORK "$NETWORK"
require_name DATA_VOLUME "$DATA_VOLUME"
docker network inspect "$NETWORK" >/dev/null || die "Worker network does not exist: $NETWORK"
docker volume inspect "$DATA_VOLUME" >/dev/null || die "Worker data volume does not exist: $DATA_VOLUME"

source_container="${3:-}"
if [ -z "$source_container" ]; then
  source_container="$(select_default_source)" || die "could not resolve an active source; specify SOURCE_CONTAINER"
fi
require_name SOURCE_CONTAINER "$source_container"
new_temp_file
source_env="$TEMP_FILE"
capture_container_env "$source_container" "$source_env" || die "could not read source runtime environment"

mount_args=(--mount "type=volume,source=$DATA_VOLUME,target=/app/data")
mount_rows=("volume|$DATA_VOLUME|/app/data|true")
case "$DEPENDENCY_MODE" in
  local) ;;
  external)
    external_contract="$SCRIPT_DIR/sub2api-external-runtime-contract.sh"
    [ -r "$external_contract" ] && [ ! -L "$external_contract" ] || die "external runtime contract helper is missing or unsafe"
    # shellcheck source=sub2api-external-runtime-contract.sh
    . "$external_contract"
    load_external_runtime_env
    validate_external_ca_file
    reject_gateway_state_file "$EXTERNAL_CA_FILE"
    for ca_target in "$CONTAINER_PG_CA_PATH" "$CONTAINER_REDIS_CA_PATH"; do
      mount_args+=(--mount "type=bind,source=$EXTERNAL_CA_FILE,target=$ca_target,readonly")
      mount_rows+=("bind|$EXTERNAL_CA_FILE|$ca_target|false")
    done ;;
  *) die "SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE must be local or external" ;;
esac

if [ -n "$HEALTH_TOKEN_FILE" ]; then
  validate_canonical_file_path SUB2API_INTERNAL_HEALTH_TOKEN_FILE "$HEALTH_TOKEN_FILE"
  reject_gateway_state_file "$HEALTH_TOKEN_FILE"
  [ "$(stat -c '%u:%g:%a' -- "$HEALTH_TOKEN_FILE")" = '1000:1000:600' ] || die "health token must be UID/GID 1000, mode 0600"
  mount_args+=(--mount "type=bind,source=$HEALTH_TOKEN_FILE,target=$TOKEN_PATH,readonly")
  mount_rows+=("bind|$HEALTH_TOKEN_FILE|$TOKEN_PATH|false")
fi
if [ -n "$WORKER_BACKGROUND_FILE" ]; then
  validate_canonical_file_path SUB2API_WORKER_BACKGROUND_STATE_FILE "$WORKER_BACKGROUND_FILE"
  reject_gateway_state_file "$WORKER_BACKGROUND_FILE"
  [ "$(stat -c '%u:%g:%a' -- "$WORKER_BACKGROUND_FILE")" = '0:0:644' ] || die "Worker background state must be root:root mode 0644"
  [ -z "$HEALTH_TOKEN_FILE" ] || [ ! "$WORKER_BACKGROUND_FILE" -ef "$HEALTH_TOKEN_FILE" ] || die "Worker state and token must be distinct files"
  mount_args+=(--mount "type=bind,source=$WORKER_BACKGROUND_FILE,target=$BACKGROUND_PATH,readonly")
  mount_rows+=("bind|$WORKER_BACKGROUND_FILE|$BACKGROUND_PATH|false")
fi

new_temp_file
runtime_env="$TEMP_FILE"
operation_id="${runtime_env##*/}-$$"
while IFS= read -r line; do
  if gateway_only_env_key "${line%%=*}"; then continue; fi
  case "${line%%=*}" in
    DATABASE_MAX_OPEN_CONNS|DATABASE_MAX_IDLE_CONNS|DATABASE_CONN_MAX_LIFETIME_MINUTES|DATABASE_CONN_MAX_IDLE_TIME_MINUTES|REDIS_POOL_SIZE|REDIS_MIN_IDLE_CONNS) continue ;;
    SUB2API_PROCESS_MODE|SUB2API_NO_SUPERVISOR|SUB2API_WORKER_HEALTH_ADDR|SERVER_WORKER_HEALTH_ADDR|SUB2API_TRAFFIC_STATE_FILE|SUB2API_BACKGROUND_STATE_FILE|SUB2API_INTERNAL_HEALTH_TOKEN_FILE) continue ;;
    DATABASE_HOST|DATABASE_PORT|DATABASE_USER|DATABASE_PASSWORD|DATABASE_DBNAME|DATABASE_SSLMODE|REDIS_HOST|REDIS_PORT|REDIS_USERNAME|REDIS_PASSWORD|REDIS_DB|REDIS_ENABLE_TLS|PGSSLROOTCERT)
      [ "$DEPENDENCY_MODE" != external ] || continue ;;
  esac
  printf '%s\n' "$line" >>"$runtime_env"
done <"$source_env"
[ "$DEPENDENCY_MODE" != external ] || write_external_overrides "$runtime_env"
for key in "${POOL_OVERRIDE_KEYS[@]}"; do
  printf '%s=%s\n' "$key" "${!key}" >>"$runtime_env"
done
printf 'SUB2API_NO_SUPERVISOR=1\n' >>"$runtime_env"
printf 'SUB2API_PROCESS_MODE=worker\nSUB2API_WORKER_HEALTH_ADDR=%s\n' "$WORKER_HEALTH_ADDR" >>"$runtime_env"
[ -z "$HEALTH_TOKEN_FILE" ] || printf 'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=%s\n' "$TOKEN_PATH" >>"$runtime_env"
[ -z "$WORKER_BACKGROUND_FILE" ] || printf 'SUB2API_BACKGROUND_STATE_FILE=%s\n' "$BACKGROUND_PATH" >>"$runtime_env"

if [ -n "$old_id" ]; then
  old_running="$(inspect "$old_id" '{{.State.Running}}')"
  old_restart="$(inspect "$old_id" '{{.HostConfig.RestartPolicy.Name}} {{.HostConfig.RestartPolicy.MaximumRetryCount}}')"
  case "$old_running" in true|false) ;; *) die "could not determine previous Worker running state" ;; esac
  case "$old_restart" in
    'no 0'|'always 0'|'unless-stopped 0'|'on-failure 0') old_restart="${old_restart% *}" ;;
    'on-failure '*) [[ "${old_restart#* }" =~ ^[1-9][0-9]*$ ]] || die "could not determine previous Worker restart policy"
      old_restart="on-failure:${old_restart#* }" ;;
    *) die "could not determine previous Worker restart policy" ;;
  esac
fi

rollback_armed=true
if [ -n "$old_id" ]; then
  stop_worker "$old_id" || die "previous Worker was not confirmed stopped; no replacement was started"
  docker rename "$old_id" "$ROLLBACK_NAME" || die "could not retain the previous Worker for rollback"
fi
health_cmd="wget -Y off -q -T 5 -O /dev/null http://${WORKER_HEALTH_ADDR}/internal/readyz"
candidate="$(docker create --name "$WORKER_CONTAINER" --network "$NETWORK" --env-file "$runtime_env" \
  --label "com.sub2api.worker-release=$operation_id" "${mount_args[@]}" --stop-timeout 45 --restart unless-stopped \
  --health-cmd "$health_cmd" --health-interval 15s --health-timeout 5s --health-start-period 15s --health-retries 3 \
  "$image_id" /app/sub2api --mode=worker)" || die "could not create replacement Worker"
[[ "$candidate" =~ ^[0-9a-f]{64}$ ]] || die "could not identify replacement Worker"
new_temp_file
candidate_env="$TEMP_FILE"
expected_mounts="$(printf '%s\n' "${mount_rows[@]}" | LC_ALL=C sort)"
verify_new_worker "$candidate" "$candidate_env" "$expected_mounts" || die "replacement Worker runtime configuration did not match"
docker start "$candidate" >/dev/null || die "could not start replacement Worker"
[ "$(inspect "$candidate" '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}')" = "$NETWORK" ] \
  || die "started Worker is not attached exclusively to $NETWORK"
wait_ready "$candidate" "$WORKER_HEALTH_ADDR" || die "replacement Worker did not become healthy and ready"
rollback_armed=false
if [ -n "$old_id" ]; then
  docker rm "$old_id" >/dev/null || die "new Worker is healthy; could not remove stopped rollback container $ROLLBACK_NAME"
fi
log "verified container=$WORKER_CONTAINER image=$image_id source=$source_container ready=true"
