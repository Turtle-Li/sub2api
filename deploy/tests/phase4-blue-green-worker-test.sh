#!/usr/bin/env bash
# Worker-specific stateful fake Docker plus topology cases on existing fixtures.
set -Eeuo pipefail
DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(mktemp -d)"
ROOT="$(cd -- "$ROOT" && pwd -P)"
cleanup() {
  local rc=$?
  if [ "$rc" -ne 0 ]; then tail -60 "$ROOT/output" "$ROOT/events" >&2 || true; fi
  rm -rf -- "$ROOT"
  exit "$rc"
}
trap cleanup EXIT
mkdir "$ROOT/bin" "$ROOT/tmp"
export FIXTURE_ROOT="$ROOT"

cat >"$ROOT/bin/docker" <<'PY'
#!/usr/bin/env python3
import json, os, sys
from pathlib import Path

root = Path(os.environ["FIXTURE_ROOT"])
path = root / "state.json"
state = json.loads(path.read_text()) if path.exists() else {}
cmd, *args = sys.argv[1:]
fault = os.environ.get("DOCKER_FAULT", "")
worker, slot = "sub2api-worker", "sub2api-green"
old_id, new_id = "1" * 64, "2" * 64
old_image, new_image = "sha256:" + "a" * 64, "sha256:" + "b" * 64

def save():
    path.write_text(json.dumps(state))

def event(*values):
    with (root / "events").open("a") as out:
        print(*values, file=out)

def get(ref):
    for name, row in state.items():
        if ref in (name, row["id"]):
            return name, row
    sys.exit(1)

if cmd == "fixture":
    if args == ["reset"]:
        state = {slot: dict(id="0" * 64, running=True, env=[
            "SUB2API_PROCESS_MODE=gateway", "SUB2API_WORKER_HEALTH_ADDR=0.0.0.0:9",
            "SERVER_WORKER_HEALTH_ADDR=0.0.0.0:19999",
            "SUB2API_TRAFFIC_STATE_FILE=/run/sub2api-runtime/traffic-state",
            "SUB2API_BACKGROUND_STATE_FILE=/run/sub2api-runtime/background-state",
            "SUB2API_INTERNAL_HEALTH_TOKEN_FILE=/run/sub2api-runtime/health-token",
            "BATCH_IMAGE_DELIVERY_ENABLED=true", "BATCH_IMAGE_DELIVERY_COS_VAULT_AGENT_SOCKET=/run/cos/public.sock",
            "BATCH_IMAGE_DELIVERY_COS_ACCESS_KEY_VAULT_REF=vault://fixture", "BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true",
            "IMAGE_UPSCALE_ENABLED=true", "IMAGE_UPSCALE_ALIYUN_AGENT_SOCKET=/run/aliyun/public.sock",
            "IMAGE_UPSCALE_COLAB_AGENT_SOCKET=/run/colab/public.sock", "IMAGE_UPSCALE_VAULT_AGENT_SOCKET=/run/upscale/public.sock",
            "UNIFIED_PAYMENT_ENABLED=true", "UNIFIED_PAYMENT_VAULT_AGENT_SOCKET=/run/payment/public.sock",
            "SUB2API_FEISHU_ENABLED=true", "SUB2API_OPS_FEISHU_ALERTS_ENABLED=true", "SHOP_DAYPASS_ENABLED=true",
            "SUB2API_RELEASE_PROCESS_MODE=all", "FUTURE_VAULT_AGENT_SOCKET=/run/future/public.sock",
            "DATABASE_MAX_OPEN_CONNS=30", "DATABASE_MAX_IDLE_CONNS=10",
            "DATABASE_CONN_MAX_LIFETIME_MINUTES=60", "DATABASE_CONN_MAX_IDLE_TIME_MINUTES=15",
            "REDIS_POOL_SIZE=128", "REDIS_MIN_IDLE_CONNS=10",
            "DATABASE_HOST=from-slot", "APP_ENV=fixture"])}
    elif args == ["restart"]:
        state[worker]["restart"] = "on-failure:4"
    elif args == ["orphan"]:
        state[worker + "-rollback-123"] = state.pop(worker)
    else:
        sys.exit("unexpected fixture operation")
    save()
elif cmd == "ps":
    assert args == ["-a", "--format", "{{.Names}}"]
    print("\n".join(sorted(state)))
elif cmd == "image":
    assert args[:3] == ["inspect", "--format", "{{.Id}}"]
    print({"sub2api:fixed-one": old_image, "sub2api:fixed-two": new_image}[args[3]])
elif cmd in {"network", "volume"}:
    assert args == ["inspect", {"network": "sub2api_default", "volume": "sub2api_sub2api_data"}[cmd]]
elif cmd == "inspect":
    assert args[:3] == ["--type", "container", "--format"]
    fmt = args[3]
    name, row = get(args[4])
    running = str(row["running"]).lower()
    health = "healthy" if row["running"] else "starting"
    restart, _, retry = row.get("restart", "no").partition(":")
    if fmt.startswith("{{range .Mounts}}"):
        # Real `docker inspect --format '{{range ...}}{{println}}{{end}}'` emits
        # an extra trailing newline after the final println line.
        print("\n".join(row["mounts"]) + "\n")
    else:
        print({
            "{{.Id}}": row["id"], "{{.Name}}": "/" + name, "{{.Config.Image}}": row.get("image"),
            "{{.State.Running}}": running, "{{json .Config.Env}}": json.dumps(row["env"]),
            "{{.State.Running}} {{.HostConfig.RestartPolicy.Name}}": f"{running} {restart}",
            "{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}": f"{running} {health}",
            "{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}": health,
            "{{.HostConfig.RestartPolicy.Name}} {{.HostConfig.RestartPolicy.MaximumRetryCount}}": f"{restart} {retry or 0}",
            '{{index .Config.Labels "com.sub2api.worker-release"}}': row.get("label"),
            "{{.Image}} {{.HostConfig.NetworkMode}} {{.HostConfig.RestartPolicy.Name}} {{.Config.StopTimeout}}":
                f"{row.get('image')} {row.get('network')} {restart} {row.get('stop_timeout')}",
            "{{json .Config.Cmd}}": json.dumps(row.get("argv"), separators=(",", ":")),
            "{{json .Config.Entrypoint}}": '["/app/docker-entrypoint.sh"]',
            "{{json .HostConfig.PortBindings}} {{.HostConfig.PublishAllPorts}}": 'null false',
            "{{json .Config.Healthcheck}}": json.dumps(row.get("health")),
            '{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}':
                "other-network" if row.get("fault") == "network-drift" else row.get("network"),
        }[fmt])
elif cmd == "create":
    assert worker not in state
    flags, mounts = {}, []
    while args[0].startswith("--"):
        key, value = args[:2]
        del args[:2]
        if key == "--mount":
            d = dict(token.split("=", 1) for token in value.split(",") if "=" in token)
            mounts.append("|".join([d["type"], d["source"], d["target"], str("readonly" not in value).lower()]))
        else:
            flags[key] = value
    assert set(flags) == {"--name", "--network", "--env-file", "--label", "--stop-timeout", "--restart",
                          "--health-cmd", "--health-interval", "--health-timeout", "--health-start-period", "--health-retries"}
    assert flags["--name"] == worker and args[0] in {old_image, new_image}
    assert flags["--stop-timeout"] == "45"
    assert args[1:] == ["/app/sub2api", "--mode=worker"]
    event("create", args[0])
    if fault == "create":
        sys.exit(1)
    env_file = Path(flags["--env-file"])
    assert env_file.stat().st_mode & 0o777 == 0o600
    env = env_file.read_text().splitlines()
    assert env.count("SUB2API_PROCESS_MODE=worker") == 1
    assert not any(line.startswith("SUB2API_TRAFFIC_STATE_FILE=") for line in env)
    if fault == "image-traffic-env":
        env.append("SUB2API_TRAFFIC_STATE_FILE=/exposed")
    if fault == "image-vault-env":
        env.append("IMAGE_UPSCALE_VAULT_AGENT_SOCKET=/run/unmounted/public.sock")
    if fault == "duplicate-pool-env":
        env.append("DATABASE_MAX_OPEN_CONNS=8")
    if fault == "wrong-pool-env":
        env = ["REDIS_POOL_SIZE=128" if line.startswith("REDIS_POOL_SIZE=") else line for line in env]
    if fault == "vault-mount":
        mounts.append("volume|sub2api_feishu_vault|/run/sub2api-feishu-vault|false")
    if fault == "traffic-mount":
        mounts.append("bind|/fixture/traffic-state|/run/sub2api-runtime/traffic-state|false")
    def nanos(flag):
        return int(flags[flag][:-1]) * 1000000000
    state[worker] = dict(id=old_id if args[0] == old_image else new_id, image=args[0], running=False,
                         restart=flags["--restart"], env=env, mounts=mounts, argv=args[1:], fault=fault,
                         network=flags["--network"], stop_timeout=int(flags["--stop-timeout"]),
                         label=flags["--label"].split("=", 1)[1],
                         health=dict(Test=["CMD-SHELL", flags["--health-cmd"]],
                                     Interval=nanos("--health-interval"), Timeout=nanos("--health-timeout"),
                                     StartPeriod=nanos("--health-start-period"), Retries=int(flags["--health-retries"])))
    save()
    if fault == "create-response-lost":
        sys.exit(1)
    print(state[worker]["id"])
elif cmd in {"update", "stop", "rename", "start", "rm"}:
    name, row = get(args[-1] if cmd in {"update", "stop"} else args[0])
    assert name == worker or name.startswith(worker + "-rollback-")
    gen = "old" if row["id"] == old_id else "new"
    if cmd == "update":
        row["restart"] = args[0].split("=", 1)[1]
        event("update", gen, row["restart"])
    elif cmd == "stop":
        assert args[:2] == ["--time", "45"] and row["restart"] == "no"
        event("stop", gen)
        if fault == "cannot-stop-old" and gen == "old":
            sys.exit(1)
        row["running"] = False
    elif cmd == "rename":
        assert args[1] not in state and not row["running"]
        state[args[1]] = state.pop(name)
        event("rename", gen, "current" if args[1] == worker else "rollback")
    elif cmd == "start":
        assert name == worker and not any(other != name and value["running"] and "SUB2API_PROCESS_MODE=worker" in value["env"]
                                          for other, value in state.items()), "overlapping workers"
        event("start", gen)
        if row["fault"] == "start":
            sys.exit(1)
        row["running"] = True
    else:
        assert not row["running"]
        state.pop(name)
        event("rm", gen)
    save()
elif cmd == "exec":
    assert not any("/internal/unified-payment-readiness" in arg for arg in args)
    token = args[:2] == ["--user", "1000:1000"]
    if token:
        del args[:2]
    _, row = get(args.pop(0))
    assert row["running"]
    gen = "old" if row["id"] == old_id else "new"
    if args[-1].endswith("/internal/readyz"):
        assert args[:3] == ["wget", "-Y", "off"]
        event("readyz", gen)
        if "-S" in args:
            status = 503 if row["fault"] == "readyz" else 200
            print(f"  HTTP/1.1 {status} probe", file=sys.stderr)
        else:
            print('{"mode":"worker","status":"ready"}')
    else:
        assert args[-1].endswith("/internal/worker-status")
        if token:
            assert args[:2] == ["sh", "-c"] and "X-Sub2API-Health-Token: $token" in args[2]
            assert args[-2] == "/run/sub2api-runtime/health-token"
        event("status", gen, f"token={str(token).lower()}")
        print('{"mode":"worker","jobs":[]}')
else:
    sys.exit(f"unexpected docker command: {cmd}")
PY

cat >"$ROOT/bin/stat" <<'PY'
#!/usr/bin/env python3
import sys
from pathlib import Path
args = sys.argv[1:]
if args[0] == "-L":
    args.pop(0)
option, fmt, *rest = args
assert option == "-c"
path = Path(rest[-1]); meta = path.stat()
uid = "1000" if path.name == "token" else "0"
print(fmt.replace("%u", uid).replace("%g", uid).replace("%a", format(meta.st_mode & 0o7777, "o"))
      .replace("%h", str(meta.st_nlink)).replace("%d", str(meta.st_dev)).replace("%i", str(meta.st_ino)))
PY
cat >"$ROOT/bin/realpath" <<'PY'
#!/usr/bin/env python3
from pathlib import Path
import sys
print(Path(sys.argv[-1]).resolve(strict=True))
PY
printf '#!/bin/sh\nprintf "0\\n"\n' >"$ROOT/bin/id"
cat >"$ROOT/bin/flock" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$FIXTURE_ROOT/flock-args"
case "$*" in
  '-n 8'|'-w '[0-9]*' 8') ;;
  *) exit 1 ;;
esac
printf 'lock\n' >>"$FIXTURE_ROOT/events"
[ "${LOCK_BUSY:-0}" = 0 ]
SH
cat >"$ROOT/bin/node-state" <<'SH'
#!/usr/bin/env bash
[ "$*" = status ] || exit 1
printf 'traffic=accepting active_container=sub2api-green background=active\n'
SH
chmod 755 "$ROOT/bin/"*

fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }
has() { grep -Fq -- "$2" "$1" || fail "missing $2 in ${1##*/}"; }
lacks() { if grep -Fq -- "$2" "$1"; then fail "unexpected $2 in ${1##*/}"; fi; }
run_worker() {
  local -a extra_env=()
  if [ "${LOCK_WAIT_SET:-0}" = 1 ]; then
    extra_env+=("SUB2API_MAINTENANCE_LOCK_WAIT_SECONDS=${LOCK_WAIT-}")
  fi
  env -i "PATH=$ROOT/bin:$PATH" "TMPDIR=$ROOT/tmp" "FIXTURE_ROOT=$ROOT" \
    "SUB2API_APP_DIR=$ROOT" \
    DATABASE_MAX_OPEN_CONNS=24 DATABASE_MAX_IDLE_CONNS=6 REDIS_POOL_SIZE=128 REDIS_MIN_IDLE_CONNS=10 \
    SUB2API_WORKER_RELEASE_HEALTH_ATTEMPTS=1 \
    "SUB2API_WORKER_RELEASE_HOLD_LOCK=${HOLD_LOCK:-false}" "LOCK_BUSY=${LOCK_BUSY:-0}" \
    SUB2API_MAINTENANCE_LOCK_ALLOW_NON_ROOT_FOR_TESTS=1 "SUB2API_MAINTENANCE_LOCK_FILE=$ROOT/lock/maintenance.lock" \
    "SUB2API_NODE_STATE_SCRIPT=$ROOT/bin/node-state" "DOCKER_FAULT=${DOCKER_FAULT:-}" \
    "SUB2API_RUNTIME_GUARD_DEPENDENCY_MODE=${DEPENDENCY_MODE:-local}" \
    "SUB2API_EXTERNAL_RUNTIME_ENV_FILE=$ROOT/pg-redis.env" "SUB2API_EXTERNAL_CA_FILE=$ROOT/ca.pem" \
    "SUB2API_INTERNAL_HEALTH_TOKEN_FILE=${TOKEN_FILE:-}" "SUB2API_WORKER_BACKGROUND_STATE_FILE=${BACKGROUND_FILE:-}" \
    "SUB2API_TRAFFIC_STATE_FILE_HOST=$ROOT/traffic-state" \
    "SUB2API_WORKER_HEALTH_ADDR=${WORKER_ADDR:-127.0.0.1:18089}" "SUB2API_WORKER_CONTAINER=${WORKER_NAME:-sub2api-worker}" \
    ${extra_env[@]+"${extra_env[@]}"} ${pool_env[@]+"${pool_env[@]}"} \
    bash "$DIR/../sub2api-worker-release.sh" "$@" >"$ROOT/output" 2>&1
}
fixture() { "$ROOT/bin/docker" fixture "$@"; }
check_old() {
  python3 - "$ROOT/state.json" "${1:-unless-stopped}" <<'PY'
import json, sys
s = json.load(open(sys.argv[1]))
assert set(s) == {"sub2api-worker", "sub2api-green"}
w = s["sub2api-worker"]
assert w["id"] == "1" * 64 and w["running"] and w["restart"] == sys.argv[2]
assert w["env"] == [
    "DATABASE_HOST=from-slot", "APP_ENV=fixture",
    "DATABASE_MAX_OPEN_CONNS=8", "DATABASE_MAX_IDLE_CONNS=2",
    "DATABASE_CONN_MAX_LIFETIME_MINUTES=30", "DATABASE_CONN_MAX_IDLE_TIME_MINUTES=5",
    "REDIS_POOL_SIZE=16", "REDIS_MIN_IDLE_CONNS=2",
    "SUB2API_NO_SUPERVISOR=1", "SUB2API_PROCESS_MODE=worker", "SUB2API_WORKER_HEALTH_ADDR=127.0.0.1:18089",
], w["env"]
assert w["mounts"] == ["volume|sub2api_sub2api_data|/app/data|true"]
assert s["sub2api-green"]["running"]
PY
}

pool_env=()
fixture reset
run_worker --status
has "$ROOT/output" 'exists=false'
: >"$ROOT/flock-args"
if HOLD_LOCK=true LOCK_BUSY=1 run_worker --sync sub2api:fixed-one; then fail 'busy lock allowed create'; fi
has "$ROOT/output" 'maintenance or runtime recovery is already running'
has "$ROOT/flock-args" '-w 15 8'
lacks "$ROOT/events" 'create'
for bad_wait in '' '08' 'abc' '121' '18446744073709551616' '18446744073709551631'; do
  : >"$ROOT/events"
  if HOLD_LOCK=true LOCK_WAIT_SET=1 LOCK_WAIT="$bad_wait" run_worker --sync sub2api:fixed-one; then
    fail "worker accepted invalid SUB2API_MAINTENANCE_LOCK_WAIT_SECONDS=${bad_wait}"
  fi
  has "$ROOT/output" 'SUB2API_MAINTENANCE_LOCK_WAIT_SECONDS must be an integer between 0 and 120'
  lacks "$ROOT/events" 'create'
done
: >"$ROOT/flock-args"
if HOLD_LOCK=true LOCK_WAIT_SET=1 LOCK_WAIT=0 LOCK_BUSY=1 run_worker --sync sub2api:fixed-one; then fail 'zero-wait busy lock allowed create'; fi
has "$ROOT/flock-args" '-n 8'
: >"$ROOT/flock-args"
HOLD_LOCK=true LOCK_WAIT_SET=1 LOCK_WAIT=30 run_worker --status
has "$ROOT/flock-args" '-w 30 8'
: >"$ROOT/flock-args"
HOLD_LOCK=true run_worker --sync sub2api:fixed-one
has "$ROOT/flock-args" '-w 15 8'
check_old
has "$ROOT/output" 'source=sub2api-green ready=true'
run_worker --status
has "$ROOT/output" 'health=healthy'
has "$ROOT/output" '/internal/readyz:'
has "$ROOT/output" '/internal/worker-status:'
has "$ROOT/events" 'status old token=false'

: >"$ROOT/events"
for bad in DATABASE_MAX_OPEN_CONNS= DATABASE_MAX_OPEN_CONNS=0 DATABASE_MAX_OPEN_CONNS=33 DATABASE_MAX_OPEN_CONNS=08 \
  DATABASE_MAX_OPEN_CONNS=18446744073709551616 DATABASE_MAX_IDLE_CONNS=-1 DATABASE_MAX_IDLE_CONNS=9 \
  DATABASE_CONN_MAX_LIFETIME_MINUTES=1441 DATABASE_CONN_MAX_IDLE_TIME_MINUTES=31 \
  REDIS_POOL_SIZE=129 REDIS_MIN_IDLE_CONNS=17 REDIS_MIN_IDLE_CONNS=invalid; do
  pool_env=("SUB2API_WORKER_$bad")
  if run_worker --sync sub2api:fixed-two; then fail "accepted invalid Worker pool setting $bad"; fi
  has "$ROOT/output" "SUB2API_WORKER_${bad%%=*}"
done
pool_env=()
lacks "$ROOT/events" 'update'
lacks "$ROOT/events" 'create'
check_old

fixture restart
for fault in cannot-stop-old create create-response-lost start readyz image-traffic-env image-vault-env duplicate-pool-env wrong-pool-env vault-mount traffic-mount network-drift; do
  : >"$ROOT/events"
  if DOCKER_FAULT="$fault" run_worker --sync sub2api:fixed-two sub2api-green; then fail "accepted $fault"; fi
  check_old on-failure:4
  has "$ROOT/output" 'restored previous Worker'
  case "$fault" in
    cannot-stop-old) lacks "$ROOT/events" 'create ' ;;
    image-traffic-env|image-vault-env|duplicate-pool-env|wrong-pool-env|vault-mount|traffic-mount) lacks "$ROOT/events" 'start new' ;;
    readyz|network-drift) has "$ROOT/events" 'stop new' ;;
  esac
done

: >"$ROOT/events"
for addr in '0.0.0.0:18089' '127.0.0.1:65536' '127.0.0.1:0' 'localhost:18089;id'; do
  if WORKER_ADDR="$addr" run_worker --sync sub2api:fixed-two; then fail "accepted $addr"; fi
done
if run_worker --sync sub2api:latest; then fail 'accepted mutable :latest'; fi
if WORKER_NAME=sub2api-green run_worker --stop; then fail 'allowed Worker stop of a traffic slot'; fi
lacks "$ROOT/events" 'update'

cat >"$ROOT/pg-redis.env" <<'ENV'
DATABASE_HOST=pg.fixture
DATABASE_PORT=5432
DATABASE_USER=fixture
DATABASE_PASSWORD=pg-placeholder
DATABASE_DBNAME=fixture
DATABASE_SSLMODE=verify-full
REDIS_HOST=redis.fixture
REDIS_PORT=6379
REDIS_USERNAME=fixture
REDIS_PASSWORD=redis-placeholder
REDIS_DB=0
REDIS_ENABLE_TLS=true
ENV
printf 'fixture CA\n' >"$ROOT/ca.pem"
printf 'fixture-secret-not-logged\n' >"$ROOT/token"
printf 'active\n' >"$ROOT/worker-background"
printf 'accepting\n' >"$ROOT/traffic-state"
chmod 600 "$ROOT/pg-redis.env" "$ROOT/token"
chmod 644 "$ROOT/ca.pem" "$ROOT/worker-background" "$ROOT/traffic-state"
if BACKGROUND_FILE="$ROOT/traffic-state" run_worker --sync sub2api:fixed-two; then fail 'allowed binding Gateway traffic file'; fi
printf 'SUB2API_TRAFFIC_STATE_FILE=/bad\n' >>"$ROOT/pg-redis.env"
if DEPENDENCY_MODE=external run_worker --sync sub2api:fixed-two; then fail 'external env injected traffic state'; fi
has "$ROOT/output" 'unsupported key'
sed -i.bak '/^SUB2API_TRAFFIC_STATE_FILE=/d' "$ROOT/pg-redis.env"
check_old on-failure:4

: >"$ROOT/events"
pool_env=(SUB2API_WORKER_DATABASE_MAX_OPEN_CONNS=12 SUB2API_WORKER_DATABASE_MAX_IDLE_CONNS=0
  SUB2API_WORKER_DATABASE_CONN_MAX_LIFETIME_MINUTES=45 SUB2API_WORKER_DATABASE_CONN_MAX_IDLE_TIME_MINUTES=9
  SUB2API_WORKER_REDIS_POOL_SIZE=32 SUB2API_WORKER_REDIS_MIN_IDLE_CONNS=0)
DEPENDENCY_MODE=external TOKEN_FILE="$ROOT/token" BACKGROUND_FILE="$ROOT/worker-background" \
  WORKER_ADDR='[::1]:18089' run_worker --sync sub2api:fixed-two
pool_env=()
python3 - "$ROOT" <<'PY'
import json, sys
from pathlib import Path
root = Path(sys.argv[1])
s = json.loads((root / "state.json").read_text())
assert set(s) == {"sub2api-worker", "sub2api-green"}
w = s["sub2api-worker"]
assert w["id"] == "2" * 64 and w["running"] and w["restart"] == "unless-stopped"
assert "DATABASE_HOST=pg.fixture" in w["env"] and "DATABASE_HOST=from-slot" not in w["env"]
assert "DATABASE_SSLMODE=verify-full" in w["env"] and "REDIS_ENABLE_TLS=true" in w["env"]
for setting in ("DATABASE_MAX_OPEN_CONNS=12", "DATABASE_MAX_IDLE_CONNS=0",
                "DATABASE_CONN_MAX_LIFETIME_MINUTES=45", "DATABASE_CONN_MAX_IDLE_TIME_MINUTES=9",
                "REDIS_POOL_SIZE=32", "REDIS_MIN_IDLE_CONNS=0"):
    assert [v for v in w["env"] if v.startswith(setting.split("=")[0] + "=")] == [setting]
assert "SUB2API_WORKER_HEALTH_ADDR=[::1]:18089" in w["env"]
assert not any(v.startswith("UNIFIED_PAYMENT_") for v in w["env"])
assert w["health"]["Test"] == ["CMD-SHELL", "wget -Y off -q -T 5 -O /dev/null http://[::1]:18089/internal/readyz"]
assert set(w["mounts"]) == {
    "volume|sub2api_sub2api_data|/app/data|true",
    f"bind|{root}/ca.pem|/etc/sub2api-db-ca/ca.crt|false",
    f"bind|{root}/ca.pem|/etc/ssl/certs/sub2api-db-ca.pem|false",
    f"bind|{root}/token|/run/sub2api-runtime/health-token|false",
    f"bind|{root}/worker-background|/run/sub2api-runtime/background-state|false",
}
events = (root / "events").read_text().splitlines()
assert events == ["update old no", "stop old", "rename old rollback", f"create {w['image']}", "start new", "readyz new", "rm old"], events
PY
run_worker --status
has "$ROOT/events" 'status new token=true'
lacks "$ROOT/output" 'fixture-secret-not-logged'
run_worker --stop
has "$ROOT/output" 'running=false'
tail -2 "$ROOT/events" | diff - <(printf 'update new no\nstop new\n')
run_worker --status
has "$ROOT/output" 'exists=true running=false'

fixture orphan
if run_worker --stop; then fail 'orphaned rollback container was ignored during stop'; fi
has "$ROOT/output" 'requires manual reconciliation'
run_worker --status
has "$ROOT/output" 'retained_rollback=sub2api-worker-rollback-123'
printf 'Phase4 single-replica Worker lifecycle and rollback passed.\n'

for suite in blue-green-external-runtime-mock-test router-release-lifecycle-test \
  server-release-container-guard-test runtime-guard-test; do
  bash "$DIR/$suite.sh" --phase4-worker
done
