#!/usr/bin/env bash

set -Eeuo pipefail

TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY_DIR="$(cd "${TEST_DIR}/.." && pwd)"
RECEIVER="${DEPLOY_DIR}/sub2api-caddy-config-release.sh"
TEST_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/sub2api-caddy-config-release-test.XXXXXX")"
TEST_ROOT="$(cd "$TEST_ROOT" && pwd -P)"
FAKE_BIN="${TEST_ROOT}/bin"
FAKE_CONTAINER_ROOT="${TEST_ROOT}/container"
FAKE_JSON="${TEST_ROOT}/fake-caddy-json.py"
APP_DIR="${TEST_ROOT}/app"
BACKUP_DIR="${APP_DIR}/backups"
HOST_CADDY="${TEST_ROOT}/host.Caddyfile"
STARTUP_CADDY="${TEST_ROOT}/startup.Caddyfile"
ACTIVE_JSON="${TEST_ROOT}/active.json"
CONFIG_FILE="${TEST_ROOT}/autodeploy.env"
LOCK_DIR="${TEST_ROOT}/locks"
LOCK_FILE="${LOCK_DIR}/maintenance.lock"
DOCKER_LOG="${TEST_ROOT}/docker.log"
NSENTER_LOG="${TEST_ROOT}/nsenter.log"
CURL_LOG="${TEST_ROOT}/curl.log"
FLOCK_LOG="${TEST_ROOT}/flock.log"
FAIL_VALIDATE="${TEST_ROOT}/fail-validate"
FAIL_RELOAD="${TEST_ROOT}/fail-reload"
LOCK_BUSY="${TEST_ROOT}/lock-busy"
BAD_ACTIVE_ENV="${TEST_ROOT}/bad-active-env"
BAD_ACTIVE_WS_ENV="${TEST_ROOT}/bad-active-ws-env"
BAD_ACTIVE_REVISION="${TEST_ROOT}/bad-active-revision"
FAIL_TRANSACTION_CLEAR="${TEST_ROOT}/fail-transaction-clear"
PUBLIC_HEALTH_FAILURES="${TEST_ROOT}/public-health-failures"
FAKE_ROUTER_STATE="${TEST_ROOT}/router"
SLEEP_LOG="${TEST_ROOT}/sleep.log"
TRANSACTION_PATH="${APP_DIR}/.sub2api-caddy-config-release-transaction.env"
COMMIT='0123456789abcdef0123456789abcdef01234567'

cleanup() {
  rm -rf "$TEST_ROOT"
}
trap cleanup EXIT

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_contains() {
  local path="$1" expected="$2"

  grep -Fq -- "$expected" "$path" || {
    sed -n '1,220p' "$path" >&2 || true
    fail "expected '${expected}' in ${path}"
  }
}

assert_not_contains() {
  local path="$1" unexpected="$2"

  if grep -Fq -- "$unexpected" "$path"; then
    sed -n '1,220p' "$path" >&2 || true
    fail "did not expect '${unexpected}' in ${path}"
  fi
}

assert_equal() {
  local actual="$1" expected="$2" label="$3"

  [ "$actual" = "$expected" ] || fail "${label}: expected ${expected}, got ${actual}"
}

file_sha() {
  sha256sum "$1" | awk '{print $1}'
}

file_inode() {
  stat -c '%i' "$1" 2>/dev/null || stat -f '%i' "$1"
}

json_sha() {
  python3 - "$1" "$2" <<'PY'
import hashlib
import json
import re
import sys

with open(sys.argv[1], "r", encoding="utf-8") as source:
    config = json.load(source)

startup_path = "/etc/caddy/Caddyfile"
source_identity = sys.argv[2]
rollback_patterns = (
    re.compile(r"/tmp/sub2api-release-rollback-sub2api(?:-(?:blue|green))?\.Caddyfile"),
    re.compile(r"/tmp/sub2api-caddy-config-rollback-[0-9a-f]{40}-[0-9]+\.Caddyfile"),
)
if source_identity.startswith("active:"):
    active_slot = source_identity.removeprefix("active:")
    if active_slot not in {"blue", "green", "legacy"}:
        raise SystemExit(1)
else:
    active_slot = None

def generated(path):
    if active_slot is None:
        return path == source_identity
    if path in {
        startup_path,
        "/tmp/sub2api-release-{}.Caddyfile".format("sub2api" if active_slot == "legacy" else "sub2api-" + active_slot),
    }:
        return True
    return any(pattern.fullmatch(path) for pattern in rollback_patterns)

def normalize(value):
    if isinstance(value, dict):
        if value.get("handler") == "file_server" and isinstance(value.get("hide"), list):
            value["hide"] = [
                {"sub2api_generated_caddy_source": True}
                if isinstance(item, str) and generated(item)
                else item
                for item in value["hide"]
            ]
        for child in value.values():
            normalize(child)
    elif isinstance(value, list):
        for child in value:
            normalize(child)

normalize(config)
print(hashlib.sha256(json.dumps(config, sort_keys=True, separators=(",", ":")).encode("utf-8")).hexdigest())
PY
}

assert_source_body_contract() {
  python3 - "$1" <<'PY'
import re
import sys

text = open(sys.argv[1], "r", encoding="utf-8").read()
max_sizes = re.findall(r"(?m)^\s*max_size\s+([^\s#]+)", text)
thresholds = [line for line in text.splitlines() if "Content-Length" in line]
messages = re.findall(r"(?m)^\s*respond\s+\"[^\"\n]*超过 128MiB[^\"\n]*\"\s+413(?:\s+#.*)?$", text)
if max_sizes != ["128MiB", "300MB", "128MiB"] * 2:
    raise SystemExit(1)
if len(thresholds) != 6 or text.count("超过 300MB") != 2:
    raise SystemExit(1)
for line, size in zip(thresholds, [134217728, 300000000, 134217728] * 2):
    if re.findall(r"(?<![<>=])>\s*([0-9]+)", line) != [str(size)]:
        raise SystemExit(1)
if len(messages) != 4:
    raise SystemExit(1)
PY
}

assert_json_body_contract() {
  python3 - "$1" <<'PY'
import json
import re
import sys

config = json.load(open(sys.argv[1], "r", encoding="utf-8"))
sizes = []
expressions = []
def walk(value):
    if isinstance(value, dict):
        if value.get("handler") == "request_body":
            sizes.append(value.get("max_size"))
        for child in value.values():
            if isinstance(child, str) and "Content-Length" in child:
                expressions.append(child)
            walk(child)
    elif isinstance(value, list):
        for child in value:
            walk(child)
walk(config)
if sizes != [134217728, 300000000, 134217728] * 2 or len(expressions) != 6:
    raise SystemExit(1)
if any(re.findall(r"(?<![<>=])>\s*([0-9]+)", value) != [str(size)] for value, size in zip(expressions, sizes)):
    raise SystemExit(1)
PY
}

write_caddyfile() {
  local destination="$1" slot="$2" max_size="$3" threshold="$4"
  local container="sub2api-${slot}"
  [ "$slot" != legacy ] || container=sub2api

  cat >"$destination" <<EOF
{
  admin 127.0.0.1:2019
}

(sub2_proxy) {
  reverse_proxy ${container}:8080
}

EOF
  # Exercise the actual two API blocks, including matcher order and proxy aliases.
  awk '/^api\./ { site=1 } site { gsub(/\t/, "  "); print } /^}/ { site=0 }' "$DEPLOY_DIR/aws-candidate/Caddyfile" \
    | sed -e "s/max_size 128MiB/max_size $max_size/g" -e "s/> 134217728/> $threshold/g" >>"$destination"
  chmod 0600 "$destination"
}

make_template() {
  local max_size="$1" threshold="$2" output="$3"

  write_caddyfile "$output" blue "$max_size" "$threshold"
}

reset_fixture() {
  local slot="$1" max_size="$2" threshold="$3"

  rm -rf "$BACKUP_DIR"
  rm -f "$TRANSACTION_PATH" "$FAIL_VALIDATE" "$FAIL_RELOAD" "$LOCK_BUSY" "$BAD_ACTIVE_ENV" "$BAD_ACTIVE_WS_ENV" \
    "$BAD_ACTIVE_REVISION" "$FAIL_TRANSACTION_CLEAR" "$PUBLIC_HEALTH_FAILURES"
  : >"$DOCKER_LOG"
  : >"$NSENTER_LOG"
  : >"$CURL_LOG"
  : >"$FLOCK_LOG"
  : >"$SLEEP_LOG"
  write_caddyfile "$HOST_CADDY" "$slot" "$max_size" "$threshold"
  # Start from the previous four-guard file. Router attach/detach must be
  # dial-only even before an operator has published the upload exception.
  perl -0pi -e 's/^  \@dh_upload_request_body \{.*?(?=^  \@too_large_default_body )//msg' "$HOST_CADDY"
  cp "$HOST_CADDY" "$STARTUP_CADDY"
  chmod 0600 "$STARTUP_CADDY"
  local container="sub2api-${slot}"
  [ "$slot" != legacy ] || container=sub2api
  "$FAKE_JSON" "$HOST_CADDY" "/tmp/sub2api-release-${container}.Caddyfile" >"$ACTIVE_JSON"
}

add_independent_proxy() {
  local destination="$1" path="$2" dial="$3"
  python3 - "$destination" "$path" "$dial" <<'PY'
from pathlib import Path
import sys

file = Path(sys.argv[1])
anchor = "  # sub2api: preserve host-managed exact-path proxies\n"
block = "  handle {} {{\n    reverse_proxy {}\n  }}\n".format(*sys.argv[2:])
file.write_text(file.read_text().replace(anchor, block, 1))
PY
}

run_receiver() {
  local candidate="$1" digest output config_file

  digest="${2:-sha256:$(file_sha "$candidate")}"
  output="$3"
  config_file="${4:-$CONFIG_FILE}"

  env \
    PATH="${FAKE_BIN}:${PATH}" \
    TMPDIR="$TEST_ROOT" \
    FAKE_ACTIVE_JSON="$ACTIVE_JSON" \
    FAKE_BAD_ACTIVE_ENV="$BAD_ACTIVE_ENV" \
    FAKE_BAD_ACTIVE_WS_ENV="$BAD_ACTIVE_WS_ENV" \
    FAKE_BAD_ACTIVE_REVISION="$BAD_ACTIVE_REVISION" \
    FAKE_CONTAINER_ROOT="$FAKE_CONTAINER_ROOT" \
    FAKE_COMMIT="$COMMIT" \
    FAKE_CURL_LOG="$CURL_LOG" \
    FAKE_PUBLIC_HEALTH_FAILURES="$PUBLIC_HEALTH_FAILURES" \
    FAKE_ROUTER_STATE="$FAKE_ROUTER_STATE" \
    FAKE_SLEEP_LOG="$SLEEP_LOG" \
    FAKE_DOCKER_LOG="$DOCKER_LOG" \
    FAKE_FAIL_TRANSACTION_CLEAR="$FAIL_TRANSACTION_CLEAR" \
    FAKE_FAIL_RELOAD="$FAIL_RELOAD" \
    FAKE_FAIL_VALIDATE="$FAIL_VALIDATE" \
    FAKE_FLOCK_LOG="$FLOCK_LOG" \
    FAKE_JSON="$FAKE_JSON" \
    FAKE_LOCK_BUSY="$LOCK_BUSY" \
    FAKE_NSENTER_LOG="$NSENTER_LOG" \
    FAKE_STARTUP_CADDY="$STARTUP_CADDY" \
    FAKE_TRANSACTION_PATH="$TRANSACTION_PATH" \
    SUB2API_CADDY_CONFIG_RELEASE_ALLOW_NON_ROOT_FOR_TESTS=1 \
    SUB2API_CADDY_CONFIG_RELEASE_CONFIG_FILE="$config_file" \
    /bin/bash "$RECEIVER" ${5:+"$5"} "$COMMIT" "$digest" <"$candidate" >"$output" 2>&1
}

mkdir -p "$FAKE_BIN" "$FAKE_CONTAINER_ROOT" "$APP_DIR" "$LOCK_DIR"
chmod 0700 "$LOCK_DIR"

cat >"$FAKE_JSON" <<'PY'
#!/usr/bin/env python3
import json
import re
import sys

text = open(sys.argv[1], "r", encoding="utf-8").read()
caddy_source = sys.argv[2] if len(sys.argv) > 2 else "/dev/stdin"
upstreams = re.search(r"(?m)^  reverse_proxy (.+)$", text).group(1).split()
hosts = re.findall(r"(?m)^(api\.[^\n{]*) \{$", text)
sizes = []
for value in re.findall(r"(?m)^\s*max_size\s+([^\s#]+)", text):
    if value in {"128MiB", "134217728"}:
        sizes.append(134217728)
    elif value in {"300MB", "300000000"}:
        sizes.append(300000000)
    elif value == "16MB":
        sizes.append(16000000)
    elif value == "100MB":
        sizes.append(100000000)
    else:
        sizes.append(-1)
thresholds = []
for line in text.splitlines():
    if "Content-Length" in line:
        thresholds.extend(re.findall(r"(?<![<>=])>\s*([0-9]+)", line))
if len(hosts) != 2 or len(sizes) not in (4, 6) or len(thresholds) != len(sizes):
    raise SystemExit(2)
def subroute(*actions):
    return [{"handler": "subroute", "routes": [{"handle": actions}]}]

matchers = [{"path": re.search(r"@responses_request_body path (.*)", text)[1].split()}, {}]
if len(sizes) == 6:
    matchers.insert(1, {"method": ["PUT"], "path": ["/api/v1/digital-human/upload/*"]})
routes = []
for index, host in enumerate(hosts):
    group = "group" + str(index)
    site_routes = []
    if index == 0:
        site_routes.append({"handle": [{"handler": "encode", "encodings": {"zstd": {}, "gzip": {}}}]})
        for path, dials in re.findall(r"(?m)^  handle (/[^ \n]+) \{\n    reverse_proxy ([^\n]+)\n  \}$", text):
            site_routes.append({
                "match": [{"path": [path]}],
                "group": group,
                "handle": [{"handler": "subroute", "routes": [{"handle": [{
                    "handler": "reverse_proxy", "upstreams": [{"dial": value} for value in dials.split()],
                }]}]}],
            })
    site_routes.append({"group": group, "match": [{"path": ["/internal", "/internal/v1", "/internal/v1/*"]}],
                        "handle": subroute({"handler": "static_response", "status_code": 404})})
    for guard_index, matcher in enumerate(matchers):
        guard = index * len(matchers) + guard_index
        header = "{http.request.header.Content-Length}"
        expr = f"{header} != '' && int({header}) > {thresholds[guard]}"
        label = "300MB" if "method" in matcher else "128MiB"
        site_routes.extend([{
            "match": [dict(matcher, expression={"expr": expr})],
            "group": group,
            "handle": subroute({"handler": "static_response", "status_code": 413, "body": "超过 " + label}),
        }, {
            **({"match": [matcher]} if matcher else {}),
            "group": group,
            "handle": subroute(
                {"handler": "request_body", "max_size": sizes[guard]},
                {"handler": "reverse_proxy", "upstreams": [{"dial": value} for value in upstreams]},
            ),
        }])
    routes.append({
        "match": [{"host": host.split(", ")}],
        "handle": [{"handler": "subroute", "routes": site_routes}],
        "terminal": True,
    })
routes.append({"match": [{"host": ["ttapi.cloud"]}], "handle": [{"handler": "file_server", "hide": [caddy_source]}]})
print(json.dumps({"apps": {"http": {"servers": {"srv0": {"listen": [":443"], "routes": routes}}}}}, separators=(",", ":")))
PY
chmod +x "$FAKE_JSON"

cat >"${FAKE_BIN}/docker" <<'EOF'
#!/usr/bin/env bash
set -eu

printf '%s\n' "$*" >>"$FAKE_DOCKER_LOG"

config_arg() {
  local value=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --config ]; then
      value="$2"
      break
    fi
    shift
  done
  [ -n "$value" ] || exit 90
  printf '%s\n' "$value"
}

container_config_path() {
  local path="$1"
  if [ "$path" = /etc/caddy/Caddyfile ]; then
    printf '%s\n' "$FAKE_STARTUP_CADDY"
  else
    printf '%s%s\n' "$FAKE_CONTAINER_ROOT" "$path"
  fi
}

case "${1:-}" in
  inspect)
    target="${2:-}"
    case "$target" in
      sub2api-caddy|sub2api-blue|sub2api-green|sub2api|sub2api-release-proxy) ;;
      *) exit 2 ;;
    esac
    if [ "${3:-}" = --format ]; then
      case "${4:-}" in
        '{{.State.Running}}')
          if [ "$target" = sub2api-release-proxy ] && [ -e "$FAKE_ROUTER_STATE/stopped" ]; then
            printf 'false\n'
          else
            printf 'true\n'
          fi
          ;;
        '{{.State.Running}} {{.State.Health.Status}}') printf 'true healthy\n' ;;
        '{{.Id}}')
          case "$target" in
            sub2api-caddy) printf '%064d\n' 1 ;;
            sub2api-blue) printf '%064d\n' 2 ;;
            sub2api-green) printf '%064d\n' 3 ;;
            *) exit 3 ;;
          esac
          ;;
        '{{.Id}} {{.State.Running}} {{.State.Health.Status}} {{index .Config.Labels "org.opencontainers.image.revision"}}')
          id_byte=2
          [ "$target" != sub2api-green ] || id_byte=3
          if [ -e "$FAKE_ROUTER_STATE/replaced-source" ]; then id_byte=4; fi
          printf '%064d true healthy %s\n' "$id_byte" "$FAKE_COMMIT"
          ;;
        '{{.State.Pid}}') printf '4242\n' ;;
        '{{range .Config.Env}}{{println .}}{{end}}')
          case "$target" in
            sub2api-blue|sub2api-green|sub2api)
              if [ -e "$FAKE_BAD_ACTIVE_ENV" ]; then
                printf '%s\n' 'SERVER_MAX_REQUEST_BODY_SIZE=134217728' 'GATEWAY_MAX_BODY_SIZE=100000000' 'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728'
              elif [ -e "$FAKE_BAD_ACTIVE_WS_ENV" ]; then
                printf '%s\n' 'SERVER_MAX_REQUEST_BODY_SIZE=134217728' 'GATEWAY_MAX_BODY_SIZE=134217728' 'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=100000000'
              else
                printf '%s\n' 'SERVER_MAX_REQUEST_BODY_SIZE=134217728' 'GATEWAY_MAX_BODY_SIZE=134217728' 'GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES=134217728'
              fi
              ;;
            *) exit 3 ;;
          esac
          ;;
        '{{index .Config.Labels "org.opencontainers.image.revision"}}')
          case "$target" in
            sub2api-blue|sub2api-green|sub2api)
              if [ -e "$FAKE_BAD_ACTIVE_REVISION" ]; then
                printf '%s\n' 'ffffffffffffffffffffffffffffffffffffffff'
              else
                printf '%s\n' "$FAKE_COMMIT"
              fi
              ;;
            *) exit 3 ;;
          esac
          ;;
        *) exit 4 ;;
      esac
    fi
    ;;
  cp)
    source_path="${2:-}"
    destination="${3:-}"
    case "$destination" in sub2api-caddy:/*) ;; *) exit 5 ;; esac
    container_path="${destination#sub2api-caddy:}"
    mkdir -p "${FAKE_CONTAINER_ROOT}$(dirname "$container_path")"
    cp "$source_path" "${FAKE_CONTAINER_ROOT}${container_path}"
    ;;
  exec)
    shift
    while [ "${1:-}" = -i ] || [ "${1:-}" = -e ]; do
      if [ "$1" = -e ]; then
        shift 2
      else
        shift
      fi
    done
    [ "${1:-}" = sub2api-caddy ] || exit 6
    shift
    case "${1:-}" in
      caddy)
        action="${2:-}"
        shift 2
        config_path="$(config_arg "$@")"
        if [ "$config_path" = /dev/stdin ]; then
          temporary="$(mktemp "${FAKE_CONTAINER_ROOT}/stdin.XXXXXX")"
          cat >"$temporary"
          source_path="$temporary"
        else
          source_path="$(container_config_path "$config_path")"
        fi
        [ -f "$source_path" ] || exit 7
        case "$action" in
          validate)
            [ ! -e "$FAKE_FAIL_VALIDATE" ] || exit 41
            ;;
          adapt)
            "$FAKE_JSON" "$source_path" "$config_path"
            ;;
          reload)
            case " $* " in *' --force '*) ;; *) exit 42 ;; esac
            if [ -e "$FAKE_FAIL_RELOAD" ]; then
              rm -f "$FAKE_FAIL_RELOAD"
              exit 43
            fi
            "$FAKE_JSON" "$source_path" "$config_path" >"$FAKE_ACTIVE_JSON"
            ;;
          *) exit 8 ;;
        esac
        ;;
      sha256sum)
        [ "${2:-}" = /etc/caddy/Caddyfile ] || exit 9
        sha256sum "$FAKE_STARTUP_CADDY"
        ;;
      cat)
        [ "${2:-}" = /etc/caddy/Caddyfile ] || exit 9
        cat "$FAKE_STARTUP_CADDY"
        ;;
      sh)
        args="$*"
        case "$args" in
          *'2019/config'*) cat "$FAKE_ACTIVE_JSON" ;;
          *'caddy adapt'*) "$FAKE_JSON" "$FAKE_STARTUP_CADDY" /etc/caddy/Caddyfile ;;
          *'/health'*) [ ! -e "${FAKE_FAIL_HEALTH:-/nonexistent}" ] ;;
          *) exit 10 ;;
        esac
        ;;
      rm)
        [ "${2:-}" = -f ] || exit 11
        rm -f "${FAKE_CONTAINER_ROOT}${3:-}"
        ;;
      *) exit 12 ;;
    esac
    ;;
  *) exit 13 ;;
esac
EOF
chmod +x "${FAKE_BIN}/docker"

cat >"${FAKE_BIN}/flock" <<'EOF'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >>"$FAKE_FLOCK_LOG"
[ ! -e "$FAKE_LOCK_BUSY" ]
EOF
chmod +x "${FAKE_BIN}/flock"

cat >"${FAKE_BIN}/curl" <<'EOF'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$@" >>"$FAKE_CURL_LOG"
if [ -f "$FAKE_PUBLIC_HEALTH_FAILURES" ]; then
  remaining="$(cat "$FAKE_PUBLIC_HEALTH_FAILURES")"
  if [ "$remaining" -gt 0 ]; then
    printf '%s\n' "$((remaining - 1))" >"$FAKE_PUBLIC_HEALTH_FAILURES"
    exit 35
  fi
fi
[ ! -e "${FAKE_FAIL_PUBLIC_HEALTH:-/nonexistent}" ]
EOF
chmod +x "${FAKE_BIN}/curl"

cat >"${FAKE_BIN}/sleep" <<'EOF'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$FAKE_SLEEP_LOG"
EOF
chmod +x "${FAKE_BIN}/sleep"

cat >"${FAKE_BIN}/rm" <<'EOF'
#!/usr/bin/env bash
set -eu

for argument in "$@"; do
  if [ "$argument" = "$FAKE_TRANSACTION_PATH" ] && [ -e "$FAKE_FAIL_TRANSACTION_CLEAR" ]; then
    exit 1
  fi
done
exec /bin/rm "$@"
EOF
chmod +x "${FAKE_BIN}/rm"

cat >"${FAKE_BIN}/nsenter" <<'EOF'
#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >>"$FAKE_NSENTER_LOG"
EOF
chmod +x "${FAKE_BIN}/nsenter"

cat >"$CONFIG_FILE" <<EOF
SUB2API_APP_DIR=${APP_DIR}
SUB2API_CADDY_CONTAINER=sub2api-caddy
SUB2API_CADDY_CONFIG_RELEASE_CADDYFILE=${HOST_CADDY}
SUB2API_CADDY_CONFIG_RELEASE_STARTUP_HOST_PATH=${STARTUP_CADDY}
SUB2API_CADDY_CONFIG_RELEASE_CADDY_CONFIG_PATH=/etc/caddy/Caddyfile
SUB2API_CADDY_CONFIG_RELEASE_BACKUP_DIR=${BACKUP_DIR}
SUB2API_PUBLIC_HEALTH_URL=https://api.turtleligpt.com/health
SUB2API_PUBLIC_HEALTH_RESOLVE=api.turtleligpt.com:443:127.0.0.1
SUB2API_MAINTENANCE_LOCK_FILE=${LOCK_FILE}
EOF
chmod 0600 "$CONFIG_FILE"

[ -x "$RECEIVER" ] || chmod +x "$RECEIVER"

GOOD_TEMPLATE="${TEST_ROOT}/good-template.Caddyfile"
make_template 128MiB 134217728 "$GOOD_TEMPLATE"

# The receiver accepts only the reviewed public-health origin pin before it
# reads stdin or touches the maintenance lock/Caddy runtime.
BAD_HEALTH_CONFIG="${TEST_ROOT}/bad-health-autodeploy.env"
awk '
  /^SUB2API_PUBLIC_HEALTH_RESOLVE=/ {
    print "SUB2API_PUBLIC_HEALTH_RESOLVE=api.turtleligpt.com:443:127.0.0.2"
    next
  }
  { print }
' "$CONFIG_FILE" >"$BAD_HEALTH_CONFIG"
chmod 0600 "$BAD_HEALTH_CONFIG"
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/bad-health-config.log" "$BAD_HEALTH_CONFIG"; then
  fail 'receiver accepted an inexact public-health resolve pin'
fi
assert_contains "${TEST_ROOT}/bad-health-config.log" 'SUB2API_PUBLIC_HEALTH_RESOLVE must be exactly api.turtleligpt.com:443:127.0.0.1'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'health configuration failure host hash'
assert_not_contains "$DOCKER_LOG" 'inspect'

# A bad digest is rejected before the script opens the maintenance lock or
# inspects Caddy, so it cannot mutate the host or startup configuration.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
before_inode="$(file_inode "$HOST_CADDY")"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(printf '%064d' 0)" "${TEST_ROOT}/bad-digest.log"; then
  fail 'receiver accepted a mismatched digest'
fi
assert_contains "${TEST_ROOT}/bad-digest.log" 'Caddyfile digest does not match CONFIG_DIGEST'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'digest failure host hash'
assert_equal "$(file_inode "$HOST_CADDY")" "$before_inode" 'digest failure host inode'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'digest failure changed startup Caddyfile'
assert_not_contains "$DOCKER_LOG" 'caddy reload'

# A held global FD-8 lock is rejected before any Caddy mutation.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
touch "$LOCK_BUSY"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/busy-lock.log"; then
  fail 'receiver accepted a busy maintenance lock'
fi
assert_contains "${TEST_ROOT}/busy-lock.log" 'timed out waiting for the maintenance lock'
assert_contains "$FLOCK_LOG" '-w 120 -x 8'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'busy lock host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'busy lock changed startup Caddyfile'

# The active Admin API may not carry an unrelated configuration delta while
# still selecting the same upstream/body-limit fields.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
python3 - "$ACTIVE_JSON" <<'PY'
import json
import sys

path = sys.argv[1]
with open(path, "r", encoding="utf-8") as source:
    config = json.load(source)
config["apps"]["http"]["servers"]["srv0"]["unrelated"] = {"must_not": "converge"}
with open(path, "w", encoding="utf-8") as destination:
    json.dump(config, destination, separators=(",", ":"))
PY
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/divergent-active-json.log"; then
  fail 'receiver accepted a divergent full active Caddy JSON configuration'
fi
assert_contains "${TEST_ROOT}/divergent-active-json.log" 'configuration SHA-256 values diverge'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'divergent active JSON host hash'
[ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ] \
  || fail 'divergent active JSON created a transaction'

# Only the source identity approved for a particular view may be normalized
# out of a file_server hide list. Arbitrary, near-miss, cross-slot, and
# cross-view identities remain semantic configuration and keep the gate closed.
for unreviewed_hide in \
  /tmp/unreviewed.Caddyfile \
  /tmp/sub2api-release-sub2api-green.Caddyfile.bak \
  /tmp/sub2api-release-sub2api-green.Caddyfile \
  "/tmp/sub2api-caddy-config-release-${COMMIT}-123.Caddyfile" \
  /dev/stdin; do
  reset_fixture blue 100MB 100000000
  before_sha="$(file_sha "$HOST_CADDY")"
  python3 - "$ACTIVE_JSON" "$unreviewed_hide" <<'PY'
import json
import sys

path, unreviewed_hide = sys.argv[1:]
with open(path, "r", encoding="utf-8") as source:
    config = json.load(source)

def walk(value):
    if isinstance(value, dict):
        if value.get("handler") == "file_server":
            value["hide"] = [unreviewed_hide]
        for child in value.values():
            walk(child)
    elif isinstance(value, list):
        for child in value:
            walk(child)

walk(config)
with open(path, "w", encoding="utf-8") as destination:
    json.dump(config, destination, separators=(",", ":"))
PY
  if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/unreviewed-hide-path.log"; then
    fail "receiver normalized unreviewed file_server hide path: ${unreviewed_hide}"
  fi
  assert_contains "${TEST_ROOT}/unreviewed-hide-path.log" 'configuration SHA-256 values diverge'
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "unreviewed hide path host hash: ${unreviewed_hide}"
  [ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ] \
    || fail "unreviewed hide path created a transaction: ${unreviewed_hide}"
done

# Retained old connections can make the legacy third slot the active target.
reset_fixture legacy 100MB 100000000
before_inode="$(file_inode "$HOST_CADDY")"
if ! run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/legacy-success.log"; then
  tail -n 10 "${TEST_ROOT}/legacy-success.log" >&2 || true
  fail 'receiver did not complete the legacy-slot release'
fi
assert_equal "$(file_inode "$HOST_CADDY")" "$before_inode" 'legacy release host inode'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'legacy host/startup mismatch'
assert_contains "$HOST_CADDY" 'sub2api:8080'
assert_not_contains "$HOST_CADDY" 'sub2api-blue:8080'
assert_not_contains "$HOST_CADDY" 'sub2api-green:8080'
assert_contains "$ACTIVE_JSON" 'sub2api:8080'
assert_json_body_contract "$ACTIVE_JSON"
assert_contains "${TEST_ROOT}/legacy-success.log" 'active_slot=legacy'
"$FAKE_JSON" "$HOST_CADDY" /dev/stdin >"${TEST_ROOT}/legacy-host-after.json"
assert_equal "$(json_sha "${TEST_ROOT}/legacy-host-after.json" /dev/stdin)" "$(json_sha "$ACTIVE_JSON" active:legacy)" 'legacy host/active normalized JSON'
[ ! -e "$TRANSACTION_PATH" ] || fail 'legacy release retained a transaction'

# Legacy support must not accept a mixed active upstream set.
reset_fixture legacy 128MiB 134217728
perl -0pi -e 's/reverse_proxy sub2api:8080/reverse_proxy sub2api:8080 sub2api-blue:8080/' "$HOST_CADDY"
cp "$HOST_CADDY" "$STARTUP_CADDY"
"$FAKE_JSON" "$HOST_CADDY" /tmp/sub2api-release-sub2api.Caddyfile >"$ACTIVE_JSON"
before_sha="$(file_sha "$HOST_CADDY")"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/legacy-mixed.log"; then
  fail 'receiver accepted mixed legacy/blue upstreams'
fi
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'mixed legacy upstream rejection preserves host'
[ ! -e "$TRANSACTION_PATH" ] || fail 'mixed legacy upstream rejection created a transaction'

# The live API site may have an independent exact-path proxy ahead of the app
# handlers on both API hostnames. It must survive publication of the baseline
# template, including when it predates the preservation marker.
reset_fixture green 100MB 100000000
PRIVATE_PATH=/ops-synthetic-ws
PRIVATE_DIAL=ops-internal:9100
add_independent_proxy "$HOST_CADDY" "$PRIVATE_PATH" "$PRIVATE_DIAL"
cp "$HOST_CADDY" "$STARTUP_CADDY"
"$FAKE_JSON" "$HOST_CADDY" /tmp/sub2api-release-sub2api-green.Caddyfile >"$ACTIVE_JSON"
if ! run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/retained-route.log"; then
  tail -n 12 "${TEST_ROOT}/retained-route.log" >&2 || true
  fail 'receiver did not retain independent API proxy while publishing the template'
fi
assert_contains "$HOST_CADDY" "handle ${PRIVATE_PATH} {"
assert_contains "$HOST_CADDY" "reverse_proxy ${PRIVATE_DIAL}"
assert_contains "$ACTIVE_JSON" 'sub2api-green:8080'
assert_contains "$ACTIVE_JSON" "$PRIVATE_PATH"
assert_contains "$ACTIVE_JSON" "$PRIVATE_DIAL"
assert_not_contains "${TEST_ROOT}/retained-route.log" "$PRIVATE_PATH"
assert_not_contains "${TEST_ROOT}/retained-route.log" "$PRIVATE_DIAL"
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'independent route host/startup mismatch'
assert_contains "${TEST_ROOT}/retained-route.log" 'CADDY_CONFIG_RELEASED'

# A template cannot omit the private insertion point or change the route's
# host scope. These failures must happen before a transaction or reload.
reset_fixture blue 128MiB 134217728
add_independent_proxy "$HOST_CADDY" "$PRIVATE_PATH" "$PRIVATE_DIAL"
cp "$HOST_CADDY" "$STARTUP_CADDY"
"$FAKE_JSON" "$HOST_CADDY" /tmp/sub2api-release-sub2api-blue.Caddyfile >"$ACTIVE_JSON"
before_sha="$(file_sha "$HOST_CADDY")"
cp "$ACTIVE_JSON" "${TEST_ROOT}/before-private.json"
for variant in missing-anchor changed-host; do
  invalid_template="${TEST_ROOT}/${variant}.Caddyfile"
  case "$variant" in
    missing-anchor)
      sed '/# sub2api: preserve host-managed exact-path proxies/d' "$GOOD_TEMPLATE" >"$invalid_template"
      error='retain host-managed proxy routes from the verified Caddy backup'
      ;;
    changed-host)
      sed 's/api-proxy\.turtleligpt\.com/other.example.test/' "$GOOD_TEMPLATE" >"$invalid_template"
      error='candidate Caddyfile changes host-managed proxy routes'
      ;;
  esac
  failure_log="${TEST_ROOT}/${variant}.log"
  if run_receiver "$invalid_template" "sha256:$(file_sha "$invalid_template")" "$failure_log"; then
    fail "receiver accepted template with ${variant}"
  fi
  assert_contains "$failure_log" "$error"
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "${variant} host hash"
  cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail "${variant} changed startup Caddyfile"
  cmp -s "$ACTIVE_JSON" "${TEST_ROOT}/before-private.json" || fail "${variant} changed active Caddy state"
  [ ! -e "$TRANSACTION_PATH" ] || fail "${variant} published a transaction"
  assert_not_contains "$DOCKER_LOG" 'caddy reload'
done

# A non-app upstream sharing a handler with the app is not independent, and
# wildcard paths cannot be treated as a bounded exact-path exception.
for variant in mixed-app-pool wildcard-path; do
  reset_fixture blue 128MiB 134217728
  case "$variant" in
    mixed-app-pool) perl -0pi -e 's/reverse_proxy sub2api-blue:8080/reverse_proxy sub2api-blue:8080 ops-internal:9100/' "$HOST_CADDY" ;;
    wildcard-path) add_independent_proxy "$HOST_CADDY" "${PRIVATE_PATH}*" "$PRIVATE_DIAL" ;;
  esac
  cp "$HOST_CADDY" "$STARTUP_CADDY"
  "$FAKE_JSON" "$HOST_CADDY" /tmp/sub2api-release-sub2api-blue.Caddyfile >"$ACTIVE_JSON"
  before_sha="$(file_sha "$HOST_CADDY")"
  failure_log="${TEST_ROOT}/${variant}.log"
  if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "$failure_log"; then
    fail "receiver accepted ${variant} as an independent route"
  fi
  assert_contains "$failure_log" 'host Caddyfile does not uniquely select blue, green or legacy'
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "${variant} host hash"
  [ ! -e "$TRANSACTION_PATH" ] || fail "${variant} published a transaction"
  assert_not_contains "$DOCKER_LOG" 'caddy reload'
done

reset_fixture blue 128MiB 134217728
injected_template="${TEST_ROOT}/new-private-route.Caddyfile"
cp "$GOOD_TEMPLATE" "$injected_template"
add_independent_proxy "$injected_template" "$PRIVATE_PATH" "$PRIVATE_DIAL"
if run_receiver "$injected_template" "sha256:$(file_sha "$injected_template")" "${TEST_ROOT}/new-private-route.log"; then
  fail 'receiver accepted a new private route from the uploaded template'
fi
assert_contains "${TEST_ROOT}/new-private-route.log" 'candidate Caddyfile changes host-managed proxy routes'
[ ! -e "$TRANSACTION_PATH" ] || fail 'template-injected route published a transaction'
assert_not_contains "$DOCKER_LOG" 'caddy reload'

# The active green slot must be projected into the blue-only template, and a
# successful release must preserve the host bind inode while all views converge.
reset_fixture green 100MB 100000000
before_inode="$(file_inode "$HOST_CADDY")"
if ! run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/green-success.log"; then
  sed -n '1,260p' "${TEST_ROOT}/green-success.log" >&2 || true
  fail 'receiver did not complete the green-slot release'
fi
assert_equal "$(file_inode "$HOST_CADDY")" "$before_inode" 'successful release host inode'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'successful release did not converge host/startup files'
assert_contains "$HOST_CADDY" 'sub2api-green:8080'
assert_not_contains "$HOST_CADDY" 'sub2api-blue:8080'
assert_contains "$HOST_CADDY" 'max_size 128MiB'
assert_contains "$HOST_CADDY" '> 134217728`'
assert_not_contains "$HOST_CADDY" '100MB'
assert_not_contains "$HOST_CADDY" '100000000'
assert_contains "$ACTIVE_JSON" 'sub2api-green:8080'
assert_contains "$ACTIVE_JSON" '134217728'
assert_source_body_contract "$HOST_CADDY"
assert_source_body_contract "$STARTUP_CADDY"
assert_json_body_contract "$ACTIVE_JSON"
"$FAKE_JSON" "$HOST_CADDY" /dev/stdin >"${TEST_ROOT}/host-after.json"
"$FAKE_JSON" "$STARTUP_CADDY" /etc/caddy/Caddyfile >"${TEST_ROOT}/startup-after.json"
assert_equal "$(json_sha "${TEST_ROOT}/host-after.json" /dev/stdin)" "$(json_sha "${TEST_ROOT}/startup-after.json" /etc/caddy/Caddyfile)" 'successful release host/startup normalized JSON'
assert_equal "$(json_sha "${TEST_ROOT}/host-after.json" /dev/stdin)" "$(json_sha "$ACTIVE_JSON" active:green)" 'successful release host/active normalized JSON'
[ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ] \
  || fail 'successful release retained its transaction'
assert_contains "${TEST_ROOT}/green-success.log" 'CADDY_CONFIG_RELEASED'
backup_path="$(sed -n 's/.* backup=\([^ ]*\).*/\1/p' "${TEST_ROOT}/green-success.log")"
record_path="$(sed -n 's/.* record=\([^ ]*\).*/\1/p' "${TEST_ROOT}/green-success.log")"
[ -f "$backup_path" ] || fail 'successful release did not retain its rollback backup'
[ -f "$record_path" ] || fail 'successful release did not retain its completion record'
assert_contains "$record_path" "COMMIT=${COMMIT}"
assert_contains "$record_path" "FINAL_SHA=$(file_sha "$HOST_CADDY")"
assert_contains "$NSENTER_LOG" 'remount,rw,bind'
assert_contains "$NSENTER_LOG" 'remount,ro,bind'
assert_contains "$CURL_LOG" '--fail'
assert_contains "$CURL_LOG" '--silent'
assert_contains "$CURL_LOG" '--show-error'
assert_contains "$CURL_LOG" '--noproxy'
assert_contains "$CURL_LOG" '*'
assert_contains "$CURL_LOG" '--connect-timeout'
assert_contains "$CURL_LOG" '3'
assert_contains "$CURL_LOG" '--max-time'
assert_contains "$CURL_LOG" '4'
assert_contains "$CURL_LOG" '--resolve'
assert_contains "$CURL_LOG" 'api.turtleligpt.com:443:127.0.0.1'
assert_contains "$CURL_LOG" 'https://api.turtleligpt.com/health'

# First ACME issuance is asynchronous: transient TLS failure must not cancel it.
reset_fixture blue 128MiB 134217728
printf '2\n' >"$PUBLIC_HEALTH_FAILURES"
if ! run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/delayed-health.log"; then
  cat "${TEST_ROOT}/delayed-health.log" >&2
  fail 'receiver rolled back before asynchronous TLS became ready'
fi
assert_equal "$(wc -l <"$SLEEP_LOG" | tr -d ' ')" 2 'delayed TLS wait count'
assert_not_contains "$DOCKER_LOG" 'caddy reload --force --config /tmp/sub2api-caddy-config-rollback-'
[ ! -e "$TRANSACTION_PATH" ] || fail 'delayed TLS success retained a transaction'

# Exhaustion still rolls back; the next probe verifies the restored old site.
reset_fixture blue 128MiB 134217728
before_sha="$(file_sha "$HOST_CADDY")"
printf '20\n' >"$PUBLIC_HEALTH_FAILURES"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/exhausted-health.log"; then
  fail 'receiver accepted exhausted HTTPS health checks'
fi
assert_contains "${TEST_ROOT}/exhausted-health.log" 'previous Caddy configuration was restored'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'exhausted health rollback hash'
assert_equal "$(wc -l <"$SLEEP_LOG" | tr -d ' ')" 19 'bounded TLS wait count'
[ -f "$TRANSACTION_PATH" ] || fail 'exhausted health did not retain the fence'

# Candidate validation failure occurs before the transaction/write boundary.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
cp "$ACTIVE_JSON" "${TEST_ROOT}/validate-before-active.json"
touch "$FAIL_VALIDATE"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/validate-failure.log"; then
  fail 'receiver accepted a Caddy validation failure'
fi
assert_contains "${TEST_ROOT}/validate-failure.log" 'Caddy candidate validation failed before any live mutation'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'validation failure host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'validation failure changed startup Caddyfile'
cmp -s "$ACTIVE_JSON" "${TEST_ROOT}/validate-before-active.json" || fail 'validation failure changed active Caddy state'
[ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ] \
  || fail 'validation failure published a transaction before mutation'

# A reload failure after both in-place writes is rolled back with a forced
# reload; the retained transaction and backup make an interruption auditable.
reset_fixture blue 100MB 100000000
add_independent_proxy "$HOST_CADDY" "$PRIVATE_PATH" "$PRIVATE_DIAL"
cp "$HOST_CADDY" "$STARTUP_CADDY"
"$FAKE_JSON" "$HOST_CADDY" /tmp/sub2api-release-sub2api-blue.Caddyfile >"$ACTIVE_JSON"
before_sha="$(file_sha "$HOST_CADDY")"
cp "$ACTIVE_JSON" "${TEST_ROOT}/reload-before-active.json"
touch "$FAIL_RELOAD"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/reload-failure.log"; then
  fail 'receiver accepted a Caddy reload failure'
fi
assert_contains "${TEST_ROOT}/reload-failure.log" 'previous Caddy configuration was restored'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'reload rollback host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'reload rollback did not restore startup Caddyfile'
assert_equal "$(json_sha "$ACTIVE_JSON" active:blue)" "$(json_sha "${TEST_ROOT}/reload-before-active.json" active:blue)" \
  'reload rollback active Caddy state'
[ -f "$TRANSACTION_PATH" ] || fail 'reload rollback did not retain its transaction'
rollback_backup="$(sed -n 's/^BACKUP_PATH=//p' "$TRANSACTION_PATH")"
[ -f "$rollback_backup" ] || fail 'reload rollback transaction does not retain a backup'
assert_contains "$DOCKER_LOG" 'caddy reload --force --config /etc/caddy/Caddyfile --adapter caddyfile'
assert_contains "$DOCKER_LOG" 'caddy reload --force --config /tmp/sub2api-caddy-config-rollback-'

# Recovery acknowledges only an exact, already-restored transaction. It never
# writes Caddy or reloads, and the archived fence remains alongside its backup.
cp "$TRANSACTION_PATH" "${TEST_ROOT}/retained-transaction.env"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/normal-pending.log"; then
  fail 'normal release ignored a retained Caddy transaction'
fi
assert_contains "${TEST_ROOT}/normal-pending.log" 'unfinished Caddy or release transaction exists'
different_template="${TEST_ROOT}/different-template.Caddyfile"
cp "$GOOD_TEMPLATE" "$different_template"
printf '\n# different source digest\n' >>"$different_template"
if run_receiver "$different_template" "sha256:$(file_sha "$different_template")" "${TEST_ROOT}/acknowledge-wrong-digest.log" "$CONFIG_FILE" --acknowledge-rollback; then
  fail 'receiver acknowledged a different source digest'
fi
cmp -s "$TRANSACTION_PATH" "${TEST_ROOT}/retained-transaction.env" \
  || fail 'wrong digest changed the retained transaction'
chmod 0644 "$TRANSACTION_PATH"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/acknowledge-unsafe-mode.log" "$CONFIG_FILE" --acknowledge-rollback; then
  fail 'receiver acknowledged unsafe transaction permissions'
fi
chmod 0600 "$TRANSACTION_PATH"
touch "${APP_DIR}/.sub2api-blue-green-caddy-transaction.env"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/acknowledge-other-fence.log" "$CONFIG_FILE" --acknowledge-rollback; then
  fail 'receiver acknowledged rollback while another release was fenced'
fi
rm "${APP_DIR}/.sub2api-blue-green-caddy-transaction.env"
: >"$DOCKER_LOG"
if ! run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/acknowledge.log" "$CONFIG_FILE" --acknowledge-rollback; then
  cat "${TEST_ROOT}/acknowledge.log" >&2
  fail 'receiver could not acknowledge a verified rollback'
fi
[ ! -e "$TRANSACTION_PATH" ] || fail 'acknowledged rollback retained its live fence'
cmp -s "${TEST_ROOT}/retained-transaction.env" "${rollback_backup}.rolled-back.env" \
  || fail 'rollback acknowledgement did not preserve its complete transaction'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'acknowledgement host hash'
assert_not_contains "$DOCKER_LOG" 'caddy reload'
assert_not_contains "$DOCKER_LOG" 'cp '

# A modified backup or a live Caddy delta must retain the recovery fence.
mv "${rollback_backup}.rolled-back.env" "$TRANSACTION_PATH"
cp "$rollback_backup" "${TEST_ROOT}/backup-original"
printf '\n# unexpected edit\n' >>"$rollback_backup"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/acknowledge-bad-backup.log" "$CONFIG_FILE" --acknowledge-rollback; then
  fail 'receiver acknowledged a modified rollback backup'
fi
[ -f "$TRANSACTION_PATH" ] || fail 'bad backup cleared the recovery fence'
cp "${TEST_ROOT}/backup-original" "$rollback_backup"
printf '\n# unexpected live edit\n' >>"$HOST_CADDY"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/acknowledge-bad-live.log" "$CONFIG_FILE" --acknowledge-rollback; then
  fail 'receiver acknowledged a live configuration delta'
fi
[ -f "$TRANSACTION_PATH" ] || fail 'bad live configuration cleared the recovery fence'

# If completion persistence succeeds but the transaction cannot be cleared,
# cleanup rolls back and must remove the record that would otherwise claim a
# successful release.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
cp "$ACTIVE_JSON" "${TEST_ROOT}/transaction-clear-before-active.json"
touch "$FAIL_TRANSACTION_CLEAR"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/transaction-clear-failure.log"; then
  fail 'receiver accepted a transaction-clear failure'
fi
assert_contains "${TEST_ROOT}/transaction-clear-failure.log" 'could not clear the completed Caddy configuration transaction'
assert_contains "${TEST_ROOT}/transaction-clear-failure.log" 'previous Caddy configuration was restored'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'transaction-clear rollback host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'transaction-clear rollback did not restore startup Caddyfile'
assert_equal "$(json_sha "$ACTIVE_JSON" active:blue)" "$(json_sha "${TEST_ROOT}/transaction-clear-before-active.json" active:blue)" \
  'transaction-clear rollback active Caddy state'
[ -f "$TRANSACTION_PATH" ] || fail 'transaction-clear rollback did not retain its transaction'
if find "$BACKUP_DIR" -maxdepth 1 -name '*.release.env' -print -quit | grep -q .; then
  fail 'transaction-clear rollback retained a completion record after reverting Caddy'
fi

# Neither the method, path, units nor the general fallback can be widened.
reset_fixture blue 128MiB 134217728
before_sha="$(file_sha "$HOST_CADDY")"
for variant in non-put wide-path wrong-units wrong-threshold default-size missing-exception access-log; do
  invalid_template="${TEST_ROOT}/${variant}.Caddyfile"
  cp "$GOOD_TEMPLATE" "$invalid_template"
  case "$variant" in
    non-put) perl -0pi -e 's/method PUT/method PUT POST/' "$invalid_template" ;;
    wide-path) perl -0pi -e 's@digital-human/upload/\*@digital-human/*@' "$invalid_template" ;;
    wrong-units) perl -0pi -e 's/max_size 300MB/max_size 300MiB/' "$invalid_template" ;;
    wrong-threshold) perl -0pi -e 's/> 300000000/> 300000001/' "$invalid_template" ;;
    default-size) perl -0pi -e 's/(handle \{\s+request_body \{\s+max_size )128MiB/${1}300MB/' "$invalid_template" ;;
    missing-exception) cp "$HOST_CADDY" "$invalid_template" ;;
    access-log) perl -0pi -e 's/encode zstd gzip/encode zstd gzip\n  log/' "$invalid_template" ;;
  esac
  if run_receiver "$invalid_template" "sha256:$(file_sha "$invalid_template")" "${TEST_ROOT}/${variant}.log"; then
    fail "receiver accepted ${variant}"
  fi
  assert_contains "${TEST_ROOT}/${variant}.log" 'candidate template does not have the required blue-only 128 MiB Caddy contract'
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "${variant} host hash"
  [ ! -e "$TRANSACTION_PATH" ] || fail "${variant} published a transaction"
  assert_not_contains "$DOCKER_LOG" 'caddy reload'
done

# Both stale decimal policies are rejected by the source contract before any
# transaction or in-place write is created.
for stale_policy in 16MB:16000000 100MB:100000000; do
  max_size="${stale_policy%%:*}"
  threshold="${stale_policy#*:}"
  stale_template="${TEST_ROOT}/stale-${max_size}.Caddyfile"
  make_template "$max_size" "$threshold" "$stale_template"
  reset_fixture green 100MB 100000000
  before_sha="$(file_sha "$HOST_CADDY")"
  if run_receiver "$stale_template" "sha256:$(file_sha "$stale_template")" "${TEST_ROOT}/stale-${max_size}.log"; then
    fail "receiver accepted stale ${max_size} candidate"
  fi
  assert_contains "${TEST_ROOT}/stale-${max_size}.log" 'candidate template does not have the required blue-only 128 MiB Caddy contract'
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "${max_size} rejection host hash"
  cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail "${max_size} rejection changed startup Caddyfile"
  [ ! -e "$TRANSACTION_PATH" ] && [ ! -L "$TRANSACTION_PATH" ] \
    || fail "${max_size} rejection left a transaction"
done

# The active application HTTP limits are checked under the same lock before
# the receiver captures a backup or alters the Caddy bind inode.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
touch "$BAD_ACTIVE_ENV"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/active-env.log"; then
  fail 'receiver accepted an active application with an invalid body limit'
fi
assert_contains "${TEST_ROOT}/active-env.log" 'does not expose the required 128 MiB HTTP/WS ingress limits'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'active environment gate host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'active environment gate changed startup Caddyfile'

# Client Responses WebSocket ingress is the third managed layer; a stale
# decimal 100 MB value must block Caddy activation even when both HTTP values
# already match.
reset_fixture blue 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
touch "$BAD_ACTIVE_WS_ENV"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/active-ws-env.log"; then
  fail 'receiver accepted an active application with a stale client WebSocket ingress limit'
fi
assert_contains "${TEST_ROOT}/active-ws-env.log" 'does not expose the required 128 MiB HTTP/WS ingress limits'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'active WebSocket environment gate host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'active WebSocket environment gate changed startup Caddyfile'

# The active slot must be the exact image commit supplied by the restricted
# receiver protocol, in addition to carrying all three ingress limits.
reset_fixture green 100MB 100000000
before_sha="$(file_sha "$HOST_CADDY")"
touch "$BAD_ACTIVE_REVISION"
if run_receiver "$GOOD_TEMPLATE" "sha256:$(file_sha "$GOOD_TEMPLATE")" "${TEST_ROOT}/active-revision.log"; then
  fail 'receiver accepted an active application with a mismatched OCI revision'
fi
assert_contains "${TEST_ROOT}/active-revision.log" 'matching OCI revision'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'active revision gate host hash'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'active revision gate changed startup Caddyfile'

# Run the receiver's real projection, validation, write, reload and restoration
# logic with a fake router boundary. The proxy rehearsal handles the real socket.
router_scripts="${TEST_ROOT}/router-scripts"
mkdir -p "$router_scripts" "$FAKE_ROUTER_STATE/background"
cp "$RECEIVER" "$DEPLOY_DIR/sub2api-maintenance-lock.sh" "$DEPLOY_DIR/sub2api-release-router.py" "$router_scripts/"
RECEIVER="${router_scripts}/sub2api-caddy-config-release.sh"
export FAKE_ROUTER_CONTROLLER="${router_scripts}/sub2api-release-router.py"
cat >"${router_scripts}/sub2api-origin-connection-probe.py" <<'PY'
import os, pathlib, signal, sys
state = pathlib.Path(os.environ["FAKE_ROUTER_STATE"])
active = pathlib.Path(os.environ["FAKE_ACTIVE_JSON"]).read_bytes()
if b"sub2api-release-proxy:8080" in active:
    kill = state / "crash"
    if kill.exists():
        kill.unlink()
        # receiver -> timeout -> this probe. Simulate loss of the receiver
        # before its EXIT trap has a chance to restore the live settings.
        status = pathlib.Path(f"/proc/{os.getppid()}/status").read_text().splitlines()
        pid = int(next(s.split()[1] for s in status if s.startswith("PPid:")))
        os.kill(pid, signal.SIGKILL)
        raise SystemExit(1)
    failure = state / "probe-failure"
    if failure.exists():
        print("origin_probe=" + failure.read_text().strip() + "_failed")
        raise SystemExit(1)
print("origin_probe=http_200,websocket_101")
PY
cat >"${router_scripts}/sub2api-release-router.sh" <<'EOF'
sub2api_router() {
  case "$1" in
    idle) [ ! -e "$FAKE_ROUTER_STATE/pending" ] ;;
    selected) [ ! -e "$FAKE_ROUTER_STATE/stopped" ] && cat "$FAKE_ROUTER_STATE/slot" ;;
    startup-selected) [ ! -e "$FAKE_ROUTER_STATE/pending" ] && cat "$FAKE_ROUTER_STATE/slot" ;;
    live) [ ! -e "$FAKE_ROUTER_STATE/stopped" ] && printf '100\n' ;;
    ready) [ "$2" = "$(cat "$FAKE_ROUTER_STATE/slot")" ] ;;
    view) python3 -I -B "$FAKE_ROUTER_CONTROLLER" view ;;
    *) return 1 ;;
  esac
}
sub2api_router_memory_gate() {
  [ ! -e "$FAKE_ROUTER_STATE/low-memory" ] && [ ! -e "$FAKE_ROUTER_STATE/low-memory-$2" ]
}
EOF
cat >>"$CONFIG_FILE" <<EOF
SUB2API_DUAL_NODE_RUNTIME_ENABLED=true
SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE=external
SUB2API_NODE_STATE_DIR=${FAKE_ROUTER_STATE}
EOF

reset_fixture green 128MiB 134217728
add_independent_proxy "$HOST_CADDY" "$PRIVATE_PATH" "$PRIVATE_DIAL"
cp "$HOST_CADDY" "$STARTUP_CADDY"
"$FAKE_JSON" "$HOST_CADDY" /etc/caddy/Caddyfile >"$ACTIVE_JSON"
before_sha="$(file_sha "$HOST_CADDY")"
snapshot="${TEST_ROOT}/router-snapshot.Caddyfile"
cp "$HOST_CADDY" "$snapshot"
printf 'sub2api-green\n' >"$FAKE_ROUTER_STATE/slot"
printf 'accepting\n' >"$FAKE_ROUTER_STATE/traffic-state"
printf 'active\n' >"$FAKE_ROUTER_STATE/background/sub2api-green"
printf 'active\n' >"$FAKE_ROUTER_STATE/background/sub2api-blue"
chmod 644 "$FAKE_ROUTER_STATE/traffic-state" "$FAKE_ROUTER_STATE/background/"*
touch "$FAKE_ROUTER_STATE/low-memory"
if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-low-memory.log" "$CONFIG_FILE" --attach-release-router; then
  fail 'attached the router without memory headroom'
fi
assert_contains "${TEST_ROOT}/attach-low-memory.log" 'memory gate refused release-router attachment'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'refused attach preserved host bytes'
assert_not_contains "$DOCKER_LOG" 'caddy reload'
rm "$FAKE_ROUTER_STATE/low-memory"
touch "$FAKE_ROUTER_STATE/low-memory-before-switch"
if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-low-memory-final.log" "$CONFIG_FILE" --attach-release-router; then
  fail 'attached the router when headroom was lost during preparation'
fi
assert_contains "${TEST_ROOT}/attach-low-memory-final.log" 'memory gate refused attachment before Caddy mutation'
assert_not_contains "$DOCKER_LOG" 'caddy reload'
rm "$FAKE_ROUTER_STATE/low-memory-before-switch"

touch "$FAIL_RELOAD"
if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-reload-failure.log" "$CONFIG_FILE" --attach-release-router; then
  fail 'attachment succeeded despite Caddy reload failure'
fi
assert_contains "${TEST_ROOT}/attach-reload-failure.log" 'previous Caddy configuration was restored'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'failed attach restored direct host bytes'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'failed attach did not restore the startup file'
run_receiver "$snapshot" "" "${TEST_ROOT}/attach-ack.log" "$CONFIG_FILE" --acknowledge-rollback \
  || { cat "${TEST_ROOT}/attach-ack.log"; fail 'could not acknowledge restored attachment'; }

for failure in http websocket; do
  printf '%s\n' "$failure" >"$FAKE_ROUTER_STATE/probe-failure"
  if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-${failure}-failure.log" "$CONFIG_FILE" --attach-release-router; then
    fail "attachment succeeded despite repeated ${failure} failures"
  fi
  assert_contains "${TEST_ROOT}/attach-${failure}-failure.log" "origin_probe=${failure}_failed"
  assert_contains "${TEST_ROOT}/attach-${failure}-failure.log" 'previous Caddy configuration was restored'
  assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" "${failure}: restored direct host bytes"
  cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail "${failure}: did not restore startup bytes"
  assert_not_contains "$ACTIVE_JSON" 'sub2api-release-proxy:8080'
  rm "$FAKE_ROUTER_STATE/probe-failure"
  run_receiver "$snapshot" "" "${TEST_ROOT}/attach-${failure}-ack.log" "$CONFIG_FILE" --acknowledge-rollback \
    || fail "${failure}: verified rollback not acknowledged"
done

touch "$FAKE_ROUTER_STATE/crash"
if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-crash.log" "$CONFIG_FILE" --attach-release-router; then
  fail 'SIGKILL scenario unexpectedly succeeded'
fi
assert_contains "$TRANSACTION_PATH" 'PHASE=reload-attempted'
assert_contains "$ACTIVE_JSON" 'sub2api-release-proxy:8080'
assert_not_contains "${TEST_ROOT}/attach-crash.log" 'previous Caddy configuration was restored'
if INVOCATION_ID=00000000000000000000000000000002 run_receiver \
    "$snapshot" "" "${TEST_ROOT}/attach-crash-mismatched.log" "$CONFIG_FILE" --recover-router-attachment; then
  fail 'stop-post accepted a different systemd runtime cycle'
fi
assert_contains "${TEST_ROOT}/attach-crash-mismatched.log" 'will not touch a different Caddy transaction'
touch "$FAKE_ROUTER_STATE/replaced-source"
if run_receiver "$snapshot" "" "${TEST_ROOT}/attach-crash-source.log" "$CONFIG_FILE" --recover-router-attachment; then
  fail 'stop-post accepted a different source container ID'
fi
rm "$FAKE_ROUTER_STATE/replaced-source"
assert_contains "$ACTIVE_JSON" 'sub2api-release-proxy:8080'
# Router still running but not ready; the interrupted path must not ask it
# where to send traffic. Emulate a partially written startup bind as well.
printf 'bad-router-direction\n' >"$FAKE_ROUTER_STATE/slot"
head -c 17 "$HOST_CADDY" >"$STARTUP_CADDY"
run_receiver "$snapshot" "" "${TEST_ROOT}/attach-stop-post.log" "$CONFIG_FILE" --recover-router-attachment \
  || { cat "${TEST_ROOT}/attach-stop-post.log"; fail 'stop-post did not restore an interrupted attachment'; }
assert_contains "${TEST_ROOT}/attach-stop-post.log" 'CADDY_ATTACHMENT_DIRECT_VERIFIED'
assert_equal "$(file_sha "$HOST_CADDY")" "$before_sha" 'stop-post restored direct host bytes'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'stop-post did not restore startup bytes'
assert_not_contains "$ACTIVE_JSON" 'sub2api-release-proxy:8080'
run_receiver "$snapshot" "" "${TEST_ROOT}/attach-crash-ack.log" "$CONFIG_FILE" --acknowledge-rollback \
  || { cat "${TEST_ROOT}/attach-crash-ack.log"; fail 'could not acknowledge stop-post rollback'; }
printf 'sub2api-green\n' >"$FAKE_ROUTER_STATE/slot"

run_receiver "$snapshot" "" "${TEST_ROOT}/attach.log" "$CONFIG_FILE" --attach-release-router \
  || { cat "${TEST_ROOT}/attach.log"; fail 'router attachment failed'; }
assert_contains "$HOST_CADDY" 'reverse_proxy sub2api-release-proxy:8080'
assert_contains "$HOST_CADDY" "reverse_proxy ${PRIVATE_DIAL}"
assert_not_contains "$ACTIVE_JSON" 'sub2api-green:8080'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'attach did not synchronize the startup file'

cp "$HOST_CADDY" "$snapshot"
touch "$FAKE_ROUTER_STATE/pending"
if run_receiver "$snapshot" "" "${TEST_ROOT}/detach-pending.log" "$CONFIG_FILE" --detach-release-router; then
  fail 'detached during a retained release'
fi
assert_contains "${TEST_ROOT}/detach-pending.log" 'release-router intent is pending'
rm "$FAKE_ROUTER_STATE/pending"
# Demonstrate detachment uses the current committed slot, not the attach source.
printf 'sub2api-blue\n' >"$FAKE_ROUTER_STATE/slot"
run_receiver "$snapshot" "" "${TEST_ROOT}/detach.log" "$CONFIG_FILE" --detach-release-router \
  || { cat "${TEST_ROOT}/detach.log"; fail 'router detachment failed'; }
assert_contains "$HOST_CADDY" 'reverse_proxy sub2api-blue:8080'
assert_contains "$HOST_CADDY" "reverse_proxy ${PRIVATE_DIAL}"
assert_not_contains "$ACTIVE_JSON" 'sub2api-release-proxy:8080'
cmp -s "$HOST_CADDY" "$STARTUP_CADDY" || fail 'detach did not synchronize the startup file'

# Exercise the real root metadata gate when the fixture runs in a local Linux container.
if [ "$(id -u)" -eq 0 ]; then
  cp "$HOST_CADDY" "$snapshot"
  run_receiver "$snapshot" "" "${TEST_ROOT}/attach-offline-setup.log" "$CONFIG_FILE" --attach-release-router \
    || { cat "${TEST_ROOT}/attach-offline-setup.log"; fail 'offline detach fixture could not attach'; }
  cp "$HOST_CADDY" "$snapshot"
  touch "$FAKE_ROUTER_STATE/stopped"
  printf 'accepting\n' >"$FAKE_ROUTER_STATE/traffic-state"
  printf 'standby\n' >"$FAKE_ROUTER_STATE/background/sub2api-blue"
  chmod 644 "$FAKE_ROUTER_STATE/traffic-state" "$FAKE_ROUTER_STATE/background/sub2api-blue"
  if run_receiver "$snapshot" "" "${TEST_ROOT}/offline-detach-fenced.log" "$CONFIG_FILE" --detach-release-router; then
    fail 'offline detach accepted a slot without background authority'
  fi
  assert_contains "${TEST_ROOT}/offline-detach-fenced.log" 'requires a verified healthy serving/background slot'
  printf 'active\n' >"$FAKE_ROUTER_STATE/background/sub2api-blue"
  run_receiver "$snapshot" "" "${TEST_ROOT}/offline-detach.log" "$CONFIG_FILE" --detach-release-router \
    || { cat "${TEST_ROOT}/offline-detach.log"; fail 'verified offline router detachment failed'; }
  assert_contains "$HOST_CADDY" 'reverse_proxy sub2api-blue:8080'
fi

printf 'caddy config release receiver tests passed\n'
