#!/usr/bin/env bash

# Sourced by the Gateway and Worker release helpers. Pool sizes are independent
# of the external dependency profile (endpoints, credentials and TLS).
POOL_OVERRIDE_KEYS=(
  DATABASE_MAX_OPEN_CONNS DATABASE_MAX_IDLE_CONNS
  DATABASE_CONN_MAX_LIFETIME_MINUTES DATABASE_CONN_MAX_IDLE_TIME_MINUTES
  REDIS_POOL_SIZE REDIS_MIN_IDLE_CONNS
)

validate_pool_settings() {
  local role="$1" prefix="" open_limit=256 redis_limit=4096 key value lower upper
  if [ "$role" = worker ]; then
    prefix=SUB2API_WORKER_
    open_limit=32
    redis_limit=128
  fi
  for key in "${POOL_OVERRIDE_KEYS[@]}"; do
    value="${!key-}"
    if [ "$role" = gateway ] && [ -z "$value" ]; then continue; fi
    case "$key" in
      DATABASE_MAX_OPEN_CONNS) lower=1; upper="$open_limit" ;;
      DATABASE_MAX_IDLE_CONNS) lower=0; upper="$open_limit" ;;
      DATABASE_CONN_MAX_LIFETIME_MINUTES|DATABASE_CONN_MAX_IDLE_TIME_MINUTES) lower=1; upper=1440 ;;
      REDIS_POOL_SIZE) lower=1; upper="$redis_limit" ;;
      REDIS_MIN_IDLE_CONNS) lower=0; upper="$redis_limit" ;;
    esac
    # Bound the decimal string before doing arithmetic, including on Bash 3.
    [[ "$value" =~ ^(0|[1-9][0-9]{0,3})$ ]] && [ "$value" -ge "$lower" ] && [ "$value" -le "$upper" ] \
      || die "${prefix}$key must be an integer between $lower and $upper"
  done
  if [ -n "${DATABASE_MAX_IDLE_CONNS:-}" ] && [ -n "${DATABASE_MAX_OPEN_CONNS:-}" ]; then
    [ "$DATABASE_MAX_IDLE_CONNS" -le "$DATABASE_MAX_OPEN_CONNS" ] \
      || die "${prefix}DATABASE_MAX_IDLE_CONNS cannot exceed ${prefix}DATABASE_MAX_OPEN_CONNS"
  fi
  if [ -n "${DATABASE_CONN_MAX_IDLE_TIME_MINUTES:-}" ] && [ -n "${DATABASE_CONN_MAX_LIFETIME_MINUTES:-}" ]; then
    [ "$DATABASE_CONN_MAX_IDLE_TIME_MINUTES" -le "$DATABASE_CONN_MAX_LIFETIME_MINUTES" ] \
      || die "${prefix}DATABASE_CONN_MAX_IDLE_TIME_MINUTES cannot exceed ${prefix}DATABASE_CONN_MAX_LIFETIME_MINUTES"
  fi
  if [ -n "${REDIS_MIN_IDLE_CONNS:-}" ] && [ -n "${REDIS_POOL_SIZE:-}" ]; then
    [ "$REDIS_MIN_IDLE_CONNS" -le "$REDIS_POOL_SIZE" ] \
      || die "${prefix}REDIS_MIN_IDLE_CONNS cannot exceed ${prefix}REDIS_POOL_SIZE"
  fi
}
