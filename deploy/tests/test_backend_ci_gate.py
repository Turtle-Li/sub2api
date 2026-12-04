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
