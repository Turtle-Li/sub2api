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
# https://www.cloudflare.com/ips-v4 and https://www.cloudflare.com/ips-v6
CLOUDFLARE_RANGES = """
173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18
108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17
162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22
2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32
2a06:98c0::/29 2c0f:f248::/32
""".split()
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
        # Some Docker clients exit 0 with an empty version for a stopped daemon.
        if probe.returncode == 0 and probe.stdout.strip():
            return ["docker", "run", "--rm", "--network=none", "-i", "--entrypoint", "caddy", image,
                    "adapt", "--config", "/dev/stdin", "--adapter", "caddyfile"]
    if shutil.which("caddy"):
        return ["caddy", "adapt", "--config", "/dev/stdin", "--adapter", "caddyfile"]
    return None


class InternalCaddyIsolationTest(unittest.TestCase):
    def test_only_cloudflare_peers_supply_client_ip(self):
        source = (AWS / "Caddyfile").read_text()
        servers = re.search(r"(?ms)^\s*servers \{\n(.*?)^\s*\}", source)[1]
        ranges = re.search(r"(?m)^\s*trusted_proxies static (.+)$", servers)[1].split()
        self.assertCountEqual(ranges, CLOUDFLARE_RANGES)
        self.assertRegex(servers, r"(?m)^\s*trusted_proxies_strict$")
        self.assertRegex(servers, r"(?m)^\s*client_ip_headers CF-Connecting-IP$")
        proxy = site(source, "(sub2_proxy)")
        self.assertIn("header_up X-Forwarded-For {client_ip}", proxy)
        self.assertIn("header_up -X-Real-IP", proxy)
        self.assertIn("header_up -CF-Connecting-IP", proxy)

    def test_upload_exception_is_put_only_and_precedes_default_on_both_api_sites(self):
        source = (AWS / "Caddyfile").read_text()
        self.assertEqual(source.count("max_size 300MB"), 2)
        for label in SITE_LABELS[:2]:
            body = site(source, label)
            self.assertNotRegex(body, r"(?m)^\s*log\b")
            self.assertEqual(body.count("max_size 128MiB"), 2)
            self.assertEqual(body.count("> 134217728`"), 2)
            self.assertRegex(body, r"@dh_upload_request_body \{\s+method PUT\s+path /api/v1/digital-human/upload/\*\s+\}")
            self.assertRegex(body, r"@too_large_dh_upload_body \{\s+method PUT\s+path /api/v1/digital-human/upload/\*\s+expression `[^`]+> 300000000`\s+\}")
            self.assertRegex(body, r'handle @too_large_dh_upload_body \{\s+respond "[^"]*超过 300MB[^"]*" 413\s+\}')
            self.assertRegex(body, r"handle @dh_upload_request_body \{\s+request_body \{\s+max_size 300MB\s+\}\s+import sub2_proxy\s+\}")
            handles = re.findall(r"(?m)^\s*handle(.*?) \{$", body)
            self.assertEqual(handles, [" @internal_v1_denied", " @too_large_responses_body", " @responses_request_body",
                                       " @too_large_dh_upload_body", " @dh_upload_request_body", " @too_large_default_body", ""])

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
            for path in (
                "/internal/livez", "/internal/readyz", "/internal/refund-rollback-readiness",
                "/internal/reviewed-refunds-rollout", "/internal/unified-payment-readiness",
            ):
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
        public, = (s for s in servers.values() if ":443" in s["listen"])
        self.assertEqual(public["trusted_proxies"]["source"], "static")
        self.assertCountEqual(public["trusted_proxies"]["ranges"], CLOUDFLARE_RANGES)
        # The pinned adapter encodes strict mode as the integer 1.
        self.assertEqual(public["trusted_proxies_strict"], True)
        self.assertEqual(public["client_ip_headers"], ["CF-Connecting-IP"])

        def sub2_proxies(node):
            if isinstance(node, dict):
                if node.get("handler") == "reverse_proxy" and any(
                    u.get("dial") == "sub2api-blue:8080" for u in node["upstreams"]
                ):
                    yield node
                for value in node.values():
                    yield from sub2_proxies(value)
            elif isinstance(node, list):
                for value in node:
                    yield from sub2_proxies(value)

        proxies = list(sub2_proxies(servers))
        self.assertEqual(len(proxies), source.count("import sub2_proxy"))
        for proxy in proxies:
            request = proxy["headers"]["request"]
            self.assertEqual(request["set"]["X-Forwarded-For"], ["{http.vars.client_ip}"])
            self.assertIn("X-Real-IP", request["delete"])
            self.assertIn("CF-Connecting-IP", request["delete"])

        private, = (s for s in servers.values() if s["listen"] == [":8079"])
        private_routes = private["routes"]
        self.assertIn("remote_ip", private_routes[0]["match"][0]["not"][0])
        self.assertNotIn("client_ip", private_routes[0]["match"][0]["not"][0])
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
        for host in [host for label in SITE_LABELS[:2] for host in label.split(", ")]:
            verify = subprocess.run([sys.executable, str(DEPLOY / "verify_image_route_contract.py"),
                                     "--host", host, "--disallow-localhost"], input=adapted.stdout,
                                    capture_output=True, text=True, timeout=30)
            self.assertEqual(verify.returncode, 0, verify.stderr)
            self.assertIn("IMAGE_ROUTE_CONTRACT_PASS", verify.stdout)

        # Mutate only the effective JSON, independently of the source gate. A
        # count-only check would miss swapping the upload and fallback sizes.
        def limiter(route):
            return route["handle"][0]["routes"][0]["handle"][0]

        def api_routes(document, label):
            https, = (s for s in document["apps"]["http"]["servers"].values() if ":443" in s["listen"])
            api, = (r for r in https["routes"] if r["match"] == [{"host": label.split(", ")}])
            return api["handle"][0]["routes"]

        check_body = functions + '\nCADDY_API_HOST=api.turtleligpt.com\nverify_caddy_json_body_contract "$(cat)"'
        for label in SITE_LABELS[:2]:
            _, upload, _, fallback = api_routes(json.loads(adapted.stdout), label)[-4:]
            self.assertEqual(upload["match"], [{"method": ["PUT"], "path": ["/api/v1/digital-human/upload/*"]}])
            self.assertEqual(limiter(upload)["max_size"], 300_000_000)
            self.assertEqual(limiter(fallback)["max_size"], 134_217_728)
            for mutation in ("non-put", "wide-path", "guard-method", "swapped", "shadow", "access-log"):
                with self.subTest(label=label, mutation=mutation):
                    document = json.loads(adapted.stdout)
                    routes = api_routes(document, label)
                    guard, upload, default_guard, fallback = routes[-4:]
                    if mutation == "non-put":
                        upload["match"][0]["method"].append("POST")
                    elif mutation == "wide-path":
                        upload["match"][0]["path"] = ["/api/v1/*"]
                    elif mutation == "guard-method":
                        del guard["match"][0]["method"]
                    elif mutation == "swapped":
                        limiter(upload)["max_size"], limiter(fallback)["max_size"] = 134_217_728, 300_000_000
                    elif mutation == "shadow":
                        routes[-4:-1] = [default_guard, guard, upload]
                    else:
                        https, = (s for s in document["apps"]["http"]["servers"].values() if ":443" in s["listen"])
                        https["logs"] = {"logger_names": {label.split(", ")[0]: [""]}}
                    result = subprocess.run(["bash", "-ec", check_body], input=json.dumps(document),
                                            capture_output=True, text=True, timeout=30)
                    self.assertNotEqual(result.returncode, 0, mutation)


if __name__ == "__main__":
    unittest.main()
