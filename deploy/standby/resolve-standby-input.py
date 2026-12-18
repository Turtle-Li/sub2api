#!/usr/bin/env python3
"""Resolve, verify, and optionally stage the immutable standby-input artifact within the current run.

This avoids passing a numeric artifact ID through job outputs from the primary
deployment job, where GitHub Actions secret masking can silently drop a numeric
ID that happens to contain a short secret substring. When `--download-dir` is
provided, the raw artifact ZIP is downloaded by immutable artifact ID, verified
for exact byte length and SHA-256 digest against the authenticated REST
metadata, checked to contain solely `sub2api.gz`, and safely extracted.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile
from pathlib import Path
from typing import Any

PRIMARY_JOB_NAME = "Build verified image and optionally deploy"
REQUIRED_PRIMARY_STEPS = (
    "Upload image and start verified blue-green release",
    "Pass executable to the independent standby verification job",
)
MAX_ARTIFACT_BYTES = 268_435_456  # 256 MiB, aligned with receive-release.sh
EXPECTED_ZIP_MEMBER = "sub2api.gz"
SHA40_RE = re.compile(r"^[0-9a-f]{40}$")
DIGEST_RE = re.compile(r"^sha256:[0-9a-f]{64}$")
REPO_RE = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")


class ResolutionError(ValueError):
    """Raised when the run/job/artifact metadata or downloaded archive fails closed validation."""


def _require_int(value: Any, label: str, *, min_value: int = 1) -> int:
    if isinstance(value, bool) or not isinstance(value, int) or value < min_value:
        raise ResolutionError(f"invalid {label}: {value!r}")
    return value


def _step_succeeded(job: dict[str, Any], step_name: str) -> bool:
    steps = job.get("steps")
    if not isinstance(steps, list):
        return False
    matches = [s for s in steps if isinstance(s, dict) and s.get("name") == step_name]
    if len(matches) != 1:
        return False
    step = matches[0]
    return step.get("status") == "completed" and step.get("conclusion") == "success"


def resolve_primary_attempt(
    jobs_payload: dict[str, Any],
    *,
    run_id: int,
    sha: str,
    current_attempt: int,
) -> int:
    """Locate the latest primary build job attempt for this run and fail closed unless valid."""
    _require_int(current_attempt, "current_attempt")
    if not isinstance(jobs_payload, dict):
        raise ResolutionError("jobs payload must be a JSON object")
    jobs = jobs_payload.get("jobs")
    total_count = jobs_payload.get("total_count")
    if not isinstance(jobs, list) or isinstance(total_count, bool) or not isinstance(total_count, int):
        raise ResolutionError("invalid jobs payload structure")
    if total_count != len(jobs):
        raise ResolutionError(
            f"partial jobs response: total_count={total_count} != received={len(jobs)}"
        )

    primary_jobs: list[tuple[int, dict[str, Any]]] = []
    for job in jobs:
        if not isinstance(job, dict):
            continue
        if (
            job.get("name") == PRIMARY_JOB_NAME
            and job.get("run_id") == run_id
            and job.get("head_sha") == sha
        ):
            attempt = _require_int(job.get("run_attempt"), "primary job run_attempt")
            primary_jobs.append((attempt, job))

    if not primary_jobs:
        raise ResolutionError(
            f"no {PRIMARY_JOB_NAME!r} job found for run={run_id} sha={sha}"
        )

    latest_attempt = max(attempt for attempt, _ in primary_jobs)
    if latest_attempt > current_attempt:
        raise ResolutionError(
            f"latest primary job attempt={latest_attempt} exceeds current_attempt={current_attempt}"
        )

    latest_group = [job for attempt, job in primary_jobs if attempt == latest_attempt]
    if len(latest_group) != 1:
        raise ResolutionError(
            f"expected exactly 1 primary job at latest attempt={latest_attempt}, found {len(latest_group)}"
        )

    primary = latest_group[0]
    if primary.get("status") != "completed" or primary.get("conclusion") != "success":
        raise ResolutionError(
            f"latest primary job attempt={latest_attempt} did not succeed "
            f"(status={primary.get('status')!r}, conclusion={primary.get('conclusion')!r})"
        )

    for step_name in REQUIRED_PRIMARY_STEPS:
        if not _step_succeeded(primary, step_name):
            raise ResolutionError(
                f"latest primary job attempt={latest_attempt} missing successful step {step_name!r}"
            )

    return latest_attempt


def resolve_standby_artifact(
    artifacts_payload: dict[str, Any],
    *,
    run_id: int,
    sha: str,
    primary_attempt: int,
    expected_repo_id: int,
    branch: str = "main",
) -> dict[str, Any]:
    """Validate and return the unique immutable standby-input artifact for the resolved primary attempt."""
    _require_int(expected_repo_id, "expected_repo_id")
    if not isinstance(artifacts_payload, dict):
        raise ResolutionError("artifacts payload must be a JSON object")
    artifacts = artifacts_payload.get("artifacts")
    total_count = artifacts_payload.get("total_count")
    if not isinstance(artifacts, list) or isinstance(total_count, bool) or not isinstance(total_count, int):
        raise ResolutionError("invalid artifacts payload structure")
    if total_count != len(artifacts):
        raise ResolutionError(
            f"partial artifacts response: total_count={total_count} != received={len(artifacts)}"
        )

    expected_name = f"standby-input-{sha}-{primary_attempt}"
    matches = [
        art for art in artifacts if isinstance(art, dict) and art.get("name") == expected_name
    ]
    if len(matches) != 1:
        raise ResolutionError(
            f"expected exactly 1 artifact named {expected_name!r}, found {len(matches)}"
        )

    artifact = matches[0]
    if artifact.get("expired") is not False:
        raise ResolutionError(f"artifact {expected_name!r} is expired or missing expired=false")

    artifact_id = _require_int(artifact.get("id"), "artifact id")
    size_bytes = _require_int(artifact.get("size_in_bytes"), "artifact size_in_bytes")
    if size_bytes > MAX_ARTIFACT_BYTES:
        raise ResolutionError(
            f"artifact {expected_name!r} exceeds max size ({size_bytes} > {MAX_ARTIFACT_BYTES})"
        )

    digest = artifact.get("digest")
    if not isinstance(digest, str) or not DIGEST_RE.fullmatch(digest):
        raise ResolutionError(f"artifact {expected_name!r} has invalid digest: {digest!r}")

    wf_run = artifact.get("workflow_run")
    if not isinstance(wf_run, dict):
        raise ResolutionError(f"artifact {expected_name!r} missing workflow_run metadata")
    if wf_run.get("id") != run_id:
        raise ResolutionError(
            f"artifact workflow_run.id={wf_run.get('id')!r} does not match run_id={run_id}"
        )
    if wf_run.get("head_sha") != sha:
        raise ResolutionError(
            f"artifact head_sha={wf_run.get('head_sha')!r} does not match expected sha={sha}"
        )
    if wf_run.get("head_branch") != branch:
        raise ResolutionError(
            f"artifact head_branch={wf_run.get('head_branch')!r} does not match expected branch={branch!r}"
        )

    repo_id = _require_int(wf_run.get("repository_id"), "artifact workflow_run.repository_id")
    head_repo_id = _require_int(
        wf_run.get("head_repository_id"), "artifact workflow_run.head_repository_id"
    )
    if repo_id != expected_repo_id or head_repo_id != expected_repo_id:
        raise ResolutionError(
            f"artifact repository mismatch: repository_id={repo_id}, "
            f"head_repository_id={head_repo_id}, expected={expected_repo_id}"
        )

    return {
        "artifact_id": artifact_id,
        "artifact_name": expected_name,
        "artifact_digest": digest,
        "size_in_bytes": size_bytes,
        "primary_attempt": primary_attempt,
    }


def _sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        while chunk := fh.read(1 << 20):
            h.update(chunk)
    return h.hexdigest()


def verify_and_extract_zip(
    zip_path: Path,
    *,
    expected_size: int,
    expected_digest: str,
    dest_dir: Path,
) -> Path:
    """Verify exact ZIP byte size and SHA-256 digest, enforce single-member layout, and extract."""
    actual_size = zip_path.stat().st_size
    if actual_size != expected_size:
        raise ResolutionError(
            f"downloaded ZIP size mismatch: actual={actual_size} != expected={expected_size}"
        )

    actual_digest = f"sha256:{_sha256_file(zip_path)}"
    if actual_digest != expected_digest:
        raise ResolutionError(
            f"downloaded ZIP digest mismatch: actual={actual_digest} != expected={expected_digest}"
        )

    try:
        with zipfile.ZipFile(zip_path, "r") as zf:
            names = zf.namelist()
            if names != [EXPECTED_ZIP_MEMBER]:
                raise ResolutionError(
                    f"unexpected standby-input ZIP members: {names!r} (expected [{EXPECTED_ZIP_MEMBER!r}])"
                )
            info = zf.getinfo(EXPECTED_ZIP_MEMBER)
            if info.file_size <= 0 or info.file_size > MAX_ARTIFACT_BYTES:
                raise ResolutionError(
                    f"invalid {EXPECTED_ZIP_MEMBER} member size: {info.file_size}"
                )
            dest_dir.mkdir(parents=True, exist_ok=True)
            out_path = dest_dir / EXPECTED_ZIP_MEMBER
            with zf.open(info, "r") as src, out_path.open("wb") as dst:
                written = 0
                while chunk := src.read(1 << 20):
                    written += len(chunk)
                    if written > MAX_ARTIFACT_BYTES:
                        raise ResolutionError(f"extracted {EXPECTED_ZIP_MEMBER} exceeds max size")
                    dst.write(chunk)
            if written != info.file_size:
                raise ResolutionError(
                    f"extracted {EXPECTED_ZIP_MEMBER} length mismatch: {written} != {info.file_size}"
                )
            return out_path
    except zipfile.BadZipFile as exc:
        raise ResolutionError(f"invalid standby-input ZIP archive: {exc}") from exc


def _gh_api_json(endpoint: str) -> dict[str, Any]:
    env = os.environ.copy()
    env["GH_PROMPT_DISABLED"] = "1"
    proc = subprocess.run(
        ["gh", "api", "--method", "GET", endpoint],
        env=env,
        text=True,
        capture_output=True,
        check=False,
    )
    if proc.returncode != 0:
        raise ResolutionError(f"gh api GET {endpoint} failed: {proc.stderr.strip()}")
    try:
        data = json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        raise ResolutionError(f"gh api GET {endpoint} returned invalid JSON: {exc}") from exc
    if not isinstance(data, dict):
        raise ResolutionError(f"gh api GET {endpoint} returned non-object JSON")
    return data


def _gh_api_download_zip(endpoint: str, target_zip: Path) -> None:
    env = os.environ.copy()
    env["GH_PROMPT_DISABLED"] = "1"
    with target_zip.open("wb") as fh:
        proc = subprocess.run(
            ["gh", "api", "--method", "GET", endpoint],
            env=env,
            stdout=fh,
            stderr=subprocess.PIPE,
            check=False,
        )
    if proc.returncode != 0:
        err = proc.stderr.decode("utf-8", errors="replace").strip()
        raise ResolutionError(f"gh api GET {endpoint} download failed: {err}")


def _load_json_file(path: str) -> dict[str, Any]:
    try:
        data = json.loads(Path(path).read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ResolutionError(f"failed to load JSON from {path}: {exc}") from exc
    if not isinstance(data, dict):
        raise ResolutionError(f"JSON in {path} must be an object")
    return data


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", required=True, help="GitHub repository (owner/name)")
    parser.add_argument("--repo-id", required=True, type=int, help="Expected numeric GitHub repository ID")
    parser.add_argument("--run-id", required=True, type=int, help="Current workflow run ID")
    parser.add_argument("--current-attempt", required=True, type=int, help="Current workflow run attempt")
    parser.add_argument("--sha", required=True, help="Expected 40-char commit SHA")
    parser.add_argument("--branch", default="main", help="Expected branch (default: main)")
    parser.add_argument(
        "--download-dir",
        help="Optional directory into which verified sub2api.gz is extracted",
    )
    parser.add_argument("--jobs-json", help="Optional local jobs JSON fixture for offline testing")
    parser.add_argument(
        "--artifacts-json", help="Optional local artifacts JSON fixture for offline testing"
    )
    parser.add_argument(
        "--artifact-zip",
        help="Optional local ZIP fixture to verify/extract instead of calling gh api download",
    )
    parser.add_argument(
        "--github-output",
        default=os.environ.get("GITHUB_OUTPUT", ""),
        help="Path to GITHUB_OUTPUT file (optional)",
    )
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    try:
        if not REPO_RE.fullmatch(args.repo):
            raise ResolutionError(f"invalid repository: {args.repo!r}")
        expected_repo_id = _require_int(args.repo_id, "repo_id")
        run_id = _require_int(args.run_id, "run_id")
        current_attempt = _require_int(args.current_attempt, "current_attempt")
        if not SHA40_RE.fullmatch(args.sha):
            raise ResolutionError(f"invalid commit SHA: {args.sha!r}")

        jobs_payload = (
            _load_json_file(args.jobs_json)
            if args.jobs_json
            else _gh_api_json(f"repos/{args.repo}/actions/runs/{run_id}/jobs?filter=all&per_page=100")
        )
        primary_attempt = resolve_primary_attempt(
            jobs_payload,
            run_id=run_id,
            sha=args.sha,
            current_attempt=current_attempt,
        )

        expected_name = f"standby-input-{args.sha}-{primary_attempt}"
        artifacts_payload = (
            _load_json_file(args.artifacts_json)
            if args.artifacts_json
            else _gh_api_json(
                f"repos/{args.repo}/actions/runs/{run_id}/artifacts?name={expected_name}&per_page=100"
            )
        )
        resolved = resolve_standby_artifact(
            artifacts_payload,
            run_id=run_id,
            sha=args.sha,
            primary_attempt=primary_attempt,
            expected_repo_id=expected_repo_id,
            branch=args.branch,
        )

        if args.download_dir:
            dest_dir = Path(args.download_dir)
            with tempfile.TemporaryDirectory(prefix="sub2api-standby-zip-") as tmpdir:
                zip_path = Path(tmpdir) / "artifact.zip"
                if args.artifact_zip:
                    shutil.copyfile(args.artifact_zip, zip_path)
                else:
                    _gh_api_download_zip(
                        f"repos/{args.repo}/actions/artifacts/{resolved['artifact_id']}/zip",
                        zip_path,
                    )
                extracted = verify_and_extract_zip(
                    zip_path,
                    expected_size=resolved["size_in_bytes"],
                    expected_digest=resolved["artifact_digest"],
                    dest_dir=dest_dir,
                )
            resolved["extracted_path"] = str(extracted)
    except ResolutionError as exc:
        print(f"Standby input resolution refused: {exc}", file=sys.stderr)
        return 1

    if args.github_output:
        with Path(args.github_output).open("a", encoding="utf-8") as fh:
            fh.write(f"artifact_id={resolved['artifact_id']}\n")
            fh.write(f"artifact_name={resolved['artifact_name']}\n")
            fh.write(f"artifact_digest={resolved['artifact_digest']}\n")
            fh.write(f"size_in_bytes={resolved['size_in_bytes']}\n")
            fh.write(f"primary_attempt={resolved['primary_attempt']}\n")

    print(
        f"Resolved standby input: run={run_id} primary_attempt={resolved['primary_attempt']} "
        f"artifact_id={resolved['artifact_id']} name={resolved['artifact_name']} "
        f"size={resolved['size_in_bytes']} digest={resolved['artifact_digest']}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
