#!/usr/bin/env python3
"""Fail closed unless the selected backend CI run passed for the dispatch SHA."""

import json
import re
import sys


def main() -> int:
    repository, sha = sys.argv[1:]
    if not re.fullmatch(r"[0-9a-f]{40}", sha):
        print("Backend CI gate: invalid SHA", file=sys.stderr)
        return 1
    try:
        payload = json.load(sys.stdin)
        runs = payload["workflow_runs"]
        if not isinstance(runs, list) or payload["total_count"] > len(runs):
            raise ValueError("partial workflow run response")
        matches = [run for run in runs if run["head_sha"] == sha and
                   run["head_branch"] == "main" and
                   run["event"] in {"push", "workflow_dispatch"} and
                   run["path"] == ".github/workflows/backend-ci.yml" and
                   run["head_repository"]["full_name"].lower() == repository.lower()]
        latest = max(matches, key=lambda run: run["id"], default=None)
        if latest and latest["status"] == "completed" and latest["conclusion"] == "success":
            print(f"Backend CI gate: verified run {latest['id']} for {sha}")
            return 0
    except (AttributeError, KeyError, TypeError, ValueError):
        print("Backend CI gate: invalid or partial workflow run response", file=sys.stderr)
        return 1
    print(f"Backend CI gate: no successful latest main run for {sha}", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
