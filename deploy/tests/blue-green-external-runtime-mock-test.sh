#!/usr/bin/env bash

set -Eeuo pipefail

TEST_DIR="$(cd "$(dirname "$0")" && pwd)"
DEPLOY_DIR="$(cd "$TEST_DIR/.." && pwd)"
SCRIPT="$DEPLOY_DIR/sub2api-blue-green-release.sh"
TEST_ROOT="$(mktemp -d /tmp/sub2api-blue-green-external-mock.XXXXXX)"
FAKE_BIN="$TEST_ROOT/bin"
STATE_ROOT="$TEST_ROOT/state"
APP_DIR="$TEST_ROOT/app"
CALLS="$TEST_ROOT/calls.log"
OUTPUT="$TEST_ROOT/output.log"
RUNTIME_ENV="$TEST_ROOT/external.env"
CA_FILE="$TEST_ROOT/ca.crt"
RUNTIME_STATE_DIR="$TEST_ROOT/runtime"
TRAFFIC_STATE_FILE="$RUNTIME_STATE_DIR/traffic-state"
BACKGROUND_STATE_DIR="$RUNTIME_STATE_DIR/background"
BACKGROUND_STATE_FILE="$BACKGROUND_STATE_DIR/sub2api-green"
HEALTH_TOKEN_FILE="$TEST_ROOT/health-token"
PRESERVED_PANEL_URL='http://172.17.0.1:8788'
PANEL_TOKEN_CONTAINER_PATH='/run/sub2api-runtime/health-token'
APPROVED_URL_ALLOWLIST_HOSTS='api.openai.com,api.anthropic.com,api.kimi.com,api.moonshot.ai,api.moonshot.cn,open.bigmodel.cn,api.minimaxi.com,api.minimax.io,opencode.ai,generativelanguage.googleapis.com,cloudcode-pa.googleapis.com,*.openai.azure.com,100.121.157.55:18000'
CADDY_STARTUP_FILE="$TEST_ROOT/caddy-startup.Caddyfile"
CADDY_ACTIVE_FILE="$TEST_ROOT/caddy-active.json"
CADDY_CANDIDATE_FILE="$TEST_ROOT/caddy-candidate.Caddyfile"
ROUTE_VERIFIER="$TEST_ROOT/verify-image-route-contract"
NSENTER_FAIL_MARKER="$TEST_ROOT/nsenter-fail-once.marker"
UPSCALE_HELPER_CALLS="$TEST_ROOT/image-upscale-helper-calls.log"
BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF='vault://secret/data/test/sub2api-batch-image#access_key_id'
BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF='vault://secret/data/test/sub2api-batch-image#secret_access_key'
BATCH_IMAGE_DELIVERY_COS_SOCKET='/run/sub2api-upscale-vault/public.sock'

cleanup() {
  local result=$?
  if [ "$result" != 0 ] && [ -f "$OUTPUT" ]; then
    tail -n 40 "$OUTPUT" >&2
  fi
  rm -rf "$TEST_ROOT"
}
trap cleanup EXIT

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_contains() {
  if ! grep -Fq -- "$2" "$1"; then
    sed -n '1,160p' "$1" >&2
    fail "expected required content was absent: $2"
  fi
}

assert_not_contains() {
  if grep -Fq -- "$2" "$1"; then
    fail "forbidden content was present"
  fi
}

assert_not_line() {
  if grep -Fxq -- "$2" "$1"; then
    fail "forbidden exact line was present"
  fi
}

state_path() {
  printf '%s/%s\n' "$STATE_ROOT" "$1"
}

make_state() {
  local name="$1"
  local image="$2"
  local running="$3"
  local restart="$4"
  local env_file="$5"
  local mounts_file="$6"
  local path
  path="$(state_path "$name")"
  mkdir -p "$path"
  {
    printf 'image=%s\n' "$image"
    printf 'running=%s\n' "$running"
    printf 'restart=%s\n' "$restart"
    printf 'network=%s\n' sub2api_default
  } >"$path/meta"
  printf '%s\n' sub2api_default >"$path/networks"
  cp "$env_file" "$path/env"
  cp "$mounts_file" "$path/mounts"
}

mkdir -p "$FAKE_BIN" "$STATE_ROOT" "$APP_DIR/scripts" "$BACKGROUND_STATE_DIR"
printf 'reverse_proxy sub2api-green:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_ACTIVE_FILE"
printf '#!/usr/bin/env bash\nexit 0\n' >"$APP_DIR/scripts/backup.sh"
printf '#!/usr/bin/env bash\nexit 0\n' >"$APP_DIR/scripts/sub2api-drain-monitor.sh"
cat >"$APP_DIR/scripts/sub2api-image-upscale-vault-container.sh" <<'EOF'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >>"$FAKE_IMAGE_UPSCALE_HELPER_CALLS"
[ "${FAKE_IMAGE_UPSCALE_HELPER_FAIL:-false}" != true ]
EOF
chmod +x "$APP_DIR/scripts/backup.sh" "$APP_DIR/scripts/sub2api-drain-monitor.sh" \
  "$APP_DIR/scripts/sub2api-image-upscale-vault-container.sh"
: >"$UPSCALE_HELPER_CALLS"
cat >"$ROUTE_VERIFIER" <<'EOF'
#!/usr/bin/env bash
cat >/dev/null
EOF
chmod +x "$ROUTE_VERIFIER"

# Run the actual container shell command with only the selected client in PATH.
for client in curl wget busybox; do
  mkdir "$TEST_ROOT/$client"
  cat >"$TEST_ROOT/$client/$client" <<'EOF'
#!/bin/sh
set -eu
status="${FAKE_PAYMENT_STATUS:-200}"
case "${0##*/}" in
  curl)
    case " $* " in *' --noproxy *'*' --max-time '*) ;; *) exit 80 ;; esac
    case "$*" in *'%{stderr}HTTP %{http_code}'*) ;; *) exit 81 ;; esac
    printf 'HTTP %s\n' "$status" >&2
    ;;
  wget|busybox)
    [ "${0##*/}" != busybox ] || [ "$1" = wget ] || exit 82
    case " $* " in *' -Y off'*' -S'*' -T '*) ;; *) exit 83 ;; esac
    printf '  HTTP/1.1 %s mock response\r\n' "$status" >&2
    ;;
esac
printf 'client %s\n' "${0##*/}" >>"$FAKE_DOCKER_CALLS"
printf 'sensitive-diagnostic-must-not-leak\n' >&2
if [ -f "$TEST_ROOT_MOCK/transient" ]; then
  /bin/rm "$TEST_ROOT_MOCK/transient"
  printf '%s\n' '{"enabled":true,"ready":false,"state":"unavailable_vault","reason":"vault_agent_not_loaded"}'
elif [ -n "${FAKE_PAYMENT_BODY+x}" ]; then
  printf '%s' "$FAKE_PAYMENT_BODY"
else
  printf '%s\n' '{"enabled":true,"ready":true,"state":"ready"}'
fi
exit "${FAKE_PAYMENT_EXIT:-0}"
EOF
  chmod +x "$TEST_ROOT/$client/$client"
done

cat >"$FAKE_BIN/docker" <<'EOF'
#!/usr/bin/env bash
set -Eeuo pipefail

printf '%s\n' "$*" >>"$FAKE_DOCKER_CALLS"
state_root="$FAKE_DOCKER_STATE"

path_for() {
  printf '%s/%s\n' "$state_root" "$1"
}

meta() {
  sed -n "s/^$2=//p" "$(path_for "$1")/meta" | tail -n 1
}

set_meta() {
  local file
  file="$(path_for "$1")/meta"
  sed -i.bak "s|^$2=.*|$2=$3|" "$file"
  rm -f "$file.bak"
}

record_mount() {
  local mount="$1"
  local output="$2"
  local type="" source="" target="" rw=true token key value
  while IFS= read -r token; do
    case "$token" in
      readonly) rw=false ;;
      *=*)
        key="${token%%=*}"
        value="${token#*=}"
        case "$key" in
          type) type="$value" ;;
          source) source="$value" ;;
          target) target="$value" ;;
        esac
        ;;
    esac
  done < <(printf '%s\n' "$mount" | tr ',' '\n')
  printf '%s|%s|%s|%s\n' "$type" "$source" "$target" "$rw" >>"$output"
}

create_container() {
  local running="$1"
  shift
  local name="" network="" env_file="" restart=no image="" argument
  local mount_file
  rm -f "$TEST_ROOT_MOCK/mounts"
  while [ "$#" -gt 0 ]; do
    argument="$1"
    case "$argument" in
      -d) ;;
      --name) name="$2"; shift ;;
      --network) network="$2"; shift ;;
      --env-file) env_file="$2"; shift ;;
      --restart) restart="$2"; shift ;;
      --mount)
        mount_file="$TEST_ROOT_MOCK/mounts"
        printf '%s\n' "$2" >>"$mount_file"
        shift
        ;;
      --*) ;;
      *) image="$argument" ;;
    esac
    shift
  done
  [ -n "$name" ] && [ -n "$network" ] && [ -n "$env_file" ] && [ -n "$image" ] || exit 64
  if [ "${FAKE_DOCKER_FAIL_CREATE:-false}" = true ]; then
    exit 73
  fi
  mkdir -p "$(path_for "$name")"
  {
    printf 'image=%s\n' "$image"
    printf 'running=%s\n' "$running"
    printf 'restart=%s\n' "$restart"
    printf 'network=%s\n' "$network"
  } >"$(path_for "$name")/meta"
  printf '%s\n' "$network" >"$(path_for "$name")/networks"
  cp "$env_file" "$(path_for "$name")/env"
  : >"$(path_for "$name")/mounts"
  if [ -f "$TEST_ROOT_MOCK/mounts" ]; then
    while IFS= read -r argument; do
      record_mount "$argument" "$(path_for "$name")/mounts"
    done <"$TEST_ROOT_MOCK/mounts"
    rm -f "$TEST_ROOT_MOCK/mounts"
  fi
}

command_name="$1"
shift
case "$command_name" in
  inspect)
    format=""
    if [ "$#" -ge 3 ] && { [ "$1" = -f ] || [ "$1" = --format ]; }; then
      format="$2"
      name="$3"
    else
      name="$1"
      if [ "$#" -ge 3 ] && { [ "$2" = -f ] || [ "$2" = --format ]; }; then
        format="$3"
      fi
    fi
    [ -d "$(path_for "$name")" ] || exit 1
    [ -n "$format" ] || exit 0
    case "$format" in
      *'json .Config.Env'*) python3 -c 'import json,sys;print(json.dumps(sys.stdin.read().splitlines()))' <"$(path_for "$name")/env" ;;
      *Config.Env*) cat "$(path_for "$name")/env" ;;
      *Config.Image*) meta "$name" image ;;
      *HostConfig.RestartPolicy.Name*) meta "$name" restart ;;
      *State.Status*State.Health*) printf '%s %s\n' "$(meta "$name" status)" "$(meta "$name" health)" ;;
      *State.Running*) meta "$name" running ;;
      *State.Pid*) printf '4242\n' ;;
      *State.Health*)
        if [ "$(meta "$name" running)" = true ]; then printf 'healthy\n'; else printf 'created\n'; fi
        ;;
      *NetworkSettings.Networks*) cat "$(path_for "$name")/networks" ;;
      *Mounts*) cat "$(path_for "$name")/mounts" ;;
      *) exit 65 ;;
    esac
    ;;
  network|volume)
    [ "$1" = inspect ] || exit 66
    ;;
  pull)
    ;;
  create)
    create_container false "$@"
    ;;
  run)
    create_container true "$@"
    ;;
  update)
    [ "$1" = --restart ] || exit 67
    set_meta "$3" restart "$2"
    ;;
  start)
    set_meta "$1" running true
    ;;
  rm)
    [ "$1" != -f ] || shift
    rm -rf "$(path_for "$1")"
    ;;
  exec)
    [ "${FAKE_DOCKER_CADDY_FLOW:-false}" = true ] || exit 1
    while [ "${1:-}" = -e ]; do
      export "$2"
      shift 2
    done
    name="$1"
    shift
    if [ "$name" != sub2api-caddy ]; then
      if [[ "$*" == *'/internal/unified-payment-readiness'* ]]; then
        [ "$1" = sh ] && [ "$2" = -c ] || exit 84
        [[ "$*" == *'http://127.0.0.1:8080/internal/unified-payment-readiness'* ]] || exit 85
        [[ "$*" != *'--header'* && "$*" != *' -H '* ]] || exit 86
        printf 'probe %s\n' "$name" >>"$FAKE_DOCKER_CALLS"
        shift
        PATH="$TEST_ROOT_MOCK/${FAKE_PAYMENT_CLIENT:-curl}" exec /bin/sh "$@"
      fi
      exit 0
    fi
    case "${1:-}" in
      caddy)
        case "${2:-}" in
          validate) exit 0 ;;
          adapt) printf '{}\n' ;;
          reload)
            cp "$FAKE_CADDY_CANDIDATE_FILE" "$FAKE_CADDY_ACTIVE_FILE"
            [ "${FAKE_CADDY_RELOAD_FAIL_AFTER_APPLY:-false}" != true ] || exit 74
            exit 0
            ;;
          *) exit 69 ;;
        esac
        ;;
      sh)
        if [ -z "${CADDY_CHECK_TEXT:-}" ] && [[ "$*" == *2019/config* ]]; then
          cat "$FAKE_CADDY_ACTIVE_FILE"
        elif [ -n "${CADDY_CHECK_PATH:-}" ]; then
          grep -qF "$CADDY_CHECK_TEXT" "$FAKE_CADDY_STARTUP_FILE"
        else
          grep -qF "$CADDY_CHECK_TEXT" "$FAKE_CADDY_ACTIVE_FILE"
        fi
        ;;
      *) exit 70 ;;
    esac
    ;;
  cp)
    [ "${FAKE_DOCKER_CADDY_FLOW:-false}" = true ] || exit 0
    cp "$1" "$FAKE_CADDY_CANDIDATE_FILE"
    ;;
  logs)
    ;;
  *)
    exit 68
    ;;
esac
EOF
chmod +x "$FAKE_BIN/docker"

cat >"$FAKE_BIN/stat" <<'EOF'
#!/usr/bin/env bash
[ "$1" = -c ] || exit 1
case "$2" in
  %u:%g:%a)
    if [ "$3" = "$TEST_ROOT_MOCK/probe-key" ]; then printf '0:0:600\n'; else printf '0:0:750\n'; fi
    ;;
  %u:%a)
    printf '%s:600\n' "$(id -u)"
    ;;
  %u)
    if [ "$3" = "$FAKE_HEALTH_TOKEN_FILE" ]; then printf '1000\n'; else printf '0\n'; fi
    ;;
  %g)
    if [ "$3" = "$FAKE_HEALTH_TOKEN_FILE" ]; then printf '1000\n'; else printf '0\n'; fi
    ;;
  %a)
    case "$3" in
      "$FAKE_RUNTIME_ENV"|"$FAKE_HEALTH_TOKEN_FILE") printf '600\n' ;;
      "$FAKE_TRAFFIC_STATE_FILE"|"$FAKE_BACKGROUND_STATE_FILE") printf '644\n' ;;
      *) printf '%s\n' "$FAKE_CA_MODE" ;;
    esac
    ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$FAKE_BIN/stat"

cat >"$FAKE_BIN/realpath" <<'EOF'
#!/usr/bin/env bash
[ "$1" = -e ] && [ "$2" = -- ] || exit 1
if [ "$FAKE_REALPATH_DRIFT" = true ] && [ "$3" = "$FAKE_CA_FILE" ]; then
  printf '%s.drift\n' "$3"
else
  printf '%s\n' "$3"
fi
EOF
chmod +x "$FAKE_BIN/realpath"

cat >"$FAKE_BIN/date" <<'EOF'
#!/usr/bin/env bash
printf '2026-08-28T00:00:00+00:00\n'
EOF
chmod +x "$FAKE_BIN/date"

cat >"$FAKE_BIN/id" <<'EOF'
#!/usr/bin/env bash
[ "${1:-}" = -u ] || exit 64
printf '0\n'
EOF
chmod +x "$FAKE_BIN/id"

cat >"$FAKE_BIN/nsenter" <<'EOF'
#!/usr/bin/env bash
if [ "${FAKE_DOCKER_CADDY_FLOW:-false}" = true ] \
  && [ "${FAKE_NSENTER_FAIL_RO_ALWAYS:-false}" = true ] \
  && printf '%s\n' "$*" | grep -qF 'remount,ro,bind'; then
  exit 72
fi
if [ "${FAKE_DOCKER_CADDY_FLOW:-false}" = true ] \
  && [ "${FAKE_NSENTER_FAIL_RO_ONCE:-false}" = true ] \
  && printf '%s\n' "$*" | grep -qF 'remount,ro,bind' \
  && [ ! -e "$FAKE_NSENTER_FAIL_MARKER" ]; then
  : >"$FAKE_NSENTER_FAIL_MARKER"
  exit 71
fi
exit 0
EOF
chmod +x "$FAKE_BIN/nsenter"

printf '%s\n' \
  'DATABASE_HOST=db.example.test' \
  'DATABASE_PORT=5432' \
  'DATABASE_USER=sub2api' \
  'DATABASE_PASSWORD=external-secret-not-for-logs' \
  'DATABASE_DBNAME=sub2api' \
  'DATABASE_SSLMODE=verify-full' \
  'REDIS_HOST=redis.example.test' \
  'REDIS_PORT=6380' \
  'REDIS_USERNAME=sub2api' \
  'REDIS_PASSWORD=redis-secret-not-for-logs' \
  'REDIS_DB=0' \
  'REDIS_ENABLE_TLS=true' >"$RUNTIME_ENV"
chmod 600 "$RUNTIME_ENV"
printf 'test-ca\n' >"$CA_FILE"
chmod 644 "$CA_FILE"
printf 'accepting\n' >"$TRAFFIC_STATE_FILE"
printf 'standby\n' >"$BACKGROUND_STATE_FILE"
printf 'test-health-token\n' >"$HEALTH_TOKEN_FILE"
chmod 644 "$TRAFFIC_STATE_FILE" "$BACKGROUND_STATE_FILE"
chmod 600 "$HEALTH_TOKEN_FILE"

old_env="$TEST_ROOT/old.env"
old_mounts="$TEST_ROOT/old.mounts"
printf '%s\n' \
  'DATABASE_HOST=postgres' \
  'DATABASE_PORT=5432' \
  'DATABASE_USER=sub2api' \
  'DATABASE_PASSWORD=legacy-secret-not-for-logs' \
  'DATABASE_DBNAME=sub2api' \
  'DATABASE_SSLMODE=disable' \
  'REDIS_HOST=redis' \
  'REDIS_PORT=6379' \
  'REDIS_USERNAME=' \
  'REDIS_PASSWORD=legacy-redis-secret-not-for-logs' \
  'REDIS_DB=0' \
  'REDIS_ENABLE_TLS=false' \
  'SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state' \
  'SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state' \
  'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token' \
  'SERVER_MAX_REQUEST_BODY_SIZE=268435456' \
  'GATEWAY_MAX_BODY_SIZE=268435456' \
  'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=100000000' \
  "CODEX_TURN_STATE_PANEL_URL=$PRESERVED_PANEL_URL" \
  "CODEX_TURN_STATE_PANEL_TOKEN_FILE=$PANEL_TOKEN_CONTAINER_PATH" \
  'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false' \
  'SECURITY_URL_ALLOWLIST_ENABLED=false' \
  'SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=false' \
  'SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=false' \
  'SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS=api.openai.com' \
  'BATCH_IMAGE_DELIVERY_ENABLED=false' \
  'UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64=legacy-private-key-must-be-removed' \
  'UNRELATED_SETTING=preserved' >"$old_env"
printf '%s\n' 'volume|sub2api_sub2api_data|/app/data|true' >"$old_mounts"
make_state sub2api sub2api:old true unless-stopped "$old_env" "$old_mounts"
make_state sub2api-caddy caddy:old true unless-stopped "$old_env" "$old_mounts"
make_state sub2api-upscale-vault sub2api:prebuilt-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa true unless-stopped "$old_env" "$old_mounts"

pool_keys=(DATABASE_MAX_OPEN_CONNS DATABASE_MAX_IDLE_CONNS DATABASE_CONN_MAX_LIFETIME_MINUTES
  DATABASE_CONN_MAX_IDLE_TIME_MINUTES REDIS_POOL_SIZE REDIS_MIN_IDLE_CONNS)
unset "${pool_keys[@]}"
assert_pool_env() {
  local file="$1" key
  shift
  for key in "${pool_keys[@]}"; do
    [ "$(grep "^${key}=" "$file")" = "$key=$1" ] || fail "missing, duplicate or incorrect $key"
    shift
  done
}

run_helper() {
  env \
    PATH="$FAKE_BIN:$PATH" \
    FAKE_DOCKER_CALLS="$CALLS" \
    FAKE_DOCKER_STATE="$STATE_ROOT" \
    FAKE_RUNTIME_ENV="$RUNTIME_ENV" \
    FAKE_CA_FILE="$CA_FILE" \
    FAKE_TRAFFIC_STATE_FILE="$TRAFFIC_STATE_FILE" \
    FAKE_BACKGROUND_STATE_FILE="$BACKGROUND_STATE_FILE" \
    FAKE_HEALTH_TOKEN_FILE="$HEALTH_TOKEN_FILE" \
    TEST_ROOT_MOCK="$TEST_ROOT" \
    FAKE_DOCKER_FAIL_CREATE="${FAKE_DOCKER_FAIL_CREATE:-false}" \
    FAKE_DOCKER_CADDY_FLOW="${FAKE_DOCKER_CADDY_FLOW:-false}" \
    FAKE_CADDY_RELOAD_FAIL_AFTER_APPLY="${FAKE_CADDY_RELOAD_FAIL_AFTER_APPLY:-false}" \
    FAKE_CADDY_STARTUP_FILE="$CADDY_STARTUP_FILE" \
    FAKE_CADDY_ACTIVE_FILE="$CADDY_ACTIVE_FILE" \
    FAKE_CADDY_CANDIDATE_FILE="$CADDY_CANDIDATE_FILE" \
    SUB2API_IMAGE_ROUTE_CONTRACT_VERIFIER="$ROUTE_VERIFIER" \
    FAKE_NSENTER_FAIL_RO_ONCE="${FAKE_NSENTER_FAIL_RO_ONCE:-false}" \
    FAKE_NSENTER_FAIL_MARKER="$NSENTER_FAIL_MARKER" \
    FAKE_IMAGE_UPSCALE_HELPER_CALLS="$UPSCALE_HELPER_CALLS" \
    FAKE_IMAGE_UPSCALE_HELPER_FAIL="${FAKE_IMAGE_UPSCALE_HELPER_FAIL:-false}" \
    FAKE_CA_MODE="${FAKE_CA_MODE:-644}" \
    FAKE_REALPATH_DRIFT="${FAKE_REALPATH_DRIFT:-false}" \
    APP_DIR="$APP_DIR" \
    OLD_CONTAINER="${HELPER_OLD_CONTAINER:-sub2api}" \
    NEW_CONTAINER="${HELPER_NEW_CONTAINER:-sub2api-green}" \
    NEW_IMAGE="${HELPER_NEW_IMAGE:-sub2api:new}" \
    SUB2API_RUNTIME_GUARD_NETWORK=sub2api_default \
    SUB2API_RUNTIME_GUARD_DATA_VOLUME=sub2api_sub2api_data \
    SUB2API_CADDY_CONTAINER=sub2api-caddy \
    CADDYFILE="$APP_DIR/Caddyfile" \
    CADDY_CONFIG_PATH="$CADDY_STARTUP_FILE" \
    SUB2API_CADDY_STARTUP_HOST_PATH="$CADDY_STARTUP_FILE" \
    DRAIN_LOG_FILE="$TEST_ROOT/drain.log" \
    DRAIN_NOHUP_FILE="$TEST_ROOT/drain.nohup" \
    DRAIN_PID_FILE="$TEST_ROOT/drain.pid" \
    SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE="${MODE:-external}" \
    SUB2API_EXTERNAL_RUNTIME_ENV_FILE="$RUNTIME_ENV" \
    SUB2API_EXTERNAL_CA_FILE="$CA_FILE" \
    SUB2API_TRAFFIC_STATE_FILE_HOST="$TRAFFIC_STATE_FILE" \
    SUB2API_BACKGROUND_STATE_DIR_HOST="$BACKGROUND_STATE_DIR" \
    SUB2API_INTERNAL_HEALTH_TOKEN_FILE="$HEALTH_TOKEN_FILE" \
    SUB2API_DUAL_NODE_RUNTIME_ENABLED="${DUAL_NODE_RUNTIME_ENABLED:-true}" \
    SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE="${RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE:-preserve}" \
    SUB2API_RELEASE_FIXED_EGRESS_PRESERVE_SOURCE_CONTAINER="${PRESERVE_SOURCE_CONTAINER:-}" \
    SUB2API_RELEASE_REQUEST_BODY_CONTRACT_ENFORCED="${REQUEST_BODY_CONTRACT_ENFORCED:-true}" \
    SUB2API_RELEASE_ROUTE_CONTRACT_WARN_ONLY="${ROUTE_CONTRACT_WARN_ONLY:-false}" \
    SUB2API_SERVER_WRAPPER_OWNS_CADDY_RECOVERY="${SERVER_WRAPPER_OWNS_CADDY_RECOVERY:-false}" \
    SUB2API_CADDY_SWITCH_RECOVERY_ACTION="${CADDY_SWITCH_RECOVERY_ACTION:-normal}" \
    ALLOW_ISOLATED_OLD_CONTAINER="${ALLOW_ISOLATED_OLD_CONTAINER:-false}" \
    REMOVE_EXISTING_NEW_CONTAINER="${REMOVE_EXISTING_NEW_CONTAINER:-true}" \
    RUN_BACKUP=false \
    PULL_IMAGE=false \
    PRECREATE_ONLY="${PRECREATE_ONLY:-false}" \
    VALIDATE_EXTERNAL_RUNTIME_ONLY="${VALIDATE_EXTERNAL_RUNTIME_ONLY:-false}" \
    HEALTH_ATTEMPTS=1 \
    HEALTH_INTERVAL_SECONDS=1 \
    /bin/bash "$SCRIPT"
}

payment_profile() {
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=true
  export UNIFIED_PAYMENT_PAYMENT_METHODS=alipay,wechat_pay
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=sandbox
  export UNIFIED_PAYMENT_ORGANIZATION_ID=84fc3e66-e959-4bc8-8d78-6f8c3d3483fb
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.sandbox
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.sandbox.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.sandbox.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","sub2.webhook.sandbox.v999":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA8="}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  export SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS=1
  export SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS=1
}

if [ "${1:-}" = --phase4-worker ]; then
  source_env="$(state_path sub2api)/env"
  target_env="$(state_path sub2api-green)/env"
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  assert_not_contains "$target_env" 'SUB2API_PROCESS_MODE='
  [ "$(grep '^SUB2API_NO_SUPERVISOR=' "$target_env")" = 'SUB2API_NO_SUPERVISOR=1' ] || fail 'supervisor must be disabled on the candidate'
  printf 'SUB2API_NO_SUPERVISOR=0\n' >>"$source_env"
  printf 'SUB2API_PROCESS_MODE=gateway\n' >>"$source_env"
  if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'external reuse accepted different process mode'; fi
  rm -rf "$(state_path sub2api-green)"
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  assert_contains "$target_env" 'SUB2API_PROCESS_MODE=gateway'
  [ "$(grep '^SUB2API_NO_SUPERVISOR=' "$target_env")" = 'SUB2API_NO_SUPERVISOR=1' ] || fail 'inherited supervisor override was not replaced'
  [ "$(grep -c '^SUB2API_PROCESS_MODE=' "$target_env")" = 1 ] || fail 'process mode was duplicated'

  printf 'SUB2API_PROCESS_MODE=gateway\n' >>"$source_env"
  for mode in preserve worker invalid; do
    : >"$CALLS"
    if SUB2API_RELEASE_PROCESS_MODE="$mode" PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
      fail "blue-green accepted $mode with a duplicate source role"
    fi
    assert_not_contains "$CALLS" 'create '
    assert_not_contains "$CALLS" 'start '
  done
  rm -rf "$(state_path sub2api-green)"
  SUB2API_RELEASE_PROCESS_MODE=all PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  [ "$(grep '^SUB2API_PROCESS_MODE=' "$target_env")" = 'SUB2API_PROCESS_MODE=all' ] \
    || fail 'all did not replace the duplicate source entries'

  for role in worker invalid; do
    cp "$old_env" "$source_env"
    printf 'SUB2API_PROCESS_MODE=%s\n' "$role" >>"$source_env"
    : >"$CALLS"
    if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail "preserve accepted $role"; fi
    assert_not_contains "$CALLS" 'create '
  done
  cp "$old_env" "$source_env"

  : >"$CALLS"
  SUB2API_RELEASE_PROCESS_MODE=gateway VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1
  [ ! -s "$CALLS" ] || fail 'validation-only touched Docker'
  rm -rf "$(state_path sub2api-green)"
  SUB2API_RELEASE_PROCESS_MODE=gateway PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  assert_contains "$target_env" 'SUB2API_PROCESS_MODE=gateway'

  printf 'SUB2API_PROCESS_MODE=gateway\n' >>"$source_env"
  for issue in missing unhealthy paused wrong-role duplicate; do
    rm -rf "$(state_path sub2api-worker)"
    if [ "$issue" != missing ]; then
      make_state sub2api-worker sub2api:worker true unless-stopped "$old_env" "$old_mounts"
      worker_dir="$(state_path sub2api-worker)"
      case "$issue" in
        unhealthy) printf 'status=running\nhealth=unhealthy\n' >>"$worker_dir/meta" ;;
        paused) printf 'status=paused\nhealth=healthy\n' >>"$worker_dir/meta" ;;
        *) printf 'status=running\nhealth=healthy\n' >>"$worker_dir/meta" ;;
      esac
      case "$issue" in
        wrong-role) printf 'SUB2API_PROCESS_MODE=gateway\n' >>"$worker_dir/env" ;;
        duplicate) printf 'SUB2API_PROCESS_MODE=worker\nSUB2API_PROCESS_MODE=worker\n' >>"$worker_dir/env" ;;
        *) printf 'SUB2API_PROCESS_MODE=worker\n' >>"$worker_dir/env" ;;
      esac
    fi
    : >"$CALLS"
    if run_helper >"$OUTPUT" 2>&1; then fail "gateway accepted Worker $issue"; fi
    assert_contains "$OUTPUT" 'gateway release requires a healthy single-replica Worker'
    assert_not_contains "$CALLS" 'start '
    assert_not_contains "$CALLS" 'create '
  done
  cp "$old_env" "$worker_dir/env"
  printf 'SUB2API_PROCESS_MODE=worker\n' >>"$worker_dir/env"
  printf 'reverse_proxy sub2api:8080\n' | tee "$APP_DIR/Caddyfile" "$CADDY_STARTUP_FILE" >"$CADDY_ACTIVE_FILE"
  rm -rf "$(state_path sub2api-green)"
  : >"$CALLS"
  ( payment_profile; FAKE_DOCKER_CADDY_FLOW=true SUB2API_RELEASE_PROCESS_MODE=gateway run_helper ) >"$OUTPUT" 2>&1
  assert_contains "$CALLS" 'probe sub2api-green'
  assert_not_contains "$CALLS" 'probe sub2api-worker'
  assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
  assert_contains "$target_env" 'SUB2API_PROCESS_MODE=gateway'
  for dual in true false; do
    rm -rf "$(state_path sub2api-green)"
    MODE=local DUAL_NODE_RUNTIME_ENABLED="$dual" SUB2API_RELEASE_PROCESS_MODE=all PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
    printf 'running=true\nrestart=unless-stopped\n' >>"$(state_path sub2api-green)/meta"
    : >"$CALLS"
    if MODE=local DUAL_NODE_RUNTIME_ENABLED="$dual" SUB2API_RELEASE_PROCESS_MODE=gateway run_helper >"$OUTPUT" 2>&1; then
      fail "local reuse accepted an all container for a gateway release (dual=$dual)"
    fi
    assert_contains "$OUTPUT" 'running local target does not match'
    assert_not_contains "$CALLS" 'exec sub2api-green'
  done
  printf 'Phase4 blue-green process mode and healthy Worker gate passed.\n'
  exit 0
fi

# Run a real helper release through /health, payment readiness and the
# authenticated probe. Keep failures ahead of every live routing mutation.
(
  payment_profile
  export FAKE_DOCKER_CADDY_FLOW=true
  export SUB2API_RELEASE_REAL_REQUEST_PROBE_ENABLED=true
  export SUB2API_RELEASE_REAL_REQUEST_PROBE_SCRIPT="$TEST_ROOT/request-probe"
  export SUB2API_RELEASE_REAL_REQUEST_PROBE_KEY_FILE="$TEST_ROOT/probe-key"
  : >"$TEST_ROOT/probe-key"
  cat >"$TEST_ROOT/request-probe" <<'EOF'
#!/bin/sh
echo real-request >>"$FAKE_DOCKER_CALLS"
EOF
  chmod +x "$TEST_ROOT/request-probe"
  for setting in SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=disabled \
    SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS= \
    SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS=0 \
    SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS=1.5; do
    : >"$CALLS"
    if (export "${setting?}"; run_helper) >"$OUTPUT" 2>&1; then fail "accepted $setting"; fi
    assert_contains "$OUTPUT" "${setting%%=*}"
    [ ! -s "$CALLS" ] || fail 'invalid payment options reached Docker'
  done
  keys="$UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON"
  for bad_keys in "${keys/v999/v1}" "${keys/v1/v0}" "${keys/v1/v01}" "${keys/v999/v1000}" \
    "${keys/sandbox/live}" "${keys/8=/9=}" "${keys/,/, }" '{}'; do
    if UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON="$bad_keys" VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
      fail 'blue-green accepted invalid webhook keys'
    fi
    assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON is invalid'
  done
  set_route() {
    printf 'reverse_proxy %s:8080\n' "$1" | tee "$APP_DIR/Caddyfile" "$CADDY_STARTUP_FILE" >"$CADDY_ACTIVE_FILE"
  }
  expect_blocked() {
    : >"$CALLS"
    if run_helper >"$OUTPUT" 2>&1; then fail 'payment readiness failure did not stop release'; fi
    assert_contains "$OUTPUT" 'unified payment readiness'
    assert_not_contains "$OUTPUT" 'must-not-leak'
    assert_contains "$CALLS" 'probe sub2api-green'
    assert_not_contains "$CALLS" 'real-request'
    assert_not_contains "$CALLS" 'caddy reload'
    assert_contains "$APP_DIR/Caddyfile" "reverse_proxy $1:8080"
    cmp "$APP_DIR/Caddyfile" "$CADDY_STARTUP_FILE"
    cmp "$APP_DIR/Caddyfile" "$CADDY_ACTIVE_FILE"
    [ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] || fail 'payment failure began Caddy mutation'
  }
  set_route sub2api
  unavailable='{"enabled":true,"ready":false,"state":"unavailable_vault","reason":"vault_agent_unavailable"}'
  FAKE_PAYMENT_BODY="$unavailable" SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS=2 expect_blocked sub2api
  [ "$(grep -c '^probe sub2api-green$' "$CALLS")" = 2 ] || fail 'wrong payment attempt count'
  assert_contains "$OUTPUT" 'state=unavailable_vault reason=vault_agent_unavailable'
  for reply in '{"enabled":false,"ready":true,"state":"ready"}' \
    '{"enabled":true,"ready":true,"state":"disabled"}' \
    '{"enabled":true,"ready":false,"state":"ready"}' \
    '{"enabled":true,"ready":"true","state":"ready"}' \
    '{"enabled":1,"ready":true,"state":"ready"}' \
    '{"enabled":false,"enabled":true,"ready":true,"state":"ready"}' \
    '{"enabled":true,"ready":true,"state":"ready"} trailing-must-not-leak' \
    '{"enabled":true,"ready":false,"state":"unavailable_config","reason":"reason-must-not-leak"}' \
    '{"enabled":true,"ready":false,"state":"state-must-not-leak","reason":"reason-must-not-leak"}' \
    'html-must-not-leak' ''; do
    FAKE_PAYMENT_BODY="$reply" expect_blocked sub2api
  done
  FAKE_PAYMENT_STATUS=404 expect_blocked sub2api
  assert_contains "$OUTPUT" 'http_404'
  FAKE_PAYMENT_STATUS=204 expect_blocked sub2api
  FAKE_PAYMENT_EXIT=28 expect_blocked sub2api
  : >"$TEST_ROOT/transient"
  : >"$CALLS"
  FAKE_PAYMENT_CLIENT=wget SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS=2 run_helper >"$OUTPUT" 2>&1
  [ "$(grep -c '^client wget$' "$CALLS")" = 2 ] || fail 'transient payment failure was not retried'
  assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
  grep -E '/health|^probe |^real-request$|caddy reload' "$CALLS" | \
    awk '/\/health/ {health=NR} /^probe / {if (!health) exit 1; probe=NR} /^real-request$/ {request=NR} /caddy reload/ {reload=NR}
         END {exit !(health && probe > health && request > probe && reload > request)}' \
    || fail 'wrong health/payment/request/switch order'

  for fault in vault old-image transport ready; do
    set_route sub2api
    : >"$CALLS"
    export SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=warn
    case "$fault" in
      vault) FAKE_PAYMENT_BODY="$unavailable" run_helper >"$OUTPUT" 2>&1 ;;
      old-image) FAKE_PAYMENT_STATUS=404 FAKE_PAYMENT_EXIT=1 run_helper >"$OUTPUT" 2>&1 ;;
      transport) FAKE_PAYMENT_EXIT=28 run_helper >"$OUTPUT" 2>&1 ;;
      ready) run_helper >"$OUTPUT" 2>&1 ;;
    esac
    assert_contains "$OUTPUT" 'WARNING: unified payment readiness'
    assert_not_contains "$OUTPUT" 'must-not-leak'
    if [ "$fault" = old-image ]; then assert_contains "$OUTPUT" 'http_404'; fi
    assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
    assert_contains "$CALLS" 'real-request'
  done
  unset SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS
  set_route sub2api-release-proxy
  export SUB2API_ROUTER_PREPARE_ONLY=true SERVER_WRAPPER_OWNS_CADDY_RECOVERY=true
  FAKE_PAYMENT_BODY="$unavailable" expect_blocked sub2api-release-proxy
  : >"$CALLS"
  FAKE_PAYMENT_CLIENT=busybox run_helper >"$OUTPUT" 2>&1
  assert_contains "$CALLS" 'client busybox'
  assert_contains "$CALLS" 'real-request'
  assert_contains "$OUTPUT" 'prepared healthy standby'
  assert_not_contains "$CALLS" 'caddy reload'
  unset SUB2API_ROUTER_PREPARE_ONLY SERVER_WRAPPER_OWNS_CADDY_RECOVERY
  set_route sub2api
  FAKE_PAYMENT_STATUS=404 ROUTE_CONTRACT_WARN_ONLY=true REMOVE_EXISTING_NEW_CONTAINER=false \
    PRESERVE_SOURCE_CONTAINER=sub2api-green run_helper >"$OUTPUT" 2>&1
  assert_contains "$OUTPUT" 'WARNING: unified payment readiness'
  assert_contains "$OUTPUT" 'http_404'
  set_route sub2api-blue
  FAKE_PAYMENT_STATUS=404 ALLOW_ISOLATED_OLD_CONTAINER=true REMOVE_EXISTING_NEW_CONTAINER=false \
    HELPER_OLD_CONTAINER=sub2api-blue PRESERVE_SOURCE_CONTAINER=sub2api-green \
    run_helper >"$OUTPUT" 2>&1
  assert_contains "$OUTPUT" 'WARNING: unified payment readiness'
  assert_contains "$OUTPUT" 'http_404'
  rm -rf "$(state_path sub2api-green)"
  : >"$CALLS"
  UNIFIED_PAYMENT_ENABLED=false run_helper >"$OUTPUT" 2>&1
  assert_not_contains "$CALLS" '/internal/unified-payment-readiness'
  rm -rf "$(state_path sub2api-green)"
  : >"$CALLS"
)

# A minimal source must not acquire any implicit Gateway pool values.
source_env="$(state_path sub2api)/env"
target_env="$(state_path sub2api-green)/env"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
for key in "${pool_keys[@]}"; do assert_not_contains "$target_env" "$key="; done
rm -rf "$(state_path sub2api-green)"
printf '%s\n' DATABASE_MAX_OPEN_CONNS=30 DATABASE_MAX_IDLE_CONNS=10 \
  DATABASE_CONN_MAX_LIFETIME_MINUTES=60 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=15 \
  REDIS_POOL_SIZE=256 REDIS_MIN_IDLE_CONNS=20 >>"$source_env"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_pool_env "$target_env" 30 10 60 15 256 20
pool_release() {
  DATABASE_MAX_OPEN_CONNS=24 DATABASE_MAX_IDLE_CONNS=6 \
    DATABASE_CONN_MAX_LIFETIME_MINUTES=30 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=5 \
    REDIS_POOL_SIZE=128 REDIS_MIN_IDLE_CONNS=10 PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
}
: >"$CALLS"
if pool_release; then fail 'reused a precreated target with stale pool limits'; fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$CALLS" 'start sub2api-green'
rm -rf "$(state_path sub2api-green)"
pool_release
assert_pool_env "$target_env" 24 6 30 5 128 10
pool_release
printf 'REDIS_MIN_IDLE_CONNS=10\n' >>"$target_env"
if pool_release; then fail 'reused target with duplicate Redis pool key'; fi
assert_contains "$OUTPUT" 'does not match'
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
for bad in DATABASE_MAX_OPEN_CONNS=0 DATABASE_MAX_OPEN_CONNS=257 DATABASE_MAX_IDLE_CONNS=-1 \
  DATABASE_MAX_IDLE_CONNS=31 DATABASE_CONN_MAX_LIFETIME_MINUTES=14 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=1441 \
  REDIS_POOL_SIZE=4097 REDIS_POOL_SIZE=19 REDIS_MIN_IDLE_CONNS=1.2 REDIS_POOL_SIZE=18446744073709551616; do
  if (export "${bad?}"; PRECREATE_ONLY=true run_helper) >"$OUTPUT" 2>&1; then fail "accepted invalid pool setting $bad"; fi
  assert_contains "$OUTPUT" "${bad%%=*}"
done
printf 'DATABASE_MAX_OPEN_CONNS=30\n' >>"$source_env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'duplicate source pool key accepted'; fi
assert_contains "$OUTPUT" 'DATABASE_MAX_OPEN_CONNS'
assert_not_contains "$CALLS" 'create --name'
cp "$old_env" "$source_env"
DATABASE_MAX_IDLE_CONNS=0 REDIS_MIN_IDLE_CONNS=0 PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$target_env" 'DATABASE_MAX_IDLE_CONNS=0'
assert_contains "$target_env" 'REDIS_MIN_IDLE_CONNS=0'
assert_not_contains "$target_env" 'DATABASE_MAX_OPEN_CONNS='
assert_not_contains "$target_env" 'REDIS_POOL_SIZE='
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'reused target with unrequested pool overrides'; fi
assert_contains "$OUTPUT" 'does not match'

# A reviewed release may replace the inherited URL policy only when all four
# settings are supplied together. The exact host list is verified on the
# candidate before it can be reused or started.
rm -rf "$(state_path sub2api-green)"
(
  export SECURITY_URL_ALLOWLIST_ENABLED=false
  export SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=true
  export SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=true
  export SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS="$APPROVED_URL_ALLOWLIST_HOSTS"
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
)
assert_contains "$(state_path sub2api-green)/env" 'SECURITY_URL_ALLOWLIST_ENABLED=false'
assert_contains "$(state_path sub2api-green)/env" 'SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=true'
assert_contains "$(state_path sub2api-green)/env" 'SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=true'
assert_contains "$(state_path sub2api-green)/env" "SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS=$APPROVED_URL_ALLOWLIST_HOSTS"
[ "$(grep -c '^SECURITY_URL_ALLOWLIST_' "$(state_path sub2api-green)/env")" -eq 4 ] \
  || fail 'candidate retained duplicate URL allowlist settings'
rm -rf "$(state_path sub2api-green)"
if SECURITY_URL_ALLOWLIST_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'partial URL allowlist override was accepted'
fi
assert_contains "$OUTPUT" 'all SECURITY_URL_ALLOWLIST_* release settings must be provided together'
if (
  export SECURITY_URL_ALLOWLIST_ENABLED=false
  export SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=true
  export SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=true
  export SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS='http://100.121.157.55:18000'
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'URL allowlist override accepted a scheme in the host list'
fi
assert_contains "$OUTPUT" 'SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS must be a comma-separated host[:port] list'
if (
  export SECURITY_URL_ALLOWLIST_ENABLED=false
  export SECURITY_URL_ALLOWLIST_ALLOW_INSECURE_HTTP=true
  export SECURITY_URL_ALLOWLIST_ALLOW_PRIVATE_HOSTS=true
  export SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS="${APPROVED_URL_ALLOWLIST_HOSTS%18000}18001"
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'URL allowlist override accepted an unreviewed relay port'
fi
assert_contains "$OUTPUT" 'SECURITY_URL_ALLOWLIST_UPSTREAM_HOSTS does not match the reviewed production policy'

# Enabled upscale releases must invoke the same hardened readiness helper used
# by secret injection. A healthy container name alone is not sufficient.
: >"$UPSCALE_HELPER_CALLS"
BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
  IMAGE_UPSCALE_ENABLED=true VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$UPSCALE_HELPER_CALLS" 'ready-auto sub2api:prebuilt-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
  IMAGE_UPSCALE_ALIYUN_ENABLED=true IMAGE_UPSCALE_ENABLED=true VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$UPSCALE_HELPER_CALLS" 'ready-aliyun-auto sub2api:prebuilt-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
if BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
  IMAGE_UPSCALE_ENABLED=true FAKE_IMAGE_UPSCALE_HELPER_FAIL=true \
  VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'release accepted an image-upscale sidecar that failed hardened readiness'
fi
assert_contains "$OUTPUT" 'image upscale Vault agent failed hardened readiness verification'

shanghai_release() {
  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
    BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
    BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
    IMAGE_UPSCALE_ENABLED=true IMAGE_UPSCALE_ALIYUN_ENABLED=true \
    IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET=/run/sub2api-upscale-vault/aliyun/public.sock \
    BATCH_IMAGE_SHANGHAI_DELIVERY_URL="$1" BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID="$2" \
    BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS="$3" PRECREATE_ONLY=true run_helper
}
rm -rf "$(state_path sub2api-green)"
if shanghai_release 'http://169.254.169.254:18486' 0 true >"$OUTPUT" 2>&1; then fail 'accepted non-Tailnet controller'; fi
if shanghai_release 'http://100.70.0.1:18486' 42 true >"$OUTPUT" 2>&1; then fail 'accepted conflicting user admission profiles'; fi
shanghai_release 'http://100.70.0.1:18486' 0 true >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_SHANGHAI_DELIVERY_URL=http://100.70.0.1:18486'
assert_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID=0'
assert_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS=true'
assert_contains "$(state_path sub2api-green)/env" 'IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET=/run/sub2api-upscale-vault/aliyun/public.sock'

rm -rf "$(state_path sub2api-green)"
if BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID=7 \
  shanghai_release 'http://100.70.0.1:18486' 0 true >"$OUTPUT" 2>&1; then
  fail 'accepted conflicting Shanghai video fetch admission profiles'
fi
BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID=0 \
  shanghai_release 'http://100.70.0.1:18486' 0 true >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true'
assert_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID=0'

# Revalidate the original off profile instead of forcing the failed rollout's
# used-to-be-forward flags onto a historical rollback target.
: >"$UPSCALE_HELPER_CALLS"
IMAGE_UPSCALE_ENABLED=true IMAGE_UPSCALE_ALIYUN_ENABLED=true \
  BATCH_IMAGE_SHANGHAI_DELIVERY_URL='http://100.70.0.1:18486' \
  BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID=0 BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS=true \
  BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
  HELPER_OLD_CONTAINER=sub2api-green HELPER_NEW_CONTAINER=sub2api PRESERVE_SOURCE_CONTAINER=sub2api \
  ROUTE_CONTRACT_WARN_ONLY=true REMOVE_EXISTING_NEW_CONTAINER=false \
  DUAL_NODE_RUNTIME_ENABLED=false VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$UPSCALE_HELPER_CALLS" 'ready-auto sub2api:prebuilt-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
assert_not_contains "$UPSCALE_HELPER_CALLS" 'ready-aliyun-auto'

# COS delivery credentials are runtime references only. They must be forwarded
# exactly to the candidate, while a raw credential is rejected before Docker.
rm -rf "$(state_path sub2api-green)"
BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF="$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF" \
  BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET="$BATCH_IMAGE_DELIVERY_COS_SOCKET" \
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF=$BATCH_IMAGE_DELIVERY_COS_ACCESS_VAULT_REF"
assert_contains "$(state_path sub2api-green)/env" "BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF=$BATCH_IMAGE_DELIVERY_COS_SECRET_VAULT_REF"
assert_contains "$(state_path sub2api-green)/env" "BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET=$BATCH_IMAGE_DELIVERY_COS_SOCKET"
assert_not_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID='
assert_not_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY='
assert_not_contains "$(state_path sub2api-green)/env" 'BATCH_IMAGE_DELIVERY_ENABLED='
assert_contains "$(state_path sub2api-green)/mounts" 'volume|sub2api_image_upscale_vault|/run/sub2api-upscale-vault|false'
rm -rf "$(state_path sub2api-green)"
if BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID='test-cos-access-key-must-not-leak' \
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'release accepted a raw Batch Image COS access key'
fi
assert_contains "$OUTPUT" 'BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_ID is forbidden'
assert_not_contains "$OUTPUT" 'test-cos-access-key-must-not-leak'

# Compose's disabled default is a complete empty COS profile. A candidate with
# exactly that profile remains reusable, while any partial/non-empty profile
# is handled by the stricter release override path above.
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
printf '%s\n' \
  'BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF=' \
  'BATCH_IMAGE_DELIVERY_COS_SECRET_ACCESS_KEY_VAULT_REF=' \
  'BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET=/run/sub2api-upscale-vault/public.sock' \
  >>"$(state_path sub2api-green)/env"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_not_contains "$OUTPUT" 'candidate does not match expected runtime contract'
printf '%s\n' 'BATCH_IMAGE_DELIVERY_ENABLED=false' >>"$(state_path sub2api-green)/env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated candidate with a stale Batch Image delivery override was reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match the requested image'
rm -rf "$(state_path sub2api-green)"

# Feishu enablement attaches only its independent read-only socket volume.
: >"$CALLS"
SUB2API_FEISHU_ENABLED=true PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_FEISHU_ENABLED=true'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=false'
assert_contains "$(state_path sub2api-green)/mounts" 'volume|sub2api_feishu_vault|/run/sub2api-feishu-vault|false'
assert_not_contains "$(state_path sub2api-green)/env" 'SUB2API_FEISHU_WEBHOOK_URL='
rm -rf "$(state_path sub2api-green)"
printf 'SUB2API_FEISHU_ENABLED=true\nSUB2API_OPS_FEISHU_ALERTS_ENABLED=true\n' >>"$(state_path sub2api)/env"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=true'
assert_contains "$(state_path sub2api-green)/mounts" 'volume|sub2api_feishu_vault|/run/sub2api-feishu-vault|false'
# A stale/precreated candidate missing the bot mount cannot be reused.
sed -i.bak '/sub2api_feishu_vault/d' "$(state_path sub2api-green)/mounts"
rm -f "$(state_path sub2api-green)/mounts.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'Feishu candidate without its socket mount was reused'; fi
assert_not_contains "$CALLS" 'start sub2api-green'
rm -rf "$(state_path sub2api-green)"
SUB2API_FEISHU_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_FEISHU_ENABLED=false'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=true'
assert_not_contains "$(state_path sub2api-green)/mounts" 'sub2api_feishu_vault'
rm -rf "$(state_path sub2api-green)"
SUB2API_OPS_FEISHU_ALERTS_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_FEISHU_ENABLED=true'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=false'
assert_not_contains "$(state_path sub2api-green)/env" 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=true'
rm -rf "$(state_path sub2api-green)"
printf 'SUB2API_OPS_FEISHU_ALERTS_ENABLED=false\n' >>"$(state_path sub2api)/env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'duplicate inherited Ops Feishu switches accepted'; fi
assert_contains "$OUTPUT" 'duplicate Ops Feishu enable switch'
printf 'SUB2API_FEISHU_ENABLED=false\n' >>"$(state_path sub2api)/env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'duplicate inherited Feishu switches accepted'; fi
assert_contains "$OUTPUT" 'duplicate Feishu enable switch'
cp "$old_env" "$(state_path sub2api)/env"

# Single-node local releases must validate bot settings before reusing a
# running target too; external/dual-node checks do not cover this path.
for feishu_fault in missing_mount writable_mount wrong_flag duplicate_flag; do
  SUB2API_FEISHU_ENABLED=true MODE=local DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  case "$feishu_fault" in
    missing_mount) sed -i.bak '/sub2api_feishu_vault/d' "$(state_path sub2api-green)/mounts" ;;
    writable_mount) sed -i.bak 's@sub2api-feishu-vault|false@sub2api-feishu-vault|true@' "$(state_path sub2api-green)/mounts" ;;
    wrong_flag) sed -i.bak 's/SUB2API_FEISHU_ENABLED=true/SUB2API_FEISHU_ENABLED=false/' "$(state_path sub2api-green)/env" ;;
    duplicate_flag) printf 'SUB2API_FEISHU_ENABLED=true\n' >>"$(state_path sub2api-green)/env" ;;
  esac
  sed -i.bak 's/^running=.*/running=true/' "$(state_path sub2api-green)/meta"
  : >"$CALLS"
  if SUB2API_FEISHU_ENABLED=true MODE=local DUAL_NODE_RUNTIME_ENABLED=false run_helper >"$OUTPUT" 2>&1; then
    fail "local running target with $feishu_fault was accepted"
  fi
  assert_not_contains "$OUTPUT" 'reusing it'
  assert_not_contains "$CALLS" 'start sub2api-green'
  rm -rf "$(state_path sub2api-green)"
done

# Rollback/recovery targeting an existing historical fallback container without
# SUB2API_OPS_FEISHU_ALERTS_ENABLED must still succeed even if the forward
# release environment explicitly sets SUB2API_OPS_FEISHU_ALERTS_ENABLED=true,
# while a forward release without rollback preserve must still reject it.
SUB2API_FEISHU_ENABLED=true SUB2API_OPS_FEISHU_ALERTS_ENABLED=false DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
sed -i.bak '/^SUB2API_OPS_FEISHU_ALERTS_ENABLED=/d' "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"
if SUB2API_FEISHU_ENABLED=true SUB2API_OPS_FEISHU_ALERTS_ENABLED=true DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'forward external reuse accepted candidate missing SUB2API_OPS_FEISHU_ALERTS_ENABLED'
fi
SUB2API_FEISHU_ENABLED=true SUB2API_OPS_FEISHU_ALERTS_ENABLED=true PRESERVE_SOURCE_CONTAINER=sub2api-green REMOVE_EXISTING_NEW_CONTAINER=false DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
assert_contains "$OUTPUT" 'precreated, stopped, and verified'
rm -rf "$(state_path sub2api-green)"

# Single-node local reuse also enforces the managed ingress trio. This path has
# a smaller compatibility verifier than dual-node mode and must not silently
# retain the former decimal 100 MB client WebSocket value.
MODE=local DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
sed -i.bak 's/^running=.*/running=true/' "$(state_path sub2api-green)/meta"
sed -i.bak \
  's/^GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728$/GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=100000000/' \
  "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/meta.bak" "$(state_path sub2api-green)/env.bak"
: >"$CALLS"
if MODE=local DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=false run_helper >"$OUTPUT" 2>&1; then
  fail 'single-node local reuse accepted a stale client WebSocket ingress limit'
fi
assert_contains "$OUTPUT" 'does not match the requested fixed-egress, Feishu, or ingress configuration'
assert_not_contains "$CALLS" 'exec '
rm -rf "$(state_path sub2api-green)"

# A retained listener transaction owns the complete Caddyfile until it is
# explicitly committed or rolled back. A release must fail before Docker or
# either application generation is touched.
: >"$CALLS"
printf 'STATUS=staged\n' >"$APP_DIR/.gcp-tw-caddy-transaction.env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'blue-green release accepted an unfinished Caddy listener transaction'
fi
assert_contains "$OUTPUT" 'commit or rollback it before a blue-green release'
[ ! -s "$CALLS" ] || fail 'Docker was touched before the Caddy transaction guard'
rm -f "$APP_DIR/.gcp-tw-caddy-transaction.env"

: >"$CALLS"
printf 'BEFORE_SHA=test\n' >"$APP_DIR/.cf-opt-totools-caddy.env"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'blue-green release accepted an unfinished customer Host transaction'
fi
assert_contains "$OUTPUT" 'commit or rollback it before a blue-green release'
[ ! -s "$CALLS" ] || fail 'Docker was touched before the customer Host transaction guard'
rm -f "$APP_DIR/.cf-opt-totools-caddy.env"

: >"$CALLS"
if FAKE_CA_MODE=664 VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'group-writable external CA was accepted'
fi
assert_contains "$OUTPUT" 'must not be group-writable'
[ ! -s "$CALLS" ] || fail 'Docker was touched before CA permission validation'

: >"$CALLS"
if FAKE_REALPATH_DRIFT=true VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'external CA realpath drift was accepted'
fi
assert_contains "$OUTPUT" 'must not traverse a symlink'
[ ! -s "$CALLS" ] || fail 'Docker was touched before canonical-path validation'

: >"$CALLS"
sed -i.bak 's/^DATABASE_SSLMODE=.*/DATABASE_SSLMODE=disable/' "$RUNTIME_ENV"
rm -f "$RUNTIME_ENV.bak"
invalid_runtime_env_accepted=false
if VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  invalid_runtime_env_accepted=true
fi
sed -i.bak 's/^DATABASE_SSLMODE=.*/DATABASE_SSLMODE=verify-full/' "$RUNTIME_ENV"
rm -f "$RUNTIME_ENV.bak"
[ "$invalid_runtime_env_accepted" = false ] \
  || fail 'runtime-only validation accepted an invalid external runtime env'
assert_contains "$OUTPUT" 'DATABASE_SSLMODE must be verify-full in external dependency mode'
[ ! -s "$CALLS" ] || fail 'Docker was touched before external runtime env validation'

: >"$CALLS"
if ! VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,160p' "$OUTPUT" >&2
  fail 'valid external runtime-only validation was rejected'
fi
assert_contains "$OUTPUT" 'external runtime contract validated; exiting before Docker or Caddy lifecycle actions'
[ ! -s "$CALLS" ] || fail 'runtime-only validation invoked Docker'

: >"$CALLS"
if MODE=local VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'runtime-only validation accepted local dependency mode'
fi
assert_contains "$OUTPUT" 'VALIDATE_EXTERNAL_RUNTIME_ONLY requires external dependency mode'
[ ! -s "$CALLS" ] || fail 'invalid runtime-only validation invoked Docker'

: >"$CALLS"
if RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=unexpected \
  VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'invalid fixed-egress compatibility release mode was accepted'
fi
assert_contains "$OUTPUT" 'SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE must be preserve, true, or false'
[ ! -s "$CALLS" ] || fail 'invalid compatibility mode invoked Docker'

: >"$CALLS"
before_caddy="$(cksum "$APP_DIR/Caddyfile")"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
after_caddy="$(cksum "$APP_DIR/Caddyfile")"
[ "$before_caddy" = "$after_caddy" ] || fail 'precreate changed Caddy'
assert_contains "$CALLS" 'create --name sub2api-green'
assert_contains "$CALLS" '--restart no'
assert_not_contains "$CALLS" 'start sub2api-green'
assert_not_contains "$CALLS" 'update --restart'
assert_not_contains "$CALLS" 'exec '
assert_contains "$(state_path sub2api-green)/env" 'DATABASE_HOST=db.example.test'
assert_contains "$(state_path sub2api-green)/env" 'DATABASE_SSLMODE=verify-full'
assert_contains "$(state_path sub2api-green)/env" 'REDIS_ENABLE_TLS=true'
assert_contains "$(state_path sub2api-green)/env" 'PGSSLROOTCERT=/etc/sub2api-db-ca/ca.crt'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state'
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token'
assert_not_contains "$(state_path sub2api-green)/env" 'CODEX_TURN_STATE_PANEL_URL='
assert_not_contains "$(state_path sub2api-green)/env" 'CODEX_TURN_STATE_PANEL_TOKEN_FILE='
assert_contains "$(state_path sub2api-green)/env" 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false'
assert_contains "$(state_path sub2api-green)/env" 'UNRELATED_SETTING=preserved'
[ "$(grep -Fxc 'SERVER_MAX_REQUEST_BODY_SIZE=268435456' "$(state_path sub2api-green)/env")" -eq 1 ] \
  || fail 'candidate did not preserve the Server request-body limit exactly once'
[ "$(grep -Fxc 'GATEWAY_MAX_BODY_SIZE=268435456' "$(state_path sub2api-green)/env")" -eq 1 ] \
  || fail 'candidate did not preserve the Gateway request-body limit exactly once'
[ "$(grep -Fxc 'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728' "$(state_path sub2api-green)/env")" -eq 1 ] \
  || fail 'candidate did not replace the inherited client WebSocket ingress limit'
assert_not_line "$(state_path sub2api-green)/env" 'DATABASE_HOST=postgres'
assert_not_line "$(state_path sub2api-green)/env" 'REDIS_HOST=redis'
assert_contains "$(state_path sub2api-green)/mounts" "bind|$CA_FILE|/etc/sub2api-db-ca/ca.crt|false"
assert_contains "$(state_path sub2api-green)/mounts" "bind|$CA_FILE|/etc/ssl/certs/sub2api-db-ca.pem|false"
assert_contains "$(state_path sub2api-green)/mounts" "bind|$TRAFFIC_STATE_FILE|/run/sub2api-runtime/traffic-state|false"
assert_contains "$(state_path sub2api-green)/mounts" "bind|$BACKGROUND_STATE_FILE|/run/sub2api-runtime/background-state|false"
assert_contains "$(state_path sub2api-green)/mounts" "bind|$HEALTH_TOKEN_FILE|/run/sub2api-runtime/health-token|false"
[ "$(grep -Fc '/run/sub2api-runtime/' "$(state_path sub2api-green)/mounts")" -eq 3 ] \
  || fail 'unexpected runtime mount'
assert_not_contains "$OUTPUT" 'external-secret-not-for-logs'

assert_not_contains "$OUTPUT" 'redis-secret-not-for-logs'
assert_not_contains "$CALLS" 'external-secret-not-for-logs'

# The exact body-limit trio is part of target identity. A prepared generation
# with one stale inherited WebSocket value must never be reused.
sed -i.bak \
  's/^GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728$/GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=100000000/' \
  "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'prepared target with a stale client WebSocket ingress limit was reused'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'start sub2api-green'
sed -i.bak \
  's/^GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=100000000$/GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728/' \
  "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"

# Opt-in overrides are checked before any Docker action, even for names
# inside an otherwise supported namespace. Do not echo their values.
: >"$CALLS"
for forbidden in "${pool_keys[@]}" SUB2API_RELEASE_PROCESS_MODE FEATURE_PASSWORD FEATURE_API_KEY FEATURE_AUTH_TOKEN FEATURE_SECRET \
  FEATURE_VAULT_AGENT_SOCKET FEATURE_WEBHOOK_URL UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64 \
  DIGITAL_HUMAN_COLAB_TOKEN DIGITAL_HUMAN_MODAL_TOKEN DIGITAL_HUMAN_RUNNINGHUB_API_KEY BATCH_IMAGE_DELIVERY_ENABLED BATCH_IMAGE_SHANGHAI_DELIVERY_URL LIBRARY_LOCAL_DIR \
  DATABASE_HOST SERVER_MAX_REQUEST_BODY_SIZE SUB2API_PROCESS_MODE LD_PRELOAD 'FEATURE_A,FEATURE_A' 'FEATURE_A,' 'FEATURE_A[0]'; do
  if SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS="$forbidden" FEATURE_A=test FEATURE_PASSWORD=private-fixture \
    DATABASE_MAX_OPEN_CONNS=24 DATABASE_MAX_IDLE_CONNS=6 DATABASE_CONN_MAX_LIFETIME_MINUTES=30 \
    DATABASE_CONN_MAX_IDLE_TIME_MINUTES=5 REDIS_POOL_SIZE=128 REDIS_MIN_IDLE_CONNS=10 \
    FEATURE_API_KEY=private-fixture FEATURE_AUTH_TOKEN=private-fixture FEATURE_SECRET=private-fixture \
    DIGITAL_HUMAN_COLAB_TOKEN=private-fixture DIGITAL_HUMAN_MODAL_TOKEN=private-fixture DIGITAL_HUMAN_RUNNINGHUB_API_KEY=private-fixture \
    BATCH_IMAGE_DELIVERY_ENABLED=true BATCH_IMAGE_SHANGHAI_DELIVERY_URL=https://example.invalid LIBRARY_LOCAL_DIR=/tmp/private-fixture \
    VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
    fail 'unsafe release passthrough key accepted'
  fi
  assert_contains "$OUTPUT" 'passthrough'
  assert_not_contains "$OUTPUT" 'private-fixture'
done
if SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS=FEATURE_FLAG FEATURE_FLAG=$'x\nFEATURE_OTHER=y' \
  VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'multiline passthrough accepted'; fi
if SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS=FEATURE_MISSING VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'missing passthrough value accepted'
fi
for invalid in -1 200MiB 9223372036854775808; do
  if SERVER_MAX_REQUEST_BODY_SIZE="$invalid" VALIDATE_EXTERNAL_RUNTIME_ONLY=true run_helper >"$OUTPUT" 2>&1; then
    fail 'invalid body size accepted'
  fi
done
[ ! -s "$CALLS" ] || fail 'invalid overrides reached Docker'

rm -rf "$(state_path sub2api-green)"
printf '%s\n' 'FEATURE_ROLLOUT=old' 'SUB2API_RELEASE_STALE=true' >>"$(state_path sub2api)/env"
feature_release() {
  SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS=FEATURE_ROLLOUT,GATEWAY_EXPERIMENT,DIGITAL_HUMAN_LONG_CLIP_THRESHOLD_SECONDS,LIBRARY_ENABLED \
    FEATURE_ROLLOUT="${1:-new}" GATEWAY_EXPERIMENT='a=b c' DIGITAL_HUMAN_LONG_CLIP_THRESHOLD_SECONDS=120 LIBRARY_ENABLED=true FEATURE_UNLISTED=no \
    SERVER_MAX_REQUEST_BODY_SIZE=536870912 GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=201326592 \
    PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
}
feature_release
candidate="$(state_path sub2api-green)"
assert_contains "$candidate/env" 'FEATURE_ROLLOUT=new'
assert_not_contains "$candidate/env" 'FEATURE_ROLLOUT=old'
assert_contains "$candidate/env" 'GATEWAY_EXPERIMENT=a=b c'
assert_contains "$candidate/env" 'DIGITAL_HUMAN_LONG_CLIP_THRESHOLD_SECONDS=120'
assert_contains "$candidate/env" 'LIBRARY_ENABLED=true'
assert_not_contains "$candidate/env" 'FEATURE_UNLISTED='
assert_not_contains "$candidate/env" 'SUB2API_RELEASE_'
assert_contains "$candidate/env" 'SERVER_MAX_REQUEST_BODY_SIZE=536870912'
assert_contains "$candidate/env" 'GATEWAY_MAX_BODY_SIZE=268435456'
assert_contains "$candidate/env" 'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=201326592'
feature_release
if PRESERVE_SOURCE_CONTAINER=sub2api-green SERVER_MAX_REQUEST_BODY_SIZE=402653184 \
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then fail 'forward release ignored explicit body override on reuse'; fi
assert_contains "$OUTPUT" 'does not match'
if feature_release changed; then fail 'reused candidate with stale passthrough'; fi
assert_contains "$OUTPUT" 'does not match'
printf '%s\n' 'SUB2API_RELEASE_STALE=true' >>"$candidate/env"
if feature_release; then fail 'reused candidate containing host release controls'; fi
sed -i.bak '/^SUB2API_RELEASE_STALE=/d' "$candidate/env"
printf '%s\n' 'volume|unknown|/run/unapproved|false' >>"$candidate/mounts"
if feature_release; then fail 'reused candidate with unknown read-only volume'; fi
assert_contains "$OUTPUT" 'does not match'
rm -rf "$candidate"
grep -vE '^(SERVER_MAX_REQUEST_BODY_SIZE|GATEWAY_MAX_BODY_SIZE|GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES)=' \
  "$old_env" >"$(state_path sub2api)/env"
PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
for limit in SERVER_MAX_REQUEST_BODY_SIZE GATEWAY_MAX_BODY_SIZE GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES; do
  assert_contains "$candidate/env" "$limit=134217728"
done
cp "$old_env" "$(state_path sub2api)/env"

# The migration override deliberately replaces the inherited application
# value, is unique, and is itself part of prepared-target validation.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=true PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
[ "$(grep -Fxc 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true' "$(state_path sub2api-green)/env")" -eq 1 ] \
  || fail 'Phase-A compatibility override was not written exactly once'
: >"$CALLS"
if RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'prepared Phase-A target was accepted for a normal-final release'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'rm '
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
[ "$(grep -Fxc 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false' "$(state_path sub2api-green)/env")" -eq 1 ] \
  || fail 'normal-final compatibility override was not written exactly once'

# A default preserve release derives the effective setting from the active
# generation. It must never reuse a stale Phase-A target with the opposite
# value, even when image, mounts, dependencies, and restart policy still match.
sed -i.bak \
  's/^SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false$/SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true/' \
  "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'preserve release reused a stale Phase-A target after active mode became false'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'start sub2api-green'
assert_not_contains "$CALLS" 'update --restart'
sed -i.bak \
  's/^SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true$/SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false/' \
  "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"

# Preserve is exact: an absent source variable is not interchangeable with an
# explicit false target, and duplicate source entries are ambiguous.
sed -i.bak '/^SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=/d' "$(state_path sub2api)/env"
rm -f "$(state_path sub2api)/env.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'preserve release treated absent source mode as explicit false'
fi
assert_contains "$OUTPUT" 'does not match'
cp "$old_env" "$(state_path sub2api)/env"
printf '%s\n' 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true' >>"$(state_path sub2api)/env"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'preserve release accepted duplicate source compatibility entries'
fi
assert_contains "$OUTPUT" 'duplicate SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE entries'
cp "$old_env" "$(state_path sub2api)/env"
sed -i.bak 's/^SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false$/SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=garbage/' "$(state_path sub2api)/env"
rm -f "$(state_path sub2api)/env.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'preserve release accepted an invalid source compatibility value'
fi
assert_contains "$OUTPUT" 'source container has an invalid SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE value'
assert_not_contains "$CALLS" 'create '
cp "$old_env" "$(state_path sub2api)/env"

# Caddy must already share the release network, otherwise it cannot reach the
# candidate by name after the switch.
printf '%s\n' legacy-ipv4-network >"$(state_path sub2api-caddy)/networks"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'release accepted a Caddy container outside the release network'
fi
assert_contains "$OUTPUT" 'is not attached to Docker network sub2api_default'
assert_not_contains "$CALLS" 'create '
printf '%s\n' sub2api_default >"$(state_path sub2api-caddy)/networks"

# External prepared targets must be attached to exactly one network and carry
# exactly the data volume, two read-only CA mounts, and three runtime mounts.
printf '%s\n' sub2api_default unexpected-network >"$(state_path sub2api-green)/networks"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'external target with an extra network was accepted'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'rm '
printf '%s\n' sub2api_default >"$(state_path sub2api-green)/networks"

expected_mounts="$TEST_ROOT/expected-mounts"
cp "$(state_path sub2api-green)/mounts" "$expected_mounts"
printf '%s\n' 'bind|/tmp/unexpected|/etc/unexpected|false' >>"$(state_path sub2api-green)/mounts"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'external target with an extra mount was accepted'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'rm '
cp "$expected_mounts" "$(state_path sub2api-green)/mounts"

# The regular path must validate then reuse the precreated object. The mock
# intentionally fails the later app-health probe, after update/start but before
# Caddy, to isolate this boundary.
: >"$CALLS"
if run_helper >"$OUTPUT" 2>&1; then
  fail 'focused mock unexpectedly completed beyond health probe'
fi
assert_contains "$CALLS" 'update --restart unless-stopped sub2api-green'
assert_contains "$CALLS" 'start sub2api-green'
assert_not_contains "$CALLS" 'create --name sub2api-green'
assert_not_contains "$CALLS" 'rm '
assert_not_contains "$OUTPUT" 'external-secret-not-for-logs'

# Runtime recovery is the only caller allowed to switch away from an old slot
# that has already been isolated. The default release contract still rejects
# it, while the explicit narrow mode reaches target validation/health.
sed -i.bak 's/^running=.*/running=false/' "$(state_path sub2api)/meta"
rm -f "$(state_path sub2api)/meta.bak"
: >"$CALLS"
if run_helper >"$OUTPUT" 2>&1; then
  fail 'normal release accepted a stopped old container'
fi
assert_contains "$OUTPUT" 'old container sub2api is not running; refusing to release'
assert_not_contains "$CALLS" 'exec sub2api-green'
: >"$CALLS"
if ALLOW_ISOLATED_OLD_CONTAINER=true REMOVE_EXISTING_NEW_CONTAINER=false run_helper >"$OUTPUT" 2>&1; then
  fail 'focused isolated-old recovery unexpectedly completed beyond health probe'
fi
assert_not_contains "$OUTPUT" 'old container sub2api is not running; refusing to release'
assert_contains "$CALLS" 'exec sub2api-green'
rm -rf "$(state_path sub2api)"
: >"$CALLS"
if ALLOW_ISOLATED_OLD_CONTAINER=true REMOVE_EXISTING_NEW_CONTAINER=false run_helper >"$OUTPUT" 2>&1; then
  fail 'preserve recovery accepted an absent source generation'
fi
assert_not_contains "$OUTPUT" 'old container sub2api does not exist'
assert_contains "$OUTPUT" 'cannot preserve fixed-egress compatibility mode because old container sub2api is missing'
assert_not_contains "$CALLS" 'exec sub2api-green'
: >"$CALLS"
if RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE=false \
  ALLOW_ISOLATED_OLD_CONTAINER=true REMOVE_EXISTING_NEW_CONTAINER=false \
  run_helper >"$OUTPUT" 2>&1; then
  fail 'focused absent-old recovery unexpectedly completed beyond health probe'
fi
assert_contains "$CALLS" 'exec sub2api-green'
make_state sub2api sub2api:old true unless-stopped "$old_env" "$old_mounts"

# Drift on a stopped prepared target must fail closed with no direct reuse,
# deletion, or start.
sed -i.bak 's/^DATABASE_HOST=.*/DATABASE_HOST=drift.example.test/' "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"
sed -i.bak 's/^running=.*/running=false/' "$(state_path sub2api-green)/meta"
sed -i.bak 's/^restart=.*/restart=no/' "$(state_path sub2api-green)/meta"
rm -f "$(state_path sub2api-green)/meta.bak"
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'drifted prepared external target was accepted'
fi
assert_contains "$OUTPUT" 'does not match'
assert_not_contains "$CALLS" 'rm '
assert_not_contains "$CALLS" 'start sub2api-green'
assert_not_contains "$OUTPUT" 'external-secret-not-for-logs'

# A failed create happens after the temporary root-only env file has been
# assembled. Its path must no longer exist after the helper's EXIT trap.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
if FAKE_DOCKER_FAIL_CREATE=true PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'forced Docker create failure was accepted'
fi
temporary_env="$(awk '{for (i = 1; i <= NF; i++) if ($i == "--env-file") {print $(i + 1); exit}}' "$CALLS")"
[ -n "$temporary_env" ] || fail 'mock did not observe a runtime env file'
[ ! -e "$temporary_env" ] || fail 'temporary runtime env file remained after failure'
assert_not_contains "$OUTPUT" 'external-secret-not-for-logs'
assert_not_contains "$OUTPUT" 'redis-secret-not-for-logs'

# A direct external release without a precreated target still creates it
# stopped first, verifies restart=no, and only then updates and starts it.
: >"$CALLS"
if PRECREATE_ONLY=false run_helper >"$OUTPUT" 2>&1; then
  fail 'focused direct external mock unexpectedly completed beyond health probe'
fi
assert_contains "$CALLS" 'create --name sub2api-green'
assert_contains "$CALLS" '--restart no'
assert_contains "$CALLS" 'update --restart unless-stopped sub2api-green'
assert_contains "$CALLS" 'start sub2api-green'
if grep -Eq '^create .*--restart unless-stopped' "$CALLS"; then
  fail 'direct external target was created with an active restart policy'
fi

# Installing the repository helper alone must preserve the legacy container
# contract until the node config explicitly enables dual-node runtime gating.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
DUAL_NODE_RUNTIME_ENABLED=false PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
if ! grep -Fq -- 'create --name sub2api-green' "$CALLS"; then
  sed -n '1,120p' "$OUTPUT" >&2
  sed -n '1,120p' "$CALLS" >&2
  fail 'legacy precreate did not create the target'
fi
assert_not_contains "$(state_path sub2api-green)/mounts" '/run/sub2api-runtime/'
assert_not_contains "$(state_path sub2api-green)/env" 'SUB2API_TRAFFIC_STATE_FILE='
assert_not_contains "$(state_path sub2api-green)/env" 'SUB2API_INTERNAL_HEALTH_TOKEN_FILE='

# Local mode retains the original run-from-old-env behavior and does not mount
# the external CA. The later app probe is intentionally the only failure.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
if MODE=local PRECREATE_ONLY=false run_helper >"$OUTPUT" 2>&1; then
  fail 'focused local mock unexpectedly completed beyond health probe'
fi
assert_contains "$CALLS" 'run -d --name sub2api-green'
assert_contains "$(state_path sub2api-green)/env" 'DATABASE_HOST=postgres'
assert_contains "$(state_path sub2api-green)/env" 'REDIS_HOST=redis'
assert_not_contains "$(state_path sub2api-green)/mounts" '/etc/sub2api-db-ca/ca.crt'

# A running historical local color is reusable in dual mode only when its
# image, network, runtime env, and all three read-only mounts still match.
sed -i.bak '/\/run\/sub2api-runtime\/health-token/d' "$(state_path sub2api-green)/mounts"
rm -f "$(state_path sub2api-green)/mounts.bak"
: >"$CALLS"
if MODE=local PRECREATE_ONLY=false run_helper >"$OUTPUT" 2>&1; then
  fail 'running local target with a missing runtime mount was reused'
fi
assert_contains "$OUTPUT" 'does not match the requested image or dual-node runtime contract'
assert_not_contains "$CALLS" 'exec '

# Unified payment adds only non-secret overrides and a read-only Unix-socket
# volume. A historical private-key environment field is always stripped.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
(
  payment_profile
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
  assert_contains "$(state_path sub2api-green)/env" "UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON=$UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON"
)
assert_not_contains "$CALLS" '/internal/unified-payment-readiness'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_ENABLED=true'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_PAYMENT_METHODS=alipay,wechat_pay'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_WEBHOOK_URL=https://api.turtleligpt.com/api/v1/payment/webhook/unified'
assert_not_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64='
assert_contains "$(state_path sub2api-green)/mounts" 'volume|sub2api_unified_payment_vault|/run/sub2api-payment-vault|false'

# A complete live identity can be staged with the runtime gateway disabled.
# It is still validated against the live app/key/Vault profile, forwarded to
# the candidate, and does not attach the private-key socket volume or touch
# the separate product purchase setting.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
(
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=false
  export UNIFIED_PAYMENT_PAYMENT_METHODS=alipay,wechat_pay
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=live
  export UNIFIED_PAYMENT_ORGANIZATION_ID=84fc3e66-e959-4bc8-8d78-6f8c3d3483fb
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.live
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.live.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/live#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.live.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
)
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_ENABLED=false'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_APP_ID=app.sub2.live'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF=vault://secret/data/sub2api/unified-payment/live#request_private_key_base64'
assert_contains "$(state_path sub2api-green)/env" 'UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON={"sub2.webhook.live.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}'
assert_not_contains "$(state_path sub2api-green)/mounts" 'sub2api_unified_payment_vault|/run/sub2api-payment-vault'

: >"$CALLS"
if (
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=false
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=live
  export UNIFIED_PAYMENT_ORGANIZATION_ID=84fc3e66-e959-4bc8-8d78-6f8c3d3483fb
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.live
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.live.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.live.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'sandbox Vault reference was accepted for the live payment profile'
fi
assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF does not match the approved live Vault field'

: >"$CALLS"
if (
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=true
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=sandbox
  export UNIFIED_PAYMENT_ORGANIZATION_ID=84fc3e66-e959-4bc8-8d78-6f8c3d3483fb
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.sandbox
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.sandbox.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.sandbox.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  export UNIFIED_PAYMENT_WEBHOOK_URL=https://wrong.example.com/api/v1/payment/webhook/unified
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'unapproved unified payment webhook endpoint was accepted'
fi
assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_WEBHOOK_URL does not match the approved Sub2 webhook endpoint'

: >"$CALLS"
if UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64=forbidden PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'legacy unified payment private-key environment was accepted'
fi
assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_BASE64 is forbidden'
assert_not_contains "$OUTPUT" 'legacy-private-key-must-be-removed'

: >"$CALLS"
if (
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=true
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=sandbox
  export UNIFIED_PAYMENT_ORGANIZATION_ID=aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.sandbox
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.sandbox.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.sandbox.v1":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'foreign unified payment organization scope was accepted'
fi
assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_ORGANIZATION_ID does not match the approved Sub2 sandbox scope'

: >"$CALLS"
if (
  export SUB2API_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
  export UNIFIED_PAYMENT_ENABLED=true
  export UNIFIED_PAYMENT_BASE_URL=https://pay.totools.cn
  export UNIFIED_PAYMENT_ENVIRONMENT=sandbox
  export UNIFIED_PAYMENT_ORGANIZATION_ID=84fc3e66-e959-4bc8-8d78-6f8c3d3483fb
  export UNIFIED_PAYMENT_PRODUCT_ID=00da03c5-bc5c-4edb-9d4c-c77da0e969d5
  export UNIFIED_PAYMENT_APP_ID=app.sub2.sandbox
  export UNIFIED_PAYMENT_REQUEST_KEY_ID=sub2.request.sandbox.v1
  export UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF='vault://secret/data/sub2api/unified-payment/sandbox#request_private_key_base64'
  export UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/sub2api-payment-vault/public.sock
  export UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON='{"sub2.webhook.sandbox.v1":"not-base64"}'
  export UNIFIED_PAYMENT_RETURN_URL=https://www.turtleligpt.com/payment/result
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1
); then
  fail 'malformed unified payment webhook public key was accepted'
fi
assert_contains "$OUTPUT" 'UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON is invalid'

# Memory gate failures must leave both serving upstream and recovery authority
# untouched. Stub only the numeric observer; run the real blue-green control flow.
mkdir -p "$APP_DIR/scripts"
touch "$APP_DIR/scripts/sub2api-memory-pressure.py"
printf '%s\n' '{"before-start":768,"before-switch":400}' >"$APP_DIR/.sub2api-release-memory.json"
cat >"$FAKE_BIN/timeout" <<'EOF'
#!/usr/bin/env bash
[[ "$1" = 7s && "$2" = /usr/bin/python3 && "$6" = check ]] || exit 64
printf 'memory-check %s\n' "$7" >>"$FAKE_DOCKER_CALLS"
[ "$7" != "${FAKE_MEMORY_REFUSE_STAGE:-}" ]
EOF
chmod +x "$FAKE_BIN/timeout"
for memory_stage in before-start before-switch; do
  rm -rf "$(state_path sub2api-green)"
  printf 'reverse_proxy sub2api:8080\n' >"$APP_DIR/Caddyfile"
  cp "$APP_DIR/Caddyfile" "$CADDY_STARTUP_FILE"
  cp "$APP_DIR/Caddyfile" "$CADDY_ACTIVE_FILE"
  : >"$CALLS"
  if FAKE_DOCKER_CADDY_FLOW=true FAKE_MEMORY_REFUSE_STAGE="$memory_stage" run_helper >"$OUTPUT" 2>&1; then
    fail "memory gate allowed a refused stage: $memory_stage"
  fi
  assert_contains "$OUTPUT" "release memory gate refused $memory_stage"
  assert_contains "$CALLS" "memory-check $memory_stage"
  assert_not_contains "$CALLS" 'caddy reload'
  assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
  cmp "$APP_DIR/Caddyfile" "$CADDY_STARTUP_FILE"
  cmp "$APP_DIR/Caddyfile" "$CADDY_ACTIVE_FILE"
  [ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] || fail 'memory denial published a switch transaction'
  if [ "$memory_stage" = before-start ]; then
    [ ! -e "$(state_path sub2api-green)" ] || fail 'memory denial started or created a candidate'
  else
    [ -d "$(state_path sub2api-green)" ] || fail 'test did not exercise the warmed candidate'
  fi
done
rm -f "$APP_DIR/.sub2api-release-memory.json" "$APP_DIR/scripts/sub2api-memory-pressure.py" "$FAKE_BIN/timeout"

# The Caddy switch publishes recovery authority before its first in-place
# write. A remount failure after the startup file write must restore host,
# startup, and active views and remove only the completed transaction.
rm -rf "$(state_path sub2api-green)"
printf 'reverse_proxy sub2api:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_ACTIVE_FILE"
rm -f "$NSENTER_FAIL_MARKER" "$APP_DIR/.sub2api-blue-green-caddy-transaction.env"
: >"$CALLS"
if FAKE_DOCKER_CADDY_FLOW=true FAKE_NSENTER_FAIL_RO_ONCE=true \
  run_helper >"$OUTPUT" 2>&1; then
  fail 'forced Caddy startup remount failure was accepted'
fi
assert_contains "$OUTPUT" 'restored interrupted Caddy upstream switch before exit'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api:8080'
[ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'completed automatic Caddy restoration retained its transaction'

# If every read-only remount fails, automatic recovery must retain authority
# and the EXIT trap must report that its final safety remount also failed. A
# later clean invocation recovers all three views and stops before a new switch.
printf 'reverse_proxy sub2api:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_ACTIVE_FILE"
: >"$CALLS"
if FAKE_DOCKER_CADDY_FLOW=true FAKE_NSENTER_FAIL_RO_ALWAYS=true \
  run_helper >"$OUTPUT" 2>&1; then
  fail 'persistent Caddy startup remount failure was accepted'
fi
assert_contains "$OUTPUT" 'Caddy startup bind may still be read-write after recovery'
[ -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'failed final safety remount discarded Caddy recovery authority'
if FAKE_DOCKER_CADDY_FLOW=true run_helper >"$OUTPUT" 2>&1; then
  fail 'clean retry after a persistent remount failure continued as a new release'
fi
assert_contains "$OUTPUT" 'recovered the interrupted Caddy upstream switch; rerun the release'
[ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'clean retry did not clear the retained remount-failure transaction'

# A process killed after publication cannot run EXIT cleanup. Simulate its
# durable state and require the next release invocation to recover and stop,
# rather than continuing a new release on an ambiguous Caddy view.
caddy_backup="$APP_DIR/Caddyfile.bak-blue-green-20260902-000000.recovery"
caddy_candidate="$APP_DIR/Caddyfile.after-blue-green-20260902-000000.recovery"
printf 'reverse_proxy sub2api:8080\n' >"$caddy_backup"
printf 'reverse_proxy sub2api-green:8080\n' >"$caddy_candidate"
printf 'reverse_proxy sub2api-green:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_ACTIVE_FILE"
before_sha="$(sha256sum "$caddy_backup" | awk '{print $1}')"
after_sha="$(sha256sum "$caddy_candidate" | awk '{print $1}')"
{
  printf 'CADDYFILE=%s\n' "$APP_DIR/Caddyfile"
  printf 'BACKUP_PATH=%s\n' "$caddy_backup"
  printf 'CANDIDATE_PATH=%s\n' "$caddy_candidate"
  printf 'BEFORE_SHA=%s\n' "$before_sha"
  printf 'AFTER_SHA=%s\n' "$after_sha"
  printf 'UPSTREAM_FROM=sub2api:8080\n'
  printf 'UPSTREAM_TO=sub2api-green:8080\n'
} >"$APP_DIR/.sub2api-blue-green-caddy-transaction.env"
chmod 600 "$APP_DIR/.sub2api-blue-green-caddy-transaction.env"
: >"$CALLS"
# Recovery must remain possible even when the newly introduced route verifier
# was not installed before the process was interrupted. The Caddy/upstream
# invariants still run; only the optional route evidence is downgraded.
rm -f "$ROUTE_VERIFIER"
if FAKE_DOCKER_CADDY_FLOW=true run_helper >"$OUTPUT" 2>&1; then
  fail 'retained Caddy switch recovery continued as a new release'
fi
assert_contains "$OUTPUT" 'recovered the interrupted Caddy upstream switch; rerun the release'
assert_contains "$OUTPUT" 'image route contract could not be verified'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api:8080'
[ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'successful retained-transaction recovery did not clear its state'

cat >"$ROUTE_VERIFIER" <<'EOF'
#!/usr/bin/env bash
cat >/dev/null
EOF
chmod +x "$ROUTE_VERIFIER"

# The clean retry may now complete and must commit the transaction only after
# all three Caddy views converge on the target generation.
: >"$CALLS"
FAKE_DOCKER_CADDY_FLOW=true run_helper >"$OUTPUT" 2>&1
assert_contains "$OUTPUT" 'Caddy upstream switch committed; rollback backup retained'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api-green:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api-green:8080'
[ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'successful Caddy switch retained its recovery transaction'

# Rollback uses OLD/NEW in the opposite direction of a forward release. A
# normal-final source (false) may therefore need to switch back to a Phase-A
# target (true). The explicit preserve-source selector must validate and keep
# the target's exact legacy setting instead of applying the failed source mode.
rollback_source_env="$TEST_ROOT/rollback-source.env"
rollback_target_env="$TEST_ROOT/rollback-target.env"
rollback_source_mounts="$TEST_ROOT/rollback-source.mounts"
rollback_target_mounts="$TEST_ROOT/rollback-target.mounts"
{
  cat "$RUNTIME_ENV"
  printf '%s\n' \
    'PGSSLROOTCERT=/etc/sub2api-db-ca/ca.crt' \
    'SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state' \
    'SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state' \
    'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token' \
    'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=false'
} >"$rollback_source_env"
{
  cat "$RUNTIME_ENV"
  printf '%s\n' \
    'PGSSLROOTCERT=/etc/sub2api-db-ca/ca.crt' \
    'SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state' \
    'SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state' \
    'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token' \
    'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true'
} >"$rollback_target_env"
printf '%s\n' \
  'volume|sub2api_sub2api_data|/app/data|true' \
  "bind|$CA_FILE|/etc/sub2api-db-ca/ca.crt|false" \
  "bind|$CA_FILE|/etc/ssl/certs/sub2api-db-ca.pem|false" \
  "bind|$TRAFFIC_STATE_FILE|/run/sub2api-runtime/traffic-state|false" \
  "bind|$BACKGROUND_STATE_DIR/sub2api-green|/run/sub2api-runtime/background-state|false" \
  "bind|$HEALTH_TOKEN_FILE|/run/sub2api-runtime/health-token|false" >"$rollback_source_mounts"
printf '%s\n' \
  'volume|sub2api_sub2api_data|/app/data|true' \
  "bind|$CA_FILE|/etc/sub2api-db-ca/ca.crt|false" \
  "bind|$CA_FILE|/etc/ssl/certs/sub2api-db-ca.pem|false" \
  "bind|$TRAFFIC_STATE_FILE|/run/sub2api-runtime/traffic-state|false" \
  "bind|$BACKGROUND_STATE_DIR/sub2api|/run/sub2api-runtime/background-state|false" \
  "bind|$HEALTH_TOKEN_FILE|/run/sub2api-runtime/health-token|false" >"$rollback_target_mounts"
printf 'standby\n' >"$BACKGROUND_STATE_DIR/sub2api"
make_state sub2api-green sub2api:new true unless-stopped "$rollback_source_env" "$rollback_source_mounts"
make_state sub2api sub2api:old true unless-stopped "$rollback_target_env" "$rollback_target_mounts"
printf 'reverse_proxy sub2api-green:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_ACTIVE_FILE"
: >"$CALLS"
if FAKE_DOCKER_CADDY_FLOW=true \
  HELPER_OLD_CONTAINER=sub2api-green \
  HELPER_NEW_CONTAINER=sub2api \
  HELPER_NEW_IMAGE=sub2api:old \
  PRESERVE_SOURCE_CONTAINER=sub2api \
  REQUEST_BODY_CONTRACT_ENFORCED=false \
  run_helper >"$OUTPUT" 2>&1; then
  :
else
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'rollback-shaped preserve release rejected the original target mode'
fi
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$(state_path sub2api)/env" 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE=true'
assert_not_contains "$(state_path sub2api)/env" 'CODEX_TURN_STATE_PANEL_URL='
assert_not_contains "$(state_path sub2api)/env" 'CODEX_TURN_STATE_PANEL_TOKEN_FILE='

# Recovery can also start with the Caddy-selected container absent (for
# example after an interrupted cleanup). With the audited isolated-old mode,
# preserve the running fallback's exact mode as the source of expectation and
# complete the switch without requiring the missing old container.
absent_target_env="$TEST_ROOT/absent-target.env"
absent_target_mounts="$TEST_ROOT/absent-target.mounts"
{
  cat "$RUNTIME_ENV"
  printf '%s\n' \
    'PGSSLROOTCERT=/etc/sub2api-db-ca/ca.crt' \
    'SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state' \
    'SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state' \
    'SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token'
} >"$absent_target_env"
cp "$rollback_target_mounts" "$absent_target_mounts"
make_state sub2api sub2api:old true unless-stopped "$absent_target_env" "$absent_target_mounts"
rm -rf "$(state_path sub2api-green)"
printf 'reverse_proxy sub2api-green:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_ACTIVE_FILE"
: >"$CALLS"
# Isolated-old fallback is also a recovery action. It must be able to restore
# the serving generation when route evidence is unavailable.
rm -f "$ROUTE_VERIFIER"
if FAKE_DOCKER_CADDY_FLOW=true \
  HELPER_OLD_CONTAINER=sub2api-green \
  HELPER_NEW_CONTAINER=sub2api \
  HELPER_NEW_IMAGE=sub2api:old \
  ALLOW_ISOLATED_OLD_CONTAINER=true \
  REMOVE_EXISTING_NEW_CONTAINER=false \
  PRESERVE_SOURCE_CONTAINER=sub2api \
  REQUEST_BODY_CONTRACT_ENFORCED=false \
  run_helper >"$OUTPUT" 2>&1; then
  :
else
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'active-absent isolated recovery was rejected'
fi
assert_contains "$OUTPUT" 'image route contract could not be verified'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api:8080'
assert_not_contains "$(state_path sub2api)/env" 'SUB2API_FIXED_EGRESS_COMPATIBILITY_MODE='

cat >"$ROUTE_VERIFIER" <<'EOF'
#!/usr/bin/env bash
cat >/dev/null
EOF
chmod +x "$ROUTE_VERIFIER"

# Caddy can apply a reload before returning a failure. A helper launched by the
# server coordinator must mark that durable boundary before the call, retain
# the transaction on failure, and refuse a later generic helper invocation.
# Only the coordinator's explicit post-readiness action can restore old Caddy.
rm -rf "$(state_path sub2api-green)"
printf 'reverse_proxy sub2api:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api:8080\n' >"$CADDY_ACTIVE_FILE"
rm -f "$APP_DIR/.sub2api-blue-green-caddy-transaction.env"
: >"$CALLS"
if FAKE_DOCKER_CADDY_FLOW=true FAKE_CADDY_RELOAD_FAIL_AFTER_APPLY=true \
  SERVER_WRAPPER_OWNS_CADDY_RECOVERY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'ambiguous live Caddy reload failure was accepted'
fi
assert_contains "$OUTPUT" 'retained Caddy upstream switch after a live reload attempt'
assert_contains "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" 'RECOVERY_OWNER=server-wrapper'
assert_contains "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" 'LIVE_RELOAD_ATTEMPTED=true'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api-green:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api-green:8080'
if FAKE_DOCKER_CADDY_FLOW=true run_helper >"$OUTPUT" 2>&1; then
  fail 'generic helper recovered a wrapper-owned exposed Caddy transaction'
fi
assert_contains "$OUTPUT" 'may have exposed the candidate'
[ -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'generic helper discarded the retained exposure transaction'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api-green:8080'
if ! FAKE_DOCKER_CADDY_FLOW=true SERVER_WRAPPER_OWNS_CADDY_RECOVERY=true \
  CADDY_SWITCH_RECOVERY_ACTION=restore-after-refund-gate \
  REMOVE_EXISTING_NEW_CONTAINER=false run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'coordinator-gated Caddy restoration was rejected'
fi
assert_contains "$OUTPUT" 'guarded Caddy upstream restoration completed'
assert_contains "$APP_DIR/Caddyfile" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_STARTUP_FILE" 'reverse_proxy sub2api:8080'
assert_contains "$CADDY_ACTIVE_FILE" 'reverse_proxy sub2api:8080'
[ ! -e "$APP_DIR/.sub2api-blue-green-caddy-transaction.env" ] \
  || fail 'guarded Caddy restoration retained its completed transaction'

# Warning-only route evidence is reserved for rollback/recovery. An ambient
# flag on an ordinary release must fail before Docker or Caddy is touched.
: >"$CALLS"
if ROUTE_CONTRACT_WARN_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'ordinary blue-green release accepted route-contract warning mode'
fi
assert_contains "$OUTPUT" 'route-contract warning mode is reserved for rollback/recovery'
[ ! -s "$CALLS" ] || fail 'warning-mode guard touched Docker before rejecting an ordinary release'

# Tokyo ingest is a managed triple. Never accept an enabled listener without a
# secret, echo the signing material, or reuse a candidate after key rotation.
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
if DIGITAL_HUMAN_TOKYO_INGEST_ENABLED=true DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL=https://ingest.example \
  PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'Tokyo ingest accepted missing signing secret'
fi
assert_contains "$OUTPUT" 'invalid Tokyo ingest credential'
tokyo_fixture='test-only-tokyo-ingest-signing-material-12345'
if ! DIGITAL_HUMAN_TOKYO_INGEST_ENABLED=true DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL=https://ingest.example \
  DIGITAL_HUMAN_TOKYO_INGEST_SECRET="$tokyo_fixture" PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'Tokyo ingest managed configuration rejected'
fi
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_TOKYO_INGEST_ENABLED=true'
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL=https://ingest.example'
assert_contains "$(state_path sub2api-green)/env" "DIGITAL_HUMAN_TOKYO_INGEST_SECRET=$tokyo_fixture"
assert_not_contains "$OUTPUT" "$tokyo_fixture"
assert_not_contains "$CALLS" "$tokyo_fixture"
if DIGITAL_HUMAN_TOKYO_INGEST_ENABLED=true DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL=https://ingest.example \
  DIGITAL_HUMAN_TOKYO_INGEST_SECRET="$tokyo_fixture-rotated" PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'Tokyo ingest reused stale signing material'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" "$tokyo_fixture"

# Managed Digital Human runtime credentials merge per-key without clobbering
# inherited sibling provider credentials and never echo values to logs.
rm -rf "$(state_path sub2api-green)"
printf '%s\n'  'DIGITAL_HUMAN_RUNNINGHUB_API_KEY=rh-inherited-fixture' 'DIGITAL_HUMAN_VIDU_API_KEY=vidu-inherited-fixture' 'DIGITAL_HUMAN_HEYGEN_API_KEY=heygen-inherited-fixture' >>"$(state_path sub2api)/env"
if ! DIGITAL_HUMAN_MODAL_TOKEN='modal-secret-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'managed Digital Human credential override failed'
fi
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_MODAL_TOKEN=modal-secret-fixture'
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_RUNNINGHUB_API_KEY=rh-inherited-fixture'
assert_not_contains "$OUTPUT" 'modal-secret-fixture'
assert_not_contains "$OUTPUT" 'rh-inherited-fixture'
assert_not_contains "$CALLS" 'modal-secret-fixture'
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_VIDU_API_KEY=vidu-inherited-fixture'
assert_not_contains "$OUTPUT" 'vidu-inherited-fixture'
if DIGITAL_HUMAN_MODAL_TOKEN='modal-secret-fixture' DIGITAL_HUMAN_VIDU_API_KEY='vidu-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated container with stale Vidu credential was reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" 'vidu-rotated-fixture'

assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_HEYGEN_API_KEY=heygen-inherited-fixture'
assert_not_contains "$OUTPUT" 'heygen-inherited-fixture'
if DIGITAL_HUMAN_MODAL_TOKEN='modal-secret-fixture' DIGITAL_HUMAN_HEYGEN_API_KEY='heygen-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated container with stale HeyGen credential was reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" 'heygen-rotated-fixture'

# CR/LF injection in Digital Human credentials must fail closed before touching Docker and never echo secrets.
: >"$CALLS"
if DIGITAL_HUMAN_MODAL_TOKEN=$'modal-bad\ninjected-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'multiline Digital Human credential was accepted'
fi
assert_contains "$OUTPUT" 'invalid digital human credential value for DIGITAL_HUMAN_MODAL_TOKEN'
assert_not_contains "$OUTPUT" 'injected-fixture'
assert_not_contains "$OUTPUT" 'modal-bad'
[ ! -s "$CALLS" ] || fail 'invalid Digital Human credential touched Docker before failing'

# Reusing a precreated container with a rotated Digital Human token must fail closed
# in external mode, and succeed cleanly once the stale candidate is removed.
: >"$CALLS"
if DIGITAL_HUMAN_MODAL_TOKEN='modal-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'stale precreated container with old Digital Human token was mistakenly reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" 'modal-rotated-fixture'
assert_not_contains "$OUTPUT" 'modal-secret-fixture'
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
if ! DIGITAL_HUMAN_MODAL_TOKEN='modal-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'rotated Digital Human credential recreate failed'
fi
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_MODAL_TOKEN=modal-rotated-fixture'
assert_not_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_MODAL_TOKEN=modal-secret-fixture'
assert_not_contains "$OUTPUT" 'modal-rotated-fixture'

# Full expected-set drift check (R3-12): when only DIGITAL_HUMAN_MODAL_TOKEN is
# overridden, a precreated candidate whose inherited sibling key
# DIGITAL_HUMAN_RUNNINGHUB_API_KEY has drifted (or been dropped) must NEVER be reused.
sed -i.bak 's/^DIGITAL_HUMAN_RUNNINGHUB_API_KEY=.*/DIGITAL_HUMAN_RUNNINGHUB_API_KEY=rh-drifted-stale-fixture/' "$(state_path sub2api-green)/env"
rm -f "$(state_path sub2api-green)/env.bak"
: >"$CALLS"
if DIGITAL_HUMAN_MODAL_TOKEN='modal-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated container with drifted inherited sibling Digital Human credential was mistakenly reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" 'rh-drifted-stale-fixture'
assert_not_contains "$OUTPUT" 'rh-inherited-fixture'
assert_not_contains "$OUTPUT" 'modal-rotated-fixture'

# Even with NO forward Digital Human overrides set, an unexpected/drifted
# managed credential left in a stale precreated candidate must refuse reuse.
rm -rf "$(state_path sub2api-green)"
if ! DIGITAL_HUMAN_MODAL_TOKEN='modal-rotated-fixture' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'recreate before no-override drift test failed'
fi
: >"$CALLS"
if PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated container retaining unrequested DIGITAL_HUMAN_MODAL_TOKEN was mistakenly reused when source lacked it'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
assert_not_contains "$OUTPUT" 'modal-rotated-fixture'

# Explicit revocation via SUB2API_DIGITAL_HUMAN_REVOKE_KEYS refuses stale reuse and strips on recreate.
printf '%s\n' 'DIGITAL_HUMAN_MODAL_TOKEN=modal-old-source-fixture' >>"$(state_path sub2api)/env"
if SUB2API_DIGITAL_HUMAN_REVOKE_KEYS='DIGITAL_HUMAN_MODAL_TOKEN,DIGITAL_HUMAN_VIDU_API_KEY,DIGITAL_HUMAN_HEYGEN_API_KEY' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  fail 'precreated container retaining revoked Digital Human token was mistakenly reused'
fi
assert_contains "$OUTPUT" 'existing external precreated target does not match'
rm -rf "$(state_path sub2api-green)"
: >"$CALLS"
if ! SUB2API_DIGITAL_HUMAN_REVOKE_KEYS='DIGITAL_HUMAN_MODAL_TOKEN,DIGITAL_HUMAN_VIDU_API_KEY,DIGITAL_HUMAN_HEYGEN_API_KEY' PRECREATE_ONLY=true run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'explicit Digital Human credential revocation failed'
fi
assert_not_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_MODAL_TOKEN='
assert_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_RUNNINGHUB_API_KEY=rh-inherited-fixture'

assert_not_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_VIDU_API_KEY='
assert_not_contains "$(state_path sub2api-green)/env" 'DIGITAL_HUMAN_HEYGEN_API_KEY='

# Historical recovery ignores forward pool settings (even invalid ones) and credentials.
make_state sub2api sub2api:old true unless-stopped "$absent_target_env" "$absent_target_mounts"
printf '%s\n' DATABASE_MAX_OPEN_CONNS=30 DATABASE_MAX_IDLE_CONNS=10 \
  DATABASE_CONN_MAX_LIFETIME_MINUTES=60 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=15 \
  REDIS_POOL_SIZE=256 REDIS_MIN_IDLE_CONNS=20 >>"$(state_path sub2api)/env"
rm -rf "$(state_path sub2api-green)"
printf 'reverse_proxy sub2api-green:8080\n' >"$APP_DIR/Caddyfile"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_STARTUP_FILE"
printf 'reverse_proxy sub2api-green:8080\n' >"$CADDY_ACTIVE_FILE"
if ! FAKE_DOCKER_CADDY_FLOW=true \
  DATABASE_MAX_OPEN_CONNS=invalid DATABASE_MAX_IDLE_CONNS=6 \
  DATABASE_CONN_MAX_LIFETIME_MINUTES=30 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=5 \
  REDIS_POOL_SIZE=128 REDIS_MIN_IDLE_CONNS=10 \
  DIGITAL_HUMAN_MODAL_TOKEN='forward-only-modal-secret' \
  HELPER_OLD_CONTAINER=sub2api-green \
  HELPER_NEW_CONTAINER=sub2api \
  HELPER_NEW_IMAGE=sub2api:old \
  ALLOW_ISOLATED_OLD_CONTAINER=true \
  REMOVE_EXISTING_NEW_CONTAINER=false \
  PRESERVE_SOURCE_CONTAINER=sub2api \
  REQUEST_BODY_CONTRACT_ENFORCED=false \
  run_helper >"$OUTPUT" 2>&1; then
  sed -n '1,200p' "$OUTPUT" >&2
  fail 'historical isolated recovery failed when forward Digital Human token was set'
fi
assert_not_contains "$(state_path sub2api)/env" 'DIGITAL_HUMAN_MODAL_TOKEN='
assert_not_contains "$OUTPUT" 'forward-only-modal-secret'
assert_pool_env "$(state_path sub2api)/env" 30 10 60 15 256 20

printf 'Blue-green external runtime mock tests passed.\n'
