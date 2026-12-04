#!/usr/bin/env python3
"""Report potential merge collisions and the current fork's upstream drift."""

import argparse
from collections import Counter
import json
import subprocess
import sys


BUCKETS = (
    "gateway_hotpath", "shared_skeleton", "contract_tests", "frontend_i18n",
    "payment", "ent_generated", "ext_modules", "other",
)


def git(*args):
    return subprocess.check_output(["git", *args]).decode("utf-8", "surrogateescape")


def revision(ref):
    return git("rev-parse", "--verify", "--end-of-options", f"{ref}^{{commit}}").strip()


def bucket(path):
    name = path.rsplit("/", 1)[-1]
    if path.endswith(("_contract_test.go", "_contract_fork_test.go")) or "/contract_tests/" in path:
        return "contract_tests"
    if path.startswith("frontend/src/i18n/"):
        return "frontend_i18n"
    if path.startswith("backend/ent/") and not path.startswith("backend/ent/schema/") and name not in {
        "account_projection.go", "driver_access.go", "generate.go", "tx_context.go",
    } and path.endswith(".go") and not name.endswith("_test.go") or path == "backend/cmd/server/wire_gen.go":
        return "ent_generated"
    if path.startswith(("backend/internal/forkext/", "plugins/", "sub2-ext/")) or name.startswith("fork_"):
        return "ext_modules"
    if path.startswith(("backend/internal/payment/", "frontend/src/views/payment/")) or name.startswith("payment_"):
        return "payment"
    if (name.startswith(("gateway", "openai_gateway", "gemini_gateway", "antigravity_gateway"))
            or path.startswith("backend/internal/pkg/gateway/")):
        return "gateway_hotpath"
    if path.startswith(("backend/cmd/server/", "backend/internal/server/", "backend/internal/config/", "backend/ent/schema/")):
        return "shared_skeleton"
    return "other"


def buckets(paths):
    counts = Counter(map(bucket, paths))
    total = sum(counts.values())
    return {key: {"files": counts[key], "percent": round(100 * counts[key] / total, 2) if total else 0}
            for key in BUCKETS}


def changed(base, tip):
    return set(git("diff", "--no-renames", "--name-only", "-z", base, tip, "--").split("\0")[:-1])


def history(head, limit):
    entries = []
    for line in git("log", "--merges", "--first-parent", "-n", str(limit), "--format=%H %P", head).splitlines():
        commit, *parents = line.split()
        if len(parents) != 2:
            continue
        bases = git("merge-base", "--all", *parents).splitlines()
        collisions = set().union(*(changed(base, parents[0]) & changed(base, parents[1]) for base in bases))
        entries.append({"commit": commit, "parents": parents, "merge_bases": bases,
                        "collision_count": len(collisions), "collisions": sorted(collisions), "buckets": buckets(collisions)})
    return {"mode": "history", "head": head, "merges": entries}


def drift(upstream, head):
    statuses = git("diff", "--no-renames", "--name-status", "-z", upstream, head, "--").split("\0")[:-1]
    by_path = {path: status for status, path in zip(statuses[::2], statuses[1::2])}
    added_lines = deleted_lines = binary_files = 0
    for row in git("diff", "--no-renames", "--numstat", "-z", upstream, head, "--").split("\0")[:-1]:
        added, deleted, _ = row.split("\t", 2)
        if added == "-":
            binary_files += 1
        else:
            added_lines += int(added)
            deleted_lines += int(deleted)
    return {"mode": "drift", "upstream": upstream, "head": head, "added_files": sum(s == "A" for s in by_path.values()),
            "modified_upstream_files": sum(s not in ("A", "D") for s in by_path.values()),
            "deleted_upstream_files": sum(s == "D" for s in by_path.values()), "added_lines": added_lines,
            "deleted_lines": deleted_lines, "binary_files": binary_files, "buckets": buckets(by_path)}


def markdown(report):
    sections = [f"# Fork merge KPI: {report['mode']}"]
    reports = report.get("merges", [report])
    if not reports:
        sections.append("\nNo two-parent merges in the selected history.")
    for entry in reports:
        if "commit" in entry:
            sections.append(f"\n## {entry['commit'][:12]} — {entry['collision_count']} potential collision(s)")
        else:
            sections.append(f"\nUpstream `{entry['upstream'][:12]}` → head `{entry['head'][:12]}`\n")
            sections.extend(f"- {key.replace('_', ' ')}: {value}" for key, value in entry.items() if isinstance(value, int))
        sections.extend(["\n| Bucket | Files | Share |", "| --- | ---: | ---: |"])
        sections.extend(f"| {key} | {value['files']} | {value['percent']}% |" for key, value in entry["buckets"].items())
    return "\n".join(sections)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", nargs="?", choices=("history", "drift"), default="history")
    parser.add_argument("--upstream-ref", help="explicit upstream Git ref (required for drift)")
    parser.add_argument("--head", default="HEAD")
    parser.add_argument("-n", "--limit", type=int, default=20)
    parser.add_argument("--format", choices=("markdown", "json"), default="markdown")
    args = parser.parse_args()
    if args.mode == "drift" and not args.upstream_ref:
        parser.error("drift requires --upstream-ref (e.g. upstream/main, not necessarily origin/main)")
    if args.limit < 1:
        parser.error("--limit must be positive")
    try:
        head = revision(args.head)
        report = drift(revision(args.upstream_ref), head) if args.mode == "drift" else history(head, args.limit)
    except subprocess.CalledProcessError as exc:
        print(f"KPI Git inspection failed: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(report, indent=2) if args.format == "json" else markdown(report))
    return 0


if __name__ == "__main__":
    sys.exit(main())
