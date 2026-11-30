"""Observable probe requests against a disposable TLS listener, no live keys."""

import base64
from contextlib import redirect_stdout
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import importlib.util
import io
import os
from pathlib import Path
import ssl
import subprocess
import tempfile
import threading
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location(
    "origin_connection_probe", Path(__file__).resolve().parents[1] / "sub2api-origin-connection-probe.py"
)
PROBE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(PROBE)
FAKE_KEY = b"sk-isolated-non-production"


class Endpoint(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_args):
        pass

    def reply(self, code, body):
        self.send_response(code)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(body)
        self.close_connection = True

    def do_GET(self):
        self.server.seen.append((self.path, self.headers.get("Authorization")))
        if self.path == "/health":
            self.reply(self.server.health_code, self.server.health_body)
        elif self.path != "/v1/responses" or self.headers.get("Authorization") != "Bearer " + FAKE_KEY.decode():
            self.reply(401, b"unauthorized")
        elif self.server.ws_mode == "unavailable":
            self.reply(502, b"bad gateway")
        else:
            challenge = self.headers["Sec-WebSocket-Key"].encode()
            digest = base64.b64encode(hashlib.sha1(challenge + PROBE.WS_GUID).digest())
            self.send_response(101)
            self.send_header("Upgrade", "websocket")
            self.send_header("Connection", "upgrade")
            self.send_header("Sec-WebSocket-Accept", digest.decode() if self.server.ws_mode == "ok" else "invalid")
            self.end_headers()
            self.close_connection = True
            self.connection.settimeout(2)
            self.server.frames.append(self.rfile.read(9))
            self.server.closed.set()


class OriginProbeTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        work = tempfile.TemporaryDirectory()
        cls.addClassCleanup(work.cleanup)
        directory = Path(work.name)
        cls.cert = directory / "cert.pem"
        key = directory / "key.pem"
        subprocess.run((
            "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
            "-subj", "/CN=" + PROBE.HOST, "-addext", "subjectAltName=DNS:" + PROBE.HOST,
            "-keyout", str(key), "-out", str(cls.cert),
        ), check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=10)
        cls.server_context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        cls.server_context.load_cert_chain(cls.cert, key)

    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Endpoint)
        self.addCleanup(self.server.server_close)
        self.server.socket = self.server_context.wrap_socket(self.server.socket, server_side=True)
        self.server.health_code = 200
        self.server.health_body = b'{"status":"ok"}'
        self.server.ws_mode = "ok"
        self.server.seen = []
        self.server.frames = []
        self.server.closed = threading.Event()
        background = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
        background.start()
        self.addCleanup(background.join, 2)
        self.addCleanup(self.server.shutdown)

    def check(self, expected, *, trusted=True):
        text = io.StringIO()
        env = {"SSL_CERT_FILE": str(self.cert)} if trusted else {}
        with patch.object(PROBE, "ORIGIN", self.server.server_address), patch.dict(os.environ, env), redirect_stdout(text):
            result = PROBE.probe(FAKE_KEY)
        self.assertIs(result, expected)
        self.assertNotIn(FAKE_KEY.decode(), text.getvalue())
        return text.getvalue()

    def test_healthy_tls_with_authenticated_upgrade_and_close_only(self):
        self.assertIn("http_200,websocket_101", self.check(True))
        self.assertTrue(self.server.closed.wait(1))
        self.assertEqual(self.server.seen, [("/health", None), ("/v1/responses", "Bearer " + FAKE_KEY.decode())])
        frame, = self.server.frames
        self.assertEqual(len(frame), 8)
        self.assertEqual(frame[:2], b"\x88\x82")
        self.assertEqual(bytes(frame[6 + i] ^ frame[2 + i] for i in range(2)), b"\x03\xe8")

    def test_invalid_health_does_not_attempt_upgrade(self):
        self.server.health_body = b'<html>proxy error page</html>'
        self.assertIn("http_failed", self.check(False))
        self.assertEqual(self.server.seen, [("/health", None)])

    def test_listener_can_respond_to_http_but_fail_websocket(self):
        self.server.ws_mode = "unavailable"
        self.assertIn("websocket_failed", self.check(False))
        self.assertEqual(len(self.server.seen), 2)

    def test_forged_upgrade_is_not_a_success(self):
        self.server.ws_mode = "bad_accept"
        self.assertIn("websocket_failed", self.check(False))
        self.assertTrue(self.server.closed.wait(1))
        self.assertEqual(self.server.frames, [b""])

    def test_untrusted_certificate_is_rejected_before_sending_key(self):
        self.assertIn("http_failed", self.check(False, trusted=False))
        self.assertEqual(self.server.seen, [])

    def test_refuses_nonprivate_and_linked_key_paths(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "probe-key"
            path.write_bytes(FAKE_KEY)
            path.chmod(0o644)
            with self.assertRaises(ValueError):
                PROBE.read_key(str(path))
            alias = Path(directory) / "link"
            alias.symlink_to(path)
            with self.assertRaises(OSError):
                PROBE.read_key(str(alias))


if __name__ == "__main__":
    unittest.main()
