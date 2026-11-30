#!/usr/bin/env python3
"""Small real Caddy -> HAProxy -> two-slot rehearsal, no production network."""

from contextlib import ExitStack
import argparse
import http.client
import os
from pathlib import Path
import re
import socket
import subprocess
import sys
import tempfile
import time
import uuid


DEPLOY = Path(__file__).resolve().parents[1]
# Multi-platform manifest digests; the test never pulls implicitly.
PYTHON = os.environ.get("ROUTER_TEST_PYTHON_IMAGE", "python@sha256:848ba4413eb897e225159b8fc1b02094576cbae4aa73fc13142608ae2c8c0e32")
CADDY = os.environ.get("ROUTER_TEST_CADDY_IMAGE", "caddy@sha256:6aeddd44c3078b0f9a35206472a11420648a79c184603ef95957d0a20044cb2b")
HAPROXY = os.environ.get("ROUTER_TEST_HAPROXY_IMAGE", "haproxy@sha256:d2b3567d836f3b7d174edb6d6f611ed5308e7966e53a9cd9a597e0415a298efd")
STATE = "/etc/sub2api-release-router"
LOCK = "/run/sub2api-maintenance/sub2api-maintenance.lock"
IMAGE_ID = "sha256:" + "b" * 64
REV = "a" * 40
BLUE, GREEN = "sub2api-blue", "sub2api-green"


def docker(*args, check=True):
    result = subprocess.run(("docker", *args), capture_output=True, text=True, timeout=80)
    if check and result.returncode:
        raise RuntimeError(f"docker {args[:3]}: {result.stderr.strip()}")
    return result


def eventually(check, label):
    last_error = None
    for _ in range(48):
        try:
            if check():
                return
        except (OSError, http.client.HTTPException, RuntimeError) as error:
            last_error = error
        time.sleep(0.25)
    raise AssertionError(f"{label}: did not converge ({last_error})")


def request(port, path="/", connection=None, body=None):
    conn = connection or http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    try:
        conn.request("GET" if body is None else "POST", path, body=body)
        response = conn.getresponse()
        return response.status, response.read()
    finally:
        if connection is None:
            conn.close()


class WebSocket:
    def __init__(self, port):
        self.socket = socket.create_connection(("127.0.0.1", port), timeout=4)
        self.stream = self.socket.makefile("rb")
        self.socket.sendall(b"GET /ws HTTP/1.1\r\nHost: private.test\r\nConnection: Upgrade\r\n"
                            b"Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\n"
                            b"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
        assert b" 101 " in self.stream.readline(), "WS upgrade failed"
        while self.stream.readline() not in (b"\r\n", b""):
            pass

    def turn(self, payload):
        mask = b"mask"
        self.socket.sendall(bytes((0x81, 0x80 | len(payload))) + mask
                            + bytes(byte ^ mask[i % 4] for i, byte in enumerate(payload)))
        header = self.stream.read(2)
        assert header and header[0] == 0x81, f"expected a WS text frame; got {header!r}"
        return self.stream.read(header[1])

    def disconnected(self):
        try:
            return not self.stream.read(1)
        except ConnectionResetError:
            return True
        except TimeoutError:
            return False

    def close(self):
        self.stream.close()
        self.socket.close()


def main():
    name = "sub2api-router-test-" + uuid.uuid4().hex[:10]
    with ExitStack() as stack:
        directory = Path(stack.enter_context(tempfile.TemporaryDirectory(prefix=name)))
        config = directory / "Caddyfile"
        config.write_text(":8081 {\n reverse_proxy sub2api-release-proxy:8080 {\n flush_interval -1\n }\n}\n")
        dockers = []

        def container(suffix, args, image, *command):
            result = f"{name}-{suffix}"
            docker("run", "-d", "--pull", "never", "--name", result, "--network", name, *args, image, *command)
            dockers.append(result)
            stack.callback(docker, "rm", "-f", result, check=False)
            return result

        docker("network", "create", name)
        stack.callback(docker, "network", "rm", name, check=False)
        for volume in (f"{name}-state", f"{name}-admin"):
            docker("volume", "create", volume)
            stack.callback(docker, "volume", "rm", volume, check=False)
        volumes = ("-v", f"{name}-state:{STATE}", "-v", f"{name}-admin:{STATE}/admin")
        ctl = container("ctl", (*volumes, "-v", f"{DEPLOY}:/release:ro"), PYTHON, "sleep", "240")
        docker("exec", ctl, "sh", "-c", f"chmod 700 {STATE} {STATE}/admin; "
               f"cp /release/release-router/haproxy.cfg {STATE}/haproxy.cfg; "
               f"mkdir -m 700 -p {Path(LOCK).parent}; touch {LOCK}; chmod 600 {LOCK}")

        def control(*args, locked=False, okay=True):
            command = ("python3", "-I", "-B", "/release/sub2api-release-router.py", *args)
            if locked:
                command = ("python3", "-c", f"import os,sys; fd=os.open({LOCK!r},os.O_RDWR); "
                           "os.dup2(fd,8,inheritable=True); os.execvp(sys.argv[1],sys.argv[1:])", *command)
            result = docker("exec", ctl, *command, check=False)
            assert (result.returncode == 0) == okay, (args, result.stderr, result.stdout)
            return result.stdout.strip() if okay else result.stderr.strip()

        def hold_lock():
            docker("exec", "-d", ctl, "python3", "-c",
                   f"import fcntl,time; f=open({LOCK!r}); fcntl.flock(f,fcntl.LOCK_EX); "
                   "open('/tmp/router-held','w').close(); time.sleep(4)")
            eventually(lambda: docker("exec", ctl, "test", "-f", "/tmp/router-held", check=False).returncode == 0,
                       "shared lock holder")

        def webport(container, port):
            endpoint = docker("port", container, f"{port}/tcp").stdout.strip()
            return int(endpoint.rsplit(":", 1)[1])

        def open_sse(port, color, path="/sse"):
            conn = http.client.HTTPConnection("127.0.0.1", port, timeout=6)
            stack.callback(conn.close)
            conn.request("GET", path)
            response = conn.getresponse()
            assert response.status == 200
            stack.callback(response.close)
            assert response.readline() == b"data: " + color + b"\n"
            assert response.readline() == b"\n"
            return response

        try:
            control("init", BLUE, locked=True)
            fixtures = {}
            for color in ("blue", "green"):
                app = container(color, ("--network-alias", f"sub2api-{color}", "-p", "127.0.0.1::8080",
                                        "-v", f"{DEPLOY}/tests/release_router_fixture.py:/fixture.py:ro"),
                                PYTHON, "python3", "/fixture.py", color)
                fixtures[color] = webport(app, 8080)
            haproxy_volumes = ("-v", f"{name}-state:{STATE}:ro", "-v", f"{name}-admin:{STATE}/admin:rw")
            proxy = container("proxy", (*haproxy_volumes, "--network-alias", "sub2api-release-proxy",
                                       "--user", "0:0", "--cap-drop", "ALL", "--read-only",
                                       "--security-opt", "no-new-privileges:true"),
                              HAPROXY, "haproxy", "-f", f"{STATE}/haproxy.cfg")
            edge = container("caddy", ("-p", "127.0.0.1::8081", "-v", f"{config}:/etc/caddy/Caddyfile:ro"), CADDY)
            port = webport(edge, 8081)
            eventually(lambda: request(port) == (200, b"blue"), "blue through Caddy")
            for slot in (BLUE, GREEN):
                addr = socket.inet_ntoa(socket.inet_aton(docker("exec", ctl, "python3", "-c",
                                    f"import socket; print(socket.gethostbyname({slot!r}))").stdout.strip()))
                eventually(lambda: docker("exec", ctl, "python3", "/release/sub2api-release-router.py", "ready",
                                           slot, "--address", addr, check=False).returncode == 0, f"ready {slot}")
            assert request(port, "/forwarded")[1] not in {b"", b"127.0.0.1"}, "missing Caddy forwarded IP"
            assert request(port, "/", body=b"x" * 65536) == (200, b"blue:65536")

            control("begin", BLUE, GREEN, REV, IMAGE_ID, "none", locked=True)
            assert "preparation" in control("change", "0", "50", locked=True, okay=False)
            control("prepared", locked=True)
            assert "incident" in control("shutdown-source", locked=True, okay=False)
            hold_lock()
            assert re.search("temporarily unavailable|would block", control("change", "0", "50", locked=True, okay=False), re.I)

            old_ws = WebSocket(port)
            stack.callback(old_ws.close)
            old_sse = open_sse(port, b"blue")
            peer = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
            stack.callback(peer.close)
            assert request(port, connection=peer) == (200, b"blue")
            first_socket = peer.sock
            assert old_ws.turn(b"before") == b"blue:before"
            # The lock test is deliberately short and generates no app load.
            time.sleep(4)
            control("change", "0", "50", locked=True)
            observed = {request(port) for _ in range(24)}
            assert observed == {(200, b"blue"), (200, b"green")}, observed
            control("change", "50", "100", locked=True)
            assert request(port, connection=peer) == (200, b"green") and peer.sock is first_socket
            assert old_ws.turn(b"after") == b"blue:after"
            assert "active or queued" in control("empty", BLUE, okay=False)
            new_ws = WebSocket(port)
            stack.callback(new_ws.close)
            assert new_ws.turn(b"after") == b"green:after"
            control("change", "100", "0", locked=True)
            assert request(port) == (200, b"blue")
            assert new_ws.turn(b"rollback") == b"green:rollback"
            assert old_ws.turn(b"rollback") == b"blue:rollback"
            request(fixtures["blue"], "/finish-sse")
            assert old_sse.read() == b"data: done\n\n", "SSE did not naturally finish"
            control("clear-intent", locked=True)
            print("PASS gradual split, same HTTP keep-alive, existing WS/SSE, graceful backshift and lock contention", flush=True)

            old_emergency_sse = open_sse(port, b"blue", "/incident-sse")
            control("begin", BLUE, GREEN, REV, IMAGE_ID, "none", locked=True)
            assert "prepared" in control("escalate", "INC-lab-only", locked=True, okay=False)
            control("prepared", locked=True)
            assert "pending" in control("startup-selected", locked=True, okay=False)
            control("escalate", "INC-lab-only", locked=True)
            assert "weighted" in control("change", "0", "50", locked=True, okay=False)
            request(fixtures["green"], "/unhealthy")
            eventually(lambda: docker("exec", ctl, "python3", "/release/sub2api-release-router.py", "ready",
                                       GREEN, check=False).returncode != 0, "unhealthy green detected")
            assert "not UP" in control("change", "0", "100", locked=True, okay=False)
            assert request(port) == (200, b"blue") and old_ws.turn(b"healthy-only") == b"blue:healthy-only"
            request(fixtures["green"], "/healthy")
            eventually(lambda: docker("exec", ctl, "python3", "/release/sub2api-release-router.py", "ready",
                                       GREEN, check=False).returncode == 0, "green recovered")

            # Simulate an interruption after the fsync of route.map but before
            # the socket command. A normal mutation must not guess a route.
            docker("exec", ctl, "sh", "-c", f"printf 'green 100\n' >{STATE}/route.map")
            assert "differs" in control("status", okay=False)
            assert request(port) == (200, b"blue")
            assert "differs" in control("change", "0", "100", locked=True, okay=False)
            control("change", "0", "100", "--reconcile", locked=True)
            assert request(port) == (200, b"green") and old_ws.turn(b"before-kill") == b"blue:before-kill"
            new_sse = open_sse(port, b"green")
            assert "excluded" in control("change", "100", "0", locked=True, okay=False)
            control("shutdown-source", locked=True)
            assert old_ws.disconnected(), "emergency did not terminate the original WS"
            try:
                assert old_emergency_sse.read() == b"", "emergency let the old SSE send more bytes"
            except (http.client.IncompleteRead, ConnectionResetError):
                pass  # Some edges propagate abort as a truncated transfer, not a clean EOF.
            assert new_ws.turn(b"unaffected") == b"green:unaffected"
            request(fixtures["green"], "/finish-sse")
            assert new_sse.read() == b"data: done\n\n", "emergency interrupted target SSE"
            control("clear-intent", locked=True)
            assert control("startup-selected", locked=True) == GREEN
            docker("restart", proxy)
            eventually(lambda: request(port) == (200, b"green"), "selected direction after router restart")
            assert control("status") == "100"
            request(fixtures["green"], "/unhealthy")
            eventually(lambda: request(port)[0] == 503, "no route back to isolated blue")
            assert control("selected") == GREEN
            assert request(port, body=b"no-retry")[0] == 503
            print("PASS only old WS/SSE interrupted; no fallback/replay; crash reconciliation and restart persistence")
        except BaseException:
            for service in dockers:
                logged = docker("logs", "--tail", "20", service, check=False)
                print(f"{service}: {logged.stdout}{logged.stderr}", file=sys.stderr)
            raise


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pull", action="store_true", help="explicitly preload the pinned disposable images")
    if parser.parse_args().pull:
        for image in (PYTHON, CADDY, HAPROXY):
            docker("pull", image)
    main()
