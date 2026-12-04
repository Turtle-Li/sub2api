#!/usr/bin/env bash
set -euo pipefail
umask 077

: "${EXT_BACKUP_DIR:?Set a private extension backup directory}"
: "${EXT_COMPOSE_FILE:?Set the deployed Silicon Valley Compose file}"
retention=${EXT_BACKUP_RETENTION_DAYS:-14}
[[ "$EXT_BACKUP_DIR" = /* && "$EXT_BACKUP_DIR" != / && "$EXT_COMPOSE_FILE" = /* && "$retention" =~ ^[1-9][0-9]{0,2}$ ]] || exit 2
install -d -m 0700 -- "$EXT_BACKUP_DIR"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
tmp=$(mktemp "$EXT_BACKUP_DIR/.sub2-ext-${stamp}.XXXXXX")
trap 'rm -f -- "$tmp"' EXIT
docker compose -f "$EXT_COMPOSE_FILE" exec -T sub2-ext-pg pg_dump -U sub2ext -d sub2ext --format=custom --compress=6 > "$tmp"
test -s "$tmp"
ln -- "$tmp" "$EXT_BACKUP_DIR/sub2-ext-${stamp}.dump"
find "$EXT_BACKUP_DIR" -maxdepth 1 -type f -name 'sub2-ext-????????T??????Z.dump' -mtime "+$retention" -delete
