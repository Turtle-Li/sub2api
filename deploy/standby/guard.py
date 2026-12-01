#!/usr/bin/env python3
"""Gate a trusted, read-only receiver's binary before it can serve requests."""

import argparse
import hashlib
import os
import re
import subprocess
import sys
from pathlib import Path


def check(binary, revision, digest, config, ids):
    if not re.fullmatch(r"[0-9a-f]{40}", revision) or not re.fullmatch(r"[0-9a-f]{64}", digest):
        raise ValueError("invalid release identity")
    if not re.fullmatch(r"[1-9][0-9]*(,[1-9][0-9]*)*", ids):
        raise ValueError("empty or invalid deployment account allowance")
    nums = [int(x) for x in ids.split(",")]
    if len(set(nums)) != len(nums):
        raise ValueError("duplicate account in deployment policy")
    expected_ids = ",".join(str(x) for x in sorted(nums))
    binary, config = Path(binary).resolve(strict=True), Path(config).resolve(strict=True)
    if not binary.is_file() or not config.is_file():
        raise ValueError("not a regular binary or config")
    with binary.open("rb") as stream:
        hasher = hashlib.sha256()
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            hasher.update(chunk)
    if hasher.hexdigest() != digest:
        raise ValueError("artifact digest mismatch")
    env = {**os.environ, "CONFIG_FILE": str(config)}
    result = subprocess.run([binary, "-check-openai-standby"], env=env, stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=15, check=False)
    receipts = [x for x in result.stdout.splitlines() if x.startswith(b"openai-standby-")]
    expected = f"openai-standby-v1 {revision} {expected_ids}".encode("ascii")
    if result.returncode != 0 or receipts != [expected]:
        raise ValueError("binary did not confirm this exact release and restricted account set")
    return binary, env


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("check", "run"))
    for field in ("binary", "revision", "digest", "config", "ids"):
        parser.add_argument(field)
    args = parser.parse_args()
    try:
        binary, env = check(args.binary, args.revision, args.digest, args.config, args.ids)
        if args.action == "run":
            os.execve(binary, [str(binary), "-require-openai-standby"], env)
        print("Standby candidate accepted")
    except (ValueError, OSError, subprocess.TimeoutExpired) as err:
        print(f"Standby candidate rejected: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
