#!/usr/bin/env python3
"""Summarize timestamped access logs. No request ID, body or query leaves the process."""

import argparse
import collections
import datetime as dt
import json
import math
import sys


ROUTES = {
    ("GET", "/api/v1/admin/accounts"): "accounts",
    ("POST", "/api/v1/admin/accounts/list-runtime"): "account_columns",
    ("GET", "/api/v1/admin/settings"): "admin_settings",
    ("PUT", "/api/v1/admin/settings"): "save_settings",
    ("GET", "/api/v1/admin/settings/general"): "general_settings",
    ("PATCH", "/api/v1/admin/settings/general"): "save_general",
    ("GET", "/api/v1/admin/settings/purchase-entries"): "verify_entries",
    ("PATCH", "/api/v1/admin/settings/purchase-entries"): "save_entries",
    ("GET", "/api/v1/settings/public"): "public_settings",
    ("GET", "/api/v1/auth/me"): "auth_me_control",
}


def summarize(lines, slow_ms=5000):
    """Accept `docker logs --timestamps` with console or JSON application logs."""
    seen = set()
    samples = collections.defaultdict(list)
    # Per UTC minute, distinguish completed requests from slow requests in flight.
    minutes = collections.defaultdict(
        lambda: {"completed": collections.Counter(), "slow": collections.Counter()}
    )
    for line in lines:
        if "http.access" not in line or "latency_ms" not in line:
            continue
        try:
            stamp, message = line.split(" ", 1)
            data = json.loads(message[message.index("{") :])
            key = ROUTES.get((data.get("method"), data.get("path")))
            if not key or data.get("component") != "http.access":
                continue
            # Accept Docker's UTC timestamps with or without fractional seconds.
            instant = dt.datetime.strptime(stamp[:19], "%Y-%m-%dT%H:%M:%S").replace(
                tzinfo=dt.timezone.utc
            )
            if not stamp.endswith("Z"):
                continue
            end = int(instant.timestamp()) * 1000 + int((stamp[20:-1] + "000")[:3])
            ms, status = int(data["latency_ms"]), int(data["status_code"])
            if ms < 0 or ms > 86400000:
                continue
        except (ValueError, KeyError, TypeError, IndexError):
            continue
        request_id = data.get("request_id")
        dedupe = (
            (key, request_id, ms, status) if request_id else (key, stamp, ms, status)
        )
        if dedupe in seen:
            continue
        seen.add(dedupe)
        samples[key].append((ms, status))
        minutes[end // 60000]["completed"][key] += 1
        if ms >= slow_ms:
            for minute in range((end - ms) // 60000, (end - 1) // 60000 + 1):
                minutes[minute]["slow"][key] += 1
    routes = {}
    for key, values in sorted(samples.items()):
        times = sorted(ms for ms, _ in values)
        routes[key] = {
            "n": len(times),
            "p95_ms": times[math.ceil(0.95 * len(times)) - 1],
            "at_least_10s": sum(ms >= 10000 for ms in times),
            "5xx": sum(s >= 500 for _, s in values),
        }
    return {
        "routes": routes,
        "slow_ms": slow_ms,
        "slow_windows_utc": {
            dt.datetime.fromtimestamp(m * 60, dt.timezone.utc).isoformat(
                timespec="minutes"
            ): d
            for m, d in sorted(minutes.items())
            if d["slow"]
        },
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--slow-ms", type=int, default=5000)
    args = parser.parse_args()
    if args.slow_ms < 1:
        parser.error("--slow-ms must be positive")
    print(json.dumps(summarize(sys.stdin, args.slow_ms), sort_keys=True))
