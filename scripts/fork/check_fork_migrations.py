#!/usr/bin/env python3
"""Check SQL migrations against an upstream ref or the frozen offline CI manifests."""

import argparse
from datetime import datetime
from hashlib import sha256
from pathlib import Path
import re
import subprocess
import sys

try:
    from scripts.fork.merge_conflict_kpi import git, revision
except ModuleNotFoundError:
    from merge_conflict_kpi import git, revision


MIGRATIONS = "backend/migrations/"
MANIFESTS = Path(__file__).resolve().parent
FORK_NAME = re.compile(r"fork_([0-9]{12})_[a-z0-9_]+(?:_notx)?\.sql")
MAX_HISTORICAL_FORK_MIGRATIONS = 81


def blobs(ref):
    result = {}
    for entry in git("ls-tree", "-rz", ref, "--", MIGRATIONS).split("\0")[:-1]:
        metadata, path = entry.split("\t", 1)
        _, kind, oid = metadata.split()
        name = path.removeprefix(MIGRATIONS)
        if kind == "blob" and "/" not in name and name.endswith(".sql"):
            result[name] = oid
    return result


def worktree_files(root):
    mig_dir = Path(root) / MIGRATIONS
    return {p.name: p for p in sorted(mig_dir.glob("*.sql")) if p.is_file()}


def digest_oid(oid):
    return sha256(subprocess.check_output(["git", "cat-file", "blob", oid])).hexdigest()


def digest_file(path):
    return sha256(Path(path).read_bytes()).hexdigest()


def load_lines(path):
    return [line.strip() for line in path.read_text().splitlines() if line.strip()]


def validate_fork_name(name, timestamps, errors):
    match = FORK_NAME.fullmatch(name)
    if not match:
        errors.append(f"fork-only migration must use fork_YYYYMMDDHHMM_<description>.sql: {name}")
        return
    stamp = match[1]
    try:
        datetime(int(stamp[:4]), int(stamp[4:6]), int(stamp[6:8]), int(stamp[8:10]), int(stamp[10:12]))
    except ValueError:
        errors.append(f"invalid fork migration timestamp: {name}")
    if stamp in timestamps:
        errors.append(f"duplicate fork migration timestamp: {name}")
    timestamps.add(stamp)


def validate(upstream, head, historical, diverged, upstream_manifest=None):
    errors = []
    if len(historical) > MAX_HISTORICAL_FORK_MIGRATIONS:
        errors.append(
            f"historical_fork_migrations.txt may only shrink, never grow "
            f"(got {len(historical)}, max {MAX_HISTORICAL_FORK_MIGRATIONS})"
        )
    if upstream_manifest is not None and set(upstream) != upstream_manifest:
        missing = sorted(set(upstream) - upstream_manifest)
        extra = sorted(upstream_manifest - set(upstream))
        if missing:
            errors.append(f"upstream_migrations_manifest.txt missing upstream migration(s): {', '.join(missing[:5])}")
        if extra:
            errors.append(f"upstream_migrations_manifest.txt has stale entry/entries: {', '.join(extra[:5])}")
    timestamps = set()
    for name in sorted(set(upstream) - head.keys()):
        errors.append(f"upstream migration missing from HEAD: {name}")
    for name, oid in sorted(head.items()):
        if name in diverged and digest_oid(oid) != diverged[name]:
            errors.append(f"frozen SHA256 changed: {name}")
        if name in upstream:
            if oid != upstream[name] and name not in diverged:
                errors.append(f"unapproved upstream migration difference: {name}")
            continue
        if name in historical:
            continue
        validate_fork_name(name, timestamps, errors)
    return errors


def validate_ci(files, upstream_manifest, historical, diverged):
    errors = []
    if len(historical) > MAX_HISTORICAL_FORK_MIGRATIONS:
        errors.append(
            f"historical_fork_migrations.txt may only shrink, never grow "
            f"(got {len(historical)}, max {MAX_HISTORICAL_FORK_MIGRATIONS})"
        )
    timestamps = set()
    for name in sorted(upstream_manifest - files.keys()):
        errors.append(f"upstream migration missing from workspace: {name}")
    for name, path in sorted(files.items()):
        if name in diverged and digest_file(path) != diverged[name]:
            errors.append(f"frozen SHA256 changed: {name}")
        if name in upstream_manifest or name in historical:
            continue
        validate_fork_name(name, timestamps, errors)
    return errors


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--upstream-ref", help="explicit Git ref for authoritative upstream")
    mode.add_argument("--ci-check", action="store_true", help="validate workspace migrations offline against frozen manifests")
    args = parser.parse_args()
    try:
        historical = set(load_lines(MANIFESTS / "historical_fork_migrations.txt"))
        diverged = {name: checksum for checksum, name in
                    (line.split() for line in load_lines(MANIFESTS / "diverged_upstream_migrations.txt"))}
        upstream_manifest_path = MANIFESTS / "upstream_migrations_manifest.txt"
        upstream_manifest = set(load_lines(upstream_manifest_path)) if upstream_manifest_path.exists() else None
        if args.ci_check:
            if not upstream_manifest:
                raise ValueError("upstream_migrations_manifest.txt is missing or empty")
            repo_root = git("rev-parse", "--show-toplevel").strip()
            files = worktree_files(repo_root)
            errors = validate_ci(files, upstream_manifest, historical, diverged)
            summary = f"Fork migrations CI OK ({len(files)} files; {len(upstream_manifest)} upstream, {len(historical)} historical, {len(diverged)} frozen divergences)"
        else:
            upstream = blobs(revision(args.upstream_ref))
            if not upstream:
                raise ValueError("the upstream ref contains no SQL migrations")
            errors = validate(upstream, blobs(revision("HEAD")), historical, diverged)
            summary = f"Fork migrations OK (HEAD vs {args.upstream_ref}; {len(historical)} historical names, {len(diverged)} frozen upstream divergences)"
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        print(f"Migration guard could not inspect history: {exc}", file=sys.stderr)
        return 1
    if errors:
        print("\n".join(errors), file=sys.stderr)
        return 1
    print(summary)
    return 0


if __name__ == "__main__":
    sys.exit(main())
