#!/usr/bin/env python3
"""Offline release rehearsal against the Caddy binary supplied as argument."""

import base64
import hashlib
import json
import socket
import subprocess
import sys
import tempfile
import threading
import time
from contextlib import ExitStack, contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.request import Request, urlopen


class UpgradedEcho(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        key = self.headers["Sec-WebSocket-Key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
        accept = base64.b64encode(hashlib.sha1(key.encode("ascii"), usedforsecurity=False).digest()).decode("ascii")
        self.send_response(101)
        self.send_header("Upgrade", "websocket")
        self.send_header("Connection", "Upgrade")
        self.send_header("Sec-WebSocket-Accept", accept)
        self.end_headers()
        self.close_connection = True
        while first := self.rfile.read(2):
            if first[0] & 0x0F == 8:
                break
            self.rfile.read(4 + (first[1] & 0x7F))
            answer = self.server.label
            self.connection.sendall(bytes((0x81, len(answer))) + answer)

    def log_message(self, *_args):
        pass


@contextmanager
def websocket():
    with socket.create_connection(("127.0.0.1", 18080), timeout=3) as conn, conn.makefile("rb") as incoming:
        conn.sendall(b"GET /ws HTTP/1.1\r\nHost: 127.0.0.1:18080\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                     b"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: ZmFrZS1zdHJlYW0tdGVzdA==\r\n\r\n")
        response = incoming.readline()
        if not response.startswith(b"HTTP/1.1 101 "):
            raise AssertionError(f"upgrade did not reach fake upstream: {response!r}")
        while (line := incoming.readline()) not in (b"\r\n", b""):
            pass
        yield conn, incoming


def read_frame(incoming):
    head = incoming.read(2)
    if not head:
        return None, b""
    return head[0] & 0x0F, incoming.read(head[1] & 0x7F)


def assert_echo(stream, expected):
    conn, incoming = stream
    conn.sendall(b"\x81\x81\x01\x02\x03\x04y")
    actual = read_frame(incoming)
    if actual != (1, expected):
        raise AssertionError(f"expected echo from {expected!r}, got {actual!r}")


def caddy_config(upstream_port, close_delay_ns):
    proxy = {"handler": "reverse_proxy", "upstreams": [{"dial": f"127.0.0.1:{upstream_port}"}]}
    if close_delay_ns:
        proxy["stream_close_delay"] = close_delay_ns
    return {"admin": {"listen": "127.0.0.1:12019"}, "apps": {"http": {"servers": {
        "local": {"listen": ["127.0.0.1:18080"], "routes": [{"handle": [proxy]}]},
    }}}}


def load(config):
    request = Request("http://127.0.0.1:12019/load", data=json.dumps(config).encode(), headers={"Content-Type": "application/json"})
    with urlopen(request, timeout=3) as response:
        if response.status != 200:
            raise AssertionError(f"reload did not succeed: {response.status}")


def main(binary):
    with ExitStack() as resources:
        ports = {}
        for label in (b"old", b"new"):
            server = resources.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), UpgradedEcho))
            server.label = label
            threading.Thread(target=server.serve_forever, daemon=True).start()
            resources.callback(server.shutdown)
            ports[label] = server.server_port
        work = Path(resources.enter_context(tempfile.TemporaryDirectory()))
        config = work / "caddy.json"
        config.write_text(json.dumps(caddy_config(ports[b"old"], 0)))
        log = resources.enter_context((work / "caddy.log").open("w+"))
        process = resources.enter_context(subprocess.Popen([binary, "run", "--config", str(config)], cwd=work, stdout=log, stderr=log))
        resources.callback(process.terminate)
        for _ in range(60):
            try:
                with urlopen("http://127.0.0.1:12019/config/", timeout=0.5):
                    break
            except OSError:
                time.sleep(0.05)
        else:
            log.seek(0)
            raise AssertionError(f"Caddy did not start: {log.read()[-2000:]}")

        with websocket() as active_before_first_reload:
            assert_echo(active_before_first_reload, b"old")
            load(caddy_config(ports[b"new"], 20_000_000_000))
            opcode, _ = read_frame(active_before_first_reload[1])
            if opcode != 8:
                raise AssertionError(f"expected Close on existing zero-delay config: {opcode!r}")
        print("PASS: zero-delay serving config closed the existing WS; adding delay in the new config was too late")

        with websocket() as protected:
            assert_echo(protected, b"new")
            load(caddy_config(ports[b"old"], 20_000_000_000))
            assert_echo(protected, b"new")
            with websocket() as after_switch:
                assert_echo(after_switch, b"old")
        print("PASS: when the serving config already had delay, existing and new WS reached their respective slots")


if __name__ == "__main__":
    main(sys.argv[1])
