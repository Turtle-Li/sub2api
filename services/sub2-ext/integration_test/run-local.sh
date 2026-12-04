#!/usr/bin/env bash
set -euo pipefail

root=$(cd -- "$(dirname -- "$0")/../../.." && pwd -P)
logs=${SUB2_EXT_LOCAL_LOG_DIR:-$root/output/phase1a/logs}
mkdir -p -- "$logs"
work=$(mktemp -d "$logs/fixture.XXXXXX")
project="sub2ext-${work##*.}"
project=$(printf '%s' "$project" | tr '[:upper:]' '[:lower:]')
core_pg="${project}-corepg"
ext_pg="${project}-extpg"
redis="${project}-redis"
cleanup() {
    docker rm -f "$core_pg" "$ext_pg" "$redis" >/dev/null 2>&1 || true
    rm -rf -- "$work"
}
trap cleanup EXIT

for name in "$core_pg" "$ext_pg"; do
    docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=phase1a_fixture_only \
        -e POSTGRES_USER=phase1a -e POSTGRES_DB=phase1a -p 127.0.0.1::5432 postgres:18-alpine >/dev/null
    until docker exec "$name" pg_isready -h 127.0.0.1 -U phase1a -d phase1a >/dev/null; do
        delta=$(( ${delta:-0} + 1 )); [ "$delta" -lt 40 ] || exit 1
        sleep 1
    done
    delta=0
done
docker run -d --rm --name "$redis" -p 127.0.0.1::6379 redis:8.4-alpine >/dev/null
pg_url() { printf 'postgres://phase1a:phase1a_fixture_only@%s/phase1a?sslmode=disable' "$(docker port "$1" 5432)"; }
export SUB2_EXT_TEST_PG_DSN=$(pg_url "$ext_pg")
export SUB2_EXT_E2E_CORE_PG_DSN=$(pg_url "$core_pg")
export SUB2_EXT_E2E_REDIS_ADDR=$(docker port "$redis" 6379)
export SUB2_EXT_E2E_CORE_BINARY=$work/core-echo.test SUB2_EXT_E2E_EXT_BINARY=$work/sub2-ext SUB2_EXT_E2E_LOG_DIR=$logs
export GIN_MODE=release
(
    cd "$root/backend"
    go test -race -c -o "$SUB2_EXT_E2E_CORE_BINARY" ./cmd/server && echo "Built Core race fixture"
) 2>&1 | tee "$logs/core-e2e-build.log"
(
    cd "$root/services/sub2-ext"
    go build -race -o "$SUB2_EXT_E2E_EXT_BINARY" ./cmd/sub2-ext && echo "Built sub2-ext race binary"
) 2>&1 | tee "$logs/ext-e2e-build.log"
(
    cd "$root/services/sub2-ext"
    go test -race -count=1 -v ./...
) 2>&1 | tee "$logs/ext-race.log"
