#!/bin/sh
set -eu
umask 077
: "${SQLITE_PATH:?missing source path}" "${EXPECTED_SITE_INSTANCE_ID:?missing verified site anchor}"
: "${LITESTREAM_BUCKET:?missing bucket}" "${LITESTREAM_PREFIX:?missing prefix}"
config=${LITESTREAM_CONFIG:-/etc/model-dispatch-center/litestream.yml}
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
trap 'exit 1' INT HUP TERM
restored=$tmp/dispatch.db
litestream restore -config "$config" -o "$restored" "$SQLITE_PATH"
test -s "$restored"
test "$(sqlite3 -readonly -bail "$restored" 'PRAGMA integrity_check;')" = ok
test -z "$(sqlite3 -readonly -bail "$restored" 'PRAGMA foreign_key_check;')"
site=$(sqlite3 -readonly -bail "$restored" "SELECT value FROM meta WHERE key='site_instance_id';")
test "$site" = "$EXPECTED_SITE_INSTANCE_ID"
sqlite3 -readonly -bail "$restored" 'SELECT count(*) FROM proposals; SELECT count(*) FROM approval_actions;' >/dev/null
printf '%s\n' 'Restored copy: integrity, foreign keys, site identity and approval tables verified.'
