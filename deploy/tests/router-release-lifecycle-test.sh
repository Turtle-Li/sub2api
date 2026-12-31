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
router_origin_ok() {
  if [ -f "$ROOT/canary-error-on-final-origin" ] && [ "$(cat "$ROOT/route")" = 100 ]; then
    printf '1\n' >"$ROOT/error-count"
  fi
  if [ -f "$ROOT/canary-error-on-second-emergency-origin" ] && [ "$(cat "$ROOT/route")" = 100 ]; then
    local ocalls
    ocalls="$(cat "$ROOT/origin-calls" 2>/dev/null || printf '0\n')"
    ocalls=$((ocalls + 1))
    printf '%s\n' "$ocalls" >"$ROOT/origin-calls"
    if [ "$ocalls" -eq 2 ]; then
      printf '1\n' >"$ROOT/error-count"
    fi
  fi
  [ "$FAILURE" != origin ]
}
router_verify_views() { [ "$FAILURE" != views ]; }
read_runtime_traffic_state() { printf 'accepting\n'; }
sub2api_router_memory_gate() {
  note "memory $2"
  if [ -f "$ROOT/canary-error-on-memory-gate" ] && [ "$(cat "$ROOT/route")" = 50 ]; then
    printf '1\n' >"$ROOT/error-count"
  fi
  if [ -f "$ROOT/memory-transient-refusals" ]; then
    local stage_match remaining rc_code
    read -r stage_match remaining rc_code <"$ROOT/memory-transient-refusals"
    if [ "$2" = "$stage_match" ] && [ "$remaining" -gt 0 ]; then
      printf '%s %s %s\n' "$stage_match" "$((remaining - 1))" "$rc_code" >"$ROOT/memory-transient-refusals"
      if [ -f "$ROOT/canary-error-during-memory-retry" ]; then
        printf '1\n' >"$ROOT/error-count"
      fi
      return "$rc_code"
    fi
  fi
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
      if [ -f "$ROOT/error-count" ]; then
        printf '%s 0 0\n' "$(cat "$ROOT/error-count")"
      elif [ "$FAILURE" = canary ] && [ "$current" = 5 ]; then
        printf '1 0 0\n'
      else
        printf '0 0 0\n'
      fi
      ;;
    ready)
      local slot="$1"
      current="$(cat "$ROOT/route")"
      if [ "$slot" = "$NEW_CONTAINER" ]; then
        if [ "$FAILURE" = unhealthy ]; then
          printf 'release router: private HAProxy health is not UP for %s\n' "$slot" >&2
          return 1
        fi
        if [ -f "$ROOT/canary-error-on-ready" ] && [ "$current" = 50 ]; then
          local calls
          calls="$(cat "$ROOT/ready-calls" 2>/dev/null || printf '0\n')"
          calls=$((calls + 1))
          printf '%s\n' "$calls" >"$ROOT/ready-calls"
          if [ "$calls" -eq 3 ]; then
            printf '1\n' >"$ROOT/error-count"
          fi
        fi
        if [ -f "$ROOT/canary-error-on-pre100-ready" ] && [ "$current" = 50 ]; then
          local pcalls
          pcalls="$(cat "$ROOT/pre100-ready-calls" 2>/dev/null || printf '0\n')"
          pcalls=$((pcalls + 1))
          printf '%s\n' "$pcalls" >"$ROOT/pre100-ready-calls"
          # Calls 1..3 are canary observations, call 4 is pre-memory-gate, call 5 is post-memory-gate right before change 50->100.
          if [ "$pcalls" -eq 5 ]; then
            printf '1\n' >"$ROOT/error-count"
          fi
        fi
        if [ -f "$ROOT/canary-error-on-predrain-ready" ] && [ "$current" = 100 ]; then
          local dcalls
          dcalls="$(cat "$ROOT/predrain-ready-calls" 2>/dev/null || printf '0\n')"
          dcalls=$((dcalls + 1))
          printf '%s\n' "$dcalls" >"$ROOT/predrain-ready-calls"
          # At route=100: call 1 pre-finalization, call 2 finalize start, call 3 pre-handover, call 4 pre-drain.
          if [ "$dcalls" -eq 4 ]; then
            printf '1\n' >"$ROOT/error-count"
          fi
        fi
        if [ -f "$ROOT/canary-ready-fault" ] && [ "$current" = 25 ]; then
          local fault_mode remaining
          read -r fault_mode remaining <"$ROOT/canary-ready-fault"
          if [ "$remaining" -gt 0 ]; then
            printf '%s %s\n' "$fault_mode" "$((remaining - 1))" >"$ROOT/canary-ready-fault"
            case "$fault_mode" in
              transient)
                printf 'release router: private HAProxy health is not UP for %s\n' "$slot" >&2
                ;;
              address)
                printf 'release router: HAProxy address does not match the running container for %s\n' "$slot" >&2
                ;;
              stats)
                printf 'release router: missing or ambiguous HAProxy server stats for %s\n' "$slot" >&2
                ;;
            esac
            return 1
          fi
        fi
      fi
      ;;
    change)
      current="$1"; next="$2"
      shift 2
      while [ "$#" -gt 0 ]; do
        case "$1" in
          --reconcile) shift ;;
          --expected-errors)
            [ "$#" -ge 2 ] || return 1
            [ "$(sub2api_router errors "$NEW_CONTAINER")" = "$2" ] || return 1
            shift 2
            ;;
          *) return 1 ;;
        esac
      done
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
      while [ "$#" -gt 0 ]; do
        case "$1" in
          --expected-errors)
            [ "$#" -ge 2 ] || return 1
            [ "$(sub2api_router errors "$NEW_CONTAINER")" = "$2" ] || return 1
            shift 2
            ;;
          *) return 1 ;;
        esac
      done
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
  [[ " $* " == *" SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-enforce} "* ]] || return 1
  printf 'true\n' >"$ROOT/candidate"
  note 'prepare exact candidate'
  note "prepare payment readiness ${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-enforce}"
  [ "$FAILURE" != payment ] || return 1
  [ "$FAILURE" != prepare ]
}
check_unified_payment_readiness() {
  note "recover payment readiness $1 ${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-missing}"
  [ "${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-missing}" = warn ] || die 'recovery must force warning mode'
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
      local slot="$2" fmt="$4" route_now
      route_now="$(cat "$ROOT/route" 2>/dev/null || printf '0\n')"
      case "$fmt" in
        '{{.Image}}')
          if [ "$slot" = "$NEW_CONTAINER" ] && [ -f "$ROOT/canary-image-blip" ] && [ "$route_now" = 25 ]; then
            local remaining
            remaining="$(cat "$ROOT/canary-image-blip")"
            if [ "$remaining" -gt 0 ]; then
              printf '%s\n' "$((remaining - 1))" >"$ROOT/canary-image-blip"
              printf 'sha256:%064d\n' 9
              return 0
            fi
          fi
          printf '%s\n' "$PLACEHOLDER_IMAGE"
          ;;
        '{{.Id}} {{.Image}} {{.State.StartedAt}} {{.RestartCount}}')
          if [ "$slot" = "$NEW_CONTAINER" ] && [ -f "$ROOT/canary-restart" ] && [ "$route_now" = 25 ]; then
            printf '%s %s 2026-12-18T10:15:00Z 1\n' "$CONTAINER_ID" "$PLACEHOLDER_IMAGE"
          else
            printf '%s %s 2026-12-18T10:00:00Z 0\n' "$CONTAINER_ID" "$PLACEHOLDER_IMAGE"
          fi
          ;;
        '{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}')
          if [ "$slot" = "$NEW_CONTAINER" ] && [ -f "$ROOT/canary-docker-unhealthy-blip" ] && [ "$route_now" = 25 ]; then
            local remaining
            remaining="$(cat "$ROOT/canary-docker-unhealthy-blip")"
            if [ "$remaining" -gt 0 ]; then
              printf '%s\n' "$((remaining - 1))" >"$ROOT/canary-docker-unhealthy-blip"
              printf 'true unhealthy\n'
              return 0
            fi
          fi
          printf 'true healthy\n'
          ;;
        '{{with index .NetworkSettings.Networks'*'{{.IPAddress}}{{end}}')
          if [ "$slot" = "$NEW_CONTAINER" ]; then
            printf '172.20.0.6\n'
          else
            printf '172.20.0.4\n'
          fi
          ;;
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
  rm -f -- "$ROOT/intent" "$ROOT/exposed" "$ROOT/prepared" "$ROOT/candidate" \
    "$ROOT/canary-ready-fault" "$ROOT/canary-image-blip" "$ROOT/canary-restart" \
    "$ROOT/canary-docker-unhealthy-blip" "$ROOT/canary-error-on-ready" \
    "$ROOT/canary-error-on-memory-gate" "$ROOT/canary-error-on-final-origin" \
    "$ROOT/canary-error-on-pre100-ready" "$ROOT/canary-error-on-predrain-ready" \
    "$ROOT/canary-error-on-second-emergency-origin" \
    "$ROOT/memory-transient-refusals" "$ROOT/canary-error-during-memory-retry" \
    "$ROOT/error-count" "$ROOT/ready-calls" "$ROOT/pre100-ready-calls" \
    "$ROOT/predrain-ready-calls" "$ROOT/origin-calls" "$LOCAL_RELEASE_STATE_FILE_HOST"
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
has 'prepare payment readiness enforce'
for step in '0->5' '5->25' '25->50' '50->100'; do has "route $step"; done
has 'memory before-switch'
has 'memory advance-switch'
[ "$(grep -Fc 'memory before-switch' "$events")" -eq 1 ] || die 'expected exactly 1 before-switch check for 0->5'
[ "$(grep -Fc 'memory advance-switch' "$events")" -eq 3 ] || die 'expected 3 advance-switch checks for 5->25->50->100'
has 'monitor sub2api-blue'
has 'clear-intent'
lacks 'disconnect|stop old'

# Transient memory-pressure refusal (exit code 1) during exposed canary promotion retries and completes.
reset
printf 'advance-switch 2 1\n' >"$ROOT/memory-transient-refusals"
run_case 0 run_router_release
expect_route 100
for step in '0->5' '5->25' '25->50' '50->100'; do has "route $step"; done
has 'clear-intent'

# Non-retryable memory evidence error (exit code 2) fails closed immediately without retrying.
reset
printf 'advance-switch 5 2\n' >"$ROOT/memory-transient-refusals"
run_case 1 run_router_release
expect_route 5
[ "$(grep -Fc 'memory advance-switch' "$events")" -eq 1 ] || die 'exit code 2 memory error must not retry'
lacks '5->25|clear-intent|disconnect|stop old'
[ -f "$ROOT/intent" ] || die 'non-retryable memory error at 5% must retain intent'

# New 5xx occurring during a memory-gate retry wait stops retries and blocks exposure expansion.
reset
printf 'advance-switch 3 1\n' >"$ROOT/memory-transient-refusals"
printf '1\n' >"$ROOT/canary-error-during-memory-retry"
run_case 1 run_router_release
expect_route 5
[ "$(grep -Fc 'memory advance-switch' "$events")" -eq 1 ] || die '5xx during memory-gate retry wait must stop further retries'
lacks '5->25|clear-intent|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during memory-gate retry wait must retain intent'

reset
CUTOVER_INCIDENT=INC-fixture
run_case 0 run_router_release
expect_route 100
has 'route 0->100'
lacks '0->5|monitor '
# No disconnect until both exclusive routing and background ownership hold.
test "$(grep -E '^(route|commit|disconnect|disable|stop|clear)' "$events")" = "$(printf '%s\n' \
  'route 0->100' 'commit ownership' 'disconnect old' 'disable old restart' 'stop old' 'clear-intent')"

reset
SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=warn run_case 0 run_router_release
expect_route 100
has 'prepare payment readiness warn'

for failure in identity prepare payment unhealthy views memory; do
  reset
  FAILURE="$failure"
  CUTOVER_INCIDENT=INC-fixture
  run_case 1 run_router_release
  expect_route 0
  lacks 'route |disconnect|stop old'
  if [ "$FAILURE" = memory ]; then
    has 'discard candidate'
    [ ! -e "$ROOT/intent" ] || die 'unexposed refused candidate was not cleaned up'
  elif [ "$FAILURE" = prepare ] || [ "$FAILURE" = payment ]; then
    has 'prepare payment readiness enforce'
    [ "$(cat "$ROOT/prepared")" = false ] || die 'failed payment gate marked the target prepared'
    FAILURE=none
    run_case 0 recover_router_release abort
    has 'discard candidate'
    expect_route 0
  fi
done

# Transient single HAProxy check blip during canary with zero 5xx recovers without aborting.
reset
printf 'transient 1\n' >"$ROOT/canary-ready-fault"
run_case 0 run_router_release
expect_route 100
for step in '0->5' '5->25' '25->50' '50->100'; do has "route $step"; done
has 'clear-intent'

# Persistent HAProxy health failure during canary still fails closed and retains intent at stage 25.
reset
printf 'transient 5\n' >"$ROOT/canary-ready-fault"
run_case 1 run_router_release
expect_route 25
lacks '25->50|disconnect|stop old'
[ -f "$ROOT/intent" ] || die 'persistent canary health failure must retain the router intent'

# Non-retryable faults (even a single-call transient image mismatch, Docker unhealthy,
# container restart, HAProxy address mismatch, or missing HAProxy stats) must fail immediately.
reset
printf '1\n' >"$ROOT/canary-image-blip"
run_case 1 run_router_release
expect_route 25
lacks '25->50|disconnect|stop old'
[ -f "$ROOT/intent" ] || die 'transient image drift must fail immediately without retry'

reset
printf '1\n' >"$ROOT/canary-restart"
run_case 1 run_router_release
expect_route 25
lacks '25->50|disconnect|stop old'
[ -f "$ROOT/intent" ] || die 'container restart during canary must fail immediately'

reset
printf '1\n' >"$ROOT/canary-docker-unhealthy-blip"
run_case 1 run_router_release
expect_route 25
lacks '25->50|disconnect|stop old'
[ -f "$ROOT/intent" ] || die 'Docker unhealthy state during canary must fail immediately without retry'

for non_retry_fault in address stats; do
  reset
  printf '%s 1\n' "$non_retry_fault" >"$ROOT/canary-ready-fault"
  run_case 1 run_router_release
  expect_route 25
  lacks '25->50|disconnect|stop old'
  [ -f "$ROOT/intent" ] || die "non-retryable HAProxy fault (${non_retry_fault}) must fail immediately"
done

# New 5xx occurring during the final ready check at stage 50 must block 50->100 promotion.
reset
printf '1\n' >"$ROOT/canary-error-on-ready"
run_case 1 run_router_release
expect_route 50
lacks '50->100|clear-intent|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during final canary check must block 50->100 and retain intent'

# New 5xx occurring during the memory gate before 50->100 must block exposure expansion.
reset
printf '1\n' >"$ROOT/canary-error-on-memory-gate"
run_case 1 run_router_release
expect_route 50
lacks '50->100|clear-intent|monitor sub2api-blue|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during pre-100 memory gate must block 50->100 and retain intent'

# New 5xx occurring during the final origin probe must block ownership commit, drain, and clear-intent.
reset
printf '1\n' >"$ROOT/canary-error-on-final-origin"
run_case 1 run_router_release
expect_route 100
lacks 'commit ownership|monitor sub2api-blue|clear-intent|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during final origin probe must block finalization and retain intent'

# New 5xx occurring during the last ready check right before 50->100 must block exposure expansion.
reset
printf '1\n' >"$ROOT/canary-error-on-pre100-ready"
run_case 1 run_router_release
expect_route 50
lacks '50->100|clear-intent|monitor sub2api-blue|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during final pre-100 ready check must block 50->100'

# New 5xx occurring during the pre-drain ready check must block drain launch and clear-intent.
reset
printf '1\n' >"$ROOT/canary-error-on-predrain-ready"
run_case 1 run_router_release
expect_route 100
lacks 'monitor sub2api-blue|clear-intent|disconnect|stop old'
[ -f "$ROOT/intent" ] || die '5xx during pre-drain ready check must block drain and clear-intent'

# New 5xx occurring during the second emergency origin probe must block shutdown-source, stop old, and clear-intent.
reset
CUTOVER_INCIDENT=INC-emergency-origin
printf '1\n' >"$ROOT/canary-error-on-second-emergency-origin"
run_case 1 run_router_release
expect_route 100
lacks 'disconnect old|stop old|clear-intent'
[ -f "$ROOT/intent" ] || die '5xx during second emergency origin probe must block disconnect and retain intent'

reset
FAILURE=canary
run_case 1 run_router_release
expect_route 5
lacks '5->|disconnect|stop old'
FAILURE=refund
SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=enforce run_case 1 recover_router_release abort
expect_route 5
lacks '5->|disconnect|stop old'
FAILURE=none
run_case 0 recover_router_release abort
expect_route 0
has 'refund gate'
has 'recover payment readiness sub2api-blue warn'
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
SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=enforce run_case 0 recover_router_release finish "$PLACEHOLDER_REV"
expect_route 100
has 'recover payment readiness sub2api-green warn'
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
