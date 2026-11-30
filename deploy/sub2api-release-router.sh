#!/usr/bin/env bash
# Shared read boundary for callers that detect the private Caddy dial. Legacy
# direct installations do not depend on this library or the HAProxy service.

SUB2API_ROUTER_HELPER="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/sub2api-release-router.py"

sub2api_router() {
  [ -f "$SUB2API_ROUTER_HELPER" ] && [ ! -L "$SUB2API_ROUTER_HELPER" ] \
    && [ "$(stat -c '%u:%g:%a' -- "$SUB2API_ROUTER_HELPER")" = '0:0:750' ] || {
    printf 'ERROR: the protected release-router controller is unavailable\n' >&2
    return 1
  }
  /usr/bin/python3 -I -B "$SUB2API_ROUTER_HELPER" "$@"
}

sub2api_router_verify_caddy() {
  local file="$1" container="$2" startup_path="$3" host_sum startup_sum
  host_sum="$(sha256sum -- "$file")" || return 1
  startup_sum="$(timeout 8s docker exec "$container" sha256sum "$startup_path")" || return 1
  [ "${host_sum%% *}" = "${startup_sum%% *}" ] || {
    printf 'ERROR: release-router Caddy host/startup file mismatch\n' >&2
    return 1
  }
  timeout 8s docker exec "$container" caddy adapt --config "$startup_path" --adapter caddyfile \
    | sub2api_router view || return 1
  timeout 8s docker exec "$container" sh -c \
    'wget -Y off -qO- http://127.0.0.1:2019/config/ 2>/dev/null || curl --noproxy "*" -fsS http://127.0.0.1:2019/config/' \
    | sub2api_router view
}

sub2api_router_memory_gate() {
  local app_dir="$1" stage="$2" policy="$1/.sub2api-release-memory.json"
  local helper="$app_dir/scripts/sub2api-memory-pressure.py"
  [ -f "$policy" ] && [ ! -L "$policy" ] && [ -f "$helper" ] && [ ! -L "$helper" ] \
    && [ "$(stat -c '%u:%g:%a' -- "$helper")" = '0:0:750' ] || {
    printf 'ERROR: release-router mode requires the protected memory policy/helper\n' >&2
    return 1
  }
  timeout 7s /usr/bin/python3 -I -B "$helper" check "$stage" "$policy"
}

sub2api_router_percent() {
  case "$1" in
    sub2api-blue) printf '0\n' ;;
    sub2api-green) printf '100\n' ;;
    *) return 1 ;;
  esac
}
