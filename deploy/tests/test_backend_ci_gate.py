import json
from pathlib import Path
import subprocess
import sys
import unittest


DEPLOY = Path(__file__).resolve().parents[1]
SHA = "a" * 40
REPO = "Turtle-Li/sub2api"


def run(**overrides):
    return {"id": 1, "head_sha": SHA, "head_branch": "main", "event": "push",
            "path": ".github/workflows/backend-ci.yml", "head_repository": {"full_name": REPO},
            "status": "completed", "conclusion": "success", **overrides}


class BackendCIGateTest(unittest.TestCase):
    def check_gate(self, code, *runs, total=None):
        result = subprocess.run([sys.executable, str(DEPLOY / "verify-backend-ci.py"), REPO, SHA],
                                input=json.dumps({"total_count": len(runs) if total is None else total,
                                                  "workflow_runs": runs}),
                                text=True, capture_output=True, check=False)
        self.assertEqual(result.returncode, code, result.stdout + result.stderr)

    def test_only_exact_successful_main_ci(self):
        self.check_gate(0, run())
        self.check_gate(0, run(event="workflow_dispatch"))
        for candidate in [run(head_sha="b" * 40), run(event="pull_request"), run(head_branch="topic"),
                          run(head_repository={"full_name": "other/sub2api"}),
                          run(path=".github/workflows/release.yml"), run(conclusion="cancelled"),
                          run(status="in_progress", conclusion=None), run(conclusion="failure")]:
            self.check_gate(1, candidate)
        self.check_gate(1)
        self.check_gate(1, run(), total=2)
        self.check_gate(1, run(), run(id=2, conclusion="failure"))

    def test_release_job_requires_gate_before_secret_steps(self):
        workflow = (DEPLOY.parent / ".github/workflows/sub2api-production-deploy.yml").read_text()
        release = workflow.split("  build-and-deploy:\n", 1)[1]
        self.assertIn("    needs: verify-backend-ci\n", release.split("    steps:\n")[0])
        self.assertIn('head_sha=${GITHUB_SHA}', workflow)

    def test_backend_ci_retains_aggregate_test_gate_and_cache_isolation(self):
        ci_workflow = (DEPLOY.parent / ".github/workflows/backend-ci.yml").read_text()
        # Aggregate `test` job must run always() and require every split backend job to succeed.
        self.assertIn("  test:\n", ci_workflow)
        aggregate = ci_workflow.split("  test:\n", 1)[1].split("\n  frontend:\n", 1)[0]
        self.assertIn("if: always()", aggregate)
        for dep in (
            "regen-check",
            "test-unit-other",
            "test-unit-service",
            "test-integration",
            "test-integration-service",
            "test-integration-cmd-server",
        ):
            self.assertIn(f"- {dep}\n", aggregate)
            self.assertIn(f"needs.{dep}.result", aggregate)
        self.assertIn("--scope non-service", ci_workflow)
        self.assertIn("--scope service-only", ci_workflow)
        self.assertIn('!= "success"', aggregate)
        # Embedded lint in frontend must never overwrite the shared full-repo golangci-lint cache.
        frontend_section = ci_workflow.split("  frontend:\n", 1)[1].split("\n  golangci-lint:\n", 1)[0]
        self.assertIn("skip-save-cache: true", frontend_section)
        # Shard 0 must verify Go RE2 shard completeness.
        self.assertIn("--verify-shards", ci_workflow)
