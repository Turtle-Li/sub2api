#!/usr/bin/env python3
"""Linux host observation and a fail-closed gate for forward releases only."""

import argparse
import json
import math
import os
import re
import stat
import subprocess
import sys
import time
from dataclasses import dataclass
from pathlib import Path, PurePosixPath


MIB = 1024**2
MEMINFO_KEYS = ("MemTotal", "MemAvailable", "SwapTotal", "SwapFree")
SWAP_KEYS = ("pswpin", "pswpout")
CONTAINERS = (
    "sub2api", "sub2api-blue", "sub2api-green", "sub2api-caddy", "sub2api-candidate-caddy", "sub2api-release-proxy",
    "sub2api-daypass-vault", "sub2api-upscale-vault", "sub2api-feishu-vault", "sub2api-payment-vault",
)
MIN_FLOOR_MIB = 400
ADVANCE_FLOOR_MIB = 256
MAX_SOME_AVG10 = 5.0
MAX_FULL_AVG10 = 1.0
MAX_SWAP_OUT_PAGES_PER_SECOND = 128
MAX_SWAP_IN_PAGES_PER_SECOND = 512
MAX_SWAP_PAGES_PER_SECOND = MAX_SWAP_OUT_PAGES_PER_SECOND
POLICY_STAGES = ("before-start", "before-switch")
STAGES = ("before-start", "before-switch", "advance-switch")


@dataclass(frozen=True)
class Snapshot:
    mem_kib: dict
    swap_pages: dict
    psi: dict


def counters(path, keys, *, meminfo=False):
    result = {}
    for line in path.read_text(encoding="ascii").splitlines():
        fields = line.split()
        if not fields:
            continue
        key = fields[0].removesuffix(":") if meminfo else fields[0]
        if key not in keys:
            continue
        if key in result or len(fields) != (3 if meminfo else 2) or (meminfo and fields[2] != "kB"):
            raise ValueError(f"malformed {path.name} counter: {key}")
        result[key] = int(fields[1])
    if result.keys() != set(keys) or any(n < 0 for n in result.values()):
        raise ValueError(f"missing or invalid {path.name} counters")
    return result


def snapshot(proc):
    mem = counters(proc / "meminfo", MEMINFO_KEYS, meminfo=True)
    if not 0 <= mem["MemAvailable"] <= mem["MemTotal"] or not 0 <= mem["SwapFree"] <= mem["SwapTotal"]:
        raise ValueError("inconsistent memory counters")
    psi = {}
    for line in (proc / "pressure/memory").read_text(encoding="ascii").splitlines():
        match = re.fullmatch(r"(some|full) avg10=([0-9.]+) avg60=[0-9.]+ avg300=[0-9.]+ total=[0-9]+", line)
        if match is None or match[1] in psi:
            raise ValueError("malformed memory PSI")
        psi[match[1]] = float(match[2])
    if psi.keys() != {"some", "full"} or not all(0 <= n <= 100 for n in psi.values()):
        raise ValueError("missing or invalid memory PSI")
    return Snapshot(mem, counters(proc / "vmstat", SWAP_KEYS), psi)


def measure(proc=Path("/proc")):
    first = snapshot(proc)
    start = time.monotonic()
    time.sleep(1)
    last = snapshot(proc)
    interval = time.monotonic() - start
    delta = {key: last.swap_pages[key] - first.swap_pages[key] for key in SWAP_KEYS}
    if not 0.9 <= interval <= 4 or any(n < 0 for n in delta.values()):
        raise ValueError("invalid swap sample interval or counter reset")
    return {
        "mem_total_mib": last.mem_kib["MemTotal"] / 1024,
        "mem_available_mib": last.mem_kib["MemAvailable"] / 1024,
        "mem_available_min_mib": min(first.mem_kib["MemAvailable"], last.mem_kib["MemAvailable"]) / 1024,
        "swap_used_mib": (last.mem_kib["SwapTotal"] - last.mem_kib["SwapFree"]) / 1024,
        "swap_in_pages_per_second": delta["pswpin"] / interval,
        "swap_out_pages_per_second": delta["pswpout"] / interval,
        "psi_some_avg10_percent": max(first.psi["some"], last.psi["some"]),
        "psi_full_avg10_percent": max(first.psi["full"], last.psi["full"]),
    }


def pressure_reasons(host, minimum_mib):
    reasons = []
    if host["mem_available_min_mib"] < minimum_mib:
        reasons.append("insufficient_mem_available")
    if host["psi_some_avg10_percent"] >= MAX_SOME_AVG10 or host["psi_full_avg10_percent"] >= MAX_FULL_AVG10:
        reasons.append("memory_psi")
    if (
        host["swap_out_pages_per_second"] >= MAX_SWAP_OUT_PAGES_PER_SECOND
        or host["swap_in_pages_per_second"] >= MAX_SWAP_IN_PAGES_PER_SECOND
    ):
        reasons.append("active_swap")
    return reasons


def load_policy(path):
    # The content is JSON data, never sourced as shell code. Reject FIFOs and
    # symlinks even if modified after the shell's presence check.
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as handle:
        info = os.fstat(handle.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_gid != 0 or stat.S_IMODE(info.st_mode) != 0o640:
            raise ValueError("memory release policy must be a root:root regular file with mode 0640")
        content = handle.read(4097)
        if len(content) > 4096:
            raise ValueError("memory release policy is too large")
        policy = json.loads(content.decode("utf-8"), object_pairs_hook=unique_keys)
    return validate_policy(policy)


def unique_keys(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("duplicate memory policy key")
    return result


def validate_policy(policy):
    if not isinstance(policy, dict) or policy.keys() != set(POLICY_STAGES):
        raise ValueError("memory release policy requires before-start and before-switch")
    if not all(type(n) is int for n in policy.values()) or not MIN_FLOOR_MIB <= policy["before-switch"] < policy["before-start"]:
        raise ValueError("memory release policy requires integer MiB floors, 400 <= before-switch < before-start")
    return policy


def stage_floor(policy, stage):
    if stage == "advance-switch":
        return min(policy["before-switch"], ADVANCE_FLOOR_MIB)
    return policy[stage]


def container_memory(proc=Path("/proc"), cgroup=Path("/sys/fs/cgroup")):
    inspected = subprocess.run(
        ["/usr/bin/docker", "--host=unix:///var/run/docker.sock", "container", "inspect", "--format",
         "{{.Name}} {{.Id}} {{.State.Pid}}", *CONTAINERS],
        stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=2, check=False,
    )
    samples = {}
    for row in inspected.stdout.splitlines():
        match = re.fullmatch(r"/([a-z0-9-]+) ([0-9a-f]{64}) ([0-9]+)", row)
        if not match or match[1] not in CONTAINERS or int(match[3]) == 0:
            continue
        name, identity, pid = match.groups()
        try:
            paths = [line[3:] for line in (proc / pid / "cgroup").read_text(encoding="ascii").splitlines() if line.startswith("0::")]
            if len(paths) != 1:
                raise ValueError("container is not in a cgroup v2 scope")
            scope = PurePosixPath(paths[0])
            if not scope.is_absolute() or ".." in scope.parts or scope.name not in (identity, f"docker-{identity}.scope"):
                raise ValueError("container cgroup identity changed")
            directory = cgroup.joinpath(*scope.parts[1:])
            sample = {"current_mib": round(int((directory / "memory.current").read_text()) / MIB, 2)}
            sample.update({f"{key}_mib": round(n / MIB, 2) for key, n in counters(directory / "memory.stat", ("anon", "file")).items()})
            sample.update(counters(directory / "memory.events", ("oom", "oom_kill")))
            swap = directory / "memory.swap.current"
            if swap.exists():
                sample["swap_mib"] = round(int(swap.read_text()) / MIB, 2)
            samples[name] = sample
        except (OSError, ValueError):
            # A slot can disappear during a legitimate deploy/drain. Never
            # silently turn a missing measurement into zero memory usage.
            samples[name] = {"status": "unavailable"}
    return samples


def emit(event, host, reasons, **fields):
    payload = {key: round(value, 2) for key, value in host.items() if math.isfinite(value)}
    # systemd captures the priority prefix; the collector sends no network alerts.
    prefix = "<4>" if event == "memory_sample" and reasons else ""
    print(prefix + json.dumps({"event": event, "host": payload, "reasons": reasons, **fields}, sort_keys=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest="mode", required=True)
    modes.add_parser("sample")
    check = modes.add_parser("check")
    check.add_argument("stage", choices=STAGES)
    check.add_argument("policy", type=Path)
    args = parser.parse_args()
    try:
        floor = stage_floor(load_policy(args.policy), args.stage) if args.mode == "check" else MIN_FLOOR_MIB
        host = measure()
        if floor > host["mem_total_mib"]:
            raise ValueError("memory floor exceeds physical RAM")
        reasons = pressure_reasons(host, floor)
        if args.mode == "check":
            emit("release_memory_gate", host, reasons, stage=args.stage, minimum_available_mib=floor, allowed=not reasons)
            return int(bool(reasons))
        try:
            containers = container_memory()
        except (OSError, ValueError, subprocess.TimeoutExpired):
            containers = {}
        emit("memory_sample", host, reasons, containers=containers, containers_status="observed" if containers else "unavailable")
        return 0
    except (OSError, ValueError) as error:
        print(f"memory pressure evidence unavailable: {error}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())
