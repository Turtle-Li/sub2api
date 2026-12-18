import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
DEPLOY = ROOT / "deploy"
AWS = DEPLOY / "aws-candidate"
HOSTS = ("api.turtleligpt.com", "api.ttapi.cloud", "api-proxy.ttapi.cloud", "www.turtleligpt.com", "ttapi.cloud")
SITE_LABELS = (
    "api.turtleligpt.com, api-proxy.turtleligpt.com",
    "api.ttapi.cloud, api-proxy.ttapi.cloud",
    "www.turtleligpt.com",
    "ttapi.cloud",
)
ANCHOR = "# sub2api: preserve host-managed exact-path proxies\n"
INDEPENDENT = "\thandle /mcp {\n\t\treverse_proxy mcp-fixture:9000\n\t}\n"
# Fixed-digest Caddy + production caddy_json_proxy_facts applied to e93ad5030's
# original AWS Caddyfile with INDEPENDENT inserted at ANCHOR, before Phase 0.
BASELINE_FINGERPRINT = "8395808843220822969df53d34b1081dafd7fbe798a9f37429ae083b7e7baa61"
DENY_MATCHER = "@internal_v1_denied path /internal /internal/v1 /internal/v1/*"


def site(source, label):
    return re.search(rf"(?ms)^{re.escape(label)} \{{\n(.*?)^\}}", source)[1]


def check_path_match(path, pattern):
    return path.startswith(pattern[:-1]) if pattern.endswith("*") else path == pattern


def paths_for_matcher(source, name):
    return re.search(rf"(?m)^\s*{re.escape(name)} path (.*)$", source)[1].split()


def receiver_functions(*names):
    # Exercise the actual production function bodies without invoking the
    # release receiver's top-level host/reload/credential flow.
    source = (DEPLOY / "sub2api-caddy-config-release.sh").read_text()
    return "\n".join(re.search(rf"(?ms)^{name}\(\) \{{.*?^\}}", source)[0] for name in names)


def caddy_adapt_command():
    image = re.search(r"(?m)^\s*image:\s+(caddy@sha256:[0-9a-f]{64})$", (AWS / "compose.proxy.yml").read_text())[1]
    if shutil.which("docker"):
        probe = subprocess.run(["docker", "info", "--format", "{{.ServerVersion}}"], capture_output=True, timeout=15)
        if probe.returncode == 0:
            return ["docker", "run", "--rm", "--network=none", "-i", "--entrypoint", "caddy", image,
                    "adapt", "--config", "/dev/stdin", "--adapter", "caddyfile"]
    if shutil.which("caddy"):
        return ["caddy", "adapt", "--config", "/dev/stdin", "--adapter", "caddyfile"]
    return None


class InternalCaddyIsolationTest(unittest.TestCase):
    def test_public_hosts_block_only_the_internal_api_namespace(self):
        aws = (AWS / "Caddyfile").read_text()
        api = site(aws, "api.turtleligpt.com, api-proxy.turtleligpt.com")
        self.assertLess(api.index(ANCHOR), api.index(DENY_MATCHER))
        self.assertLess(api.index(DENY_MATCHER), api.index("handle @too_large_responses_body"))
        general = (DEPLOY / "Caddyfile").read_text()
        self.assertNotRegex(general, r"(?m)^\s*import\s")
        self.assertEqual(len(re.findall(r"(?m)^\s*encode\s*\{", general)), 1)
        for body in (*[site(aws, label) for label in SITE_LABELS], site(general, "api.sub2api.com")):
            self.assertIn(DENY_MATCHER, body)
            self.assertRegex(body, r"handle @internal_v1_denied \{\s+respond 404\s+\}")
            self.assertRegex(body, r"\n\thandle \{[\s\S]*(?:reverse_proxy localhost:8080|import sub2_proxy)")
            patterns = paths_for_matcher(body, "@internal_v1_denied")
            for path in ("/internal", "/internal/v1", "/internal/v1/auth/introspect"):
                self.assertTrue(any(check_path_match(path, pattern) for pattern in patterns))
            for path in ("/internal/livez", "/internal/readyz", "/internal/refund-rollback-readiness", "/internal/reviewed-refunds-rollout"):
                self.assertFalse(any(check_path_match(path, pattern) for pattern in patterns))

    def test_external_allowlist_and_bootstrap(self):
        external = (DEPLOY / "Caddyfile.external-cert.example").read_text()
        self.assertEqual(paths_for_matcher(external, "@internal_health"), ["/internal/livez", "/internal/readyz"])
        self.assertRegex(external, r"handle @internal_health \{\s+import sub2api_proxy_no_store\s+\}")
        self.assertRegex(external, r"(?m)^\s*respond 404$")
        patterns = [p for line in re.findall(r"(?m)^\s*(?:@\S+ )?path (.*)$", external) for p in line.split()]
        for path in ("/internal", "/internal/v1", "/internal/v1/auth/introspect"):
            self.assertFalse(any(check_path_match(path, pattern) for pattern in patterns))
        bootstrap = (AWS / "Caddyfile.bootstrap").read_text()
        self.assertIn("bind 127.0.0.1", site(bootstrap, ":8088"))
        self.assertNotIn("reverse_proxy", bootstrap)
        self.assertNotIn("import", bootstrap)

    def test_private_listener_and_unpublished_port(self):
        for file in (AWS / "Caddyfile", DEPLOY / "caddy/internal-8079.Caddyfile.example"):
            body = site(file.read_text(), "http://:8079")
            self.assertRegex(body, r"@not_private not remote_ip private_ranges\s+handle @not_private \{\s+respond 403\s+\}")
            self.assertEqual(paths_for_matcher(body, "@internal_v1"), ["/internal/v1/*", "/health"])
            self.assertRegex(body, r"handle @internal_v1 \{\s+import sub2_proxy\s+\}")
            self.assertRegex(body, r"handle \{\s+respond 404\s+\}\s*$")
        compose = (AWS / "compose.proxy.yml").read_text()
        self.assertNotIn("8079", compose)
        self.assertRegex(compose, r'(?m)^\s+- "80:80"$')
        self.assertRegex(compose, r'(?m)^\s+- "443:443"$')

    def test_real_caddy_adapt_preserves_blue_slot_and_independent_proxy_fingerprint(self):
        cmd = caddy_adapt_command()
        if cmd is None:
            self.skipTest("requires Caddy or a running Docker daemon for real Caddy adaptation")
        source = (AWS / "Caddyfile").read_text()
        self.assertEqual(source.count(ANCHOR), 1)
        projected = source.replace(ANCHOR, ANCHOR + INDEPENDENT, 1)
        adapted = subprocess.run(cmd, input=projected, capture_output=True, text=True, timeout=180)
        self.assertEqual(adapted.returncode, 0, adapted.stderr)
        servers = json.loads(adapted.stdout)["apps"]["http"]["servers"]
        self.assertEqual(sum(":443" in s["listen"] for s in servers.values()), 1)
        private, = (s for s in servers.values() if s["listen"] == [":8079"])
        private_routes = private["routes"]
        self.assertIn("remote_ip", private_routes[0]["match"][0]["not"][0])
        self.assertIn("/internal/v1/*", private_routes[1]["match"][0]["path"])
        self.assertIn("/health", private_routes[1]["match"][0]["path"])
        with tempfile.TemporaryDirectory(prefix="sub2 caddy contract ") as tmp:
            rendered = Path(tmp) / "Caddyfile"
            rendered.write_text(projected)
            functions = receiver_functions("caddy_json_proxy_facts", "verify_caddy_json_body_contract", "verify_source_contract")
            checks = functions + '\nCADDY_API_HOST=api.turtleligpt.com\njson="$(cat)"\ncaddy_json_proxy_facts "$json"\nverify_caddy_json_body_contract "$json"\nverify_source_contract "$1" blue projected\n'
            receipt = subprocess.run(["bash", "-ec", checks, "caddy-contract", os.fspath(rendered)],
                                     input=adapted.stdout, capture_output=True, text=True, timeout=30)
        self.assertEqual(receipt.returncode, 0, receipt.stderr)
        self.assertEqual(receipt.stdout.split(), ["blue", BASELINE_FINGERPRINT])
        for host in HOSTS[:3]:
            verify = subprocess.run([sys.executable, str(DEPLOY / "verify_image_route_contract.py"),
                                     "--host", host, "--disallow-localhost"], input=adapted.stdout,
                                    capture_output=True, text=True, timeout=30)
            self.assertEqual(verify.returncode, 0, verify.stderr)
            self.assertIn("IMAGE_ROUTE_CONTRACT_PASS", verify.stdout)


if __name__ == "__main__":
    unittest.main()
