#!/usr/bin/env bash

set -Eeuo pipefail

TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MONITOR="${TEST_DIR}/../sub2api-drain-monitor.sh"
TEST_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/sub2api-drain-lock-test.XXXXXX")"
TEST_ROOT="$(cd "$TEST_ROOT" && pwd -P)"
FAKE_BIN="${TEST_ROOT}/bin"
EVENTS="${TEST_ROOT}/events.log"

cleanup() {
  rm -rf "$TEST_ROOT"
}
trap cleanup EXIT

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_before() {
  local first="$1"
  local second="$2"
  local first_line
  local second_line

  first_line="$(grep -nF -- "$first" "$EVENTS" | head -n 1 | cut -d: -f1 || true)"
  second_line="$(grep -nF -- "$second" "$EVENTS" | head -n 1 | cut -d: -f1 || true)"
  [ -n "$first_line" ] && [ -n "$second_line" ] && [ "$first_line" -lt "$second_line" ] \
    || fail "expected ${first} before ${second}"
}

mkdir -p "$FAKE_BIN" "${TEST_ROOT}/app"
printf 'reverse_proxy sub2api-green:8080\n' >"${TEST_ROOT}/app/Caddyfile"

cat >"${FAKE_BIN}/docker" <<'EOF'
#!/usr/bin/env bash
printf 'docker:%s\n' "$*" >>"$FAKE_EVENTS"
case "${1:-}" in
  ps)
    [ "${FAKE_BRIDGE_MODE:-}" != lookup-error ] || exit 1
    [ -z "${FAKE_BRIDGE:-}" ] || printf '%s\n' "$FAKE_BRIDGE"
    ;;
  inspect)
    case "${3:-} ${4:-}" in
      *State.Running*) printf 'true\n' ;;
      *State.Health*) printf 'healthy\n' ;;
      *'{{.Id}}'*) printf '%s\n' "$FAKE_CONTAINER_ID" ;;
    esac
    ;;
  exec)
    if [ "${2:-}" = -i ]; then
      # Exercise the actual in-container probe with a disposable /proc
      # fixture and deterministic HAProxy timestamps, including USR2 lag.
      export probe_root="${FAKE_EVENTS%/*}/bridge"
      mkdir -p "$probe_root/proc/2"
      printf '%s\n' "$FAKE_BRIDGE_MAP" >"$probe_root/map"
      printf 'btime 100\n' >"$probe_root/proc/stat"
      : >"$probe_root/cfg"
      started=$((200 * $8))
      case "${FAKE_BRIDGE_MODE:-}" in
        stale-worker) started=1 ;;
        runtime-*) printf 'stats socket /run/test.sock\n' >"$probe_root/cfg" ;;
      esac
      awk -v start="$started" 'BEGIN { printf "2 (haproxy)"; for (i=3;i<22;i++) printf " 0"; print " " start }' >"$probe_root/proc/2/stat"
      shift 3
      {
        printf '%s\n' 'stat() { echo 200; }'
        printf '%s\n' 'socat() { cat >/dev/null; if [ "$FAKE_BRIDGE_MODE" = runtime-stale ]; then echo "0xabcdef green 0"; else echo "0xabcdef green 100"; fi; }'
        sed -e 's|^map=.*|map="$probe_root/map"|' -e 's|^cfg=.*|cfg="$probe_root/cfg"|' -e 's| /proc/| "$probe_root"/proc/|g'
      } | "$@"
      exit $?
    fi
    if [ "${4:-}" = /run/router/route.map ]; then
      [ "${FAKE_BRIDGE_MODE:-}" != unreadable ] || exit 1
      printf '%s\n' "$FAKE_BRIDGE_MAP"
      exit 0
    fi
    case "$*" in
      *CADDY_CHECK_TEXT=sub2api-blue:8080*) exit 1 ;;
    esac
    exit 0
    ;;
  stop)
    exit 0
    ;;
  *)
    exit 1
    ;;
esac
EOF
chmod +x "${FAKE_BIN}/docker"

cat >"${FAKE_BIN}/flock" <<'EOF'
#!/usr/bin/env bash
printf 'flock:%s\n' "$*" >>"$FAKE_EVENTS"
if [ "${FAKE_FLOCK_MODE:-success}" = maintenance-locked ] && [ "${2:-}" = "8" ]; then
  exit 1
fi
exit 0
EOF
chmod +x "${FAKE_BIN}/flock"

cat >"${FAKE_BIN}/sleep" <<'EOF'
#!/usr/bin/env bash
printf 'sleep:%s\n' "$*" >>"$FAKE_EVENTS"
exit "${FAKE_SLEEP_RESULT:-0}"
EOF
chmod +x "${FAKE_BIN}/sleep"

cat >"${FAKE_BIN}/date" <<'EOF'
#!/usr/bin/env bash
if [ "${1:-}" = "-Is" ]; then
  printf '2026-08-25T00:00:00+00:00\n'
else
  /bin/date "$@"
fi
EOF
chmod +x "${FAKE_BIN}/date"

run_monitor() {
  env \
    PATH="${FAKE_BIN}:${PATH}" \
    FAKE_EVENTS="$EVENTS" \
    FAKE_FLOCK_MODE="${FAKE_FLOCK_MODE:-success}" \
    FAKE_SLEEP_RESULT="${FAKE_SLEEP_RESULT:-0}" \
    FAKE_CONTAINER_ID="${FAKE_CONTAINER_ID:-}" \
    FAKE_ROUTER_BUSY="${FAKE_ROUTER_BUSY:-false}" \
    APP_DIR="${TEST_ROOT}/app" \
    FAKE_BRIDGE="${FAKE_BRIDGE:-}" \
    FAKE_BRIDGE_MAP="${FAKE_BRIDGE_MAP:-}" \
    FAKE_BRIDGE_MODE="${FAKE_BRIDGE_MODE:-}" \
    SUB2_INT_BRIDGE_CONTAINER="${SUB2_INT_BRIDGE_CONTAINER:-sub2-int-bridge}" \
    DRAIN_CONTAINER="${FAKE_DRAIN:-sub2api-blue}" \
    ROUTER_DRAIN_CONTAINER_ID="${ROUTER_DRAIN_CONTAINER_ID:-}" \
    ACTIVE_CONTAINER="${FAKE_ACTIVE:-sub2api-green}" \
    REQUIRED_CADDY_UPSTREAM=sub2api-green:8080 \
    FORBIDDEN_CADDY_UPSTREAM=sub2api-blue:8080 \
    CADDY_CONTAINER=sub2api-caddy \
    CADDY_ACTIVE_CONFIG_PATH=/etc/caddy/Caddyfile \
    INTERVAL_SECONDS=1 \
    ACTIVE_WINDOW_SECONDS=1 \
    RETRY_DELAY_SECONDS=1 \
    MAX_RUNTIME_SECONDS=2 \
    STOP_DRAIN_CONTAINER=true \
    LOG_FILE="${TEST_ROOT}/monitor.log" \
    LOCK_FILE="${TEST_ROOT}/drain.lock" \
    PID_FILE="${TEST_ROOT}/drain.pid" \
    SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS=1 \
    SUB2API_MAINTENANCE_LOCK_FILE="${TEST_ROOT}/maintenance.lock" \
    /bin/bash "$MONITOR"
}

: >"$EVENTS"
run_monitor >/dev/null
grep -Fq -- 'flock:-n 8' "$EVENTS" || fail 'maintenance lock was not acquired'
grep -Fq -- 'docker:stop sub2api-blue' "$EVENTS" || fail 'drained container was not stopped'
grep -Fq -- 'wget -Y off -qO- http://127.0.0.1:2019/config/' "$EVENTS" \
  || fail 'active Caddy verification did not disable wget proxy inheritance'
grep -Fq -- 'curl --noproxy "*" -fsS http://127.0.0.1:2019/config/' "$EVENTS" \
  || fail 'active Caddy verification curl fallback did not bypass ambient proxies'
assert_before 'flock:-n 8' 'docker:stop sub2api-blue'

: >"$EVENTS"
if FAKE_FLOCK_MODE=maintenance-locked FAKE_SLEEP_RESULT=88 run_monitor >/dev/null 2>&1; then
  fail 'monitor unexpectedly completed while maintenance lock was held'
fi
grep -Fq -- 'flock:-n 8' "$EVENTS" || fail 'maintenance lock contention was not exercised'
if grep -Fq -- 'docker:stop sub2api-blue' "$EVENTS"; then
  fail 'drained container was stopped without the maintenance lock'
fi

router_scripts="${TEST_ROOT}/router-scripts"
mkdir -p "$router_scripts"
cp "$MONITOR" "${TEST_DIR}/../sub2api-maintenance-lock.sh" "$router_scripts/"
MONITOR="${router_scripts}/sub2api-drain-monitor.sh"
printf 'reverse_proxy sub2api-release-proxy:8080\n' >"${TEST_ROOT}/app/Caddyfile"
cat >"${router_scripts}/sub2api-release-router.sh" <<'EOF'
sub2api_router_percent() { case "$1" in sub2api-green) echo 100;; sub2api-blue) echo 0;; *) return 1;; esac; }
sub2api_router_verify_caddy() { :; }
sub2api_router() {
  case "$1" in
    selected) printf '%s\n' "$ACTIVE_CONTAINER" ;;
    ready) [ "$2" = "$ACTIVE_CONTAINER" ] ;;
    empty) printf 'router:empty %s\n' "$2" >>"$FAKE_EVENTS"; [ "$FAKE_ROUTER_BUSY" = false ] ;;
    *) return 1 ;;
  esac
}
EOF

ROUTER_DRAIN_CONTAINER_ID="$(printf '%064d' 1)"
FAKE_CONTAINER_ID="$(printf '%064d' 2)"
: >"$EVENTS"
if run_monitor >"$TEST_ROOT/stale.log" 2>&1; then
  fail 'a stale drain monitor was allowed to stop a replacement container'
fi
grep -Fq 'no longer matches sub2api-blue' "$TEST_ROOT/stale.log" || fail 'stale monitor identity was not checked'
if grep -Fq -- 'docker:stop' "$EVENTS"; then fail 'stale monitor stopped an unrelated generation'; fi

FAKE_CONTAINER_ID="$ROUTER_DRAIN_CONTAINER_ID"
: >"$EVENTS"
if FAKE_ROUTER_BUSY=true FAKE_SLEEP_RESULT=88 run_monitor >/dev/null 2>&1; then
  fail 'a live proxy session was reported as drained'
fi
grep -Fq -- 'router:empty sub2api-blue' "$EVENTS" || fail 'router session check did not run'
if grep -Fq -- 'docker:stop' "$EVENTS"; then fail 'a live proxy session was interrupted'; fi

: >"$EVENTS"
run_monitor >/dev/null
assert_before 'flock:-n 8' "docker:stop ${ROUTER_DRAIN_CONTAINER_ID}"
[ "$(grep -Fc 'router:empty sub2api-blue' "$EVENTS")" -eq 2 ] || fail 'router drain should recheck sessions under lock'

grep -Fq -- 'docker:ps --format' "$EVENTS" || fail 'missing bridge discovery'
if grep -Fq -- '/run/router/route.map' "$EVENTS"; then fail 'absent bridge queried'; fi

for mode in lag unreadable malformed stale-worker runtime-stale lookup-error; do
  : >"$EVENTS"
  map='green 100'
  case "$mode" in
    lag) map='green 75' ;;
    malformed) map=$'green 100\ngreen 0' ;;
  esac
  if FAKE_BRIDGE=sub2-int-bridge FAKE_BRIDGE_MODE="$mode" FAKE_BRIDGE_MAP="$map" FAKE_SLEEP_RESULT=88 run_monitor >"$TEST_ROOT/bridge.log" 2>&1; then
    fail "bridge $mode: stop unexpectedly succeeded"
  fi
  grep -Fq 'internal mTLS bridge has not converged' "$TEST_ROOT/bridge.log" || fail "bridge $mode: missing explanation"
  if grep -Fq 'docker:stop' "$EVENTS"; then fail "bridge $mode: old slot stopped"; fi
  assert_before 'flock:-n 8' 'docker:ps --format'
  assert_before 'flock:-u 8' 'sleep:1'
done

: >"$EVENTS"
FAKE_BRIDGE='stack-sub2-int-bridge-1 sub2-int-bridge' FAKE_BRIDGE_MODE=runtime-ok FAKE_BRIDGE_MAP='green 100' run_monitor >/dev/null
assert_before 'flock:-n 8' 'docker:exec stack-sub2-int-bridge-1 cat /run/router/route.map'
assert_before 'docker:exec -i stack-sub2-int-bridge-1' "docker:stop $ROUTER_DRAIN_CONTAINER_ID"

: >"$EVENTS"
FAKE_DRAIN=sub2api-green FAKE_ACTIVE=sub2api-blue SUB2_INT_BRIDGE_CONTAINER=custom-bridge \
  FAKE_BRIDGE=custom-bridge FAKE_BRIDGE_MAP='green 0' run_monitor >/dev/null
assert_before 'docker:exec custom-bridge cat /run/router/route.map' "docker:stop $ROUTER_DRAIN_CONTAINER_ID"

printf 'Drain monitor maintenance-lock tests passed.\n'
