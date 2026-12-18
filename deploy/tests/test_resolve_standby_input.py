#!/usr/bin/env python3
"""Unit tests for deploy/standby/resolve-standby-input.py."""

from __future__ import annotations

import gzip
import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

DEPLOY = Path(__file__).resolve().parents[1]
SCRIPT = DEPLOY / "standby" / "resolve-standby-input.py"
SHA = "a" * 40
REPO = "Turtle-Li/sub2api"
REPO_ID = 1291417754
RUN_ID = 50280411917


def make_primary_job(attempt: int = 1, conclusion: str = "success", step_overrides: dict | None = None) -> dict:
    overrides = step_overrides or {}
    steps = []
    for name in (
        "Upload image and start verified blue-green release",
        "Pass executable to the independent standby verification job",
    ):
        state = overrides.get(name, {"status": "completed", "conclusion": "success"})
        steps.append({"name": name, **state})
    return {
        "name": "Build verified image and optionally deploy",
        "run_id": RUN_ID,
        "run_attempt": attempt,
        "head_sha": SHA,
        "status": "completed",
        "conclusion": conclusion,
        "steps": steps,
    }


def make_zip(path: Path, members: dict[str, bytes] | None = None) -> tuple[int, str]:
    payload = members if members is not None else {"sub2api.gz": gzip.compress(b"fake-binary", mtime=0)}
    with zipfile.ZipFile(path, "w") as zf:
        for name, data in payload.items():
            zf.writestr(name, data)
    raw = path.read_bytes()
    return len(raw), "sha256:" + hashlib.sha256(raw).hexdigest()


def make_artifact(attempt: int = 1, *, size: int = 87809903, digest: str | None = None, **overrides) -> dict:
    base = {
        "id": 17220001172,
        "name": f"standby-input-{SHA}-{attempt}",
        "expired": False,
        "size_in_bytes": size,
        "digest": digest or ("sha256:" + ("b" * 64)),
        "workflow_run": {
            "id": RUN_ID,
            "head_sha": SHA,
            "head_branch": "main",
            "repository_id": REPO_ID,
            "head_repository_id": REPO_ID,
        },
    }
    base.update(overrides)
    return base


class ResolveStandbyInputTest(unittest.TestCase):
    def run_cli(
        self,
        jobs_payload: dict,
        artifacts_payload: dict,
        *,
        current_attempt: int = 2,
        repo_id: int = REPO_ID,
        zip_path: Path | None = None,
        download_dir: Path | None = None,
    ):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            jobs_file = tmp_path / "jobs.json"
            arts_file = tmp_path / "artifacts.json"
            out_file = tmp_path / "github_output"
            jobs_file.write_text(json.dumps(jobs_payload), encoding="utf-8")
            arts_file.write_text(json.dumps(artifacts_payload), encoding="utf-8")
            cmd = [
                sys.executable,
                str(SCRIPT),
                "--repo",
                REPO,
                "--repo-id",
                str(repo_id),
                "--run-id",
                str(RUN_ID),
                "--current-attempt",
                str(current_attempt),
                "--sha",
                SHA,
                "--jobs-json",
                str(jobs_file),
                "--artifacts-json",
                str(arts_file),
                "--github-output",
                str(out_file),
            ]
            if zip_path is not None:
                cmd.extend(["--artifact-zip", str(zip_path)])
            if download_dir is not None:
                cmd.extend(["--download-dir", str(download_dir)])
            res = subprocess.run(cmd, text=True, capture_output=True, check=False)
            output_kv = {}
            if out_file.exists():
                for line in out_file.read_text(encoding="utf-8").splitlines():
                    k, v = line.split("=", 1)
                    output_kv[k] = v
            return res, output_kv

    def test_verifier_only_rerun_resolves_verifies_zip_and_extracts_sub2api_gz(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            zip_file = tmp_path / "standby.zip"
            dl_dir = tmp_path / "out"
            size, digest = make_zip(zip_file)
            jobs = {
                "total_count": 2,
                "jobs": [
                    make_primary_job(attempt=1),
                    {
                        "name": "Verify restricted standby candidate (no host activation)",
                        "run_id": RUN_ID,
                        "run_attempt": 2,
                        "head_sha": SHA,
                        "status": "in_progress",
                        "conclusion": None,
                        "steps": [],
                    },
                ],
            }
            artifacts = {"total_count": 1, "artifacts": [make_artifact(attempt=1, size=size, digest=digest)]}
            res, out = self.run_cli(jobs, artifacts, current_attempt=2, zip_path=zip_file, download_dir=dl_dir)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(out["artifact_id"], "17220001172")
            self.assertEqual(out["primary_attempt"], "1")
            self.assertEqual(out["artifact_digest"], digest)
            self.assertEqual(out["size_in_bytes"], str(size))
            extracted = dl_dir / "sub2api.gz"
            self.assertTrue(extracted.is_file())
            self.assertEqual(gzip.decompress(extracted.read_bytes()), b"fake-binary")

    def test_rejects_future_primary_attempt_above_current_attempt(self) -> None:
        jobs = {"total_count": 1, "jobs": [make_primary_job(attempt=3)]}
        artifacts = {"total_count": 1, "artifacts": [make_artifact(attempt=3)]}
        res, _ = self.run_cli(jobs, artifacts, current_attempt=2)
        self.assertEqual(res.returncode, 1)
        self.assertIn("exceeds current_attempt=2", res.stderr)

    def test_rejects_matching_wrong_repo_ids_and_bad_repo_id_types(self) -> None:
        jobs = {"total_count": 1, "jobs": [make_primary_job(attempt=1)]}
        for label, bad_wf_run in (
            (
                "matching_wrong_id",
                {"id": RUN_ID, "head_sha": SHA, "head_branch": "main", "repository_id": 42, "head_repository_id": 42},
            ),
            (
                "string_id",
                {
                    "id": RUN_ID,
                    "head_sha": SHA,
                    "head_branch": "main",
                    "repository_id": str(REPO_ID),
                    "head_repository_id": str(REPO_ID),
                },
            ),
            (
                "bool_id",
                {"id": RUN_ID, "head_sha": SHA, "head_branch": "main", "repository_id": True, "head_repository_id": True},
            ),
        ):
            with self.subTest(case=label):
                artifacts = {"total_count": 1, "artifacts": [make_artifact(attempt=1, workflow_run=bad_wf_run)]}
                res, _ = self.run_cli(jobs, artifacts, current_attempt=1)
                self.assertEqual(res.returncode, 1, f"{label} must fail")

    def test_rejects_zip_digest_size_and_member_tampering(self) -> None:
        jobs = {"total_count": 1, "jobs": [make_primary_job(attempt=1)]}
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            good_zip = tmp_path / "good.zip"
            size, digest = make_zip(good_zip)

            # Wrong digest
            dl1 = tmp_path / "dl1"
            res1, _ = self.run_cli(
                jobs,
                {"total_count": 1, "artifacts": [make_artifact(attempt=1, size=size, digest="sha256:" + ("0" * 64))]},
                current_attempt=1,
                zip_path=good_zip,
                download_dir=dl1,
            )
            self.assertEqual(res1.returncode, 1)
            self.assertIn("digest mismatch", res1.stderr)
            self.assertFalse((dl1 / "sub2api.gz").exists())

            # Wrong size
            dl2 = tmp_path / "dl2"
            res2, _ = self.run_cli(
                jobs,
                {"total_count": 1, "artifacts": [make_artifact(attempt=1, size=size + 1, digest=digest)]},
                current_attempt=1,
                zip_path=good_zip,
                download_dir=dl2,
            )
            self.assertEqual(res2.returncode, 1)
            self.assertIn("size mismatch", res2.stderr)

            # Extra unexpected ZIP member
            extra_zip = tmp_path / "extra.zip"
            esize, edigest = make_zip(
                extra_zip,
                {"sub2api.gz": gzip.compress(b"x", mtime=0), "../evil": b"bad"},
            )
            dl3 = tmp_path / "dl3"
            res3, _ = self.run_cli(
                jobs,
                {"total_count": 1, "artifacts": [make_artifact(attempt=1, size=esize, digest=edigest)]},
                current_attempt=1,
                zip_path=extra_zip,
                download_dir=dl3,
            )
            self.assertEqual(res3.returncode, 1)
            self.assertIn("unexpected standby-input ZIP members", res3.stderr)
            self.assertFalse((dl3 / "sub2api.gz").exists())

    def test_rejects_older_successful_primary_when_newer_primary_failed(self) -> None:
        jobs = {
            "total_count": 2,
            "jobs": [make_primary_job(attempt=1, conclusion="success"), make_primary_job(attempt=2, conclusion="failure")],
        }
        artifacts = {"total_count": 1, "artifacts": [make_artifact(attempt=1)]}
        res, _ = self.run_cli(jobs, artifacts, current_attempt=2)
        self.assertEqual(res.returncode, 1)
        self.assertIn("latest primary job attempt=2 did not succeed", res.stderr)

    def test_rejects_missing_required_step_and_partial_pagination(self) -> None:
        jobs = {
            "total_count": 1,
            "jobs": [
                make_primary_job(
                    attempt=1,
                    step_overrides={
                        "Upload image and start verified blue-green release": {
                            "status": "completed",
                            "conclusion": "skipped",
                        }
                    },
                )
            ],
        }
        artifacts = {"total_count": 1, "artifacts": [make_artifact(attempt=1)]}
        res, _ = self.run_cli(jobs, artifacts, current_attempt=1)
        self.assertEqual(res.returncode, 1)
        self.assertIn("missing successful step", res.stderr)

        jobs_partial = {"total_count": 2, "jobs": [make_primary_job(attempt=1)]}
        res2, _ = self.run_cli(jobs_partial, artifacts, current_attempt=1)
        self.assertEqual(res2.returncode, 1)
        self.assertIn("partial jobs response", res2.stderr)

    def test_rejects_duplicate_expired_cross_run_wrong_sha_and_bad_digest_artifacts(self) -> None:
        jobs_ok = {"total_count": 1, "jobs": [make_primary_job(attempt=1)]}
        bad_cases = [
            ("duplicate", {"total_count": 2, "artifacts": [make_artifact(attempt=1), make_artifact(attempt=1, id=2)]}),
            ("expired", {"total_count": 1, "artifacts": [make_artifact(attempt=1, expired=True)]}),
            ("wrong_name", {"total_count": 1, "artifacts": [make_artifact(attempt=2)]}),
            ("bad_digest", {"total_count": 1, "artifacts": [make_artifact(attempt=1, digest="md5:1234")]}),
            ("oversized", {"total_count": 1, "artifacts": [make_artifact(attempt=1, size=300_000_000)]}),
            (
                "cross_run",
                {
                    "total_count": 1,
                    "artifacts": [
                        make_artifact(
                            attempt=1,
                            workflow_run={
                                "id": RUN_ID + 1,
                                "head_sha": SHA,
                                "head_branch": "main",
                                "repository_id": REPO_ID,
                                "head_repository_id": REPO_ID,
                            },
                        )
                    ],
                },
            ),
            (
                "wrong_sha",
                {
                    "total_count": 1,
                    "artifacts": [
                        make_artifact(
                            attempt=1,
                            workflow_run={
                                "id": RUN_ID,
                                "head_sha": "c" * 40,
                                "head_branch": "main",
                                "repository_id": REPO_ID,
                                "head_repository_id": REPO_ID,
                            },
                        )
                    ],
                },
            ),
            (
                "cross_fork_repo",
                {
                    "total_count": 1,
                    "artifacts": [
                        make_artifact(
                            attempt=1,
                            workflow_run={
                                "id": RUN_ID,
                                "head_sha": SHA,
                                "head_branch": "main",
                                "repository_id": REPO_ID,
                                "head_repository_id": 999999,
                            },
                        )
                    ],
                },
            ),
        ]
        for label, payload in bad_cases:
            with self.subTest(case=label):
                res, _ = self.run_cli(jobs_ok, payload, current_attempt=1)
                self.assertEqual(res.returncode, 1, f"{label} should have failed")


if __name__ == "__main__":
    unittest.main()
