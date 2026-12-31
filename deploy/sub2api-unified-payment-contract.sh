#!/usr/bin/env bash

# Shared by the managed config writer and the release helpers. Check the raw
# representation before any JSON decoder can collapse duplicate IDs or escapes.
validate_unified_payment_webhook_keys() {
  local LC_ALL=C environment="$1" keys="$2" pair version seen='|' count
  local pattern='^"sub2\.webhook\.(sandbox|live)\.v([1-9][0-9]{0,2})":"[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]="$'
  [[ "$keys" == '{'*'}' ]] || return 1
  keys="${keys#\{}"
  keys="${keys%\}}"
  for ((count=0; count<5; count++)); do
    pair="${keys%%,*}"
    [[ "$pair" =~ $pattern ]] || return 1
    [ "${BASH_REMATCH[1]}" = "$environment" ] || return 1
    version="${BASH_REMATCH[2]}"
    [[ "$seen" != *"|$version|"* ]] || return 1
    seen="$seen$version|"
    [ "$pair" != "$keys" ] || return 0
    keys="${keys#*,}"
  done
  return 1
}

validate_unified_payment_readiness_settings() {
  case "${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-enforce}" in
    enforce|warn) ;;
    *) die "SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS must be enforce or warn" ;;
  esac
  require_positive_integer SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS \
    "${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS-20}"
  require_positive_integer SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS \
    "${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS-3}"
}

# Keep the body separate from client diagnostics and require a single HTTP
# status (including on wget redirects). Only fixed codes leave this parser.
probe_unified_payment_readiness() {
  python3 -I -B - "$1" "http://127.0.0.1:$2/internal/unified-payment-readiness" <<'PY'
import json
import re
import subprocess
import sys

client = r'''
if command -v curl >/dev/null 2>&1; then
  exec curl -q --noproxy "*" --max-time 7 -sS -w '%{stderr}HTTP %{http_code}\n' "$1"
fi
export WGETRC=/dev/null
if command -v wget >/dev/null 2>&1; then
  exec wget -Y off -S -T 7 -O - "$1"
fi
exec busybox wget -Y off -S -T 7 -O - "$1"
'''

def fail(state, reason):
    print(f"state={state} reason={reason}")
    sys.exit(1)

def unique_object(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError
    return result

def invalid_constant(_):
    raise ValueError

try:
    response = subprocess.run(
        ["docker", "exec", sys.argv[1], "sh", "-c", client, "sh", sys.argv[2]],
        capture_output=True, timeout=10,
    )
except subprocess.TimeoutExpired:
    fail("probe_failed", "timeout")
except OSError:
    fail("probe_failed", "transport_error")

codes = re.findall(rb"(?m)^[ \t]*HTTP(?:/[0-9.]+)?[ \t]+([0-9]{3})(?:[ \t]|\r?$)", response.stderr)
if len(codes) == 1 and codes[0] != b"200":
    fail("probe_failed", "http_" + codes[0].decode("ascii"))
if response.returncode or codes != [b"200"]:
    fail("probe_failed", "transport_error")
try:
    body = json.loads(response.stdout.decode("utf-8"), object_pairs_hook=unique_object,
                      parse_constant=invalid_constant)
except (ValueError, RecursionError):
    fail("probe_failed", "invalid_json")
if not isinstance(body, dict) or type(body.get("enabled")) is not bool or type(body.get("ready")) is not bool:
    fail("probe_failed", "invalid_response")
state, reason = body.get("state"), body.get("reason", "")
if state not in ("disabled", "ready", "unavailable_vault", "unavailable_config", "binding_metadata_mismatch") \
        or not isinstance(reason, str):
    fail("probe_failed", "invalid_response")
if not body["enabled"] or not body["ready"] or state != "ready":
    if reason not in ("deployment_config_invalid", "public_config_invalid", "vault_agent_unavailable",
                      "vault_agent_not_loaded", "binding_unreadable", "binding_metadata_mismatch",
                      "public_config_update_rejected", "scope_mismatch"):
        reason = "disabled" if not body["enabled"] else "not_ready"
    fail(state, reason)
print("state=ready")
PY
}

check_unified_payment_readiness() {
  [ "${UNIFIED_PAYMENT_ENABLED:-false}" = true ] || return 0
  local mode="${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS-enforce}" result attempt=1
  local attempts="${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS-20}"
  local interval="${SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS-3}"
  # Recovery and emergency releases should not wait out a Vault outage.
  if [ "$mode" = warn ]; then
    log "WARNING: unified payment readiness mode=warn. Payment failures will not block this release." >&2
  fi
  while :; do
    if result="$(probe_unified_payment_readiness "$1" "$2" 2>/dev/null)"; then
      log "unified payment readiness passed $result"
      return 0
    fi
    result="${result:-state=probe_failed reason=transport_error}"
    if [ "$mode" = warn ]; then
      log "WARNING: unified payment readiness $result. Continuing in warn mode." >&2
      return 0
    fi
    [ "$attempt" -lt "$attempts" ] || die "unified payment readiness failed $result"
    log "unified payment readiness attempt=$attempt $result"
    sleep "$interval"
    attempt=$((attempt + 1))
  done
}
