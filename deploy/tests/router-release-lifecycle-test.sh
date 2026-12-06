#!/usr/bin/env bash
set -Eeuo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT="$(mktemp -d "${TMPDIR:-/tmp}/sub2api-router-lifecycle.XXXXXX")"
trap 'rm -rf -- "$ROOT"' EXIT
# shellcheck source=deploy/sub2api-router-release-lifecycle.sh disable=SC1091
. "$DIR/sub2api-router-release-lifecycle.sh"

PLACEHOLDER_REV='0123456789abcdef0123456789abcdef01234567'
PLACEHOLDER_IMAGE="sha256:$(printf '%064d' 1)"
CONTAINER_ID="$(printf '%064d' 2)"
OLD_CONTAINER=sub2api-blue
NEW_CONTAINER=sub2api-green
REAL_REQUEST_PROBE_ENABLED=false
APP_DIR="$ROOT"
LOG_DIR="$ROOT"
SWITCH_LOG="$ROOT/switch.log"
LOCAL_RELEASE_STATE_FILE_HOST="$ROOT/local-release.env"
RUN_ID=fixture
CADDY_CONTAINER=sub2api-caddy
DRAIN_CADDY_CONFIG_PATH=/etc/caddy/Caddyfile
MAINTENANCE_LOCK_FILE="$ROOT/maintenance.lock"
DRAIN_INTERVAL_SECONDS=60
DRAIN_ACTIVE_WINDOW_SECONDS=600
DRAIN_RETRY_DELAY_SECONDS=3600
DRAIN_MAX_RUNTIME_SECONDS=0
DRAIN_MONITOR_SCRIPT="$DIR/sub2api-drain-monitor.sh"
BLUE_GREEN_SCRIPT="$DIR/sub2api-blue-green-release.sh"
NODE_STATE_DIR="$ROOT"
COMMIT="$PLACEHOLDER_REV"
IMAGE=sub2api:auto-fixture
FAILURE=none

events="$ROOT/events"
note() { printf '%s\n' "$*" >>"$events"; }
log() { printf '%s\n' "$*"; }
die() { printf '%s\n' "$*" >&2; exit 1; }
sleep() { :; } # Timeline stages are deterministic here; proxy rehearsal uses real time.
router_origin_ok() { [ "$FAILURE" != origin ]; }
router_verify_views() { [ "$FAILURE" != views ]; }
router_healthy_slot() { [ "$1" != "$NEW_CONTAINER" ] || [ "$FAILURE" != unhealthy ]; }
read_runtime_traffic_state() { printf 'accepting\n'; }
sub2api_router_memory_gate() {
  note "memory $2"
  [ "$FAILURE" != memory ]
}
router_reviewed_image_id() {
  [ "$FAILURE" != identity ] && [ "$2" = "$COMMIT" ] || return 1
  printf '%s\n' "$PLACEHOLDER_IMAGE"
}
sub2api_router_percent() { case "$1" in sub2api-blue) echo 0;; sub2api-green) echo 100;; *) return 1;; esac; }
route_slot() { case "$(cat "$ROOT/route")" in 0) echo sub2api-blue;; 100) echo sub2api-green;; *) return 1;; esac; }

sub2api_router() {
  local action="$1" current next
  shift
  case "$action" in
    begin)
      [ ! -e "$ROOT/intent" ] || return 1
      printf '%s %s %s %s %s\n' "$@" >"$ROOT/intent"
      printf 'false\n' >"$ROOT/exposed"
      printf 'false\n' >"$ROOT/prepared"
      ;;
    prepared) printf 'true\n' >"$ROOT/prepared" ;;
    intent)
      [ -f "$ROOT/intent" ] || return 1
      printf '%s %s %s\n' "$(cat "$ROOT/intent")" "$(cat "$ROOT/prepared")" "$(cat "$ROOT/exposed")"
      ;;
    idle) [ ! -e "$ROOT/intent" ] ;;
    selected) route_slot ;;
    status|live) cat "$ROOT/route" ;;
    errors)
      current="$(cat "$ROOT/route")"
      if [ "$FAILURE" = canary ] && [ "$current" = 5 ]; then printf '1 0 0\n'; else printf '0 0 0\n'; fi
      ;;
    change)
      current="$1"; next="$2"
      [ "$(cat "$ROOT/route")" = "$current" ] || return 1
      note "route $current->$next"
      [ "$next" = 0 ] || printf 'true\n' >"$ROOT/exposed"
      printf '%s\n' "$next" >"$ROOT/route"
      ;;
    escalate)
      [ "$(cat "$ROOT/prepared")" = true ] || return 1
      note "escalate $1"
      printf '%s %s %s %s %s\n' "$OLD_CONTAINER" "$NEW_CONTAINER" "$COMMIT" "$PLACEHOLDER_IMAGE" "$1" >"$ROOT/intent"
      ;;
    empty) [ "$FAILURE" != sessions ] ;;
    shutdown-source)
      [ "$(route_slot)" = "$NEW_CONTAINER" ] && [ ! -e "$LOCAL_RELEASE_STATE_FILE_HOST" ] || return 1
      note 'disconnect old'
      ;;
    clear-intent) rm -- "$ROOT/intent"; note 'clear-intent' ;;
    *) die "unexpected controller operation $action" ;;
  esac
}

run_node_state() {
  local slot
  case "$1" in
    status)
      slot="$(route_slot)" || return 1
      [ "$(cat "$ROOT/owner")" = "$slot" ] || return 1
      printf 'traffic=accepting active_container=%s background=active\n' "$slot"
      ;;
    local-standby) cp "$ROOT/intent" "$LOCAL_RELEASE_STATE_FILE_HOST"; note 'standby candidate' ;;
    commit-local)
      [ "$FAILURE" != owner ] && [ "$(route_slot)" = "$NEW_CONTAINER" ] || return 1
      printf '%s\n' "$NEW_CONTAINER" >"$ROOT/owner"
      rm -- "$LOCAL_RELEASE_STATE_FILE_HOST"
      note 'commit ownership'
      ;;
    abort-local)
      [ "$(route_slot)" = "$OLD_CONTAINER" ] || return 1
      printf '%s\n' "$OLD_CONTAINER" >"$ROOT/owner"
      rm -- "$LOCAL_RELEASE_STATE_FILE_HOST"
      note 'restore ownership'
      ;;
    *) die "unexpected node-state operation $1" ;;
  esac
}

load_retained_local_release_identity() {
  [ -f "$LOCAL_RELEASE_STATE_FILE_HOST" ] || return 1
  read -r RETAINED_LOCAL_PREVIOUS RETAINED_LOCAL_CANDIDATE _ <"$LOCAL_RELEASE_STATE_FILE_HOST"
}
retained_transaction_value() { [ "$2" = final_background ] && printf 'active\n'; }
run_blue_green() {
  [[ " $* " == *" NEW_IMAGE=$PLACEHOLDER_IMAGE "* && " $* " == *" SUB2API_ROUTER_PREPARE_ONLY=true "* ]] || return 1
  printf 'true\n' >"$ROOT/candidate"
  note 'prepare exact candidate'
  [ "$FAILURE" != prepare ]
}
gate_post_switch_rollback_on_refund_readiness() {
  note 'refund gate'
  [ "$FAILURE" != refund ]
}

docker() {
  case "$1" in
    ps)
      if [[ " $* " == *sub2api-blue* ]]; then
        [ "$(cat "$ROOT/source")" = false ] || printf '%s\n' "$CONTAINER_ID"
      elif [ -f "$ROOT/candidate" ]; then
        printf '%s\n' "$CONTAINER_ID"
      fi
      ;;
    inspect)
      case "$4" in
        '{{.Image}}') printf '%s\n' "$PLACEHOLDER_IMAGE" ;;
        '{{.State.Running}}') cat "$ROOT/source" ;;
        *) die "unexpected docker inspect $*" ;;
      esac
      ;;
    rm) [ "$3" = "$CONTAINER_ID" ] || return 1; rm -- "$ROOT/candidate"; note 'discard candidate' ;;
    update) [ "$*" = 'update --restart=no sub2api-blue' ] || return 1; note 'disable old restart' ;;
    stop) [ "$2" = sub2api-blue ] || return 1; printf 'false\n' >"$ROOT/source"; note 'stop old' ;;
    *) die "unexpected docker operation $*" ;;
  esac
}

systemd-run() {
  [[ " $* " == *" --setenv=ROUTER_DRAIN_CONTAINER_ID=$CONTAINER_ID "* ]] || return 1
  for item in "$@"; do
    case "$item" in --setenv=DRAIN_CONTAINER=*) note "monitor ${item##*=}" ;; esac
  done
  [ "$FAILURE" != monitor ]
}

reset() {
  printf '0\n' >"$ROOT/route"
  printf 'true\n' >"$ROOT/source"
  printf '%s\n' "$OLD_CONTAINER" >"$ROOT/owner"
  rm -f -- "$ROOT/intent" "$ROOT/exposed" "$ROOT/prepared" "$ROOT/candidate" "$LOCAL_RELEASE_STATE_FILE_HOST"
  : >"$events"
  FAILURE=none
  CUTOVER_INCIDENT=none
}

has() { grep -Fxq -- "$1" "$events" || die "missing event: $1"; }
lacks() { if grep -Eq -- "$1" "$events"; then die "unexpected event: $1"; fi; }
expect_route() { [ "$(cat "$ROOT/route")" = "$1" ] || die "unexpected route (expected $1)"; }

run_case() {
  local expected="$1" rc
  shift
  set +e
  (set -Eeuo pipefail; "$@") >"$ROOT/output" 2>&1
  rc=$?
  set -e
  if [ "$rc" != "$expected" ]; then
    cat "$ROOT/output" "$events" >&2
    die "unexpected status $rc, wanted $expected: $*"
  fi
}

if [ "${1:-}" = --phase4-worker ]; then
  sync_worker_after_release() {
    [ "$1" = sub2api-green ] && [ "$2" = "$PLACEHOLDER_IMAGE" ] \
      && [ "$(route_slot)" = sub2api-green ] && [ "$(cat "$ROOT/owner")" = sub2api-green ] \
      && [ ! -e "$ROOT/intent" ] && [ ! -e "$LOCAL_RELEASE_STATE_FILE_HOST" ] \
      && grep -Fxq 'monitor sub2api-blue' "$events" || die 'Worker sync ran before router finalization'
    note 'worker-sync'
    [ "$FAILURE" != worker ]
  }
  RELEASE_WORKER_SYNC_ENABLED=true
  for result in 0 1; do
    reset
    if [ "$result" = 1 ]; then FAILURE=worker; fi
    run_case "$result" run_router_release
    expect_route 100
    has 'clear-intent'
    has 'worker-sync'
    lacks 'route 100->0|restore ownership|stop old'
    [ ! -e "$ROOT/intent" ] || die 'Worker sync left a router intent'
  done
  printf 'Phase4 router Worker sync is outside the completed transaction.\n'
  exit 0
fi

reset
run_case 0 run_router_release
expect_route 100
for step in '0->5' '5->25' '25->50' '50->100'; do has "route $step"; done
has 'monitor sub2api-blue'
has 'clear-intent'
lacks 'disconnect|stop old'

reset
CUTOVER_INCIDENT=INC-fixture
run_case 0 run_router_release
expect_route 100
has 'route 0->100'
lacks '0->5|monitor '
# No disconnect until both exclusive routing and background ownership hold.
test "$(grep -E '^(route|commit|disconnect|disable|stop|clear)' "$events")" = "$(printf '%s\n' \
  'route 0->100' 'commit ownership' 'disconnect old' 'disable old restart' 'stop old' 'clear-intent')"

for failure in identity prepare unhealthy views memory; do
  reset
  FAILURE="$failure"
  CUTOVER_INCIDENT=INC-fixture
  run_case 1 run_router_release
  expect_route 0
  lacks 'route |disconnect|stop old'
  if [ "$FAILURE" = memory ]; then
    has 'discard candidate'
    [ ! -e "$ROOT/intent" ] || die 'unexposed refused candidate was not cleaned up'
  elif [ "$FAILURE" = prepare ]; then
    FAILURE=none
    run_case 0 recover_router_release abort
    has 'discard candidate'
    expect_route 0
  fi
done

reset
FAILURE=canary
run_case 1 run_router_release
expect_route 5
lacks '5->|disconnect|stop old'
FAILURE=refund
run_case 1 recover_router_release abort
expect_route 5
lacks '5->|disconnect|stop old'
FAILURE=none
run_case 0 recover_router_release abort
expect_route 0
has 'refund gate'
has 'monitor sub2api-green'
lacks 'disconnect|stop old'

reset
FAILURE=canary
run_case 1 run_router_release
expect_route 5
FAILURE=none
CUTOVER_INCIDENT=INC-verified
run_case 1 recover_router_release finish "$(printf '%040d' 1)"
expect_route 5
lacks 'escalate|5->|disconnect|stop old'
run_case 0 recover_router_release finish "$PLACEHOLDER_REV"
expect_route 100
has 'escalate INC-verified'
has 'route 5->100'
has 'disconnect old'

reset
CUTOVER_INCIDENT=INC-fixture
FAILURE=owner
run_case 1 run_router_release
expect_route 100
lacks 'disconnect|stop old'
FAILURE=none
CUTOVER_INCIDENT=none
run_case 1 recover_router_release abort
expect_route 100
lacks 'disconnect|stop old'
run_case 1 recover_router_release finish
CUTOVER_INCIDENT=INC-other
run_case 1 recover_router_release finish "$PLACEHOLDER_REV"
lacks 'escalate|disconnect|stop old'
CUTOVER_INCIDENT=INC-fixture
run_case 0 recover_router_release finish "$PLACEHOLDER_REV"
has 'disconnect old'
has 'stop old'

reset
FAILURE=monitor
run_case 1 run_router_release
expect_route 100
has 'commit ownership'
[ -f "$ROOT/intent" ] || die 'an incomplete drain launch must retain the transaction'
FAILURE=none
run_case 0 recover_router_release finish
has 'monitor sub2api-blue'
has 'clear-intent'
lacks 'disconnect|stop old'

printf 'Router release lifecycle: default, emergency, headroom, failed canary, refund gate and interrupted handoff passed.\n'
