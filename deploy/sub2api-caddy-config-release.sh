#!/usr/bin/env bash

# Root-owned receiver for an audited Caddyfile release. The sender supplies a
# complete Caddyfile plus its immutable source commit and digest; this helper
# projects the template onto the currently serving blue/green slot without
# changing application lifecycle state.

set -Eeuo pipefail
umask 077

usage() {
  cat >&2 <<'EOF'
Usage: sub2api-caddy-config-release.sh COMMIT CONFIG_DIGEST < Caddyfile
       sub2api-caddy-config-release.sh --acknowledge-rollback COMMIT CONFIG_DIGEST < Caddyfile
       sub2api-caddy-config-release.sh --attach-release-router COMMIT CONFIG_DIGEST < CURRENT_CADDYFILE
       sub2api-caddy-config-release.sh --detach-release-router COMMIT CONFIG_DIGEST < CURRENT_CADDYFILE
       sub2api-caddy-config-release.sh --recover-router-attachment COMMIT CONFIG_DIGEST < ORIGINAL_CADDYFILE

COMMIT         Full 40-character lowercase Git commit.
CONFIG_DIGEST  sha256:<64 lowercase hexadecimal characters> for stdin.
EOF
  exit 2
}

log() {
  printf '[%s] %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$*"
}

die() {
  log "ERROR: $*" >&2
  exit 1
}

MODE=release
case "${1:-}" in
  --acknowledge-rollback|--attach-release-router|--detach-release-router|--recover-router-attachment)
    MODE="${1#--}"
    shift
    ;;
esac
[ "$#" -eq 2 ] || usage
COMMIT="$1"
REQUESTED_DIGEST="$2"

[[ "$COMMIT" =~ ^[0-9a-f]{40}$ ]] \
  || die 'COMMIT must be a full 40-character lowercase Git commit'
[[ "$REQUESTED_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] \
  || die 'CONFIG_DIGEST must be sha256:<64 lowercase hexadecimal characters>'

TEST_MODE="${SUB2API_CADDY_CONFIG_RELEASE_ALLOW_NON_ROOT_FOR_TESTS:-0}"
case "$TEST_MODE" in
  0|1) ;;
  *) die 'SUB2API_CADDY_CONFIG_RELEASE_ALLOW_NON_ROOT_FOR_TESTS must be 0 or 1' ;;
esac

CONFIG_FILE="${SUB2API_CADDY_CONFIG_RELEASE_CONFIG_FILE:-/etc/sub2api-autodeploy.env}"
INPUT_PATH=""
CONTAINER_CANDIDATE_PATH=""
CONTAINER_ROLLBACK_PATH=""
TRANSACTION_CREATED=false
CADDY_RW_PID=""
BACKUP_PATH=""
CANDIDATE_PATH=""
RECORD_PATH=""
BEFORE_SHA=""
AFTER_SHA=""
BEFORE_SLOT=""
AFTER_SLOT=""
ROUTED_CONTAINER=""
BEFORE_CONFIG_SHA=""
BEFORE_INDEPENDENT_PROXY_SHA=""
AFTER_CONFIG_SHA=""
COMPLETION_RECORD_CREATED=false
ATTACH_GUARD=false
ATTACH_UNIT_ID="${INVOCATION_ID:-}"
ATTACH_UNIT="${SUB2API_EDGE_ATTACHMENT_UNIT:-}"
ATTACH_SOURCE_ID=""
ATTACH_CADDY_ID=""
case "$MODE" in
  attach-release-router|recover-router-attachment) ATTACH_GUARD=true ;;
esac

file_metadata() {
  stat -c '%u:%g:%a' "$1" 2>/dev/null || stat -f '%u:%g:%Lp' "$1"
}

file_identity() {
  stat -Lc '%d:%i' "$1" 2>/dev/null || stat -Lf '%d:%i' "$1"
}

file_sha() {
  sha256sum "$1" | awk '{print $1}'
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

require_absolute_path() {
  local label="$1" path="$2"

  case "$path" in
    /*) ;;
    *) die "$label must be an absolute path" ;;
  esac
  case "$path" in
    *$'\n'*|*$'\r'*|*'//'*) die "$label contains unsupported path components" ;;
  esac
  case "/${path}/" in
    */./*|*/../*) die "$label contains unsupported path components" ;;
  esac
}

require_simple_name() {
  local label="$1" value="$2"

  case "$value" in
    ''|.*|*..*|*.|-*|*[!A-Za-z0-9_.-]*) die "$label is not a safe container name" ;;
  esac
}

validate_protected_config() {
  local metadata uid gid mode

  [ -f "$CONFIG_FILE" ] && [ ! -L "$CONFIG_FILE" ] \
    || die "automatic-release configuration is missing or unsafe: ${CONFIG_FILE}"
  metadata="$(file_metadata "$CONFIG_FILE")" \
    || die "could not inspect automatic-release configuration: ${CONFIG_FILE}"
  IFS=: read -r uid gid mode <<EOF
$metadata
EOF
  [ "$mode" = 600 ] \
    || die "automatic-release configuration must be mode 0600: ${CONFIG_FILE}"
  if [ "$TEST_MODE" != 1 ]; then
    [ "$uid" = 0 ] && [ "$gid" = 0 ] \
      || die "automatic-release configuration must be root-owned: ${CONFIG_FILE}"
  fi
}

validate_root_owned_readonly_file() {
  local label="$1" path="$2" metadata uid gid mode mode_value

  [ -f "$path" ] && [ ! -L "$path" ] && [ -r "$path" ] \
    || die "$label is missing or unsafe: ${path}"
  metadata="$(file_metadata "$path")" \
    || die "could not inspect ${label}: ${path}"
  IFS=: read -r uid gid mode <<EOF
$metadata
EOF
  case "$mode" in
    ''|*[!0-7]*) die "$label has an unsupported mode: ${path}" ;;
  esac
  mode_value=$((8#$mode))
  [ $((mode_value & 0022)) -eq 0 ] \
    || die "$label must not be group/world writable: ${path}"
  if [ "$TEST_MODE" != 1 ]; then
    [ "$uid" = 0 ] && [ "$gid" = 0 ] \
      || die "$label must be root-owned: ${path}"
  fi
}

validate_root_owned_directory() {
  local label="$1" path="$2" metadata uid gid mode mode_value

  [ -d "$path" ] && [ ! -L "$path" ] \
    || die "$label is missing or unsafe: ${path}"
  metadata="$(file_metadata "$path")" \
    || die "could not inspect ${label}: ${path}"
  IFS=: read -r uid gid mode <<EOF
$metadata
EOF
  case "$mode" in
    ''|*[!0-7]*) die "$label has an unsupported mode: ${path}" ;;
  esac
  mode_value=$((8#$mode))
  [ $((mode_value & 0022)) -eq 0 ] \
    || die "$label must not be group/world writable: ${path}"
  if [ "$TEST_MODE" != 1 ]; then
    [ "$uid" = 0 ] && [ "$gid" = 0 ] \
      || die "$label must be root-owned: ${path}"
  fi
}

test_path_is_bounded() {
  local label="$1" path="$2"

  case "$path" in
    "$TEST_TMP_ROOT"/*) ;;
    *) die "$label must be inside the bounded test temporary directory" ;;
  esac
}

if [ "$TEST_MODE" = 1 ]; then
  TEST_TMP_ROOT="${TMPDIR:-/tmp}"
  TEST_TMP_ROOT="${TEST_TMP_ROOT%/}"
  [ -n "$TEST_TMP_ROOT" ] && [ "$TEST_TMP_ROOT" != / ] \
    || die 'test mode requires a bounded temporary directory'
  [ -d "$TEST_TMP_ROOT" ] \
    || die "test mode temporary directory does not exist: ${TEST_TMP_ROOT}"
  TEST_TMP_ROOT="$(cd "$TEST_TMP_ROOT" && pwd -P)"
  [ "$CONFIG_FILE" != /etc/sub2api-autodeploy.env ] \
    || die 'test mode requires an explicit non-production config file'
  test_path_is_bounded 'test configuration' "$CONFIG_FILE"
else
  [ "$(id -u)" -eq 0 ] || die 'Caddy configuration receiver must run as root'
fi

validate_protected_config
set -a
# shellcheck disable=SC1090 # Checked root-owned deployment authority.
. "$CONFIG_FILE"
set +a

APP_DIR="${SUB2API_APP_DIR:-/opt/sub2api}"
CADDYFILE="${SUB2API_CADDY_CONFIG_RELEASE_CADDYFILE:-${APP_DIR}/Caddyfile}"
CADDY_CONTAINER="${SUB2API_CADDY_CONTAINER:-sub2api-caddy}"
CADDY_CONFIG_PATH="${SUB2API_CADDY_CONFIG_RELEASE_CADDY_CONFIG_PATH:-${SUB2API_RUNTIME_GUARD_CADDY_CONFIG_PATH:-/etc/caddy/Caddyfile}}"
CADDY_STARTUP_HOST_PATH="${SUB2API_CADDY_CONFIG_RELEASE_STARTUP_HOST_PATH:-${SUB2API_CADDY_STARTUP_HOST_PATH:-}}"
CADDY_API_HOST="${SUB2API_CADDY_CONFIG_RELEASE_API_HOST:-api.turtleligpt.com}"
PUBLIC_HEALTH_URL="${SUB2API_PUBLIC_HEALTH_URL:-}"
PUBLIC_HEALTH_RESOLVE="${SUB2API_PUBLIC_HEALTH_RESOLVE:-}"
BACKUP_DIR="${SUB2API_CADDY_CONFIG_RELEASE_BACKUP_DIR:-${APP_DIR}/backups}"
TRANSACTION_PATH="${SUB2API_CADDY_CONFIG_RELEASE_TRANSACTION_PATH:-${APP_DIR}/.sub2api-caddy-config-release-transaction.env}"
GCP_TRANSACTION_PATH="${APP_DIR}/.gcp-tw-caddy-transaction.env"
CUSTOMER_TRANSACTION_PATH="${APP_DIR}/.cf-opt-totools-caddy.env"
BLUE_GREEN_TRANSACTION_PATH="${APP_DIR}/.sub2api-blue-green-caddy-transaction.env"
LOCAL_RELEASE_STATE_PATH="${SUB2API_LOCAL_RELEASE_STATE_FILE_HOST:-${SUB2API_NODE_STATE_DIR:-/var/lib/sub2api/runtime}/local-release.env}"
MAX_INPUT_BYTES=262144

require_absolute_path SUB2API_APP_DIR "$APP_DIR"
require_absolute_path SUB2API_CADDY_CONFIG_RELEASE_CADDYFILE "$CADDYFILE"
require_absolute_path SUB2API_CADDY_CONFIG_RELEASE_CADDY_CONFIG_PATH "$CADDY_CONFIG_PATH"
require_absolute_path SUB2API_CADDY_CONFIG_RELEASE_BACKUP_DIR "$BACKUP_DIR"
require_absolute_path SUB2API_CADDY_CONFIG_RELEASE_TRANSACTION_PATH "$TRANSACTION_PATH"
require_simple_name SUB2API_CADDY_CONTAINER "$CADDY_CONTAINER"
case "$CADDY_API_HOST" in
  ''|.*|*..*|*.|*[!A-Za-z0-9.-]*) die 'SUB2API_CADDY_CONFIG_RELEASE_API_HOST is invalid' ;;
esac
[ "$PUBLIC_HEALTH_URL" = 'https://api.turtleligpt.com/health' ] \
  || die 'SUB2API_PUBLIC_HEALTH_URL must be exactly https://api.turtleligpt.com/health'
[ "$PUBLIC_HEALTH_RESOLVE" = 'api.turtleligpt.com:443:127.0.0.1' ] \
  || die 'SUB2API_PUBLIC_HEALTH_RESOLVE must be exactly api.turtleligpt.com:443:127.0.0.1'
if [ -n "$CADDY_STARTUP_HOST_PATH" ]; then
  require_absolute_path SUB2API_CADDY_CONFIG_RELEASE_STARTUP_HOST_PATH "$CADDY_STARTUP_HOST_PATH"
fi
if [ "$TEST_MODE" != 1 ] \
  && [ "$TRANSACTION_PATH" != "${APP_DIR}/.sub2api-caddy-config-release-transaction.env" ]; then
  die 'production Caddy configuration transaction path must use the canonical application path'
fi
if [ "$TEST_MODE" = 1 ]; then
  test_path_is_bounded SUB2API_APP_DIR "$APP_DIR"
  test_path_is_bounded SUB2API_CADDY_CONFIG_RELEASE_CADDYFILE "$CADDYFILE"
  test_path_is_bounded SUB2API_CADDY_CONFIG_RELEASE_BACKUP_DIR "$BACKUP_DIR"
  test_path_is_bounded SUB2API_CADDY_CONFIG_RELEASE_TRANSACTION_PATH "$TRANSACTION_PATH"
  [ -z "$CADDY_STARTUP_HOST_PATH" ] \
    || test_path_is_bounded SUB2API_CADDY_CONFIG_RELEASE_STARTUP_HOST_PATH "$CADDY_STARTUP_HOST_PATH"
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
MAINTENANCE_LOCK_HELPER="${SCRIPT_DIR}/sub2api-maintenance-lock.sh"
[ -f "$MAINTENANCE_LOCK_HELPER" ] && [ ! -L "$MAINTENANCE_LOCK_HELPER" ] \
  || die "maintenance lock helper is missing or unsafe: ${MAINTENANCE_LOCK_HELPER}"
if [ "$TEST_MODE" != 1 ]; then
  [ "$(file_metadata "$MAINTENANCE_LOCK_HELPER")" = '0:0:750' ] \
    || die "maintenance lock helper must be root-owned mode 0750: ${MAINTENANCE_LOCK_HELPER}"
fi
# shellcheck disable=SC1090,SC1091 # Installed alongside this root-owned executable.
. "$MAINTENANCE_LOCK_HELPER"
if [ "$TEST_MODE" = 1 ]; then
  # shellcheck disable=SC2034 # Read by the sourced maintenance lock helper.
  SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS=1
fi
MAINTENANCE_LOCK_FILE="${SUB2API_MAINTENANCE_LOCK_FILE:-$SUB2API_MAINTENANCE_LOCK_DEFAULT_FILE}"
if ! sub2api_maintenance_lock_validate_configured_path "$MAINTENANCE_LOCK_FILE"; then
  die "unsafe maintenance lock: ${SUB2API_MAINTENANCE_LOCK_ERROR}"
fi
if [ "$TEST_MODE" = 1 ]; then
  test_path_is_bounded SUB2API_MAINTENANCE_LOCK_FILE "$MAINTENANCE_LOCK_FILE"
fi

for command_name in awk chmod cp curl date docker flock id mkdir mktemp mv nsenter python3 rm sha256sum sleep stat timeout; do
  require_cmd "$command_name"
done

# The attach and stop-post paths must never wait indefinitely on the Docker
# daemon. Normal Caddy releases keep their existing command behavior.
docker() {
  if [ "$ATTACH_GUARD" = true ]; then
    timeout --kill-after=1s 4s docker "$@" 8>&-
  else
    command docker "$@"
  fi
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

caddy_namespace_remount() {
  local container_pid="$1" access_mode="$2"
  local -a run=()

  case "$CADDY_CONFIG_PATH" in
    /*) ;;
    *) return 1 ;;
  esac
  case "$access_mode" in
    rw|ro) ;;
    *) return 1 ;;
  esac
  if [ "$ATTACH_GUARD" = true ]; then
    run=(timeout --kill-after=1s 4s)
  fi
  "${run[@]}" nsenter -t "$container_pid" -m -- \
    /bin/mount -n -o "remount,${access_mode},bind" "$CADDY_CONFIG_PATH" "$CADDY_CONFIG_PATH"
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

def write_all(payload):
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
    ''|*[!0-9]*|0|1) return 1 ;;
  esac
  if [ -n "$CADDY_STARTUP_HOST_PATH" ]; then
    target_path="$CADDY_STARTUP_HOST_PATH"
  else
    target_path="/proc/${container_pid}/root${CADDY_CONFIG_PATH}"
  fi
  [ -f "$target_path" ] && [ ! -L "$target_path" ] || return 1

  caddy_namespace_remount "$container_pid" rw || return 1
  CADDY_RW_PID="$container_pid"
  if ! write_file_preserving_inode "$CADDYFILE" "$target_path"; then
    caddy_namespace_remount "$container_pid" ro >/dev/null 2>&1 || true
    return 1
  fi
  caddy_namespace_remount "$container_pid" ro || return 1
  CADDY_RW_PID=""
}

adapt_host_config() {
  # Caddy can quote host-private directives in diagnostics; do not return them to CI.
  docker exec -i "$CADDY_CONTAINER" caddy adapt --config /dev/stdin --adapter caddyfile <"$CADDYFILE" 2>/dev/null
}

adapt_startup_config() {
  docker exec \
    -e "SUB2API_CADDY_CONFIG_RELEASE_PATH=${CADDY_CONFIG_PATH}" \
    "$CADDY_CONTAINER" sh -ceu \
    'caddy adapt --config "$SUB2API_CADDY_CONFIG_RELEASE_PATH" --adapter caddyfile' 2>/dev/null
}

read_active_config() {
  docker exec "$CADDY_CONTAINER" sh -ceu \
    'wget -Y off -qO- http://127.0.0.1:2019/config/ 2>/dev/null || curl --noproxy "*" -fsS http://127.0.0.1:2019/config/'
}

startup_file_sha() {
  docker exec "$CADDY_CONTAINER" sha256sum "$CADDY_CONFIG_PATH" | awk '{print $1}'
}

# Report the application slot and a private-route fingerprint, never route contents.
caddy_json_proxy_facts() {
  printf '%s' "$1" | python3 -c '
import hashlib
import json
import re
import sys

config = json.load(sys.stdin)
if type(config) is not dict:
    raise SystemExit(1)
api_host = sys.argv[1]
slots = {"sub2api-blue:8080": "blue", "sub2api-green:8080": "green",
         "sub2api:8080": "legacy", "sub2api-release-proxy:8080": "router"}

def walk(value):
    if type(value) is dict:
        yield value
        for child in value.values():
            yield from walk(child)
    elif type(value) is list:
        for child in value:
            yield from walk(child)

def subroutes(route):
    handlers = route.get("handle", [])
    if len(handlers) == 1 and set(handlers[0]) == {"handler", "routes"} and handlers[0]["handler"] == "subroute":
        return handlers[0]["routes"]
    return []

def independent_proxies():
    # The supported host-owned shape is a leading exact-path handle, in the
    # same mutually exclusive group as the application catch-all, on the
    # canonical API site. A foreign dial anywhere else remains an error.
    sites = [(server, site)
             for server in config.get("apps", {}).get("http", {}).get("servers", {}).values()
             for site in server.get("routes", [])
             if any(api_host in match.get("host", []) for match in site.get("match", []))]
    if len(sites) != 1:
        return
    server, site = sites[0]
    if site.get("terminal") is not True or len(site["match"]) != 1 or set(site["match"][0]) != {"host"}:
        return
    routes = subroutes(site)
    first = next((index for index, route in enumerate(routes) if route.get("group")), len(routes))
    if first == len(routes):
        return
    group = routes[first]["group"]
    group_routes = [route for route in routes[first:] if route.get("group") == group]
    fallback = group_routes[-1]
    if "match" in fallback or not any(
        node.get("handler") == "reverse_proxy" and any(up.get("dial") in slots for up in node.get("upstreams", []))
        for node in walk(fallback)
    ):
        return

    for route in routes[first:]:
        if route.get("group") != group or set(route) != {"group", "handle", "match"}:
            break
        match = route["match"]
        if len(match) != 1 or set(match[0]) != {"path"}:
            break
        paths = match[0]["path"]
        if len(paths) != 1 or not re.fullmatch(r"/[A-Za-z0-9._/-]+", paths[0]):
            break
        nested = subroutes(route)
        if len(nested) != 1 or set(nested[0]) != {"handle"} or len(nested[0]["handle"]) != 1:
            break
        proxy = nested[0]["handle"][0]
        if proxy.get("handler") != "reverse_proxy" or set(proxy) != {"handler", "upstreams"}:
            break
        upstreams = proxy["upstreams"]
        if len(upstreams) != 1 or set(upstreams[0]) != {"dial"}:
            break
        dial = upstreams[0]["dial"]
        if type(dial) is not str or dial in slots or re.match(r"(?i)^sub2api(?:[-.:]|$)", dial):
            break
        # Bind the route to its listeners, host match, order and preceding
        # handlers. Caddy-generated group names are not a routing identity.
        scope = [server.get("listen"), sorted(site["match"][0]["host"]), routes[:first], paths, proxy]
        yield upstreams[0], scope

preserved = list(independent_proxies())
independent_dials = {id(upstream) for upstream, _ in preserved}
selected = set()
for node in walk(config):
    if node.get("handler") == "reverse_proxy" and ("dynamic_upstreams" in node or not node.get("upstreams")):
        raise SystemExit(1)
    if "dial" in node and id(node) not in independent_dials:
        dial = node["dial"]
        if type(dial) is not str or dial not in slots:
            raise SystemExit(1)
        selected.add(slots[dial])
if len(selected) != 1:
    raise SystemExit(1)
encoded = json.dumps([scope for _, scope in preserved], sort_keys=True, separators=(",", ":")).encode()
print(next(iter(selected)), hashlib.sha256(encoded).hexdigest() if preserved else "none")
' "$CADDY_API_HOST"
}

verify_caddy_json_body_contract() {
  python3 - "$CADDY_API_HOST" "${MODE:-release}" 3<<<"$1" <<'PY'
import json
import re
import sys

expected_host, mode = sys.argv[1:]
config = json.load(open(3))
if type(config) is not dict:
    raise SystemExit(1)
request_sizes = []
expressions = []
hosts = []
def walk(value):
    if type(value) is dict:
        if value.get("handler") == "request_body":
            request_sizes.append(value.get("max_size"))
        for key, child in value.items():
            if key == "host":
                if type(child) is not list or not all(type(item) is str for item in child):
                    raise SystemExit(1)
                hosts.extend(child)
            if type(child) is str and "Content-Length" in child:
                expressions.append(child)
            walk(child)
    elif type(value) is list:
        for child in value:
            walk(child)
walk(config)
if expected_host not in hosts or any(type(size) is not int for size in request_sizes):
    raise SystemExit(1)

# Dial-only operations must also work on the previous protected 128 MiB file.
# A normal template publication must always carry both upload exceptions.
legacy = mode in {"attach-release-router", "detach-release-router"} and len(request_sizes) == 4
expected = [134217728] * 4 + ([] if legacy else [300000000] * 2)
if sorted(request_sizes) != expected or len(expressions) != len(expected):
    raise SystemExit(1)
if legacy:
    if any(re.findall(r"(?<![<>=])>\s*([0-9]+)", expr) != ["134217728"] for expr in expressions):
        raise SystemExit(1)
    raise SystemExit(0)

# Check the effective AND matchers and handle order, not just aggregate counts:
# the default Content-Length rejection must never shadow the upload exception.
def require(condition):
    if not condition:
        raise SystemExit(1)

def subroutes(route):
    handler, = route["handle"]
    require(handler["handler"] == "subroute")
    return handler["routes"]

def actions(route):
    nested, = subroutes(route)
    require(set(nested) == {"handle"})
    return nested["handle"]

responses = {"path": ["/v1/responses", "/v1/responses/*", "/responses", "/responses/*",
                      "/backend-api/codex/responses", "/backend-api/codex/responses/*", "/v1/images/batches"]}
upload = {"method": ["PUT"], "path": ["/api/v1/digital-human/upload/*"]}
limits = [(responses, 134217728, "128MiB"), (upload, 300000000, "300MB"), ({}, 134217728, "128MiB")]
servers = config["apps"]["http"]["servers"].values()
https, = (s for s in servers if ":443" in s.get("listen", []))
for domain in ("turtleligpt.com", "ttapi.cloud"):
    names = ["api." + domain, "api-proxy." + domain]
    if "logs" in https:
        require(set(names).issubset(https["logs"].get("skip_hosts", [])))
    site, = (r for r in https["routes"] if r.get("match") == [{"host": names}])
    require(site.get("terminal") is True)
    routes = subroutes(site)
    deny, *pairs = routes[-7:]
    group = deny.get("group")
    require(len(pairs) == 6 and group and all(r.get("group") == group for r in pairs))
    require(deny.get("match") == [{"path": ["/internal", "/internal/v1", "/internal/v1/*"]}])
    require(actions(deny) == [{"handler": "static_response", "status_code": 404}])
    # Only encoding and the independently fingerprinted host proxies can precede the deny.
    for route in routes[:-7]:
        if route["handle"][0]["handler"] == "encode" and len(route["handle"]) == 1:
            continue
        path, = route["match"][0]["path"]
        require(route.get("match") == [{"path": [path]}] and re.fullmatch(r"/[A-Za-z0-9._/-]+", path))
        require(not re.match(r"(?i)^/(?:internal(?:$|/v1(?:/|$))|api/v1/digital-human/upload/)", path))
        proxy, = actions(route)
        require(proxy["handler"] == "reverse_proxy")
    for (matcher, size, label), guard, body in zip(limits, pairs[::2], pairs[1::2]):
        match, = guard["match"]
        expr = match["expression"]
        require(match == dict(matcher, expression=expr))
        if isinstance(expr, dict):
            expr = expr["expr"]
        header = "{http.request.header.Content-Length}"
        require(expr == f"{header} != '' && int({header}) > {size}")
        response, = actions(guard)
        require(response["handler"] == "static_response" and response["status_code"] == 413
                and "超过 " + label in response["body"])
        require(body.get("match") == ([matcher] if matcher else None))
        limiter, proxy = actions(body)
        require(limiter == {"handler": "request_body", "max_size": size} and proxy["handler"] == "reverse_proxy")
PY
}

caddy_json_sha() {
  local source_identity="$2"

  printf '%s' "$1" | python3 -c '
import hashlib
import json
import re
import sys

config = json.load(sys.stdin)
if type(config) is not dict:
    raise SystemExit(1)

# Caddy automatically adds the path used for adaptation to every file_server
# hide list so the source Caddyfile cannot be served. The same reviewed bytes
# are adapted through stdin, the startup bind, and tightly named release files;
# normalize only the source identity expected for this view while retaining
# every operator-supplied hide entry and every other JSON field in the hash.
startup_path = sys.argv[1]
source_identity = sys.argv[2]
rollback_patterns = (
    re.compile(r"/tmp/sub2api-release-rollback-sub2api(?:-(?:blue|green))?\.Caddyfile"),
    re.compile(r"/tmp/sub2api-caddy-config-rollback-[0-9a-f]{40}-[0-9]+\.Caddyfile"),
)
if source_identity.startswith("active:"):
    active_slot = source_identity.removeprefix("active:")
    if active_slot not in {"blue", "green", "legacy", "router"}:
        raise SystemExit(1)
else:
    active_slot = None

def is_generated_source(path):
    if active_slot is None:
        return path == source_identity
    if path in {
        startup_path,
        "/tmp/sub2api-release-{}.Caddyfile".format("sub2api" if active_slot == "legacy" else "sub2api-" + active_slot),
    }:
        return True
    return any(pattern.fullmatch(path) for pattern in rollback_patterns)

def normalize(value):
    if type(value) is dict:
        if value.get("handler") == "file_server" and type(value.get("hide")) is list:
            value["hide"] = [
                {"sub2api_generated_caddy_source": True}
                if type(item) is str and is_generated_source(item)
                else item
                for item in value["hide"]
            ]
        for child in value.values():
            normalize(child)
    elif type(value) is list:
        for child in value:
            normalize(child)

normalize(config)
encoded = json.dumps(config, separators=(",", ":"), sort_keys=True).encode("utf-8")
print(hashlib.sha256(encoded).hexdigest())
' "$CADDY_CONFIG_PATH" "$source_identity"
}

verify_source_contract() {
  local source_path="$1" expected_slot="$2" template_mode="$3"

  python3 - "$source_path" "$expected_slot" "$template_mode" "${MODE:-release}" <<'PY'
import re
import sys

path, expected_slot, template_mode, mode = sys.argv[1:]
data = open(path, "rb").read()
try:
    text = data.decode("utf-8")
except UnicodeDecodeError:
    raise SystemExit(1)

if "\x00" in text:
    raise SystemExit(1)
if re.search(r"(?i)\b(?:16|100)\s*(?:mb|mib)\b|\b100000000\b", text):
    raise SystemExit(1)

upstreams = re.findall(r"\bsub2api(?:-(?:blue|green|release-proxy))?:8080\b", text)
if template_mode == "template":
    if not upstreams or set(upstreams) != {"sub2api-blue:8080"} or "sub2api-green" in text:
        raise SystemExit(1)
else:
    expected = {"legacy": "sub2api:8080", "router": "sub2api-release-proxy:8080"}.get(
        expected_slot, "sub2api-{}:8080".format(expected_slot)
    )
    if not upstreams or set(upstreams) != {expected}:
        raise SystemExit(1)

# Remove only complete, scoped exceptions, then apply the original four
# 128 MiB checks unchanged. Never count a wider fallback as an exception.
upload = re.compile(
    r"(?m)^\s*@dh_upload_request_body\s+\{\s+method PUT\s+path /api/v1/digital-human/upload/\*\s+\}\s+"
    r"@too_large_dh_upload_body\s+\{\s+method PUT\s+path /api/v1/digital-human/upload/\*\s+"
    r"expression `\{http\.request\.header\.Content-Length\} != '' && int\(\{http\.request\.header\.Content-Length\}\) > 300000000`\s+\}\s+"
    r'handle @too_large_dh_upload_body\s+\{\s+respond "[^"\n]*超过 300MB[^"\n]*" 413\s+\}\s+'
    r"handle @dh_upload_request_body\s+\{\s+request_body\s+\{\s+max_size (?:300MB|300000000)\s+\}\s+import sub2_proxy\s+\}"
)
text, count = upload.subn("\n", text)
if count != 2 and not (count == 0 and mode in {"attach-release-router", "detach-release-router", "acknowledge-rollback"}):
    raise SystemExit(1)
api_blocks = re.findall(r"(?ms)^api\.[^\n{]+\{\n(.*?)^\}", text)
if count and any(re.search(r"(?m)^\s*log(?:\s|$)", block) for block in api_blocks):
    raise SystemExit(1)
max_sizes = re.findall(r"(?m)^\s*max_size\s+([^\s#]+)", text)
if len(max_sizes) != 4 or any(value not in {"128MiB", "134217728"} for value in max_sizes):
    raise SystemExit(1)

content_length_lines = [line for line in text.splitlines() if "Content-Length" in line]
if len(content_length_lines) != 4:
    raise SystemExit(1)
for line in content_length_lines:
    values = re.findall(r"(?<![<>=])>\s*([0-9]+)", line)
    if values != ["134217728"]:
        raise SystemExit(1)

messages = re.findall(r"(?m)^\s*respond\s+\"[^\"\n]*超过 128MiB[^\"\n]*\"\s+413(?:\s+#.*)?$", text)
if len(messages) != 4:
    raise SystemExit(1)
PY
}

render_candidate() {
  python3 - "$INPUT_PATH" "$BACKUP_PATH" "$CANDIDATE_PATH" "$BEFORE_SLOT" "$AFTER_SLOT" "$BEFORE_INDEPENDENT_PROXY_SHA" "$MODE" <<'PY'
import re
import sys

source_path, backup_path, candidate_path, before_slot, after_slot, independent_proxy_sha, mode = sys.argv[1:]
def dial(slot):
    return {"legacy": b"sub2api:8080", "router": b"sub2api-release-proxy:8080"}.get(
        slot, f"sub2api-{slot}:8080".encode("ascii")
    )

source = open(source_path, "rb").read()
if mode in {"attach-release-router", "detach-release-router"}:
    # One-time wiring may change only the application dial in the exact old
    # host bytes. Never use a release template that drops unrelated sites.
    old = open(backup_path, "rb").read()
    if source != old:
        raise SystemExit(1)
    source, count = re.subn(rb"(?<![\w.-])" + re.escape(dial(before_slot)) + rb"(?![\w.-])",
                            dial(after_slot), old)
    if not count:
        raise SystemExit(1)
    open(candidate_path, "wb").write(source)
    raise SystemExit(0)

expected = b"sub2api-blue:8080"
replacement = dial(after_slot)
if expected not in source or b"sub2api-green" in source:
    raise SystemExit(1)
source = source.replace(expected, replacement)

if independent_proxy_sha != "none":
    # Copy only plain exact-path blocks from the protected, verified backup.
    # Adaptation and the before/after fingerprint enforce their effective scope.
    block = re.compile(
        rb"(?m)^[ \t]*handle[ \t]+/[A-Za-z0-9._/-]+[ \t]+\{[ \t]*\r?\n"
        rb"[ \t]*reverse_proxy[ \t]+([^ \t\r\n{}#]+)[ \t]*\r?\n"
        rb"[ \t]*\}[ \t]*\r?\n"
    )
    old = open(backup_path, "rb").read()
    app_dials = {dial(slot) for slot in ("blue", "green", "legacy", "router")}
    blocks = [match[0] for match in block.finditer(old) if match[1] not in app_dials]
    anchor = re.compile(rb"(?m)^[ \t]*# sub2api: preserve host-managed exact-path proxies[ \t]*\r?\n")
    if not blocks or len(anchor.findall(source)) != 1:
        raise SystemExit(1)
    source = anchor.sub(lambda match: match[0] + b"".join(blocks), source, count=1)

with open(candidate_path, "wb") as destination:
    destination.write(source)
PY
}

check_active_runtime_contract() {
  local active_container="sub2api-${BEFORE_SLOT}" active_revision
  [ "$BEFORE_SLOT" != legacy ] || active_container=sub2api
  [ "$BEFORE_SLOT" != router ] || active_container="$ROUTED_CONTAINER"

  docker inspect "$active_container" --format '{{range .Config.Env}}{{println .}}{{end}}' \
    | python3 -c '
import sys

expected = {
    "SERVER_MAX_REQUEST_BODY_SIZE": "134217728",
    "GATEWAY_MAX_BODY_SIZE": "134217728",
    "GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES": "134217728",
}
found = {key: [] for key in expected}
for line in sys.stdin.read().splitlines():
    for key in expected:
        prefix = key + "="
        if line.startswith(prefix):
            found[key].append(line[len(prefix):])
if any(values != [expected[key]] for key, values in found.items()):
    raise SystemExit(1)
' \
    || return 1
  active_revision="$(docker inspect "$active_container" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')" \
    || return 1
  [ "$active_revision" = "$COMMIT" ]
}

assert_current_views() {
  local host_json startup_json active_json host_facts startup_facts active_facts host_slot active_slot
  local host_config startup_config active_config

  host_json="$(adapt_host_config)" || die 'could not adapt host Caddyfile'
  startup_json="$(adapt_startup_config)" || die 'could not adapt Caddy startup configuration'
  active_json="$(read_active_config)" || die 'could not read active Caddy Admin configuration'
  host_facts="$(caddy_json_proxy_facts "$host_json")" || die 'host Caddyfile does not uniquely select blue, green or legacy'
  startup_facts="$(caddy_json_proxy_facts "$startup_json")" || die 'startup Caddyfile does not uniquely select blue, green or legacy'
  active_facts="$(caddy_json_proxy_facts "$active_json")" || die 'active Caddy configuration does not uniquely select blue, green or legacy'
  host_slot="${host_facts%% *}"
  active_slot="${active_facts%% *}"
  [ "$host_slot" = "${startup_facts%% *}" ] && [ "$host_slot" = "$active_slot" ] \
    || die 'host, startup, and active Caddy views do not select the same slot'
  host_config="$(caddy_json_sha "$host_json" /dev/stdin)" || die 'host Caddy JSON is invalid'
  startup_config="$(caddy_json_sha "$startup_json" "$CADDY_CONFIG_PATH")" || die 'startup Caddy JSON is invalid'
  active_config="$(caddy_json_sha "$active_json" "active:${active_slot}")" || die 'active Caddy JSON is invalid'
  [ "$host_config" = "$startup_config" ] && [ "$host_config" = "$active_config" ] \
    || die 'host, startup, and active Caddy configuration SHA-256 values diverge'
  BEFORE_SLOT="$host_slot"
  BEFORE_INDEPENDENT_PROXY_SHA="${host_facts#* }"
  BEFORE_CONFIG_SHA="$host_config"
}

verify_converged_views() {
  local expected_sha="$1" expected_slot="$2" expected_config="$3" require_body_contract="$4"
  local host_json startup_json active_json host_config startup_config active_config
  local host_facts startup_facts active_facts

  [ "$(file_sha "$CADDYFILE")" = "$expected_sha" ] || return 1
  [ "$(startup_file_sha)" = "$expected_sha" ] || return 1
  host_json="$(adapt_host_config)" || return 1
  startup_json="$(adapt_startup_config)" || return 1
  active_json="$(read_active_config)" || return 1
  host_facts="$(caddy_json_proxy_facts "$host_json")" || return 1
  startup_facts="$(caddy_json_proxy_facts "$startup_json")" || return 1
  active_facts="$(caddy_json_proxy_facts "$active_json")" || return 1
  [ "${host_facts%% *}" = "$expected_slot" ] \
    && [ "${startup_facts%% *}" = "$expected_slot" ] \
    && [ "${active_facts%% *}" = "$expected_slot" ] || return 1
  if [ "$require_body_contract" = true ]; then
    verify_caddy_json_body_contract "$host_json" \
      && verify_caddy_json_body_contract "$startup_json" \
      && verify_caddy_json_body_contract "$active_json" || return 1
  fi
  host_config="$(caddy_json_sha "$host_json" /dev/stdin)" || return 1
  startup_config="$(caddy_json_sha "$startup_json" "$CADDY_CONFIG_PATH")" || return 1
  active_config="$(caddy_json_sha "$active_json" "active:${expected_slot}")" || return 1
  [ "$host_config" = "$expected_config" ] \
    && [ "$startup_config" = "$expected_config" ] \
    && [ "$active_config" = "$expected_config" ] || return 1
  if [ "$ATTACH_GUARD" != true ]; then
    wait_for_public_health
  fi
}

wait_for_public_health() {
  local attempt

  # A successful reload starts first-time ACME issuance asynchronously. Keep
  # strict TLS/HTTP checks, but allow at most 20*4 + 19*2 = 118 seconds.
  for ((attempt = 1; attempt <= 20; attempt++)); do
    if curl --fail --silent --show-error --noproxy '*' --connect-timeout 3 --max-time 4 \
      --location --max-redirs 0 --resolve "$PUBLIC_HEALTH_RESOLVE" "$PUBLIC_HEALTH_URL" >/dev/null; then
      return 0
    fi
    [ "$attempt" -eq 20 ] || sleep 2
  done
  return 1
}

origin_connection_probe() {
  local probe="${SCRIPT_DIR}/sub2api-origin-connection-probe.py"
  [ -f "$probe" ] && [ ! -L "$probe" ] \
    && { [ "$TEST_MODE" = 1 ] || [ "$(file_metadata "$probe")" = '0:0:750' ]; } \
    || return 1
  timeout --kill-after=1s 3s /usr/bin/python3 -I -B "$probe" \
    "${SUB2API_RELEASE_REAL_REQUEST_PROBE_KEY_FILE:-}" 8>&-
}

origin_connection_confirm() {
  if ! origin_connection_probe; then
    sleep 1
    origin_connection_probe || return 1
  fi
}

watch_router_attachment() {
  local round
  # The receiver retains its original backup, journal and maintenance lock
  # throughout the window. Failure goes straight to its own undo path, not
  # through the now potentially broken router or a competing SSH command.
  origin_connection_confirm || return 1
  for ((round = 1; round <= 30; round++)); do
    sleep 2
    origin_connection_confirm || return 1
  done
}

verify_attachment_supervisor() {
  local stop_post self
  [ "$PPID" -eq 1 ] && [[ "$ATTACH_UNIT_ID" =~ ^[0-9a-f]{32}$ ]] \
    && [[ "$ATTACH_UNIT" =~ ^sub2api-edge-attach-[0-9a-f]{12,32}\.service$ ]] \
    && [ "$(systemctl show --value --property=InvocationID "$ATTACH_UNIT")" = "$ATTACH_UNIT_ID" ] \
    || return 1
  [ "$MODE" = attach-release-router ] || return 0
  [ "$(systemctl show --value --property=MainPID "$ATTACH_UNIT")" = "$$" ] || return 1
  self="${SCRIPT_DIR}/sub2api-caddy-config-release.sh"
  stop_post="$(systemctl show --value --property=ExecStopPost "$ATTACH_UNIT")" || return 1
  [ "$stop_post" != "${stop_post#*"argv[]=${self} --recover-router-attachment ${COMMIT} ${REQUESTED_DIGEST} ; ignore_errors=no ;"}" ]
}

guarded_source_ok() {
  local source="sub2api-${BEFORE_SLOT}" state_dir="${SUB2API_NODE_STATE_DIR:-/var/lib/sub2api/runtime}"
  local traffic background state_file state
  [[ "$BEFORE_SLOT" =~ ^(blue|green)$ ]] || return 1
  traffic="${SUB2API_TRAFFIC_STATE_FILE_HOST:-${state_dir}/traffic-state}"
  background="${SUB2API_BACKGROUND_STATE_DIR_HOST:-${state_dir}/background}/${source}"
  for state_file in "$traffic" "$background"; do
    [ -f "$state_file" ] && [ ! -L "$state_file" ] \
      && { [ "$TEST_MODE" = 1 ] || [ "$(file_metadata "$state_file")" = '0:0:644' ]; } || return 1
  done
  [ "$(cat "$traffic")" = accepting ] && [ "$(cat "$background")" = active ] || return 1
  state="$(docker inspect "$source" --format '{{.Id}} {{.State.Running}} {{.State.Health.Status}} {{index .Config.Labels "org.opencontainers.image.revision"}}')" || return 1
  [ "$state" = "${ATTACH_SOURCE_ID} true healthy ${COMMIT}" ] \
    && [ "$(docker inspect "$CADDY_CONTAINER" --format '{{.Id}}')" = "$ATTACH_CADDY_ID" ]
}

read_recorded_transaction() {

  validate_root_owned_readonly_file 'Caddy configuration transaction' "$TRANSACTION_PATH"
  [ "$(file_metadata "$TRANSACTION_PATH" | awk -F: '{print $3}')" = 600 ] \
    || die 'Caddy configuration transaction must be mode 0600'
  python3 - "$TRANSACTION_PATH" "$COMMIT" "$REQUESTED_DIGEST" "$CADDYFILE" "$BACKUP_DIR" <<'PY'
import pathlib
import re
import sys

path, commit, digest, caddyfile, backup_dir = sys.argv[1:]
payload = pathlib.Path(path).read_bytes()
if len(payload) > 8192 or b"\x00" in payload:
    raise SystemExit(1)
fields = {}
for line in payload.decode("utf-8").splitlines():
    key, separator, value = line.partition("=")
    if not separator or key in fields:
        raise SystemExit(1)
    fields[key] = value
common = {"VERSION", "CADDYFILE", "BACKUP_PATH", "CANDIDATE_PATH",
          "BEFORE_SHA", "AFTER_SHA", "COMMIT", "REQUESTED_DIGEST", "ACTIVE_SLOT", "PHASE"}
guard = ("ATTACH_UNIT_ID", "ATTACH_SOURCE_ID", "ATTACH_CADDY_ID", "HOST_INODE",
         "BEFORE_CONFIG_SHA", "AFTER_CONFIG_SHA")
version = fields.get("VERSION")
if version not in {"1", "2"} or set(fields) != (common | (set(guard) if version == "2" else set())):
    raise SystemExit(1)
if (fields["COMMIT"] != commit
        or fields["REQUESTED_DIGEST"] != digest or fields["CADDYFILE"] != caddyfile
        or fields["ACTIVE_SLOT"] not in {"blue", "green", "legacy", "router"}
        or fields["PHASE"] not in {"prepared", "reload-attempted"}):
    raise SystemExit(1)
if version == "2":
    if (fields["ACTIVE_SLOT"] not in {"blue", "green"}
            or digest != "sha256:" + fields["BEFORE_SHA"]
            or not re.fullmatch(r"[0-9a-f]{32}", fields["ATTACH_UNIT_ID"])
            or not re.fullmatch(r"[0-9]+:[0-9]+", fields["HOST_INODE"])):
        raise SystemExit(1)
    for key in ("ATTACH_SOURCE_ID", "ATTACH_CADDY_ID", "BEFORE_CONFIG_SHA", "AFTER_CONFIG_SHA"):
        if not re.fullmatch(r"[0-9a-f]{64}", fields[key]):
            raise SystemExit(1)
for key in ("BEFORE_SHA", "AFTER_SHA"):
    if not re.fullmatch(r"[0-9a-f]{64}", fields[key]):
        raise SystemExit(1)
for key, kind in (("BACKUP_PATH", "before"), ("CANDIDATE_PATH", "candidate")):
    artifact = pathlib.Path(fields[key])
    pattern = r"Caddyfile\." + kind + r"-caddy-config-release-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}\.[A-Za-z0-9]+"
    if str(artifact.parent) != backup_dir or not re.fullmatch(pattern, artifact.name):
        raise SystemExit(1)
for key in ("BEFORE_SHA", "AFTER_SHA", "ACTIVE_SLOT", "BACKUP_PATH", "CANDIDATE_PATH", *guard):
    if key not in fields:
        continue
    print(key + "=" + fields[key])
PY
}

acknowledge_rolled_back_transaction() {
  local fields key value recorded_before_sha="" recorded_after_sha="" recorded_slot=""
  local recorded_backup="" recorded_candidate="" archive

  fields="$(read_recorded_transaction)" \
    || die 'Caddy rollback transaction does not match the exact commit, digest and protected paths'
  while IFS='=' read -r key value; do
    case "$key" in
      BEFORE_SHA) recorded_before_sha="$value" ;;
      AFTER_SHA) recorded_after_sha="$value" ;;
      ACTIVE_SLOT) recorded_slot="$value" ;;
      BACKUP_PATH) recorded_backup="$value" ;;
      CANDIDATE_PATH) recorded_candidate="$value" ;;
    esac
  done <<EOF
$fields
EOF
  validate_root_owned_directory 'Caddy backup directory' "$BACKUP_DIR"
  validate_root_owned_readonly_file 'Caddy rollback backup' "$recorded_backup"
  validate_root_owned_readonly_file 'retained Caddy candidate' "$recorded_candidate"
  [ "$(file_sha "$recorded_backup")" = "$recorded_before_sha" ] \
    && [ "$(file_sha "$recorded_candidate")" = "$recorded_after_sha" ] \
    || die 'retained Caddy backup or candidate digest does not match the transaction'
  if [ "$BEFORE_SLOT" != "$recorded_slot" ] \
    || ! verify_converged_views "$recorded_before_sha" "$recorded_slot" "$BEFORE_CONFIG_SHA" false; then
    die 'Caddy rollback has not restored the recorded old configuration and HTTPS health'
  fi
  archive="${recorded_backup}.rolled-back.env"
  [ ! -e "$archive" ] && [ ! -L "$archive" ] \
    || die 'Caddy rollback acknowledgement already exists'
  [ ! -e "${recorded_backup}.release.env" ] && [ ! -L "${recorded_backup}.release.env" ] \
    || die 'rolled-back Caddy release still has a completion record'
  mv "$TRANSACTION_PATH" "$archive" || die 'could not archive the verified Caddy rollback transaction'
  log "CADDY_CONFIG_ROLLBACK_ACKNOWLEDGED commit=${COMMIT} active_slot=${recorded_slot} archive=${archive}"
}

write_transaction() {
  local phase="$1" temporary

  temporary="$(mktemp "${TRANSACTION_PATH}.tmp.XXXXXX")" || return 1
  {
    if [ "$MODE" = attach-release-router ]; then
      printf 'VERSION=2\nATTACH_UNIT_ID=%s\nATTACH_SOURCE_ID=%s\nATTACH_CADDY_ID=%s\n' \
        "$ATTACH_UNIT_ID" "$ATTACH_SOURCE_ID" "$ATTACH_CADDY_ID"
      printf 'HOST_INODE=%s\nBEFORE_CONFIG_SHA=%s\nAFTER_CONFIG_SHA=%s\n' \
        "$HOST_INODE" "$BEFORE_CONFIG_SHA" "$AFTER_CONFIG_SHA"
    else
      printf 'VERSION=1\n'
    fi
    printf 'CADDYFILE=%s\n' "$CADDYFILE"
    printf 'BACKUP_PATH=%s\n' "$BACKUP_PATH"
    printf 'CANDIDATE_PATH=%s\n' "$CANDIDATE_PATH"
    printf 'BEFORE_SHA=%s\n' "$BEFORE_SHA"
    printf 'AFTER_SHA=%s\n' "$AFTER_SHA"
    printf 'COMMIT=%s\n' "$COMMIT"
    printf 'REQUESTED_DIGEST=%s\n' "$REQUESTED_DIGEST"
    printf 'ACTIVE_SLOT=%s\n' "$BEFORE_SLOT"
    printf 'PHASE=%s\n' "$phase"
  } >"$temporary"
  chmod 0600 "$temporary" || {
    rm -f "$temporary"
    return 1
  }
  mv -f "$temporary" "$TRANSACTION_PATH" || {
    rm -f "$temporary"
    return 1
  }
  TRANSACTION_CREATED=true
}

write_completion_record() {
  local temporary

  temporary="$(mktemp "${RECORD_PATH}.tmp.XXXXXX")" || return 1
  {
    printf 'COMMIT=%s\n' "$COMMIT"
    printf 'REQUESTED_DIGEST=%s\n' "$REQUESTED_DIGEST"
    printf 'FINAL_SHA=%s\n' "$AFTER_SHA"
    printf 'ACTIVE_SLOT=%s\n' "$AFTER_SLOT"
    printf 'BACKUP_PATH=%s\n' "$BACKUP_PATH"
    printf 'COMPLETED_AT=%s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')"
  } >"$temporary"
  chmod 0600 "$temporary" || {
    rm -f "$temporary"
    return 1
  }
  mv -f "$temporary" "$RECORD_PATH" || {
    rm -f "$temporary"
    return 1
  }
  COMPLETION_RECORD_CREATED=true
}

rollback_previous_configuration() {
  local result=0

  [ -n "$BACKUP_PATH" ] && [ -f "$BACKUP_PATH" ] && [ -n "$BEFORE_SHA" ] \
    || return 1
  if [ "$ATTACH_GUARD" = true ]; then
    guarded_source_ok && [ "$(file_sha "$BACKUP_PATH")" = "$BEFORE_SHA" ] \
      && [ "$(file_identity "$CADDYFILE")" = "$HOST_INODE" ] || return 1
  fi
  if ! write_file_preserving_inode "$BACKUP_PATH" "$CADDYFILE"; then
    log 'ERROR: could not restore the host Caddyfile inode from its backup' >&2
    result=1
  fi
  if ! sync_caddy_startup_file; then
    log 'ERROR: could not restore the Caddy startup bind from its backup' >&2
    result=1
  fi
  docker cp "$BACKUP_PATH" "${CADDY_CONTAINER}:${CONTAINER_ROLLBACK_PATH}" >/dev/null || result=1
  docker exec "$CADDY_CONTAINER" caddy validate --config "$CONTAINER_ROLLBACK_PATH" --adapter caddyfile >/dev/null 2>&1 \
    || result=1
  docker exec "$CADDY_CONTAINER" caddy reload --force --config "$CONTAINER_ROLLBACK_PATH" --adapter caddyfile >/dev/null 2>&1 \
    || result=1
  verify_converged_views "$BEFORE_SHA" "$BEFORE_SLOT" "$BEFORE_CONFIG_SHA" false \
    || result=1
  if [ "$ATTACH_GUARD" = true ]; then
    origin_connection_confirm || result=1
  fi
  [ "$result" -eq 0 ]
}

recover_guarded_attachment() {
  local fields key value recorded_unit="" active_json active_facts active_sha

  # ExecStopPost can run after normal success, before any writes, or after an
  # unexpected receiver death. Only the journal from this invocation is ours.
  if [ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ]; then
    return 0
  fi
  fields="$(read_recorded_transaction)" || die 'stop-post found an unrecognized Caddy transaction'
  while IFS='=' read -r key value; do
    case "$key" in
      BEFORE_SHA) BEFORE_SHA="$value" ;;
      AFTER_SHA) AFTER_SHA="$value" ;;
      ACTIVE_SLOT) BEFORE_SLOT="$value" ;;
      BACKUP_PATH) BACKUP_PATH="$value" ;;
      CANDIDATE_PATH) CANDIDATE_PATH="$value" ;;
      ATTACH_UNIT_ID) recorded_unit="$value" ;;
      ATTACH_SOURCE_ID) ATTACH_SOURCE_ID="$value" ;;
      ATTACH_CADDY_ID) ATTACH_CADDY_ID="$value" ;;
      HOST_INODE) HOST_INODE="$value" ;;
      BEFORE_CONFIG_SHA) BEFORE_CONFIG_SHA="$value" ;;
      AFTER_CONFIG_SHA) AFTER_CONFIG_SHA="$value" ;;
    esac
  done <<<"$fields"
  [ -n "$recorded_unit" ] && [ "$recorded_unit" = "$ATTACH_UNIT_ID" ] \
    || die 'stop-post will not touch a different Caddy transaction'
  validate_root_owned_directory 'Caddy rollback backup directory' "$BACKUP_DIR"
  validate_root_owned_readonly_file 'Caddy rollback backup' "$BACKUP_PATH"
  validate_root_owned_readonly_file 'retained Caddy candidate' "$CANDIDATE_PATH"
  if [ "$(file_sha "$BACKUP_PATH")" != "$BEFORE_SHA" ] \
    || [ "$(file_sha "$CANDIDATE_PATH")" != "$AFTER_SHA" ] \
    || [ "$(file_identity "$CADDYFILE")" != "$HOST_INODE" ] \
    || ! guarded_source_ok; then
    die 'stop-post could not verify the original/candidate files and serving generation'
  fi

  if ! active_json="$(read_active_config)" || ! active_facts="$(caddy_json_proxy_facts "$active_json")" \
    || ! active_sha="$(caddy_json_sha "$active_json" "active:${active_facts%% *}")"; then
    die 'stop-post could not identify active Caddy configuration'
  fi
  case "${active_facts%% *}:${active_sha}" in
    "${BEFORE_SLOT}:${BEFORE_CONFIG_SHA}"|"router:${AFTER_CONFIG_SHA}") ;;
    *) die 'stop-post refuses to overwrite an unrelated active Caddy configuration' ;;
  esac

  # A killed write may leave a prefix of either known artifact. Reject any
  # other edit, even with a matching invocation ID and open transaction.
  if ! docker exec "$CADDY_CONTAINER" cat "$CADDY_CONFIG_PATH" | python3 -c '
import pathlib, sys
original, candidate, host = (pathlib.Path(p).read_bytes() for p in sys.argv[1:])
startup = sys.stdin.buffer.read(262145)
for live in (host, startup):
    if not (original.startswith(live) or candidate.startswith(live)):
        raise SystemExit(1)
' "$BACKUP_PATH" "$CANDIDATE_PATH" "$CADDYFILE"; then
    die 'stop-post found host/startup Caddyfile bytes outside the transaction'
  fi

  if ! verify_converged_views "$BEFORE_SHA" "$BEFORE_SLOT" "$BEFORE_CONFIG_SHA" false; then
    CONTAINER_ROLLBACK_PATH="/tmp/sub2api-caddy-config-rollback-${COMMIT}-${$}.Caddyfile"
    rollback_previous_configuration || die 'stop-post could not verify rollback; retained the transaction'
  elif ! origin_connection_confirm; then
    die 'stop-post sees the original Caddy configuration but origin probes are failing'
  fi
  RECORD_PATH="${BACKUP_PATH}.release.env"
  if [ -e "$RECORD_PATH" ] || [ -L "$RECORD_PATH" ]; then
    validate_root_owned_readonly_file 'interrupted Caddy completion record' "$RECORD_PATH"
    mv -- "$RECORD_PATH" "${RECORD_PATH}.interrupted" \
      || die 'stop-post could not preserve interrupted completion evidence'
  fi
  log 'CADDY_ATTACHMENT_DIRECT_VERIFIED; journal and backup retained for acknowledgement'
}

cleanup() {
  local exit_status=$? rollback_status=0

  trap - EXIT
  set +e
  if ! remount_caddy_startup_read_only; then
    log 'ERROR: Caddy startup bind may still be read-write' >&2
    exit_status=1
  fi
  if [ "$TRANSACTION_CREATED" = true ] \
    && { [ -e "$TRANSACTION_PATH" ] || [ -L "$TRANSACTION_PATH" ]; }; then
    log 'release failed after transaction creation; attempting forced Caddy rollback' >&2
    if [ "$COMPLETION_RECORD_CREATED" = true ] && [ -n "$RECORD_PATH" ]; then
      if rm -f "$RECORD_PATH"; then
        COMPLETION_RECORD_CREATED=false
      else
        log "ERROR: could not remove completion record after failed release: ${RECORD_PATH}" >&2
        exit_status=1
      fi
    fi
    if rollback_previous_configuration; then
      log 'previous Caddy configuration was restored; transaction and backup were retained' >&2
    else
      rollback_status=1
      log "ERROR: rollback verification failed; transaction retained at ${TRANSACTION_PATH}" >&2
    fi
  fi
  [ -z "$INPUT_PATH" ] || rm -f "$INPUT_PATH"
  if [ -n "$CONTAINER_CANDIDATE_PATH" ]; then
    docker exec "$CADDY_CONTAINER" rm -f "$CONTAINER_CANDIDATE_PATH" >/dev/null 2>&1 || true
  fi
  if [ -n "$CONTAINER_ROLLBACK_PATH" ]; then
    docker exec "$CADDY_CONTAINER" rm -f "$CONTAINER_ROLLBACK_PATH" >/dev/null 2>&1 || true
  fi
  if [ "$exit_status" -eq 0 ] && [ "$rollback_status" -ne 0 ]; then
    exit_status=1
  fi
  exit "$exit_status"
}
trap cleanup EXIT
if [ "$MODE" = attach-release-router ]; then
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
fi

read_input() {
  local input_dir

  input_dir="${TMPDIR:-/tmp}"
  INPUT_PATH="$(mktemp "${input_dir%/}/sub2api-caddy-config-release.XXXXXX")" \
    || die 'could not create a private Caddyfile input file'
  if ! python3 -c '
import sys

path = sys.argv[1]
limit = int(sys.argv[2])
payload = sys.stdin.buffer.read(limit + 1)
if len(payload) > limit:
    raise SystemExit(2)
if not payload.strip() or b"\x00" in payload:
    raise SystemExit(3)
try:
    payload.decode("utf-8")
except UnicodeDecodeError:
    raise SystemExit(4)
with open(path, "wb") as destination:
    destination.write(payload)
' "$INPUT_PATH" "$MAX_INPUT_BYTES"; then
    die "Caddyfile stdin must be non-empty UTF-8 text no larger than ${MAX_INPUT_BYTES} bytes"
  fi
}

ensure_backup_directory() {
  if [ -e "$BACKUP_DIR" ] || [ -L "$BACKUP_DIR" ]; then
    [ -d "$BACKUP_DIR" ] && [ ! -L "$BACKUP_DIR" ] \
      || die "Caddy backup directory is unsafe: ${BACKUP_DIR}"
  else
    mkdir -p "$BACKUP_DIR" || die "could not create Caddy backup directory: ${BACKUP_DIR}"
  fi
  chmod 0700 "$BACKUP_DIR" || die "could not protect Caddy backup directory: ${BACKUP_DIR}"
  if [ "$TEST_MODE" != 1 ]; then
    [ "$(file_metadata "$BACKUP_DIR")" = '0:0:700' ] \
      || die "Caddy backup directory must be root-owned mode 0700: ${BACKUP_DIR}"
  fi
}

require_no_pending_transactions() {
  local path

  for path in \
    "$GCP_TRANSACTION_PATH" \
    "$CUSTOMER_TRANSACTION_PATH" \
    "$BLUE_GREEN_TRANSACTION_PATH" \
    "$TRANSACTION_PATH"; do
    [ "$path" != "${1:-}" ] || continue
    [ ! -e "$path" ] && [ ! -L "$path" ] \
      || die "unfinished Caddy or release transaction exists: ${path}"
  done
}

if [ "$ATTACH_GUARD" = true ]; then
  if [ "$TEST_MODE" != 1 ]; then
    verify_attachment_supervisor \
      || die 'guarded Caddy attachment must run detached as a root systemd service (see the cutover runbook)'
  else
    ATTACH_UNIT_ID="${ATTACH_UNIT_ID:-00000000000000000000000000000001}"
  fi
fi

read_input
ACTUAL_SHA="$(file_sha "$INPUT_PATH")" || die 'could not calculate Caddyfile digest'
[ "$REQUESTED_DIGEST" = "sha256:${ACTUAL_SHA}" ] \
  || die 'Caddyfile digest does not match CONFIG_DIGEST'

validate_root_owned_directory 'application directory' "$APP_DIR"
validate_root_owned_readonly_file 'host Caddyfile' "$CADDYFILE"
if ! sub2api_maintenance_lock_open "$MAINTENANCE_LOCK_FILE"; then
  die "unsafe maintenance lock: ${SUB2API_MAINTENANCE_LOCK_ERROR}"
fi
if [ "$ATTACH_GUARD" = true ]; then
  flock -w 2 -x 8 || die 'guarded attachment could not acquire the maintenance lock'
else
  flock -w 120 -x 8 || die 'timed out waiting for the maintenance lock'
fi
if [ "$MODE" = acknowledge-rollback ] || [ "$MODE" = recover-router-attachment ]; then
  require_no_pending_transactions "$TRANSACTION_PATH"
else
  require_no_pending_transactions
fi
docker inspect "$CADDY_CONTAINER" >/dev/null 2>&1 \
  || die "Caddy container is missing: ${CADDY_CONTAINER}"
[ "$(docker inspect "$CADDY_CONTAINER" --format '{{.State.Running}}')" = true ] \
  || die "Caddy container is not running: ${CADDY_CONTAINER}"
if [ "$MODE" = recover-router-attachment ]; then
  [ ! -e "$LOCAL_RELEASE_STATE_PATH" ] && [ ! -L "$LOCAL_RELEASE_STATE_PATH" ] \
    || die 'stop-post will not change Caddy during a local application release'
  recover_guarded_attachment
  exit 0
fi

HOST_INODE="$(file_identity "$CADDYFILE")" || die 'could not record host Caddyfile inode'
BEFORE_SHA="$(file_sha "$CADDYFILE")" || die 'could not calculate current host Caddyfile digest'
assert_current_views
AFTER_SLOT="$BEFORE_SLOT"
if [ "$BEFORE_SLOT" = router ] || [ "$MODE" = attach-release-router ] || [ "$MODE" = detach-release-router ]; then
  [ ! -e "$LOCAL_RELEASE_STATE_PATH" ] && [ ! -L "$LOCAL_RELEASE_STATE_PATH" ] \
    || die 'cannot reload Caddy during a local application release'
  # shellcheck disable=SC1091 # Installed alongside the Caddy release receiver.
  . "${SCRIPT_DIR}/sub2api-release-router.sh"
  sub2api_router idle || die 'cannot reload Caddy while a release-router intent is pending'
  if [ "$MODE" = detach-release-router ] && [ "$BEFORE_SLOT" = router ] \
    && [ "$(docker inspect sub2api-release-proxy --format '{{.State.Running}}')" = false ]; then
    # Recover from a stopped proxy, not from an ambiguous live split. The
    # startup map is the committed direction when no intent is pending.
    if sub2api_router live >/dev/null 2>&1; then
      die 'unexpected live router socket for a stopped proxy'
    fi
    ROUTED_CONTAINER="$(sub2api_router startup-selected)" || die 'no exclusive committed router direction'
    local_state_dir="${SUB2API_NODE_STATE_DIR:-/var/lib/sub2api/runtime}"
    traffic_state="${SUB2API_TRAFFIC_STATE_FILE_HOST:-${local_state_dir}/traffic-state}"
    background_state="${SUB2API_BACKGROUND_STATE_DIR_HOST:-${local_state_dir}/background}/${ROUTED_CONTAINER}"
    for state_file in "$traffic_state" "$background_state"; do
      [ -f "$state_file" ] && [ ! -L "$state_file" ] && [ "$(file_metadata "$state_file")" = '0:0:644' ] \
        || die 'offline detach requires protected runtime state files'
    done
    [ "$(cat "$traffic_state")" = accepting ] && [ "$(cat "$background_state")" = active ] \
      && [ "$(docker inspect "$ROUTED_CONTAINER" --format '{{.State.Running}} {{.State.Health.Status}}')" = 'true healthy' ] \
      || die 'offline detach requires a verified healthy serving/background slot'
    log "offline detach targets only the committed active slot ${ROUTED_CONTAINER}"
  else
    ROUTED_CONTAINER="$(sub2api_router selected)" || die 'release-router direction is not exclusive and converged'
    sub2api_router ready "$ROUTED_CONTAINER" || die 'selected release-router target is not healthy'
    timeout 8s docker exec "$CADDY_CONTAINER" sh -c \
      'wget -Y off -q -T 6 -O /dev/null http://sub2api-release-proxy:8080/health' \
      || die 'Caddy cannot reach the private release-router listener'
  fi
  if [ "$MODE" = attach-release-router ]; then
    [ "$ROUTED_CONTAINER" = "sub2api-${BEFORE_SLOT}" ] \
      || die 'release router must exclusively select the current direct blue/green slot before attachment'
    [ "${SUB2API_DUAL_NODE_RUNTIME_ENABLED:-false}" = true ] \
      && [ "${SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE:-local}" = external ] \
      || die 'release-router attachment requires external dependencies and the local background fence'
    sub2api_router_memory_gate "$APP_DIR" before-start || die 'memory gate refused release-router attachment'
    AFTER_SLOT=router
  elif [ "$MODE" = detach-release-router ]; then
    [ "$BEFORE_SLOT" = router ] || die 'Caddy is not attached to the release router'
    AFTER_SLOT="${ROUTED_CONTAINER#sub2api-}"
  fi
fi
check_active_runtime_contract \
  || die "active sub2api-${BEFORE_SLOT} does not expose the required 128 MiB HTTP/WS ingress limits and matching OCI revision"
if [ "$MODE" = attach-release-router ] || [ "$MODE" = detach-release-router ] \
  || { [ "$MODE" = acknowledge-rollback ] && [ "$ACTUAL_SHA" = "$BEFORE_SHA" ]; }; then
  if [ "$ACTUAL_SHA" != "$BEFORE_SHA" ] || ! verify_source_contract "$INPUT_PATH" "$BEFORE_SLOT" projected; then
    die 'router wiring requires the exact current protected Caddyfile and its 128 MiB contract'
  fi
else
  verify_source_contract "$INPUT_PATH" "$BEFORE_SLOT" template \
    || die 'candidate template does not have the required blue-only 128 MiB Caddy contract with PUT-only 300 MB uploads'
fi
if [ "$MODE" = acknowledge-rollback ]; then
  acknowledge_rolled_back_transaction
  exit 0
fi
if [ "$MODE" = attach-release-router ]; then
  if ! ATTACH_SOURCE_ID="$(docker inspect "$ROUTED_CONTAINER" --format '{{.Id}}')" \
    || ! ATTACH_CADDY_ID="$(docker inspect "$CADDY_CONTAINER" --format '{{.Id}}')" \
    || [[ ! "$ATTACH_SOURCE_ID" =~ ^[0-9a-f]{64}$ || ! "$ATTACH_CADDY_ID" =~ ^[0-9a-f]{64}$ ]] \
    || ! guarded_source_ok; then
    die 'could not verify the exact direct serving and background generation'
  fi
  origin_connection_confirm || die 'direct origin HTTP/WS baseline failed; Caddy unchanged'
fi

ensure_backup_directory
release_stamp="$(date -u '+%Y%m%dT%H%M%SZ')-${COMMIT:0:12}"
BACKUP_PATH="$(mktemp "${BACKUP_DIR}/Caddyfile.before-caddy-config-release-${release_stamp}.XXXXXX")" \
  || die 'could not allocate a Caddy rollback backup'
CANDIDATE_PATH="$(mktemp "${BACKUP_DIR}/Caddyfile.candidate-caddy-config-release-${release_stamp}.XXXXXX")" \
  || die 'could not allocate a Caddy candidate file'
RECORD_PATH="${BACKUP_PATH}.release.env"
cp "$CADDYFILE" "$BACKUP_PATH" || die 'could not capture the Caddy rollback backup'
chmod 0600 "$BACKUP_PATH" "$CANDIDATE_PATH" || die 'could not protect Caddy release artifacts'
[ "$(file_sha "$BACKUP_PATH")" = "$BEFORE_SHA" ] \
  || die 'host Caddyfile changed while its backup was captured'
render_candidate || die 'could not project the active slot and retain host-managed proxy routes from the verified Caddy backup'
verify_source_contract "$CANDIDATE_PATH" "$AFTER_SLOT" projected \
  || die 'projected Caddyfile violates the 128 MiB / PUT-only 300 MB Caddy contract'
AFTER_SHA="$(file_sha "$CANDIDATE_PATH")" || die 'could not calculate projected Caddyfile digest'
[ "$(file_sha "$CADDYFILE")" = "$BEFORE_SHA" ] \
  || die 'host Caddyfile changed while the candidate was prepared'

CONTAINER_CANDIDATE_PATH="/tmp/sub2api-caddy-config-release-${COMMIT}-${$}.Caddyfile"
CONTAINER_ROLLBACK_PATH="/tmp/sub2api-caddy-config-rollback-${COMMIT}-${$}.Caddyfile"
docker cp "$CANDIDATE_PATH" "${CADDY_CONTAINER}:${CONTAINER_CANDIDATE_PATH}" >/dev/null \
  || die 'could not copy candidate Caddyfile into the Caddy container'
docker exec "$CADDY_CONTAINER" caddy validate --config "$CONTAINER_CANDIDATE_PATH" --adapter caddyfile >/dev/null 2>&1 \
  || die 'Caddy candidate validation failed before any live mutation'
candidate_json="$(docker exec "$CADDY_CONTAINER" caddy adapt --config "$CONTAINER_CANDIDATE_PATH" --adapter caddyfile 2>/dev/null)" \
  || die 'could not adapt candidate Caddyfile'
candidate_facts="$(caddy_json_proxy_facts "$candidate_json")" \
  || die 'candidate Caddyfile does not uniquely select the active slot'
[ "${candidate_facts%% *}" = "$AFTER_SLOT" ] \
  || die 'candidate Caddyfile does not uniquely select the expected application upstream'
if [ "$AFTER_SLOT" = router ]; then
  printf '%s\n' "$candidate_json" | sub2api_router view \
    || die 'candidate Caddy configuration does not exclusively use the release router'
fi
[ "${candidate_facts#* }" = "$BEFORE_INDEPENDENT_PROXY_SHA" ] \
  || die 'candidate Caddyfile changes host-managed proxy routes'
verify_caddy_json_body_contract "$candidate_json" \
  || die 'candidate Caddy JSON violates the 128 MiB / PUT-only 300 MB body contract'
AFTER_CONFIG_SHA="$(caddy_json_sha "$candidate_json" "$CONTAINER_CANDIDATE_PATH")" \
  || die 'could not normalize candidate Caddy JSON'
if [ "$MODE" = attach-release-router ]; then
  sub2api_router_memory_gate "$APP_DIR" before-switch \
    || die 'memory gate refused attachment before Caddy mutation'
fi

write_transaction prepared || die 'could not publish the Caddy configuration transaction'
write_file_preserving_inode "$CANDIDATE_PATH" "$CADDYFILE" \
  || die 'could not update the host Caddyfile inode'
[ "$(file_identity "$CADDYFILE")" = "$HOST_INODE" ] \
  || die 'host Caddyfile inode changed during the release'
sync_caddy_startup_file \
  || die 'could not synchronize the Caddy startup bind'
write_transaction reload-attempted || die 'could not record the Caddy reload attempt'
docker exec "$CADDY_CONTAINER" caddy reload --force --config "$CADDY_CONFIG_PATH" --adapter caddyfile >/dev/null 2>&1 \
  || die 'Caddy reload failed'
verify_converged_views "$AFTER_SHA" "$AFTER_SLOT" "$AFTER_CONFIG_SHA" true \
  || die 'host, startup, and active Caddy views did not converge after reload'
if [ "$MODE" = attach-release-router ]; then
  watch_router_attachment || die 'guarded attachment failed its origin HTTP/WS checks'
  guarded_source_ok && [ "$(sub2api_router selected)" = "$ROUTED_CONTAINER" ] \
    || die 'guarded attachment no longer exclusively selects the original generation'
fi
write_completion_record || die 'could not record the completed Caddy configuration release'
rm -f "$TRANSACTION_PATH" || die 'could not clear the completed Caddy configuration transaction'
TRANSACTION_CREATED=false
rm -f "$CANDIDATE_PATH" || true
log "CADDY_CONFIG_RELEASED mode=${MODE} commit=${COMMIT} requested_digest=${REQUESTED_DIGEST} final_sha=${AFTER_SHA} active_slot=${AFTER_SLOT} backup=${BACKUP_PATH} record=${RECORD_PATH}"
