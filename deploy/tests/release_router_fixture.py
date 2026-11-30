"""No-payment HTTP/SSE/WS source for a disposable release-router rehearsal."""

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import sys
import threading


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    finish_sse = threading.Event()
    healthy = threading.Event()

    def log_message(self, *args):
        pass

    def reply(self, code, body):
        self.send_response(code)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/health":
            self.reply(200 if self.healthy.is_set() else 503, b"health")
        elif self.path == "/unhealthy":
            self.healthy.clear()
            self.reply(200, b"off")
        elif self.path == "/healthy":
            self.healthy.set()
            self.reply(200, b"on")
        elif self.path == "/finish-sse":
            self.finish_sse.set()
            self.reply(200, b"finished")
        elif self.path in {"/sse", "/incident-sse"}:
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Transfer-Encoding", "chunked")
            self.end_headers()
            try:
                for body in (b"data: " + COLOR + b"\n\n", b"data: done\n\n"):
                    self.wfile.write(f"{len(body):x}\r\n".encode() + body + b"\r\n")
                    self.wfile.flush()
                    if self.path == "/sse":
                        self.finish_sse.wait(25)
                    else:
                        threading.Event().wait(25)
                self.wfile.write(b"0\r\n\r\n")
            except (BrokenPipeError, ConnectionResetError):
                pass
        elif self.path == "/ws" and self.headers.get("Upgrade", "").lower() == "websocket":
            key = self.headers["Sec-WebSocket-Key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
            self.send_response(101)
            self.send_header("Connection", "Upgrade")
            self.send_header("Upgrade", "websocket")
            self.send_header("Sec-WebSocket-Accept", base64.b64encode(hashlib.sha1(key.encode()).digest()).decode())
            self.end_headers()
            self.close_connection = True
            try:
                while header := self.rfile.read(2):
                    size = header[1] & 0x7F
                    mask = self.rfile.read(4)
                    message = bytes(byte ^ mask[i % 4] for i, byte in enumerate(self.rfile.read(size)))
                    reply = COLOR + b":" + message
                    self.wfile.write(bytes((0x81, len(reply))) + reply)
                    self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError):
                pass
        elif self.path == "/forwarded":
            self.reply(200, self.headers.get("X-Forwarded-For", "").encode())
        else:
            self.reply(200, COLOR)

    def do_POST(self):
        expected = int(self.headers["Content-Length"])
        body = self.rfile.read(expected)
        self.reply(200, COLOR + b":" + str(len(body)).encode())


if __name__ == "__main__":
    COLOR = sys.argv[1].encode()
    Handler.healthy.set()
    ThreadingHTTPServer(("0.0.0.0", 8080), Handler).serve_forever()
