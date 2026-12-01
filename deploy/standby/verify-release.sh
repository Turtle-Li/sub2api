#!/usr/bin/env bash
# Offline check on the executable extracted from the exact deployed image.
set -Eeuo pipefail
[[ $# == 2 ]] || { echo 'usage: verify-release.sh BINARY REVISION' >&2; exit 2; }
bin=$1 rev=$2
here=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d); trap 'rm -rf -- "$scratch"' EXIT
digest=$(python3 - "$bin" <<'PY'
import hashlib, sys
with open(sys.argv[1], 'rb') as f:
    h = hashlib.sha256()
    for chunk in iter(lambda: f.read(1 << 20), b''): h.update(chunk)
print(h.hexdigest())
PY
)
printf 'run_mode: standard\ngateway:\n  openai_standby:\n    enabled: true\n    account_ids: [202, 101]\n' > "$scratch/restricted.yaml"
printf 'run_mode: standard\n' > "$scratch/unrestricted.yaml"
printf 'run_mode: standard\ngateway:\n  openai_standby:\n    enabled: true\n    account_ids: [202, 101]\n  scheduling:\n    db_fallback_enabled: false\n' > "$scratch/primary-cache-only.yaml"
guard() { python3 "$here/guard.py" check "$bin" "$rev" "$digest" "$1" "$2"; }
guard "$scratch/restricted.yaml" 101,202
if guard "$scratch/unrestricted.yaml" 101,202 || guard "$scratch/restricted.yaml" 101 || guard "$scratch/primary-cache-only.yaml" 101,202; then
  echo 'unsafe candidate: standby policy was not enforced' >&2; exit 1
fi
# In actual launch mode a missing/disabled policy must exit before a listener,
# setup wizard, scheduler or database is started. A timeout is NOT a pass.
python3 - "$bin" "$scratch/unrestricted.yaml" <<'PY'
import os, subprocess, sys
r = subprocess.run([os.path.abspath(sys.argv[1]), '-require-openai-standby'],
                   env={**os.environ, 'CONFIG_FILE':sys.argv[2]}, stdin=subprocess.DEVNULL,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10)
if r.returncode != 1: raise SystemExit('unrestricted launch was not rejected by policy')
PY
