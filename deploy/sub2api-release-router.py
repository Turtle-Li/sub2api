#!/usr/bin/env python3
"""Host-only controller for the private HAProxy release selector.

Caddy always has a single dial. Runtime and startup use the same map, but
HAProxy does not persist Runtime API writes itself. Publish the startup value
first and require agreement after every write. The release coordinator owns
the higher-level intent, health/refund gates and local background transaction.
"""

import argparse
import csv
import fcntl
import io
import json
import os
from pathlib import Path
import re
import socket
import stat
import sys
import tempfile


ROOT = Path("/etc/sub2api-release-router")
LOCK = Path("/run/sub2api-maintenance/sub2api-maintenance.lock")
UPSTREAM = "sub2api-release-proxy:8080"
SLOTS = {"sub2api-blue": 0, "sub2api-green": 100}
DIRECT_DIALS = {"sub2api:8080", "sub2api-blue:8080", "sub2api-green:8080", "localhost:8080"}
MAX_REPLY = 128 * 1024
INCIDENT = r"INC-[A-Za-z0-9][A-Za-z0-9._-]{0,58}"


class RouterError(Exception):
    """Router state or Runtime API failed closed."""


def protected(info, kind, mode):
    return (kind(info.st_mode) and stat.S_IMODE(info.st_mode) == mode
            and (info.st_uid, info.st_gid) == (0, 0))


def require_lock():
    by_name = LOCK.lstat()
    by_fd = os.fstat(8)
    if (not protected(by_name, stat.S_ISREG, 0o600) or by_name.st_nlink != 1
            or (by_name.st_dev, by_name.st_ino) != (by_fd.st_dev, by_fd.st_ino)):
        raise RouterError("router mutation requires the shared maintenance lock on fd 8")
    fcntl.flock(8, fcntl.LOCK_EX | fcntl.LOCK_NB)


def percent(value):
    if not re.fullmatch(r"(?:[0-9]|[1-9][0-9]|100)", str(value)):
        raise RouterError("invalid route percentage")
    return int(value)


def verified_intent(value):
    flags = {"prepared", "exposed"}
    keys = {"source", "target", "revision", "image", "incident"} | flags
    if (type(value) is not dict or value.keys() != keys
            or any(type(value[key]) is not bool for key in flags)
            or (value["exposed"] and not value["prepared"])
            or any(type(value[key]) is not str for key in keys - flags)
            or value["source"] not in SLOTS or value["target"] not in SLOTS
            or value["source"] == value["target"]
            or not re.fullmatch(r"[0-9a-f]{40}", value["revision"])
            or not re.fullmatch(r"sha256:[0-9a-f]{64}", value["image"])
            or not re.fullmatch(r"(?:none|" + INCIDENT + r")", value["incident"])):
        raise RouterError("invalid release-router intent")
    return value


class Router:
    def __init__(self, root=ROOT):
        self.root = root
        self.route = root / "route.map"
        self.intent = root / "intent.json"
        self.admin = root / "admin"
        self.sock = self.admin / "control.sock"
        if not protected(root.lstat(), stat.S_ISDIR, 0o700):
            raise RouterError("unsafe release-router state directory")

    def read(self, file):
        flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
        with os.fdopen(os.open(file, flags), "r", encoding="ascii") as stream:
            info = os.fstat(stream.fileno())
            if not protected(info, stat.S_ISREG, 0o600) or info.st_nlink != 1 or info.st_size > 4096:
                raise RouterError(f"unsafe release-router file: {file.name}")
            return stream.read(4097)

    def sync_directory(self):
        descriptor = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)

    def publish(self, file, text):
        require_lock()
        with tempfile.NamedTemporaryFile(dir=self.root, mode="w", encoding="ascii", delete=False) as stream:
            temp = Path(stream.name)
            try:
                stream.write(text)
                stream.flush()
                os.fsync(stream.fileno())
                temp.replace(file)
                self.sync_directory()
            finally:
                temp.unlink(missing_ok=True)

    def disk(self):
        match = re.fullmatch(r"green ([0-9]{1,3})\n", self.read(self.route))
        if not match:
            raise RouterError("malformed startup route map")
        return percent(match[1])

    def cli(self, command):
        if not protected(self.admin.lstat(), stat.S_ISDIR, 0o700):
            raise RouterError("unsafe release-router admin directory")
        if not protected(self.sock.lstat(), stat.S_ISSOCK, 0o600):
            raise RouterError("unsafe release-router socket")
        chunks = bytearray()
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
            client.settimeout(3)
            client.connect(str(self.sock))
            client.sendall((command + "\n").encode("ascii"))
            client.shutdown(socket.SHUT_WR)
            while chunk := client.recv(8192):
                chunks.extend(chunk)
                if len(chunks) > MAX_REPLY:
                    raise RouterError("oversized HAProxy reply")
        return chunks.decode("ascii").strip()

    def live(self):
        match = re.fullmatch(r"0x[0-9a-fA-F]+ green ([0-9]{1,3})", self.cli(f"show map {self.route}"))
        if not match:
            raise RouterError("missing or malformed HAProxy runtime map")
        return percent(match[1])

    def converged(self):
        disk = self.disk()
        if disk != self.live():
            raise RouterError("HAProxy runtime/startup route differs; use guarded release recovery")
        return disk

    def slot_stat(self, slot):
        backend = "app_" + slot.removeprefix("sub2api-")
        stats = self.cli("show stat").removeprefix("# ")
        rows = [row for row in csv.DictReader(io.StringIO(stats))
                if row.get("pxname") == backend and row.get("svname") == "slot" and row.get("type") == "2"]
        if len(rows) != 1:
            raise RouterError(f"missing or ambiguous HAProxy server stats for {slot}")
        return rows[0]

    def ready(self, slot, address=None):
        row = self.slot_stat(slot)
        if address is not None and row.get("addr") not in {address, f"{address}:8080"}:
            raise RouterError(f"HAProxy address does not match the running container for {slot}")
        status = (row.get("status") or "").strip()
        check_status = (row.get("check_status") or "").strip()
        check_code = (row.get("check_code") or "").strip()
        if not status or not check_status:
            raise RouterError(f"incomplete HAProxy health stats for {slot}")
        if status == "UP" and check_status == "L7OK" and check_code == "200":
            return
        known_active_status = (
            status in {"UP", "DOWN"}
            or re.fullmatch(r"(?:UP|DOWN) [0-9]+/[0-9]+", status) is not None
        )
        if not known_active_status:
            raise RouterError(f"unrecognized HAProxy health state for {slot}")
        if check_status in {"L7OK", "L7OKC", "L7STS"}:
            if not re.fullmatch(r"[1-5][0-9]{2}", check_code):
                raise RouterError(f"incomplete HAProxy health stats for {slot}")
            raise RouterError(f"private HAProxy health is not UP for {slot}")
        if check_status in {"L7TOUT", "L4TOUT", "L4CON", "L4OK", "L7RSP", "INI", "SOCKERR"}:
            if check_code and not re.fullmatch(r"[0-9]{1,3}", check_code):
                raise RouterError(f"incomplete HAProxy health stats for {slot}")
            raise RouterError(f"private HAProxy health is not UP for {slot}")
        raise RouterError(f"unrecognized HAProxy health state for {slot}")

    def errors_value(self, slot):
        row = self.slot_stat(slot)
        values = [row.get(field, "") for field in ("hrsp_5xx", "econ", "eresp")]
        if any(not re.fullmatch(r"[0-9]{1,18}", value) for value in values):
            raise RouterError("missing HAProxy server error counters")
        return " ".join(values)

    def change(self, expected, target, reconcile=False, expected_errors=None):
        require_lock()
        intent = self.read_intent()
        actual = self.live() if reconcile else self.converged()
        if actual != expected:
            raise RouterError("unexpected HAProxy route; refusing stale update")
        if target != SLOTS[intent["source"]] and not intent["prepared"]:
            raise RouterError("release-router target has not passed preparation")
        if intent["incident"] != "none" and target not in SLOTS.values():
            raise RouterError("emergency releases do not pass through weighted stages")
        if (intent["incident"] != "none" and intent["exposed"]
                and target == SLOTS[intent["source"]]):
            raise RouterError("cannot re-admit an already excluded incident source")
        # Even during recovery an unsafe or missing startup file isn't replaced.
        self.disk()
        for slot, end in SLOTS.items():
            if target != 100 - end:
                self.ready(slot)
        if expected_errors is not None and target != SLOTS[intent["source"]]:
            if not re.fullmatch(r"[0-9]{1,18} [0-9]{1,18} [0-9]{1,18}", expected_errors):
                raise RouterError("invalid expected HAProxy error baseline")
            if self.errors_value(intent["target"]) != expected_errors:
                raise RouterError("canary error count changed before route update")
        if target != SLOTS[intent["source"]] and not intent["exposed"]:
            # Recorded before *any* possible customer exposure, including a
            # restart that consumes route.map before the socket sees the write.
            intent["exposed"] = True
            self.publish(self.intent, json.dumps(intent, sort_keys=True) + "\n")
        self.publish(self.route, f"green {target}\n")
        if self.cli(f"set map {self.route} green {target}") or self.converged() != target:
            raise RouterError("HAProxy route change did not converge; retain the release intent")

    def shutdown_source(self, expected_errors=None):
        require_lock()
        intent = self.read_intent()
        if intent["incident"] == "none" or self.converged() != SLOTS[intent["target"]]:
            raise RouterError("emergency shutdown requires an incident and exclusive target routing")
        self.ready(intent["target"])
        if expected_errors is not None:
            if not re.fullmatch(r"[0-9]{1,18} [0-9]{1,18} [0-9]{1,18}", expected_errors):
                raise RouterError("invalid expected HAProxy error baseline")
            if self.errors_value(intent["target"]) != expected_errors:
                raise RouterError("canary error count changed before disconnecting source")
        color = intent["source"].removeprefix("sub2api-")
        if self.cli(f"shutdown sessions server app_{color}/slot"):
            raise RouterError("HAProxy could not shut down isolated source sessions")

    def read_intent(self):
        def unique_fields(pairs):
            fields = dict(pairs)
            if len(fields) != len(pairs):
                raise RouterError("duplicate fields in release-router intent")
            return fields

        return verified_intent(json.loads(self.read(self.intent), object_pairs_hook=unique_fields))


def verify_caddy_view():
    """Verify the *active* dial set, not matches in arbitrary JSON strings."""
    def collect(value):
        if isinstance(value, dict):
            if value.get("handler") == "reverse_proxy":
                dials = {item["dial"] for item in value.get("upstreams", [])}
                if UPSTREAM in dials and (dials != {UPSTREAM} or "dynamic_upstreams" in value):
                    raise RouterError("mixed or dynamic Caddy release-router upstreams")
                yield from dials
            for child in value.values():
                yield from collect(child)
        elif isinstance(value, list):
            for child in value:
                yield from collect(child)

    document = json.load(sys.stdin)
    dials = set(collect(document["apps"]["http"]["servers"]))
    if UPSTREAM not in dials or dials & DIRECT_DIALS:
        raise RouterError("Caddy does not exclusively route app traffic through the release router")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("view", "selected", "startup-selected", "status", "live", "intent", "idle", "prepared",
                 "clear-intent"):
        commands.add_parser(name)
    shutdown_cmd = commands.add_parser("shutdown-source")
    shutdown_cmd.add_argument("--expected-errors")
    for name in ("init", "empty", "errors"):
        commands.add_parser(name).add_argument("slot", choices=SLOTS)
    ready = commands.add_parser("ready")
    ready.add_argument("slot", choices=SLOTS)
    ready.add_argument("--address")
    change = commands.add_parser("change")
    change.add_argument("expected", type=percent)
    change.add_argument("target", type=percent)
    change.add_argument("--reconcile", action="store_true")
    change.add_argument("--expected-errors")
    begin = commands.add_parser("begin")
    for name in ("source", "target", "revision", "image", "incident"):
        begin.add_argument(name)
    commands.add_parser("escalate").add_argument("incident")
    args = parser.parse_args()
    if args.command == "view":
        verify_caddy_view()
        return
    router = Router()
    if args.command == "init":
        require_lock()
        if os.path.lexists(router.route) or os.path.lexists(router.intent):
            raise RouterError("refusing to reinitialize existing release-router state")
        router.publish(router.route, f"green {SLOTS[args.slot]}\n")
    elif args.command in {"selected", "startup-selected"}:
        if args.command == "startup-selected":
            require_lock()
            if os.path.lexists(router.intent):
                raise RouterError("pending release-router intent prevents offline detachment")
            value = router.disk()
        else:
            value = router.converged()
        if value not in SLOTS.values():
            raise RouterError("release router is splitting traffic; no exclusive slot")
        print(next(slot for slot, end in SLOTS.items() if end == value))
    elif args.command == "status":
        print(router.converged())
    elif args.command == "live":
        print(router.live())
    elif args.command == "ready":
        router.ready(args.slot, args.address)
    elif args.command == "empty":
        row = router.slot_stat(args.slot)
        if row.get("scur") != "0" or row.get("qcur") != "0":
            raise RouterError(f"{args.slot} still has active or queued requests")
    elif args.command == "errors":
        print(router.errors_value(args.slot))
    elif args.command == "change":
        # Normal writes require an approved local intent. Reconciliation can
        # resolve a discordant previous write, never choose a third endpoint.
        router.change(args.expected, args.target, args.reconcile, args.expected_errors)
    elif args.command == "begin":
        require_lock()
        if os.path.lexists(router.intent):
            raise RouterError("release router already has a pending intent")
        value = verified_intent({"prepared": False, "exposed": False,
                                 **{key: val for key, val in vars(args).items() if key != "command"}})
        if router.converged() != SLOTS[value["source"]]:
            raise RouterError("intent source is not the exclusive live/startup route")
        router.publish(router.intent, json.dumps(value, sort_keys=True) + "\n")
    elif args.command == "intent":
        value = router.read_intent()
        print(*(value[key] for key in ("source", "target", "revision", "image", "incident")),
              "true" if value["prepared"] else "false",
              "true" if value["exposed"] else "false")
    elif args.command == "prepared":
        require_lock()
        value = router.read_intent()
        if value["exposed"] or router.converged() != SLOTS[value["source"]]:
            raise RouterError("cannot mark a target prepared after traffic may have changed")
        router.ready(value["target"])
        value["prepared"] = True
        router.publish(router.intent, json.dumps(value, sort_keys=True) + "\n")
    elif args.command == "escalate":
        require_lock()
        value = router.read_intent()
        if (not re.fullmatch(INCIDENT, args.incident) or not value["prepared"]
                or value["incident"] not in {"none", args.incident}):
            raise RouterError("escalation requires a prepared target and a new or matching incident ID")
        router.ready(value["target"])
        value["incident"] = args.incident
        router.publish(router.intent, json.dumps(value, sort_keys=True) + "\n")
    elif args.command == "idle":
        if os.path.lexists(router.intent):
            raise RouterError("release-router intent is pending; use guarded release recovery")
    elif args.command == "clear-intent":
        require_lock()
        value = router.read_intent()
        current = router.converged()
        if current not in SLOTS.values():
            raise RouterError("cannot finish a release while traffic remains split")
        if value["incident"] != "none" and value["exposed"] and current != SLOTS[value["target"]]:
            raise RouterError("cannot clear an exposed emergency intent before target takeover")
        router.intent.unlink()
        router.sync_directory()
    elif args.command == "shutdown-source":
        router.shutdown_source(args.expected_errors)


if __name__ == "__main__":
    try:
        main()
    except (RouterError, OSError, ValueError, UnicodeError, KeyError, TypeError) as error:
        print(f"release router: {error}", file=sys.stderr)
        sys.exit(1)
