#!/usr/bin/env python3
import os
from pathlib import Path
import re
import subprocess
from tempfile import TemporaryDirectory
from textwrap import dedent
import unittest


WORKFLOW = (
    Path(__file__).resolve().parents[2]
    / ".github"
    / "workflows"
    / "sub2api-production-deploy.yml"
)


class GitHubAwsRunnerSshWorkflowTest(unittest.TestCase):
    def setUp(self) -> None:
        self.workflow = WORKFLOW.read_text(encoding="utf-8")

    def test_workflow_never_mutates_lightsail_firewall(self) -> None:
        self.assertNotIn("  id-token: write\n", self.workflow)
        self.assertNotIn("aws-actions/configure-aws-credentials@", self.workflow)
        self.assertNotIn("checkip.amazonaws.com", self.workflow)
        self.assertNotIn("open-instance-public-ports", self.workflow)
        self.assertNotIn("close-instance-public-ports", self.workflow)
        self.assertNotIn("SUB2API_RUNNER_SSH_CIDR", self.workflow)

    def test_aws_is_the_only_production_deployment_target(self) -> None:
        self.assertIn(
            "description: 'AWS production environment that owns the target host SSH secrets'",
            self.workflow,
        )
        self.assertIn("          - aws-candidate\n", self.workflow)
        self.assertIn("        default: aws-candidate\n", self.workflow)
        self.assertNotIn("azure-production", self.workflow)

    def test_image_and_caddy_upload_order_is_preserved(self) -> None:
        image_upload_index = self.workflow.index(
            "Upload image and start verified blue-green release"
        )
        caddy_upload_index = self.workflow.index(
            "Upload and activate verified AWS Caddy configuration"
        )
        summary_index = self.workflow.index("Record release summary")
        self.assertLess(image_upload_index, caddy_upload_index)
        self.assertLess(caddy_upload_index, summary_index)
        self.assertIn("timeout-minutes: 35", self.workflow)

    def test_caddy_upload_is_bound_to_the_exact_source_commit_and_digest(self) -> None:
        self.assertIn("CADDY_CONFIG=deploy/aws-candidate/Caddyfile", self.workflow)
        self.assertIn(
            'CADDY_DIGEST="sha256:$(sha256sum "$CADDY_CONFIG" | awk \'{print $1}\')"',
            self.workflow,
        )
        self.assertIn(
            '"deploy-caddy ${SOURCE_COMMIT} ${CADDY_DIGEST}"',
            self.workflow,
        )
        self.assertIn('< "$CADDY_CONFIG"', self.workflow)

    def test_caddy_publication_is_opt_in(self) -> None:
        options = re.search(r"(?m)^      deploy_caddy:\n((?: {8}.*\n)+)", self.workflow)
        self.assertIsNotNone(options)
        self.assertIn("type: boolean\n", options[1])
        self.assertIn("default: false\n", options[1])
        self.assertIn("!inputs.build_only && inputs.deploy_caddy", self.workflow)

    def test_build_uses_official_action_with_immutable_identity_and_deferred_ssh(self) -> None:
        self.assertIn("uses: docker/build-push-action@v6", self.workflow)
        self.assertIn("context: .", self.workflow)
        self.assertIn("file: Dockerfile", self.workflow)
        self.assertIn("platforms: linux/amd64", self.workflow)
        self.assertIn("load: true", self.workflow)
        self.assertIn("push: false", self.workflow)
        self.assertIn("provenance: false", self.workflow)
        self.assertIn("org.opencontainers.image.revision=${{ steps.metadata.outputs.commit }}", self.workflow)
        self.assertIn("org.opencontainers.image.version=${{ steps.metadata.outputs.version }}", self.workflow)
        self.assertIn(
            "BUILD_DATE=$(TZ=UTC0 git show -s --format=%cd --date=format-local:'%Y-%m-%dT%H:%M:%SZ' \"$SOURCE_COMMIT\")",
            self.workflow,
        )
        self.assertNotIn("BUILD_DATE=$(date -u", self.workflow)
        self.assertIn("cache-from: type=gha,scope=sub2api-production-linux-amd64", self.workflow)
        self.assertIn("cache-to: type=gha,mode=max,scope=sub2api-production-linux-amd64", self.workflow)
        # SSH credentials must not be materialized before build, archive, and main-tip checks.
        build_idx = self.workflow.index("Build production linux/amd64 image")
        confirm_main_idx = self.workflow.index("Confirm main has not advanced")
        ssh_setup_idx = self.workflow.index("Configure restricted SSH client")
        image_upload_idx = self.workflow.index("Upload image and start verified blue-green release")
        ssh_cleanup_idx = self.workflow.index("Clean up restricted SSH credentials")
        self.assertLess(build_idx, confirm_main_idx)
        self.assertLess(confirm_main_idx, ssh_setup_idx)
        self.assertLess(ssh_setup_idx, image_upload_idx)
        self.assertLess(image_upload_idx, ssh_cleanup_idx)

    def test_standby_resolves_immutable_input_within_same_run_without_cross_job_numeric_output(self) -> None:
        self.assertNotIn("standby_input_id:", self.workflow)
        self.assertIn("deploy/standby/resolve-standby-input.py", self.workflow)
        standby_section = self.workflow.split("  standby-candidate:\n", 1)[1]
        self.assertIn("actions: read", standby_section)
        self.assertIn("--repo-id", standby_section)
        self.assertIn("--current-attempt", standby_section)
        self.assertIn('--download-dir "${RUNNER_TEMP}/standby-check"', standby_section)
        resolve_idx = standby_section.index("Resolve and verify the primary job's immutable input artifact in this run")
        standby_tests_idx = standby_section.index("Verify scheduler, both failover directions, final forwarding and config")
        self.assertLess(resolve_idx, standby_tests_idx)

    def test_summary_reports_the_real_outcome_of_each_release_step(self) -> None:
        step = re.search(
            r"(?m)^      - name: Record release summary\n((?:^ {8}.*\n|^\n)+)",
            self.workflow,
        )
        self.assertIsNotNone(step, "expected the release summary step")
        summary = step[1]
        self.assertIn("!cancelled() && steps.archive.outcome == 'success'", summary)
        self.assertIn("IMAGE_DEPLOY_OUTCOME: ${{ steps.deploy_image.outcome }}", summary)
        self.assertIn("CADDY_DEPLOY_OUTCOME: ${{ steps.deploy_caddy.outcome }}", summary)
        run = re.search(r"(?m)^        run: \|\n((?:^ {10}.*\n|^\n)+)", summary)
        self.assertIsNotNone(run, "expected an inline release summary script")
        command = dedent(run[1]).replace(
            "${{ inputs.deployment_target }}", "aws-candidate"
        )
        cases = (
            ("false", "success", "skipped", "not requested"),
            ("true", "success", "success", "success"),
            ("true", "success", "failure", "failure"),
            ("true", "failure", "skipped", "skipped"),
        )
        with TemporaryDirectory() as directory:
            output = Path(directory) / "summary"
            for requested, image, caddy, displayed in cases:
                with self.subTest(requested=requested, image=image, caddy=caddy):
                    subprocess.run(
                        ["bash", "-c", command],
                        env={
                            **os.environ,
                            "BUILD_ONLY": "false",
                            "DEPLOY_CADDY": requested,
                            "IMAGE_DEPLOY_OUTCOME": image,
                            "CADDY_DEPLOY_OUTCOME": caddy,
                            "GITHUB_STEP_SUMMARY": str(output),
                        },
                        check=True,
                    )
                    result = output.read_text()
                    self.assertIn(f"Production image and blue-green switch: {image}", result)
                    self.assertIn(f"Caddy template publication: {displayed}", result)
                    self.assertEqual("before the Caddy step failed" in result, caddy == "failure")
                    output.unlink()


if __name__ == "__main__":
    unittest.main()
