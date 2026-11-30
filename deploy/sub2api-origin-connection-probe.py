#!/usr/bin/env python3
"""Probe new connections at the production TLS origin without generating a turn."""

import base64
import hashlib
import http.client
import json
import os
import socket
import ssl
import stat
import sys


HOST = "api.turtleligpt.com"
ORIGIN = ("127.0.0.1", 443)
SOCKET_TIMEOUT = 1.5
WS_GUID = b"258EAFA5-E914-47DA-95CA-C5AB0DC85B11"


def read_key(path):
    if not os.path.isabs(path):
        raise ValueError("key path must be absolute")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
    with os.fdopen(fd, "rb") as source:
        meta = os.fstat(source.fileno())
        if (not stat.S_ISREG(meta.st_mode) or stat.S_IMODE(meta.st_mode) != 0o600
                or (meta.st_uid, meta.st_gid, meta.st_nlink) != (0, 0, 1)):
            raise ValueError("unprotected key file")
        raw = source.read(513)
    key = raw.rstrip(b"\r\n")
    if len(raw) > 512 or not key or any(byte < 33 or byte > 126 for byte in key):
        raise ValueError("invalid key format")
    return key


def request(context, path, headers, check):
    with socket.create_connection(ORIGIN, timeout=SOCKET_TIMEOUT) as transport:
        with context.wrap_socket(transport, server_hostname=HOST) as tls:
            tls.sendall(b"\r\n".join([
                f"GET {path} HTTP/1.1".encode("ascii"),
                f"Host: {HOST}".encode("ascii"),
                b"User-Agent: sub2api-origin-connection-probe/1",
                *headers, b"", b"",
            ]))
            with http.client.HTTPResponse(tls, method="GET") as response:
                response.begin()
                check(response, tls)


def check_health(response, _tls):
    if response.status != 200 or json.loads(response.read(257)) != {"status": "ok"}:
        raise ValueError("invalid health response")


def check_upgrade(response, tls, challenge):
    expected = base64.b64encode(hashlib.sha1(challenge + WS_GUID).digest()).decode("ascii")
    connection = response.headers.get("Connection", "")
    if (response.status != 101 or response.headers.get("Upgrade", "").lower() != "websocket"
            or "upgrade" not in {item.strip().lower() for item in connection.split(",")}
            or response.headers.get_all("Sec-WebSocket-Accept") != [expected]):
        raise ValueError("invalid websocket upgrade")

    # A masked normal-close control frame only. Never send response.create or
    # an application payload, and never replay a customer's request.
    mask = os.urandom(4)
    payload = bytes(byte ^ mask[i] for i, byte in enumerate(b"\x03\xe8"))
    try:
        tls.sendall(b"\x88\x82" + mask + payload)
    except OSError:
        # The handshake was verified; the close handshake is best effort.
        pass


def probe(key):
    context = ssl.create_default_context()
    try:
        request(context, "/health", (b"Connection: close",), check_health)
    except (OSError, ValueError, http.client.HTTPException):
        print("origin_probe=http_failed")
        return False

    challenge = base64.b64encode(os.urandom(16))
    try:
        request(context, "/v1/responses", (
            b"Connection: Upgrade", b"Upgrade: websocket", b"Sec-WebSocket-Version: 13",
            b"Sec-WebSocket-Key: " + challenge, b"Authorization: Bearer " + key,
        ), lambda response, tls: check_upgrade(response, tls, challenge))
    except (OSError, ValueError, http.client.HTTPException):
        print("origin_probe=websocket_failed")
        return False

    print("origin_probe=http_200,websocket_101")
    return True


def main(args):
    try:
        if len(args) != 1:
            raise ValueError("expected protected key file")
        key = read_key(args[0])
    except (OSError, ValueError):
        print("origin_probe=credential_unavailable")
        return 2
    return 0 if probe(key) else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
