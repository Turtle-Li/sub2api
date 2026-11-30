#!/usr/bin/env python3
"""Exercise the guard's real TLS probes through Caddy and a live failed HAProxy."""

from contextlib import ExitStack, redirect_stdout
import io
import os
from pathlib import Path
import subprocess
import tempfile
import time
from unittest.mock import patch
import uuid

from rehearse_release_router import CADDY, DEPLOY, HAPROXY, PYTHON, docker, eventually
from test_origin_connection_probe import FAKE_KEY, PROBE


BACKEND = """
import runpy
import threading
from http.server import ThreadingHTTPServer
fixture = runpy.run_path('/release/tests/test_origin_connection_probe.py')
server = ThreadingHTTPServer(('0.0.0.0', 8080), fixture['Endpoint'])
server.seen = []
server.frames = []
server.closed = threading.Event()
server.health_code = 200
server.health_body = b'{"status":"ok"}'
server.ws_mode = 'ok'
server.serve_forever()
"""

HAPROXY_CONFIG = """defaults
 mode http
 timeout connect 2s
 timeout client 5s
 timeout server 5s
frontend healthy
 bind :8080
 default_backend blue
frontend broken_ws
 bind :8081
 http-request deny deny_status 503 if { path /v1/responses }
 default_backend blue
frontend broken_http
 bind :8082
 http-request deny deny_status 503
 default_backend blue
backend blue
 server slot fixture-blue:8080
"""


def main():
    name = "sub2api-origin-guard-lab-" + uuid.uuid4().hex[:10]
    with ExitStack() as resources:
        work = Path(resources.enter_context(tempfile.TemporaryDirectory(prefix=name)))
        cert, key = work / "cert.pem", work / "key.pem"
        subprocess.run((
            "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
            "-subj", "/CN=" + PROBE.HOST, "-addext", "subjectAltName=DNS:" + PROBE.HOST,
            "-keyout", str(key), "-out", str(cert),
        ), check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10)
        (work / "haproxy.cfg").write_text(HAPROXY_CONFIG)
        for config, dial in {
            "direct": "fixture-blue:8080", "healthy": "fixture-proxy:8080",
            "ws": "fixture-proxy:8081", "http": "fixture-proxy:8082",
        }.items():
            (work / (config + ".Caddyfile")).write_text(
                "{\n auto_https disable_redirects\n}\n"
                f"https://{PROBE.HOST}:8443 {{\n tls /work/cert.pem /work/key.pem\n"
                f" reverse_proxy {dial} {{\n  stream_close_delay 5m\n }}\n}}\n"
            )

        docker("network", "create", name)
        resources.callback(docker, "network", "rm", name, check=False)

        def run(alias, image, *args, extra=()):
            label = name + "-" + alias
            docker("run", "-d", "--pull=never", "--network", name, "--network-alias", alias,
                   "--name", label, *extra, image, *args)
            resources.callback(docker, "rm", "-f", label, check=False)
            return label

        run("fixture-blue", PYTHON, "python3", "-B", "-c", BACKEND, extra=("-v", f"{DEPLOY}:/release:ro"))
        proxy = run("fixture-proxy", HAPROXY, "haproxy", "-db", "-f", "/work/haproxy.cfg",
                    extra=("-v", f"{work}:/work:ro"))
        edge = run("edge", CADDY, "caddy", "run", "--config", "/work/direct.Caddyfile", "--adapter", "caddyfile",
                   extra=("-v", f"{work}:/work:ro", "-p", "127.0.0.1::8443"))
        port = int(docker("port", edge, "8443/tcp").stdout.strip().rsplit(":", 1)[1])
        caddy_start = docker("inspect", "--format", "{{.State.StartedAt}}", edge).stdout

        def load(config):
            docker("exec", edge, "caddy", "reload", "--force", "--config", f"/work/{config}.Caddyfile",
                   "--adapter", "caddyfile")

        def probe():
            text = io.StringIO()
            with patch.object(PROBE, "ORIGIN", ("127.0.0.1", port)), \
                    patch.dict(os.environ, {"SSL_CERT_FILE": str(cert)}), redirect_stdout(text):
                okay = PROBE.probe(FAKE_KEY)
            return okay, text.getvalue().strip()

        eventually(lambda: probe()[0], "direct TLS probe")
        load("healthy")
        for _ in range(3):
            assert probe() == (True, "origin_probe=http_200,websocket_101")
        print("healthy_proxy: three HTTP 200 + WS 101 samples")

        for scenario, expected in (("ws", "websocket_failed"), ("http", "http_failed")):
            load(scenario)
            start = time.monotonic()
            assert probe() == (False, "origin_probe=" + expected)
            time.sleep(1)
            assert probe() == (False, "origin_probe=" + expected)
            assert docker("inspect", "--format", "{{.State.Running}}", proxy).stdout.strip() == "true"
            load("direct")
            assert probe() == (True, "origin_probe=http_200,websocket_101")
            print(f"{scenario}_failure: direct HTTP + WS restored in {time.monotonic() - start:.3f}s")

        assert docker("inspect", "--format", "{{.State.StartedAt}}", edge).stdout == caddy_start
        print("Caddy process unchanged; no model/application frames sent")


if __name__ == "__main__":
    main()
