#!/usr/bin/env bash

# Shared external dependency contract for Gateway and Worker releases.
# Callers supply die, new_temp_file and validate_canonical_file_path.
CONTAINER_PG_CA_PATH="/etc/sub2api-db-ca/ca.crt"
# Both release callers mount this container trust-store path.
# shellcheck disable=SC2034
CONTAINER_REDIS_CA_PATH="/etc/ssl/certs/sub2api-db-ca.pem"
EXTERNAL_ENV_KEYS=(
  DATABASE_HOST DATABASE_PORT DATABASE_USER DATABASE_PASSWORD DATABASE_DBNAME DATABASE_SSLMODE
  REDIS_HOST REDIS_PORT REDIS_USERNAME REDIS_PASSWORD REDIS_DB REDIS_ENABLE_TLS
)

load_external_runtime_env() {
  local line key value

  validate_canonical_file_path SUB2API_EXTERNAL_RUNTIME_ENV_FILE "$EXTERNAL_RUNTIME_ENV_FILE"
  [ -f "$EXTERNAL_RUNTIME_ENV_FILE" ] && [ ! -L "$EXTERNAL_RUNTIME_ENV_FILE" ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must be a regular non-symlink file"
  [ "$(stat -c '%u' "$EXTERNAL_RUNTIME_ENV_FILE")" = "0" ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must be owned by root"
  [ "$(stat -c '%a' "$EXTERNAL_RUNTIME_ENV_FILE")" = "600" ] \
    || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE must have mode 0600"

  new_temp_file
  EXTERNAL_VALUES_FILE="$TEMP_FILE"
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      ''|\#*) continue ;;
      *$'\r'*) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains a carriage return" ;;
      *=*) ;;
      *) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE has an invalid entry" ;;
    esac
    key="${line%%=*}"
    value="${line#*=}"
    case "$key" in
      DATABASE_HOST|DATABASE_PORT|DATABASE_USER|DATABASE_PASSWORD|DATABASE_DBNAME|DATABASE_SSLMODE|REDIS_HOST|REDIS_PORT|REDIS_USERNAME|REDIS_PASSWORD|REDIS_DB|REDIS_ENABLE_TLS) ;;
      PGSSLROOTCERT) die "PGSSLROOTCERT is managed from SUB2API_EXTERNAL_CA_FILE" ;;
      *) die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains an unsupported key" ;;
    esac
    if grep -q "^$key=" "$EXTERNAL_VALUES_FILE"; then
      die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains a duplicate key"
    fi
    [ -n "$value" ] \
      || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE contains an empty required setting"
    printf '%s=%s\n' "$key" "$value" >>"$EXTERNAL_VALUES_FILE"
  done <"$EXTERNAL_RUNTIME_ENV_FILE"

  for key in "${EXTERNAL_ENV_KEYS[@]}"; do
    [ -n "$(external_value "$key")" ] \
      || die "SUB2API_EXTERNAL_RUNTIME_ENV_FILE is missing a required setting"
  done
  [ "$(external_value DATABASE_SSLMODE)" = verify-full ] \
    || die "DATABASE_SSLMODE must be verify-full in external dependency mode"
  [ "$(external_value REDIS_ENABLE_TLS)" = true ] \
    || die "REDIS_ENABLE_TLS must be true in external dependency mode"
  case "$(external_value DATABASE_PORT)" in
    ''|*[!0-9]*) die "DATABASE_PORT must be numeric" ;;
  esac
  case "$(external_value REDIS_PORT)" in
    ''|*[!0-9]*) die "REDIS_PORT must be numeric" ;;
  esac
  case "$(external_value REDIS_DB)" in
    ''|*[!0-9]*) die "REDIS_DB must be numeric" ;;
  esac
}

external_value() {
  local key="$1"
  sed -n "/^$key=/ { s/^$key=//; p; q; }" "$EXTERNAL_VALUES_FILE"
}

validate_external_ca_file() {
  local mode group_permissions other_permissions

  validate_canonical_file_path SUB2API_EXTERNAL_CA_FILE "$EXTERNAL_CA_FILE"
  [ -f "$EXTERNAL_CA_FILE" ] && [ ! -L "$EXTERNAL_CA_FILE" ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be a regular non-symlink file"
  [ "$(stat -c '%u' "$EXTERNAL_CA_FILE")" = "0" ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be owned by root"
  mode="$(stat -c '%a' "$EXTERNAL_CA_FILE")"
  case "$mode" in
    ''|*[!0-9]*) die "could not read SUB2API_EXTERNAL_CA_FILE mode" ;;
  esac
  other_permissions=$((10#$mode % 10))
  group_permissions=$((10#$mode / 10 % 10))
  [ $((group_permissions & 2)) -eq 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must not be group-writable"
  [ $((other_permissions & 2)) -eq 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must not be other-writable"
  [ $((other_permissions & 4)) -ne 0 ] \
    || die "SUB2API_EXTERNAL_CA_FILE must be readable by container UID 1000"
}

write_external_overrides() {
  local output_file="$1"
  local key value
  for key in "${EXTERNAL_ENV_KEYS[@]}"; do
    value="$(external_value "$key")"
    printf '%s=%s\n' "$key" "$value" >>"$output_file"
  done
  printf '%s=%s\n' PGSSLROOTCERT "$CONTAINER_PG_CA_PATH" >>"$output_file"
}
